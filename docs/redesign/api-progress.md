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

All P1/P2 findings from `docs/redesign/reviews/api-review.md` are fixed in the
owned proto/neutral-daemon/app/rpc/client/storage/subscription surface. No field
numbers changed; one additive migration was added.

| ID | Fix | Regression test |
|---|---|---|
| P1-1 | Snapshot evaluates one pure eligibility projection per read (`internal/daemon/eligibility.go`); status reads no longer mutate runtime policy. Stale exclusion maps are ignored and cleared on membership change. A closed version gate is `UNKNOWN` + typed version reason, never `NODE_INCOMPATIBLE`; capacity nodes are explicitly `CAPACITY_EXCLUDED`. | `TestSnapshotDisconnectedComputesEligibility`, `TestSnapshotIgnoresStaleExclusionMaps`, `TestSnapshotVersionGateReasonIsVersionMismatch` |
| P1-2 | `CoreService.Status/Capabilities`, `GetDiagnostics` and `GetSnapshot.CoreCapabilities` all derive from the same adapter diagnostics. Snapshot passes its diagnostics; typed support is authoritative over adapter booleans; starting/stopping maps to `CORE_STARTING`/`CORE_STOPPED`, not `CAPABILITY_UNSUPPORTED`; pinned-version gate is `SUPPORTED/BLOCKED VERSION_MISMATCH`. | `TestCapabilityStatusIsConsistentAcrossDiagnosticsAndSnapshot`, `TestStartingSupportedCapabilityIsNotUnsupported` |
| P1-3 | Manual fallback after primary success is `NOT_NEEDED` + `PRIMARY_SUCCEEDED`; no synthetic failure. | `TestManualFallbackTestAfterPrimarySuccessIsNotNeeded` |
| P1-4 | `0005_health_outcome_backfill.sql` backfills legacy outcome/failure-code from stored state/category/reason, never inventing `PASS` or an expected status; `failure_code` is persisted and reconstructed. | `TestLegacyHealthRowsAreBackfilledOnUpgrade`, `TestPersistedPrimarySuccessFallbackIsNotNeededInSnapshot` |
| P2-1 | Eligible ID set built once per snapshot; per-node projection is map-lookup only. | `BenchmarkSnapshot5000Nodes` |
| P2-2 | One daemon-owned traffic pump fans out samples. Session counters and interval are coherent across subscribers, survive one client cancelling, and reset only on daemon restart. The daemon does not derive a rate. | `TestTrafficSessionCountersAreSharedAcrossSubscribers` |
| P2-3 | Operations never overwrite a client ID, never evict running entries, re-register evicted completions, stay bounded, and keep message-only errors. Generated IDs include the operation kind. | `TestOperationsAreBoundedAndNeverEvictRunning` |
| P2-4 | Refresh-all emits progress events then exactly one terminal `Done` carrying `SUCCEEDED/FAILED/CANCELED`, real progress and error detail; cancellation is terminal too. | `TestRefreshAllEmitsTerminalOperationWithRealProgress`, `TestRefreshAllCancellationEmitsTerminalCanceled`, `TestTestNodesCancellationEmitsTerminalCanceled` |
| P2-5 | Subscription edit is a SQL CAS `WHERE id = ? AND revision = ?`; `RowsAffected==0 -> ErrRevisionConflict -> ABORTED/REVISION_CONFLICT`; no-op edits do not bump revision; masked URL retention/replacement unchanged. | `TestConcurrentSubscriptionEditConflictsAreTyped`, `TestNoOpSubscriptionEditDoesNotBumpRevision` |
| P2-6 | SOCKS verification is invalidated on selection clear, disconnect, stop, failover, reload failure and core faults. A daemon-verified path promotes `VERIFIED` even without adapter listener metadata. | `TestDisconnectInvalidatesSocksVerification` |
| P2-7 | Compatibility reason for `UNKNOWN` support is the version/unknown reason, never `NODE_INCOMPATIBLE`. | `TestSnapshotVersionGateReasonIsVersionMismatch` |
| P2-8 | Per-node `lastChecks`, `lastHealth` and `loaded` maps are pruned to the current pool each reconciliation. | `TestMembershipChangePrunesNodeState` |
| node redaction | Narrow `internal/rpc` regression using the real `nodeDetailToProto` converter and protojson: synthetic typed + nested `xhttp.download-settings` pins absent, non-secret path/host/mode/header/REALITY public key preserved. No node/adapter edits; synthetic pins only. | `TestNodeDetailProtoJSONRedactsNestedPins` |

### Raw traffic source check

`internal/core/mihomo/streams.go` maps `/traffic` `up`/`down` to per-interval
deltas (`core.TrafficSample.UpBytes/DownBytes`), matching the neutral contract.
The adapter leaves `Interval` and session counters for the daemon pump, so no
adapter fix is required. Re-check only if a future adapter emits cumulative
counters: it must diff them before emitting.

## Verification

Owned gates were run unpiped against the current working tree, with full
stdout+stderr redirected per command and the exit code captured separately
(logs under `/tmp/opencode/apireview/`).

| Gate | Exit |
|---|---|
| `go build ./cmd/kurcld` | 0 |
| `go build ./...` | 0 |
| `go test -count=1` on daemon, app, rpc, rpc/contract, storage/sqlite, subscription, subscription/parser, pkg/client, api, core, events, healthcheck | 0 (each) |
| `go test -race -count=1` on daemon, app, rpc, rpc/contract, storage/sqlite, subscription, pkg/client, api | 0 (each) |
| `go vet` on owned packages and core/events/healthcheck/contract | 0 |

No PASS is inferred from filtered or piped output. Every gate above was run
unpiped with full output redirected to a log and a separate exit-code capture.

Measured benchmark on the committed tree (`-benchtime 20x`):

```text
BenchmarkSnapshot5000Nodes-8   20   7,525,228 ns/op   15,368,104 B/op   4,201 allocs/op
```

That is linear in node count (per-read projection plus one clone per node), well
inside the "5,000 imported nodes with bounded memory" requirement.

### Full-tree status (recorded, not inferred)

`go test -count=1 ./...` currently exits **1** with exactly one failing package:

```text
FAIL github.com/Technik12345/kurcl/internal/tui/pages/subscriptions
     (TestServerErrorTextCannotLeakFullSubscriptionURL)
```

That package is page-rendering code owned by the TUI/pages worker and is under
active edit in the working tree; it is outside this worker's API scope and was
not modified here. `tests/integration`, `tests/visual` and all API-owned
packages pass on the same run. This is recorded rather than claimed green.

## Deliberate limits

- Settings are read-only (`read_only=true`) with typed categories; there is no
  writable full-policy RPC. Reload reports `RESTART_REQUIRED`.
- Operation tracking is bounded in memory (32 entries; running entries are never
  evicted) and is not persisted across daemon restarts.
- Session traffic counters reset on daemon restart.
- The concrete Mihomo adapter diagnostics implementation is owned by the adapter
  worker; this worker defines/consumes `core.DiagnosticsProvider`. An adapter
  without it yields `UNKNOWN` + `DIAGNOSTICS_UNAVAILABLE`.
- No selection policy, sticky behavior or fail-closed rule changed.
- P3 findings (pool reason breakdown, `GetStatus` extra fields, config reload
  conflation, typed subscription/resync reason misuse, `dropped_before`,
  remove-impact nuance, test-all eligibility filter, no-op display) were
  intentionally not changed in this P1/P2 pass.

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
