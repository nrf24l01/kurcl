package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Technik12345/kurcl/internal/cli"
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
	root := cli.New(cli.Options{
		Version: version,
		Commit:  commit,
		Date:    date,
		// The Stage 6 TUI is wired here when it lands:
		//
		//   TUI: func(ctx context.Context, api client.API) error {
		//       return tui.Run(ctx, api)
		//   },
		//
		// internal/cli deliberately has no compile-time TUI dependency, so this
		// binary builds independently of the concurrently owned TUI package.
	})
	return cli.Execute(ctx, root)
}
