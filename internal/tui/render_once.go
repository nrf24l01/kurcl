package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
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
	resp, err := client.Snapshot(rpcCtx)
	if err != nil {
		// Render the offline state rather than fabricating data.
		m.Update(snapshotMsg{gen: m.snapshotGen, err: err})
	} else {
		m.Update(snapshotMsg{gen: m.snapshotGen, resp: resp})
	}
	// Follow-up page commands (node detail, config) are executed once so the
	// frame includes the same data a live session shows after settling.
	if cmd := m.pushPages(); cmd != nil {
		if msg := cmd(); msg != nil {
			m.Update(msg)
		}
	}
	view := m.View().Content
	if ansi.StringWidth(strings.Repeat("x", 1)) != 1 {
		return "", fmt.Errorf("tui: unexpected cell measurement")
	}
	return view, nil
}
