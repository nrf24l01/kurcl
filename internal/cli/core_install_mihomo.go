package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nrf24l01/kurcl/internal/mihomoinstall"
)

// installMihomo is a package-level seam so CLI tests can avoid network access.
var installMihomo = mihomoinstall.Install

func newCoreInstallMihomoCommand() *cobra.Command {
	var (
		dir   string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "install-mihomo",
		Short: "Download and install the pinned Mihomo binary",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			result, err := installMihomo(cmd.Context(), mihomoinstall.Options{Dir: dir, Force: force})
			if err != nil {
				return err
			}
			if jsonFlag(cmd) {
				return writeJSONValue(cmd, result)
			}
			out := cmd.OutOrStdout()
			if result.AlreadyInstalled {
				fmt.Fprintf(out, "mihomo %s already installed at %s\n", result.Version, sanitizeLine(result.Path))
				return nil
			}
			fmt.Fprintf(out, "installed mihomo %s at %s\n", result.Version, sanitizeLine(result.Path))
			fmt.Fprintf(out, "Set core.binary to %s and restart the daemon.\n", sanitizeLine(result.Path))
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "installation directory (default ~/.local/bin)")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing mihomo binary")
	return cmd
}
