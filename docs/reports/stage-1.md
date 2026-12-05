# Stage 1 Report — Kurcl

Date: 2026-12-05
Status: **Stage 1 complete** (TASK §17 item 1). The Kurcl MVP is **not** complete.

## Scope delivered

- Go module pinned (`go 1.26.0`, supported minimum required by the pinned Charm v2
  modules), committed `go.sum`, initialized git repository.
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
- `Connect` and `Invalidate` are internally single-flight serialized. A newer
  `Invalidate` cancels the round and an obsolete result can never publish an active
  node or overwrite the core selection.
- A full bounded round is awaited (or the round deadline expires); first success
  does not short-circuit the round. Candidates not started or not completed before
  the deadline are reported as `AttemptSkipped`/`Incomplete` and are never cooled
  down as node failures.
- `ObserveConnectivity` treats `Status` as authoritative, ignores in-progress,
  unknown, stale, future-dated, pre-selection and obsolete-generation results, and
  applies a bounded detached cleanup context to `Core.Reject` even when the caller
  context is canceled.
- Ranking uses only valid fresh pings from one comparable target. Valid ping ranks
  before missing/stale/mismatched ping; healthy ranks before degraded; latency then
  node ID break ties. Freshness and positive latency are evaluated at ranking time.
- Active node is sticky. Faster standbys and recovered standbys never preempt it.
- Two consecutive dual-target failures (configurable) reject traffic and clear
  confirmation. Failed candidates enter exponential recovery cooldown (30s→5m).
- Successful selection requires `Core.Select` + matching `Core.Selected` + injected
  production-path verification. Any failure rejects, cools down and tries the next
  candidate.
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
| P2-1 | `Connect`/`Invalidate` are single-flight serialized with a context-aware round lock. Invalidate increments a generation token, cancels the round, waits briefly and rejects; obsolete results cannot publish. Regression: `TestConnectIsSerializedSingleFlight`, `TestInvalidateCancelsInflightRoundAndFailsClosed`. |
| P2-2 | `ConnectivityResult.Status` is authoritative; `InProgress`, `UNKNOWN`/`INCOMPATIBLE`/`DISABLED`, stale/future/pre-selection timestamps and obsolete generations are ignored. Regression: `TestObserveConnectivityUsesAuthoritativeStatus`, `TestObserveConnectivityIgnoresStaleAndObsoleteResults`, `TestObserveConnectivityIgnoresResultOlderThanMaxAge`. |
| P2-3 | Bounded worker-pool probes distinguish not-started/incomplete candidates from real probe failures. Incomplete candidates get `AttemptSkipped` and no cooldown; `Outcome.Incomplete`/`DeadlineExceeded` are reported. Regression: `TestRoundDeadlineDoesNotCoolDownUnprobedCandidates`. |
| P2-4 | All fail-closed `Reject` calls use a bounded context detached from caller cancellation (`Config.RejectTimeout`, default 3s). Regression: `TestFailClosedRejectSurvivesCanceledSelectionContext`, `TestInvalidateWithCanceledContextStillRejects`. |
| P2-5 | Fake watch streams are per-subscriber, close on context cancellation and Stop, broadcast without competing, and support restart after Stop. Regression: `TestFakeWatchStreamsArePerSubscriberAndCancelable`, `TestFakeWatchStreamsCloseOnStopAndRestart`. |
| P2-6 | Import-boundary test now walks all `internal/`, `pkg/` and `cmd/` Go files. Concrete adapters are allowed only in their own package and the composition root (`cmd/kurcld`, `internal/app`); the fake is test-only. Regression: `TestImportBoundaryAcrossRepository`, `TestImportBoundaryCatchesFutureDomainAdapterImport`. |
| P2-7 | `Extensions` is documented/validated as effective-option-only, bounded to 64 KiB, and excluded from `Node.Metadata`; source metadata is explicitly non-identity-bearing. Regression: `TestSourceMetadataIsNotIdentityBearing`, `TestExtensionsValidation`. |
| P3-1 | `Canonical` carries an explicit "contains secrets, never log" warning; `ComputeID` remains the non-secret digest. |
| P3-2 | `Redacted` is documented as display-only and no longer implies it can be round-tripped through `Validate`. Regression: `TestRedactedIsDisplayOnly`. |
| P3-3 | ALPN order is identity-bearing; protocol option keys preserve case; trimmed-key collisions are rejected. Regression: `TestComputeIDPreservesALPNOrder`, `TestComputeIDPreservesProtocolExtraKeyCase`, `TestComputeIDRejectsTrimmedExtraKeyCollision`. |
| P3-4 | Ping validity requires positive latency and non-negative age; freshness is evaluated at ranking time. Regression: future/zero-latency ranking cases and `TestPingFreshnessIsEvaluatedAtRankingTime`. |
| P3-6 | Proto adds `NodeConnection` REALITY key/short ID, service name, headers and protocol options; `LogEntry.sequence`; `HealthCheckResult` sample totals/details; `FieldError.redacted` with an explicit no-secret-echo rule. Regression: `TestKurclV1RedactionAndDetailFields`. |
| P3-7 | Fake probes reject unknown nodes, `Select` consults `Supports`, and default capabilities no longer claim exact HTTP status, latency or UDP support. Regression: `TestFakeProbeRejectsUnknownNode`, `TestFakeSelectRejectsUnsupportedNode`, `TestFakeDefaultCapabilitiesAreTestOnly`. |
| P3-8 | Stage 1 report wording corrected; `make check` now includes `build`. |

Deferred pending Stage 2 coordination because they change the shared `internal/core`
contract: P3-5 (`ProbeRequest` samples/median should be optional for connectivity
checks) and the `Status.Generation` suggestion. Neither blocks the fixes above.

### Post-review verification (exact output)

Stage 2 concurrently owns `internal/supervisor`; at review time it contained only a
test file with no implementation, so the repository-wide `go test ./...`/`make check`
could not complete. The Stage 1-owned package set was verified explicitly:

```text
$ go test -count=1 ./api/... ./internal/archtest ./internal/core ./internal/core/fake ./internal/node ./internal/selector
ok  	github.com/Technik12345/kurcl/api	0.004s
?   	github.com/Technik12345/kurcl/api/gen/kurcl/v1	[no test files]
ok  	github.com/Technik12345/kurcl/internal/archtest	0.003s
ok  	github.com/Technik12345/kurcl/internal/core	0.003s
ok  	github.com/Technik12345/kurcl/internal/core/fake	0.003s
ok  	github.com/Technik12345/kurcl/internal/node	0.004s
ok  	github.com/Technik12345/kurcl/internal/selector	0.075s

$ go vet ./api/... ./internal/archtest ./internal/core ./internal/core/fake ./internal/node ./internal/selector
exit 0 (no output)

$ go test -race -count=1 ./api/... ./internal/archtest ./internal/core ./internal/core/fake ./internal/node ./internal/selector
ok  	github.com/Technik12345/kurcl/api	1.020s
?   	github.com/Technik12345/kurcl/api/gen/kurcl/v1	[no test files]
ok  	github.com/Technik12345/kurcl/internal/archtest	1.015s
ok  	github.com/Technik12345/kurcl/internal/core	1.015s
ok  	github.com/Technik12345/kurcl/internal/core/fake	1.023s
ok  	github.com/Technik12345/kurcl/internal/node	1.022s
ok  	github.com/Technik12345/kurcl/internal/selector	1.093s

$ go build ./...
exit 0

$ make generate
protoc ... exit 0 (committed bindings reproducible; checksums unchanged)
```

`TestImportBoundaryAcrossRepository` scans `internal/supervisor` and all other
current `internal/`, `pkg/` and `cmd/` packages; it passed and did not report any
adapter-boundary violation.

## Known limitations / concerns

- No Mihomo or other real core exists yet; protocol interoperability is unverified.
- No subprocess supervision, fail-closed production listener, storage, parsers,
  health scheduler, daemon loop, gRPC transport, CLI or TUI.
- Selector serializes `Connect`/`Invalidate` and guards stale observations, but the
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
