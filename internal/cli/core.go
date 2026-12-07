package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nrf24l01/kurcl/pkg/client"
)

func newCoreCommand(opts *Options, socketPath *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "core",
		Short: "Inspect and restart the managed core",
		Args:  positional(cobra.NoArgs),
	}
	cmd.AddCommand(
		newCoreStatusCommand(opts, socketPath),
		newCoreVersionCommand(opts, socketPath),
		newCoreRestartCommand(opts, socketPath),
		newCoreInstallMihomoCommand(),
	)
	return cmd
}

func newCoreStatusCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show core status and capabilities",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				response, err := api.CoreStatus(cmd.Context())
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				status := response.GetStatus()
				fmt.Fprintf(cmd.OutOrStdout(), "Core:      %s %s\n", sanitizeLine(status.GetId()), sanitizeLine(status.GetVersion()))
				fmt.Fprintf(cmd.OutOrStdout(), "State:     %s\n", coreStateLabel(status.GetState()))
				fmt.Fprintf(cmd.OutOrStdout(), "Since:     %s\n", formatTimestamp(status.GetSince()))
				if status.GetLastError() != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "Last error: %s\n", sanitizeLine(status.GetLastError()))
				}
				for _, listener := range status.GetListeners() {
					fmt.Fprintf(cmd.OutOrStdout(), "Listener:  %s %s %s listening=%t\n",
						sanitizeLine(listener.GetName()), sanitizeLine(listener.GetNetwork()), sanitizeLine(listener.GetAddress()), listener.GetListening())
				}
				capabilities := response.GetCapabilities()
				if capabilities != nil {
					fmt.Fprintf(cmd.OutOrStdout(), "Select:    %t\n", capabilities.GetSelect())
					fmt.Fprintf(cmd.OutOrStdout(), "UDP:       %t\n", capabilities.GetUdpAssociate())
					fmt.Fprintf(cmd.OutOrStdout(), "Max nodes: %d\n", capabilities.GetMaxNodes())
					streams := capabilities.GetStreams()
					fmt.Fprintf(cmd.OutOrStdout(), "Streams:   traffic=%t logs=%t lifecycle=%t\n",
						streams.GetTraffic(), streams.GetLogs(), streams.GetLifecycle())
					probe := capabilities.GetProbe()
					fmt.Fprintf(cmd.OutOrStdout(), "Probe:     supported=%t exact_status=%t latency=%t %s\n",
						probe.GetSupported(), probe.GetExactHttpStatus(), probe.GetLatency(), sanitizeLine(probe.GetReason()))
					reload := capabilities.GetReload()
					fmt.Fprintf(cmd.OutOrStdout(), "Reload:    supported=%t atomic=%t disrupts_sessions=%t\n",
						reload.GetSupported(), reload.GetAtomic(), reload.GetDisruptsSessions())
				}
				return nil
			})
		},
	}
}

func newCoreVersionCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show core backend version",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				response, err := api.CoreVersion(cmd.Context())
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", sanitizeLine(response.GetCoreId()), sanitizeLine(response.GetVersion()))
				return nil
			})
		},
	}
}

func newCoreRestartCommand(opts *Options, socketPath *string) *cobra.Command {
	var noRestore bool
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Restart the managed core",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.RestartCore(ctx, !noRestore)
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "core restarted: %s %s %s\n",
					sanitizeLine(response.GetStatus().GetId()), sanitizeLine(response.GetStatus().GetVersion()), coreStateLabel(response.GetStatus().GetState()))
				if response.GetDaemon() != nil {
					printStatusShort(cmd.OutOrStdout(), response.GetDaemon())
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&noRestore, "no-restore", false, "leave the core stopped and desired connectivity unchanged")
	return cmd
}
