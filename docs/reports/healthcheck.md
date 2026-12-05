# Health-check scheduler report — Kurcl Stage 4 (first half)

Date: 2026-12-05
Status: **internal/healthcheck implemented and verified in isolation**. The daemon
reconciliation half of Stage 4, storage persistence of health results, gRPC/CLI/TUI
surface and real-network integration tests are **not** part of this change.

This change owns only:

- `internal/healthcheck/`
- `docs/reports/healthcheck.md`

Stage 2 (`internal/core/mihomo`, `internal/supervisor`) and Stage 3
(`internal/config`, `internal/storage`, `internal/subscription`, `migrations/`,
`configs/`) were not edited. `go.mod`, `go.sum` and the shared progress ledger were
not edited.

## What is implemented

- Exactly three logical check types, using the existing neutral constants:
  `vpn_connect`, `fallback_connect`, `ping`.
- `fallback_connect` runs **only after** a failed primary check and **only through
  the same node**. A fallback-only success is `DEGRADED`, never a failover trigger.
- Connectivity failure is counted only for a **completed** cycle in which both
  primary and fallback failed. Cancellation, deadline expiry, core-unavailable
  errors and obsolete generations never count as node failures.
- Primary or fallback success resets consecutive dual failures.
- `ping` uses the configured sample count (default 3) and median aggregation through
  `core.Probe`. A failed ping has `Valid=false` and a failure reason; it is never
  reported as a successful zero-latency result. Scheduled ping is skipped for an
  unhealthy connectivity cycle so failover is not delayed by background latency
  samples.
- Ping results carry the target and completion timestamp. The primary ping target is
  used unless it produces no successful sample; only then is the fallback target
  measured with the **same ping semantics** (the fallback target URL plus the ping
  target's status/timeout/sample/aggregation settings).
- The selector remains responsible for choosing one comparison endpoint for a round.
  `Checker` never compares timings from different endpoints; the selector's existing
  `PingTargets` ordering ensures primary/fallback timings are not mixed.
- `Checker` implements `selector.Prober` exactly and also implements
  `selector.PathVerifier`.
- Production-path verification uses the neutral contract:
  `core.Probe` with `ProbeRequest.VerifyProductionPath=true`. An injected
  `selector.PathVerifier` can replace it. No adapter package is imported.
- Scheduled checks for the **active** node use `CheckConnectivityProduction`, which
  probes through the confirmed production SOCKS path so a broken local listener or
  rejected production route is not masked by a healthy node-bound probe. Standby and
  failover-priority candidates use node-bound probes.
- Last known completed health and in-progress state are separate. Starting a check
  marks `InProgress=true` but leaves `Status`/`ConnectivityAt` unchanged.
  Cancellation or an obsolete generation clears in-progress without overwriting the
  last known result.
- The scheduler is bounded and priority-aware:
  - global concurrency limit (default 8);
  - at most one check in flight per node;
  - active node plus explicit failover-priority candidates run first;
  - standby work is placed in a bounded queue (`2 × concurrency`) and excess due
    standby nodes wait for completion/wake instead of growing an unbounded queue.
- Scheduling defaults are the TASK §6 values: active `10s`, standby `120s`,
  concurrency `8`, failure threshold `2`, max result age `120s`.
- Scheduling is driven by an injected `Clock` (`Now` + `NewTimer`), so tests use a
  deterministic fake clock.
- A wall-clock gap larger than `max(MaxResultAge, 3 × ActiveInterval)` is treated as
  suspend/resume: the scheduler advances the generation, cancels in-flight work,
  clears the queue, marks last-known health stale and reschedules all nodes.
- Every scheduler `Update` advances the generation and cancels obsolete work.
  Results from an older generation are discarded. Active, failover-priority and
  newly added nodes are scheduled immediately; existing standby nodes keep their
  next due time.

## Public API

### Configuration

```go
const DefaultVPNConnectURL = "https://www.gstatic.com/generate_204"
const DefaultFallbackConnectURL = "https://cp.cloudflare.com/generate_204"

type TargetConfig struct {
    URL            string
    ExpectedStatus int
    Timeout        time.Duration
    Samples        int
    Aggregate      core.Aggregate
}

type Config struct {
    ActiveInterval   time.Duration
    StandbyInterval  time.Duration
    Concurrency      int
    FailureThreshold int
    MaxResultAge     time.Duration
    VPNConnect       TargetConfig
    FallbackConnect  TargetConfig
    Ping             TargetConfig
}

func DefaultConfig() Config
func (c Config) Validate() error
```

`Config.Validate` is independent of the Stage 3 configuration file. `NewChecker`
and `NewScheduler` apply defaults to zero fields before validating. All target URLs
must be absolute `https` URLs; expected status is `100..599`; timeouts/samples must
be positive; aggregation must be `median`.

### Clock

```go
type Timer interface {
    C() <-chan time.Time
    Stop() bool
}

type Clock interface {
    Now() time.Time
    NewTimer(d time.Duration) Timer
}

type RealClock struct{}
func (RealClock) Now() time.Time
func (RealClock) NewTimer(d time.Duration) Timer
```

### Checker

```go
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

type CheckerOption func(*Checker)
func WithPathVerifier(verifier selector.PathVerifier) CheckerOption

func NewChecker(c core.Core, cfg Config, clock Clock, opts ...CheckerOption) (*Checker, error)

func (c *Checker) SetGeneration(generation uint64)
func (c *Checker) Generation() uint64
func (c *Checker) MarkStale()
func (c *Checker) CheckConnectivity(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error)
func (c *Checker) CheckConnectivityProduction(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error)
func (c *Checker) CheckPing(ctx context.Context, n node.Node, generation uint64) (PingOutcome, error)
func (c *Checker) ProbeCandidate(ctx context.Context, n node.Node) (selector.CandidateProbe, error)
func (c *Checker) Verify(ctx context.Context, selection core.Selection) error
func (c *Checker) Snapshot(id node.ID) (NodeHealth, bool)
func (c *Checker) Snapshots() []NodeHealth
```

Compile-time interface assertions are tested:

```go
var _ selector.Prober = (*Checker)(nil)
var _ selector.PathVerifier = (*Checker)(nil)
```

### Scheduler

```go
type Runner interface {
    CheckConnectivity(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error)
    CheckPing(ctx context.Context, n node.Node, generation uint64) (PingOutcome, error)
}

type ProductionRunner interface {
    CheckConnectivityProduction(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error)
}

type Observer interface {
    ObserveCycle(ctx context.Context, result CycleResult)
}
type ObserverFunc func(context.Context, CycleResult)

type CycleResult struct {
    NodeID              node.ID
    Generation          uint64
    Status              selector.HealthStatus
    PrimaryOK           bool
    FallbackOK          bool
    At                  time.Time
    Ping                PingOutcome
    ConsecutiveFailures int
    ThresholdReached    bool
    Failure             string
}

type Update struct {
    Nodes    []node.Node
    Active   node.ID
    Priority []node.ID
}

func NewScheduler(cfg Config, runner Runner, observer Observer, clock Clock) (*Scheduler, error)
func (s *Scheduler) Generation() uint64
func (s *Scheduler) Update(update Update) uint64
func (s *Scheduler) Run(ctx context.Context) error
func (s *Scheduler) Stop()
```

`Update.Priority` lets the daemon mark failover candidates that must run before
ordinary standby nodes. `Update.Active` is always priority and is the only node
checked through the production path when the runner implements `ProductionRunner`.

## Integration notes for the daemon half

- `ConnectivityOutcome.At` and `CycleResult.At` are always non-zero for a completed
  cycle (the injected clock is used). This satisfies the Stage 1 selector rule that
  `ObserveConnectivity` requires a non-zero timestamp.
- `CycleResult.Generation` is the **scheduler revision**, not the selector's active
  selection generation. The daemon must not blindly copy it into
  `selector.ConnectivityResult.Generation`; leave that field zero or map it to the
  selector's active generation. `At` must always be propagated.
- `Config.FailureThreshold` is used to set `ThresholdReached` for display/wiring.
  The selector still owns the failover counter/threshold to avoid double counting.
  The daemon should use the same configured value in both places.
- The daemon should call `Scheduler.Update` on subscription/core/active-node changes.
  `Update` cancels obsolete work and advances the generation.
- `Scheduler.Run` is the long-lived loop; `Stop` or context cancellation ends it.
- The scheduler stores no persistent health history. Stage 3 storage owns persistence
  and last-known-good health records.

## TDD and verification evidence

Tests were authored first. The initial run failed to compile because the package and
types did not exist:

```text
internal/healthcheck/scheduler_test.go:25:25: undefined: ConnectivityOutcome
internal/healthcheck/scheduler_test.go:26:25: undefined: PingOutcome
internal/healthcheck/scheduler_test.go:160:12: undefined: CycleResult
internal/healthcheck/helpers_test.go:50:47: undefined: Timer
...
FAIL github.com/Technik12345/kurcl/internal/healthcheck [build failed]
```

Implementation was then added until the focused suite passed. Deterministic tests
cover:

- default configuration values and independent validation;
- primary-only success and no fallback call;
- fallback-only success on the same node -> `DEGRADED`;
- dual failure -> `UNHEALTHY`, failure reason, invalid/zero ping not treated as
  success, consecutive-failure increment and threshold;
- fallback success resetting consecutive failures;
- three-sample median ping request and fallback ping endpoint selection;
- primary/fallback ping endpoints not being mixed during selector ranking;
- global primary-ping outage using the shared fallback endpoint for the round;
- in-progress state not overwriting last known health;
- cancellation not overwriting last known health;
- generation guard discarding obsolete completions;
- production-path verification through `core.Probe` and injected verifier support;
- active node using the production path while failover candidates use node-bound
  probes;
- active/failover priority over standby work;
- global concurrency bound, bounded queue and per-node no-overlap;
- scheduler generation cancellation of obsolete in-flight work;
- suspend/resume wall-gap invalidation and stale marking;
- injected-clock `Run` scheduling;
- incomplete/error checks not being observed as completed cycles.

Scoped verification (representative run; Go `go1.27.4-X:nodwarf5 linux/amd64`):

```text
$ go test -count=1 ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	0.068s

$ go test -race -count=1 ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	1.080s

$ go vet ./internal/healthcheck
exit 0 (no output)

$ go build ./internal/healthcheck
exit 0

$ go test -count=1 ./internal/selector ./internal/core ./internal/core/fake ./internal/node ./internal/archtest
ok  	github.com/Technik12345/kurcl/internal/selector	0.296s
ok  	github.com/Technik12345/kurcl/internal/core	0.002s
ok  	github.com/Technik12345/kurcl/internal/core/fake	0.002s
ok  	github.com/Technik12345/kurcl/internal/node	0.004s
ok  	github.com/Technik12345/kurcl/internal/archtest	0.003s

$ go test -race -count=1 ./internal/selector ./internal/core ./internal/core/fake ./internal/node ./internal/archtest
ok  	github.com/Technik12345/kurcl/internal/selector	1.313s
ok  	github.com/Technik12345/kurcl/internal/core	1.012s
ok  	github.com/Technik12345/kurcl/internal/core/fake	1.013s
ok  	github.com/Technik12345/kurcl/internal/node	1.019s
ok  	github.com/Technik12345/kurcl/internal/archtest	1.020s

$ go vet ./internal/selector ./internal/core ./internal/core/fake ./internal/node ./internal/archtest
exit 0 (no output)
```

Coverage (informational): `internal/healthcheck` 79.5% of statements.

Repository-wide `go test ./...` / `go test ./internal/...` was not used as evidence
because Stage 2/3 packages were being implemented concurrently in the same worktree.
The scoped packages above, including the import-boundary test, passed.

## Remaining limits / concerns

- This is only the first half of Stage 4. There is no daemon reconciliation loop,
  failover state machine, event publication, storage of health history or RPC/UI
  integration yet.
- No real-network integration test is added here. Node-specific TLS, cold-connection,
  response-header latency and exact-status behavior are delegated to the core adapter
  and covered by the adapter's own tests.
- `core.ProbeCapabilities` does not advertise a separate production-path capability.
  If an adapter returns `ErrUnsupported` for `VerifyProductionPath`, the scheduler
  drops the incomplete active check rather than silently substituting a node-bound
  result. Composition must ensure the adapter supports production-path probes or
  inject a `selector.PathVerifier`. This is a contract/integration note for Stage 2/4,
  not an adapter import in this package.
- `CycleResult.Generation` is a scheduler revision. The daemon must map it correctly
  when calling `selector.ObserveConnectivity` (see integration notes).
- Health snapshots are in memory only and are not persisted; Stage 3 storage remains
  the persistence owner.
- The scheduler treats the active node as the production-path target. During a
  transition where `Update.Active` is empty, no production-path check runs; standby
  checks remain node-bound.

## Follow-up: scheduler test flake fix (post Stage 2 `a05c88d`)

Stage 2 reported that repository-wide `go test -race ./...` failed in
`TestSchedulerBoundsConcurrencyQueueAndPerNodeOverlap`. Reproduced locally:

```text
$ go test -race -count=20 -timeout=120s ./internal/healthcheck
--- FAIL: TestSchedulerBoundsConcurrencyQueueAndPerNodeOverlap (2.02s)
    scheduler_test.go:356: timed out waiting for value
--- FAIL: TestSchedulerCancelsObsoleteGeneration (2.00s)
    scheduler_test.go:396: timed out waiting for value
--- FAIL: TestSchedulerBoundsConcurrencyQueueAndPerNodeOverlap (2.02s)
    scheduler_test.go:356: timed out waiting for value
FAIL
```

### Root cause

This was **not** a data race. It was a test synchronization assumption:

1. `Scheduler.runJob` calls `Observer.ObserveCycle` **before** the deferred
   `finishJob` releases the scheduler's per-slot `runningCount` and updates
   `nextDue`.
2. Several tests waited only for the observer channel, then immediately called
   `dispatch` again and waited for newly started checks.
3. If `finishJob` had not yet run, the second `dispatch` saw `runningCount` still
   at the concurrency limit (or the canceled worker still in `running`), started
   nothing, and the following `waitFor(started)` timed out. The failure depended
   on goroutine scheduling, so `-count=1` usually passed while `-count=20`
   exposed it.

The same assumption affected `TestSchedulerCancelsObsoleteGeneration` and
`TestSchedulerSuspendGapInvalidatesStaleWork`, which waited on the fake runner's
active counter instead of scheduler quiescence. A runner call can return before
its `finishJob` has executed, so those waits had the same gap.

### Fix (healthcheck-owned files only)

- `Scheduler` now owns `idle *sync.Cond` on its existing state mutex.
  `finishJob` broadcasts after it removes the running entry and updates
  `nextDue`.
- Added unexported `Scheduler.waitIdle()`, which blocks until `runningCount == 0`.
  It is deterministic (condition variable), not a sleep or poll.
- Tests now call `waitIdle()` after observing completion and before re-dispatching,
  and after final releases to drain workers. This covers active-node priority,
  failover-priority, concurrency/queue bounds, generation cancellation,
  suspend/resume and the injected-clock `Run` test.
- Removed the old `waitUntil` helper that polled with `time.Sleep`; no test
  synchronization now depends on sleeping.
- No production scheduling behavior changed: `dispatch`, intervals, queue bounds,
  generation guards and observer delivery are untouched.

### Stage 2 adapter compatibility check

Reviewed `internal/core/mihomo` at `a05c88d` (read-only; no edits). Its
`VerifyProductionPath` semantics match this package's checker:

- production-path probes verify the confirmed production selection and use the
  production SOCKS endpoint; a REJECT or different-node route yields
  `ProbeFailureRejected` as target-level data (not a Go error);
- each sample is a cold SOCKS5 connect + TLS handshake + HTTPS response-header
  request with exact expected status;
- ping uses `Samples` cold measurements and returns the median of successes,
  keeping failures out of the latency value.

`Checker.probeOK`/`pingOK` therefore accept exactly the adapter's success shape and
treat rejected/failed production paths as unhealthy without importing the adapter.

### Verification evidence

```text
$ go test -race -count=20 -timeout=120s ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	2.832s

$ go test -race -count=50 -timeout=180s ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	4.289s

$ go test -race -count=10 -cpu=1,4 -timeout=120s ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	2.318s

$ go test -race -run 'TestSchedulerRunUsesInjectedClock|TestSchedulerBoundsConcurrencyQueueAndPerNodeOverlap|TestSchedulerCancelsObsoleteGeneration|TestSchedulerSuspendGapInvalidatesStaleWork|TestSchedulerPrioritizes' -count=100 -timeout=180s ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	6.011s

$ go vet ./internal/healthcheck
exit 0

$ go test -race -count=1 ./...
ok  	github.com/Technik12345/kurcl/api	1.046s
?   	github.com/Technik12345/kurcl/api/gen/kurcl/v1	[no test files]
ok  	github.com/Technik12345/kurcl/internal/archtest	1.034s
ok  	github.com/Technik12345/kurcl/internal/boundarytest	1.032s
ok  	github.com/Technik12345/kurcl/internal/config	1.048s
ok  	github.com/Technik12345/kurcl/internal/core	1.017s
ok  	github.com/Technik12345/kurcl/internal/core/fake	1.020s
ok  	github.com/Technik12345/kurcl/internal/core/mihomo	3.316s
ok  	github.com/Technik12345/kurcl/internal/healthcheck	1.084s
ok  	github.com/Technik12345/kurcl/internal/node	1.016s
ok  	github.com/Technik12345/kurcl/internal/selector	1.315s
?   	github.com/Technik12345/kurcl/internal/storage	[no test files]
ok  	github.com/Technik12345/kurcl/internal/storage/sqlite	1.566s
ok  	github.com/Technik12345/kurcl/internal/subscription	1.885s
ok  	github.com/Technik12345/kurcl/internal/subscription/parser	1.044s
ok  	github.com/Technik12345/kurcl/internal/supervisor	1.416s
?   	github.com/Technik12345/kurcl/migrations	[no test files]
```

### Remaining note

`waitIdle` is unexported and exists for deterministic test synchronization. It does
not add a production API or change scheduler semantics. Reviewer artifacts under
`docs/reports/healthcheck-review.md` were not touched (the file did not exist at
commit time).

## Follow-up: local production-path faults vs remote failures (Stage 2 review P1-3)

Stage 2 review `docs/reports/stage-2-review.md` P1-3 identified a cross-layer
semantic bug: an active scheduled production-path check could receive
`core.ProbeFailureRejected` (or a local network/core error) and the checker would
record the **remote node** as `UNHEALTHY`, incrementing its consecutive-failure
count and risking failover/cooldown for a local fault.

This was fixed in `internal/healthcheck` only. No core contract, adapter, selector,
storage or daemon file was changed.

### Additive outcome API (for the Stage 4 daemon)

```go
type FaultKind string

const (
    FaultProductionPath FaultKind = "production_path"
    FaultSelection      FaultKind = "selection"
    FaultCore           FaultKind = "core"
)

type Fault struct {
    Kind FaultKind
    Op   string
    Err  error
}

func NewFault(kind FaultKind, op string, err error) *Fault
func (f *Fault) Error() string
func (f *Fault) Unwrap() error
func AsFault(err error) (*Fault, bool)
```

Additive fields (no existing field changed meaning):

```go
type ConnectivityOutcome struct {
    // ... existing fields ...
    Fault *Fault // non-nil => incomplete local/control-plane fault
}

type CycleResult struct {
    // ... existing fields ...
    Completed bool   // true only for a proven remote connectivity cycle
    Fault     *Fault // non-nil => local/control-plane fault; not node health
}

type NodeHealth struct {
    // ... existing fields ...
    LastFault   *Fault    // most recent local fault, independent of Status
    LastFaultAt time.Time
}
```

Invariant: `Fault != nil` implies `Completed == false`. A fault never increments
`ConsecutiveFailures`, never sets `ThresholdReached`, never overwrites `Status` or
`ConnectivityAt`, and never yields a `selector.CandidateProbe` health result.

### Fault classification

| Condition | Fault |
|---|---|
| `core.Probe` result `Failure == rejected`, or typed `core.ErrRejected` | `FaultProductionPath` |
| Typed `core.ErrNoSelection` / `core.ErrNotFound` | `FaultSelection` |
| `ProbeResult.Failure == core`/`canceled`; typed not-ready/unavailable/timeout/unsupported/internal, or other probe Go errors | `FaultCore` |
| Target-level timeout/network/DNS/TLS/HTTP-status in both remote targets | no fault; completed `UNHEALTHY` |

### Local vs remote disambiguation

A dead production listener and a real remote outage can both surface as
target-level `network` failures on the production path. When
`CheckConnectivityProduction` sees both production targets fail, it runs a
**diagnosis-only** primary-then-fallback probe through the node-bound path:

- node-bound primary or fallback succeeds ⇒ `FaultProductionPath` (the remote node
  is reachable; the local production route is broken/rejected);
- node-bound targets also fail ⇒ completed `UNHEALTHY` (genuine dual remote failure);
- diagnosis returns a control-plane Go error ⇒ `FaultCore`.

The diagnosis probe is never used for node health or latency and does not run for
standby checks (`ProbeCandidate`).

### Daemon observer contract

For each `CycleResult` from `Scheduler`:

- `Fault == nil && Completed == true`: feed `Status`, `At`, and optional ping to
  `selector.ObserveConnectivity` / display as before.
- `Fault != nil && Completed == false`: **do not** call
  `selector.ObserveConnectivity`, **do not** start node cooldown, and **do not**
  persist the node as unhealthy. Instead:
  - `FaultProductionPath`: fail production closed if not already, then reconcile
    the core selection/production path (`Core.Selected`/`Core.Select`/`Core.Reject`)
    and re-run selection as appropriate.
  - `FaultSelection`: reconcile the selector/core selection generation.
  - `FaultCore`: fail closed if required and reconcile/restart the core.

Faults are always delivered (not silently dropped) and carry the scheduler
generation/timestamp so the daemon can discard obsolete ones.

### Stage 2 P1-2 compatibility

`probeOK`/`pingOK` now also accept a successful sample with the expected status when
`ProbeResult.StatusCode` reflects a later failed sample. `hasExpectedSample` checks
the per-sample results first and falls back to the aggregate only when no samples
are present. This keeps the checker correct even if the adapter's aggregate status
shape has not been fixed yet, without weakening exact-status validation: a sample
must be `OK` with the configured expected status.

### Tests added (TDD)

- `TestCheckerProductionRejectionIsLocalFaultNotRemoteFailure`: repeated rejection
  never increments failures, preserves last known `HEALTHY`, records `LastFault`, and
  a subsequent genuine dual remote failure still becomes `UNHEALTHY`.
- `TestCheckerBrokenLocalListenerIsLocalFaultNotRemoteFailure`: broken production
  path with a healthy node-bound probe yields `FaultProductionPath`.
- `TestCheckerActualDualRemoteFailureUnderProductionIsUnhealthy`: both paths fail ⇒
  completed `UNHEALTHY` with failure count 1.
- `TestCheckerProductionFallbackRejectionIsLocalFault`.
- `TestCheckerCoreAndSelectionFaultsAreTyped`: unavailable/timeout/unsupported,
  no-selection/not-found, rejected map to the documented kinds and wrap sentinels.
- `TestCheckerProductionDiagnosisFallsBackToSecondNodeBoundTarget`.
- `TestCheckerProductionDiagnosisCoreErrorIsCoreFault`.
- `TestCheckerObsoleteGenerationDropsFaultWithoutRecording`.
- `TestCheckerAcceptsSuccessfulSampleWhenOverallStatusIsStale` (adapter P1-2 shape).
- `TestSchedulerObservesProductionPathFaultWithoutNodeFailure` and
  `TestSchedulerObservesCoreFaultInsteadOfDropping`: the scheduler delivers faults as
  `Completed=false`, does not ping, and does not drop them.

### Verification

```text
$ go test -count=1 ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	0.045s

$ go test -race -count=20 -timeout=120s ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	2.020s

$ go vet ./internal/healthcheck
exit 0

$ go test -cover ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	0.044s	coverage: 78.1% of statements

$ go test -race -count=1 ./internal/healthcheck ./internal/selector ./internal/core ./internal/core/fake ./internal/core/mihomo ./internal/supervisor ./internal/node ./internal/archtest ./internal/boundarytest
ok  	... all packages
```

## Review fixes — `docs/reports/healthcheck-review.md` (2026-12-06)

Reviewer verdict was FAIL on production-path defects. All P1 items and the P2
items are addressed in `internal/healthcheck` only; the selector fault contract
(`docs/reports/selector-fault-contract.md`) is consumed, not modified.

### P1-1 (Critical) — real-clock `Run` busy-spin and ignored cancellation

Root cause: `Run` computed `wait := nextWait(now)`, created a timer, then
recomputed `recheck := nextWait(clock.Now())` and `continue`d whenever
`recheck < wait`. On a real clock `Now()` always advances, so for any future-due
node `recheck` was strictly smaller and the loop spun forever, creating/stopping
timers and never reaching the cancellation `select`. The fake clock froze `Now()`
between the two calls, hiding it.

Fix:
- Removed the `recheck < wait` pattern. `Run` computes one `wait` and an absolute
  `deadline = now + wait`, records it as `expectedWake`, creates the timer, and
  then blocks in a `select` on `runCtx.Done()`, `wakeCh`, and `timer.C()`.
- A single post-timer check handles a clock that jumped past the deadline while
  the timer was created (fake jumps / real suspend): stop the timer, check
  cancellation, and dispatch again. This cannot spin because `nextWaitLocked`
  always returns a positive wait when nodes exist.
- `nextWaitLocked` now returns `(duration, blocked)` and never returns zero; due
  but capacity-blocked work waits on the finish `wakeCh`.
- Early wakes (`wakeCh`) rebase `expectedWake` to the current time so they are
  never mistaken for suspend.
- `Stop()`/context cancellation now terminate promptly.

Regression: `TestSchedulerRealClockRunDoesNotBusySpinAndCancels` uses a
`countingClock` wrapping `RealClock`, runs for 150 ms with 20 ms intervals, and
asserts fewer than 100 timers are created (the pre-fix loop created tens of
thousands) and that cancellation returns within 1 s. This is a real-elapsed
test, not a fake-clock test.

### P1-2 (High) — `Verify` must accept a working fallback target

`Checker.Verify` now applies the same primary-then-same-node-fallback policy as
the connectivity checks, both through `VerifyProductionPath=true`:

1. probe `vpn_connect`; exact status OK ⇒ success;
2. else probe `fallback_connect`; exact status OK ⇒ success (`DEGRADED` eligible);
3. canceled result ⇒ canceled error; otherwise `unavailable`/`rejected`.

A global primary-target outage no longer fails verification or cools down a
usable node. Regression: `TestCheckerVerifyAcceptsFallbackSuccessOnProductionPath`
(primary timeout, fallback 204 ⇒ `Verify` nil; both probes production-path, same
node) and `TestSelectorConnectsDegradedNodeWhenPrimaryTargetDown` (selector
connects the degraded node and applies no cooldown).

### P1-3 (High) — suspend detection false-positive on standby-only pools

Root cause: suspend was detected from an absolute inter-dispatch gap threshold
(`max(MaxResultAge, 3*ActiveInterval)` = 120 s = default `StandbyInterval`), so
every normal standby wake looked like suspend/resume.

Fix: suspend detection now compares the current time against `expectedWake`, the
instant `Run` expected its timer to fire. Deviation beyond a tolerance (active
interval, floor 1 s) in either direction is suspend-like; a normal standby wake
occurs at the expected instant (`extra ≈ 0`) and is not. Early wakes rebase
`expectedWake`. `invalidateLocked` also resets the baseline.

Regressions: `TestSchedulerStandbyIntervalIsNotSuspend` (fake clock, standby-only,
advance exactly one `StandbyInterval` ⇒ generation unchanged, no stale marking)
and `TestSchedulerSuspendDetectionUsesExpectedWakeNotAbsoluteGap` /
`TestSchedulerRealClockOverdueExpectedWakeInvalidates` (real clock, overdue wake ⇒
invalidate + stale).

### P1-4 (Medium-High) — faults must not become selector node failures

Per `docs/reports/selector-fault-contract.md`, `*Fault` now implements the
optional marker and the package asserts it at compile time:

```go
// NodeFailure reports that this error is not a remote node failure.
func (f *Fault) NodeFailure() bool { return false }

var _ selector.NodeFailureClassifier = (*Fault)(nil)
```

The selector classifies the marker as `ProbeFailureBackend`, aborts the round,
fails closed, and applies **no** cooldown. No selector import of healthcheck and
no healthcheck import of a concrete adapter. Regression:
`TestCheckerFaultAbortsSelectorRoundWithoutCooldown` (not-ready core ⇒
`OutcomeBackendFault`, no cooldown, wrapped `core.ErrNotReady`),
`TestFaultClassifiesAsBackendForSelector` (core/production-path/selection faults ⇒
`ProbeFailureBackend`), `TestFaultImplementsSelectorMarker`.

### P2 items

- P2-1: test-only `waitIdle` moved to `scheduler_testhelper_test.go`; production
  no longer exposes an unused quiescence method. The scheduler still broadcasts
  `idle` in `finishJob` for the test helper.
- P2-2: real-clock `Run` test added (see P1-1).
- P2-3: documented connectivity vs ping sample semantics. Connectivity issues
  exactly one request per target (binary reachability); `Samples`/`Aggregate` are
  honored for ping only. `hasExpectedSample` documents the partial-success rule.
- P2-4: cancellation is no longer a fault. `classifyProbeError` returns `nil` for
  canceled errors and `classifyProbeResult` no longer maps `canceled` to a fault;
  `CheckConnectivity`/`CheckPing`/`Verify` return a canceled error and the
  scheduler drops canceled cycles without observing node health. Timeouts from the
  core remain `FaultCore` (target timeouts are data in `ProbeResult`). Regressions:
  `TestCheckerCancellationIsNotCoreFault`,
  `TestCheckerCanceledProbeResultIsNotCoreFault`.

### Verification (real-clock included)

```text
$ go test -race -count=20 -timeout=120s ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	5.187s

$ go test -race -run 'TestSchedulerRealClockRunDoesNotBusySpinAndCancels' -count=40 -timeout=120s ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	7.072s

$ go test -race -run 'TestSchedulerStandbyIntervalIsNotSuspend|TestSchedulerRealClock|TestSchedulerRunUsesInjectedClock|TestSchedulerPrioritizes|TestSchedulerBounds|TestSchedulerCancels|TestSchedulerSuspend' -count=40 -timeout=120s ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	9.635s

$ go test -race -count=1 ./internal/healthcheck ./internal/selector ./internal/archtest ./internal/boundarytest
ok  	... all packages

$ go vet ./internal/healthcheck
exit 0

$ go test -cover ./internal/healthcheck
ok  	github.com/Technik12345/kurcl/internal/healthcheck	0.199s	coverage: 79.7% of statements
```

### Daemon coordination

- Round-level faults from the selector now surface as
  `selector.OutcomeBackendFault` plus a wrapped typed error; the daemon must fail
  closed and reconcile the core, not cool down the node. `CycleResult.Fault` keeps
  the scheduler-side contract (`Completed=false`).
- `internal/node` currently has an unrelated build failure from concurrent work
  (`RedactTransportPath`); it is outside healthcheck ownership and was not touched.
