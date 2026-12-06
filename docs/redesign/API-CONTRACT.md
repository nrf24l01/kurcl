# Kurcl TUI API contract — UI consumer mapping

Status: **authoritative for what the TUI consumes**. The exact implemented wire
surface is defined by `api/proto/kurcl/v1/*.proto` and
`docs/redesign/API-IMPLEMENTATION-CONTRACT.md` (API worker). This document does
not propose a second set of field names; it maps the implemented fields to UI
requirements, records the semantics the UI relies on, and lists only genuinely
missing items (none are duplicated).

Date: 2026-12-06
Baseline inspected: `1c671d9` plus the API worker's in-tree additions
(`api/proto`, generated bindings, `internal/core/diagnostics.go`,
`internal/daemon/{diagnostics,operations}.go`, migration 0004).
Client: `kurctctl`.

---

## 1. Authority and compatibility

- **Wire authority:** `api/proto/kurcl/v1/*.proto` at the merged tree.
- **Implementation authority:** `docs/redesign/API-IMPLEMENTATION-CONTRACT.md`.
- **UI authority:** this file for how the TUI interprets those fields.
- Additive only. Existing fields/RPCs remain; old clients keep working.
- No UI behavior may parse human-readable messages. Switch on enums, stable
  reason codes, revisions, and typed errors.
- No concrete adapter/parser/Mihomo import crosses into `internal/tui`.
  Hysteria2 pin handling stays in the node/parser/adapter owner; the UI only
  displays a neutral reason code.

Current additions already implemented (verified in the tree):

```text
CapabilitySupport, AvailabilityState, ReasonCode, CheckOutcome,
NodeEligibility, NodeLoadState, ListenerState, OperationState, OperationKind,
ConfigApplyState
Reason, CapabilityStatus, CoreDiagnostics, Socks5Status, PoolSummary,
Operation, LogSourceStatus, LogHistory, ConfigField, ConfigCategory
HealthCheckResult.outcome/expected_status/stale/failure_code
NodeSummary.eligibility/eligibility_reason/load_state/compatibility_support/
  compatibility_reason/tested/loaded/in_pool/cooldown_until
Subscription.revision/last_attempt/last_success/next_refresh/fetch_mode/
  shared_node_count/last_error_detail
DaemonStatus.revision/retry_phase/retry_at/retry_attempt/socks5/pool/
  operations/traffic_stream/log_stream/log_history/log_sources
GetSnapshotResponse.pool/socks5/operations/core_diagnostics/revision/
  traffic_stream/log_stream/log_history/log_sources
CoreCapabilities.*.status, select_status, udp_status
TrafficSample.interval/session_up_bytes/session_down_bytes
LogEntry.truncated/dropped_before
ResyncRequired.reason_detail
GetConfigResponse.revision/read_only/categories/status/restart_required
ReloadConfigResponse.revision/apply_state/restart_required
ErrorCode.ERROR_CODE_RESYNC_REQUIRED / ERROR_CODE_REVISION_CONFLICT
CoreService.GetDiagnostics
SubscriptionService.Edit
TestEvent.operation / RefreshEvent.operation
```

If a field below is absent in the merged proto, the API worker’s contract wins
and the UI must degrade explicitly (“diagnostics unavailable”), not invent a
field or parse text.

---

## 2. Semantics the UI relies on

### 2.1 Support vs availability

`CapabilityStatus`:

```proto
CapabilitySupport support = 1;       // SUPPORTED | UNSUPPORTED | UNKNOWN
AvailabilityState availability = 2;  // READY | STOPPED | BLOCKED | ERROR | UNKNOWN
Reason reason = 3;                   // { ReasonCode code; string message; }
```

- `support` = can the adapter do this at all under the verified pin.
- `availability` = can it do it right now (process/listener/daemon state).
- A version mismatch is `support=UNKNOWN`, `availability=BLOCKED`,
  `reason.code=VERSION_MISMATCH`; never `UNSUPPORTED` without adapter evidence.
- A stopped core is `support=SUPPORTED`, `availability=STOPPED`,
  `reason.code=CORE_STOPPED`.
- A real absence is `support=UNSUPPORTED`, `availability=BLOCKED`,
  `reason.code=CAPABILITY_UNSUPPORTED`.
- A crash is `availability=ERROR`, `reason.code=CORE_ERROR`.
- The UI renders these as distinct words: `available`, `unavailable — core
  stopped`, `blocked — version check failed`, `unsupported`, `error — see
  diagnostics`. It never renders `false` as “unsupported”.

### 2.2 Version diagnostics

`CoreDiagnostics` (snapshot field 9, `CoreService.GetDiagnostics`):

```proto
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
```

UI rules:

- Read installed/required/version-check from `CoreDiagnostics`, including when
  the core is stopped or the version gate fails.
- `installed_version` is the actual parsed `-v` result; empty plus
  `version_detection_error` means “not detectable”.
- `version_check` is a `CapabilityStatus`; its `reason.code` distinguishes
  `VERSION_MISMATCH`, `BINARY_NOT_FOUND`, `BINARY_NOT_EXECUTABLE`,
  `VERSION_DETECTION_FAILED`, `VERSION_UNVERIFIED`.
- Do not call `CoreService.Version` as the only source: it may still return an
  operation error on a gate failure. `GetDiagnostics`/snapshot is the
  diagnostic source. If a later API change makes `Version` return diagnostics,
  the UI may use it, but must not require it.
- Keep the gate strict. Never auto-accept a different version or hide the
  mismatch.

### 2.3 Pool and node projection

`PoolSummary` (snapshot field 6, `DaemonStatus.pool`):

```proto
imported, eligible, loaded, tested, healthy, degraded, failed, untested,
incompatible, disabled
```

- `imported` = unique nodes after dedupe.
- `eligible` = enabled + compatible + within capacity.
- `loaded` = accepted by the running core.
- `tested`/`untested` = whether a completed check exists.
- `incompatible` = eligibility incompatible; **not** a health failure.
- `disabled` = admin disabled; health is disabled, not failed.
- The UI shows denominators: `4 imported · 0 eligible · 0 loaded · 0 tested`.
- Enabled is derived as `imported - disabled` for display only; do not invent a
  new field. If the derivation is ambiguous for `NOT_IN_POOL`, show imported/
  eligible/loaded and label the rest as “not in pool” only when the node detail
  says so.

`NodeSummary` additions:

```proto
NodeEligibility eligibility = 16;
Reason eligibility_reason = 17;
NodeLoadState load_state = 18;
CapabilitySupport compatibility_support = 19;
Reason compatibility_reason = 20;
bool tested = 21;
bool loaded = 22;
bool in_pool = 23;
google.protobuf.Timestamp cooldown_until = 24;
```

- The Nodes table uses `eligibility`/`load_state`/`compatibility_support` for
  the STATE column; `health` remains the aggregate health and is not forced to
  `INCOMPATIBLE` for an ineligible node.
- A version-blocked node: `eligibility=BLOCKED` or `INCOMPATIBLE`,
  `load_state=NOT_LOADED`, `compatibility_support=UNKNOWN`,
  `compatibility_reason.code=VERSION_MISMATCH`, `health=UNKNOWN` until tested.
- `eligibility_reason`/`compatibility_reason` are the only source of the
  reason text; `warnings[]` is legacy display only.
- Cooldown is `cooldown_until`; show “cooling down until …” and do not treat it
  as a failure.
- `in_pool=false` means the node is not in the effective pool; show it in the
  full node list but not in pool denominators.

### 2.4 Check outcome

`HealthCheckResult` additions:

```proto
CheckOutcome outcome = 15;
int32 expected_status = 16;
bool stale = 17;
Reason failure_code = 18;
```

- `outcome` is authoritative for the check row:
  `NOT_RUN`, `CHECKING`, `PASS`, `FAIL`, `SKIPPED`, `STALE`, `UNSUPPORTED`,
  `UNAVAILABLE`, `NOT_NEEDED`.
- `state` remains the aggregate/legacy health; do not use it as the check
  result.
- Fallback after primary success is `NOT_NEEDED`, rendered “Not needed”, never
  under “error”.
- `CHECKING` is independent of the last completed result; do not overwrite the
  last PASS/FAIL with an in-progress marker.
- `failure_code.code` is the stable reason; `failure_reason` is display text.
- `stale` means the result is older than the configured max age; show
  “stale” and the age.

### 2.5 Daemon status, SOCKS5, retry

`DaemonStatus` additions:

```proto
uint64 revision = 11;
string retry_phase = 12;
google.protobuf.Timestamp retry_at = 13;
int32 retry_attempt = 14;
Socks5Status socks5 = 15;
PoolSummary pool = 16;
repeated Operation operations = 17;
CapabilityStatus traffic_stream = 18;
CapabilityStatus log_stream = 19;
LogHistory log_history = 20;
repeated LogSourceStatus log_sources = 21;
```

`Socks5Status`:

```proto
string configured_address = 1;
ListenerState state = 2;             // CONFIGURED | LISTENING | VERIFIED | STOPPED | ERROR | UNKNOWN
google.protobuf.Timestamp verified_at = 3;
CheckOutcome last_result = 4;
Reason reason = 5;
```

UI rules:

- “Configured SOCKS5” vs “Listening” vs “Verified” are distinct. Never imply an
  endpoint is usable from configuration alone.
- Hero variants derive from `state` + `desired` + `core_diagnostics` +
  `pool` + `socks5` + `log_stream`:
  - no subscriptions: `pool.imported==0` and no subscriptions;
  - imported but no usable: `pool.imported>0 && pool.eligible==0`;
  - version blocked: `core_diagnostics.version_check.reason.code=VERSION_MISMATCH`;
  - core stopped: `core_diagnostics.process_state=STOPPED`;
  - manual disconnect: `desired=DISCONNECTED`;
  - RPC offline: transport error, last-known snapshot marked stale.
- `retry_phase`/`retry_at`/`retry_attempt` drive the retry line; do not invent a
  countdown.
- `revision` is the snapshot revision; events after it are newer.

---

## 3. Operations

`Operation` (snapshot `operations`, `TestEvent.operation`,
`RefreshEvent.operation`):

```proto
string id = 1;
OperationKind kind = 2;              // TEST | REFRESH | CONNECT | DISCONNECT |
                                     // RECONNECT | SELECT | RESTART_CORE |
                                     // CONFIG_RELOAD
OperationState state = 3;            // ACCEPTED | RUNNING | SUCCEEDED | FAILED | CANCELED
repeated string entity_ids = 4;
Progress progress = 5;               // real completed/total
google.protobuf.Timestamp accepted_at = 6;
google.protobuf.Timestamp started_at = 7;
google.protobuf.Timestamp completed_at = 8;
Reason error = 9;
```

UI rules:

- Long-running operations (test, refresh, connect/reconnect/failover, config
  reload) are tracked by `id`; `ACCEPTED` and `RUNNING` are distinct from
  completion. A late event for an older `id` must not overwrite newer state.
- Short mutations (add/edit/remove subscription, add/enable/disable node) have
  no `Operation` in the response; the UI uses a local pending state keyed by the
  entity ID and reconciles with the next snapshot revision. Do not require a
  server operation ID for them.
- Progress is real `completed/total`; never a timer or synthetic percentage.
- `CANCELED` only when the daemon says so; a UI cancel is a request.
- Snapshot `operations` is the authoritative list for restart/resync; clear
  completed operations on a new revision as specified by the daemon.

---

## 4. Logs and traffic

### 4.1 Logs

Actual fields:

```proto
LogEntry.source = 3;                 // stable source id: daemon|core|subscription|health|selector
LogEntry.sequence = 6;
LogEntry.truncated = 7;
LogEntry.dropped_before = 8;
DaemonStatus.log_stream = 19;        // CapabilityStatus for daemon logs
DaemonStatus.log_history = 20;       // capacity/retained/first/last/dropped
DaemonStatus.log_sources = 21;       // []{source, CapabilityStatus}
GetSnapshotResponse.log_stream/log_history/log_sources
ResyncRequired.reason_detail = 3;    // typed Reason
```

UI rules:

- **Daemon logs are always available while the daemon is up.** The daemon sets
  `MonitorCapabilities.Logs=true` and `WatchLogs` no longer gates on core log
  capability. Core logs are a separate source with their own status.
- Source filter uses the exact stable source strings above; this is identifier
  matching, not parsing a human message. Unknown sources render as-is and are
  included under “all”.
- If core logs are unavailable, show `Core logs unavailable — <reason>` while
  daemon/subscription/health/selector logs continue.
- `log_history` provides retained count and dropped metadata; show
  `N retained`, and `dropped before` when nonzero.
- Resync is typed: `ERROR_CODE_RESYNC_REQUIRED` and
  `client.IsResyncRequired(err)` / `client.ErrResyncRequired`; never substring
  matching. The UI resets its cursor and resubscribes once, preserving the
  bounded buffer.
- `LogEntry.truncated` means the message was capped; show a marker and full
  entry in a modal if available.
- No journald shell-out; journal command is a fallback hint only.

### 4.2 Traffic

```proto
TrafficSample.at = 1;
up_bytes = 2; down_bytes = 3;        // per-sample deltas
active_connections = 4;
interval = 5;                        // actual elapsed interval
session_up_bytes = 6;                // daemon-coherent session counters
session_down_bytes = 7;
CapabilityStatus traffic_stream;     // snapshot/DaemonStatus
```

UI rules:

- Rates come from `up_bytes`/`down_bytes` divided by `interval` (fallback to
  timestamp delta only when interval is absent). Do not difference fields twice.
- Session totals come from `session_up_bytes`/`session_down_bytes`; never sum
  instantaneous rates. They reset on daemon restart; mark a reset.
- If `traffic_stream.availability=STOPPED`, show `Traffic unavailable — core
  not running`, not “unsupported”.
- If `traffic_stream.support=UNSUPPORTED`, show `Traffic metrics not supported
  by this core`.
- Missing samples are gaps, not zeros. Fixed 60s history at ~1 Hz.

---

## 5. Subscriptions and typed edit

Actual `Subscription` additions:

```proto
uint64 revision = 9;
google.protobuf.Timestamp last_attempt = 10;
google.protobuf.Timestamp last_success = 11;
google.protobuf.Timestamp next_refresh = 12;
string fetch_mode = 13;              // direct | proxy
uint32 shared_node_count = 14;
Reason last_error_detail = 15;
```

UI rules:

- `node_count` is the unique contributed count; `shared_node_count` is the
  subset also referenced by another source. Derive exclusive count as
  `node_count - shared_node_count` for display; do not add a field.
- `last_refresh` remains last success (legacy); use `last_success` in new UI.
- Refresh state for a row is derived:
  - an active `Operation{kind=REFRESH}` whose `entity_ids` contains the
    subscription ID → `FETCHING/APPLYING` (use operation state/progress);
  - `last_attempt > last_success` and `last_error_detail.code != NONE` →
    `FAILED`;
  - otherwise `IDLE`/`SUCCEEDED`.
  Do not invent a new `refresh_state` field.
- `last_error_detail` is typed; `last_error` is display text.

### 5.1 `SubscriptionService.Edit`

```proto
message EditSubscriptionRequest {
  string subscription_id = 1;
  uint64 expected_revision = 2;      // required; mismatch -> REVISION_CONFLICT
  optional string name = 3;
  optional bool enabled = 4;
  optional google.protobuf.Duration refresh_interval = 5;
  optional string fetch_mode = 6;    // direct | proxy
  optional string url = 7;           // only used when replace_url=true
  bool replace_url = 8;              // false = retain server-side secret
}
message EditSubscriptionResponse { Subscription subscription = 1; }
```

UI rules:

- The edit form starts with the masked placeholder, not the stored URL.
- `replace_url=false` and no URL field means “keep the existing secret”.
- A replacement requires an explicitly typed URL and `replace_url=true`; empty
  URL with `replace_url=true` is a validation error.
- `expected_revision` comes from the row; on `ERROR_CODE_REVISION_CONFLICT`,
  refetch and keep the draft, showing the conflict.
- Never log/store/echo the URL; responses contain only `redacted_url`.
- Add supports `enabled` and `fetch_mode`; fetch mode `proxy` requires a working
  configured proxy and must not silently fall back to direct.
- A no-op edit returns success without a refresh; do not show a fake “saved”
  when nothing changed.

---

## 6. Settings and diagnostics

Actual config projection:

```proto
GetConfigResponse.yaml = 1; path = 2; warnings = 3;
revision = 4; read_only = 5; categories = 6; status = 7;
restart_required = 8;

ConfigCategory { name, label, repeated ConfigField fields }
ConfigField { key, label, value, read_only, secret }

ReloadConfigResponse.applied = 1; warnings = 2; status = 3;
revision = 4; apply_state = 5; restart_required = 6;
```

UI rules:

- Settings renders `categories` as structured groups; raw `yaml` is secondary
  and read-only.
- `read_only=true` is the norm in this release. Every field shows a reason:
  `restart required; edit the file and restart kurcld`. `secret=true` is masked.
- `status`/`apply_state` distinguish `APPLIED`, `NOT_APPLIED`,
  `RESTART_REQUIRED`, `VALIDATION_FAILED`, `UNKNOWN`.
- `restart_required` lists categories that cannot be applied live; show the
  real remediation. No Apply/Save/Edit control may exist without a working
  typed write RPC.
- Editable through supported RPCs only: subscription edit/enable/disable/
  refresh/remove; node enable/disable/select; connect/disconnect/reconnect; core
  restart; config reload validation.
- Diagnostics view uses `CoreDiagnostics` + `CoreCapabilities.*.status`:
  installed/required version, version check, process state, last start/
  validation error, capabilities (support + availability + reason), loaded/
  rejected counts, stream statuses, log history.

---

## 7. UI projection map

| UI element | Fields |
|---|---|
| Header RPC/proxy | `DaemonStatus.state`, `socks5.state`, transport error/stale flag |
| Overview hero | `state`, `desired_connectivity`, `selection`, active node fields, `socks5`, uptime, `core_diagnostics`, `retry_*` |
| Pool panel | `PoolSummary` |
| Checks | `NodeDetail.checks[].outcome/latency_ms/at/duration/failure_code/expected_status/stale` |
| Traffic | `TrafficSample` + `traffic_stream` |
| Activity | `Event` status/selection/core_lifecycle, last 4–8 meaningful |
| Nodes table | `NodeSummary` + `eligibility/load_state/compatibility_support/tested/loaded/in_pool/cooldown_until` |
| Node detail | `NodeDetail.summary/connection/checks` + runtime fields |
| Subscriptions table | `Subscription.name/enabled/node_count/shared_node_count/last_success/last_attempt/next_refresh/last_error_detail/revision` |
| Subscription detail | `redacted_url`, `fetch_mode`, `last_*`, `shared_node_count`, `revision`, active refresh operation |
| Add/edit form | `AddSubscriptionRequest`/`EditSubscriptionRequest`; keep-secret `replace_url`; `expected_revision` |
| Logs | `LogEntry` + `log_stream/log_sources/log_history` + typed resync |
| Settings | `GetConfigResponse.categories/read_only/status/restart_required` + raw YAML |
| Diagnostics | `CoreDiagnostics` + `CoreCapabilities.*.status` |
| Operations | `Operation` in snapshot/TestEvent/RefreshEvent |
| Errors | `ErrorDetail.code`, `RESYNC_REQUIRED`, `REVISION_CONFLICT` |

---

## 8. Error mapping (implemented)

| Condition | gRPC | ErrorCode | UI |
|---|---|---|---|
| Version mismatch (diagnostic read) | OK + `CoreDiagnostics` | — | blocked + version check reason |
| Version mismatch on Start/Select | `FailedPrecondition` | `UNSUPPORTED` + diagnostics | blocked, actionable |
| Core stopped on select/probe | `FailedPrecondition` | `CORE_NOT_READY` | unavailable — core stopped |
| Core crash | `Unavailable`/`Internal` + detail | `CORE_UNAVAILABLE` | error + diagnostics |
| Log cursor outside replay | `Aborted` | `RESYNC_REQUIRED` | typed resync |
| Snapshot generation changed | `Aborted` | `RESYNC_REQUIRED` | typed resync |
| Edit stale revision | `Aborted`/`FailedPrecondition` | `REVISION_CONFLICT` | conflict, refetch, keep draft |
| Real unsupported feature | `Unimplemented` | `UNSUPPORTED` | unsupported |
| No usable nodes | `FailedPrecondition` | `NO_AVAILABLE_NODES` | blocked — inspect nodes |
| Daemon unreachable | transport `Unavailable` | `DAEMON_UNAVAILABLE` | offline hint |
| Duplicate destructive action | `FailedPrecondition` | `CONFLICT` | pending/disabled |

Do not use `Unimplemented` for a diagnostic read or for daemon logs. Do not
classify resync by message text; use `client.IsResyncRequired(err)`.

---

## 9. Remaining UI needs (none require duplicate fields)

These are behavior/verification items for the API worker, not new field
proposals:

1. **`CoreService.Version` behavior:** if it still errors on a version mismatch,
   the UI uses `GetDiagnostics`; optionally make `Version` return OK with
   diagnostics so `kurctctl core version` can print installed/required. Do not
   add a second diagnostics message.
2. **Daemon logs independence:** ensure `MonitorCapabilities.Logs` is true while
   the daemon is alive and `WatchLogs` does not gate on `core.Capabilities.
   Streams.Logs`; core logs are reported separately via `log_sources`/
   `core_logs`. This is implemented in the inspected tree; keep it tested.
3. **Node eligibility for version-blocked nodes:** ensure
   `eligibility=BLOCKED/INCOMPATIBLE`, `load_state=NOT_LOADED`,
   `compatibility_support=UNKNOWN`, `health=UNKNOWN`; do not force
   `HEALTH_STATE_INCOMPATIBLE`.
4. **Check outcome:** ensure fallback-after-primary-success is `NOT_NEEDED`, not
   `UNKNOWN` + failure text; `CHECKING` never overwrites the last completed
   result.
5. **Subscription edit:** ensure `replace_url=false` retains the secret, empty
   URL + `replace_url=true` is invalid, and no response/log contains the URL.
6. **Typed resync/revision:** expose `client.ErrResyncRequired`/
   `IsResyncRequired` and `ERROR_CODE_REVISION_CONFLICT`; the UI will not parse
   messages.
7. **Config read-only:** ensure every category field is `read_only=true` with a
   reason; no write endpoint in this release.
8. **Operation correlation:** ensure Test/Refresh events carry the same
   `Operation.id` as the snapshot operation; accepted/running/completed are
   distinct.

---

## 10. Acceptance tests for the API/UI boundary

1. Version gate failure (test binary `-v` = 1.19.3): `GetDiagnostics` returns
   installed `1.19.3`, required `1.19.34`, `version_check` reason
   `VERSION_MISMATCH`; capabilities support `UNKNOWN`, availability `BLOCKED`;
   no `Unimplemented` from diagnostics.
2. Same scenario: `WatchLogs` delivers daemon logs; `log_sources` marks core logs
   `STOPPED/BLOCKED`; traffic `STOPPED`; Logs page remains usable.
3. Four rejected XHTTP nodes: `eligibility=INCOMPATIBLE/BLOCKED`,
   `load_state=NOT_LOADED`, `compatibility_support=UNKNOWN`,
   `compatibility_reason.code=VERSION_MISMATCH`, `health=UNKNOWN`; pool
   `4/0/0/4` (imported/eligible/loaded/incompatible).
4. Fallback not needed → `outcome=NOT_NEEDED`; no `error:` label.
5. Edit subscription with `replace_url=false` keeps the secret; replacement
   updates; stale revision returns `REVISION_CONFLICT`; no URL leak.
6. Test/refresh events carry operation IDs; late events for old IDs are ignored.
7. Log resync returns `RESYNC_REQUIRED`; `client.IsResyncRequired` works.
8. Config categories are read-only with reasons; reload returns
   `RESTART_REQUIRED`; no writable settings RPC.
9. `go build ./...`, `go test ./...`, `go test -race ./...`, `go vet ./...`
   pass; import boundary test passes; generated code is reproducible.
