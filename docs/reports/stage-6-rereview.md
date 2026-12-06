# Stage 6 Re-Review — P1/P2 remediation and P1-1 closure

Date: 2026-12-06
Reviewer: independent scoped re-review
Scope: `6763515`, `641c293`, and the P1-1 closure `03c9872`; current TUI tree,
`docs/reports/stage-6.md`, `docs/reports/tui-contract.md`, against
`docs/reports/stage-6-review.md`. No implementation changes made.

## Verdict

**Approved — P1-1 closed; all prior P1/P2 findings resolved.**

`03c9872` makes `DEGRADED` a real connectivity aggregate state and ranks it
above `UNHEALTHY`, so the exact daemon wire shape (`vpn=DEGRADED,
fallback=DEGRADED`) and fallback-first ordering stay `DEGRADED`. Ping remains
latency-only. The change is confined to `recomputeAggregateHealth` plus tests
and docs; no state-reset or cursor logic changed, so it introduces no new
stale-health path. All 77 top-level TUI tests pass, including the new exact
`TestEvent`/`Progress` fixtures; race, vet and gofmt are clean.

## Prior findings status

| ID | Status | Evidence |
|---|---|---|
| P1-1 aggregate health vs ping | **Closed** | real aggregate `DEGRADED` accepted, ping latency-only (`update.go:1612-1647`); `TestReviewRealAggregateDegradedConnectivity`, `TestReviewRealTestStreamAggregateDegraded`, `TestReviewPingOnlyNeverChangesAggregateHealth`, `TestReviewPingResultDoesNotMaskConnectivityFailure` |
| P1-2 in-flight snapshot rollback | Fixed | `TestReviewSnapshotInFlightDoesNotRevertNewerEventState`; changed-gen reset via `TestNewSnapshotIDResetsEventCursorForDaemonRestart`, `TestDaemonRestartRestartsLogAndTrafficStreams` |
| P1-3 Logs view empty on entry | Fixed | `TestReviewLogsViewShowsBufferedLogsOnSwitch`; `switchView` rebuilds at `update.go:179-185` |
| P1-4 terminal escape injection | Fixed | `TestReviewTerminalEscapesAreSanitized`, `TestReviewRPCErrorAndConfigAreSanitized`, `TestReviewTextInputSanitizesControlCharacters`; sanitize-before-style in `state.go:390-414`, `views.go` |
| P2-1 cumulative vs delta traffic | Fixed | `TestReviewTrafficDeltaSemantics`, `TestTrafficRateUsesDeltaSamples`; proto `common.proto:277-280` and `tui-contract.md:114-119` say deltas |
| P2-2 snapshot-id/resync after dedupe | Fixed | `TestReviewSnapshotIDChangeWithLowerSequenceTriggersResync`, `TestReviewResyncRequiredWithLowerSequenceTriggersResync`; checks precede dedupe at `update.go:1305-1318` |
| P2-3 stale health / endless loading | Fixed | `TestReviewDetailErrorIsVisibleNotLoading`, `TestReviewPeriodicRefreshRequestsSnapshot`; 15s tick, context-bound RPCs |

## P1-1 closure detail (`03c9872`)

New precedence (`internal/tui/update.go:1629-1646`):

1. `vpn == HEALTHY` → `HEALTHY`
2. `vpn == DEGRADED` or `fallback == DEGRADED` or `fallback == HEALTHY` →
   `DEGRADED`
3. `vpn == UNHEALTHY` → `UNHEALTHY`
4. both `UNKNOWN` → keep snapshot value
5. otherwise → `UNKNOWN`

Verified against both event shapes (source review plus temporary overlay, not
committed):

| Shape | Input | Result |
|---|---|---|
| real aggregate | `H,H` | `HEALTHY` |
| real aggregate | `D,D` | `DEGRADED` |
| real aggregate | `U,U` (either order) | `UNHEALTHY` |
| per-check | `U,H` (fallback-only) | `DEGRADED` |
| per-check | `U,UNSPECIFIED` | `UNHEALTHY` |
| per-check | `H,UNSPECIFIED` | `HEALTHY` |
| fallback-first | `D` then `U` (or `U` then `D`) | stays `DEGRADED` |

Ping is never consulted: `applyHealthResult` routes `PING` to `LatencyMs` only
and never calls `recomputeAggregateHealth` (`update.go:1575-1590`);
`TestReviewPingOnlyNeverChangesAggregateHealth` proves a ping-only `UNHEALTHY`
leaves aggregate health unchanged.

The exact fixtures are real wire shapes: `TestReviewRealTestStreamAggregateDegraded`
drives `handleTestEvent` with `TestEvent{Progress{Completed,Total}, Result,
Done}` in both orders and asserts `opCompleted/opTotal`, the per-step health and
the final `done=true` state. `TestReviewRealAggregateDegradedConnectivity`
covers the aggregate pair, ping before/after, fallback-first primary failure and
partial states.

## Stale-health / scope check

- `03c9872` changes only `recomputeAggregateHealth`, its regression tests and
  docs. Snapshot application, generation resets, stream recreation, cursor
  logic and the 15s refresh are untouched, so no new stale path is introduced.
- The new `DEGRADED` inputs do not persist stale state across completed cycles:
  every completed aggregate cycle emits both connectivity events, and a new
  snapshot clears `nodeConnectivity` (`update.go:731`, `:749`).
- Non-blocking nit (pre-existing, not reachable on the current wire): a single
  connectivity result with `UNKNOWN` while the other is `UNSPECIFIED` falls to
  the `default` branch and shows `UNKNOWN` rather than retaining the snapshot;
  the daemon only emits `HEALTHY`/`DEGRADED`/`UNHEALTHY` for completed
  connectivity results, and faults emit an error instead of a result.

## Verification

```sh
go test ./internal/tui -count=1          # ok, 77 top-level tests (85 incl. subtests)
go test -race ./internal/tui -count=1    # ok
go vet ./internal/tui                    # clean
gofmt -l internal/tui                    # clean
go build ./internal/tui ./pkg/client ./internal/cli ./cmd/kurctctl   # ok
go test ./pkg/client ./internal/cli -count=1                         # ok
```

Client path: the binary is now `cmd/kurctctl` (rename `2b16666`), and
`cmd/kurctctl` builds and wires `tui.Run` through `internal/cli`.

## Minor notes

- The Stage 6 report and contract now accurately describe the aggregate-vs-
  per-check ambiguity and the `DEGRADED > UNHEALTHY` precedence; the earlier
  overstated-claim note no longer applies.
- No P3 expansion was reviewed, per the scoped brief.
