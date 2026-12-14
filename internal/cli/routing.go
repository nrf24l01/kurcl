package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/pkg/client"
)

func newRoutingCommand(opts *Options, socketPath *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "routing",
		Short: "Show or change the persistent production routing mode",
		Args:  positional(cobra.NoArgs),
	}
	cmd.AddCommand(
		newRoutingShowCommand(opts, socketPath),
		newRoutingSetCommand(opts, socketPath),
	)
	return cmd
}

func newRoutingShowCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show configured and effective routing policy",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				status, err := api.Status(cmd.Context())
				if err != nil {
					return err
				}
				routing := status.GetRouting()
				if jsonFlag(cmd) {
					return writeJSON(cmd, routing)
				}
				printRoutingStatus(cmd.OutOrStdout(), routing)
				return nil
			})
		},
	}
}

func newRoutingSetCommand(opts *Options, socketPath *string) *cobra.Command {
	var nodeID string
	var expectedGeneration uint64
	cmd := &cobra.Command{
		Use:   "set auto|pin|spread",
		Short: "Apply a persistent routing mode",
		Long: "Apply a persistent routing mode by outcome: auto (auto-switch to a " +
			"working proxy when one dies, also accepted: sticky), pin (always one node, " +
			"also accepted: single; requires --node <id>), or spread (round-robin new " +
			"connections, also accepted: balancer). " +
			"The daemon applies changes live and never reloads the core.",
		Args: positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode, err := routeModeFromCLI(args[0])
			if err != nil {
				return &ExitError{Code: 2, Err: err}
			}
			if mode == kurclv1.RouteMode_ROUTE_MODE_SINGLE && strings.TrimSpace(nodeID) == "" {
				return &ExitError{Code: 2, Err: errors.New("--node is required for single mode")}
			}
			if mode != kurclv1.RouteMode_ROUTE_MODE_SINGLE && strings.TrimSpace(nodeID) != "" {
				return &ExitError{Code: 2, Err: errors.New("--node is only valid for single mode")}
			}
			request := &kurclv1.SetRoutingPolicyRequest{Mode: mode}
			if mode == kurclv1.RouteMode_ROUTE_MODE_SINGLE {
				value := nodeID
				request.PinnedNodeId = &value
			}
			if expectedGeneration != 0 {
				value := expectedGeneration
				request.ExpectedGeneration = &value
			}
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				routingAPI, ok := api.(client.RoutingAPI)
				if !ok {
					return &ExitError{Code: 4, Err: errors.New("this daemon/client does not support routing policy control")}
				}
				response, err := routingAPI.SetRoutingPolicy(ctx, request)
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				printRoutingStatus(cmd.OutOrStdout(), response.GetRouting())
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&nodeID, "node", "", "node id to pin (required for single mode)")
	cmd.Flags().Uint64Var(&expectedGeneration, "expected-generation", 0, "reject the change if the configured generation differs (stale-client guard)")
	return cmd
}

func routeModeFromCLI(value string) (kurclv1.RouteMode, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "sticky", "auto":
		return kurclv1.RouteMode_ROUTE_MODE_STICKY, nil
	case "single", "pin", "pinned":
		return kurclv1.RouteMode_ROUTE_MODE_SINGLE, nil
	case "balancer", "balance", "round-robin", "roundrobin", "round_robin", "spread":
		return kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN, nil
	default:
		return kurclv1.RouteMode_ROUTE_MODE_UNSPECIFIED, fmt.Errorf("unknown routing mode %q (want auto, pin or spread)", value)
	}
}

func printRoutingStatus(out io.Writer, routing *kurclv1.RoutingStatus) {
	if routing == nil {
		fmt.Fprintln(out, "Routing:      unsupported")
		return
	}
	fmt.Fprintf(out, "Configured:   %s\n", routeModeLabel(routing.GetConfiguredMode()))
	fmt.Fprintf(out, "Effective:    %s\n", routeModeLabel(routing.GetEffectiveMode()))
	fmt.Fprintf(out, "State:        %s\n", routeStateLabel(routing.GetState()))
	fmt.Fprintf(out, "Generation:   %d", routing.GetGeneration())
	if routing.GetEffectiveGeneration() != 0 {
		fmt.Fprintf(out, " (effective %d)", routing.GetEffectiveGeneration())
	}
	fmt.Fprintln(out)
	if pin := routing.GetPinnedNodeId(); pin != "" {
		fmt.Fprintf(out, "Pinned:       %s\n", sanitizeLine(pin))
	}
	if active := routing.GetActiveNodeId(); active != "" {
		fmt.Fprintf(out, "Active:       %s\n", sanitizeLine(active))
	}
	if members := routing.GetBalancedMemberIds(); len(members) > 0 {
		fmt.Fprintf(out, "Members:      %s\n", sanitizeLine(strings.Join(members, ", ")))
	}
	if modes := routing.GetSupportedModes(); len(modes) > 0 {
		labels := make([]string, 0, len(modes))
		for _, mode := range modes {
			labels = append(labels, routeModeLabel(mode))
		}
		fmt.Fprintf(out, "Supported:    %s\n", strings.Join(labels, ", "))
	}
	fmt.Fprintf(out, "Live changes: %t\n", routing.GetLiveMembership())
	if reason := routing.GetReason(); reason != nil && reason.GetMessage() != "" {
		fmt.Fprintf(out, "Reason:       %s\n", sanitizeLine(reason.GetMessage()))
	}
	if !routing.GetSupported() && routing.GetCapabilityReason() != "" {
		fmt.Fprintf(out, "Unavailable:  %s\n", sanitizeLine(routing.GetCapabilityReason()))
	}
}

// routeModeLabel names the mode by its outcome, matching the TUI vocabulary.
func routeModeLabel(mode kurclv1.RouteMode) string {
	switch mode {
	case kurclv1.RouteMode_ROUTE_MODE_STICKY:
		return "auto-switch"
	case kurclv1.RouteMode_ROUTE_MODE_SINGLE:
		return "pinned"
	case kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN:
		return "round-robin"
	default:
		return enumLabel(mode, "ROUTE_MODE_")
	}
}

func routeStateLabel(state kurclv1.RouteApplyState) string {
	return enumLabel(state, "ROUTE_APPLY_STATE_")
}
