package app

import (
	"github.com/Technik12345/kurcl/internal/daemon"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

// endpointDiagnosticEventFromDaemon converts the daemon-owned neutral event to
// the frozen RPC contract. Slices and status pointers are copied so neither side
// can mutate the other's view.
func endpointDiagnosticEventFromDaemon(event daemon.EndpointDiagnosticEvent) contract.EndpointDiagnosticEvent {
	converted := contract.EndpointDiagnosticEvent{
		NodeID:  string(event.NodeID),
		Scheme:  string(event.Scheme),
		Stage:   string(event.Stage),
		Address: event.Address,
		Port:    uint32(event.Port),
		Text:    event.Text,
		Elapsed: event.Elapsed,
		Status:  copyInt(event.Status),
	}
	if event.Final != nil {
		final := endpointDiagnosticResultFromDaemon(*event.Final)
		converted.Final = &final
	}
	return converted
}

func endpointDiagnosticResultFromDaemon(result daemon.EndpointDiagnosticResult) contract.EndpointDiagnosticResult {
	converted := contract.EndpointDiagnosticResult{
		NodeID:            string(result.NodeID),
		Name:              result.Name,
		Addresses:         append([]string(nil), result.Addresses...),
		ResolveError:      result.ResolveError,
		Unavailable:       result.Unavailable,
		UnavailableReason: result.UnavailableReason,
		Canceled:          result.Canceled,
		TimedOut:          result.TimedOut,
		Truncated:         result.Truncated,
		Elapsed:           result.Elapsed,
		Attempts:          make([]contract.EndpointDiagnosticAttempt, 0, len(result.Attempts)),
	}
	for _, attempt := range result.Attempts {
		converted.Attempts = append(converted.Attempts, contract.EndpointDiagnosticAttempt{
			Scheme:       string(attempt.Scheme),
			Address:      attempt.Address,
			Port:         uint32(attempt.Port),
			Outcome:      string(attempt.Outcome),
			Status:       copyInt(attempt.Status),
			ExitCode:     attempt.ExitCode,
			Error:        attempt.Error,
			Elapsed:      attempt.Elapsed,
			NameLookup:   attempt.NameLookup,
			Connect:      attempt.Connect,
			TLSHandshake: attempt.TLSHandshake,
			FirstByte:    attempt.FirstByte,
			TimedOut:     attempt.TimedOut,
			Canceled:     attempt.Canceled,
			Truncated:    attempt.Truncated,
		})
	}
	return converted
}

func copyInt(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
