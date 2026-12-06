package tui

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"
)

// Run starts the Kurcl TUI against client with production options. It returns
// when the user quits the UI or ctx is canceled. Run never calls Disconnect or
// stops the daemon; only this process's RPC streams and in-flight commands are
// canceled.
func Run(ctx context.Context, client Client) error {
	return RunWithOptions(ctx, client, Options{})
}

// RunWithOptions is the fixture-aware entry point. Production cmd/kurctctl
// calls Run; the test-only fixture launcher calls RunWithOptions with a
// deterministic clock, theme, initial page and banner.
func RunWithOptions(ctx context.Context, client Client, opts Options) error {
	if client == nil {
		return errors.New("tui: nil RPC client")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		// The caller already asked us to stop; do not touch the terminal.
		return nil
	}
	rpcCtx, cancelRPC := context.WithCancel(ctx)
	defer cancelRPC()

	m := NewWithOptions(rpcCtx, cancelRPC, client, opts)
	program := tea.NewProgram(m, tea.WithContext(ctx))
	_, err := program.Run()
	cancelRPC()
	if err == nil {
		return nil
	}
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	if errors.Is(err, tea.ErrProgramKilled) {
		// Cancellation of the caller's context is an intentional shutdown.
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("tui: %w", err)
	}
	return fmt.Errorf("tui: %w", err)
}
