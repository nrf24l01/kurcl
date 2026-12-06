package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/durationpb"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
)

func newSubscriptionCommand(opts *Options, socketPath *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sub",
		Short: "Manage subscription sources",
		Args:  positional(cobra.NoArgs),
	}
	cmd.AddCommand(
		newSubListCommand(opts, socketPath),
		newSubAddCommand(opts, socketPath),
		newSubRemoveCommand(opts, socketPath),
		newSubEnableCommand(opts, socketPath, true),
		newSubEnableCommand(opts, socketPath, false),
		newSubRefreshCommand(opts, socketPath),
	)
	return cmd
}

func newSubListCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List subscriptions",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				response, err := api.ListSubscriptions(cmd.Context())
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				table := newTable(cmd.OutOrStdout())
				fmt.Fprintln(table, "ID\tNAME\tENABLED\tNODES\tLAST REFRESH\tINTERVAL\tURL\tERROR")
				for _, sub := range response.GetSubscriptions() {
					fmt.Fprintf(table, "%s\t%s\t%t\t%d\t%s\t%s\t%s\t%s\n",
						sanitizeLine(sub.GetId()), sanitizeLine(sub.GetName()), sub.GetEnabled(), sub.GetNodeCount(),
						formatTimestamp(sub.GetLastRefresh()),
						formatDuration(sub.GetRefreshInterval().AsDuration()),
						sanitizeLine(sub.GetRedactedUrl()), sanitizeLine(sub.GetLastError()))
				}
				return table.Flush()
			})
		},
	}
}

func newSubAddCommand(opts *Options, socketPath *string) *cobra.Command {
	var name string
	var refreshInterval time.Duration
	cmd := &cobra.Command{
		Use:   "add <url>",
		Short: "Add a subscription source",
		Args:  positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireArg(args, "url"); err != nil {
				return err
			}
			request := &kurclv1.AddSubscriptionRequest{Url: args[0], Name: name}
			if refreshInterval > 0 {
				request.RefreshInterval = durationpb.New(refreshInterval)
			}
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.AddSubscription(ctx, request)
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				sub := response.GetSubscription()
				fmt.Fprintf(cmd.OutOrStdout(), "added subscription %s (%s), imported %d node(s)\n",
					sanitizeLine(sub.GetId()), sanitizeLine(sub.GetName()), response.GetImportedNodes())
				if sub.GetLastError() != "" {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", sanitizeLine(sub.GetLastError()))
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "display name")
	cmd.Flags().DurationVar(&refreshInterval, "refresh-interval", 0, "refresh interval (for example 6h)")
	return cmd
}

func newSubRemoveCommand(opts *Options, socketPath *string) *cobra.Command {
	var keepManual bool
	cmd := &cobra.Command{
		Use:   "remove <id>",
		Short: "Remove a subscription source",
		Args:  positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireArg(args, "subscription id"); err != nil {
				return err
			}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				response, err := api.RemoveSubscription(cmd.Context(), &kurclv1.RemoveSubscriptionRequest{
					SubscriptionId:  args[0],
					KeepManualNodes: keepManual,
				})
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "removed=%t removed_nodes=%d\n", response.GetRemoved(), response.GetRemovedNodes())
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&keepManual, "keep-manual-nodes", true, "keep manually imported nodes")
	return cmd
}

func newSubEnableCommand(opts *Options, socketPath *string, enable bool) *cobra.Command {
	name := "enable"
	short := "Enable a subscription source"
	if !enable {
		name = "disable"
		short = "Disable a subscription source"
	}
	return &cobra.Command{
		Use:   name + " <id>",
		Short: short,
		Args:  positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireArg(args, "subscription id"); err != nil {
				return err
			}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				var sub *kurclv1.Subscription
				var err error
				if enable {
					response, callErr := api.EnableSubscription(cmd.Context(), args[0])
					if callErr == nil {
						sub = response.GetSubscription()
					}
					err = callErr
				} else {
					response, callErr := api.DisableSubscription(cmd.Context(), args[0])
					if callErr == nil {
						sub = response.GetSubscription()
					}
					err = callErr
				}
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, sub)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s subscription %s (%s) enabled=%t\n",
					name+"d", sanitizeLine(sub.GetId()), sanitizeLine(sub.GetName()), sub.GetEnabled())
				return nil
			})
		},
	}
}

func newSubRefreshCommand(opts *Options, socketPath *string) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "refresh <id> | --all",
		Short: "Refresh one or all subscription sources",
		Args:  positional(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && len(args) > 0 {
				return &ExitError{Code: 2, Err: errors.New("use either <id> or --all, not both")}
			}
			if !all && len(args) == 0 {
				return &ExitError{Code: 2, Err: errors.New("subscription id or --all is required")}
			}
			request := &kurclv1.RefreshSubscriptionsRequest{}
			if all {
				request.Target = &kurclv1.RefreshSubscriptionsRequest_All{All: true}
			} else {
				request.Target = &kurclv1.RefreshSubscriptionsRequest_SubscriptionId{SubscriptionId: args[0]}
			}
			ctx, cancel := streamingContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				stream, err := api.RefreshSubscriptions(ctx, request)
				if err != nil {
					return err
				}
				defer stream.Close()
				failed := false
				for {
					event, recvErr := stream.Recv()
					if errors.Is(recvErr, io.EOF) {
						break
					}
					if recvErr != nil {
						return recvErr
					}
					if jsonFlag(cmd) {
						if err := writeJSON(cmd, event); err != nil {
							return err
						}
					} else {
						printRefreshEvent(cmd, event)
					}
					if event.GetError() != "" {
						failed = true
					}
				}
				if failed {
					return &ExitError{Code: 4, Err: errors.New("one or more subscriptions failed to refresh")}
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "refresh every enabled subscription")
	return cmd
}

func printRefreshEvent(cmd *cobra.Command, event *kurclv1.RefreshEvent) {
	out := cmd.OutOrStdout()
	progress := event.GetProgress()
	line := fmt.Sprintf("refresh %s: %d/%d", sanitizeLine(event.GetSubscriptionId()), progress.GetCompleted(), progress.GetTotal())
	if event.GetSubscription() != nil {
		sub := event.GetSubscription()
		line += fmt.Sprintf(" nodes=%d enabled=%t", sub.GetNodeCount(), sub.GetEnabled())
	}
	if event.GetError() != "" {
		line += " error=" + sanitizeLine(event.GetError())
	}
	if event.GetDone() {
		line += " done"
	}
	fmt.Fprintln(out, strings.TrimSpace(line))
}
