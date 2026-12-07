package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/pkg/client"
)

func newConfigSetCommand(opts *Options, socketPath *string) *cobra.Command {
	var expectedRevision uint64
	cmd := &cobra.Command{
		Use:   "set <key=value> [<key=value>...]",
		Short: "Validate and save editable settings to the on-disk configuration",
		Long: `Validate and save editable settings to the on-disk configuration.

Saving never changes the running daemon: kurcld applies configuration only at
startup. When a saved value differs from the running policy the result reports
restart_required; restart the user service to apply it.

  kurctctl config set healthcheck.active_interval=30s logging.level=debug
  kurctctl config set --expected-revision 3 socks5.port=1081

Use "kurctctl config settings" to list every editable key and its current value.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			updates := make([]*kurclv1.ConfigFieldUpdate, 0, len(args))
			for _, arg := range args {
				key, value, ok := strings.Cut(arg, "=")
				if !ok || strings.TrimSpace(key) == "" {
					return fmt.Errorf("invalid setting %q: expected key=value", arg)
				}
				updates = append(updates, &kurclv1.ConfigFieldUpdate{
					Key:   strings.TrimSpace(key),
					Value: strings.TrimSpace(value),
				})
			}
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.UpdateConfig(ctx, expectedRevision, updates)
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "saved=%t revision=%d apply_state=%s\n",
					response.GetSaved(), response.GetRevision(), applyStateName(response.GetApplyState()))
				for _, warning := range response.GetWarnings() {
					fmt.Fprintf(cmd.ErrOrStderr(), "# %s\n", sanitizeLine(warning))
				}
				if len(response.GetRestartRequired()) > 0 {
					fmt.Fprintf(cmd.ErrOrStderr(), "# restart kurcld to apply: %s\n",
						sanitizeLine(strings.Join(response.GetRestartRequired(), ", ")))
				}
				return nil
			})
		},
	}
	cmd.Flags().Uint64Var(&expectedRevision, "expected-revision", 0,
		"reject the save when the daemon's configuration revision differs (0 skips the check)")
	return cmd
}

func newConfigSettingsCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "settings",
		Short: "List editable settings and their current values",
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
				w := cmd.OutOrStdout()
				for _, category := range response.GetCategories() {
					fmt.Fprintf(w, "[%s]\n", sanitizeLine(category.GetLabel()))
					for _, field := range category.GetFields() {
						value := field.GetValue()
						if field.GetSecret() && value != "" {
							value = "<configured; redacted>"
						}
						suffix := ""
						if field.GetReadOnly() {
							suffix = " (read-only)"
						}
						fmt.Fprintf(w, "  %-40s = %s%s\n", field.GetKey(), sanitizeLine(value), suffix)
					}
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "# revision %d; set a value with: kurctctl config set key=value\n", response.GetRevision())
				return nil
			})
		},
	}
}

func applyStateName(state kurclv1.ConfigApplyState) string {
	name := strings.TrimPrefix(state.String(), "CONFIG_APPLY_STATE_")
	if name == "" {
		return "UNKNOWN"
	}
	return name
}
