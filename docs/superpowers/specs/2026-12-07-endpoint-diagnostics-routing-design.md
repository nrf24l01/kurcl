# Endpoint diagnostics, visible routing modes and richer terminal colors

Date: 2026-12-07
Status: requirements agreed; user explicitly rejected automatic balancer reloads.
Implementation plan requires review before execution.
Baseline: `8fa227a`. User-owned `TUI_SPEC.md` and local `fixture` stay untouched.

## Intent and agreed distinction

The user wants curl-like diagnostics of the website named by a node's SNI/Host,
using the endpoint address from the imported link, on HTTPS 443 and HTTP 80.
They explicitly confirmed this is diagnostic information that must be shown.
A direct website response does not prove the proxy tunnel works.

Also requested: richer text colors, visibility of the connection strategy and
the ability to change between single-node, balancer and sticky lowest-ping modes.
The new routing-mode request supersedes the older sticky-only scope in TASK.md;
backend isolation and fail-closed routing remain mandatory.

## Approaches

1. Change the existing proxy fallback into a direct website check. Rejected:
   this could keep a broken proxy classified usable after a direct HTTP success.
2. Keep the existing tunnel-health fallback and add a separate endpoint
   diagnostic. Recommended: preserves health semantics and explicitly exposes
   the extra information the user confirmed.
3. Use a Go HTTP client and approximate curl output. Possible, but actual curl
   better matches the requested verbose troubleshooting output. Use a bounded,
   controlled curl subprocess; report missing curl as unavailable, never as a
   failed node or invented trace.

For balancing, a real per-new-connection data-plane policy is required.
Periodically calling Select to switch the global active node is not balancing.
The daemon owns mode and eligible membership; the adapter owns backend encoding.

## Endpoint diagnostic behavior

- Entry: an explicit Nodes detail action, also exposed through the shared CLI
  and typed RPC client. It works while the proxy core is stopped.
- Label: **Endpoint/SNI diagnostic — DIRECT; does not determine proxy health**.
  Keep the existing proxied fallback labelled as a tunnel-health check.
- Website name: explicit SNI first, transport Host if SNI absent, then the
  endpoint hostname. Validate names; no arbitrary provider-supplied headers,
  credentials, paths, query strings, commands or raw node URI reach curl.
  Report unavailable when no usable name/address can be derived.
- Destination: node endpoint IP, not the public DNS address of the SNI name.
  If the endpoint is a hostname, resolve that hostname and show its addresses;
  use bounded address attempts and report exactly which address was tested.
  Pin each request to the selected address while retaining website SNI/Host.
- Check both `https://name:443/` and `http://name:80/`, independently. Any
  complete HTTP response status is an endpoint response, including 4xx/5xx.
  An HTTP 80 response never conceals a TLS 443 failure.
- This diagnostic validates the website certificate for the chosen name using
  the system CA store, like ordinary curl. It never inherits AllowInsecure.
  Proxy authentication, REALITY keys, browser fingerprints, configured tunnel
  ALPN and proxy certificate pins are not inputs to this separate website
  request. Label them **not tested by this diagnostic**; tunnel checks continue
  enforcing their own TLS policy and pins unchanged. Show the website's actual
  negotiated ALPN when curl reports it, without implying tunnel validation.
- Show address resolution, TCP connect, TLS handshake/certificate, request,
  response status, elapsed times, curl exit code and the failing stage.
  Include a scrollable verbose transcript, clearly marked as actual curl output.
- Disable curl config files, proxy environment inheritance, redirects,
  credentials, response bodies and unbounded output. Use context cancellation,
  per-attempt and total time limits, bounded concurrency and subprocess cleanup.
  No shell interpolation. Sanitize terminal controls and redact sensitive data.
- The result is per node and tied to that node's current connection identity.
  Removing/changing a node cannot attach an old result to another selection.
  Diagnostic success/failure never changes health, latency ranking, cooldown,
  desired connectivity, selection or production traffic.
- Execution is daemon-side, not in the TUI or core. Resolve curl once from a
  controlled system executable path (`/usr/bin/curl`, then `/bin/curl`), not
  writable working directories or arbitrary provider/user command strings.
  Use an allowlisted locale/system-CA environment, no HOME/curl config/proxy
  variables; use curl's first-argument config-disable flag explicitly.
  Proposed caps: 5 seconds per address/port attempt, 20 seconds total,
  two endpoint addresses, 32 KiB sanitized transcript per run. Kill and reap
  the owned process group on cancellation; reaching output limits is explicit.
- Do not automatically contact the example hostname supplied in the request.
  Tests use local HTTP/TLS servers and synthetic names.

## Routing modes

Expose a persistent daemon-owned mode, with an explicit apply operation through
CLI/RPC/TUI. Ordinary config reload remains validate/restart-only; do not pretend
the existing reload operation hot-applies this new setting.

| Mode | Behavior |
|---|---|
| Sticky lowest ping (default) | Choose the lowest comparable healthy latency at connect/failover; remain until failure or explicit invalidation. Existing behavior preserved. |
| Single node | Pin a chosen eligible node; if it fails, reject production traffic instead of selecting another node. Explicit user action may change the pin. |
| Balancer | Round-robin new connections across the currently verified eligible healthy members. Existing connections are not intentionally rotated. Remove failed members; reject when none remain. |

Single mode persists both mode and stable pinned node ID across restart.
Without an explicit node, pin the current verified active node; if there is
none, require a choice. Removal, disablement, connection-identity change or
failed verification of the pin rejects traffic and reports the reason, never
falls back to automatic selection. Restart with desired connectivity enabled
revalidates only the pin; desired disconnect still wins.

Balancer eligible membership follows the existing health/freshness/cooldown
rules, including connectivity-usable DEGRADED nodes, rather than inventing a
new health definition. Failure thresholds are retained. One usable member is
allowed; zero members rejects. Do not mix latency measurements across targets.
Automatic core reloads for mode or balancer health/membership changes are
forbidden. Use live updates only. If a change cannot be applied live, report
the limitation and leave it unapplied; never substitute a reload/restart.
Do not silently enable a deferred change when a later health event occurs.

Overview and Settings show configured mode, effective route, pending/error state,
and either pinned/active node or balanced member count. Never describe a balancer
as one globally active node. Nodes detail shows whether a node is a member.

Applying a mode is serialized with selection/reload/reconciliation. Validate
capability and membership, safely reject while changing if necessary, verify the
effective backend route, and only then publish success. On failure restore the
last verified route or remain rejected. Persist only a coherently applied mode;
restart restores it, while explicit disconnect remains disconnected.

Backend-neutral optional routing-policy capability/interface keeps load-balancer
details inside the adapter. Unsupported backends explicitly reject unsupported
modes; no fake or cosmetic mode switch. Verify pinned Mihomo support against its
official docs and local integrations before exposing balancer as supported.
If applying needs a disruptive reload, leave the change unapplied and explain
that explicit user reconfiguration is needed. No health event, mode selection
or retry is permission for a reload/restart.

Contract direction: an optional routing-policy controller applies and reads
back a neutral policy (mode, pinned ID or member IDs, generation); unsupported
cores keep the existing Select/Selected contract. RuntimeConfig carries the
desired neutral policy for initial start/recovery. Route status is additive
typed RPC data, not a fictional single Selection: configured/effective mode,
generation, member IDs, optional pinned/active ID, apply state and reason.
Node summaries identify balanced membership. The daemon verifies the effective
policy against its intended generation/membership before reporting connected.

Mihomo retains the top-level production select group and REJECT. A load-balance
subgroup, if supported and integration-verified, only encodes the daemon-owned
member set and round-robin distribution; it cannot choose health targets,
perform autonomous health checks or add DIRECT/COMPATIBLE when empty. This is
the narrowly scoped reconciliation of TASK.md's older no-balancing rule.

The official API documents a scoped proxy-provider update distinct from
`PUT /configs` (full core reload). Investigate a private, application-generated
file provider for balanced membership, with provider/group autonomous health
checks and periodic fetch disabled. Never use downloaded provider config.
The adapter must prove live add/remove, fail-closed empty membership, readback
and survival of an established connection using pinned Mihomo v1.19.34 before
advertising this capability. A current documentation example is not that proof.
If the live mechanism is unsafe/unavailable, stop at that gate and report the
blocker rather than implement auto reload or a cosmetic balancer.

References inspected 2026-12-07:
`https://wiki.metacubex.one/en/api`,
`https://wiki.metacubex.one/en/config/proxy-providers/`,
`https://wiki.metacubex.one/en/config/proxy-groups/load-balance`.

## Presentation

Use the existing Bubble Tea v2 root, Bubbles viewport and semantic Lip Gloss
theme. Stronger contrast and color separation for headings, addresses, timings,
stage progress, response status, routing mode and error/warning text. Retain
dark/light/ANSI/no-color support and text labels; color is never the only signal.
Run diagnostics asynchronously with cancellation; navigation and quitting stay
responsive. Don't introduce nested programs or synchronous commands in Update.

## Verification and acceptance

- Local TLS/HTTP fixtures verify pinned destination, preserved SNI/Host, 443/80
  independence, arbitrary HTTP status acceptance and exact failure stages.
- Test certificate failure/pin mismatch, timeout, DNS/TCP failure, absent curl,
  cancellation, output limits, control sanitization, proxy/config isolation.
- Prove diagnostics cannot modify health or route state.
- Test every mode transition, persistence, failed apply/rollback, concurrent
  removal/disconnect, manual no-failover and balanced empty-pool rejection.
- Real pinned-core integration proves distribution over two controlled nodes,
  removal of a failed member, correct single/sticky routing and no DIRECT route.
- Add RPC/CLI/TUI regression coverage and actual PTY captures for diagnostics,
  mode selection and relevant size/theme variants. Reuse existing capture tools.
- Independent review is required for subprocess safety and routing lifecycle.
  Fresh full tests/race/vet/build precede delivery; no push or deployment.
