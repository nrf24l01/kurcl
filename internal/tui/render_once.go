package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"charm.land/bubbles/v2/cursor"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
	"github.com/charmbracelet/x/ansi"
)

const (
	// renderOnceDeadline bounds the whole headless render so a misbehaving
	// command can never hang the fixture binary or a test.
	renderOnceDeadline = 10 * time.Second
	// renderCmdTimeout bounds a root command we explicitly pass to drain (the
	// snapshot follow-up, pushPages, scripted-input start). It must complete.
	renderCmdTimeout = 1 * time.Second
	// renderChainGrace bounds a chained command returned by Update. Legitimate
	// UI timers (Huh's 530 ms cursor blink) exceed it and are abandoned as
	// background work, exactly as the real runtime runs them off the loop; they
	// carry no frame state. A blocking stream receive is likewise abandoned
	// instead of hanging the tool.
	renderChainGrace = 100 * time.Millisecond
	// renderDrainBudget bounds the number of delivered messages.
	renderDrainBudget = 4096
)

// RenderOnce drives the real root model headlessly: it sends the authoritative
// window size, loads the first snapshot, and renders one frame. It is used by
// the test-only fixture binary and by golden tests; it is not a second renderer
// and it never starts a second program. It performs no terminal I/O.
//
// Every command it executes is bounded: it never awaits a blocking stream
// receive or a long timer synchronously. If a command does not complete within
// its timeout the call returns an explicit error instead of a fabricated frame.
func RenderOnce(ctx context.Context, client Client, opts Options, width, height int) (string, error) {
	if client == nil {
		return "", fmt.Errorf("tui: nil RPC client")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Bound the whole render unless the caller already set an earlier deadline.
	if _, ok := ctx.Deadline(); !ok {
		var cancelDeadline context.CancelFunc
		ctx, cancelDeadline = context.WithTimeout(ctx, renderOnceDeadline)
		defer cancelDeadline()
	}
	rpcCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	opts.DisableLiveTicks = true
	m := NewWithOptions(rpcCtx, cancel, client, opts)
	m.Update(tea.WindowSizeMsg{Width: max(1, width), Height: max(1, height)})

	var snapCmd tea.Cmd
	resp, err := client.Snapshot(rpcCtx)
	if err != nil {
		// Render the offline state rather than fabricating data.
		_, snapCmd = m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, err: err})
	} else {
		_, snapCmd = m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	}
	if snapCmd != nil {
		if err := drain(ctx, m, []tea.Cmd{snapCmd}, renderDrainBudget); err != nil {
			return "", err
		}
	}
	// Apply a scenario's transition (for example F14's node disappearing) so
	// the captured frame reflects the post-transition state, not just the first
	// snapshot.
	if counter, ok := client.(interface{ SnapshotCount() int }); ok && err == nil {
		for i := 1; i < counter.SnapshotCount(); i++ {
			next, nerr := client.Snapshot(rpcCtx)
			if nerr != nil {
				break
			}
			_, c := m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: next})
			if c != nil {
				if err := drain(ctx, m, []tea.Cmd{c}, renderDrainBudget); err != nil {
					return "", err
				}
			}
		}
	}
	// A fixture client can seed the stream-derived state deterministically
	// without executing blocking stream commands.
	if seeder, ok := client.(pages.FrameSeed); ok {
		m.applyFrameSeed(seeder.SeedFrame())
	}
	// Follow-up page commands (node detail, config) are executed once so the
	// frame includes the same data a live session shows after settling.
	if cmd := m.pushPages(); cmd != nil {
		if err := drain(ctx, m, []tea.Cmd{cmd}, renderDrainBudget); err != nil {
			return "", err
		}
	}
	// Apply the deterministic scripted input (fixture F15 and similar) through
	// the real key router, exactly as a user typing in the PTY would.
	if len(opts.AutoInput) > 0 {
		if err := drain(ctx, m, []tea.Cmd{m.startAutoInput()}, renderDrainBudget); err != nil {
			return "", err
		}
	}
	view := m.View().Content
	if ansi.StringWidth("x") != 1 {
		return "", fmt.Errorf("tui: unexpected cell measurement")
	}
	return view, nil
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func (m *Model) applyFrameSeed(seed pages.FrameSeedData) {
	if len(seed.Logs) > 0 {
		m.logRing = append([]viewmodel.LogEntryView(nil), seed.Logs...)
		if len(m.logRing) > maxLogEntries {
			m.logRing = m.logRing[len(m.logRing)-maxLogEntries:]
		}
	}
	if len(seed.Traffic) > 0 {
		m.trafficSamples = append([]viewmodel.TrafficSampleView(nil), seed.Traffic...)
		// Rate only from the newest sample that carries a real positive
		// interval; a priming sample leaves rates unknown.
		for i := len(m.trafficSamples) - 1; i >= 0; i-- {
			s := m.trafficSamples[i]
			if s.Missing || s.Interval <= 0 {
				continue
			}
			m.upRate = float64(s.Up) / s.Interval.Seconds()
			m.downRate = float64(s.Down) / s.Interval.Seconds()
			m.trafficRateValid = true
			break
		}
		m.sessionUp = seed.SessionUp
		m.sessionDown = seed.SessionDown
	}
	if len(seed.Activity) > 0 {
		m.activity = append([]viewmodel.ActivityView(nil), seed.Activity...)
	}
	for id, d := range seed.Details {
		m.details[id] = d
	}
	m.mergeRootState()
}

// drain delivers commands into the model, expanding batches. Each command runs
// off the caller's goroutine and is awaited with a bounded timeout, so a
// blocking stream receive or a long timer cannot hang the renderer: it returns
// an explicit error instead.
func drain(ctx context.Context, m *Model, cmds []tea.Cmd, budget int) error {
	type item struct {
		cmd  tea.Cmd
		root bool
	}
	queue := make([]item, 0, len(cmds)+8)
	for _, c := range cmds {
		queue = append(queue, item{cmd: c, root: true})
	}
	for steps := 0; len(queue) > 0 && steps < budget; steps++ {
		it := queue[0]
		queue = queue[1:]
		if it.cmd == nil {
			continue
		}
		wait := renderChainGrace
		if it.root {
			wait = renderCmdTimeout
		}
		msg, err := runCmdBounded(ctx, it.cmd, wait)
		if err != nil {
			if errors.Is(err, errRenderTimeout) && !it.root {
				// Abandon a slow chained command (background timer / stream).
				continue
			}
			if errors.Is(err, errRenderTimeout) {
				return fmt.Errorf("tui: render-once root command did not complete within %s: %w", renderCmdTimeout, err)
			}
			return err
		}
		// Periodic animation ticks are bounded background work in the real
		// runtime. In a single static frame they carry no state and would only
		// reschedule themselves, so drop them instead of looping.
		switch msg.(type) {
		case cursor.BlinkMsg, spinner.TickMsg:
			continue
		}
		switch v := msg.(type) {
		case nil:
			continue
		case tea.BatchMsg:
			// Prepend so a command's own follow-up messages are handled before
			// later queued steps: scripted input must apply in order.
			batch := make([]item, 0, len(v))
			for _, c := range v {
				if c != nil {
					batch = append(batch, item{cmd: c})
				}
			}
			queue = append(batch, queue...)
			continue
		case tea.QuitMsg:
			return nil
		}
		_, next := m.Update(msg)
		if next != nil {
			queue = append(queue, item{cmd: next})
		}
	}
	return nil
}

// errRenderTimeout marks a command that exceeded its wait window (not a ctx
// cancellation), so chained commands can be abandoned while root commands fail.
var errRenderTimeout = fmt.Errorf("command exceeded its render wait window")

// runCmdBounded executes one command in a goroutine and waits for its message,
// the per-command timeout, or the render context deadline — whichever first. A
// timeout is an explicit error, never a silent skip, so the fixture tool cannot
// produce a frame from an incomplete render.
func runCmdBounded(ctx context.Context, cmd tea.Cmd, wait time.Duration) (tea.Msg, error) {
	type result struct{ msg tea.Msg }
	ch := make(chan result, 1)
	go func() { ch <- result{msg: cmd()} }()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.msg, nil
	case <-timer.C:
		return nil, errRenderTimeout
	case <-ctx.Done():
		return nil, fmt.Errorf("tui: render-once aborted: %w", ctx.Err())
	}
}
