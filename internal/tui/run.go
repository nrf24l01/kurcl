package tui

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"
)

// Run starts the Kurcl TUI against client. It returns when the user quits the
// UI or ctx is canceled. Run never calls Disconnect or stops the daemon; only
// this TUI's RPC streams and in-flight commands are canceled.
func Run(ctx context.Context, client Client) error {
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

	m := newModel(rpcCtx, cancelRPC, client)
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
