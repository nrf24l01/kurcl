# TUI API support — progress ledger

Owner: API/backend worker. Scope is the additive backend/API support for
`TUI_SPEC.md` §10.4 plus the P1/P2 remediation of
`docs/redesign/reviews/api-review.md`. No UI or concrete adapter edits.

## Landed in the additive API change

| Area | API | Evidence |
|---|---|---|
| Capability axes + reasons | `core.SupportState`, `core.AvailabilityState`, `core.Reason`, `core.CapabilityStatus`, `core.Diagnostics`, optional `core.DiagnosticsProvider` | `internal/core/diagnostics.go` |
| Core diagnostics RPC | `CoreService.GetDiagnostics`, `pkg/client.ExtendedAPI.CoreDiagnostics` | `internal/rpc/core_service.go`, `pkg/client` |
| Snapshot coherence | `DaemonStatus.revision/retry/socks5/pool/operations/stream statuses`; `GetSnapshotResponse.pool/socks5/operations/core_diagnostics/revision` | `internal/rpc/convert.go` |
| Per-check outcomes | `HealthCheckResult.outcome/expected_status/stale/failure_code` | `internal/daemon/persist.go`, `internal/daemon/status.go` |
| Node projections | `NodeSummary.eligibility/eligibility_reason/load_state/compatibility_*/tested/loaded/in_pool/cooldown_until` | `internal/daemon/eligibility.go`, `internal/daemon/status.go` |
| Daemon log independence | `MonitorCapabilities.Logs=true`; separate core-log status, log sources, bounded `LogHistory` | `internal/daemon/diagnostics.go`, `internal/daemon/test.go` |
| Typed resync | `ERROR_CODE_RESYNC_REQUIRED`; `client.ErrResyncRequired`, `client.IsResyncRequired` | `internal/rpc/errors.go`, `pkg/client/errors.go` |
| Traffic | `TrafficSample.interval/session_up_bytes/session_down_bytes` from one daemon pump | `internal/daemon/traffic.go` |
| Subscription edit | `SubscriptionService.Edit`, revision conflict, retained masked URL, explicit replacement, fetch mode validation | `internal/subscription/manager.go`, `internal/storage/sqlite/subscriptions.go`, `internal/rpc/subscription_service.go` |
| Subscription metadata | `revision/last_attempt/last_success/next_refresh/fetch_mode/shared_node_count`, remove impact | migration `0004_tui_projection.sql` |
| Config projection | typed read-only categories, `revision`, `ConfigApplyState`, `restart_required` | `internal/app/config.go`, `internal/rpc/config_service.go` |
| Operations | `Operation` accepted/running/completed + real progress; test and refresh ops in snapshot | `internal/daemon/operations.go`, `internal/app/operations.go` |

## API review fixes (P1/P2)

All prior P1 findings from `docs/redesign/reviews/api-review.md` are closed in
the owned proto/neutral-daemon/app/rpc/client/storage/subscription surface. All
P2 findings, including P2-2/P2-A/P2-B and P2-8, are closed in the third
re-review (see the final section). No field numbers changed; one additive
migration was added. The re-review sections below record the evidence and the
intermediate state.

| ID | Fix | Regression test |
|---|---|---|
| P1-1 | Snapshot evaluates one pure eligibility projection per read (`internal/daemon/eligibility.go`); status reads no longer mutate runtime policy. Stale exclusion maps are ignored and cleared on membership change. A closed version gate is `UNKNOWN` + typed version reason, never `NODE_INCOMPATIBLE`; capacity nodes are explicitly `CAPACITY_EXCLUDED`. | `TestSnapshotDisconnectedComputesEligibility`, `TestSnapshotIgnoresStaleExclusionMaps`, `TestSnapshotVersionGateReasonIsVersionMismatch` |
| P1-2 | `CoreService.Status/Capabilities`, `GetDiagnostics` and `GetSnapshot.CoreCapabilities` all derive from the same adapter diagnostics. Snapshot passes its diagnostics; typed support is authoritative over adapter booleans; starting/stopping maps to `CORE_STARTING`/`CORE_STOPPED`, not `CAPABILITY_UNSUPPORTED`; pinned-version gate is `SUPPORTED/BLOCKED VERSION_MISMATCH`. | `TestCapabilityStatusIsConsistentAcrossDiagnosticsAndSnapshot`, `TestStartingSupportedCapabilityIsNotUnsupported` |
| P1-3 | Manual fallback after primary success is `NOT_NEEDED` + `PRIMARY_SUCCEEDED`; no synthetic failure. | `TestManualFallbackTestAfterPrimarySuccessIsNotNeeded` |
| P1-4 | `0005_health_outcome_backfill.sql` backfills legacy outcome/failure-code from stored state/category/reason, never inventing `PASS` or an expected status; `failure_code` is persisted and reconstructed. | `TestLegacyHealthRowsAreBackfilledOnUpgrade`, `TestPersistedPrimarySuccessFallbackIsNotNeededInSnapshot` |
| P2-1 | Eligible ID set built once per snapshot; per-node projection is map-lookup only. | `BenchmarkSnapshot5000Nodes` |
| P2-2 | One daemon-owned traffic pump fans out samples. Session counters and interval are coherent across subscribers, survive one client cancelling, and reset only on daemon restart. The daemon does not derive a rate. **Closed in the third re-review, including P2-A/P2-B.** | `TestTrafficSessionCountersAreSharedAcrossSubscribers`, `TestTrafficSubscribersCloseWhenCoreStreamEnds`, `TestTrafficTotalsAccountingHandlesDuplicateSkipAndReset` |
| P2-3 | Operations never overwrite a client ID, never evict running entries, re-register evicted completions, stay bounded, and keep message-only errors. Generated IDs include the operation kind. | `TestOperationsAreBoundedAndNeverEvictRunning` |
| P2-4 | Refresh-all emits progress events then exactly one terminal `Done` carrying `SUCCEEDED/FAILED/CANCELED`, real progress and error detail; cancellation is terminal too. | `TestRefreshAllEmitsTerminalOperationWithRealProgress`, `TestRefreshAllCancellationEmitsTerminalCanceled`, `TestTestNodesCancellationEmitsTerminalCanceled` |
| P2-5 | Subscription edit is a SQL CAS `WHERE id = ? AND revision = ?`; `RowsAffected==0 -> ErrRevisionConflict -> ABORTED/REVISION_CONFLICT`; no-op edits do not bump revision; masked URL retention/replacement unchanged. | `TestConcurrentSubscriptionEditConflictsAreTyped`, `TestNoOpSubscriptionEditDoesNotBumpRevision` |
| P2-6 | SOCKS verification is invalidated on selection clear, disconnect, stop, failover, reload failure and core faults. A daemon-verified path promotes `VERIFIED` even without adapter listener metadata. | `TestDisconnectInvalidatesSocksVerification` |
| P2-7 | Compatibility reason for `UNKNOWN` support is the version/unknown reason, never `NODE_INCOMPATIBLE`. | `TestSnapshotVersionGateReasonIsVersionMismatch` |
| P2-8 | Per-node `lastChecks`, `lastHealth` and `loaded` maps are pruned on every membership change, including disconnected/restart-suppressed. **Closed in the third re-review.** | `TestMembershipChangePrunesNodeState`, `TestMembershipChangePrunesNodeStateWhileDisconnected` |
| node redaction | Narrow `internal/rpc` regression using the real `nodeDetailToProto` converter and protojson: synthetic typed + nested `xhttp.download-settings` pins absent, non-secret path/host/mode/header/REALITY public key preserved. No node/adapter edits; synthetic pins only. | `TestNodeDetailProtoJSONRedactsNestedPins` |

### Second re-review closure (history; superseded by the third re-review)

Re-reviewed after `b9375f2` + `7c8014f` + `ae07ebf`. `b9375f2` is labelled
“docs” but its diff also carries the API code and migration; this ledger keys
off the diff, not the label. Full details and line citations are in
`docs/redesign/reviews/api-review.md`.

| Prior ID | Status | Evidence / residual |
|---|---|---|
| P1-1 | Closed | `internal/daemon/eligibility.go`; pure per-snapshot projection; cached exclusions cleared on membership change. |
| P1-2 | Closed | `internal/rpc/convert.go` diagnostics-aware capability conversion; `TestCapabilityStatusIsConsistentAcrossDiagnosticsAndSnapshot`, `TestStartingSupportedCapabilityIsNotUnsupported`. |
| P1-3 | Closed | `internal/daemon/test.go` returns `NOT_NEEDED`/`PRIMARY_SUCCEEDED`; `TestManualFallbackTestAfterPrimarySuccessIsNotNeeded`. |
| P1-4 | Closed | `migrations/0005_health_outcome_backfill.sql`; persisted `failure_code`; `TestLegacyHealthRowsAreBackfilledOnUpgrade`. |
| P2-1 | Closed | Eligible set built once; `BenchmarkSnapshot5000Nodes` = 10,173,875 ns/op, 15,368,112 B/op, 4,201 allocs/op (linear). |
| P2-2 | **Partial / regression** | Shared pump and counters work across subscribers, but the pump does not close subscribers when the core stream ends (P2-A below), and the source-unit assumption is imprecise (P2-B below). |
| P2-3 | Closed | Collision-safe IDs, running entries never evicted, message-only errors retained; `TestOperationsAreBoundedAndNeverEvictRunning`. |
| P2-4 | Closed | Progress-only events then one terminal `Done`; `TestRefreshAllEmitsTerminalOperationWithRealProgress`, `TestRefreshAllCancellationEmitsTerminalCanceled`, `TestTestNodesCancellationEmitsTerminalCanceled`. |
| P2-5 | Closed | SQL CAS `WHERE id = ? AND revision = ?`; `RowsAffected==0 -> ErrRevisionConflict`; no-op edits do not bump revision. |
| P2-6 | Closed | `invalidateSocks` on selection clear/stop; `TestDisconnectInvalidatesSocksVerification`. |
| P2-7 | Closed | `UNKNOWN` support carries the version/unknown reason; `TestSnapshotVersionGateReasonIsVersionMismatch`. |
| P2-8 | **Partial** | `pruneNodeState` runs only from `ensureCore`; disconnected/restart-suppressed membership changes return before it. |
| NodeDetail nested pin | Closed | Real `nodeDetailToProto` + protojson with synthetic pins; `TestNodeDetailProtoJSONRedactsNestedPins`. |

New findings from the re-review:

- **P2-A (traffic lifecycle):** `internal/daemon/traffic.go:95-147` does not
  close `trafficSubs` when the core `/traffic` stream ends. `WatchTraffic`
  subscribers (and therefore the gRPC stream) hang instead of returning EOF, so
  the TUI freezes and never reconnects. Reproduced with an overlay test:
  `traffic subscriber did not close after the core traffic stream ended`
  (`/tmp/opencode/apireview2/traffic-overlay.log`, exit 1). Fix: close all
  subscriber channels and clear the map on pump exit, and make removal
  idempotent.
- **P2-B (traffic units):** pinned Mihomo `v1.19.34` `/traffic` `up`/`down` are
  the last **1-second statistic blip**, not a delta from the previous emission
  and not a cumulative counter. Source: `hub/route/server.go:371-405` (1s
  ticker, `t.Now()`, also emits `upTotal`/`downTotal`) and
  `tunnel/statistic/manager.go:71-73,115-121` (`handle` swaps temp counters into
  blip every 1s). The adapter discards the totals (`streams.go:146-159`), so
  summing blips into session counters can drift from `upTotal`/`downTotal` on
  duplicate/skipped blips, and `UpBytes/Interval` is only correct while
  `Interval` is ~1s. Use the totals with reset handling, or document 1s buckets
  and divide by 1s. The fake-counter test cannot detect this.

P3 residuals (not changed in this pass; classification in the review): `GetStatus`
extra fields, `PoolSummary` reason breakdown, config reload
`VALIDATION_FAILED`/active-status conflation, typed subscription/resync reason
misuse, `dropped_before`, remove-impact false negative, `TestNodes(All)`
eligibility filter, partial `lastChecks` prune, SOCKS invalidate reason, monitor
starting/stopping reason, dead `capabilitiesToProto`, invalid-refresh operation
leak, and adapter `LastValidationError`. The remove-impact and test-all items are
mandatory TUI_SPEC behaviors; the rest are nice-to-have/cleanup.

### Raw traffic source check (corrected)

`internal/core/mihomo/streams.go` maps `/traffic` `up`/`down` into
`core.TrafficSample.UpBytes/DownBytes`. Source verification against the pinned
`v1.19.34` shows those fields are **bytes in the last 1-second statistic
window**, not a delta from the previous `/traffic` emission; the source also
provides `upTotal`/`downTotal`, which the adapter currently discards. The daemon
pump sets `Interval` from receipt time and sums the blips into session counters.
This is approximately correct at a steady 1 Hz but can drift on duplicate/skipped
blips and under-report a rate when `Interval` is not ~1s. The adapter/daemon
should diff `upTotal`/`downTotal` with reset handling (or document the 1s-bucket
semantics and use `UpBytes/1s`); an opt-in real-`/traffic` test or a
duplicate/skip fixture is required before calling the counters exact.

## Verification (re-review, current tree)

Owned gates were re-run unpiped against the current working tree, with full
stdout+stderr redirected per command and the exit code captured separately
(logs under `/tmp/opencode/apireview2/`).

| Gate | Exit | Log |
|---|---|---|
| `go build ./cmd/kurcld` | 0 | `build-kurcld.log` / `.exit` |
| `go build ./...` | 0 | `build-all.log` / `.exit` |
| `go test -count=1` on daemon, app, rpc, rpc/contract, storage/sqlite, subscription, subscription/parser, pkg/client, api, core, events, healthcheck | 0 (each) | `test-*.log`, `test-exits.txt` |
| `go test -race -count=1` on daemon, app, rpc, rpc/contract, storage/sqlite, subscription, pkg/client, api | 0 (each) | `race-*.log`, `race-exits.txt` |
| `go test -race -count=1` on core, events, healthcheck | 0 (each) | `race2-*.log`, `race2-exits.txt` |
| `go vet` on owned packages and core/events/healthcheck/contract | 0 | `vet.log` / `.exit` |
| Targeted new regressions (daemon, app, rpc, sqlite) | 0 | `new-*-tests.log`, `redact-test.log` |
| `BenchmarkSnapshot5000Nodes -benchtime 20x` | 0 | `bench.log` |
| `MIHOMO_BINARY=/usr/bin/mihomo go test -race -count=2 -run TestMihomoHysteria2CertificatePinEndToEnd ./internal/core/mihomo` | 0 (2 PASS) | `hy2-pin-race.log` |

No PASS is inferred from filtered or piped output. Every gate above was run
unpiped with full output redirected to a log and a separate exit-code capture.

Measured benchmark on the current tree (`-benchtime 20x -benchmem`):

```text
BenchmarkSnapshot5000Nodes-8   20   10,173,875 ns/op   15,368,112 B/op   4,201 allocs/op
```

That is linear in node count (per-read projection plus one clone per node), well
inside the "5,000 imported nodes with bounded memory" requirement. The earlier
7.5 ms reading is retained as a prior-machine/sample observation; the current
run is the recorded one.

### Full-tree status (recorded, not inferred)

`go test -count=1 ./...` currently exits **1** with one failing package:

```text
FAIL github.com/Technik12345/kurcl/internal/tui
     (TestZZProbeRootRealFormTabAndTyping, zz_probe_test.go: form focus/Tab)
```

`internal/tui/pages/subscriptions` passes on this run. The failing file is a
UI-owned probe and was not present in the committed tree at review time; this is
not an API finding. The earlier
`TestServerErrorTextCannotLeakFullSubscriptionURL` failure in
`internal/tui/pages/subscriptions` is owned by the TUI/pages worker and is not
re-flagged here. `tests/integration` passes on the same run. `tests/visual` is a
pytest suite (no Go tests) and is outside `go test ./...`; it was not run here.

## Deliberate limits

- Settings are read-only (`read_only=true`) with typed categories; there is no
  writable full-policy RPC. Reload reports `RESTART_REQUIRED`.
- Operation tracking is bounded in memory (32 completed entries; running entries
  are never evicted, so concurrent long-running streams can exceed 32 by design)
  and is not persisted across daemon restarts.
- Session traffic counters reset on daemon restart and persist across subscriber
  churn and core-stream restarts. They are derived from the adapter's true
  deltas/totals (`upTotal`/`downTotal`), not 1s blips, and the pump closes every
  subscriber on core-stream EOF (P2-A/P2-B closed; see the third re-review
  section).
- The concrete Mihomo adapter diagnostics implementation is committed
  (`internal/core/mihomo/diagnostics.go`, `b045691`) and compile-asserts
  `core.DiagnosticsProvider`. This worker defines/consumes the optional
  interface; an adapter without it yields `UNKNOWN` +
  `DIAGNOSTICS_UNAVAILABLE`. `LastValidationError` is not populated by the
  adapter.
- No selection policy, sticky behavior or fail-closed rule changed.
- P3 findings (pool reason breakdown, `GetStatus` extra fields, config reload
  conflation, typed subscription/resync reason misuse, `dropped_before`,
  remove-impact nuance, test-all eligibility filter) were intentionally not
  changed in this P1/P2 pass. The re-review classifies remove-impact and
  test-all eligibility as mandatory TUI_SPEC behaviors (fix or derive in the
  UI); the rest are nice-to-have/cleanup. No-op edit revision bumping is fixed
  (`TestNoOpSubscriptionEditDoesNotBumpRevision`).

## Ownership and history note (coordination incident)

The API review fixes are actual current code, not a commit label. A concurrent
pinworker ran a plain `git commit` (`b9375f2`, "docs: scope pin-validation
boundaries precisely") while these API files were staged; that commit included
the already-staged API/app/daemon/rpc/storage changes and the additive migration
alongside its pin documentation. No content was lost, no reset or amend was
performed, and history is left intact per the manager ruling.

Evidence (`git show --stat b9375f2`) includes:
`docs/redesign/API-IMPLEMENTATION-CONTRACT.md`, `docs/redesign/api-progress.md`,
`internal/app/{operations,refresh_operation_test,rpc_adapters,subscriptions}`,
`internal/daemon/{diagnostics,eligibility,operations,ops,persist,reconcile,review_fix_test,service,status,test,traffic}`,
`internal/rpc/{capability_consistency_test,convert,rpctest/fake}`,
`internal/storage/sqlite/{health,review_fix_test,subscriptions}`,
`internal/storage/storage.go` and
`migrations/0005_health_outcome_backfill.sql`.

Residual review work is committed separately with explicit paths only
(`git commit --only ... -- <paths>`); no other index entries are touched.
Future commits from this worker follow that rule.

## Second re-review remediation (P2-A, P2-B, mandatory TUI_SPEC)

All P1s remain closed. This pass fixes the two P2 traffic findings, the P2-8
residual, and the two mandatory TUI_SPEC behaviours, plus a small refresh
operation edge case. No UI, root/pages or concrete-adapter edits.

| Finding | Fix | Regression test |
|---|---|---|
| P2-A traffic stream end | `stopTrafficPump` marks the pump stopped, cancels its context and closes/clears **all** subscriber channels under the pump lock; `removeTrafficSubscriber` is idempotent. RPC handlers now return EOF and clients resubscribe instead of freezing. A later subscriber starts a new pump. | `TestTrafficSubscribersCloseWhenCoreStreamEnds`, `TestTrafficConcurrentCancelAndStreamEnd`, `TestTrafficPumpRestartsAndResumesRealData` |
| P2-B source units | Neutral `core.TrafficSample` gains `HasTotals`, `UpTotal`, `DownTotal`, `CounterReset`, `CounterEpoch` (wire fields 8–12). The daemon derives session counters from totals when present (difference, reset re-basing, repeated totals add zero) and only falls back to deltas for legacy sources. `UpBytes/DownBytes` stay true adapter-provided deltas; `Interval` is preserved from the adapter and only filled from sample timestamps when unknown. First totals sample primes (session unchanged, interval 0). Exact adapter hand-off is frozen in `docs/redesign/TRAFFIC-CONTRACT.md`; the adapter owner must parse `upTotal/downTotal`. | `TestTrafficTotalsAccountingHandlesDuplicateSkipAndReset`, `TestTrafficPumpRestartsAndResumesRealData`, `TestTrafficSamplesCarryRealIntervalAndSessionCounters` |
| P2-8 residual | Pruning runs on every membership change, including disconnected/restart-suppressed, bounded to all stored nodes. | `TestMembershipChangePrunesNodeStateWhileDisconnected` |
| Remove impact false negative | Impact is computed from the actual post-removal effective membership (`manual` or at least one enabled source), not “sole source”. New `active_node_impact_known`; unknown is reported as unknown, never false. | `TestRemoveSubscriptionReportsImpactWhenOtherSourceDisabled`, `TestRemoveSubscriptionNoImpactWithEnabledRemainingSource` |
| Test all eligible | `TestNodes(All)` probes only enabled + in-pool + compatible nodes. Disabled/orphaned/incompatible nodes emit typed `SKIPPED`/`UNSUPPORTED` results with reason codes outside the real probe totals; manual incompatible tests return the exact typed reason immediately and never call the adapter. Recovery cooldown does not block a manual test (it does not touch selection). Unknown node IDs are typed not-found errors. | `TestNodesAllProbesOnlyEligibleAndReportsTypedSkips`, `TestNodesManualIncompatibleReportsTypedReasonWithoutProbe`, `TestNodesUnknownIDIsTypedNotFound` |
| Invalid refresh operation | A blank single-refresh target returns `storage.ErrInvalid` before creating an operation, so no permanently pending entry exists. | `TestRefreshInvalidTargetCreatesNoOperation` |

### Adapter coordination

The adapter-side change (parse `upTotal`/`downTotal`, emit true deltas, prime the
first sample, set `CounterReset`/`CounterEpoch`) is owned by the Mihomo adapter
worker. The neutral fields and exact semantics are frozen in
`docs/redesign/TRAFFIC-CONTRACT.md`; no adapter file was edited here.

## Third re-review closure (HEAD `a3909eb`)

The independent re-review of `73b2e9d` + `2083287` + adapter `c902b1d` is in
`docs/redesign/reviews/api-review.md`. Summary:

- All prior P1 and P2 IDs are closed, including P2-A/P2-B/P2-8 and the two
  mandatory TUI_SPEC behaviours (remove impact, test-all eligibility).
- Real pinned evidence: `TestMihomoTrafficTotalsMatchRealBytes` under
  `-race -count=2` measured `application_down=98304 raw_down_delta=106737
  adapter_down=106737`; `TestMihomoHysteria2CertificatePinEndToEnd` also 2 PASS.
- Committed archive HEAD `a3909eb` (`git archive HEAD`): full `go build ./...`,
  `go test ./...`, `go test -race ./...` and `go vet ./...` exit 0 unpiped
  (`/tmp/opencode/apireview3/archive-*.log`). The dirty worktree has unrelated
  in-progress UI edits and was not used as the API gate.
- The one latent P3 (epoch comparison across streams) is closed in `6b1ca84`;
  see “Epoch semantics closure” below. Remaining items are P3
  nice-to-have/cleanup only.
- The stale “Deliberate limits” bullets above that call P2-A/P2-B open are
  superseded by this section.

## Epoch semantics closure (P3, resets correctness)

`CounterEpoch` is stream-local, not a process identity. The daemon no longer
treats `epoch != last` as a reset (which re-added totals when an adapter stream
reconnected and primed with epoch 0). Accounting now:

- `CounterReset` is authoritative; an actual native counter **decrease** is also
  a reset.
- The last saved native totals persist across pumps. A reconnect with monotonic
  totals accounts only `total - lastSavedTotal`, never the whole current total;
  the first sample of the new pump keeps `Interval = 0` (rate unknown).
- A true process reset re-bases and adds the new native total exactly once;
  duplicate/repeated priming adds zero.
- Session counters survive subscriber cancel and pump restart; they reset only
  on daemon process restart.

Tests: `TestTrafficResetThenReconnectEpoch0DoesNotReAddTotals` (reviewer repro:
reset epoch 1 → EOF → reconnect epoch 0 keeps session stable), `TestTrafficProcessResetAcrossPumpAddsNewTotalOnce`, plus the existing duplicate/skip/reset and cancel/EOF tests. No adapter/root edits; contract clarified in `TRAFFIC-CONTRACT.md`.

Independent re-review (`docs/redesign/reviews/api-review.md`, fourth narrow
re-review) re-ran the reviewer overlay repro (now passes; previously 20/30 vs
15/25) and the committed archive at `6b1ca84`:

| Gate | Exit |
|---|---|
| archive `go build ./...` | 0 |
| archive `go test ./...` | 0 (one unrelated app-test flake on first run, passed 20x standalone, `-race`, and on rerun) |
| archive `go vet ./...` | 0 |
| archive `go test -race -count=20` epoch/reconnect/EOF traffic tests | 0 |
| archive `go test -race -count=100` EOF/cancel tests | 0 |

Logs under `/tmp/opencode/apireview3/` (`final-*.log`). Pinned source proof:
`ResetStatistic` zeroes both counters (`tunnel/statistic/manager.go:106-113`)
and the fetched route handlers do not call it, so a mixed-direction reset is
not produced; the reset branch is safe.

## Flake investigation: CONNECTED with no active node

Recorded symptom: `TestRemoveSubscriptionReportsImpactWhenOtherSourceDisabled`
failed once with `no active node (state=CONNECTED)` after a 5 s wait; 20
standalone `-race` re-runs passed.

### Root cause (product state, not harness timing)

`Status` and `Snapshot` read state and selection under one lock, so
`CONNECTED` + `Selection == nil` was a real daemon projection, not two
inconsistent reads. `handleMembershipChanged`'s sticky branch set
`StateConnected` when the selector still confirmed the active node but did not
ensure the daemon's `s.selection` was set. `startRound` clears `s.selection`
while a round is in flight; if that round is cancelled by a membership change
and the selector still confirms the node, the old code returned to `CONNECTED`
with no selection. `shouldRetry` excludes `CONNECTED`, so nothing repaired it —
the violation was persistent, which is why a 5 s wait observed it.

Deterministic reproduction (fails on the pre-fix code, passes after):

```text
--- FAIL: TestConnectedStatusAlwaysNamesSelectionAfterMembershipChange
    no selection repair event arrived (state=CONNECTED selection=<nil>)
```

### Fix

`handleMembershipChanged` restores the confirmed selection from the selector
(`ActiveGeneration`) before reporting `CONNECTED`, so the projection always
names the active node. No timeout was increased and no sleep loop was added.

### Test hardening

- `TestConnectedStatusAlwaysNamesSelectionAfterMembershipChange` is event-gated
  from the current cursor: it waits for the repair event a healthy handler emits
  and fails when none arrives. No polling, no sleeps.
- `TestSnapshotConnectedProjectionIsCoherent` asserts one coherent snapshot:
  `CONNECTED`, selection present, exactly one active node with that ID.
- The app harness now waits on a **single** coherent snapshot (state + selection
  + exactly one matching active node) and fails immediately on any
  `CONNECTED`-without-selection projection, instead of a state-only loop. The
  selected ID comes from that same snapshot.

### Evidence

| Gate | Exit |
|---|---|
| `go build ./...` | 0 |
| `go test -count=100 ./internal/app/` and `./internal/daemon/` (original flake count) | 0 each |
| `go test -race -count=30 ./internal/app/` and `./internal/daemon/` (full parent packages) | 0 each |
| `go test -race -count=30 -run 'RemoveSubscription\|ConnectedStatusAlwaysNamesSelection\|SnapshotConnectedProjectionIsCoherent\|Traffic'` | 0 |
| `go vet ./internal/app/ ./internal/daemon/` | 0 |
| `go test ./internal/rpc/ ./internal/rpc/contract/ ./internal/storage/sqlite/ ./pkg/client/ ./api/` | 0 |

Evidence limitation: the original failure was intermittent (1 in 20). The
invariant is now proven by a deterministic unit-level reproduction of the
reachable precondition plus the 100×/30×-race stress runs; that bounds, but
cannot retroactively prove, the original occurrence path.
