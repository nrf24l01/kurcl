# Endpoint Diagnostics and Live Routing Modes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show bounded direct SNI-site diagnostics, richer semantic colors and
editable single/sticky/balanced routing, without automatic core reloads.

**Architecture:** Keep website diagnostics independent of proxy health and
core lifetime. The daemon owns persistent routing mode and health membership;
an optional neutral core contract implements verified live policy updates.
CLI/TUI use typed RPC projections, not subprocesses or adapter calls.

**Tech Stack:** Go, SQLite, protobuf/gRPC, curl, pinned Mihomo v1.19.34,
Bubble Tea/Bubbles/Lip Gloss v2 and the existing modal/capture infrastructure.

**Spec:** `docs/superpowers/specs/2026-12-07-endpoint-diagnostics-routing-design.md`

## Global Constraints

- Exact binaries: `kurcld`, `kurctctl`; backend-specific details stay in adapter.
- No automatic core reload/restart for mode changes or balancer health changes.
- Preserve sticky default, desired disconnect, private sockets and fail-closed routing.
- Direct website success never changes node health, latency, selection or cooldown.
- Actual curl, system CA verification, no inherited curlrc/proxy/auth configuration.
- At most two endpoint addresses; 5 seconds/attempt, 20 seconds/run,
  32 KiB sanitized transcript/run. No example/provider credentials in tests.
- Preserve user-owned `TUI_SPEC.md` and local `fixture`; no push/deployment.
- Source/test ownership is explicit; commits use `git commit --only` owned paths.

## Review Focus

- Hostile SNI/Host and terminal output must not become command options, credentials
  or terminal escapes; covered by Task 1 injection/sanitization tests.
- Cancellation during a stalled curl must reap the owned processes and keep the
  UI responsive; covered by Tasks 1/4 cancellation tests.
- Empty/rejected balancing membership must never fall back to DIRECT/COMPATIBLE;
  covered by Task 2 pinned-core integration and Task 3 lifecycle tests.
- A delayed health/apply result must not overwrite newer disconnect, node identity
  or policy generation; covered by Tasks 3/4 stale-result tests.
- Live membership changes must not secretly reload the core or close established
  connections; covered by Tasks 2/3 reload spies and pinned-core stream tests.

## Dependency graph and ownership

Start Tasks 1 and 2 independently. Task 3 integrates their accepted interfaces.
Task 4 consumes accepted Task 3 API; Task 5 independently reviews, verifies and
captures the integrated revision. Parent owns design, ledger and acceptance.
Workers do not spawn workers.

### Task 1: Safe endpoint-diagnostic runner

**Files:** create `internal/endpointdiag/{types,runner,curl,sanitize}.go` and
matching `_test.go` files. No RPC, core or UI edits.

**Interfaces:** produce `Runner.Run(ctx context.Context, n node.Node,
emit func(Event) error) (Result, error)` with constructor options for trusted
curl executable and test resolver. Production defaults implement spec bounds.
Define `Stage` (resolve, tcp, tls, request, response, complete), `Event`
(node ID, stage, attempt address/port, sanitized text, elapsed, optional status),
and `Result` (per-attempt outcomes, truncation/cancellation/unavailable state).
Types must distinguish HTTPS certificate failure from HTTP response success.

- [ ] Write `TestPinnedDestinationPreservesSNIHost`, `TestHTTPStatus403IsResponse`,
  `TestHTTPSFailureDoesNotHideHTTP80Response`, and tests for missing curl,
  invalid names, hostile options, proxy/curlrc isolation, cancellation and caps.
  Use local synthetic fixtures and injected ports/resolver only in test options.
- [ ] Run `go test ./internal/endpointdiag`; confirm the new behavioral tests fail.
- [ ] Implement daemon-side execution with first-argument config disabling,
  allowlisted environment, pinned resolved destination, no redirects/auth/body,
  cancellation and process-group reaping. Emit actual bounded verbose output,
  structured stages, status/timings and explicit unsupported trace fields.
- [ ] Run focused tests and `go test -race -count=5 ./internal/endpointdiag`.
  Prove no production core or health dependency exists.
- [ ] Commit only Task 1 files; report exact public types and red/green evidence.

### Task 2: Prove and implement reload-free adapter routing

**Files:** modify `internal/core/{types.go,core_test.go}`, create
`internal/core/routing.go`, `internal/core/mihomo/{routing,routing_test}.go`;
modify adapter render/API/lifecycle/files only as required; add
`internal/core/mihomo/routing_integration_test.go`, fake routing tests.

**Interfaces:** produce `core.RouteMode` constants sticky, single, round-robin;
`core.RoutePolicy{Mode, PinnedID, Members, Generation}` with deep clone/validation;
`core.RoutingController` exposing `SetRoutePolicy(context.Context, RoutePolicy)
error` and `RoutePolicy(context.Context) (RoutePolicy, error)`.
Add `RuntimeConfig.Route` and typed routing capabilities with supported modes
and live-membership support. Zero policy preserves current sticky semantics.
The fake backend implements truthful optional capability/failure controls.

- [ ] First write a pinned-core integration proving two-node round-robin, live
  removal/addition, empty-pool rejection, readback and established-stream survival.
  Assert no config reload/restart controller call and unchanged process identity.
- [ ] Confirm baseline failure. Inspect pinned v1.19.34 behavior, not only current
  docs. Gate: no verified live mechanism means stop and report, never auto-reload.
- [ ] Implement a private application-generated file-provider mechanism if proven:
  no autonomous health/fetch, top-level selector with REJECT, no DIRECT/COMPATIBLE
  empty fallback, adapter-only provider/proxy names. Verify effective membership.
- [ ] Add rollback/readback mismatch, empty membership, generation/deep-clone,
  unsupported capability and provider-write failure tests. Keep Select/Selected
  valid for existing single-node callers; balanced mode reports no fake active ID.
- [ ] Run `go test -race ./internal/core/...` and verified `MIHOMO_BINARY` routing
  integrations. Commit owned paths only, report capability proof and exact API.

### Task 3: Persistent daemon policy and shared RPC/CLI API

**Files:** create daemon endpoint-diagnostic/routing files and tests; extend
`internal/storage/sqlite/state.go` with tested atomic routing-policy persistence;
update daemon operations/reconciliation/snapshot/health handling as necessary.
Own `api/proto/kurcl/v1/{common,daemon,node}.proto`, generated bindings,
`internal/rpc/contract/contract.go`, RPC services, app adapters, `pkg/client/api.go`
and focused client/CLI tests.

**Interfaces:** consume Tasks 1/2. Produce `Service.DiagnoseNode(ctx, id, emit)`
and `Service.SetRoutingPolicy(ctx, policy)`; expose streaming
`NodeService.DiagnoseEndpoint` and unary `DaemonService.SetRoutingPolicy`.
RPC messages mirror typed diagnostic events and route status, adding fields
without renumbering existing ones. Status includes configured/effective mode,
generation, members, optional pinned ID, apply state and safe reason.
Shared client methods use existing context/stream conventions.
CLI: `kurctctl nodes diagnose <id>` and
`kurctctl routing show|set sticky|set single --node <id>|set balancer`.

- [ ] Write fail-first tests for default compatibility, persisted pin across restart,
  removed/disabled pin rejection, explicit disconnect, stale concurrent apply,
  rollback, failed persistence and health-threshold-driven live member removal.
  Add a core reload/restart spy: these paths must perform zero automatic reloads.
- [ ] Implement serialized policy application and generation checks. Balanced
  health is node-bound, never misattribute one random production path to a member.
  Membership follows existing usable-health/freshness/cooldown rules. Keep
  unsupported/unloaded nodes explicit and never solve missing capability by reload.
- [ ] Add diagnosed-node removal/change and cancellation tests: results stay bound
  to original identity; no health, desired state or selection mutation.
- [ ] Add wire/client/CLI tests for stream errors, unavailable curl, unsupported
  backend/mode, persistence failure and truthful balanced status.
- [ ] Run proto generation, focused daemon/storage/RPC/client/CLI race tests and
  architecture boundaries. Commit explicit owned paths and publish final contracts.

### Task 4: Visible colored diagnostics and routing controls

**Files:** `internal/tui/{viewmodel,pages/nodes,pages/overview,pages/settings,theme}`,
minimal root/modal/session contracts and tests, test-only fixture scenarios.
Reuse existing components; no backend or RPC implementation edits.

**Interfaces:** consume Task 3 shared client and typed projections. A Nodes detail
action opens a scrollable diagnostic modal with DIRECT/non-health label,
443/80 attempt summaries and live curl transcript. Overview shows routing mode;
Settings Selection provides validated mode/pin choice and apply result.

- [ ] Write fail-first Update/View tests for live diagnostic stages, Esc cancel,
  Ctrl+C cleanup, stale identity/result handling and responsive page navigation.
- [ ] Implement asynchronous root-owned operations; no nested programs or
  synchronous command execution in Update. Show unavailable/error distinctly.
- [ ] Test mode controls: applied vs pending/failed, pinned/active vs balanced
  members, disconnected state and reload-required rejection without auto-apply.
- [ ] Enrich existing semantic colors for headings, addresses, timings and stages;
  assert readable dark/light/ANSI output and color-free labelled no-color output.
  Test 40×12 and 72×24 modal layout plus wide views.
- [ ] Run TUI/viewmodel/theme tests and race checks; commit scoped UI/tests/fixtures.

### Task 5: Independent review and delivery evidence

**Files:** scoped tests discovered by review; README/STATUS/design acceptance notes,
`docs/redesign/reviews/` and actual PTY evidence using existing capture tooling.

- [ ] Independently review exact integrated revision for subprocess safety,
  redirect/proxy/config isolation, persistence, lifecycle/concurrency and no reload.
- [ ] Resolve actual blocking findings; re-review fixes and affected regressions.
- [ ] Run build, full tests/race/vet/module verification, proto regeneration and
  local pinned-Mihomo routing integrations. Never use private remote credentials.
- [ ] Capture actual diagnostic progress/result, all routing modes and confirmation/
  failure states at relevant sizes/themes from a committed binary; inspect PNGs.
- [ ] Document delivered behavior, actual availability limits and install requirement
  for curl. Commit intended evidence/docs only; no publication or deployment.
