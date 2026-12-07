package settings

import "errors"

// configWriteSupported documents the daemon contract: config.Update accepts
// typed key/value edits and persists them to disk. Edits are applied by the
// daemon only at startup, so the page reports restart_required rather than
// claiming a live change.
const configWriteSupported = true

// ErrReadOnlyConfig is returned for a field the daemon marks read-only (for
// example the informational config path).
var ErrReadOnlyConfig = errors.New("kurcl: this setting is read-only")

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

// WriteSupported reports whether a typed config write path exists.
func (m *Model) WriteSupported() bool { return configWriteSupported }

// ValidateDraft checks a draft against the current revision. It never mutates
// the applied configuration. A mismatched revision is an error so stale drafts
// cannot overwrite newer server values.
func (m *Model) ValidateDraft(d Draft) error {
	if d.Revision != m.snap.config.Revision {
		return ErrRevisionConflict
	}
	if !configWriteSupported {
		return ErrReadOnlyConfig
	}
	return nil
}
