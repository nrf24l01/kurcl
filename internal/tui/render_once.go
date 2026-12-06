package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
	"github.com/charmbracelet/x/ansi"
)

// RenderOnce drives the real root model headlessly: it sends the authoritative
// window size, loads the first snapshot, and renders one frame. It is used by
// the test-only fixture binary and by golden tests; it is not a second renderer
// and it never starts a second program. It performs no terminal I/O.
func RenderOnce(ctx context.Context, client Client, opts Options, width, height int) (string, error) {
	if client == nil {
		return "", fmt.Errorf("tui: nil RPC client")
	}
	if ctx == nil {
		ctx = context.Background()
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
		drain(m, []tea.Cmd{snapCmd}, 64)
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
				drain(m, []tea.Cmd{c}, 64)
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
		drain(m, []tea.Cmd{cmd}, 32)
	}
	// Apply the deterministic scripted input (fixture F15 and similar) through
	// the real key router, exactly as a user typing in the PTY would.
	if len(opts.AutoInput) > 0 {
		drain(m, []tea.Cmd{m.startAutoInput()}, 4096)
	}
	view := m.View().Content
	if ansi.StringWidth("x") != 1 {
		return "", fmt.Errorf("tui: unexpected cell measurement")
	}
	return view, nil
}

// applyFrameSeed merges fixture-only stream state so a headless frame matches a
// settled live session. It never runs in production (no production client
// implements FrameSeed).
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

// drain executes commands and delivers their messages back into the model,
// expanding batches. It is bounded so a non-terminating stream cannot hang the
// single-frame renderer.
func drain(m *Model, cmds []tea.Cmd, budget int) {
	queue := append([]tea.Cmd(nil), cmds...)
	for steps := 0; len(queue) > 0 && steps < budget; steps++ {
		cmd := queue[0]
		queue = queue[1:]
		if cmd == nil {
			continue
		}
		msg := cmd()
		switch v := msg.(type) {
		case nil:
			continue
		case tea.BatchMsg:
			// Prepend so a command's own follow-up messages are handled before
			// later queued steps: scripted input must apply in order.
			batch := make([]tea.Cmd, 0, len(v))
			for _, c := range v {
				if c != nil {
					batch = append(batch, c)
				}
			}
			queue = append(batch, queue...)
			continue
		case tea.QuitMsg:
			return
		}
		_, next := m.Update(msg)
		if next != nil {
			queue = append(queue, next)
		}
	}
}
