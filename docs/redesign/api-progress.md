# TUI API support — progress ledger

Owner: API/backend worker. Scope is the additive backend/API support for
`TUI_SPEC.md` §10.4; no UI or concrete adapter changes.

## Landed in this change

| Area | API | Evidence |
|---|---|---|
| Capability axes + reasons | `core.SupportState`, `core.AvailabilityState`, `core.Reason`, `core.CapabilityStatus`, `core.Diagnostics`, optional `core.DiagnosticsProvider` | `internal/core/diagnostics.go`; `TestCoreDiagnosticsSeparatesSupportFromStoppedAvailability`, `TestCoreDiagnosticsWithoutProviderIsTypedUnknown`, `TestVersionGateDoesNotLabelEveryNodeIncompatible` |
| Core diagnostics RPC | `CoreService.GetDiagnostics`, `pkg/client.ExtendedAPI.CoreDiagnostics` | `TestCoreDiagnosticsRPCReturnsActualVersion` |
| Snapshot coherence | `DaemonStatus.revision/retry/socks5/pool/operations/stream statuses`; `GetSnapshotResponse.pool/socks5/operations/core_diagnostics/revision` | `TestSnapshotPoolDistinguishesImportedFromLoaded`, `TestSnapshotPool...`; daemon snapshot revision = cursor sequence |
| Per-check outcomes | `HealthCheckResult.outcome/expected_status/stale/failure_code`; fallback `NOT_NEEDED` | `TestFallbackNotNeededIsNotFailure` |
| Node projections | `NodeSummary.eligibility/eligibility_reason/load_state/compatibility_*/tested/loaded/in_pool/cooldown_until` | `TestVersionGateDoesNotLabelEveryNodeIncompatible`, `TestSnapshotPoolDistinguishesImportedFromLoaded` |
| Daemon log independence | `MonitorCapabilities.Logs=true`; separate core-log status, log sources and bounded `LogHistory` | `TestDaemonLogsRemainAvailableWhenCoreLogStreamUnsupported` |
| Typed resync | `ERROR_CODE_RESYNC_REQUIRED`; `client.ErrResyncRequired`, `client.IsResyncRequired` | `TestResyncRequiredIsTypedOnClient` |
| Traffic | `TrafficSample.interval/session_up_bytes/session_down_bytes`; daemon accumulation | `TestTrafficSamplesCarryRealIntervalAndSessionCounters` |
| Subscription edit | `SubscriptionService.Edit`, revision conflict, retained masked URL, explicit replacement, fetch mode validation | `TestSubscriptionEditRetainsSecretUnlessExplicitlyReplaced`, `TestManagerEditRetainsURLAndRejectsUnavailableProxyMode`, `TestManagerEditProxyModeUsesProxyFetcherWithoutFallback`, `TestSubscriptionEditRPCUsesRevisionAndNeverEchoesURL` |
| Subscription metadata | `revision/last_attempt/last_success/next_refresh/fetch_mode/shared_node_count`, remove impact | migration `0004_tui_projection.sql`; storage/manager/RPC tests above |
| Config projection | typed read-only categories, `revision`, `ConfigApplyState`, `restart_required` | `TestConfigViewIsTypedAndExplicitlyReadOnly`, `TestReloadResultPreservesTypedRestartRequired` |
| Operations | `Operation` accepted/running/completed + real progress; test and refresh operations included in snapshot | `TestOperationAcceptedAndProgressAreDistinct` |

## API review fixes (docs/redesign/reviews/api-review.md)

All P1/P2 findings are addressed in the API-only ownership scope. No proto
field numbers or RPC names changed; only additive behaviour and new migration
`0005_health_outcome_backfill.sql`.

| ID | Fix | Test |
|---|---|---|
| P1-1 | Snapshot computes one pure eligibility projection per read (`internal/daemon/eligibility.go`); it never mutates runtime policy, ignores stale exclusion maps, clears cached exclusions on membership change, and reports a closed version gate as `UNKNOWN` + `VERSION_MISMATCH`. Capacity/unknown reasons are typed. | `TestSnapshotDisconnectedComputesEligibility`, `TestSnapshotIgnoresStaleExclusionMaps`, `TestSnapshotVersionGateReasonIsVersionMismatch` |
| P1-2 | One status resolver consumes `core.Diagnostics` (version check + process state) for `GetDiagnostics`, `GetSnapshot.CoreCapabilities` and `CoreService.Status/Capabilities`. Snapshot passes its diagnostics; bools are derived from typed support; starting/stopping is not `CAPABILITY_UNSUPPORTED`; version-gated VLESS is `SUPPORTED/BLOCKED VERSION_MISMATCH`. | `TestCapabilityStatusIsConsistentAcrossDiagnosticsAndSnapshot`, `TestStartingSupportedCapabilityIsNotUnsupported` |
| P1-3 | Manual fallback after primary success returns `NOT_NEEDED` + `PRIMARY_SUCCEEDED`, never `FAIL`. | `TestManualFallbackTestAfterPrimarySuccessIsNotNeeded` |
| P1-4 | Migration 0005 backfills legacy outcome/failure_code safely from stored state/category and persists `failure_code` going forward; unknown legacy never becomes `PASS`; expected status is not invented. Snapshot reconstruction uses persisted/derived codes. | `TestLegacyHealthRowsAreBackfilledOnUpgrade`, `TestPersistedPrimarySuccessFallbackIsNotNeededInSnapshot` |
| P2-1 | Eligible ID set is built once per snapshot; per-node projection is O(1). 5,000-node benchmark: ~7.1 ms/op, 15.3 MB/op, 201 allocs (20 iterations). | `BenchmarkSnapshot5000Nodes` |
| P2-2 | One daemon-owned traffic pump fans out enriched samples; session counters and interval are coherent across subscribers, survive one client cancelling, and reset only on daemon restart. | `TestTrafficSessionCountersAreSharedAcrossSubscribers` |
| P2-3 | Operations never overwrite a client ID, never evict running entries, re-register evicted completions visibly, stay bounded, and keep message-only terminal errors. Generated IDs include kind. | `TestOperationsAreBoundedAndNeverEvictRunning` |
| P2-4 | Refresh-all emits per-source progress (non-terminal) then exactly one terminal `Done` event with `SUCCEEDED/FAILED/CANCELED`, real progress and error detail. | `TestRefreshAllEmitsTerminalOperationWithRealProgress`, `TestTestNodesCancellationEmitsTerminalCanceled` |
| P2-5 | Subscription edit is a SQL CAS (`WHERE revision = ?`) with `RowsAffected==0 -> ErrRevisionConflict -> ABORTED/REVISION_CONFLICT`; no-op edits do not bump revision; URL secret retention unchanged. | `TestConcurrentSubscriptionEditConflictsAreTyped`, `TestNoOpSubscriptionEditDoesNotBumpRevision`, existing edit tests |
| P2-6 | SOCKS5 verification is invalidated on selection clear, disconnect, stop, failover, reload failure and core faults; a daemon-verified path promotes `VERIFIED` without adapter listener metadata. | `TestDisconnectInvalidatesSocksVerification` |
| P2-7 | Compatibility reason for an `UNKNOWN` support axis is the version/unknown reason, never `NODE_INCOMPATIBLE`. | `TestSnapshotVersionGateReasonIsVersionMismatch` |
| P2-8 | Per-node `lastChecks`, `lastHealth` and `loaded` maps are pruned to the current pool on reconciliation. | `TestMembershipChangePrunesNodeState` |

### Raw traffic source inspection

`internal/core/mihomo/streams.go` maps Mihomo `/traffic` `up`/`down` JSON values
to `core.TrafficSample.UpBytes/DownBytes`. Those values are per-interval byte
counts and match the neutral "delta since previous sample" contract. The adapter
does not set `Interval` or session counters; the daemon pump now fills them. No
adapter change is required. If a future adapter emits cumulative counters, it
must diff them before emitting; this is the only contract gap to re-check.

## Commands run (final)

```text
go test ./...
go test -race -count=1 ./internal/daemon/... ./internal/app/... ./internal/rpc/... ./internal/storage/sqlite/... ./internal/subscription/... ./pkg/client/... ./api/...
go vet ./internal/daemon/... ./internal/app/... ./internal/rpc/... ./internal/storage/... ./internal/subscription/... ./pkg/client/... ./api/... ./internal/core/... ./internal/events/... ./internal/healthcheck/...
go test -run '^$' -bench BenchmarkSnapshot5000Nodes -benchtime 20x -benchmem ./internal/daemon
go build ./...
```

`go test ./...` passes including the current TUI rewrite and integration suite.

## Deliberate limits

- Settings are read-only (`read_only=true`) with typed categories; there is no
  writable full-policy RPC. Reload reports `RESTART_REQUIRED`.
- Operation tracking is bounded in memory (32 entries; running entries are never
  evicted) and is not persisted across daemon restarts.
- Session traffic counters reset on daemon restart.
- The concrete Mihomo adapter diagnostics hook is implemented by the adapter
  owner; this worker only defines/consumes `core.DiagnosticsProvider`. If an
  adapter omits it, diagnostics are `UNKNOWN` + `DIAGNOSTICS_UNAVAILABLE`.
- No selection policy, sticky behavior or fail-closed rule changed.
- P3 findings from the review (pool reason breakdown, GetStatus extra fields,
  config reload conflation, typed subscription/resync reason misuse,
  dropped_before, remove-impact nuance, test-all eligibility filter,
  no-op display) were intentionally not changed in this P1/P2 pass.