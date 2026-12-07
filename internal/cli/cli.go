// Package cli implements the kurctctl command tree. All daemon-facing
// commands use the shared typed RPC client; no command reads the database or
// touches the core directly.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	kurclconfig "github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/pkg/client"
)

// TUI is the optional Stage 6 integration point. The CLI never imports
// internal/tui directly; cmd/kurctctl can pass a callback when it exists.
type TUI func(ctx context.Context, api client.API) error

// DialFunc creates a daemon client for a command. Tests inject fakes via
// Options.Client instead.
type DialFunc func(ctx context.Context, socketPath string) (client.API, error)

// Options configures the command tree.
type Options struct {
	Out        io.Writer
	Err        io.Writer
	In         io.Reader
	Client     client.API
	Dial       DialFunc
	SocketPath string
	TUI        TUI
	Version    string
	Commit     string
	Date       string
}

// ExitError carries an explicit process exit code and an optional hint.
type ExitError struct {
	Code int
	Err  error
	Hint string
}

func (e *ExitError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *ExitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// New constructs the kurctctl command tree.
func New(opts Options) *cobra.Command {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Err == nil {
		opts.Err = os.Stderr
	}
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Dial == nil {
		opts.Dial = func(ctx context.Context, socketPath string) (client.API, error) {
			return client.New(ctx, client.Config{SocketPath: socketPath})
		}
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}

	socketPath := opts.SocketPath
	if socketPath == "" {
		if paths, err := kurclconfig.DefaultPaths(); err == nil {
			socketPath = paths.DaemonSocket
		}
	}
	root := &cobra.Command{
		Use:           "kurctctl",
		Short:         "Control the Kurcl proxy daemon",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetOut(opts.Out)
	root.SetErr(opts.Err)
	root.SetIn(opts.In)
	root.PersistentFlags().StringVar(&socketPath, "socket", socketPath, "daemon Unix socket path")
	root.PersistentFlags().Bool("json", false, "machine-readable JSON output for read commands")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &ExitError{Code: 2, Err: err}
	})

	commands := []*cobra.Command{
		newStatusCommand(&opts, &socketPath),
		newConnectCommand(&opts, &socketPath),
		newDisconnectCommand(&opts, &socketPath),
		newReconnectCommand(&opts, &socketPath),
		newTUICommand(&opts, &socketPath),
		newSubscriptionCommand(&opts, &socketPath),
		newNodesCommand(&opts, &socketPath),
		newRoutingCommand(&opts, &socketPath),
		newCoreCommand(&opts, &socketPath),
		newLogsCommand(&opts, &socketPath),
		newTrafficCommand(&opts, &socketPath),
		newConfigCommand(&opts, &socketPath),
		newVersionCommand(&opts),
	}
	root.AddCommand(commands...)
	return root
}

// Execute runs the command tree and maps errors to process exit codes.
func Execute(ctx context.Context, root *cobra.Command) int {
	if ctx == nil {
		ctx = context.Background()
	}
	root.SetContext(ctx)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(root.ErrOrStderr(), "canceled")
		return 130
	}
	var exit *ExitError
	if errors.As(err, &exit) {
		if exit.Err != nil && !errors.Is(exit.Err, context.Canceled) {
			fmt.Fprintf(root.ErrOrStderr(), "error: %v\n", sanitizeLine(exit.Err.Error()))
		}
		if exit.Hint != "" {
			fmt.Fprintln(root.ErrOrStderr(), sanitizeMultiline(exit.Hint))
		}
		if exit.Code == 0 {
			return 1
		}
		return exit.Code
	}
	fmt.Fprintf(root.ErrOrStderr(), "error: %v\n", sanitizeLine(err.Error()))
	return 1
}

// positional wraps a Cobra positional-argument validator so a missing/extra
// argument maps to a usage exit code (2), not a runtime failure (1).
func positional(validator cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validator(cmd, args); err != nil {
			return &ExitError{Code: 2, Err: err}
		}
		return nil
	}
}

func (o *Options) api(ctx context.Context, socketPath string) (client.API, func(), error) {
	if o.Client != nil {
		return o.Client, func() {}, nil
	}
	api, err := o.Dial(ctx, socketPath)
	if err != nil {
		return nil, func() {}, err
	}
	return api, func() { _ = api.Close() }, nil
}

func (o *Options) withAPI(ctx context.Context, socketPath string, fn func(client.API) error) error {
	api, closeFn, err := o.api(ctx, socketPath)
	if err != nil {
		return failure(socketPath, err)
	}
	defer closeFn()
	if err := fn(api); err != nil {
		return failure(socketPath, err)
	}
	return nil
}

func failure(socketPath string, err error) error {
	if err == nil {
		return nil
	}
	var existing *ExitError
	if errors.As(err, &existing) {
		return existing
	}
	if errors.Is(err, context.Canceled) {
		return &ExitError{Code: 130, Err: context.Canceled}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &ExitError{Code: 1, Err: fmt.Errorf("operation timed out: %w", err)}
	}
	if client.IsDaemonUnavailable(err) {
		return &ExitError{Code: 3, Err: err, Hint: daemonUnavailableHint(socketPath)}
	}
	var rpcErr *client.RPCError
	if errors.As(err, &rpcErr) {
		if client.IsCoreUnavailable(err) {
			// The daemon is reachable but the managed core is not. Do not tell
			// the user to restart the daemon.
			return &ExitError{Code: 4, Err: err, Hint: coreUnavailableHint()}
		}
		hint := ""
		if len(rpcErr.FieldErrors) > 0 {
			lines := make([]string, 0, len(rpcErr.FieldErrors))
			for _, field := range rpcErr.FieldErrors {
				lines = append(lines, fmt.Sprintf("%s: %s", field.GetField(), field.GetIssue()))
			}
			hint = strings.Join(lines, "\n")
		}
		return &ExitError{Code: 4, Err: err, Hint: hint}
	}
	return &ExitError{Code: 1, Err: err}
}

func daemonUnavailableHint(socketPath string) string {
	return fmt.Sprintf(`The Kurcl daemon is not reachable at %s.
Start it with:
  systemctl --user enable --now kurcld.service
  systemctl --user status kurcld.service
If you use a custom runtime directory, pass --socket with the daemon socket path.`, sanitizeLine(socketPath))
}

func coreUnavailableHint() string {
	return `The Kurcl daemon is running, but the managed core is not available.
Check the core with:
  kurctctl core status
  kurctctl core version
Verify core.binary in the configuration and the core logs, then retry. This is not a daemon connectivity problem.`
}

// streamingContext derives a cancelable context with no artificial deadline for
// long-running stream operations (node test, subscription refresh). They report
// real progress and are bounded only by the caller (e.g. SIGINT), the per-RPC
// deadline or the server, never by a fixed CLI timeout.
func streamingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(ctx)
}

// unaryContext bounds a single unary mutation that can legitimately take a
// while (selection, core restart, reload, add-with-refresh). It honors an
// existing caller deadline and uses a generous default otherwise; it is never
// applied to streaming operations.
func unaryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, unaryTimeout)
}

const unaryTimeout = 3 * time.Minute

func writeJSON(cmd *cobra.Command, message proto.Message) error {
	data, err := protojson.MarshalOptions{Indent: "  ", EmitUnpopulated: true}.Marshal(message)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func writeJSONValue(cmd *cobra.Command, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func jsonFlag(cmd *cobra.Command) bool {
	value, _ := cmd.Flags().GetBool("json")
	return value
}

func requireArg(args []string, name string) error {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return &ExitError{Code: 2, Err: fmt.Errorf("%s is required", name)}
	}
	return nil
}
