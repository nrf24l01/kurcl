// Package endpointdiag runs bounded, direct endpoint (SNI/Host) diagnostics
// daemon-side. It is intentionally independent of proxy health, selectors and
// the proxy core: a direct website response does not prove the tunnel works.
//
// Diagnostics are performed with an actual curl subprocess against the node's
// resolved endpoint address while preserving the website SNI/Host name. The
// subprocess runs with a disabled config file, an allowlisted environment, no
// proxy configuration, no redirects, no credentials, no response body and
// bounded time/output.
package endpointdiag

import (
	"time"

	"github.com/Technik12345/kurcl/internal/node"
)

// Stage is a structured diagnostic stage. A failed attempt reports the stage
// at which it failed; a complete HTTP response reports StageComplete with a
// Status value.
type Stage string

const (
	StageResolve  Stage = "resolve"
	StageTCP      Stage = "tcp"
	StageTLS      Stage = "tls"
	StageRequest  Stage = "request"
	StageResponse Stage = "response"
	StageComplete Stage = "complete"
)

// Scheme is the website scheme tested by an attempt.
type Scheme string

const (
	SchemeHTTPS Scheme = "https"
	SchemeHTTP  Scheme = "http"
)

// Event is one sanitized diagnostic observation. Text never contains a
// response body, node credentials or terminal control sequences. Transcript
// lines and structured stage results both use Event so a streaming RPC client
// can render progress without polling.
type Event struct {
	NodeID  node.ID
	Scheme  Scheme
	Stage   Stage
	Address string
	Port    int
	Text    string
	Elapsed time.Duration
	Status  *int
}

// Attempt is the structured outcome of one address/scheme pair. Outcome is
// StageComplete when a complete HTTP response was received (any 4xx/5xx is a
// response). Otherwise it is the failing stage and Status is nil.
type Attempt struct {
	Scheme       Scheme
	Address      string
	Port         int
	Outcome      Stage
	Status       *int
	ExitCode     int
	Error        string
	Elapsed      time.Duration
	NameLookup   time.Duration
	Connect      time.Duration
	TLSHandshake time.Duration
	FirstByte    time.Duration
	TimedOut     bool
	Canceled     bool
	Truncated    bool
}

// Responded reports whether the attempt received a complete HTTP response.
func (a Attempt) Responded() bool { return a.Status != nil }

// Result is the bounded summary of one Run. It never mutates node health,
// latency, selection or routing state.
type Result struct {
	NodeID     node.ID
	Name       string
	Addresses  []string
	Attempts   []Attempt
	ResolveErr string
	// Unavailable reports that the diagnostic could not be attempted (missing
	// curl executable or no usable endpoint/name). It is never a node failure.
	Unavailable       bool
	UnavailableReason string
	Canceled          bool
	TimedOut          bool
	Truncated         bool
	Elapsed           time.Duration
}

// Limits bounds a run. Zero values select the production defaults.
type Limits struct {
	AttemptTimeout     time.Duration
	RunTimeout         time.Duration
	MaxTranscriptBytes int
	MaxAddresses       int
}

// DefaultLimits returns the approved production bounds.
func DefaultLimits() Limits {
	return Limits{
		AttemptTimeout:     5 * time.Second,
		RunTimeout:         20 * time.Second,
		MaxTranscriptBytes: 32 * 1024,
		MaxAddresses:       2,
	}
}

func (l Limits) normalized() Limits {
	def := DefaultLimits()
	if l.AttemptTimeout <= 0 {
		l.AttemptTimeout = def.AttemptTimeout
	}
	if l.RunTimeout <= 0 {
		l.RunTimeout = def.RunTimeout
	}
	if l.MaxTranscriptBytes <= 0 {
		l.MaxTranscriptBytes = def.MaxTranscriptBytes
	}
	if l.MaxAddresses <= 0 {
		l.MaxAddresses = def.MaxAddresses
	}
	return l
}

func intPtr(v int) *int { return &v }
