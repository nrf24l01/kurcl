package settings

import "errors"

// configWriteSupported documents the current daemon contract: there is no typed
// config patch/write RPC in this release. Keeping this explicit prevents the UI
// from growing a fake Apply/Save path.
const configWriteSupported = false

// ErrReadOnlyConfig is returned by the draft revision guard while no typed
// write RPC exists.
var ErrReadOnlyConfig = errors.New("kurcl: configuration is read-only in this release")

// ErrRevisionConflict is returned when a future typed patch targets a stale
// configuration revision. It is checked before read-only status so callers get
// the precise conflict even when templates or tests exercise the guard.
var ErrRevisionConflict = errors.New("kurcl: configuration revision conflict")

// Draft is the shape a future typed config patch would use. It never mutates
// applied state; ValidateDraft only checks revision and write support.
type Draft struct {
	Revision uint64
	Values   map[string]string
}

// WriteSupported reports whether a typed config write path exists. It is false
// today and the UI renders an explicit read-only explanation instead.
func (m *Model) WriteSupported() bool { return configWriteSupported }

// ValidateDraft is the revision guard for a future typed edit. It never mutates
// the applied configuration. A mismatched revision is an error even before the
// read-only check, so stale drafts cannot be silently discarded.
func (m *Model) ValidateDraft(d Draft) error {
	if d.Revision != m.snap.config.Revision {
		return ErrRevisionConflict
	}
	if !configWriteSupported {
		return ErrReadOnlyConfig
	}
	return nil
}
