// Command kurcld is the Kurcl daemon. It is the composition root: it loads the
// XDG configuration, opens private storage, registers the configured core
// adapter in a generic registry, constructs the neutral services and serves the
// gRPC API on a private Unix socket.
//
// The daemon is a control plane. It never forwards application traffic itself;
// the managed core owns the SOCKS5 listener. It stays available when the core
// binary is missing, the network is down or no nodes are usable.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/nrf24l01/kurcl/internal/app"
	"github.com/nrf24l01/kurcl/internal/config"
	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/core/mihomo"
)

var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	root := newRootCommand()
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

type options struct {
	configPath string
	socketPath string
	logLevel   string
	logFormat  string
}

func newRootCommand() *cobra.Command {
	opts := &options{}
	cmd := &cobra.Command{
		Use:           "kurcld",
		Short:         "Kurcl proxy daemon (control plane)",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDaemon(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.configPath, "config", "", "configuration file (default $XDG_CONFIG_HOME/kurcl/config.yaml)")
	cmd.Flags().StringVar(&opts.socketPath, "socket", "", "daemon Unix socket (default $XDG_RUNTIME_DIR/kurcl/daemon.sock)")
	cmd.Flags().StringVar(&opts.logLevel, "log-level", "", "override logging.level: debug, info, warn, error")
	cmd.Flags().StringVar(&opts.logFormat, "log-format", "", "override logging.format: text or json")
	cmd.AddCommand(newVersionCommand())
	return cmd
}

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the daemon version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "kurcld %s commit=%s date=%s\n", version, commit, date)
			return nil
		},
	}
}

func runDaemon(parent context.Context, opts *options) error {
	if parent == nil {
		parent = context.Background()
	}
	paths, err := config.DefaultPaths()
	if err != nil {
		return err
	}
	if opts.configPath != "" {
		absolute, absErr := filepath.Abs(opts.configPath)
		if absErr != nil {
			return absErr
		}
		paths.ConfigFile = absolute
	}
	if err := os.MkdirAll(filepath.Dir(paths.ConfigFile), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	cfg, err := config.LoadOrCreate(paths.ConfigFile)
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	if opts.logLevel != "" {
		cfg.Logging.Level = opts.logLevel
	}
	if opts.logFormat != "" {
		cfg.Logging.Format = opts.logFormat
	}

	levelVar := &slog.LevelVar{}
	levelVar.Set(configLevel(cfg.Logging.Level))
	logger := newLoggerWithLevel(cfg.Logging, os.Stderr, levelVar)
	slog.SetDefault(logger)

	registry := core.NewRegistry()
	if err := registry.Register(mihomo.Factory{}); err != nil {
		return fmt.Errorf("register mihomo backend: %w", err)
	}

	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()

	runtime, err := app.New(ctx, app.Options{
		Config:      cfg,
		Paths:       paths,
		Version:     version,
		Logger:      logger,
		LoggerLevel: levelVar,
		Registry:    registry,
		SocketPath:  opts.socketPath,
	})
	if err != nil {
		return err
	}
	logger.Info("kurcl daemon starting",
		"version", version, "commit", commit, "config", paths.ConfigFile,
		"socket", runtime.SocketPath(), "core", cfg.Core.Type)
	if err := runtime.Run(ctx); err != nil {
		return err
	}
	return nil
}

// configLevel maps a configured level name to a slog level.
func configLevel(level string) slog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func newLogger(cfg config.LoggingConfig, out io.Writer) *slog.Logger {
	return newLoggerWithLevel(cfg, out, nil)
}

// newLoggerWithLevel builds the logger over a shared LevelVar so a configuration
// reload can change logging.level without recreating the handler.
func newLoggerWithLevel(cfg config.LoggingConfig, out io.Writer, level *slog.LevelVar) *slog.Logger {
	handlerOptions := &slog.HandlerOptions{Level: configLevel(cfg.Level)}
	if level != nil {
		handlerOptions.Level = level
	}
	if strings.EqualFold(cfg.Format, "json") {
		return slog.New(slog.NewJSONHandler(out, handlerOptions))
	}
	return slog.New(slog.NewTextHandler(out, handlerOptions))
}
