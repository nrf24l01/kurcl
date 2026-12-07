package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nrf24l01/kurcl/pkg/client"
)

func newConfigCommand(opts *Options, socketPath *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect and reload daemon configuration",
		Args:  positional(cobra.NoArgs),
	}
	cmd.AddCommand(
		newConfigShowCommand(opts, socketPath),
		newConfigReloadCommand(opts, socketPath),
		newConfigSettingsCommand(opts, socketPath),
		newConfigSetCommand(opts, socketPath),
	)
	return cmd
}

func newConfigShowCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show the redacted effective configuration",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				response, err := api.GetConfig(cmd.Context())
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				yaml := sanitizeMultiline(response.GetYaml())
				fmt.Fprint(cmd.OutOrStdout(), yaml)
				if yaml != "" && !strings.HasSuffix(yaml, "\n") {
					fmt.Fprintln(cmd.OutOrStdout())
				}
				if response.GetPath() != "" {
					fmt.Fprintf(cmd.ErrOrStderr(), "# config: %s\n", sanitizeLine(response.GetPath()))
				}
				for _, warning := range response.GetWarnings() {
					fmt.Fprintf(cmd.ErrOrStderr(), "# warning: %s\n", sanitizeLine(warning))
				}
				return nil
			})
		},
	}
}

func newConfigReloadCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "reload",
		Short: "Safely reload the on-disk configuration",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.ReloadConfig(ctx, "")
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "applied=%t\n", response.GetApplied())
				if response.GetWarnings() != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "warnings: %s\n", sanitizeLine(response.GetWarnings()))
				}
				if response.GetStatus() != nil {
					printStatusShort(cmd.OutOrStdout(), response.GetStatus())
				}
				return nil
			})
		},
	}
}
