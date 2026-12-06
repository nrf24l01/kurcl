# Stage 2 Review — Mihomo adapter and generic supervisor

Reviewed commit: `a05c88d` (`git diff a05c88d^ a05c88d`)
Review date: 2026-12-05
Reviewer scope: Stage 2 only. Storage and health/storage ownership were not
modified. No implementation file was changed by this review.

## Verdict

- **Spec compliance: FAIL (not acceptable as complete).** The architecture is
  sound, but two declared behaviors are concretely broken and one required
  compatibility guard is missing:
  1. Shadowsocks is advertised as supported but every Shadowsocks node renders
     as `type: shadowsocks`, which the pinned Mihomo rejects. A single SS node
     makes the whole runtime config invalid, so `Start`/`Reload` fail.
  2. After a successful reload that changes the SOCKS5 listener, supervisor
     restarts validate the *old* listener address forever. A crash after such a
     reload leaves the core permanently stuck in `starting`.
  3. Protocol support is not gated by the Mihomo version, and `Capabilities`
     advertises VLESS/XHTTP/Hysteria2/VMess/Trojan/TUIC/Shadowsocks regardless
     of the actual binary. `mihomo -t` is not a strict schema check.
- **Code quality: PASS with serious defects.** Boundaries, fail-closed routing,
  private runtime handling, serialized mutations, exact-status cold probes and
  process-group supervision are generally well implemented. The defects above
  must be fixed before Stage 2 is accepted as complete.

## Evidence reviewed

- `TASK.md` §4, §6, §11, §12, §14, §16.
- `docs/reports/stage-2.md`, `docs/reports/backend-research.md`,
  `docs/implementation-progress.md`.
- `git diff a05c88d^ a05c88d` and all Stage 2 files under
  `internal/core/mihomo` and `internal/supervisor`.
- Cross-stage contract points: `internal/core/types.go`,
  `internal/core/errors.go`, `internal/healthcheck/checker.go`.

Verification run by the reviewer:

```text
$ go test -count=1 ./internal/supervisor ./internal/core/mihomo ./internal/boundarytest
ok  internal/supervisor    0.338s
ok  internal/core/mihomo   2.092s
ok  internal/boundarytest  0.002s

$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -count=1 -run 'TestMihomoIntegration' -v ./internal/core/mihomo
--- PASS: TestMihomoIntegrationLifecycle (1.76s)
--- PASS: TestMihomoIntegrationValidation (0.02s)
```

Additional real-binary checks performed outside the repository (temporary
harness in `/tmp/opencode`, no repo changes):

- Adapter `Start` with real Mihomo v1.19.34 accepted VLESS TCP/TLS/Vision/
  REALITY/WS/gRPC/XHTTP, VMess TCP/WS, Trojan TCP/WS, Hysteria2 (with and
  without obfs), and TUIC (with and without mapped extras).
- Adapter `Start` with a Shadowsocks node failed at `mihomo -t`:
  `proxy 0: unsupport proxy type: shadowsocks`. A hand-written config using
  `type: ss` validates successfully.
- Adapter `Start` on listener A -> successful `Reload` to listener B -> SIGKILL
  the core. The replacement process never became ready; readiness repeatedly
  failed with `SOCKS listener is not accepting connections` against the old
  address A after the new process had bound B.

The existing Stage 2 integration test is green but only exercises an
**unreachable VLESS TCP node**. It does not exercise any supported protocol
mapping with a real remote endpoint, does not exercise Shadowsocks, does not
exercise a successful production-path probe, and does not exercise a restart
after a listener-changing reload. Those gaps are why the three blockers below
were not caught by the reported evidence.

## Compliance matrix

| Requirement area | Result | Notes |
|---|---|---|
| Fail-closed production route / no `DIRECT` | **PASS** | One `KURCL` select group; `REJECT` first/default; `MATCH,KURCL`; render test checks no `DIRECT`. |
| Probe routing does not touch production | **PASS** | Node-bound custom SOCKS listeners with `proxy: k_<id>`; standby probes use them. |
| Strict config trust / typed YAML subset | **PARTIAL** | No includes/providers/scripts/controller injection; no display names. Some typed options are silently dropped and header/path/host validation is incomplete (P2-2/P2-4). |
| Private runtime dir / socket perms / lock | **PARTIAL** | Initial start creates `0700` dir and tightens socket to `0600`; after supervisor restart the socket is recreated `0666` and not tightened (P3-1). Stale live-socket handling can unlink a live controller on `401`/timeout (P3-2). |
| Readiness | **PARTIAL** | Initial readiness verifies controller, fail-closed selector, production handshake and probe handshakes. Restart readiness is pinned to the initial listener address (P0-2). |
| Safe reload / rollback / serialization | **PARTIAL** | `opMu` serializes Start/Stop/Reload/Select/Reject; candidate validation, apply, verify and best-effort rollback are present. Restart-after-listener-change is broken (P0-2); some failure paths do not guarantee fail-closed if reject itself fails (P1-4). |
| Generic supervisor | **PASS with minor defects** | Process-group TERM/KILL, readiness retry, bounded backoff, reset after sustained uptime, child termination and output bounds are implemented. Minor wait/scanner and watcher-bound issues (P3-3/P3-4). |
| Per-node authenticated loopback listeners | **PASS with a collision gap** | One listener per node, random credentials, `udp:false`, private loopback. Probe ports are not checked against the production port (P2-3). |
| Exact status / TLS / cold latency | **PASS with a result-shape gap** | Cold SOCKS5 + TLS + HTTPS GET, redirects disabled, exact status, independent roots, median of successes. Mixed-success samples can leave the wrong `StatusCode` (P1-2). |
| Production path via `Probe.VerifyProductionPath` | **PASS for `Checker.Verify`; adjacent semantics gap** | Adapter checks confirmed selection and uses the production endpoint; `Checker.Verify` maps `ProbeFailureRejected` to `ErrRejected`. Scheduled active checks treat rejection as node-unhealthy (P1-3). |
| Protocol support / truthful capabilities | **FAIL** | Shadowsocks type bug (P0-1); no version gate (P0-3); capability inventory is version-blind. |
| Streams cancellation | **PASS with minor leak** | Context/core-stop cancellation and bounded channels work. Non-200 stream body is not closed (P3-5). |
| Resource limits | **PARTIAL** | Max nodes 128, API/line bounds, bounded queues. No watcher cap, no sample cap, incomplete string/header bounds (P2-4/P3-4). |
| Integration evidence | **PARTIAL** | Real process/socket/reload/crash evidence is useful, but no remote protocol, no SS, no successful production probe, no listener-change restart. |

## Prioritized findings

### P0-1 — Shadowsocks mapping emits an unsupported Mihomo type

**Evidence:** `internal/core/mihomo/nodes.go:136-140,493-504` sets
`plan.kind = string(n.Protocol)`; for `node.ProtocolShadowsocks` that is
`"shadowsocks"`. The pinned Mihomo v1.19.34 expects `type: ss`. Real check:

```text
proxy 0: unsupport proxy type: shadowsocks
configuration file ... test failed
```

A manually corrected `type: ss` config passes `mihomo -t`.

**Impact:** `Capabilities` at `core.go:79-85` and `Supports` claim Shadowsocks
support (also claimed in `docs/reports/stage-2.md:75-79`), but any SS node makes
the complete runtime config invalid. Start and Reload fail for the whole node
set, not just the SS node. This is a declared protocol support failure.

**Fix direction:** map backend proxy type explicitly
(`shadowsocks -> ss`, others as currently verified) and add a real-binary
integration case that includes an SS node, not only `buildProxy` unit tests.

### P0-2 — Restart readiness is pinned to the listener address captured at Start

**Evidence:** `internal/core/mihomo/lifecycle.go:112-114` passes
`cfg.Listener.Socks5Address` from the `Start` call into the supervisor's `Ready`
callback. A successful reload updates `c.current` at
`lifecycle.go:343-347` and can change the listener with `force=true` at
`lifecycle.go:300`, but the supervisor closure still holds the old address.
`c.readiness` at `lifecycle.go:424-465` therefore validates the old SOCKS
endpoint on every subsequent restart.

**Impact:** After a successful listener change, a core crash/restart will never
become ready: each new Mihomo process binds the new address, while readiness
dials the old address and fails. The reviewer reproduced this with real
v1.19.34: `Start(A) -> Reload(B) -> SIGKILL -> readiness loops on A`. This
violates crash recovery and safe reload acceptance.

**Fix direction:** have readiness resolve the current SOCKS address under
`c.mu` (or update a per-supervisor readiness state on successful reload) rather
than capturing the initial `cfg`.

### P0-3 — No Mihomo version validation or capability gating

**Evidence:** `internal/core/mihomo/config.go` has no minimum/pinned version.
`Start` fetches `/version` at `lifecycle.go:138` only to cache it; it never
compares it to the version required for XHTTP/Hysteria2/current option sets.
`Capabilities` at `core.go:75-100` advertises all configured protocols without
consulting the binary version. Backend research §9.1 explicitly requires
gating XHTTP (`>=1.19.22`, preferably `1.19.34` for advanced options) and
Hysteria2 (`>=1.16.0`; current options at `1.19.34`).

**Impact:** An operator can point the adapter at an older Mihomo. Kurcl will
advertise support, accept XHTTP/Hysteria2 nodes, and rely on `mihomo -t`, which
is not a strict schema check (unknown proxy keys are intentionally ignored).
This can silently drop connectivity/security options or fail only at runtime.
The integration test's exact `v1.19.34` skip does not protect production.

**Fix direction:** validate the reported version at Start before readiness;
reject incompatible XHTTP/Hysteria2 option sets; make `Capabilities`/`Supports`
truthful for the detected version (or add an adapter `MinVersion`/version
policy and fail fast).

### P1-1 — Redactor is built only at Start and is stale after Reload

**Evidence:** `internal/core/mihomo/lifecycle.go:84-87` creates
`newRedactor(cfg.Nodes, secret)` only in `Start`. `Reload` updates `c.current`
(and therefore the active credentials) at `lifecycle.go:343-360` but never
rebuilds `c.redactor`. `WatchLogs` snapshots the old redactor at
`streams.go:25`; `failStart`/reload errors and supervisor output also use the
old one via `redact`/`redactLocked`.

**Impact:** After adding/changing a subscription, new node UUIDs, passwords and
`obfs-password` values are not redacted from logs, lifecycle/error messages or
reload validation output. This violates the no-secret-in-logs requirement.

**Fix direction:** rebuild the redactor for every accepted runtime config
(including before `validateBinary` during Reload), and make log/stream
consumers resolve the current redactor per line or per stream start.

### P1-2 — `ProbeResult.StatusCode` can describe a failed sample while the result succeeds

**Evidence:** `internal/core/mihomo/probe.go:44-80` tracks `lastStatus` from any
non-zero sample and sets `result.StatusCode = lastStatus` after the loop. If
sample 1 returns 204 (success) and sample 2 returns 500 or times out, the
result has `Failure == None`, `HasLatency == true`, but `StatusCode == 500`.
`healthcheck.probeOK`/`pingOK` at `internal/healthcheck/checker.go:481-491`
require `StatusCode == ExpectedStatus`, so a valid successful sample can be
classified as a failed connectivity/ping result when `Samples > 1` (ping
defaults to 3).

**Impact:** This is a concrete adapter/healthcheck semantic mismatch: ping can
be marked invalid despite a successful 204 sample; active connectivity can be
degraded/unhealthy incorrectly if configured with multiple samples.

**Fix direction:** set the result status from the successful sample aggregation
(for example the last successful sample, or require all successful samples to
share the expected status); keep failure sample statuses separately.

### P1-3 — Healthcheck production-path behavior matches `Verify`, but scheduled checks conflate rejection with node health

**Verified match:** `healthcheck.Checker.Verify` sends `vpn_connect` with
`Samples=1` and `VerifyProductionPath=true` (`checker.go:329`). The adapter
checks `GET /proxies/KURCL` against `proxyName(req.NodeID)` and uses the
production SOCKS endpoint (`core.go:268-287`), returning
`ProbeFailureRejected` for rejected/mismatched production (`core.go:297-304`).
`Checker.Verify` maps that category to `core.ErrRejected`
(`checker.go:336-340`). This part matches adapter semantics.

**Gap:** `Checker.CheckConnectivityProduction` uses the same flag for scheduled
active checks (`checker.go:185,203`). The adapter returns a normal
`ProbeResult` with `Failure=rejected` rather than a Go error. The checker treats
that as a completed primary/fallback failure and records `UNHEALTHY`
(`checker.go:217-223`), incrementing the node's consecutive-failure count. A
local fail-closed route or stale selection is therefore charged to the node and
can trigger failover/cooldown. That may be intentional for “broken local
listener must not be masked,” but it is not the same semantic as
`Verify`/`ErrRejected`; it should be documented or returned as an incomplete
local-path error rather than node health failure.

### P1-4 — `Select` confirmation mismatch ignores a failed fail-closed rejection

**Evidence:** `internal/core/mihomo/core.go:168-176` attempts
`selectProxy(..., REJECT)` after a confirmation mismatch but discards the error;
it returns the mismatch error while the production route may remain on an
unknown/mismatched proxy. `rejectLocked` separately reports failure, but this
path does not combine it or mark the core degraded/error.

**Impact:** The caller sees a failed selection, but cannot know that production
may not actually be fail-closed. This weakens the “fail closed” guarantee on the
most sensitive mutation path.

**Fix direction:** join the mismatch and reject errors; if rejection fails,
return a typed unavailable/error state and set the core state so readiness
cannot report normal until a verified `REJECT`.

### P2-1 — Strict allowlist silently drops non-boolean `udp` values

**Evidence:** `internal/core/mihomo/nodes.go:430-435` allows the key `udp` for
Shadowsocks, but `nodes.go:536-539` only rejects the exact string `"true"` and
otherwise leaves the rendered proxy at `udp: false` (`nodes.go:498-504`). A
node with `Extra{"udp":"TRUE"}` or `{"udp":"1"}` passes validation and silently
loses the UDP request.

**Impact:** Connectivity-affecting option is silently dropped, contradicting
the strict-allowlist policy. This is a small but concrete counterexample.

**Fix direction:** parse boolean-like values explicitly; reject anything that is
not the supported representation, or map it faithfully.

### P2-2 — Other typed options are accepted and ignored

**Evidence:** `nodes.go:316-321,397-400` allow `UpMbps`/`DownMbps` for
non-Hysteria2 protocols; `buildProxy` only emits them for Hysteria2. Likewise
`Credential.Username` and `Credential.Method` are not rejected for protocols
that do not use them. These are not all connectivity-critical, but they violate
“do not silently drop” and make `Supports` less truthful.

**Fix direction:** reject non-applicable typed fields per protocol or map them
where the backend supports them.

### P2-3 — Probe listener allocation can collide with the production SOCKS port

**Evidence:** `render.go:56-57,80-83` tracks duplicate probe ports only.
`listeners.go:48-61` allocates free loopback ports without reserving the
configured production port. On initial Start the production listener is not
bound yet, so `freeLoopbackPort` can select exactly the production port; Mihomo
then cannot bind both and readiness fails.

**Fix direction:** pass the production port into allocation and exclude it (and
reserve allocated ports until applied).

### P2-4 — Header/path/host validation is incomplete and unbounded

**Evidence:** `nodes.go:185-209` rejects only `\r`, `\n` and NUL in header
values; other control characters are accepted. `Transport.Path`,
`Transport.Host` and `Security.ServerName` are not checked for control
characters, and there are no count/length bounds for headers, path, host or
server beyond the 4096-byte header value bound. `canonicalHost` does not reject
control characters.

**Impact:** Untrusted subscription content can reach generated Mihomo YAML and
HTTP/transport fields with malformed control characters and very large values.
YAML quoting prevents key injection, but this is not the strict validation the
task requires.

**Fix direction:** validate all strings destined for HTTP headers/URLs/SNI
against control characters, bound sizes and header counts, and reject rather
than rely on Mihomo validation.

### P2-5 — Probe `VerifyProductionPath` checks selection before, not after, measurement

**Evidence:** `core.go:268-287` reads `/proxies/KURCL`, compares `info.Now`, then
sets `opts.proxyAddress = socksAddress` and measures. `Probe` does not take
`opMu`, while `Select`/`Reload`/`Reject` do. Another mutation can change the
production selection between the check and the HTTPS request.

**Impact:** A production-path probe can measure traffic through a different
node than the one it reports, or return success after selection changed. The
healthcheck may attribute latency/status to the wrong node. This is a race, not
the common path, but the contract promises “requested node through production.”

**Fix direction:** serialize the check+measurement with core mutations, or
re-confirm the selection after measurement and return `rejected` if it changed;
carry the generation in the result.

### P2-6 — Reload generation is not monotonic

**Evidence:** `lifecycle.go:343-347` accepts any `cfg.Generation` from Reload.
A delayed older reload could be applied after a newer one if callers do not
serialize generations. `Start` similarly records whatever generation it is
given.

**Impact:** An out-of-order reload can regress `c.current`/runtime.yaml and
selection state. The daemon is expected to serialize, but the adapter does not
defend its own contract.

**Fix direction:** reject `cfg.Generation < c.generation` (or equal depending on
the daemon contract) with a typed stale-generation error.

### P3-1 — Socket permissions are not re-tightened after supervisor restart

**Evidence:** `secureRuntimeFiles` is called only in initial `Start`
(`lifecycle.go:148`). Supervisor restarts invoke readiness
(`lifecycle.go:452-465`) but not `secureRuntimeFiles`; Mihomo recreates its Unix
socket `0666` on every spawn. The parent remains `0700`, so cross-user control
is still blocked, but the documented defense-in-depth claim is only true for the
first process.

**Fix direction:** call `secureRuntimeFiles` from readiness once the controller
socket is available on every spawn.

### P3-2 — Stale live-socket check can unlink a live controller

**Evidence:** `lifecycle.go:60-71` removes the socket whenever `/version` fails
within 2 seconds. A live Mihomo with a different secret returns `401` and a slow
live controller can time out. The lock file protects against another Kurcl
instance, but not against a manually started Mihomo using the same private
directory. The task explicitly says not to blindly unlink a live socket.

**Fix direction:** treat `401/403` and timeout as “possibly live” and fail
without removing; only remove on connection refused/`ENOENT` after the lock is
held.

### P3-3 — Supervisor `cmd.Wait` runs concurrently with pipe scanners

**Evidence:** `internal/supervisor/process.go:47-70` starts two scanner
goroutines, then calls `cmd.Wait()` in a goroutine and only afterwards
`p.wg.Wait()`. `os/exec` documentation says `Wait` must not be called before
all reads from `StdoutPipe`/`StderrPipe` complete; `Wait` closes the pipes and
can race with the scanners, losing trailing output or producing pipe errors.

**Impact:** Output/event fidelity, not core lifecycle correctness. It weakens
the “bounded/redacted output handling” claim but is not a traffic/security
blocker.

**Fix direction:** wait for scanner goroutines first, then call `cmd.Wait`, or
use separate pipes with an explicit copy loop that is joined before `Wait`.

### P3-4 — Watcher/probe resource bounds are incomplete

**Evidence:** `WatchLifecycle` accepts an unbounded number of watcher channels
(`events.go:70-92`); each is bounded at 32. `WatchLogs`/`WatchTraffic` similarly
accept unbounded concurrent streams. `Probe` imposes no max sample count; the
configured timeout bounds time but not repeated connection attempts. HTTP
response headers from the probe target are not size-bounded before
`http.ReadResponse`.

**Impact:** Local clients or misconfiguration can create many goroutines/streams
or expensive probes. RPC-layer limits may mitigate, but the adapter itself has
no cap.

**Fix direction:** cap watchers/streams per core, cap samples and probe target
response headers, and document the limits.

### P3-5 — Non-200 stream response body is not closed

**Evidence:** `internal/core/mihomo/api.go:196-200`: `apiStatusError` reads the
body but the `stream` path returns without `drainClose`, unlike the 404 branch.
The HTTP transport connection is not returned to the idle pool until GC.

**Impact:** Minor connection/body leak on stream setup errors.

**Fix direction:** drain and close the response on every non-200 path.

### P3-6 — Runtime lock is released even if supervisor termination times out

**Evidence:** `internal/core/mihomo/lifecycle.go:222-232` calls
`sup.Stop` and then releases the runtime lock and removes the controller socket
regardless of `stopErr`. `Supervisor.Stop` can return a context error after
`killNow` without proving the child exited. A subsequent `Start` can acquire the
lock and unlink the socket while the old process is still alive.

**Impact:** Rare rapid Stop/Start sequence can defeat the singleton lock and
leave an orphan core. The normal systemd/Stop path is fine, but the adapter
should not release ownership until child exit is confirmed.

**Fix direction:** only release the lock/remove the socket after a confirmed
clean supervisor stop; otherwise keep the lock and report a hard error (or
escalate to a definite kill and re-check the PID).

## Explicit healthcheck / production-path conclusion

The critical `Probe.VerifyProductionPath` contract is **correctly wired for
`selector.Connect` verification**:

- healthcheck sends a production-path `vpn_connect` request with one sample;
- the adapter confirms the production group still names the requested node and
  probes through the production SOCKS endpoint;
- rejection or selection mismatch is reported as `ProbeFailureRejected`, which
  `Checker.Verify` translates to `core.ErrRejected`.

The remaining concerns are the scheduled-check semantic gap in P1-3 and the
result-shape/race issues in P1-2 and P2-5, not a broken `Verify` call path.

## Limitations not re-verified / ownership

- No remote VLESS XHTTP/Hysteria2 endpoint was available. Local mapping was
  checked with the real pinned `mihomo -t`/Start, but interoperability remains
  unverified.
- VMess/Trojan/TUIC behavior beyond configuration acceptance was not exercised
  through a working remote node.
- Healthcheck scheduler/storage packages are owned by other workers; this review
  only checked the `core.Probe`/`PathVerifier` contract boundary.
- No implementation changes were made by this review; the only new file is this
  report.