package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Technik12345/kurcl/internal/cli"
	"github.com/Technik12345/kurcl/internal/tui"
	"github.com/Technik12345/kurcl/pkg/client"
)

var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	root := newRoot(cli.Options{Version: version, Commit: commit, Date: date})
	return cli.Execute(ctx, root)
}

// newRoot builds the kurctctl command tree and installs the production TUI
// callback unless the caller supplied one (tests inject a fake).
func newRoot(opts cli.Options) *cobra.Command {
	if opts.TUI == nil {
		opts.TUI = newTUICallback()
	}
	return cli.New(opts)
}

// newTUICallback adapts internal/tui.Run to the CLI's TUI hook. The TUI
// consumes the shared RPC client through a narrow, structurally identical
// subset of pkg/client.API (see docs/reports/tui-contract.md). It only cancels
// this command's streams on exit; it never disconnects or stops the daemon.
func newTUICallback() cli.TUI {
	return func(ctx context.Context, api client.API) error {
		return tui.Run(ctx, api)
	}
}
