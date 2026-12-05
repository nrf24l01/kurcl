package healthcheck

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

// ConnectivityOutcome is one completed or canceled connectivity cycle. A
// completed cycle runs vpn_connect and, only if it fails, fallback_connect on
// the same node. Failure is set only for a completed dual-target failure.
type ConnectivityOutcome struct {
	NodeID              node.ID
	Generation          uint64
	Status              selector.HealthStatus
	PrimaryOK           bool
	FallbackOK          bool
	Primary             core.ProbeResult
	Fallback            core.ProbeResult
	FallbackRan         bool
	StartedAt           time.Time
	At                  time.Time
	Completed           bool
	Stale               bool
	ConsecutiveFailures int
	ThresholdReached    bool
	Failure             string
}

// PingOutcome is one comparable proxied latency measurement. Valid is false
// when no sample succeeded; Latency is then not meaningful and is never
// reported as a successful zero.
type PingOutcome struct {
	NodeID        node.ID
	Generation    uint64
	Target        string
	Latency       time.Duration
	Valid         bool
	At            time.Time
	Failure       string
	SamplesTotal  int
	SamplesFailed int
	Stale         bool
}

// NodeHealth is the last known completed health plus independent in-progress
// state. InProgress never overwrites Status or ConnectivityAt.
type NodeHealth struct {
	NodeID              node.ID
	Status              selector.HealthStatus
	PrimaryOK           bool
	FallbackOK          bool
	ConnectivityAt      time.Time
	ConsecutiveFailures int
	ThresholdReached    bool
	InProgress          bool
	LastFailure         string
	Ping                PingOutcome
	PingAt              time.Time
	Generation          uint64
	Fresh               bool
}

// Checker performs node-specific checks through core.Core.Probe and implements
// both selector.Prober and selector.PathVerifier.
type Checker struct {
	core     core.Core
	cfg      Config
	clock    Clock
	verifier selector.PathVerifier

	mu         sync.Mutex
	generation uint64
	nodes      map[node.ID]*nodeHealthState
}

type nodeHealthState struct {
	health     NodeHealth
	inProgress int
	stale      bool
}

// CheckerOption customizes a Checker.
type CheckerOption func(*Checker)

// WithPathVerifier injects an alternative production-path verifier. Without it,
// Verify delegates to core.Probe with VerifyProductionPath set.
func WithPathVerifier(verifier selector.PathVerifier) CheckerOption {
	return func(c *Checker) { c.verifier = verifier }
}

// NewChecker constructs a Checker. A nil clock uses RealClock.
func NewChecker(c core.Core, cfg Config, clock Clock, opts ...CheckerOption) (*Checker, error) {
	if c == nil {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "healthcheck.NewChecker", nil, "core is required")
	}
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if clock == nil {
		clock = RealClock{}
	}
	checker := &Checker{
		core:  c,
		cfg:   cfg,
		clock: clock,
		nodes: make(map[node.ID]*nodeHealthState),
	}
	for _, opt := range opts {
		opt(checker)
	}
	return checker, nil
}

// SetGeneration records the current scheduler/daemon revision. Results stamped
// with an older non-zero generation are discarded instead of overwriting state.
func (c *Checker) SetGeneration(generation uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation = generation
}

// Generation returns the current recorded revision.
func (c *Checker) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// MarkStale invalidates the freshness of all last-known results. It is used
// after a long suspend/resume wall-clock gap; completed results remain visible
// as last known but are no longer fresh.
func (c *Checker) MarkStale() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, state := range c.nodes {
		state.stale = true
		if !state.health.PingAt.IsZero() {
			state.health.Ping.Stale = true
		}
	}
}

// CheckConnectivity runs one complete connectivity cycle for a node.
//
// Target-level failures are data, not Go errors. A Go error means the cycle did
// not complete (core unavailable, cancellation, timeout) and must not count as
// a node failure. fallback_connect runs only after a failed primary and always
// through the same node.
func (c *Checker) CheckConnectivity(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error) {
	return c.checkConnectivity(ctx, n, generation, false)
}

// CheckConnectivityProduction is the active-node variant: the same two
// connectivity targets are probed through the confirmed production SOCKS path.
// It lets a broken local listener or rejected production route surface as an
// unhealthy active node instead of being masked by a healthy node-bound probe.
func (c *Checker) CheckConnectivityProduction(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error) {
	return c.checkConnectivity(ctx, n, generation, true)
}

func (c *Checker) checkConnectivity(ctx context.Context, n node.Node, generation uint64, verifyProduction bool) (ConnectivityOutcome, error) {
	if n.ID == "" {
		return ConnectivityOutcome{}, core.NewError(core.ErrorKindInvalidConfig, "healthcheck.CheckConnectivity", nil, "node id is required")
	}
	c.begin(n.ID)
	outcome := ConnectivityOutcome{
		NodeID:     n.ID,
		Generation: generation,
		Status:     selector.HealthUnknown,
		StartedAt:  c.clock.Now(),
	}
	fail := func(err error) (ConnectivityOutcome, error) {
		c.end(n.ID)
		return outcome, err
	}

	primaryReq := c.request(n.ID, core.ProbeVPNConnect, c.cfg.VPNConnect, c.cfg.VPNConnect.Samples, verifyProduction)
	primary, err := c.core.Probe(ctx, primaryReq)
	if err != nil {
		return fail(err)
	}
	outcome.Primary = primary
	outcome.PrimaryOK = probeOK(primary, c.cfg.VPNConnect)
	if err := ctx.Err(); err != nil {
		return fail(err)
	}

	if outcome.PrimaryOK {
		outcome.Status = selector.HealthHealthy
		outcome.At = c.clock.Now()
		outcome.Completed = true
		return c.finish(outcome)
	}

	fallbackReq := c.request(n.ID, core.ProbeFallbackConnect, c.cfg.FallbackConnect, c.cfg.FallbackConnect.Samples, verifyProduction)
	fallback, err := c.core.Probe(ctx, fallbackReq)
	if err != nil {
		return fail(err)
	}
	outcome.Fallback = fallback
	outcome.FallbackRan = true
	outcome.FallbackOK = probeOK(fallback, c.cfg.FallbackConnect)
	if err := ctx.Err(); err != nil {
		return fail(err)
	}

	outcome.At = c.clock.Now()
	outcome.Completed = true
	if outcome.FallbackOK {
		outcome.Status = selector.HealthDegraded
	} else {
		outcome.Status = selector.HealthUnhealthy
		outcome.Failure = fmt.Sprintf("vpn_connect=%s; fallback_connect=%s",
			failureText(primary), failureText(fallback))
	}
	return c.finish(outcome)
}

// CheckPing measures comparable proxied latency. It uses the configured primary
// ping target; only when that target produces no successful sample does it
// measure the fallback target. Timings from different targets are never merged
// or compared by this package.
func (c *Checker) CheckPing(ctx context.Context, n node.Node, generation uint64) (PingOutcome, error) {
	if n.ID == "" {
		return PingOutcome{}, core.NewError(core.ErrorKindInvalidConfig, "healthcheck.CheckPing", nil, "node id is required")
	}
	outcome := PingOutcome{NodeID: n.ID, Generation: generation}

	primaryReq := c.request(n.ID, core.ProbePing, c.cfg.Ping, c.cfg.Ping.Samples, false)
	primary, err := c.core.Probe(ctx, primaryReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return outcome, ctxErr
		}
		outcome.At = c.clock.Now()
		outcome.Failure = "core_error"
		return c.storePing(outcome, generation), nil
	}
	if pingOK(primary, c.cfg.Ping) {
		outcome.Target = c.cfg.Ping.URL
		outcome.Latency = primary.Latency
		outcome.Valid = true
		outcome.At = c.clock.Now()
		outcome.SamplesTotal = len(primary.Samples)
		outcome.SamplesFailed = failedSamples(primary.Samples)
		return c.storePing(outcome, generation), nil
	}
	if err := ctx.Err(); err != nil {
		return outcome, err
	}

	fallbackTarget := c.cfg.Ping
	fallbackTarget.URL = c.cfg.FallbackConnect.URL
	fallbackReq := c.request(n.ID, core.ProbePing, fallbackTarget, c.cfg.Ping.Samples, false)
	fallback, err := c.core.Probe(ctx, fallbackReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return outcome, ctxErr
		}
		outcome.At = c.clock.Now()
		outcome.Failure = "core_error"
		return c.storePing(outcome, generation), nil
	}
	outcome.SamplesTotal = len(primary.Samples) + len(fallback.Samples)
	outcome.SamplesFailed = failedSamples(primary.Samples) + failedSamples(fallback.Samples)
	outcome.At = c.clock.Now()
	if pingOK(fallback, c.cfg.Ping) {
		outcome.Target = c.cfg.FallbackConnect.URL
		outcome.Latency = fallback.Latency
		outcome.Valid = true
		outcome.Failure = ""
		return c.storePing(outcome, generation), nil
	}
	outcome.Target = c.cfg.FallbackConnect.URL
	outcome.Failure = fmt.Sprintf("ping primary=%s; fallback=%s",
		failureText(primary), failureText(fallback))
	return c.storePing(outcome, generation), nil
}

// ProbeCandidate implements selector.Prober. It returns fresh connectivity and
// comparable ping data without touching production selection.
func (c *Checker) ProbeCandidate(ctx context.Context, n node.Node) (selector.CandidateProbe, error) {
	outcome, err := c.CheckConnectivity(ctx, n, 0)
	if err != nil {
		return selector.CandidateProbe{}, err
	}
	if !outcome.Completed {
		return selector.CandidateProbe{}, core.NewError(core.ErrorKindUnavailable,
			"healthcheck.ProbeCandidate", nil, "connectivity check did not complete")
	}
	candidate := selector.CandidateProbe{Connectivity: outcome.Status}
	if outcome.Status == selector.HealthUnhealthy {
		candidate.Failure = outcome.Failure
		return candidate, nil
	}
	ping, err := c.CheckPing(ctx, n, 0)
	if err != nil {
		return selector.CandidateProbe{}, err
	}
	if ping.Valid && ping.Latency > 0 && ping.Target != "" && !ping.At.IsZero() {
		candidate.Ping = selector.PingSample{
			Valid:      true,
			Latency:    ping.Latency,
			MeasuredAt: ping.At,
			Target:     ping.Target,
		}
	}
	return candidate, nil
}

// Verify implements selector.PathVerifier. It proves the selected production
// path through core.Probe with VerifyProductionPath, or delegates to an injected
// verifier. It never changes production selection.
func (c *Checker) Verify(ctx context.Context, selection core.Selection) error {
	if c.verifier != nil {
		return c.verifier.Verify(ctx, selection)
	}
	if selection.NodeID == "" {
		return core.NewError(core.ErrorKindInvalidConfig, "healthcheck.Verify", nil, "selection node id is required")
	}
	result, err := c.core.Probe(ctx, c.request(selection.NodeID, core.ProbeVPNConnect, c.cfg.VPNConnect, 1, true))
	if err != nil {
		return err
	}
	if probeOK(result, c.cfg.VPNConnect) {
		return nil
	}
	kind := core.ErrorKindUnavailable
	if result.Failure == core.ProbeFailureRejected {
		kind = core.ErrorKindRejected
	}
	return core.NewError(kind, "healthcheck.Verify", nil, "production path "+failureText(result))
}

// Snapshot returns the last known health for a node. Fresh is false after
// MarkStale or when the last completed connectivity result is older than
// MaxResultAge.
func (c *Checker) Snapshot(id node.ID) (NodeHealth, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, ok := c.nodes[id]
	if !ok {
		return NodeHealth{}, false
	}
	health := state.health
	health.InProgress = state.inProgress > 0
	age := c.clock.Now().Sub(health.ConnectivityAt)
	health.Fresh = !state.stale && !health.ConnectivityAt.IsZero() &&
		age >= 0 && age <= c.cfg.MaxResultAge
	return health, true
}

// Snapshots returns deterministic snapshots ordered by node ID.
func (c *Checker) Snapshots() []NodeHealth {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]node.ID, 0, len(c.nodes))
	for id := range c.nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]NodeHealth, 0, len(ids))
	for _, id := range ids {
		state := c.nodes[id]
		health := state.health
		health.InProgress = state.inProgress > 0
		age := c.clock.Now().Sub(health.ConnectivityAt)
		health.Fresh = !state.stale && !health.ConnectivityAt.IsZero() &&
			age >= 0 && age <= c.cfg.MaxResultAge
		out = append(out, health)
	}
	return out
}

func (c *Checker) request(id node.ID, kind core.ProbeKind, target TargetConfig, samples int, verifyProduction bool) core.ProbeRequest {
	return core.ProbeRequest{
		NodeID:               id,
		Kind:                 kind,
		URL:                  target.URL,
		ExpectedStatus:       target.ExpectedStatus,
		Timeout:              target.Timeout,
		Samples:              samples,
		Aggregate:            target.Aggregate,
		VerifyProductionPath: verifyProduction,
	}
}

func (c *Checker) begin(id node.ID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.stateLocked(id)
	state.inProgress++
	state.health.InProgress = true
}

func (c *Checker) end(id node.ID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.stateLocked(id)
	if state.inProgress > 0 {
		state.inProgress--
	}
	state.health.InProgress = state.inProgress > 0
}

func (c *Checker) finish(outcome ConnectivityOutcome) (ConnectivityOutcome, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.stateLocked(outcome.NodeID)
	if outcome.Generation != 0 && c.generation != 0 && outcome.Generation != c.generation {
		outcome.Completed = false
		outcome.Stale = true
		if state.inProgress > 0 {
			state.inProgress--
		}
		state.health.InProgress = state.inProgress > 0
		return outcome, nil
	}

	switch outcome.Status {
	case selector.HealthHealthy, selector.HealthDegraded:
		state.health.ConsecutiveFailures = 0
	case selector.HealthUnhealthy:
		state.health.ConsecutiveFailures++
	}
	outcome.ConsecutiveFailures = state.health.ConsecutiveFailures
	outcome.ThresholdReached = outcome.Status == selector.HealthUnhealthy &&
		outcome.ConsecutiveFailures >= c.cfg.FailureThreshold

	state.health.NodeID = outcome.NodeID
	state.health.Status = outcome.Status
	state.health.PrimaryOK = outcome.PrimaryOK
	state.health.FallbackOK = outcome.FallbackOK
	state.health.ConnectivityAt = outcome.At
	state.health.ConsecutiveFailures = outcome.ConsecutiveFailures
	state.health.ThresholdReached = outcome.ThresholdReached
	state.health.LastFailure = outcome.Failure
	state.health.Generation = outcome.Generation
	if state.health.Generation == 0 {
		state.health.Generation = c.generation
	}
	state.stale = false
	if state.inProgress > 0 {
		state.inProgress--
	}
	state.health.InProgress = state.inProgress > 0
	return outcome, nil
}

func (c *Checker) storePing(outcome PingOutcome, generation uint64) PingOutcome {
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation != 0 && c.generation != 0 && generation != c.generation {
		outcome.Stale = true
		outcome.Valid = false
		return outcome
	}
	state := c.stateLocked(outcome.NodeID)
	state.health.Ping = outcome
	state.health.PingAt = outcome.At
	return outcome
}

func (c *Checker) stateLocked(id node.ID) *nodeHealthState {
	state, ok := c.nodes[id]
	if !ok {
		state = &nodeHealthState{health: NodeHealth{NodeID: id, Status: selector.HealthUnknown}}
		c.nodes[id] = state
	}
	return state
}

func probeOK(result core.ProbeResult, target TargetConfig) bool {
	return result.Failure == core.ProbeFailureNone &&
		result.StatusCode == target.ExpectedStatus &&
		!result.FinishedAt.IsZero()
}

func pingOK(result core.ProbeResult, target TargetConfig) bool {
	return result.Failure == core.ProbeFailureNone &&
		result.StatusCode == target.ExpectedStatus &&
		result.HasLatency && result.Latency > 0
}

func failedSamples(samples []core.ProbeSample) int {
	failed := 0
	for _, sample := range samples {
		if !sample.OK {
			failed++
		}
	}
	return failed
}

func failureText(result core.ProbeResult) string {
	if result.Failure != core.ProbeFailureNone {
		return string(result.Failure)
	}
	if result.StatusCode != 0 {
		return fmt.Sprintf("unexpected_status_%d", result.StatusCode)
	}
	return "probe_failed"
}
