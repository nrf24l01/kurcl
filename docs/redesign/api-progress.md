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

## Commands run

```text
go test ./internal/daemon/... ./internal/app/... ./internal/rpc/... ./internal/storage/sqlite/... ./internal/subscription/... ./pkg/client/... ./api/... ./internal/core/... ./internal/events/... ./internal/healthcheck/...
go test -race ./internal/daemon/... ./internal/app/... ./internal/rpc/... ./internal/storage/sqlite/... ./internal/subscription/... ./pkg/client/... ./api/...
go vet ./internal/daemon/... ./internal/app/... ./internal/rpc/... ./internal/storage/... ./internal/subscription/... ./pkg/client/... ./api/... ./internal/core/... ./internal/events/... ./internal/healthcheck/...
go test ./internal/archtest ./internal/boundarytest
go build ./cmd/kurcld
```

All passed in this worktree. `go test ./...` currently fails in `internal/tui`
and `tests/integration` because a concurrent TUI rewrite is mid-flight
(undefined TUI messages/pages); those files are outside this worker's ownership
and were not modified.

## Deliberate limits

- Settings are read-only (`read_only=true`) with typed categories; there is no
  writable full-policy RPC. Reload reports `RESTART_REQUIRED`.
- Operation tracking is bounded in memory (32 entries) and is not persisted
  across daemon restarts.
- Session traffic counters reset on daemon restart.
- The concrete Mihomo adapter diagnostics hook is implemented by the adapter
  owner; this worker only defines/consumes `core.DiagnosticsProvider`. If an
  adapter omits it, diagnostics are `UNKNOWN` + `DIAGNOSTICS_UNAVAILABLE`.
- No selection policy, sticky behavior or fail-closed rule changed.