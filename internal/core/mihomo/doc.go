// Package mihomo adapts the external Mihomo executable to the backend-neutral
// core contracts.
//
// The adapter renders a strict, typed subset of Mihomo YAML from normalized
// nodes, keeps the controller on a private Unix socket and uses a single
// fail-closed select group. It never trusts provider-supplied YAML, listeners,
// rules or controller settings.
//
// Verified against Mihomo v1.19.34 (see docs/reports/backend-research.md).
package mihomo

const (
	// BackendID is the stable backend identifier used by the factory registry.
	BackendID = "mihomo"
	// SelectGroup is the fixed production selector group name. It is not shown
	// in the UI.
	SelectGroup = "KURCL"
	// RejectProxy is Mihomo's built-in fail-closed proxy.
	RejectProxy = "REJECT"
)
