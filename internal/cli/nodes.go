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

func newNodesCommand(opts *Options, socketPath *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "nodes",
		Aliases: []string{"node"},
		Short:   "Manage proxy nodes",
		Args:    positional(cobra.NoArgs),
	}
	cmd.AddCommand(
		newNodesListCommand(opts, socketPath),
		newNodesShowCommand(opts, socketPath),
		newNodesAddCommand(opts, socketPath),
		newNodesTestCommand(opts, socketPath),
		newNodesDiagnoseCommand(opts, socketPath),
		newNodesSelectCommand(opts, socketPath),
		newNodesEnableCommand(opts, socketPath, true),
		newNodesEnableCommand(opts, socketPath, false),
	)
	return cmd
}

func newNodesListCommand(opts *Options, socketPath *string) *cobra.Command {
	var includeDisabled bool
	var search string
	var subscriptionID string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List nodes",
		Args:  positional(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			request := &kurclv1.ListNodesRequest{
				IncludeDisabled: includeDisabled,
				Search:          search,
				SubscriptionId:  subscriptionID,
			}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				response, err := api.ListNodes(cmd.Context(), request)
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				table := newTable(cmd.OutOrStdout())
				fmt.Fprintln(table, "ID\tNAME\tPROTOCOL\tTRANSPORT\tHEALTH\tPING\tLAST CHECK\tACTIVE\tENABLED")
				for _, node := range response.GetNodes() {
					fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%t\t%t\n",
						shortID(node.GetId()), sanitizeLine(node.GetName()),
						protocolLabel(node.GetProtocol()), transportLabel(node.GetTransport()),
						healthLabel(node.GetHealth()), formatLatency(node.GetLatencyMs()),
						formatTimestamp(node.GetLastChecked()), node.GetActive(), node.GetEnabled())
				}
				return table.Flush()
			})
		},
	}
	cmd.Flags().BoolVar(&includeDisabled, "all", false, "include disabled and out-of-pool nodes")
	cmd.Flags().StringVar(&search, "search", "", "search names and servers")
	cmd.Flags().StringVar(&subscriptionID, "subscription", "", "filter by subscription id")
	return cmd
}

func newNodesShowCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Show node details",
		Args:  positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireArg(args, "node id"); err != nil {
				return err
			}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				response, err := api.GetNode(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				printNodeDetail(cmd.OutOrStdout(), response.GetNode())
				return nil
			})
		},
	}
}

func newNodesAddCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "add <uri>",
		Short: "Import one node from a proxy URI",
		Args:  positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireArg(args, "uri"); err != nil {
				return err
			}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				response, err := api.AddNode(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, response)
				}
				node := response.GetNode()
				fmt.Fprintf(cmd.OutOrStdout(), "added node %s (%s) protocol=%s transport=%s\n",
					shortID(node.GetId()), sanitizeLine(node.GetName()), protocolLabel(node.GetProtocol()), transportLabel(node.GetTransport()))
				return nil
			})
		},
	}
}

func newNodesTestCommand(opts *Options, socketPath *string) *cobra.Command {
	var all bool
	var checks []string
	cmd := &cobra.Command{
		Use:   "test <id> | --all",
		Short: "Test one or all nodes",
		Args:  positional(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && len(args) > 0 {
				return &ExitError{Code: 2, Err: errors.New("use either <id> or --all, not both")}
			}
			if !all && len(args) == 0 {
				return &ExitError{Code: 2, Err: errors.New("node id or --all is required")}
			}
			request := &kurclv1.TestNodesRequest{}
			if all {
				request.Target = &kurclv1.TestNodesRequest_All{All: true}
			} else {
				request.Target = &kurclv1.TestNodesRequest_NodeId{NodeId: args[0]}
			}
			for _, check := range checks {
				switch strings.ToLower(strings.TrimSpace(check)) {
				case "vpn_connect":
					request.Checks = append(request.Checks, kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT)
				case "fallback_connect":
					request.Checks = append(request.Checks, kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT)
				case "ping":
					request.Checks = append(request.Checks, kurclv1.CheckType_CHECK_TYPE_PING)
				default:
					return &ExitError{Code: 2, Err: fmt.Errorf("unknown check %q", check)}
				}
			}
			ctx, cancel := streamingContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				stream, err := api.TestNodes(ctx, request)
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
						printTestEvent(cmd, event)
					}
					if event.GetError() != "" {
						failed = true
					}
				}
				if failed {
					return &ExitError{Code: 4, Err: errors.New("one or more node checks failed")}
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "test every enabled node")
	cmd.Flags().StringSliceVar(&checks, "check", nil, "checks to run: vpn_connect,fallback_connect,ping (default all)")
	return cmd
}

func newNodesDiagnoseCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "diagnose <id>",
		Short: "Run a DIRECT endpoint/SNI diagnostic for one node",
		Long: "Run an actual curl-style DIRECT endpoint/SNI diagnostic for one stored node.\n" +
			"It works while the proxy core is stopped and does not determine proxy health.\n" +
			"REALITY, proxy credentials, tunnel ALPN and certificate pins are not tested;\n" +
			"the website certificate uses the system CA store.",
		Args: positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireArg(args, "node id"); err != nil {
				return err
			}
			ctx, cancel := streamingContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				diagnostics, ok := api.(client.EndpointDiagnosticAPI)
				if !ok {
					return &ExitError{Code: 4, Err: errors.New("this daemon/client does not support endpoint diagnostics")}
				}
				stream, err := diagnostics.DiagnoseEndpoint(ctx, &kurclv1.DiagnoseEndpointRequest{NodeId: args[0]})
				if err != nil {
					return err
				}
				defer stream.Close()
				json := jsonFlag(cmd)
				if !json {
					printEndpointDiagnosticHeader(cmd.OutOrStdout())
				}
				for {
					event, recvErr := stream.Recv()
					if errors.Is(recvErr, io.EOF) {
						return nil
					}
					if recvErr != nil {
						return recvErr
					}
					if json {
						if err := writeJSON(cmd, event); err != nil {
							return err
						}
						continue
					}
					printEndpointDiagnosticEvent(cmd.OutOrStdout(), event)
				}
			})
		},
	}
}

func printEndpointDiagnosticHeader(out io.Writer) {
	fmt.Fprintln(out, "Endpoint/SNI diagnostic — DIRECT; does not determine proxy health.")
	fmt.Fprintln(out, "Not tested: REALITY, proxy credentials, tunnel ALPN and certificate pins. Website TLS uses the system CA store.")
	fmt.Fprintln(out)
}

func printEndpointDiagnosticEvent(out io.Writer, event *kurclv1.EndpointDiagnosticEvent) {
	if event == nil {
		return
	}
	if final := event.GetFinal(); final != nil {
		printEndpointDiagnosticFinal(out, final)
		return
	}
	line := fmt.Sprintf("[%s %s %s:%d %s] %s",
		endpointSchemeLabel(event.GetScheme()), endpointStageLabel(event.GetStage()),
		sanitizeLine(event.GetAddress()), event.GetPort(),
		diagnosticDuration(event.GetElapsed()), sanitizeLine(event.GetText()))
	if event.HttpStatus != nil {
		line += fmt.Sprintf(" status=%d", *event.HttpStatus)
	}
	fmt.Fprintln(out, strings.TrimSpace(line))
}

func printEndpointDiagnosticFinal(out io.Writer, final *kurclv1.EndpointDiagnosticResult) {
	fmt.Fprintf(out, "Node: %s (%s)\n", shortID(final.GetNodeId()), sanitizeLine(final.GetName()))
	if final.GetUnavailable() {
		fmt.Fprintf(out, "Unavailable: %s\n", sanitizeLine(final.GetUnavailableReason()))
	}
	if final.GetResolveError() != "" {
		fmt.Fprintf(out, "Resolve error: %s\n", sanitizeLine(final.GetResolveError()))
	}
	if len(final.GetAddresses()) > 0 {
		fmt.Fprintf(out, "Resolved endpoint addresses: %s\n", sanitizeLine(strings.Join(final.GetAddresses(), ", ")))
	}
	if flags := diagnosticFlags(final.GetCanceled(), final.GetTimedOut(), final.GetTruncated()); flags != "" {
		fmt.Fprintf(out, "Diagnostic flags:%s\n", flags)
	}
	for _, scheme := range []kurclv1.EndpointDiagnosticScheme{
		kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS,
		kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP,
	} {
		attempts := attemptsForScheme(final.GetAttempts(), scheme)
		if len(attempts) == 0 {
			continue
		}
		fmt.Fprintf(out, "%s summary: %s\n", endpointSchemeLabel(scheme), diagnosticSummary(attempts))
	}
	for _, attempt := range final.GetAttempts() {
		scheme := endpointSchemeLabel(attempt.GetScheme())
		urlScheme := strings.ToLower(scheme)
		target := fmt.Sprintf("%s://%s:%d", urlScheme, sanitizeLine(final.GetName()), attempt.GetPort())
		line := fmt.Sprintf("%s %s -> %s:%d: %s", scheme, target,
			sanitizeLine(attempt.GetAddress()), attempt.GetPort(), endpointStageLabel(attempt.GetOutcome()))
		if attempt.HttpStatus != nil {
			line += fmt.Sprintf(" status=%d", *attempt.HttpStatus)
		}
		line += fmt.Sprintf(" exit=%d elapsed=%s", attempt.GetExitCode(), diagnosticDuration(attempt.GetElapsed()))
		if attempt.GetError() != "" {
			line += " error=" + sanitizeLine(attempt.GetError())
		}
		line += diagnosticAttemptTimings(attempt)
		line += diagnosticFlags(attempt.GetCanceled(), attempt.GetTimedOut(), attempt.GetTruncated())
		fmt.Fprintln(out, line)
	}
	if len(final.GetAttempts()) == 0 && !final.GetUnavailable() && final.GetResolveError() == "" {
		fmt.Fprintln(out, "No diagnostic attempts were performed.")
	}
	fmt.Fprintf(out, "Elapsed: %s\n", diagnosticDuration(final.GetElapsed()))
}

func attemptsForScheme(attempts []*kurclv1.EndpointDiagnosticAttempt, scheme kurclv1.EndpointDiagnosticScheme) []*kurclv1.EndpointDiagnosticAttempt {
	out := make([]*kurclv1.EndpointDiagnosticAttempt, 0, len(attempts))
	for _, attempt := range attempts {
		if attempt.GetScheme() == scheme {
			out = append(out, attempt)
		}
	}
	return out
}

func diagnosticSummary(attempts []*kurclv1.EndpointDiagnosticAttempt) string {
	if len(attempts) == 0 {
		return "not attempted"
	}
	parts := make([]string, 0, len(attempts))
	for _, attempt := range attempts {
		if attempt.HttpStatus != nil {
			parts = append(parts, fmt.Sprintf("%s status=%d", sanitizeLine(attempt.GetAddress()), *attempt.HttpStatus))
			continue
		}
		part := fmt.Sprintf("%s failed at %s", sanitizeLine(attempt.GetAddress()), endpointStageLabel(attempt.GetOutcome()))
		if attempt.GetError() != "" {
			part += ": " + sanitizeLine(attempt.GetError())
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "; ")
}

func diagnosticAttemptTimings(attempt *kurclv1.EndpointDiagnosticAttempt) string {
	var parts []string
	for _, timing := range []struct {
		name  string
		value *durationpb.Duration
	}{
		{"name", attempt.GetNameLookup()},
		{"connect", attempt.GetConnect()},
		{"tls", attempt.GetTlsHandshake()},
		{"first_byte", attempt.GetFirstByte()},
	} {
		if timing.value == nil || timing.value.AsDuration() == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%s", timing.name, diagnosticDuration(timing.value)))
	}
	if len(parts) == 0 {
		return ""
	}
	return " timings " + strings.Join(parts, " ")
}

func diagnosticFlags(canceled, timedOut, truncated bool) string {
	var flags []string
	if canceled {
		flags = append(flags, "canceled")
	}
	if timedOut {
		flags = append(flags, "timed_out")
	}
	if truncated {
		flags = append(flags, "truncated")
	}
	if len(flags) == 0 {
		return ""
	}
	return " " + strings.Join(flags, ",")
}

func diagnosticDuration(value *durationpb.Duration) string {
	if value == nil {
		return "-"
	}
	return value.AsDuration().Round(time.Millisecond).String()
}

func endpointSchemeLabel(scheme kurclv1.EndpointDiagnosticScheme) string {
	switch scheme {
	case kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS:
		return "HTTPS"
	case kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP:
		return "HTTP"
	default:
		return "ENDPOINT"
	}
}

func endpointStageLabel(stage kurclv1.EndpointDiagnosticStage) string {
	switch stage {
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESOLVE:
		return "resolve"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TCP:
		return "tcp"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS:
		return "tls"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_REQUEST:
		return "request"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESPONSE:
		return "response"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE:
		return "complete"
	default:
		return "unknown"
	}
}

func newNodesSelectCommand(opts *Options, socketPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "select <id>",
		Short: "Select and confirm a node as the active route",
		Args:  positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireArg(args, "node id"); err != nil {
				return err
			}
			ctx, cancel := unaryContext(cmd.Context())
			defer cancel()
			return opts.withAPI(ctx, *socketPath, func(api client.API) error {
				response, err := api.SelectNode(ctx, args[0])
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

func newNodesEnableCommand(opts *Options, socketPath *string, enable bool) *cobra.Command {
	name := "enable"
	short := "Enable a node"
	if !enable {
		name = "disable"
		short = "Disable a node"
	}
	return &cobra.Command{
		Use:   name + " <id>",
		Short: short,
		Args:  positional(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireArg(args, "node id"); err != nil {
				return err
			}
			return opts.withAPI(cmd.Context(), *socketPath, func(api client.API) error {
				var node *kurclv1.NodeSummary
				var err error
				if enable {
					response, callErr := api.EnableNode(cmd.Context(), args[0])
					if callErr == nil {
						node = response.GetNode()
					}
					err = callErr
				} else {
					response, callErr := api.DisableNode(cmd.Context(), args[0])
					if callErr == nil {
						node = response.GetNode()
					}
					err = callErr
				}
				if err != nil {
					return err
				}
				if jsonFlag(cmd) {
					return writeJSON(cmd, node)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s node %s (%s) enabled=%t\n", name+"d", shortID(node.GetId()), sanitizeLine(node.GetName()), node.GetEnabled())
				return nil
			})
		},
	}
}

func printNodeDetail(out io.Writer, detail *kurclv1.NodeDetail) {
	if detail == nil {
		fmt.Fprintln(out, "node not found")
		return
	}
	summary := detail.GetSummary()
	fmt.Fprintf(out, "ID:           %s\n", sanitizeLine(summary.GetId()))
	fmt.Fprintf(out, "Name:         %s\n", sanitizeLine(summary.GetName()))
	fmt.Fprintf(out, "Enabled:      %t\n", summary.GetEnabled())
	fmt.Fprintf(out, "Active:       %t\n", summary.GetActive())
	fmt.Fprintf(out, "Protocol:     %s / %s / %s\n", protocolLabel(summary.GetProtocol()), transportLabel(summary.GetTransport()), securityLabel(summary.GetSecurity()))
	fmt.Fprintf(out, "Server:       %s:%d\n", sanitizeLine(summary.GetServer()), summary.GetPort())
	fmt.Fprintf(out, "Health:       %s %s\n", healthLabel(summary.GetHealth()), sanitizeLine(summary.GetHealthReason()))
	fmt.Fprintf(out, "Ping:         %s\n", formatLatency(summary.GetLatencyMs()))
	fmt.Fprintf(out, "Last check:   %s\n", formatTimestamp(summary.GetLastChecked()))
	if len(summary.GetSourceIds()) > 0 {
		fmt.Fprintf(out, "Sources:      %s\n", sanitizeLine(strings.Join(summary.GetSourceIds(), ", ")))
	}
	for _, warning := range summary.GetWarnings() {
		fmt.Fprintf(out, "Warning:      %s\n", sanitizeLine(warning))
	}
	if connection := detail.GetConnection(); connection != nil {
		fmt.Fprintln(out)
		fmt.Fprintf(out, "SNI:          %s\n", sanitizeLine(connection.GetServerName()))
		fmt.Fprintf(out, "ALPN:         %s\n", sanitizeLine(strings.Join(connection.GetAlpn(), ", ")))
		fmt.Fprintf(out, "Fingerprint:  %s\n", sanitizeLine(connection.GetFingerprint()))
		fmt.Fprintf(out, "Insecure:     %t\n", connection.GetAllowInsecure())
		if connection.GetTransportHost() != "" || connection.GetTransportPath() != "" || connection.GetTransportMode() != "" {
			fmt.Fprintf(out, "Transport:    host=%s path=%s mode=%s\n",
				sanitizeLine(connection.GetTransportHost()), sanitizeLine(connection.GetTransportPath()), sanitizeLine(connection.GetTransportMode()))
		}
		if connection.GetRealityPublicKey() != "" {
			fmt.Fprintf(out, "REALITY:      key=%s short_id=%s\n", sanitizeLine(connection.GetRealityPublicKey()), sanitizeLine(connection.GetRealityShortId()))
		}
		for _, option := range connection.GetProtocolOptions() {
			fmt.Fprintf(out, "Option:       %s=%s\n", sanitizeLine(option.GetKey()), sanitizeLine(option.GetValue()))
		}
	}
	if checks := detail.GetChecks(); len(checks) > 0 {
		fmt.Fprintln(out)
		table := newTable(out)
		fmt.Fprintln(table, "CHECK\tSTATE\tLATENCY\tSTATUS\tTARGET\tDETAIL")
		for _, check := range checks {
			fmt.Fprintf(table, "%s\t%s\t%s\t%d\t%s\t%s\n",
				checkLabel(check.GetCheck()), healthLabel(check.GetState()), formatLatency(check.GetLatencyMs()),
				check.GetStatusCode(), sanitizeLine(check.GetTarget()), sanitizeLine(check.GetFailureReason()))
		}
		_ = table.Flush()
	}
}

func printTestEvent(cmd *cobra.Command, event *kurclv1.TestEvent) {
	out := cmd.OutOrStdout()
	progress := event.GetProgress()
	line := fmt.Sprintf("test %s %s: %d/%d", shortID(event.GetNodeId()), checkLabel(event.GetCheck()), progress.GetCompleted(), progress.GetTotal())
	if result := event.GetResult(); result != nil {
		line += fmt.Sprintf(" state=%s latency=%s status=%d", healthLabel(result.GetState()), formatLatency(result.GetLatencyMs()), result.GetStatusCode())
		if result.GetFailureReason() != "" {
			line += " failure=" + sanitizeLine(result.GetFailureReason())
		}
	}
	if event.GetError() != "" {
		line += " error=" + sanitizeLine(event.GetError())
	}
	if event.GetDone() {
		line += " done"
	}
	fmt.Fprintln(out, strings.TrimSpace(line))
}
