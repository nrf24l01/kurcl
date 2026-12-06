# Kurcl TUI API — exact implementation contract

This file is the hand-off contract for the TUI/UI worker. Names and wire fields
below are the implemented ones. Human-readable `message` strings are display
only; behaviour keys off enums/codes/revisions.

## `internal/core` diagnostics (neutral, optional adapter hook)

```go
type SupportState string // SUPPORTED, UNSUPPORTED, UNKNOWN
type AvailabilityState string // READY, STOPPED, BLOCKED, ERROR, UNKNOWN

type ReasonCode string
const (
    ReasonNone ReasonCode = "NONE"
    ReasonDiagnosticsUnavailable ReasonCode = "DIAGNOSTICS_UNAVAILABLE"
    ReasonVersionMismatch ReasonCode = "VERSION_MISMATCH"
    ReasonVersionUnverified ReasonCode = "VERSION_UNVERIFIED"
    ReasonVersionDetectionFailed ReasonCode = "VERSION_DETECTION_FAILED"
    ReasonBinaryNotFound ReasonCode = "BINARY_NOT_FOUND"
    ReasonBinaryNotExecutable ReasonCode = "BINARY_NOT_EXECUTABLE"
    ReasonCoreStopped ReasonCode = "CORE_STOPPED"
    ReasonCoreStarting ReasonCode = "CORE_STARTING"
    ReasonCoreError ReasonCode = "CORE_ERROR"
    ReasonCapabilityUnsupported ReasonCode = "CAPABILITY_UNSUPPORTED"
    ReasonCapabilityUnknown ReasonCode = "CAPABILITY_UNKNOWN"
    ReasonValidationFailed ReasonCode = "VALIDATION_FAILED"
    ReasonStartFailed ReasonCode = "START_FAILED"
    ReasonNodeIncompatible ReasonCode = "NODE_INCOMPATIBLE"
    ReasonNodeDisabled ReasonCode = "NODE_DISABLED"
    ReasonNodeCapacityExceeded ReasonCode = "NODE_CAPACITY_EXCEEDED"
    ReasonNodeNotInPool ReasonCode = "NODE_NOT_IN_POOL"
    ReasonNodeNotTested ReasonCode = "NODE_NOT_TESTED"
    ReasonProbeUnsupported ReasonCode = "PROBE_UNSUPPORTED"
    ReasonProbeUnavailable ReasonCode = "PROBE_UNAVAILABLE"
    ReasonStreamUnsupported ReasonCode = "STREAM_UNSUPPORTED"
    ReasonStreamUnavailable ReasonCode = "STREAM_UNAVAILABLE"
    ReasonConfigReadOnly ReasonCode = "CONFIG_READ_ONLY"
    ReasonRevisionConflict ReasonCode = "REVISION_CONFLICT"
    ReasonFetchModeUnavailable ReasonCode = "FETCH_MODE_UNAVAILABLE"
    ReasonTrafficUnavailable ReasonCode = "TRAFFIC_UNAVAILABLE"
    ReasonLogsUnavailable ReasonCode = "LOGS_UNAVAILABLE"
    ReasonCooldownActive ReasonCode = "COOLDOWN_ACTIVE"
    ReasonPrimarySucceeded ReasonCode = "PRIMARY_SUCCEEDED"
    ReasonCheckStale ReasonCode = "CHECK_STALE"
    ReasonCheckNotRun ReasonCode = "CHECK_NOT_RUN"
)

type Reason struct {
    Code ReasonCode
    Message string
}

type CapabilityStatus struct {
    Name string
    Support SupportState
    Availability AvailabilityState
    Reason Reason
}

type CheckOutcome string // NOT_RUN, CHECKING, PASS, FAIL, SKIPPED, STALE, UNSUPPORTED, UNAVAILABLE, NOT_NEEDED

type Diagnostics struct {
    CoreID string
    BinaryPath string
    InstalledVersion string
    VersionDetectionError string
    RequiredVersion string
    ProcessState State
    VersionCheck CapabilityStatus
    LastValidationError string
    LastStartError string
    Capabilities []CapabilityStatus
}

// Optional. Adapters that can report real binary/version/process diagnostics
// implement this. The daemon otherwise returns UNKNOWN +
// REASON_DIAGNOSTICS_UNAVAILABLE and never guesses.
type DiagnosticsProvider interface {
    Diagnostics(ctx context.Context) (Diagnostics, error)
}
```

The Mihomo adapter should implement `Diagnostics` with the actual `mihomo -v`
result/error, the adapter-declared required version (currently `1.19.34`), the
configured binary path, process state and last validation/start error. It must
return the actual version even when the version gate blocks capabilities.

## Wire enums/messages (`kurcl.v1`)

- `CapabilitySupport`: `SUPPORTED`, `UNSUPPORTED`, `UNKNOWN`.
- `AvailabilityState`: `READY`, `STOPPED`, `BLOCKED`, `ERROR`, `UNKNOWN`.
- `ReasonCode`: the codes above, plus `UNSPECIFIED`.
- `CheckOutcome`: `NOT_RUN`, `CHECKING`, `PASS`, `FAIL`, `SKIPPED`, `STALE`,
  `UNSUPPORTED`, `UNAVAILABLE`, `NOT_NEEDED`.
- `NodeEligibility`: `ELIGIBLE`, `DISABLED`, `INCOMPATIBLE`,
  `CAPACITY_EXCLUDED`, `NOT_IN_POOL`, `BLOCKED`, `UNKNOWN`.
- `NodeLoadState`: `LOADED`, `NOT_LOADED`, `UNKNOWN`.
- `ListenerState`: `CONFIGURED`, `LISTENING`, `VERIFIED`, `STOPPED`, `ERROR`,
  `UNKNOWN`.
- `OperationState`: `ACCEPTED`, `RUNNING`, `SUCCEEDED`, `FAILED`, `CANCELED`.
- `OperationKind`: `TEST`, `REFRESH`, `CONNECT`, `DISCONNECT`, `RECONNECT`,
  `SELECT`, `RESTART_CORE`, `CONFIG_RELOAD`.
- `ConfigApplyState`: `APPLIED`, `NOT_APPLIED`, `RESTART_REQUIRED`,
  `VALIDATION_FAILED`, `UNKNOWN`.

Messages:

```proto
message Reason { ReasonCode code = 1; string message = 2; }
message CapabilityStatus {
  CapabilitySupport support = 1;
  AvailabilityState availability = 2;
  Reason reason = 3;
  string name = 4; // e.g. select, logs, protocol:VLESS
}
message CoreDiagnostics {
  string core_id = 1;
  string binary_path = 2;
  string installed_version = 3;
  string version_detection_error = 4;
  string required_version = 5;
  CoreLifecycleState process_state = 6;
  CapabilityStatus version_check = 7;
  string last_validation_error = 8;
  string last_start_error = 9;
  repeated CapabilityStatus capabilities = 10;
}
message Socks5Status {
  string configured_address = 1;
  ListenerState state = 2;
  google.protobuf.Timestamp verified_at = 3;
  CheckOutcome last_result = 4;
  Reason reason = 5;
}
message PoolSummary {
  uint32 imported = 1;
  uint32 eligible = 2;
  uint32 loaded = 3;
  uint32 tested = 4;
  uint32 healthy = 5;
  uint32 degraded = 6;
  uint32 failed = 7;
  uint32 untested = 8;
  uint32 incompatible = 9;
  uint32 disabled = 10;
}
message Operation {
  string id = 1;
  OperationKind kind = 2;
  OperationState state = 3;
  repeated string entity_ids = 4;
  Progress progress = 5;
  google.protobuf.Timestamp accepted_at = 6;
  google.protobuf.Timestamp started_at = 7;
  google.protobuf.Timestamp completed_at = 8;
  Reason error = 9;
}
message LogSourceStatus { string source = 1; CapabilityStatus status = 2; }
message LogHistory {
  uint32 capacity = 1;
  uint32 retained = 2;
  uint64 first_sequence = 3;
  uint64 last_sequence = 4;
  uint64 dropped = 5;
}
```

Existing messages gain:

- `HealthCheckResult`: `outcome`, `expected_status`, `stale`, `failure_code`.
  `state` remains the aggregate/legacy health state; `outcome` is the per-check
  result. `NOT_NEEDED` is used for fallback after primary success.
- `NodeSummary`: `eligibility`, `eligibility_reason`, `load_state`,
  `compatibility_support`, `compatibility_reason`, `tested`, `loaded`,
  `in_pool`, `cooldown_until`.
- `Subscription`: `revision`, `last_attempt`, `last_success`, `next_refresh`,
  `fetch_mode`, `shared_node_count`, `last_error_detail`.
- `DaemonStatus`: `revision`, `retry_phase`, `retry_at`, `retry_attempt`,
  `socks5`, `pool`, `operations`, `traffic_stream`, `log_stream`, `log_history`,
  `log_sources`.
- `GetSnapshotResponse`: `pool`, `socks5`, `operations`, `core_diagnostics`,
  `revision`, `traffic_stream`, `log_stream`, `log_history`, `log_sources`.
- `CoreCapabilities`: typed `status` on protocol/reload/probe/reject entries,
  `traffic_status`/`logs_status`/`lifecycle_status`, `select_status`,
  `udp_status`. Legacy booleans remain.
- `TrafficSample`: `interval`, `session_up_bytes`, `session_down_bytes`,
  `has_totals`, `up_total`, `down_total`, `counter_reset`, `counter_epoch`.
  `up_bytes`/`down_bytes` remain true per-sample deltas (never a 1 s source
  blip). Session counters are daemon-coherent and reset on daemon restart;
  clients must not synthesize them. See `TRAFFIC-CONTRACT.md` for the exact
  adapter/daemon split and reset/epoch rules.
- `RemoveSubscriptionResponse`: `active_node_affected` is the actual
  post-removal impact; `active_node_impact_known=false` means the impact could
  not be determined and the UI must warn rather than assume none.
- `TestEvent`: `TestNodes(All)` probes only enabled, in-pool, compatible nodes.
  Disabled/orphaned/incompatible nodes produce typed `SKIPPED`/`UNSUPPORTED`
  results with reason codes outside the probe totals; an incompatible manual
  test returns the exact reason immediately without calling the adapter.
- `LogEntry`: `truncated`, `dropped_before`.
- `TestEvent`/`RefreshEvent`: `operation` with id/state/progress/accepted and
  completion timestamps.
- `GetConfigResponse`: `revision`, `read_only`, `categories`, `status`,
  `restart_required`. Every category field has `read_only` and `secret`.
- `ReloadConfigResponse`: `revision`, `status`, `restart_required`.
- `ErrorCode`: `ERROR_CODE_RESYNC_REQUIRED`, `ERROR_CODE_REVISION_CONFLICT`.

## RPCs

```proto
rpc CoreService.GetDiagnostics(GetCoreDiagnosticsRequest)
    returns (GetCoreDiagnosticsResponse);

rpc SubscriptionService.Edit(EditSubscriptionRequest)
    returns (EditSubscriptionResponse);

message EditSubscriptionRequest {
  string subscription_id = 1;
  uint64 expected_revision = 2; // required; mismatch -> REVISION_CONFLICT
  optional string name = 3;
  optional bool enabled = 4;
  optional google.protobuf.Duration refresh_interval = 5;
  optional string fetch_mode = 6; // direct | proxy; validated by daemon
  optional string url = 7;        // only used when replace_url=true
  bool replace_url = 8;           // false means retain server-side secret
}
```

Add subscription request also accepts `optional bool enabled` and
`string fetch_mode`.

## Go contracts

- `internal/rpc/contract.Core` adds
  `GetCoreDiagnostics(ctx context.Context) (core.Diagnostics, error)`.
- `internal/rpc/contract.Subscriptions` adds
  `EditSubscription(ctx, EditSubscriptionRequest) (subscription.SubscriptionView, error)`.
- `pkg/client.API` is unchanged. New interface:

```go
type ExtendedAPI interface {
    API
    EditSubscription(ctx context.Context, req *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error)
    CoreDiagnostics(ctx context.Context) (*kurclv1.GetCoreDiagnosticsResponse, error)
}
```

`*client.Client` implements both. Existing fakes implementing `API` still
compile. `client.ErrResyncRequired` and `client.IsResyncRequired(err)` are the
typed resync API.

## Semantics the UI can rely on

- A snapshot carries one revision. `Status.Revision`, `GetSnapshotResponse.revision`
  and the cursor sequence are consistent. Events after that revision are newer.
- Eligibility is computed fresh for every snapshot from one
  capabilities/diagnostics read; it never reuses a previous pool generation's
  exclusions and never mutates reconciliation state. A closed version gate
  yields `UNKNOWN` with `VERSION_MISMATCH`, not `INCOMPATIBLE`.
- Capability statuses in `GetDiagnostics`, `GetSnapshot.CoreCapabilities` and
  `CoreService.Status/Capabilities` derive from the same adapter diagnostics.
  A version-gated capability is `SUPPORTED/BLOCKED VERSION_MISMATCH`; a
  supported capability while the process starts/stops is not `UNSUPPORTED`.
- Fallback after a successful primary is `NOT_NEEDED` with
  `PRIMARY_SUCCEEDED`, both when streamed by a manual test and when rebuilt from
  persistence.
- `NodeSummary.eligibility`/`load_state` are explicit; imported != eligible !=
  loaded != tested. Incompatibility reasons are typed; a blocked/unknown core
  diagnostics state does not make every node `INCOMPATIBLE`.
- `HealthCheckResult.outcome` is authoritative for the check row. Aggregate
  `NodeSummary.health` remains a distinct node-level health state.
- `DaemonStatus.log_stream` is always available; `log_sources` distinguishes
  daemon/core/subscription/health/selector. Core log support is separate.
- `Subscription.last_attempt` changes on every attempt; `last_success` only on
  success. `next_refresh` is derived from `last_success + refresh_interval` when
  enabled and known.
- `EditSubscription` with an empty URL retains the stored URL. A replacement
  must set `replace_url=true`; responses never contain the raw URL.
- Config is read-only in this release (`read_only=true`). Reload reports
  `RESTART_REQUIRED`; there are no writable settings RPCs.
- `Operation.state` separates `ACCEPTED` from `RUNNING`/completion; progress is
  real completed/total, never a fabricated percentage.
