package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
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
	var confirm bool
	cmd := &cobra.Command{
		Use:   "reload",
		Short: "Apply the on-disk configuration to the running daemon",
		Long: `Apply the on-disk configuration to the running daemon.

Most settings apply immediately. Changing the listener, the core capacity or the
core backend also applies, but it closes existing connections or restarts mihomo,
so it asks for confirmation first: pass --yes, or answer the prompt.

Only logging.format and daemon.auto_connect still need a daemon restart; they are
reported and skipped.`,
		Args: positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.ReloadConfig(ctx, "", confirm)
				if err != nil {
					return err
				}
				if !jsonFlag(cmd) && response.GetRequiresConfirmation() && !confirm {
					printDisruptive(cmd, response.GetDisruptive())
					if !isTerminal(cmd.InOrStdin()) {
						return fmt.Errorf("reload not applied: it would interrupt live connections; re-run with --yes to confirm")
					}
					if !promptConfirm(cmd) {
						return fmt.Errorf("reload cancelled")
					}
					response, err = api.ReloadConfig(ctx, "", true)
					if err != nil {
						return err
					}
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "applied=%t\n", response.GetApplied())
				if response.GetWarnings() != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "warnings: %s\n", sanitizeLine(response.GetWarnings()))
				}
				for _, item := range response.GetRestartRequired() {
					fmt.Fprintf(cmd.OutOrStdout(), "restart required: %s\n", sanitizeLine(item))
				}
				if response.GetStatus() != nil {
					printStatusShort(cmd.OutOrStdout(), response.GetStatus())
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&confirm, "yes", "y", false, "apply even when the change interrupts live connections")
	return cmd
}

// printDisruptive lists the changes that would break live connections.
func printDisruptive(cmd *cobra.Command, items []string) {
	fmt.Fprintln(cmd.OutOrStdout(), "this change will interrupt live connections:")
	for _, item := range items {
		fmt.Fprintf(cmd.OutOrStdout(), "  - %s\n", sanitizeLine(item))
	}
}

// promptConfirm asks a yes/no question on the terminal.
func promptConfirm(cmd *cobra.Command) bool {
	fmt.Fprint(cmd.OutOrStdout(), "Apply and break connections? [y/N]: ")
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

// isTerminal reports whether r is a character device (an interactive terminal).
func isTerminal(r io.Reader) bool {
	file, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
