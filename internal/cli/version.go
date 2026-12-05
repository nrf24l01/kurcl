package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newVersionCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show curclctl version",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := struct {
				Version string `json:"version"`
				Commit  string `json:"commit,omitempty"`
				Date    string `json:"date,omitempty"`
			}{Version: opts.Version, Commit: opts.Commit, Date: opts.Date}
			if jsonFlag(cmd) {
				return writeJSONValue(cmd, info)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "curclctl %s", info.Version)
			if info.Commit != "" {
				fmt.Fprintf(cmd.OutOrStdout(), " (%s)", info.Commit)
			}
			if info.Date != "" {
				fmt.Fprintf(cmd.OutOrStdout(), " %s", info.Date)
			}
			fmt.Fprintln(cmd.OutOrStdout())
			return nil
		},
	}
}
