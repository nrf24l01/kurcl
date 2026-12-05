# Stage 1 Report — Kurcl

Date: 2026-12-05
Status: **Stage 1 complete** (TASK §17 item 1). The Kurcl MVP is **not** complete.

## Scope delivered

- Go module pinned (`go 1.26.0`, supported minimum required by the pinned Charm v2
  modules), committed `go.sum`, initialized git repository.
- `internal/node`: backend-neutral node model, canonical effective settings, stable
  SHA-256 node IDs, opaque extension preservation, credential/security preservation,
  deep-copy, redaction and security warnings.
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
`Extensions`, `Connection`, `Node`, `ValidationError`.

Functions/methods: `New`, `ComputeID`, `Canonical`, `ValidateConnection`,
`Node.Validate`, `Connection.Clone`, `Node.Clone`, `Node.Redacted`,
`Node.SecurityWarnings`.

Identity decisions:
- SHA-256 hex over deterministic canonical JSON of effective connection settings.
- Display name and subscription metadata excluded.
- Opaque extension format/payload included because unknown payloads may affect
  connectivity and must not be silently dropped.
- UUID/ALPN/header/extra-map normalization is deterministic; credential values are
  preserved (not redacted) in canonical settings and excluded only by `Redacted`.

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

Methods: `New`, `Active`, `Cooldown`, `Invalidate`, `ObserveConnectivity`, `Connect`.

Behavior:
- Production is rejected before probing and after every failed candidate.
- A full bounded round is awaited (or the round deadline expires); first success
  does not short-circuit the round.
- Ranking uses only valid fresh pings from one comparable target. Valid ping ranks
  before missing/stale/mismatched ping; healthy ranks before degraded; latency then
  node ID break ties.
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

## Verification (exact commands/results)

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
- Selector `Connect` is an explicit (re)selection operation. The Stage 4 daemon must
  serialize calls and must not invoke it for ordinary latency changes.
- Selector always runs fresh probes; using permitted cached results at failover is
  optional in TASK and deferred.
- Ping-target fallback is represented by ordered `PingTargets`. Only one target is
  used for a comparison round, so timings from different endpoints are never
  compared.
- Extensions are included in identity to avoid merging nodes whose unknown options
  may differ.
- Fake core is test-only and not advertised as a production backend.

## Known limitations / concerns

- No Mihomo or other real core exists yet; protocol interoperability is unverified.
- No subprocess supervision, fail-closed production listener, storage, parsers,
  health scheduler, daemon loop, gRPC transport, CLI or TUI.
- Selector state is mutex-safe but assumes a single serialized coordinator for
  `Connect`/`ObserveConnectivity`; concurrent semantic races are a Stage 4 concern.
- Protobuf defines the `ErrorDetail` convention; actual gRPC server mapping is not
  implemented.
- The committed Go version is 1.26.0; reviewers with older toolchains must upgrade.
  The Stage 1 verification ran with the installed Go 1.27.4 toolchain.
- Stage 1 commit hash is intentionally not embedded in the commit itself; use
  `git log --oneline` (see final status).
