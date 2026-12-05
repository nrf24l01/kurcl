# Stage 1 Report — Kurcl

Date: 2026-12-05
Status: **Stage 1 complete** (TASK §17 item 1). The Kurcl MVP is **not** complete.

## Scope delivered

- Go module pinned (`go 1.26.0`, a supported Go version selected to match the
  minimum required by the planned Charm v2 pins, which are not yet added in Stage 1),
  committed `go.sum`, initialized git repository.
- `internal/node`: backend-neutral node model, canonical effective settings, stable
  SHA-256 node IDs, opaque effective-option preservation, non-identity source
  metadata, credential/security preservation, deep-copy, redaction and security
  warnings.
- `internal/core`: typed `Core` contract for lifecycle/readiness/reload/cancellation/
  channels/probes/selection/rejection; capability inventory; typed errors; factory
  registry; documented semantics in `internal/core/doc.go`.
- `internal/core/fake`: controllable fake core for tests (lifecycle errors, select
  errors, confirmation override, probe callback, recorded calls, observable streams).
- `internal/selector`: backend-neutral sticky-lowest-latency selector with injected
  clock, prober and production-path verifier.
- `api/proto/kurcl/v1`: complete API for Daemon, Node, Subscription, Core, Config and
  Monitor services, with committed Go/gRPC bindings and reproducible generation.
- Import-boundary test preventing domain packages from importing concrete adapters or
  the test fake.
- Plan and ledger under `docs/`.

Explicitly **not** implemented in Stage 1: Mihomo adapter, supervisor, storage,
subscription parsers/refresh, health-check scheduler, daemon reconciliation, gRPC
server/client, CLI, TUI, systemd/install assets, integration tests. No MVP or
production-readiness claim is made.

## Public APIs

### `internal/node`

`ID`, `Protocol`, `Transport`, `SecurityMode`, `Credential`, `Header`,
`RealityOptions`, `TransportOptions`, `SecurityOptions`, `ProtocolOptions`,
`Extensions`, `SourceMetadata`, `Connection`, `Node`, `ValidationError`.

Functions/methods: `New`, `ComputeID`, `Canonical`, `ValidateConnection`,
`Node.Validate`, `Connection.Clone`, `Node.Clone`, `Node.Redacted`,
`Node.SecurityWarnings`; constant `MaxExtensionBytes`.

Identity decisions:
- SHA-256 hex over deterministic canonical JSON of effective connection settings.
- Display name, `Node.Metadata` and subscription metadata are excluded.
- `Extensions` is restricted by documentation and validation to effective
  connection options. It must not carry display names or source bookkeeping; those
  belong in `Node.Metadata`. Extension format/payload is included in identity
  because unknown options may affect connectivity and must not be silently dropped.
- ALPN order is identity-bearing (TLS preference). Protocol option keys preserve
  case; keys that collide after trimming are rejected. Header names are
  case-normalized and sorted. Credential values are preserved in canonical
  settings and excluded only by `Redacted`.

### `internal/core`

`Core` methods: `ID`, `Version`, `Capabilities`, `Supports`, `Validate`, `Start`,
`Stop`, `Reload`, `Status`, `Select`, `Selected`, `Reject`, `Probe`, `WatchTraffic`,
`WatchLogs`, `WatchLifecycle`.

Types: `State`, `SupportResult`, `Capabilities` (protocol/reload/stream/probe/select/
reject/UDP/max-nodes), `RuntimeConfig`, `ListenerConfig`, `Status`, `Selection`,
`ProbeKind`, `ProbeRequest`, `ProbeResult`, `ProbeSample`, `ProbeFailureCategory`,
`TrafficSample`, `LogEntry`, `LifecycleEvent`, `Factory`, `FactoryConfig`, `Registry`.

Typed errors: `Error`, `ErrorKind`, sentinels `ErrUnsupported`, `ErrNotReady`,
`ErrUnavailable`, `ErrInvalidConfig`, `ErrTimeout`, `ErrCanceled`, `ErrRejected`,
`ErrNotFound`, `ErrNoSelection`, `ErrInternal`; helpers `IsKind`, `IsCanceled`,
`IsTimeout`.

Documented semantics:
- `Start` blocks until production readiness; `Reload` validates and preserves the
  last working config on failure; reload disruption is advertised.
- Context cancellation/timeouts are typed; probe failures are target-level data,
  not Go errors.
- Watch channels are bounded, may drop/close, close on stop/context end, and require
  resnapshot after closure.
- `Reject` means fail closed; adapters that cannot safely reject advertise stopping
  the listener.
- `Select` is not complete until `Selected` confirms the same node.

### `internal/selector`

`Strategy` (`sticky-lowest-latency`), `Config`/`DefaultConfig`, `Deps`, `Clock`/
`RealClock`, `Prober`/`ProbeFunc`, `PathVerifier`/`VerifyFunc`, `HealthStatus`,
`PingSample`, `CandidateProbe`, `ConnectivityResult`, `FailureDecision`, `Attempt`,
`Outcome`.

Methods: `New`, `Active`, `ActiveGeneration`, `Cooldown`, `Invalidate`,
`ObserveConnectivity`, `Connect`.

Behavior:
- Production is rejected before probing and after every failed candidate.
- `Connect` rounds are single-flight serialized. `Connect`, `Invalidate` and the
  threshold path of `ObserveConnectivity` serialize all production-core mutations
  and publish/clear operations through a core-operation lock. A newer
  `Invalidate`/failover cancels the round, and an obsolete result cannot publish an
  active node or overwrite the core selection (generation is re-checked under the
  publish lock).
- `Config.SelectionTimeout` bounds the whole round: probing, select/confirmation,
  production-path verification and publication. A full round is awaited (or the
  deadline expires); first success does not short-circuit it. Candidates not
  started or not completed before the deadline are reported as
  `AttemptSkipped`/`Incomplete` and are never cooled down as node failures.
  `Outcome.DeadlineExceeded` is set only when the overall deadline prevented
  completion; a successful connection after a partial probe phase is not marked
  deadline-exceeded.
- `ObserveConnectivity` treats `Status` as authoritative, rejects missing
  timestamps, and ignores in-progress, unknown, stale, future-dated, pre-selection
  and obsolete-generation results. Failover rejection holds the same core-operation
  lock as publication, and `Core.Reject` uses a bounded detached cleanup context.
- Ranking uses only valid fresh pings from one comparable target. Valid ping ranks
  before missing/stale/mismatched ping; healthy ranks before degraded; latency then
  node ID break ties. Freshness and positive latency are evaluated at ranking time.
- Active node is sticky. Faster standbys and recovered standbys never preempt it.
- Two consecutive dual-target failures (configurable) reject traffic and clear
  confirmation. Failed candidates enter exponential recovery cooldown (30s→5m).
- Successful selection requires `Core.Select` + matching `Core.Selected` + injected
  production-path verification. Any failure rejects and tries the next candidate.
  A real node failure enters cooldown; caller cancellation or the overall round
  deadline does not cool down a candidate.
- All-down rounds return `OutcomeNoAvailableNodes` with `FailClosed: true`; cooldown
  expiry permits a later recovery round.

### `kurcl.v1` protobuf

Services: `DaemonService`, `NodeService`, `SubscriptionService`, `CoreService`,
`ConfigService`, `MonitorService`; complete message types for status/snapshot,
nodes, subscriptions, health checks, core capabilities, config, typed errors,
sequenced events, traffic and logs. Generated bindings are committed under
`api/gen/kurcl/v1`.

## TDD evidence

Tests were authored before production code and observed failing:

- `internal/node`: compile failure for undefined `Connection`, `ProtocolVLESS`,
  `TransportXHTTP`, etc.
- `internal/core` and `internal/core/fake`: compile failure for undefined
  `ErrorKind`, `FactoryConfig`, `Core`, etc.
- `internal/selector`: `no non-test Go files` (no implementation existed).

Then implementation was added until focused tests passed. Selector tests cover the
TASK §7 acceptance table, fallback-only success, missing/stale/mismatched-target
ping, cooldown exclusion/expiry, fail-closed verification failure/confirmation
mismatch, full-round waiting and all-down recovery.

## Verification at original Stage 1 commit (pre-review)

Environment: Go `go1.27.4-X:nodwarf5 linux/amd64`, protoc `36.1`,
`protoc-gen-go v1.36.9`, `protoc-gen-go-grpc v1.5.1`.

```text
$ go build ./...
exit 0

$ go test -count=1 ./...
ok  	github.com/Technik12345/kurcl/api	0.007s
?   	github.com/Technik12345/kurcl/api/gen/kurcl/v1	[no test files]
ok  	github.com/Technik12345/kurcl/internal/archtest	0.005s
ok  	github.com/Technik12345/kurcl/internal/core	0.004s
ok  	github.com/Technik12345/kurcl/internal/core/fake	0.005s
ok  	github.com/Technik12345/kurcl/internal/node	0.005s
ok  	github.com/Technik12345/kurcl/internal/selector	0.026s

$ go vet ./...
exit 0 (no output)

$ go test -race -count=1 ./...
ok  	github.com/Technik12345/kurcl/api	1.018s
?   	github.com/Technik12345/kurcl/api/gen/kurcl/v1	[no test files]
ok  	github.com/Technik12345/kurcl/internal/archtest	1.015s
ok  	github.com/Technik12345/kurcl/internal/core	1.012s
ok  	github.com/Technik12345/kurcl/internal/core/fake	1.012s
ok  	github.com/Technik12345/kurcl/internal/node	1.017s
ok  	github.com/Technik12345/kurcl/internal/selector	1.039s

$ make generate
protoc ... exit 0 (committed bindings reproducible)
```

Coverage (informational): core 81.4%, node 83.2%, selector 71.0%, fake 59.0%.

## Decisions and assumptions

- Module path `github.com/Technik12345/kurcl` chosen because the repository had no
  prior module identity.
- `Node.Enabled` defaults true via `node.New`; persisted enable flags belong to
  storage in a later stage.
- Selector `Connect` is an explicit (re)selection operation. It is internally
  single-flight, but the Stage 4 daemon should still serialize commands and must not
  invoke it for ordinary latency changes.
- Selector always runs fresh probes; using permitted cached results at failover is
  optional in TASK and deferred.
- Ping-target fallback is represented by ordered `PingTargets`. Only one target is
  used for a comparison round, so timings from different endpoints are never
  compared.
- `Extensions` is for effective connection options only and is included in identity;
  source/display metadata belongs in `Node.Metadata` and is excluded from identity.
- Fake core is test-only, uses per-subscriber bounded streams, and advertises only
  test-scoped capabilities.

## Post-review fixes (2026-12-05)

Independent review: `docs/reports/stage-1-review.md`. Fixed in the Stage 1-owned
packages; no concrete adapter, supervisor, `go.mod`, `go.sum` or `internal/core`
interface file was changed. Stage 2 remains free to build on the existing interface.

| ID | Fix |
|---|---|
| P2-1 | `Connect` rounds are single-flight and all production-core mutations/publishes are serialized. Invalidate/failover increments a generation token, cancels the round, and rejects under the core-operation lock; obsolete results cannot publish. Regression: `TestConnectIsSerializedSingleFlight`, `TestInvalidateCancelsInflightRoundAndFailsClosed`, plus R1/R2 tests. |
| P2-2 | `ConnectivityResult.Status` is authoritative; missing timestamps, `InProgress`, `UNKNOWN`/`INCOMPATIBLE`/`DISABLED`, stale/future/pre-selection timestamps and obsolete generations are ignored. Regression: `TestObserveConnectivityUsesAuthoritativeStatus`, `TestObserveConnectivityIgnoresStaleAndObsoleteResults`, `TestObserveConnectivityIgnoresResultOlderThanMaxAge`, `TestObserveConnectivityRejectsMissingTimestamp`. |
| P2-3 | Bounded worker-pool probes distinguish not-started/incomplete candidates from real probe failures. Incomplete candidates get `AttemptSkipped` and no cooldown; the overall round deadline bounds apply/verify too, and cancellation does not penalize candidates. Regression: `TestRoundDeadlineDoesNotCoolDownUnprobedCandidates`, R3/R4 tests. |
| P2-4 | All fail-closed `Reject` calls use a bounded context detached from caller cancellation (`Config.RejectTimeout`, default 3s). Regression: `TestFailClosedRejectSurvivesCanceledSelectionContext`, `TestInvalidateWithCanceledContextStillRejects`. |
| P2-5 | Fake watch streams are per-subscriber, close on context cancellation and Stop (including never-started cores), broadcast without competing, and support restart after Stop. Regression: `TestFakeWatchStreamsArePerSubscriberAndCancelable`, `TestFakeWatchStreamsCloseOnStopAndRestart`, `TestFakeStopClosesWatchersRegisteredBeforeStart`. |
| P2-6 | Import-boundary test walks all `internal/`, `pkg/` and `cmd/` Go files and treats nested adapter subpackages as adapter-specific. Concrete adapters are allowed only in their own tree and the composition root (`cmd/kurcld`, `internal/app`); the fake is test-only. Regression: `TestImportBoundaryAcrossRepository`, `TestImportBoundaryCatchesFutureDomainAdapterImport`. |
| P2-7 | `Extensions` is documented/validated as effective-option-only, bounded to 64 KiB; source metadata lives in non-identity `Node.Metadata`. Cross-source dedup is regression-tested. Regression: `TestSourceMetadataIsNotIdentityBearing`, `TestExtensionsValidation`, `TestDedupAcrossSourcesIgnoresNamesAndMetadata`. |
| P3-1 | `Canonical` carries an explicit "contains secrets, never log" warning; `ComputeID` remains the non-secret digest. |
| P3-2 | `Redacted` is documented as display-only and no longer implies it can be round-tripped through `Validate`. Regression: `TestRedactedIsDisplayOnly`. |
| P3-3 | ALPN order is identity-bearing; protocol option keys preserve case; trimmed-key collisions are rejected. Regression: `TestComputeIDPreservesALPNOrder`, `TestComputeIDPreservesProtocolExtraKeyCase`, `TestComputeIDRejectsTrimmedExtraKeyCollision`. |
| P3-4 | Ping validity requires positive latency and non-negative age; freshness is evaluated at ranking time. Regression: future/zero-latency ranking cases and `TestPingFreshnessIsEvaluatedAtRankingTime`. |
| P3-6 | Proto adds `NodeConnection` REALITY key/short ID, service name, headers and protocol options; `LogEntry.sequence`; `HealthCheckResult` sample totals/details; `FieldError.redacted` with an explicit no-secret-echo rule. Regression: `TestKurclV1RedactionAndDetailFields`. |
| P3-7 | Fake probes reject unknown nodes, `Select` consults `Supports`, and default capabilities no longer claim exact HTTP status, latency or UDP support. Regression: `TestFakeProbeRejectsUnknownNode`, `TestFakeSelectRejectsUnsupportedNode`, `TestFakeDefaultCapabilitiesAreTestOnly`. |
| P3-8 | Stage 1 report wording corrected; `make check` now includes `build`. |

### Re-review fixes (R1–R9)

Independent re-review: `docs/reports/stage-1-rereview.md`.

| ID | Fix |
|---|---|
| R1 | `ObserveConnectivity` threshold failover now holds the same core-operation lock as `Connect` publication; it re-checks active id + generation before bumping the round generation, clears state, cancels, and rejects while serialized. Regression: `TestObserveThresholdCannotRaceConnectPublication`. |
| R2 | Publication is a single `publish(gen,id)` critical section that re-checks `roundGen` under the state lock before assigning active state. Regression: `TestPublishRejectsStaleGenerationUnderLock`, `TestInvalidateDuringVerificationPreventsPublish`. |
| R3 | Caller cancellation or the overall deadline during Select/Selected/Verify rejects fail-closed but does not cool down the candidate. Regression: `TestCancellationDuringVerifyDoesNotCooldown`. |
| R4 | `Config.SelectionTimeout` now bounds probe + select/confirm + verify + publish end-to-end; deadline exhaustion returns a timeout and accurate `Incomplete`/`DeadlineExceeded`. Regression: `TestSelectionTimeoutBoundsApplyAndVerify`, `TestProbeConsumingSelectionBudgetFailsClosedWithoutCooldown`. |
| R5 | Architecture scan treats every import under a concrete adapter root (`internal/core/<adapter>` and nested subpackages) as adapter-specific; only the adapter tree and composition root are exempt. Regression: nested `internal/core/mihomo/config` cases in `TestImportBoundaryCatchesFutureDomainAdapterImport`. |
| R6 | Added cross-source dedup regression proving different display names and `Node.Metadata` produce the same stable ID and do not appear in canonical identity. Regression: `TestDedupAcrossSourcesIgnoresNamesAndMetadata`. |
| R7 | External `ObserveConnectivity` observations require a non-zero `At`; zero timestamps are ignored as `missing observation timestamp`. Regression: `TestObserveConnectivityRejectsMissingTimestamp`. |
| R8 | Fake `Stop` closes watchers even when the core was never started. Regression: `TestFakeStopClosesWatchersRegisteredBeforeStart`. |
| R9 | Corrected the Charm/Go wording and updated concurrency/deadline claims to match the enforced implementation. |

Deferred pending Stage 2 coordination because they change the shared `internal/core`
contract: P3-5 (`ProbeRequest` samples/median should be optional for connectivity
checks) and the `Status.Generation` suggestion. Neither blocks the fixes above.

### Final review acceptance

`docs/reports/stage-1-final-review.md` reviewed commit `aea988a`: Stage 1 spec
compliance **PASS**, code quality **PASS with non-blocking residuals**, R1–R9
**resolved**, no Stage 2 foundation blocker. No further implementation changes were
made after acceptance.

Stage 4 handoff residuals are recorded in `docs/implementation-progress.md`:
treat any Invalidate/fail-closed error as “stop/restart the core” because a
core-operation lock timeout can leave backend selection active; keep the overall
round `SelectionTimeout` distinct from the bounded cleanup `RejectTimeout`; and
require production-path verifiers to honor cancellation/deadline (publication does
not re-check the round context after a verifier returns success).

### Post-review verification (exact output)

Stage 2 concurrently owns `internal/supervisor` and `internal/core/mihomo`; at
re-review time the adapter tree was mid-implementation and did not compile, and the
supervisor previously contained only a test file. Repository-wide `go test ./...`,
`go build ./...` and `make check` therefore could not complete. The Stage 1-owned
package set was verified explicitly:

```text
$ go test -count=1 ./api/... ./internal/archtest ./internal/core ./internal/core/fake ./internal/node ./internal/selector
ok  	github.com/Technik12345/kurcl/api	0.004s
?   	github.com/Technik12345/kurcl/api/gen/kurcl/v1	[no test files]
ok  	github.com/Technik12345/kurcl/internal/archtest	0.003s
ok  	github.com/Technik12345/kurcl/internal/core	0.003s
ok  	github.com/Technik12345/kurcl/internal/core/fake	0.003s
ok  	github.com/Technik12345/kurcl/internal/node	0.003s
ok  	github.com/Technik12345/kurcl/internal/selector	0.297s

$ go vet ./api/... ./internal/archtest ./internal/core ./internal/core/fake ./internal/node ./internal/selector
exit 0 (no output)

$ go test -race -count=1 ./api/... ./internal/archtest ./internal/core ./internal/core/fake ./internal/node ./internal/selector
ok  	github.com/Technik12345/kurcl/api	1.017s
?   	github.com/Technik12345/kurcl/api/gen/kurcl/v1	[no test files]
ok  	github.com/Technik12345/kurcl/internal/archtest	1.016s
ok  	github.com/Technik12345/kurcl/internal/core	1.012s
ok  	github.com/Technik12345/kurcl/internal/core/fake	1.014s
ok  	github.com/Technik12345/kurcl/internal/node	1.022s
ok  	github.com/Technik12345/kurcl/internal/selector	1.317s

$ go build ./api/... ./internal/core ./internal/core/fake ./internal/node ./internal/selector
exit 0

$ make generate
protoc ... exit 0 (committed bindings reproducible; checksums unchanged)
```

`TestImportBoundaryAcrossRepository` scans `internal/supervisor`, the in-progress
`internal/core/mihomo` tree and all other current `internal/`, `pkg/` and `cmd/`
packages; it passed and did not report any adapter-boundary violation.

## Probe-fault classification (healthcheck-review P1-4, 2026-12-06)

Cross-layer contract: `docs/reports/selector-fault-contract.md`.

- Added `selector.ProbeFailureClass` + exported `ClassifyProbeError`.
- Added optional `selector.NodeFailureClassifier` (`NodeFailure() bool`) that a
  `Prober` error may implement. `*healthcheck.Fault` will return `false` (health
  worker change); true means a real remote node failure and permits cooldown.
- Neutral typed core errors (`not_ready`, `unavailable`, `unsupported`, `rejected`,
  `no_selection`, `not_found`, `invalid_config`, `internal`, `timeout`) and
  cancellation/deadline classify as backend/canceled, never node failure.
- Probe phase now aborts the whole round on a backend or canceled fault:
  fail-closed reject, no cooldowns, `Outcome.State == OutcomeBackendFault` (backend)
  and a typed error chain preserved for the daemon. `OutcomeNoAvailableNodes` is
  reserved for real node failures.
- Remote dual failure reported as `CandidateProbe{Connectivity: HealthUnhealthy}`
  still cools down; a node-failure-marked probe error still cools down.
- Existing apply/verify error handling is unchanged (verification failure cools
  down; cancellation/deadline during apply/verify does not).
- Regression tests: `TestProbeBackendFaultAbortsRoundWithoutCooldown`,
  `TestProbeBackendFaultDoesNotCooldownAlreadyFailedNode`,
  `TestProbeNodeFailureErrorCoolsDownAndContinues`,
  `TestProbeCanceledErrorDoesNotCooldownOrPublish`,
  `TestRemoteDualFailureStillCoolsDown`, `TestClassifyProbeError`.

Verification (scoped, concurrent healthcheck WIP excluded):

```text
$ go test -count=1 ./internal/selector
ok  	github.com/Technik12345/kurcl/internal/selector	0.300s

$ go test -race -count=1 ./internal/selector
ok  	github.com/Technik12345/kurcl/internal/selector	1.323s

$ go vet ./internal/selector
exit 0 (no output)

$ go build ./internal/selector
exit 0
```

## Known limitations / concerns

- No Mihomo or other real core exists yet; protocol interoperability is unverified.
- No subprocess supervision, fail-closed production listener, storage, parsers,
  health scheduler, daemon loop, gRPC transport, CLI or TUI.
- `ObserveConnectivity` requires a non-zero `At` for external observations; Stage 4
  health scheduling must stamp completion time. Zero timestamps are ignored.
- Selector serializes `Connect`/`Invalidate` and the failover path of
  `ObserveConnectivity`, and guards publication with the active generation; the
  Stage 4 daemon still owns the single reconciliation loop and event ordering.
- P3-5 (`ProbeRequest` optional samples for connectivity checks) and a possible
  `Status.Generation` field are deferred because they change the shared `internal/core`
  contract owned with Stage 2.
- Protobuf defines the `ErrorDetail` convention; actual gRPC server mapping is not
  implemented.
- The committed Go version is 1.26.0; reviewers with older toolchains must upgrade.
  The Stage 1 verification ran with the installed Go 1.27.4 toolchain.
- Stage 1 commit hash is intentionally not embedded in the commit itself; use
  `git log --oneline` (see final status).
