package cli

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/Technik12345/kurcl/pkg/client"
)

func newStatusCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show daemon, core and selection status",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				snapshot, err := api.Snapshot(cmd.Context())
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, snapshot)
				}
				printSnapshot(cmd.OutOrStdout(), snapshot)
				return nil
			})
		},
	}
}

func newConnectCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "connect",
		Short: "Enable desired connectivity",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.Connect(ctx)
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				printStatusShort(cmd.OutOrStdout(), response.GetStatus())
				return nil
			})
		},
	}
}

func newDisconnectCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "disconnect",
		Short: "Disable desired connectivity without stopping the daemon",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.Disconnect(ctx)
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				printStatusShort(cmd.OutOrStdout(), response.GetStatus())
				return nil
			})
		},
	}
}

func newReconnectCommand(opts *Options, socketPath *string) *cobra.Command {
	var nodeID string
	cmd := &cobra.Command{
		Use:   "reconnect",
		Short: "Start a fresh selection round",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.Reconnect(ctx, nodeID)
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				printStatusShort(cmd.OutOrStdout(), response.GetStatus())
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&nodeID, "node", "", "optional node id to prefer")
	return cmd
}

func newTUICommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Open the terminal user interface",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.TUI == nil {
				return &ExitError{Code: 1, Err: errors.New("the TUI is not available in this build (embedders must set cli.Options.TUI; kurctctl sets it)")}
			}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				return opts.TUI(cmd.Context(), api)
			})
		},
	}
}
