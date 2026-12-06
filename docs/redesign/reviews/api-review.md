# API/backend redesign review

Scope: additive API support for `TUI_SPEC.md` §10.4, introduced by
`4b1f57a`, `26172b7` and the committed Mihomo diagnostics provider `b045691`,
plus remediation `b9375f2`, `7c8014f`, `ae07ebf`, `73b2e9d`, `2083287`,
adapter `c902b1d`, and current HEAD `6b1ca84`. Reviewed `TASK.md`,
`TUI_SPEC.md`, `docs/redesign/API-IMPLEMENTATION-CONTRACT.md`,
`docs/redesign/TRAFFIC-CONTRACT.md`, `docs/redesign/api-progress.md`, and the
neutral core/daemon/app/RPC/proto/storage/subscription/client paths. No product
edits were made.

**Fourth narrow re-review verdict (current HEAD `6b1ca84`): all prior P1 and P2
findings remain closed; the last traffic-counter finding (P3 epoch edge) is now
closed.** `CounterEpoch` is documented and implemented as stream-local; a reset
is only `CounterReset` or an actual native counter decrease; saved native totals
persist across pumps so a reconnect accounts only the native diff (never the
whole total); a true process reset adds the new total once; repeated priming
adds zero. Committed archive HEAD `6b1ca84` passes `go build ./...`,
`go test ./...` and `go vet ./...` (exit 0, unpiped), with the traffic epoch/EOF
tests green under `-race` repeats. No full visual PNG suite is claimed. The
remaining P3 nice-to-haves from the third re-review are unchanged and out of
scope here.

### Fourth narrow re-review — P3 epoch closure (`6b1ca84`)

Only the last traffic-counter finding was re-checked; no other API surface was
re-opened.

**Fix verified in `internal/daemon/traffic.go:131-165` and
`docs/redesign/TRAFFIC-CONTRACT.md`:**

- `CounterEpoch` is explicitly stream-local: the daemon no longer compares it
  across pumps (the `trafficEpoch` field is removed from `Service`). A new
  adapter stream may prime with epoch `0`.
- Reset is only `sample.CounterReset` or an actual native decrease
  (`UpTotal < lastUp` or `DownTotal < lastDown`). The subtraction branch is
  reachable only when neither counter decreased, so there is no unsigned
  underflow.
- The last saved native totals persist across pumps (`stopTrafficPump` keeps
  them). On reconnect with monotonic totals the daemon accounts only
  `total - lastSavedTotal`; the whole current total is never re-added, and the
  first sample of the new pump keeps `Interval = 0` (rate unknown).
- A genuine process reset (decrease) re-bases and adds the new native total
  exactly once; repeated/duplicate priming adds zero.
- Session counters continue across subscriber cancel and pump restart and reset
  only on daemon restart.

**Source proof for the reset branch:** pinned Mihomo `v1.19.34` resets both
counters together — `ResetStatistic` zeroes `uploadTemp/Blip/Total` and
`downloadTemp/Blip/Total` (`tunnel/statistic/manager.go:106-113`), and a process
restart starts both at zero. The fetched route handlers (`hub/route/server.go`,
`configs.go`, `proxies.go`, `connections.go`) do not call `ResetStatistic`. So a
mixed-direction reset cannot occur from the pinned source; adding the new total
on a reset is safe. The adapter's `trafficDiffer` sets `CounterReset` only on a
decrease and its epoch is per-stream (`internal/core/mihomo/streams.go`), which
matches the daemon rule.

**Reviewer repro, independently re-run:** my prior overlay test
`TestZZTrafficResetThenResubscribeDoesNotDoubleCount` (reset epoch 1 →
EOF → reconnect priming epoch 0) previously failed with session `20/30` vs
`15/25`; it now passes (exit 0, `/tmp/opencode/apireview3/epoch-overlay-recheck.log`).
The committed equivalent is `TestTrafficResetThenReconnectEpoch0DoesNotReAddTotals`;
`TestTrafficProcessResetAcrossPumpAddsNewTotalOnce` covers the true process
reset and repeated priming.

**Gates (committed archive HEAD `6b1ca84`, `git archive HEAD` →
`/tmp/opencode/apireview3/tree-6b1ca84`):**

| Gate | Exit |
|---|---|
| archive `go build ./...` | 0 (`final-build.log`) |
| archive `go test ./...` | 0 (`final-test-rerun.log`; see flake note) |
| archive `go vet ./...` | 0 (`final-vet.log`) |
| archive `go test -race -count=20` epoch/reconnect/EOF traffic tests | 0 (`final-epoch-race20.log`) |
| archive `go test -race -count=100` EOF/cancel tests | 0 (`final-eof-race100.log`) |
| worktree `go test -race -count=20` six traffic tests (120 PASS) | 0 (`epoch-new-tests-race20.log`) |
| archive `go test -race ./internal/app ./internal/daemon` | 0 (`final-race-app-daemon.log`) |

**Flake note (recorded, not an API regression):** the first archive
`go test ./...` run failed once in an unrelated app test,
`TestRemoveSubscriptionReportsImpactWhenOtherSourceDisabled`, with
`no active node (state=CONNECTED err=)` after the harness's 5 s wait
(`final-test.log`). `6b1ca84` touches only `internal/daemon/traffic.go`,
`service.go`, the traffic test and docs; the same test passed 20 consecutive
standalone runs (`impact-count20.log`), under `-race`, and on a full-tree rerun
(`final-test-rerun.log`). The transient is a harness timing window (a selection
round clears the reported selection while state still reads CONNECTED); it is
not caused by this change and is not counted as a new API finding here.

**UI note (owned by the UI worker; not modified here):**
`internal/tui/traffic.go:38` still uses `CounterEpoch != lastEpoch` as a
chart-gap hint, but it explicitly ignores epoch `0`, so a reconnect priming
sample (epoch 0) does not mark a reset. Real resets remain detected by
`CounterReset` and by a session-counter decrease, which are authoritative. No
rate is computed when `Interval == 0`, so the priming sample cannot produce the
old 1 ms spike. This is consistent with the closed contract; no escalation.

**No new findings.** The P3 nice-to-haves from the third re-review are
unchanged and intentionally not expanded.

### Third re-review — tree `a3909eb` (history)

#### Prior finding closure

| Prior ID | Status | Evidence |
|---|---|---|
| P1-1 disconnected eligibility / stale exclusions | **Closed** | `internal/daemon/eligibility.go` pure projection; `TestSnapshotDisconnectedComputesEligibility`, `TestSnapshotIgnoresStaleExclusionMaps`. |
| P1-2 snapshot/CoreDiagnostics capability consistency | **Closed** | `internal/rpc/convert.go` diagnostics-aware conversion; `TestCapabilityStatusIsConsistentAcrossDiagnosticsAndSnapshot`, `TestStartingSupportedCapabilityIsNotUnsupported`. |
| P1-3 manual fallback `FAIL` | **Closed** | `NOT_NEEDED`/`PRIMARY_SUCCEEDED`; `TestManualFallbackTestAfterPrimarySuccessIsNotNeeded`. |
| P1-4 persisted legacy outcomes/failure codes | **Closed** | migration `0005`; `TestLegacyHealthRowsAreBackfilledOnUpgrade`. |
| P2-1 O(n²) snapshot | **Closed** | eligible set built once; benchmark linear. |
| P2-2 shared traffic pump | **Closed** | P2-A/P2-B below; `TestTrafficSessionCountersAreSharedAcrossSubscribers`, `TestTrafficPumpRestartsAndResumesRealData`. |
| P2-3 operation registry | **Closed** | `TestOperationsAreBoundedAndNeverEvictRunning`. |
| P2-4 refresh terminal `Done` | **Closed** | `TestRefreshAllEmitsTerminalOperationWithRealProgress`, `TestRefreshAllCancellationEmitsTerminalCanceled`. |
| P2-5 SQL CAS / URL retention | **Closed** | `WHERE id=? AND revision=?`, `RowsAffected==0 -> ErrRevisionConflict`; `TestConcurrentSubscriptionEditConflictsAreTyped`, `TestSubscriptionEditRetainsSecretUnlessExplicitlyReplaced`. |
| P2-6 SOCKS verification invalidation | **Closed** | `TestDisconnectInvalidatesSocksVerification`. |
| P2-7 `UNKNOWN` compatibility reason | **Closed** | `TestSnapshotVersionGateReasonIsVersionMismatch`. |
| P2-8 `lastChecks` cleanup | **Closed** | `pruneNodeStateToAll` now runs on every membership change before the disconnected/restart-suppressed return (`internal/daemon/reconcile.go:461-475`); `TestMembershipChangePrunesNodeStateWhileDisconnected`. |
| Remove-impact false negative | **Closed** | post-removal `InPool` check + `active_node_impact_known` (`internal/app/subscriptions.go:74-112`, proto field 5); `TestRemoveSubscriptionReportsImpactWhenOtherSourceDisabled`, `TestRemoveSubscriptionNoImpactWithEnabledRemainingSource`. |
| TestNodes(All) eligibility | **Closed** | `planNodeTests` probes only enabled+in-pool+eligible; typed `SKIPPED`/`UNSUPPORTED` outside probe totals; manual incompatible returns the reason without calling the adapter; unknown IDs are typed `ErrNotFound`. `TestNodesAllProbesOnlyEligibleAndReportsTypedSkips`, `TestNodesManualIncompatibleReportsTypedReasonWithoutProbe`, `TestNodesUnknownIDIsTypedNotFound`. |
| Invalid refresh operation leak | **Closed** | validation moved before `beginAppOperation` (`internal/app/subscriptions.go:136-141`); `TestRefreshInvalidTargetCreatesNoOperation`. |

#### P2-A/B closure evidence

- **EOF and cancel races:** `stopTrafficPump` (`internal/daemon/traffic.go:180-201`) closes every subscriber under `trafficMu`, clears the map and cancels the pump; `removeTrafficSubscriber` is idempotent. `TestTrafficSubscribersCloseWhenCoreStreamEnds` and `TestTrafficConcurrentCancelAndStreamEnd` pass. Re-ran the concurrency tests with `-race -count=100` (exit 0) and `-race -count=20` for the restart path (exit 0); no double-close panic.
- **New pump / session scope:** `TestTrafficPumpRestartsAndResumesRealData` proves a later subscriber starts a new core stream, the gap is counted once, session counters continue, and the first post-restart `Interval` is 0 (unknown).
- **Totals accounting:** `TestTrafficTotalsAccountingHandlesDuplicateSkipAndReset` proves duplicate totals add zero, skipped ticks keep the real interval, resets re-base with no unsigned underflow, and repeated reset totals add nothing.
- **Source mapping:** pinned `v1.19.34` `/traffic` JSON is `{"up","down","upTotal","downTotal"}` (`hub/route/server.go`); the adapter parses `upTotal`/`downTotal` as `*int64` and emits true deltas (`internal/core/mihomo/streams.go`). `TestTrafficSampleFromPinnedSourceShape` pins the exact camelCase shape; `TestTrafficDifferDiffsNativeTotals` proves blips are ignored.
- **Real pinned evidence:** `MIHOMO_BINARY=/usr/bin/mihomo go test -race -count=2 -run TestMihomoTrafficTotalsMatchRealBytes` passed twice with `application_down=98304 raw_down_delta=106737 adapter_down=106737` (and `adapter_up=4926`). Log: `/tmp/opencode/apireview3/adapter-traffic-real.log`.
- **Wire/proto:** `TrafficSample` adds `has_totals=8..counter_epoch=12` additively; `interval=0` serializes as unset (`duration()` returns nil); UI rate is computed only for `Interval>0` and `RateValid` (`internal/tui/traffic.go:13-37`), so the old 1 ms fallback is gone. This is UI-owned and was not modified here.

#### Remaining P3 (still open, classified)

| Item | Location | Class | Note |
|---|---|---|---|
| `GetStatus` omits `pool`/`operations` | `internal/rpc/convert.go:504-529`, `internal/daemon/status.go:58-79` | nice-to-have | `GetSnapshot` is authoritative and CLI/TUI use it. |
| `PoolSummary` omits capacity/not-in-pool/blocked/unknown | `internal/daemon/diagnostics.go:331-361` | nice-to-have | Root can derive from typed `NodeSummary.eligibility`; snapshot is consistent. |
| Config reload uses `NOT_APPLIED` for invalid candidate and overwrites active status | `internal/app/config.go:99-157` | nice-to-have/truthfulness | `ConfigApplyState.VALIDATION_FAILED` exists but is unused; `config show` after a rejected reload reports the running config as not applied. |
| Typed reason misuse: subscription `last_error_detail=CHECK_NOT_RUN`; resync `reason_detail=CAPABILITY_UNKNOWN` | `internal/rpc/convert.go:793-798`, `internal/app/convert.go:397` | nice-to-have/truthfulness | Clients switching on codes see a wrong code. |
| `LogEntry.dropped_before` never populated | `internal/daemon/test.go` finite replay, `internal/events/hub.go` | nice-to-have | `LogHistory.Dropped` still drives the banner. |
| SOCKS invalidate reason `CORE_STOPPED` during failover while core is ready | `internal/daemon/reconcile.go:830`, `status.go:82-127` | nice-to-have/truthfulness | State is correctly not `VERIFIED`; reason is false. |
| `monitorCapabilitiesWith` starting/stopping reason `CAPABILITY_UNKNOWN` | `internal/daemon/diagnostics.go:151-186` | nice-to-have/consistency | RPC fallback uses `CORE_STARTING`/`CORE_STOPPED`. |
| CLI `core status` prints legacy booleans without typed availability | `internal/cli/core.go:52-64` | nice-to-have/truthfulness | Under a version gate it prints `supported=true` while typed status is `BLOCKED`. |
| Dead `capabilitiesToProto` | `internal/rpc/convert.go:802-804` | cleanup | No callers. |
| Mihomo `Diagnostics.LastValidationError` empty | `internal/core/mihomo/diagnostics.go:35-44` | adapter-owned P3 | Field exists; no recorded validation error. |
| Provider-less adapter provisional `Supports=false` now becomes `INCOMPATIBLE` | `internal/daemon/eligibility.go:37-50` | adapter-contract note | `versionUncertain` now only treats real version gates as uncertain. A provider-less adapter must return false only for definitive incompatibility. |
| Latent epoch edge: in-stream reset then reconnect re-adds the post-reset total | `internal/daemon/traffic.go:139-152` | **Closed in `6b1ca84`** | Epoch is now stream-local and ignored for reset decisions; reset is only `CounterReset` or an actual decrease; saved totals persist across pumps and reconnect accounts only the native diff. Verified by `TestTrafficResetThenReconnectEpoch0DoesNotReAddTotals`, `TestTrafficProcessResetAcrossPumpAddsNewTotalOnce`, and the reviewer overlay repro. See the fourth narrow re-review above. |
| Skip events carry zero top-level `Progress` | `internal/daemon/test.go:66-72`, `internal/rpc/node_service.go` | nice-to-have | Skip `TestEvent`s are outside probe totals (correct), but `Progress{0,0}` can briefly overwrite a client that updates progress from every event; the `Operation` copy carries the real total. Consider carrying the operation progress or documenting skips as progress-neutral. |

#### Verification (third re-review, committed archive HEAD `a3909eb`)

The working tree has unrelated, in-progress UI edits, so the full gates were run
against a clean `git archive HEAD` extraction (`/tmp/opencode/apireview3/tree-HEAD`),
not the dirty worktree. All commands were unpiped with full stdout+stderr
redirected and separate exit-code capture; logs under `/tmp/opencode/apireview3/`.

| Gate | Exit |
|---|---|
| archive `go build ./...` | 0 (`archive-build.log`) |
| archive `go test ./...` | 0 (`archive-test.log`) |
| archive `go test -race ./...` | 0 (`archive-race.log`) |
| archive `go vet ./...` | 0 (`archive-vet.log`) |
| archive `go test -race -count=2` traffic EOF/cancel/restart/totals tests | 0 (`archive-daemon-traffic-race2.log`) |
| `go test -race -count=100` traffic EOF/cancel tests (worktree; daemon files identical to HEAD) | 0 (`traffic-race100.log`) |
| archive `MIHOMO_BINARY=/usr/bin/mihomo go test -race -count=2 -run TestMihomoTrafficTotalsMatchRealBytes ./internal/core/mihomo` | 0 (2 PASS; raw 106737 == deltas 106737) (`archive-adapter-traffic-real.log`) |
| archive `MIHOMO_BINARY=/usr/bin/mihomo go test -race -count=2 -run TestMihomoHysteria2CertificatePinEndToEnd ./internal/core/mihomo` | 0 (2 PASS) (`archive-hy2-pin-race.log`) |

Full-tree `go test ./...` and `go test -race ./...` exit 0 at the committed
archive HEAD; no unrelated UI failure is used as an API gate. No claim is made
that the visual PNG suite passed.

#### Compliance summary

- Additive wire changes only: `TrafficSample` fields 8–12, `RemoveSubscriptionResponse` field 5; old fields stable; generated bindings compile; `api/api_test.go` passes.
- No concrete adapter imports in UI/RPC/daemon; daemon consumes `core.DiagnosticsProvider`; adapter has a compile assertion.
- No real user URLs/URIs/pins in tests or this report; synthetic pins only. No product edits, no subagents.
- Remaining work is P3 nice-to-have/cleanup plus one latent P3 epoch edge; no mandatory TUI_SPEC API gap remains. Root rate projection is UI-owned and now uses `Interval>0` only; no integration escalation needed.

### Prior re-review (history)

The earlier sections below are retained for history. The verdict there
(P2-A/P2-B/P2-8 open) is superseded by the third re-review above.

**Original verdict: changes required.** The additive wire surface, the Mihomo
`DiagnosticsProvider` implementation, subscription edit secret retention and
typed resync were largely sound. Several projections could report false
eligibility, false capability support, or a false `FAIL` for a fallback check.

**Re-review verdict (after `b9375f2` + `7c8014f` + `ae07ebf`): all prior P1
closed; P2-1, P2-3..P2-7 closed; P2-2 partially closed with P2-A/P2-B; P2-8
partial.**

## Second re-review (history: `b9375f2`, `7c8014f`, `ae07ebf`)

`b9375f2` is labelled “docs”, but its actual diff also carries the API/app/
daemon/rpc/storage code and migration `0005`; this review keys off the diff, not
the label. `7c8014f` adds the refresh cancellation/redaction regressions.
`ae07ebf` records the benchmark and full-tree status. No product edits were made
in this re-review.

### Prior finding closure

| Prior ID | Status | Evidence / residual |
|---|---|---|
| P1-1 disconnected eligibility / stale exclusions | **Closed** | `internal/daemon/eligibility.go` computes one pure projection per snapshot; `status.go:145-156` uses it; `reconcile.go:461-467` clears cached exclusions on every membership change. `TestSnapshotDisconnectedComputesEligibility`, `TestSnapshotIgnoresStaleExclusionMaps`. |
| P1-2 snapshot/CoreDiagnostics capability consistency | **Closed** | `internal/rpc/convert.go:631-658` passes snapshot diagnostics; `capabilitiesToProtoWithDiagnostics` resolves the adapter inventory first; `fallbackCapabilityStatus` no longer maps starting/stopping to `CAPABILITY_UNSUPPORTED`. `TestCapabilityStatusIsConsistentAcrossDiagnosticsAndSnapshot`, `TestStartingSupportedCapabilityIsNotUnsupported`. The committed adapter provider is also exercised by `TestMihomoHysteria2CertificatePinEndToEnd` under `-race -count=2` with `/usr/bin/mihomo` v1.19.34 (2 PASS). Note: legacy booleans now report static support (`true` under a version gate), which matches the typed `SUPPORTED/BLOCKED` axis; the CLI should print the typed status (P3). |
| P1-3 manual fallback `FAIL` | **Closed** | `internal/daemon/test.go:164-184` returns `NOT_NEEDED` + `PRIMARY_SUCCEEDED` when `!FallbackRan`. `TestManualFallbackTestAfterPrimarySuccessIsNotNeeded`. |
| P1-4 persisted legacy fallback/failure codes | **Closed** | `migrations/0005_health_outcome_backfill.sql`, `failure_code` persisted (`storage.go:152-160`, `sqlite/health.go`), `deriveFailureCode` for legacy rows. `TestLegacyHealthRowsAreBackfilledOnUpgrade`, `TestPersistedPrimarySuccessFallbackIsNotNeededInSnapshot`. |
| P2-1 O(n²) snapshot | **Closed** | Eligible set built once per snapshot; per-node map lookups. `BenchmarkSnapshot5000Nodes` measured here at **10,173,875 ns/op, 15,368,112 B/op, 4,201 allocs/op** (linear; the prior O(n²) would be ~25M map inserts). |
| P2-2 shared traffic pump | **Partially closed — regression** | Sharing, interval, and session counters work across subscribers (`TestTrafficSessionCountersAreSharedAcrossSubscribers`), but the pump does not close subscribers when the core stream ends (**P2-A**), and the source-unit assumption is imprecise (**P2-B**). |
| P2-3 operation registry | **Closed** | Colliding client IDs get a fresh ID; running entries are never evicted; evicted completions re-register; message-only errors are kept (`internal/daemon/operations.go:15-98`, `internal/app/operations.go:17-87`). `TestOperationsAreBoundedAndNeverEvictRunning`. Residual: if more than 32 operations are simultaneously running, the order slice exceeds 32 by design; that is bounded by concurrent streams, not unbounded history. |
| P2-4 refresh terminal `Done` | **Closed** | `internal/app/subscriptions.go:124-217` emits progress-only events then exactly one terminal `Done` with `SUCCEEDED/FAILED/CANCELED`, real progress and error detail. `TestRefreshAllEmitsTerminalOperationWithRealProgress`, `TestRefreshAllCancellationEmitsTerminalCanceled`, `TestTestNodesCancellationEmitsTerminalCanceled`. |
| P2-5 subscription edit CAS | **Closed** | `internal/storage/sqlite/subscriptions.go:151-210` uses `WHERE id = ? AND revision = ?`; `RowsAffected==0 -> ErrRevisionConflict`; no-op edits do not bump revision; URL retention/replacement unchanged. `TestConcurrentSubscriptionEditConflictsAreTyped`, `TestNoOpSubscriptionEditDoesNotBumpRevision`, `TestSubscriptionEditRetainsSecretUnlessExplicitlyReplaced`. |
| P2-6 SOCKS verification invalidation | **Closed** | `invalidateSocks` on selection clear/stop; `markSocksFailure` clears `verifiedAt`; `socksStatus` promotes only a fresh daemon-verified PASS. `TestDisconnectInvalidatesSocksVerification`. Residual P3: the invalidate reason is `CORE_STOPPED` even during failover while the core is running. |
| P2-7 `UNKNOWN` compatibility reason | **Closed** | `status.go:237-264` uses the version/unknown reason when support is downgraded to `UNKNOWN`. `TestSnapshotVersionGateReasonIsVersionMismatch`. |
| P2-8 `lastChecks` cleanup | **Partial** | `pruneNodeState` runs only from `ensureCore` (`reconcile.go:277`). `handleMembershipChanged` returns before `ensureCore` when disconnected or restart-suppressed (`reconcile.go:461-475`), so removed nodes still leak `lastChecks`/`lastHealth`/`loaded` in those states. `TestMembershipChangePrunesNodeState` covers the connected path only. |
| NodeDetail nested-pin proto JSON | **Closed** | `internal/rpc/node_redaction_test.go` drives the real `nodeDetailToProto` + protojson with synthetic typed/nested pins; no real user pins or URLs. `TestNodeDetailProtoJSONRedactsNestedPins`. |

### New P2 findings (traffic)

#### P2-A. Traffic subscribers hang when the core traffic stream ends

`internal/daemon/traffic.go:95-147`: when `raw` closes, `runTrafficPump` returns
and `markTrafficStopped` only clears `trafficRunning`/cancels the pump context.
It does **not** close or remove `s.trafficSubs`. Each `WatchTraffic` subscriber
goroutine (`traffic.go:40-60`) stays blocked on `<-sub`, so its `out` channel
never closes. The pre-remediation implementation returned the core channel
directly, so its `out` closed when the core stream ended; the shared pump lost
that propagation. `internal/rpc/monitor_service.go:101-131` then blocks forever in
`<-samples`, and the client's `Recv` never returns EOF. The TUI only marks
traffic stale on a stream error/EOF (`internal/tui/session.go:375-386`), so the
panel freezes at the last sample and still looks live.

Concrete repro (run here via `go test -overlay`, no tree edit): start the daemon
harness with a fake core, subscribe, emit one sample, call
`fake.Core.CloseChannels()`. Expected: the subscriber channel closes. Actual:
`traffic subscriber did not close after the core traffic stream ended` after 2s.
Log: `/tmp/opencode/apireview2/traffic-overlay.log` (exit 1).

```go
// package daemon, run with -overlay; not committed.
func TestZZTrafficSubscriberClosesWhenPumpStops(t *testing.T) {
    n := testNode(t, "A")
    h := newHarness(t, []node.Node{n}, nil)
    h.script.set(func(req core.ProbeRequest) core.ProbeResult {
        return probeSuccess(req, 5*time.Millisecond)
    })
    h.start(t)
    h.waitState(t, StateConnected)
    ctx, cancel := context.WithCancel(context.Background())
    defer cancel()
    stream, err := h.svc.WatchTraffic(ctx, time.Second)
    if err != nil { t.Fatalf("WatchTraffic() error = %v", err) }
    h.core.EmitTraffic(core.TrafficSample{At: time.Unix(1_700_000_001, 0), UpBytes: 1, DownBytes: 2})
    _ = receiveSample(t, stream)
    h.core.CloseChannels()
    select {
    case _, ok := <-stream:
        if ok { t.Fatal("received a sample instead of stream close") }
    case <-time.After(2 * time.Second):
        t.Fatal("traffic subscriber did not close after the core traffic stream ended")
    }
}
```

Fix: on pump exit, under `trafficMu`, close every subscriber channel, clear
`trafficSubs`, and make `removeTrafficSubscriber` idempotent. Then the RPC
handler returns, the client sees EOF, and the TUI reconnects with bounded
backoff. Also consider setting the traffic capability availability to a typed
`STREAM_UNAVAILABLE`/`ERROR` reason until the pump is re-established; the static
`SUPPORTED` capability alone does not prove a live stream.

Severity: P2 lifecycle/data-freshness regression. It does not affect routing,
health or fail-closed behaviour, but it makes a dead stream look live.

#### P2-B. Pinned Mihomo `/traffic` `up`/`down` are 1-second statistic blips, not deltas from the previous emission

Source-verified against the installed pinned binary `v1.19.34` and the official
tag source (fetched for this review; no local source cache existed):
`https://raw.githubusercontent.com/MetaCubeX/mihomo/v1.19.34/hub/route/server.go`
and
`https://raw.githubusercontent.com/MetaCubeX/mihomo/v1.19.34/tunnel/statistic/manager.go`.

- `hub/route/server.go:48-53` defines `Traffic{Up, Down, UpTotal, DownTotal}`.
- `hub/route/server.go:371-405` writes one JSON object per `time.NewTicker(time.Second)`
  (`:386`) using `t.Now()` (`:393`) and also sends `upTotal`/`downTotal`
  (`:398-399`).
- `tunnel/statistic/manager.go:71-73`: `Now()` returns `uploadBlip`/`downloadBlip`.
- `tunnel/statistic/manager.go:115-121`: `handle()` runs every second and sets
  `uploadBlip = uploadTemp.Swap(0)`, `downloadBlip = downloadTemp.Swap(0)`.
  `PushUploaded/PushDownloaded` add real byte counts.

Therefore `up`/`down` are **bytes accumulated in the last ~1-second statistic
window**, not a cumulative counter and not a delta measured from the previous
`/traffic` emission. The endpoint and the statistic manager use two independent
1s tickers, so a blip can be emitted twice or skipped. `upTotal`/`downTotal` are
the true cumulative counters.

`internal/core/mihomo/streams.go:146-159` parses only `up`/`down` and discards
the totals. The mapping predates this remediation (last touched in stage 2), but
the new daemon session-counter contract makes its imprecision material.
`internal/daemon/traffic.go:110-128` then sums those blips into
`session_up_bytes`/`session_down_bytes` and sets `Interval` from receipt time.
Consequences:

- Session counters are coherent across clients (the P2-2 property) but can
  drift from the source's own `upTotal`/`downTotal` on duplicate/skipped blips;
  they are not guaranteed to equal the source's cumulative totals
  (`api/proto/kurcl/v1/common.proto:536-541`).
- The TUI rate `UpBytes/Interval` is only correct while `Interval` is ~1s. If a
  sample is skipped, `UpBytes` is still one 1s bucket but `Interval` is ~2s, so
  the rate is under-reported. If the first sample after a pump restart has
  `Interval=0`, the overview sparkline divides by `0.001`
  (`internal/tui/pages/overview/model.go:531`) and shows a spike. (The chart is
  UI-owned; the API should keep `Interval=0` meaning “unknown” and the chart
  should skip it rather than substitute 1ms.)
- The CLI prints the blip as a plain byte count (`internal/cli/monitor.go:113-115`,
  `up=… down=…`) with no interval/rate label, so a 1s bucket reads as a sample
  size rather than a rate.
- The adapter/API comments (“deltas since the previous sample”) and the
  `api-progress.md` claim “matching the neutral contract” are imprecise.

Recommendation (adapter owner + daemon): parse `upTotal`/`downTotal`; compute
`UpBytes/DownBytes` as `total - previousTotal` with reset handling
(`total < previousTotal` ⇒ treat as reset and use `total`); prime the previous
total on stream start so the first sample is a delta (0 or the first tick), not
the core's whole lifetime total; derive session counters from the totals (or the
same deltas); set `Interval` from the sample timestamp delta or the source's 1s
tick. If blips are kept, document them as 1s
buckets and compute rate as `UpBytes / 1s`, not `/ Interval`. Add an opt-in
pinned-Mihomo `/traffic` test or a source-shaped fixture with duplicate/skipped
blips; the current fake-counter test cannot detect this.

Severity: P2 data correctness, not P1. It does not affect health, selection or
fail-closed routing.

### P3 residuals and classification

| Item | Location | Class | Note |
|---|---|---|---|
| `GetStatus` omits `pool`, `operations`, `traffic_stream`, `log_stream`, `log_sources` | `internal/rpc/convert.go:504-529`, `internal/daemon/status.go:58-79` | nice-to-have | `GetSnapshot` is authoritative and the CLI/TUI use it. The contract lists these on `DaemonStatus`; a `GetStatus`-only client sees nil. |
| `PoolSummary` omits `CAPACITY_EXCLUDED`, `NOT_IN_POOL`, `BLOCKED`, `UNKNOWN` | `internal/daemon/diagnostics.go:331-362` | nice-to-have | Root can derive the breakdown from typed `NodeSummary.eligibility`; the snapshot is consistent. TUI_SPEC’s required pool categories are covered by the existing fields. |
| Config reload conflation: invalid candidate is `NOT_APPLIED`, not `VALIDATION_FAILED`; active `ConfigView.Status` is overwritten | `internal/app/config.go:99-157` | nice-to-have/truthfulness | After a rejected reload, `config show` reports the running config as `NOT_APPLIED`. `VALIDATION_FAILED` exists but is unused. |
| Typed reason misuse: subscription `last_error_detail = CHECK_NOT_RUN`; resync `reason_detail = CAPABILITY_UNKNOWN` | `internal/rpc/convert.go:793-798`, `internal/app/convert.go:393-399` | nice-to-have/truthfulness | Clients switching on codes see a wrong code. |
| `LogEntry.dropped_before` never populated | `internal/daemon/test.go:319-340` | nice-to-have | `LogHistory.Dropped` still drives the banner; per-entry drop metadata is absent for finite replay. |
| `RemoveSubscription.ActiveNodeAffected` false negative | `internal/app/subscriptions.go:77-102` | **mandatory TUI_SPEC §6** | It only checks “sole source”. If the active node has another source that is disabled, removing this source invalidates the active node but reports `false`. Fix or have the UI derive impact from `NodeSummary.source_ids` + subscription enabled state. |
| `TestNodes(All)` probes disabled/incompatible nodes | `internal/daemon/test.go:28-48,106-162` | **mandatory TUI_SPEC §5.1** | TUI says “all eligible nodes”. `All=true` currently selects every stored record, including disabled nodes not loaded in the core, and `runOneTest` probes them instead of emitting a typed `UNSUPPORTED`/`SKIPPED` result. A manual test of an incompatible node can therefore surface an opaque adapter error as a check failure. Filter to enabled+eligible (or have the UI pass explicit eligible IDs) and short-circuit unsupported nodes with the eligibility reason. |
| `lastChecks` prune only on `ensureCore` | `internal/daemon/eligibility.go:151-173`, `reconcile.go:277,461-475` | nice-to-have/operational | Unbounded churn while disconnected/restart-suppressed. Move prune to a path that runs on every membership change. |
| `invalidateSocks` reason is `CORE_STOPPED` during failover while core is ready | `internal/daemon/reconcile.go:828`, `status.go:82-127` | nice-to-have/truthfulness | State is correctly not `VERIFIED`, but the typed reason is false. Use `CHECK_NOT_RUN`/a selection-cleared reason. |
| `monitorCapabilitiesWith` starting/stopping reason is `CAPABILITY_UNKNOWN` | `internal/daemon/diagnostics.go:151-186` | nice-to-have/consistency | RPC fallback maps starting to `CORE_STARTING`; the daemon monitor path does not. Both are non-unsupported. |
| CLI `core status` prints legacy capability booleans without typed availability/reason | `internal/cli/core.go:52-64` | nice-to-have/truthfulness | Under a version gate the RPC now reports `SUPPORTED/BLOCKED VERSION_MISMATCH`, but the CLI prints `Select: true`, `Streams: traffic=true`, `Probe: supported=true`, `Reload: supported=true` with no availability/reason. The TUI uses the typed status; the human CLI should print it too (or keep the boolean meaning “currently usable”). |
| `capabilitiesToProto` dead code | `internal/rpc/convert.go:802-804` | cleanup | No callers after the diagnostics-aware conversion. |
| Invalid single refresh creates an `ACCEPTED` operation that is never emitted/completed | `internal/app/subscriptions.go:129-140,218-221` | cleanup | The RPC layer validates first, so this is a direct-call edge case; the entry is not completed and not evicted. |
| Mihomo `Diagnostics.LastValidationError` never populated | `internal/core/mihomo/diagnostics.go:35-44` | adapter-owned P3 | The field is empty (no recorded validation error); `LastStartError` is truthful. Not an API blocker. |

### Verification on the current tree

All owned gates were run **unpiped** with full stdout+stderr redirected and the
exit code captured separately. Logs: `/tmp/opencode/apireview2/`.

| Gate | Exit | Log |
|---|---|---|
| `go build ./cmd/kurcld` | 0 | `build-kurcld.log` / `.exit` |
| `go build ./...` | 0 | `build-all.log` / `.exit` |
| `go test -count=1` on daemon, app, rpc, rpc/contract, storage/sqlite, subscription, subscription/parser, pkg/client, api, core, events, healthcheck | 0 (each) | `test-*.log`, `test-exits.txt` |
| `go test -race -count=1` on daemon, app, rpc, rpc/contract, storage/sqlite, subscription, pkg/client, api | 0 (each) | `race-*.log`, `race-exits.txt` |
| `go test -race -count=1` on core, events, healthcheck | 0 (each) | `race2-*.log`, `race2-exits.txt` |
| `go vet` on owned packages + core/events/healthcheck/contract | 0 | `vet.log` / `.exit` |
| Targeted new regressions (daemon, app, rpc, sqlite) | 0 | `new-*-tests.log`, `redact-test.log` |
| `BenchmarkSnapshot5000Nodes -benchtime 20x` | 0 | `bench.log` |
| `MIHOMO_BINARY=/usr/bin/mihomo go test -race -count=2 -run TestMihomoHysteria2CertificatePinEndToEnd ./internal/core/mihomo` | 0 (2 PASS) | `hy2-pin-race.log` |

Full-tree `go test ./...` exits **1** with one failing package:
`internal/tui` at `TestZZProbeRootRealFormTabAndTyping` (`zz_probe_test.go`,
form focus/Tab). `internal/tui/pages/subscriptions` passes on this run. The
failing file is a UI-owned probe and was not present in the committed tree at
review time; this is not an API finding. The earlier
`TestServerErrorTextCannotLeakFullSubscriptionURL` failure is owned by the
TUI/pages worker and is not re-flagged here. `tests/integration` passes on the
same run. `tests/visual` is a pytest suite (no Go tests) and is outside
`go test ./...`; it was not run here.

Traffic pump close repro: `traffic-overlay.log` (exit 1) — see P2-A.

### Re-review compliance summary

- Additive proto/service surface: unchanged field numbers, old fields stable,
  generated bindings compile; `api/api_test.go` passes.
- No concrete adapter imports or singletons crossed into UI/RPC/daemon; the
  committed `mihomo.Core` satisfies `core.DiagnosticsProvider` by compile
  assertion, and the daemon consumes the optional interface.
- No real user URLs, URIs or certificate pins were used in tests or this report;
  the redaction regression uses synthetic pins only.
- Remaining action: P2-A (traffic subscriber close), P2-B (traffic source
  units/session totals), P2-8 residual (prune while disconnected). P3 items are
  classified above; two are mandatory TUI_SPEC behaviors (`remove impact`,
  `test all eligible`) and should be fixed or explicitly derived in the UI.

## Original review (retained for history)

Line numbers and “changes required” findings below refer to the pre-remediation
tree (`4b1f57a`/`26172b7`) and are retained only as history. The closure table
above is authoritative for the current tree.

### Verification run

Targeted only; the concurrent TUI rewrite was not used as a gate.

```text
go test ./internal/core/mihomo -run 'Diagnostics|FactoryProvides' -count=1
go test -race ./internal/core/mihomo -run 'Diagnostics|FactoryProvides' -count=2
go test ./internal/daemon -run 'CoreDiagnostics|VersionGate|FallbackNotNeeded|SnapshotPool|OperationAccepted|DaemonLogs|TrafficSamples' -count=1
go test -race ./internal/daemon -run 'CoreDiagnostics|VersionGate|FallbackNotNeeded|SnapshotPool|OperationAccepted|DaemonLogs|TrafficSamples' -count=1
go test ./internal/rpc ./internal/app ./internal/subscription ./internal/storage/sqlite -run 'TUI|Config|Edit|RefreshTracks|Diagnostics|Resync|Fallback|Snapshot' -count=1
go test ./api -count=1
go vet ./internal/daemon/... ./internal/app/... ./internal/rpc/... ./internal/storage/sqlite/... ./internal/subscription/... ./pkg/client/... ./api/... ./internal/core/mihomo/...
```

All passed. The committed adapter diagnostics assertions pass, including the
actual-version-under-version-gate case, stopped-core case and typed detection
failure case. The failures below are API projection/state bugs, not adapter
feature gaps.

## P1 — must fix before the UI relies on these fields

### P1-1. Disconnected/restart-suppressed snapshots ignore static eligibility and can reuse stale exclusions

`internal/daemon/status.go:135-146` calls `filterSupported` while disconnected
but discards its return values:

```go
_, _, _, _ = s.filterSupported(ctx, pool)
```

`filterSupported` (`internal/daemon/reconcile.go:407-460`) only writes
`s.excludedState`; it does not write `s.eligible`, `s.excluded` or
`s.warnings`. `buildNodeWithSelection` (`internal/daemon/status.go:180-224`)
then reads `s.eligible` and `s.excluded`.

Concrete cases:

- Daemon starts with `auto_connect=false` and four statically supported nodes.
  Snapshot shows every node `ELIGIBILITY_UNKNOWN` and `Pool.Eligible=0`, even
  though the core version/capabilities are known and all four are statically
  compatible. This is the exact “imported vs eligible” distinction the
  contract says the UI can rely on.
- Daemon connected with 20 nodes and `max_nodes=10`; ten nodes are
  capacity-excluded and stored in `s.excluded`. While disconnected, those ten
  nodes are removed by a subscription refresh. `handleMembershipChanged`
  returns early because desired connectivity is disconnected, so `s.excluded`
  is not rebuilt. The next snapshot calls `filterSupported` with the smaller
  pool: all remaining nodes fit, so it writes an empty `excludedState`, but
  `s.excluded` still contains the old capacity exclusions.
  `buildNodeWithSelection` sees `excluded=true` with an empty `excludedState`,
  falls into the `default` branch and reports `ELIGIBILITY_INCOMPATIBLE` with
  the stale “capacity reached” reason for a node that is now eligible.
- `RestartCore(restore=false)` also leaves desired connectivity connected, so
  the static re-evaluation branch does not run and the previous eligibility
  maps are projected without a fresh decision.

Fix direction: compute the eligibility/exclusion sets once per snapshot (or
return and use all four values) and do not mix a newly computed
`excludedState` with a previous `excluded` map.

### P1-2. Snapshot/RPC capability statuses contradict `CoreDiagnostics`

There are three different capability-status builders:

- `internal/daemon/diagnostics.go:87-186` (daemon diagnostics)
- `internal/rpc/convert.go:802-804` (`capabilitiesToProto` used by snapshot)
- `internal/rpc/convert.go:860-894` (`capabilityStatusFor` used by
  `CoreService.Status`/`Capabilities`)

`snapshotToProto` calls `capabilitiesToProto(snapshot.CoreCapabilities)`
(`internal/rpc/convert.go:631-634`), which passes an **empty**
`core.Diagnostics` (`:802-804`). It therefore ignores the
`snapshot.CoreDiagnostics` it is already serializing in the same response
(`:638`).

`capabilityStatusFor` ignores `diagnostics.VersionCheck` entirely
(`:860-894`). For `StateStarting`/`StateStopping` it maps a supported
capability to `BLOCKED` and then to `REASON_CODE_CAPABILITY_UNSUPPORTED`
(`:874-883`), although the capability is statically supported and the process
is only starting/stopping.

Concrete cases:

- Installed Mihomo `1.19.3`, pinned `1.19.34`, process stopped.
  `CoreService.GetDiagnostics` correctly reports
  `version_check SUPPORTED/BLOCKED VERSION_MISMATCH` and
  `protocol:vless SUPPORTED/BLOCKED VERSION_MISMATCH` (provider tests pass).
  The adapter's version-gated `Capabilities` returns `Supported=false`, so
  `GetSnapshot.CoreCapabilities.protocols[].status` (empty diagnostics) and
  `CoreService.Capabilities` (real diagnostics but no `VersionCheck` branch)
  both report `UNSUPPORTED/BLOCKED CAPABILITY_UNSUPPORTED` instead of
  `SUPPORTED/BLOCKED VERSION_MISMATCH`.
- Core is starting with all capabilities supported. `CoreService.Capabilities`
  reports `BLOCKED/CAPABILITY_UNSUPPORTED`; the UI may render “unsupported”
  when the truthful state is “starting”. A supported/stopped capability in
  the snapshot built with empty diagnostics reports
  `SUPPORTED/UNKNOWN CAPABILITY_UNKNOWN` instead of `SUPPORTED/STOPPED
  CORE_STOPPED`.

Fix direction: pass `snapshot.CoreDiagnostics` into the snapshot capability
conversion, and consolidate on one status builder that first considers
`VersionCheck`/`ProcessState` and never maps starting/stopping/version-gated
capabilities to `CAPABILITY_UNSUPPORTED`.

### P1-3. Manual fallback test reports `FAIL` when the fallback was not needed

`internal/daemon/test.go:164-209` (`probeConnectivity`) runs a full
`CheckConnectivity` cycle for the fallback check. The checker runs primary
first and returns early on primary success without running fallback
(`internal/healthcheck/checker.go:235-240`), so
`outcome.FallbackRan=false`, `outcome.FallbackOK=false` and
`outcome.Status=HEALTHY`.

`probeConnectivity` initializes `Outcome: core.CheckFail` (`:179`) and only
sets `CheckPass` when `outcome.FallbackOK` is true (`:192-195`). It never
checks `FallbackRan`.

Concrete case: user selects a healthy node and runs `t` (or `T`), which
requests all three checks. The VPN row is `PASS`, ping is `PASS`, but the
fallback row is `state=HEALTHY, outcome=FAIL, failure=""`. The scheduled
health path (`internal/daemon/persist.go:70-123`) correctly records
`NOT_NEEDED`; the manual test path does not. This directly violates
“fallback not executed is not a failure”.

Fix direction: when `kind==fallback` and `!outcome.FallbackRan`, return
`CheckNotNeeded` with `ReasonPrimarySucceeded` (and do not synthesize a
failure).

### P1-4. Persisted health reconstructs old `NOT_NEEDED` fallback rows as `FAIL`

Migration `migrations/0004_tui_projection.sql:11-15` adds `outcome` with
default `''` but does not backfill it. `applyPersistedHealth`
(`internal/daemon/status.go:336-397`) infers an empty outcome with
`inferCheckOutcome` (`:314-332`). For an old fallback row that stored
`state=unknown` and `failure_reason="not needed: primary connectivity
succeeded"` (the pre-`4b1f57a` format), `inferCheckOutcome` sees a non-empty
failure reason and returns `CheckFail` (`:328-330`).

Then `applyPersistedHealth:358-360` overwrites the failure code for every
non-empty failure reason with `CHECK_NOT_RUN`:

```go
if result.FailureReason != "" {
    result.FailureCode = core.Reason{Code: core.ReasonCheckNotRun, ...}
}
```

Concrete cases:

- Upgrade from a pre-`0004` database: every previously “not needed” fallback
  row becomes `FAIL` after daemon restart.
- Any persisted failed check loses its typed code (`PROBE_UNAVAILABLE`,
  `PROBE_UNSUPPORTED`, …) and becomes `CHECK_NOT_RUN` after restart, because
  `failure_code` is not stored (`internal/storage/storage.go:140-159`).

Fix direction: backfill `outcome='NOT_NEEDED'` for the known legacy fallback
shape, and either persist a failure code or derive it from the stored state
instead of always writing `CHECK_NOT_RUN`.

## P2 — correctness/scalability issues

### P2-1. Snapshot/ListNodes are O(n²) in node count

`buildNodeWithSelection` calls `nodeSet(s.eligible)` for every node
(`internal/daemon/status.go:183`). `Snapshot` and `ListNodes` call it once per
record (`status.go:148-151`, `internal/daemon/ops.go:186-202`). For 5,000
nodes this builds up to 25 million map entries per snapshot, plus allocations.

Concrete case: TUI refresh/snapshot with a 5,000-node pool becomes noticeably
slow and allocation-heavy, contrary to the “at least 5,000 imported nodes with
bounded memory” requirement.

Fix direction: build the eligible ID set once and pass it to the per-node
projection.

### P2-2. Traffic session counters are per-stream, not daemon-coherent

`WatchTraffic` accumulates `sessionUp/sessionDown` inside the per-RPC
goroutine (`internal/daemon/test.go:375-404`). The proto contract says these
counters are daemon-coherent and reset on daemon restart
(`api/proto/kurcl/v1/common.proto`, `TrafficSample` comments).

Concrete cases: two simultaneous `WatchTraffic` clients see different session
totals; a client reconnect resets its totals to zero; the values are not
derived from a single daemon-owned accumulator. `internal/app/rpc_adapters.go:
236-239` still says the daemon/app must not accumulate, which contradicts the
new implementation.

### P2-3. Operation tracking can leak/overwrite and drops terminal error details

`internal/daemon/operations.go:15-58` and `internal/app/operations.go:17-61`:

- `beginOperation` accepts a client-supplied ID and overwrites an existing
  entry, appending a duplicate to `operationOrder`. Eviction can then delete
  the newer entry while leaving the older order entry.
- `updateOperation` on an evicted ID does `op := s.operations[id]` (zero
  value), writes it back into `s.operations`, but never re-appends the ID to
  `operationOrder`. The entry is invisible to `listOperations` and is never
  evicted again. Repeated long-running test/refresh streams can grow the map
  without bound.
- Both `updateOperation` implementations only store `Error` when
  `reason.Code != ""` (`daemon/operations.go:54-56`,
  `app/operations.go:56-58`). Refresh failures pass message-only reasons
  (`internal/app/subscriptions.go:169-171,214-215`), so a `FAILED` refresh
  operation has no error detail.

Concrete case: 33 concurrent test streams with client operation IDs; the
oldest is evicted, then completes; its map entry is resurrected without an
order entry. Also a failed single-subscription refresh shows
`state=FAILED, error=nil` in the snapshot.

### P2-4. Refresh-all emits `Done` while the operation is still `RUNNING`

In `internal/app/subscriptions.go:157-200`, per-source `Done` events are
emitted with the `operation` variable last set to `RUNNING` (`:161-166`). The
final `updateAppOperation` to `SUCCEEDED`/`FAILED` at `:200` is not emitted to
the stream. A client that stops at the `Done` event sees a terminal event with
a non-terminal operation state, and no completion event follows.

Concrete case: refresh-all with two sources; both `Done` events carry
`operation.state=RUNNING`, then the stream closes. The snapshot later says
`SUCCEEDED`, but the stream never did.

### P2-5. Subscription edit CAS is not expressed in SQL; concurrent conflicts map to `INTERNAL`

`internal/storage/sqlite/subscriptions.go:140-194` reads `revision` and then
runs `UPDATE subscriptions ... WHERE id = ?` without a `revision = ?`
predicate. SQLite transaction isolation may prevent a lost update, but a
concurrent writer can produce `SQLITE_BUSY`/snapshot conflict, which
`classifyError` (`internal/rpc/errors.go:143-145`) does not map to
`ERROR_CODE_REVISION_CONFLICT`.

Concrete case: two clients call `EditSubscription` with the same
`expected_revision`. One wins; the other can receive `INTERNAL` instead of the
contractual `ABORTED`/`REVISION_CONFLICT` and cannot distinguish “retry after
re-read” from a server bug.

Fix direction: include `AND revision = ?` in the update and map
`RowsAffected==0` to `storage.ErrRevisionConflict`.

### P2-6. SOCKS5 status keeps a stale `VERIFIED/PASS` after disconnect

`internal/daemon/status.go:81-117` derives `Socks5Status` from the last
`markSocksVerified` values and the core listener. `Disconnect`
(`internal/daemon/ops.go:49-85`) fails production closed but never calls
`markSocksFailure` or clears `socksVerifiedAt`.

Concrete case: connect successfully (`Socks5State=VERIFIED`,
`LastResult=PASS`), then `Disconnect`. The core may stay running with a reject
route; `GetSnapshot.Socks5` still reports `VERIFIED`, `LastResult=PASS` and the
old `verified_at`, with `Reason=NONE`. The UI can show a verified proxy while
production is intentionally rejected.

Also, `socksStatus` only sets `VERIFIED` from `coreStatus.Listeners[].VerifiedAt`;
the daemon’s own `markSocksVerified` timestamp does not promote the state to
`VERIFIED`. With a core adapter that does not populate listener verification,
a daemon-verified path remains `LISTENING`.

### P2-7. Compatibility reason says `NODE_INCOMPATIBLE` while support is `UNKNOWN`

`internal/daemon/status.go:226-243`: when `excludedState==UNKNOWN` (version
gate/unverified), support is downgraded to `UNKNOWN` but the reason is still
`core.ReasonNodeIncompatible` (`:236`). `TestVersionGateDoesNotLabelEveryNode
Incompatible` asserts only `Compatibility.Support`, so this slipped through.

Concrete case: node excluded by the version gate gets
`compatibility_support=UNKNOWN` and
`compatibility_reason.code=NODE_INCOMPATIBLE`. The typed reason contradicts
the support axis and can drive an “incompatible” label in a client that keys
off the reason code.

Fix direction: use `CAPABILITY_UNKNOWN` (or a version reason) whenever
support is downgraded to `UNKNOWN`.

### P2-8. `lastChecks` grows without bound across node churn

`internal/daemon/persist.go:180-186` writes `s.lastChecks[nodeID]` and
`internal/daemon/service.go:86` owns the map; there is no delete when a node
is removed, disabled or orphan-collected. The map was introduced by this
change.

Concrete case: a long-lived daemon importing/removing subscriptions with many
unique node IDs retains every node’s last three check results forever.

## P3 — contract/quality gaps

- `PoolSummary` omits `CAPACITY_EXCLUDED`, `NOT_IN_POOL`, `BLOCKED` and
  `UNKNOWN` (`internal/daemon/diagnostics.go:308-339`). A pool of 20 nodes
  with `max_nodes=10` shows 10 eligible, 0 incompatible, 0 disabled, and no
  count explaining the other 10. `internal/tui/pages/overview` can only render
  incompatible+disabled.
- `GetStatus` omits `pool`, `operations`, `traffic_stream`, `log_stream` and
  `log_sources` even though the contract lists them on `DaemonStatus`
  (`internal/daemon/status.go:58-74`, `internal/rpc/convert.go:504-529`).
  Only `GetSnapshot` fills them. `DaemonStatus.log_stream` is documented as
  “always available”.
- Config reload conflation: `internal/app/config.go:99-101,144-157` reports
  `ConfigNotApplied` for invalid candidates (never
  `VALIDATION_FAILED`) and mutates the active `ConfigView.Status` to
  `NOT_APPLIED`/`RESTART_REQUIRED` (`:126,:146`). After a rejected reload,
  `config show` says the active config is not applied even though it is
  running. `ConfigApplyState.VALIDATION_FAILED` is defined but unused.
- Typed-reason misuse: `internal/rpc/convert.go:793-798` types every
  subscription `last_error` as `CHECK_NOT_RUN`; `internal/app/convert.go:397`
  types a resync as `CAPABILITY_UNKNOWN`. Neither is a check failure or a
  capability failure.
- `LogEntry.dropped_before` is never populated
  (`internal/daemon/test.go:309-324`, `internal/events/hub.go:204-212`).
  Finite `WatchLogs` with a small `buffer` silently drops older records
  without the promised drop metadata.
- `RemoveSubscription.ActiveNodeAffected` only checks “sole source”
  (`internal/app/subscriptions.go:82-89`). If the active node’s other source
  is disabled, removing this source leaves the node associated but out of
  pool; the active node is invalidated, yet `active_node_affected=false`.
- `TestNodes(All)` probes every stored node, including disabled and
  incompatible ones (`internal/daemon/test.go:34-37`), while the TUI contract
  says “all eligible nodes”. Testing an incompatible node can surface an
  opaque adapter error instead of an immediate eligibility reason.
- `UpdateSubscription` bumps `revision` even when no editable field changed
  (`internal/storage/sqlite/subscriptions.go:153-188`), invalidating other
  editors for a no-op.
- `mihomo.Diagnostics` never populates `LastValidationError`
  (`internal/core/mihomo/diagnostics.go:35-44`), although the contract names
  “last validation/start error”. `VersionCheck.Support` becomes `UNKNOWN` on
  detection failure (`:82-85`); availability `ERROR` is correct, but the
  static support axis arguably remains `SUPPORTED`. If that is changed,
  `filterSupported` must also treat `AvailabilityError` as version-blocked
  (`internal/daemon/reconcile.go:415-417`).
- `mihomo.Diagnostics` caches a successful `mihomo -v` result for the adapter
  lifetime (`internal/core/mihomo/diagnostics.go:52-77`). If the operator
  replaces the binary in place, `InstalledVersion` and the version gate keep
  reporting the old value until the daemon is restarted. The contract says
  “actual installed version”; a short TTL or re-check on `core restart` would
  keep the field truthful. This is a bounded-cache trade-off, not a crash bug.

## Verified as correct / acceptable

- Proto changes are additive: old field numbers and service methods are
  unchanged; new enums/messages/RPCs are appended. `api/api_test.go` passes.
- `pkg/client.API` is unchanged; `ExtendedAPI` is additive and
  `*client.Client` implements both. Typed resync is preserved for unary and
  stream errors.
- `EditSubscription` retains the stored URL unless `replace_url=true` with a
  non-empty replacement; responses use `RedactURL` and never echo the secret.
  Revision mismatch maps to `ABORTED`/`ERROR_CODE_REVISION_CONFLICT` on the
  happy conflict path.
- Proxy fetch mode never silently falls back to direct; unavailable proxy mode
  is rejected. Failed refresh retains last-known-good membership and records
  `last_attempt` separately from `last_success`.
- Daemon logs remain available when core logs are unsupported; core log
  availability is a separate source status. Log tail and stream use the log
  hub’s own sequence and typed resync.
- `CheckOutcome` is distinct from aggregate health in the scheduled health
  path; fallback `NOT_NEEDED` is recorded there.
- Config is exposed as typed read-only categories with `read_only=true`;
  reload reports `Applied=false` and `RESTART_REQUIRED` for live changes; the
  UI text points at `config reload`/`config show`, not the nonexistent
  `config edit` CLI.
- Mihomo `DiagnosticsProvider` is compile-asserted, reports the configured
  binary path and actual detected version even when the pinned gate blocks,
  caches successful detection, does not start/stop the core, and returns typed
  detection errors. The targeted adapter tests and race run pass.

## Verification gap

There is no end-to-end test that wires the real `mihomo.Core` through
`daemon.CoreDiagnostics` and the RPC conversion and asserts the
`VERSION_MISMATCH`/protocol-status projection. Existing tests cover the
adapter in isolation and the daemon with a fake provider, and the RPC test
checks only `core_id`/`installed_version` (`internal/rpc/tui_api_test.go:65-78`).
A small fixture with a fake `mihomo -v` binary through daemon + RPC would have
caught P1-2.
