package selector

import (
	"context"
	"errors"

	"github.com/Technik12345/kurcl/internal/core"
)

// ClassifyProbeError classifies a Prober error using the neutral fault contract.
// Remote node failures must normally be reported as CandidateProbe data; a Go
// error is treated as a local/control-plane fault unless the error explicitly
// implements NodeFailureClassifier and returns true.
func ClassifyProbeError(err error) ProbeFailureClass {
	if err == nil {
		return ProbeFailureNone
	}
	if core.IsCanceled(err) {
		return ProbeFailureCanceled
	}
	var classified NodeFailureClassifier
	if errors.As(err, &classified) {
		if classified.NodeFailure() {
			return ProbeFailureNode
		}
		return ProbeFailureBackend
	}
	switch {
	case core.IsKind(err, core.ErrorKindNotReady),
		core.IsKind(err, core.ErrorKindUnavailable),
		core.IsKind(err, core.ErrorKindUnsupported),
		core.IsKind(err, core.ErrorKindRejected),
		core.IsKind(err, core.ErrorKindNoSelection),
		core.IsKind(err, core.ErrorKindNotFound),
		core.IsKind(err, core.ErrorKindInvalidConfig),
		core.IsKind(err, core.ErrorKindInternal),
		core.IsKind(err, core.ErrorKindTimeout):
		return ProbeFailureBackend
	case errors.Is(err, context.DeadlineExceeded):
		return ProbeFailureCanceled
	default:
		// The Prober contract reserves Go errors for infrastructure faults.
		return ProbeFailureBackend
	}
}
