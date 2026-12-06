package cli

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/durationpb"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
)

func newLogsCommand(opts *Options, socketPath *string) *cobra.Command {
	var follow bool
	var level string
	var source string
	var buffer uint32
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Show daemon and core logs",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			minLevel, err := parseLogLevel(level)
			if err != nil {
				return &ExitError{Code: 2, Err: err}
			}
			request := &kurclv1.WatchLogsRequest{
				MinLevel:    minLevel,
				Source:      source,
				Follow:      follow,
				BufferLines: buffer,
			}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				stream, err := api.WatchLogs(cmd.Context(), request)
				if err != nil {
					return err
				}
				defer stream.Close()
				for {
					entry, recvErr := stream.Recv()
					if errors.Is(recvErr, io.EOF) {
						return nil
					}
					if recvErr != nil {
						return recvErr
					}
					if jsonFlag(cmd) {
						if err := writeJSON(cmd, entry); err != nil {
							return err
						}
						continue
					}
					line := fmt.Sprintf("%s %-5s %-10s %s",
						formatTimestamp(entry.GetAt()), logLevelLabel(entry.GetLevel()), sanitizeLine(entry.GetSource()), sanitizeLine(entry.GetMessage()))
					if fields := entry.GetFields(); len(fields) > 0 {
						keys := make([]string, 0, len(fields))
						for key := range fields {
							keys = append(keys, key)
						}
						sort.Strings(keys)
						parts := make([]string, 0, len(keys))
						for _, key := range keys {
							parts = append(parts, sanitizeLine(key)+"="+sanitizeLine(fields[key]))
						}
						line += " " + strings.Join(parts, " ")
					}
					fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(line))
				}
			})
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow new log entries")
	cmd.Flags().StringVar(&level, "level", "", "minimum level: debug, info, warn or error")
	cmd.Flags().StringVar(&source, "source", "", "filter by source")
	cmd.Flags().Uint32Var(&buffer, "buffer", 100, "number of buffered lines to replay")
	return cmd
}

func newTrafficCommand(opts *Options, socketPath *string) *cobra.Command {
	var interval time.Duration
	cmd := &cobra.Command{
		Use:   "traffic",
		Short: "Stream live traffic samples",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if interval <= 0 {
				interval = time.Second
			}
			request := &kurclv1.WatchTrafficRequest{Interval: durationpb.New(interval)}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				stream, err := api.WatchTraffic(cmd.Context(), request)
				if err != nil {
					return err
				}
				defer stream.Close()
				for {
					sample, recvErr := stream.Recv()
					if errors.Is(recvErr, io.EOF) {
						return nil
					}
					if recvErr != nil {
						return recvErr
					}
					if jsonFlag(cmd) {
						if err := writeJSON(cmd, sample); err != nil {
							return err
						}
						continue
					}
					fmt.Fprintf(cmd.OutOrStdout(), "%s up=%s down=%s active=%d\n",
						formatTimestamp(sample.GetAt()), formatBytes(sample.GetUpBytes()),
						formatBytes(sample.GetDownBytes()), sample.GetActiveConnections())
				}
			})
		},
	}
	cmd.Flags().DurationVar(&interval, "interval", time.Second, "sampling interval")
	return cmd
}

func parseLogLevel(value string) (kurclv1.LogLevel, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return kurclv1.LogLevel_LOG_LEVEL_UNSPECIFIED, nil
	case "debug":
		return kurclv1.LogLevel_LOG_LEVEL_DEBUG, nil
	case "info":
		return kurclv1.LogLevel_LOG_LEVEL_INFO, nil
	case "warn", "warning":
		return kurclv1.LogLevel_LOG_LEVEL_WARN, nil
	case "error":
		return kurclv1.LogLevel_LOG_LEVEL_ERROR, nil
	default:
		return kurclv1.LogLevel_LOG_LEVEL_UNSPECIFIED, fmt.Errorf("unknown log level %q", value)
	}
}
