# Health-check review — Stage 4 `internal/healthcheck`

Date: 2026-12-06
Reviewed commits:

- `dd2cf9c` `feat(stage4): core-neutral healthcheck checker and scheduler`
- `0bf5c0f` `fix(stage4): make scheduler completion handoff deterministic in tests`
- `e4b910c` `fix(healthcheck): separate local production-path faults from remote failures`

Scope: `internal/healthcheck/` only, plus its contract with
`internal/selector` and `internal/core`. No implementation files were edited by
this review. The daemon reconciliation half of Stage 4, storage persistence,
gRPC/CLI/TUI wiring and composition are treated as in-progress and are **not**
counted as defects here.

Baseline spec: `TASK.md` §6, §7, §8, §16.

## Verdict

| Area | Verdict |
|---|---|
| Spec compliance (§6 exactly three checks, same-node fallback, failure accounting, comparable latency, bounds, cancellation/revision, production-path check) | **FAIL — two blocking defects, one high-severity defect** |
| Code quality | **NEEDS FIXES — structure is good, but a production loop defect and a verifier/selection contradiction must be corrected** |
| Test evidence | **PASS for the covered fake-clock paths; the real-clock `Run` path is untested and is where the blocking defect lives** |

The checker half (three checks, same-node fallback, median ping, invalid-timing
handling, in-progress separation, generation guards, typed faults, production
diagnosis) is well structured and mostly correct. The scheduler half has a
production-only defect that the fake clock structurally hides, and the
`PathVerifier` contradicts the fallback policy. These are not "missing later
daemon wiring"; they are in-package behavioral bugs on the production path.

## Prioritized findings

### P1-1 (Critical) — `Scheduler.Run` busy-spins on a real clock and never observes cancellation

`internal/healthcheck/scheduler.go:244-271` (guard at `:259`).

```go
now := s.clock.Now()
s.dispatch(now)
...
wait := s.nextWaitLocked(now)
timer := s.clock.NewTimer(wait)
recheck := s.nextWaitLocked(s.clock.Now())   // Now() advanced by a few ns
if recheck < wait {                          // always true for a future-due node
    timer.Stop()
    continue
}
select { case <-runCtx.Done(): ... case <-s.wakeCh: ... case <-timer.C(): }
```

On a real clock `nextWaitLocked` returns `nextDue - now`. The second call uses a
later `now`, so `recheck` is strictly smaller than `wait` for any node whose
`nextDue` is in the future. The loop therefore `continue`s before ever reaching
the `select`, so it:

1. spins at 100% CPU creating and stopping timers, and
2. never evaluates `<-runCtx.Done()`, so `Stop()` / context cancellation does
   not terminate `Run`.

Reproduced against the reviewed tree in a throwaway harness under `/tmp/opencode`
(no repo edits):

```text
timers created in 200ms: 21,471,832   generation: 1
Run ignored ctx cancel after 2s       (active node and standby-only both)
```

When there are **no** nodes, `nextWaitLocked` returns the constant
`StandbyInterval` both times, so `recheck == wait` and the loop sleeps. That is
why "no nodes" looked fine and why every fake-clock test passes: the fake
`Now()` does not advance between the two calls, so `recheck == wait`. The defect
only exists on the real clock, which no test exercises.

Impact: a daemon that starts the scheduler burns a core continuously and cannot
stop it via `Stop()`/context, leaking the goroutine across shutdown/reload. This
is on the production path, not composition.

Fix direction: compute `wait` once and let the timer be authoritative; or compare
against a tolerance/`timer` deadline rather than raw `recheck < wait`; and always
re-check `runCtx` each iteration before `continue`. Add a real-clock `Run`
cancellation test (short interval) so this cannot regress.

### P1-2 (High) — `Checker.Verify` rejects `DEGRADED` nodes, so a working fallback target cannot be selected

`internal/healthcheck/checker.go:422-441` (probe at `:429`).

`Verify` probes **only** `vpn_connect` through the production path:

```go
result, err := c.core.Probe(ctx, c.request(selection.NodeID, core.ProbeVPNConnect, c.cfg.VPNConnect, 1, true))
...
if probeOK(result, c.cfg.VPNConnect) { return nil }
return core.NewError(..., "production path "+failureText(result))
```

But §6 states a successful `fallback_connect` means the node remains usable
(`DEGRADED`) and must not be disconnected. `ProbeCandidate` correctly returns
`DEGRADED` when primary fails and fallback succeeds, and the selector correctly
admits `HealthDegraded` candidates (`internal/selector/selector.go:397-399`).
The selector then calls this verifier, which fails the candidate because the
primary target is down, cools it down (`selector.go:500`), and fails the round
closed.

Reproduced (primary target down, fallback + ping work through the same node):

```text
ProbeCandidate: connectivity=DEGRADED pingValid=true
Checker.Verify: error = healthcheck.Verify: unavailable: production path timeout
selector.Connect: state=no_available_nodes node=""
  attempt ... stage=verify reason=healthcheck.Verify: unavailable: production path timeout
```

Consequence: a global primary-target outage, or any node that is censored only
on the primary target, makes **every** candidate unselectable and cools healthy
nodes down — exactly the scenario §7's acceptance row "A primary fails; fallback
works → A stays active" requires to keep working. This defeats the fallback
mechanism at the moment it matters.

Fix direction: `Verify` must apply the same primary-then-same-node-fallback
policy as `CheckConnectivity` (accept either target), and must not classify a
target-level failure as a hard verification failure when the fallback target
succeeds. A `DEGRADED` selection should verify successfully.

### P1-3 (High) — Suspend detection false-positives for standby-only pools

`internal/healthcheck/scheduler.go:488-505` (threshold at `:498-504`).

```go
threshold := s.cfg.MaxResultAge
if minimum := 3 * s.cfg.ActiveInterval; minimum > threshold { threshold = minimum }
if gap > threshold { s.invalidateLocked(now) }
```

With defaults `MaxResultAge = 120s`, `3*ActiveInterval = 30s`, so
`threshold = 120s` — exactly `StandbyInterval`. A standby-only pool (no active
node: `IDLE` / `NO_AVAILABLE_NODES`) sleeps until a standby node's `nextDue`,
which is `finishJob` time + `120s`. On wake the gap is `120s + scheduling
overhead > 120s`, so every normal standby cycle is treated as suspend/resume:
generation advances, `MarkStale()` fires, in-flight work is cancelled and every
node is rescheduled immediately.

Reproduced with a controlled clock (standby-only, one normal interval, no
suspend):

```text
after initial dispatch:        gen 1  stale 0
after one standby interval:    gen 2  stale 1   (expected: unchanged)
after two standby intervals:   gen 3  stale 2
```

Note the interaction with P1-1: on a real clock the busy-spin updates `lastTick`
continuously, so the gap stays near zero and this false positive is masked.
Fixing the spin alone will surface this immediately. Both must be fixed
together.

Scope nuance: with an active node, dispatch runs every `ActiveInterval` (10s) and
resets `lastTick`, so the gap stays below the threshold. The defect is real for
standby-only pools and for any config where the longest inter-dispatch gap can
exceed `max(MaxResultAge, 3*ActiveInterval)` (the default equality makes it a
boundary bug).

Fix direction: base suspend detection on the expected next wake, not on an
absolute threshold that can equal a normal interval; e.g. `gap > threshold +
expectedSleep`, or track `lastTick` only across idle wakeups, or require the gap
to exceed the maximum configured interval by a clear margin. Add a standby-only
fake-clock test that advances exactly one `StandbyInterval` and asserts the
generation does **not** change.

### P1-4 (Medium-High, cross-layer) — Faults returned by `ProbeCandidate` become selector node failures and cooldowns

`internal/healthcheck/checker.go:387-398` correctly returns the typed fault as an
error from `ProbeCandidate`:

```go
if outcome.Fault != nil { return selector.CandidateProbe{}, outcome.Fault }
```

But `internal/selector/selector.go:392-395` treats **any** probe error as a node
failure and cools the node down:

```go
if probe.err != nil {
    attempts = append(attempts, Attempt{... Stage: AttemptProbe, Reason: probe.err.Error()})
    s.cooldown(probe.node.ID)
    continue
}
```

Reproduced with a not-ready core (a control-plane fault, not a remote failure):

```text
ProbeCandidate err: healthcheck.vpn_connect: healthcheck fault core: ... not_ready
selector.Connect: state=no_available_nodes
node cooldown after a CORE fault: active=true until=+30s
```

The healthcheck-side contract (faults are data, never node health, never
cooldown) is correct and well documented. The gap is that the `selector.Prober`
interface cannot distinguish a typed `*healthcheck.Fault` from a genuine node
probe failure, so the caller does exactly what the fault contract forbids. This
is a real semantic gap that will bite unless the daemon wraps `Checker` in a
`Prober` that maps `AsFault(err)` to a skipped/incomplete attempt (or the
selector learns to not cool down fault-classified errors). It is not "missing
wiring" in the sense of an unimplemented feature; the current contract makes the
wrong behavior the default.

Fix direction: keep the checker contract, but ensure the composition layer (or
the selector) never cools down a node for a typed fault. At minimum, document
that `Checker` must not be passed directly as `selector.Prober` without a
fault-aware wrapper.

### P2-1 (Medium) — Test-only `waitIdle` lives in the production scheduler file

`internal/healthcheck/scheduler.go:478-486` adds an unexported
`waitIdle()`/`sync.Cond` used only by tests. It is harmless at runtime, but it
puts test synchronization into production code and is not covered by a
production contract. The flake fix itself is sound and correctly addresses the
observer-before-`finishJob` ordering. Move the helper to a `_test.go` file (the
`sync.Cond` can stay if needed for a legitimate production quiescence API, but
it currently has no production caller).

### P2-2 (Medium) — No real-clock `Run` test; fake clock structurally hides P1-1

All scheduler `Run` tests use the fake clock (`scheduler_test.go`), whose `Now()`
is frozen between the `wait`/`recheck` calls, so the `recheck < wait` branch is
never taken. This is the direct reason P1-1 escaped. Add at least one test with
`RealClock` and a short interval that asserts `Run` returns promptly on context
cancel (and, optionally, that timer creation is bounded).

### P2-3 (Low) — `hasExpectedSample` accepts a partial-sample success as full health

`internal/healthcheck/checker.go:596-623`. `probeOK`/`pingOK` return true if any
single sample is `OK` with the expected status, even when the aggregate result
also contains failures. For ping this matches §6 ("median of successful values")
and is intentional for the adapter's P1-2 result shape. For connectivity with
`Samples > 1` it means one success out of N counts as `HEALTHY`. The default
connectivity `Samples` is 1, so this is not currently reachable by default, but
if a user configures multi-sample connectivity it silently weakens the check.
Document the semantics or require all samples for connectivity.

### P2-4 (Low) — Non-context cancellation classified as `FaultCore`

`internal/healthcheck/fault.go:79-91` maps everything not `ErrRejected` /
`ErrNoSelection` / `ErrNotFound` to `FaultCore`, including a wrapped
`context.Canceled` when `ctx.Err()` is nil (e.g. a per-sample cancellation from
the adapter). In `checkConnectivity` a real context cancellation is handled
first (`ctx.Err()`), so this is an edge case, but a per-sample cancel would be
reported as a core fault rather than a canceled/incomplete cycle. Consider
mapping `core.ErrCanceled`/`context.Canceled` to a non-fault canceled outcome.

## What is correct (verified, not just claimed)

- Exactly three logical check types via the neutral `core.ProbeKind` constants;
  no adapter import in `internal/healthcheck`.
- `fallback_connect` runs only after a failed primary and only on the same node;
  fallback-only success is `DEGRADED`; dual failure is `UNHEALTHY` with a failure
  reason; consecutive failures increment only on completed dual failure and reset
  on primary/fallback success.
- Ping uses `cfg.Ping.Samples` (default 3) and `AggregateMedian`; invalid ping is
  `Valid=false` with a reason, never a zero-latency success; target and completion
  timestamp are carried.
- Comparable-endpoint semantics: the checker never compares primary and fallback
  timings; the selector's `comparisonTarget` picks one endpoint per round and
  ranks only matching samples. The "primary globally down → shared fallback
  endpoint" test passes.
- In-progress state is independent of last-known health; cancellation and
  obsolete generations clear in-progress without overwriting last-known results.
- Scheduler bounds: global concurrency, per-node no-overlap, priority for active
  and failover candidates, bounded standby queue (`2 × concurrency`) with
  standby eviction. Bounds are correct; the loop defect in P1-1 is separate from
  the queue/concurrency logic.
- Active node uses `CheckConnectivityProduction`; standby/failover candidates use
  node-bound probes; only the active node touches the production path.
- Fault classification (`fault.go`) correctly separates rejected/no-selection/
  not-found/core from remote target failures, and `CheckConnectivityProduction`
  diagnoses dual production failure with node-bound probes to distinguish a
  broken local listener from a true remote outage. Faults are delivered as
  `Completed=false`, never counted as node failures, never pinged, and dropped on
  obsolete generations.
- `0bf5c0f` flake fix is correct: the flake was observer-before-`finishJob`
  ordering, not a data race; `waitIdle` is deterministic. I reproduced the
  pre-fix flake (`-race -count=20`) and confirmed the fix removes it; I did not
  re-run the broad suite per instruction.

## Evidence and method

- Read `TASK.md` §6/§7/§8, `docs/reports/healthcheck.md`,
  `docs/implementation-progress.md`, and the three commits.
- Confirmed the working tree `internal/healthcheck` is identical to `e4b910c`
  (`git diff --stat e4b910c -- internal/healthcheck` empty).
- Reproduced P1-1, P1-2, P1-3, P1-4 with standalone harnesses under
  `/tmp/opencode` against a pinned worktree at `e4b910c`; no repository files
  were modified.
- Did not re-run the broad `go test -race ./...` or the `-count=20/50/100` suites
  already evidenced in `docs/reports/healthcheck.md`; there was no concrete
  reason to distrust them. The package's own tests pass because they use a
  frozen fake clock, which is precisely why P1-1 is not caught.

## Required before acceptance

1. Fix P1-1 (real-clock spin / cancellation) and add a real-clock `Run` test.
2. Fix P1-2 (`Verify` must accept a working fallback target for `DEGRADED`).
3. Fix P1-3 (suspend threshold false positive for standby-only pools).
4. Decide P1-4 (fault-aware `Prober`/selector cooldown) in the composition or
   selector layer, or explicitly document that `Checker` must be wrapped.

P2 items are non-blocking but should be addressed with the same change.
