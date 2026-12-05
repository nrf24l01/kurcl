package healthcheck

import (
	"context"
	"errors"
	"testing"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/selector"
)

func TestFaultImplementsSelectorMarker(t *testing.T) {
	var _ selector.NodeFailureClassifier = (*Fault)(nil)
	if NewFault(FaultCore, "op", errors.New("x")).NodeFailure() {
		t.Fatal("Fault.NodeFailure() = true, want false")
	}
}

func TestFaultClassifiesAsBackendForSelector(t *testing.T) {
	tests := []struct {
		name  string
		fault *Fault
	}{
		{"core", NewFault(FaultCore, "probe", core.ErrUnavailable)},
		{"production path", NewFault(FaultProductionPath, "probe", core.ErrRejected)},
		{"selection", NewFault(FaultSelection, "probe", core.ErrNoSelection)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := selector.ClassifyProbeError(test.fault); got != selector.ProbeFailureBackend {
				t.Fatalf("ClassifyProbeError(fault) = %q, want %q", got, selector.ProbeFailureBackend)
			}
		})
	}
}

func TestFaultNodeFailureFalseOverridesTypedKind(t *testing.T) {
	// Even when the wrapped error would otherwise classify as a backend fault,
	// the marker is authoritative and reports "not a node failure".
	fault := NewFault(FaultCore, "probe", context.Canceled)
	if selector.ClassifyProbeError(fault) != selector.ProbeFailureCanceled {
		t.Fatalf("canceled chain should classify as canceled")
	}
	fault = NewFault(FaultCore, "probe", core.NewError(core.ErrorKindNotReady, "probe", nil, ""))
	if got := selector.ClassifyProbeError(fault); got != selector.ProbeFailureBackend {
		t.Fatalf("ClassifyProbeError = %q, want backend", got)
	}
	if !errors.Is(fault, core.ErrNotReady) {
		t.Fatalf("fault does not preserve wrapped typed chain")
	}
}
