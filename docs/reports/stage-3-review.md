# Stage 3 Review — Storage, Parsers, Subscriptions, Config

Reviewed commit: `653194e` (`feat(stage3): SQLite storage, parsers, subscriptions and config`)
Review date: 2026-12-06
Review type: independent Stage 3 review; no implementation edits, no subagents.

## Method

- Read `TASK.md`, `docs/reports/stage-3.md`, the Stage 3 commit diff, and the
  Stage 3-owned packages: `internal/config`, `internal/storage`,
  `internal/storage/sqlite`, `internal/subscription`,
  `internal/subscription/parser`, `migrations/`, `configs/config.sample.yaml`.
- Inspected the existing `internal/node` model and `internal/core/mihomo`
  adapter because Stage 3's parser output must be consumable by the only real
  backend.
- Stage 3-owned files are unchanged between `653194e` and current HEAD
  (`15b9a5c`); the Mihomo adapter was later modified by Stage 2 fixes, but the
  handoff defects below reproduce at HEAD as well.
- Ran targeted, temporary overlay tests in `/tmp/opencode` against the working
  tree. No repository files were modified. I did not rerun the full Stage 3
  evidenced suite because the report already records it and the suspected
  defects are cross-package handoff/edge-case issues not covered by those tests.

## Verdict

**NOT APPROVED as an integrated Stage 3.** The SQLite, subscription-manager,
and configuration mechanics are generally well structured and the reported
Stage 3 package tests are meaningful. However, the parser→adapter contract is
not tested and is broken for common real-world nodes: the parser deliberately
preserves options that the Mihomo adapter then rejects wholesale, TUIC uses an
incompatible transport representation, and `Supports`/`Validate` can report a
node as usable while rendering still fails. Stage 3 therefore cannot claim that
parsed VLESS/XHTTP/REALITY, Hysteria2, TUIC, or typical Clash subscriptions are
usable by the product. The storage/config security gaps below are smaller but
still need fixes before production acceptance.

## Blockers (P0)

### P0-1. Parser and adapter disagree on preserved options; common nodes are marked incompatible

The parser puts connectivity/security options into `ProtocolOptions.Extra`:

- `internal/subscription/parser/uri.go:25-30` allows `udp`, `packetEncoding`,
  `spx`, `quicSecurity`, `key`, `seed`, and XHTTP direct keys.
- `internal/subscription/parser/uri.go:73-87` stores `udp`, `packetEncoding`,
  and XHTTP direct keys as extras.
- `internal/subscription/parser/uri.go:185-194` stores Hysteria2
  `pinSHA256`, packet-size, window, and cwnd options.
- `internal/subscription/parser/uri.go:415-421` stores TUIC options such as
  `disable-sni`, `reduce-rtt`, `fast-open`, etc.
- `internal/subscription/parser/clash.go:113` accepts common keys `udp`,
  `tfo`, `mptcp`, `ip-version`, `interface-name`, `routing-mark`,
  `dialer-proxy`; `clash.go:702-709` stores all of them as extras for every
  protocol.

The adapter then allows only a very small extras set:

- `internal/core/mihomo/nodes.go:425-472` (at `653194e`) permits only
  Hysteria2 `obfs-password`, Shadowsocks `udp`, and TUIC
  `congestion-controller`/`udp-relay-mode`; everything else is rejected with
  “refusing to drop it silently”.
- `planNode` invokes that check at `internal/core/mihomo/nodes.go:132-134`, so
  `Supports`/`Validate` reject the node before it can enter the pool.

Temporary overlay evidence:

```text
vless_xhttp_reality.txt node="Tokyo + Edge" supported=false
  reason="unsupported option \"spx\" for vless; refusing to drop it silently"
hysteria2.txt node="HY2 Node" supported=false
  reason="unsupported option \"pinSHA256\" for hysteria2; refusing to drop it silently"
clash.yaml node="VLESS XHTTP Reality" supported=false
  reason="unsupported option \"xhttp.x-padding-bytes\" for vless; refusing to drop it silently"
clash.yaml node="TUIC Node" supported=false
  reason="tuic only supports tcp transport, got \"quic\""
Clash VLESS with udp: true supported=false
  reason="unsupported option \"udp\" for vless; refusing to drop it silently"
```

Impact:

- Typical Clash/Mihomo subscriptions set `udp: true`/`udp: false`, `tfo`, or
  similar on every proxy. Those nodes are now rejected even though UDP is
  optional and the adapter already renders `udp: false`.
- Common VLESS URIs carry `udp=1` and/or `packetEncoding`; REALITY nodes often
  carry `spx`; XHTTP nodes commonly carry padding/session options; Hysteria2
  providers commonly pin certificates. The provided parser fixtures themselves
  produce nodes the adapter cannot use.
- This directly conflicts with TASK §4.4 (“Preserve … transport, path, host
  header, XHTTP mode, fingerprint, and protocol-specific options. Do not
  silently drop unsupported options … Mark nodes incompatible with actionable
  reasons.”) and §5 (“Parser support is not proof of working protocol
  support”). The adapter is not silently dropping, but the parser is
  advertising support that the product cannot consume.
- It also makes `docs/reports/stage-3.md` inaccurate where it says Hysteria2
  pinning options are preserved: the parser stores `pinSHA256`, but the only
  real adapter rejects it.

Required direction:

- Define one explicit parser→adapter contract. Either map an option to a typed
  field and render it, or reject it at parse time with a user-visible reason;
  do not accept it in the neutral model and reject it only in the adapter.
- Treat harmless optional flags (`udp`, `tfo`, `packetEncoding` on TCP-only
  nodes) as non-identity/feature flags, or map them explicitly, rather than
  rejecting the whole node.
- Add a cross-package test that parses every fixture (URI, base64, Clash),
  then asserts `core.Supports` is true and `buildProxy`/`Validate` succeeds for
  every node expected to be usable. Include `udp:true/false`, `spx`,
  `packetEncoding`, XHTTP extras, Hysteria2 pin, `alterId`, and TUIC options.

### P0-2. TUIC transport representation makes every parsed TUIC node incompatible

- URI parser: `internal/subscription/parser/uri.go:382-388` sets
  `Transport.Type = node.TransportQUIC`.
- Clash parser: `internal/subscription/parser/clash.go:252-255` does the same.
- Adapter: `internal/core/mihomo/nodes.go:302-309` (at `653194e`) requires
  `tcp` for `ProtocolTUIC`; any other transport is rejected.
- Capabilities still advertise TUIC as supported:
  `internal/core/mihomo/core.go:75-85` (TUIC included in the supported protocol
  map).

Overlay evidence:

```text
tuic://... supported=false reason="tuic only supports tcp transport, got \"quic\""
```

Impact: every TUIC node produced by Stage 3 is unusable, while the adapter
reports TUIC support. This is an advertised-but-broken protocol.

Fix: represent TUIC as TCP in the neutral model (Mihomo's TUIC proxy has no
`network` field), or accept QUIC explicitly in the adapter; update capability
reporting and add a parser→adapter TUIC test.

### P0-3. `Supports`/`Validate` can pass while rendering fails (Shadowsocks `udp=true`)

- `supportNode` only calls `planNode`: `internal/core/mihomo/nodes.go:36-45`
  (at `653194e`).
- The extras allowlist permits `udp` for Shadowsocks:
  `internal/core/mihomo/nodes.go:430-431`.
- `buildProxy` then returns an error for `udp=true`:
  `internal/core/mihomo/nodes.go:536-539`.
- `Validate` uses `supportNode`: `internal/core/mihomo/render.go:184-187`.
- `Start`/`Reload` call `renderRuntime` → `buildProxy`:
  `internal/core/mihomo/render.go:65-68`.

Overlay evidence:

```text
ss udp=true supported=true reason="" buildErr="UDP ASSOCIATE is not verified
  for this adapter; remove udp=true"
```

Impact: a runtime config can pass validation and then fail at start/reload.
`Supports` is not a reliable contract, which is exactly what the daemon and UI
will use to decide compatibility.

Fix: make `planNode` the single source of truth; either reject `udp=true` in
`validateProtocolExtras`/`supportNode`, or render `udp:false` with a warning.
Add a test asserting `Supports == true` implies `buildProxy` succeeds.

### P0-4. Parser silently drops transport-specific parameters

- `internal/subscription/parser/uri.go:25-30` allows `headerType`,
  `quicSecurity`, `key`, and `seed` for every VLESS URI.
- `applyTransport` applies them only for `quic`/`kcp`
  (`internal/subscription/parser/uri.go:671-691`) and only rejects a subset for
  other transports (`uri.go:698-714`).
- Overlay evidence: a VLESS URI with `type=ws&headerType=http&quicSecurity=...&key=secret`
  parsed successfully with `extra=map[]` and no error; the same happened for
  `type=tcp` with `quicSecurity/key/seed`.

Impact: a provider's connectivity/security intent is silently lost, directly
violating TASK §4.4 and the Stage 3 report's claim that unknown/security-
affecting keys are always explicit errors. This is separate from the adapter
allowlist problem: the parser itself drops them before the adapter ever sees
them.

Fix: make `applyTransport` a strict per-transport allowlist; reject keys that
are not valid for the selected transport. Add table-driven tests for
`quicSecurity`, `key`, `seed`, and `headerType` across tcp/ws/grpc/http/h2/
xhttp/quic/kcp.

### P0-5. Node-limit contract mismatch (config/parser 5000 vs adapter 128)

- Stage 3 defaults: `internal/config/config.go:134` and
  `internal/subscription/options.go:44-45` allow 5000 nodes;
  `configs/config.sample.yaml:33` documents `max_nodes: 5000`.
- Mihomo adapter default: `internal/core/mihomo/config.go:19,61-62` caps at
  128 nodes; `FactoryConfig` carries no `MaxNodes`
  (`internal/core/registry.go:11-16`), and `Factory.New` does not receive one.
- `validateRuntime` rejects any runtime above the adapter limit
  (`internal/core/mihomo/render.go:162-169`).

Impact: a valid subscription with 129+ nodes cannot be connected even though
Stage 3 configuration advertises 5000. This is not just a UI limit; it is a
hard core-start/reload failure. If Stage 5 wiring is expected to raise it,
there is no Stage 3 config field or factory parameter to do so.

Fix: add an explicit adapter/core node limit to configuration and wire it
through `FactoryConfig` (or align the defaults), and add an integration test
that builds a runtime with the configured maximum.

## High-priority findings (P1)

### P1-1. Hysteria2 `user:pass` loses the username

- Parser stores both username and password when userinfo has a password:
  `internal/subscription/parser/uri.go:119-126`.
- Adapter renders only `password`: `internal/core/mihomo/nodes.go:520-522`
  (at `653194e`); `buildProxy` never uses `Credential.Username`.
- Overlay evidence:

```text
hy2 user:pass credential={UUID: Username:user Password:pass Method:}
proxy.password=pass buildErr=<nil>
```

Impact: authentication fails for providers that use `user:pass` auth; the
node's canonical ID includes the username but the rendered config does not, so
identity and behavior diverge.

Fix: either reject `user:pass` with an actionable reason, or map it to the
backend's actual auth format; add a handoff test.

### P1-2. YAML decoder errors can echo credential/token scalars into `LastError`

- `internal/subscription/parser/clash.go:31-33` wraps the raw YAML decoder
  error.
- `internal/subscription/manager.go:342-351` only redacts messages containing
  `://`; it does not redact arbitrary YAML scalar values.
- Overlay evidence: `proxies: abc123` produced
  `cannot unmarshal !!str `abc123` into []interface {}`; the value is preserved
  in `LastError` and logged by the manager.

Impact: a malformed payload can put a token/credential scalar into stored
`last_error` and logs, violating TASK §14's no-secret-in-errors rule. The leak
is partial for long values (yaml truncates), full for short ones.

Fix: never wrap raw YAML type errors; return a generic “invalid Clash YAML at
line N” plus a sanitized reason. Add a test with secret-looking scalars in
wrong positions and assert the value is absent from `LastError` and logs.

### P1-3. `socks5.listen` accepts malformed bracket strings

- `internal/config/validate.go:24` uses `strings.Trim(listen, "[]")`, which
  removes any number of leading/trailing brackets.
- `internal/config/config.go:45-46` then passes the raw value to
  `net.JoinHostPort`.

Overlay evidence:

```text
listen="[127.0.0.1" Validate=<nil> Address="[127.0.0.1:1080"
listen="127.0.0.1]" Validate=<nil> Address="127.0.0.1]:1080"
listen="[[::1]]"   Validate=<nil> Address="[[[::1]]]:1080"
```

Impact: configuration validation accepts an invalid listener and only fails
later in core startup with a confusing address error.

Fix: reject brackets entirely (the config field should be a bare literal IP),
or parse exactly one matched pair with `netip.ParseAddr`; test malformed
brackets.

### P1-4. Private DB/WAL permissions are enforced only after migrations; parent chmod can hit unintended directories

- `internal/storage/sqlite/open.go:56-76` opens the database and runs
  migrations before `enforcePrivateFiles`.
- `internal/storage/sqlite/open.go:127-140` chmods DB/WAL/SHM only afterward.
- SQLite creates the DB/WAL with process umask (commonly `0644`) during
  migration; a crash or long migration leaves them readable. An existing
  `0644` DB is also readable until the post-migration chmod.
- `open.go:46-53` and `internal/config/load.go:116-122` unconditionally chmod
  `filepath.Dir(path)` to `0700`. A relative path (`state.db`, `config.yaml`)
  makes `Dir(".")`; this would chmod the process working directory. Passing a
  shared directory path would chmod that directory too.

Impact: brief or persistent exposure of credential-bearing DB/WAL files; a
public API call can unexpectedly change permissions on the current/shared
directory.

Fix: require an absolute DB/config path or reject `.`/empty parent; pre-create
the DB with `0600` and enforce modes before migrations; for WAL, create the DB
file with `0600` before opening so SQLite inherits the mode; add a test for
pre-existing `0644` DB and relative paths.

### P1-5. Subscription redirects can downgrade HTTPS to HTTP

- `internal/subscription/fetch.go:61-69` only counts redirects; it does not
  restrict scheme or host.
- `internal/subscription/fetch.go:125-155` then reads the final response.

Impact: an HTTPS subscription URL can be redirected to plain HTTP, silently
disabling TLS for the payload and potentially exposing URL query tokens in
redirect handling. TASK §14 requires TLS verification by default and preserved
security parameters.

Fix: reject redirects from HTTPS to HTTP (and ideally unexpected hosts), and
test the downgrade case.

### P1-6. Invalid configured fetch proxy silently falls back to direct

- `internal/subscription/fetch.go:50-59` ignores `url.Parse` errors for
  `ProxyURL` and leaves `base.Proxy` nil.
- `NewHTTPFetcher` has no error return, so a bad proxy URL can silently become
  a direct fetch even when `fetch_mode: proxy` was requested.

Impact: configuration says proxy fetching, behavior is direct fetching; this
can leak source requests outside the intended path.

Fix: make the fetcher constructor return an error on invalid proxy
configuration, or validate and fail closed in the manager; add a test.

### P1-7. Existing config files are not required to be private

- `internal/config/load.go:19-25` reads the config without checking mode.
- Overlay evidence: a pre-existing `0644` config remained `0644` after `Load`.

Impact: `subscriptions.proxy_url` credentials can be readable by other local
users even though `WriteFile` creates `0600` files. TASK §12 requires config
and secret files to be user-private.

Fix: stat and reject or warn on non-`0600` config (or chmod on load); test a
world-readable existing config.

### P1-8. Health storage cannot keep in-progress state independent of last known health

- `migrations/0002_health.sql:1-16` has one row per `(node_id, check_type)`
  with both `state` and `in_progress`.
- `internal/storage/sqlite/health.go:25-43` upserts all fields together, so a
  caller recording `InProgress=true` also overwrites `state`.

Impact: TASK §6 requires in-progress check status to be independent so it does
not overwrite the last known health state. Stage 4 may work around this in
memory, but the persistence contract cannot represent it and a restart loses
the distinction.

Fix: separate in-progress rows/keys from the last completed result, or store
`last_state` and `in_progress` as distinct columns with explicit update rules;
test a completed HEALTHY followed by an in-progress record and a restart.

### P1-9. Partial payloads commit and can silently shrink a source

- `internal/subscription/manager.go:298-318` accepts parser results with any
  non-zero number of valid nodes.
- `internal/subscription/manager.go:152` commits them through
  `ApplySubscriptionRefresh`.
- `ApplySubscriptionRefresh` replaces the source's associations
  (`internal/storage/sqlite/subscriptions.go:208-246`), so previously good
  entries that are now malformed are removed.

Impact: a provider emitting a transiently malformed line for half its nodes
causes a partial membership replacement; the pool shrinks and the last-known-
good nodes are lost. TASK §5 says to validate a complete update and retain last
known good on failed/invalid updates; “entirely invalid” is explicitly failed,
but partial behavior is not specified and is risky.

Fix: define a policy (e.g., reject the whole update when the invalid fraction
exceeds a threshold, or retain previous entries for rejected canonical IDs),
document it, and test partial malformed payloads. At minimum, expose rejected
counts prominently in refresh results.

### P1-10. `node.Redacted` retains transport path and header values

- `internal/node/model.go:248-254` clears credentials, extensions, and
  `ProtocolOptions.Extra`, but keeps `Transport.Path` and `Transport.Headers`.
- Parser can put tokens in XHTTP/WS paths and Authorization headers
  (`internal/subscription/parser/helpers.go:149-219`,
  `internal/subscription/parser/clash.go:875-903`).

Impact: the domain contract comment says the result is “safe for logs, CLI
output and default RPC responses”, which is false if a caller uses it. Current
Stage 5 conversion applies its own header/path sanitization, so this is a
latent cross-stage risk rather than a current Stage 3 leak.

Fix: redact sensitive header values and strip/replace path query data in
`Node.Redacted`, or remove the “safe for default RPC” claim and require the RPC
layer to own redaction explicitly. Add a test with an Authorization header and
a token-bearing path.

## Medium/low findings (P2)

- `internal/storage/sqlite/subscriptions.go:232-240` overwrites a non-manual
  node's display name on every refresh from whichever source refreshed last;
  `node_sources.display_name` is stored but never read. This causes name churn
  for shared nodes and makes UI names depend on refresh order. Consider
  deterministic source-priority naming or retaining the first name.
- `internal/storage/sqlite/subscriptions.go:385-387` detects unique violations
  by substring matching driver text; fragile across drivers/versions. Prefer a
  typed error/code check.
- `internal/storage/sqlite/state.go:81-96` `SetLastSelectedNode` accepts any
  non-empty ID without checking node existence or pool eligibility. A caller
  can persist an invalid selection; add validation or document that the
  daemon must validate.
- `internal/storage/sqlite/nodes.go:15-49` `ListNodes(includeDisabled=true)`
  does not expose whether a node is in the effective pool (node enabled vs
  source enabled). UI/CLI may show an “enabled” node that is not selectable.
- `internal/subscription/manager.go:366-379` `keyedLocker` never removes
  per-subscription locks; deleted subscriptions leave entries for the process
  lifetime. Bound/clean them.
- `migrations/embed.go:9-10` requires manually bumping `Latest` when adding a
  migration; forgetting it makes the binary refuse a database it just migrated
  (schema version > Latest). Derive `Latest` from the embedded file set or add
  a test comparing it to the highest file.
- Applied migrations have no checksum; editing an applied SQL file is not
  detected. Consider a checksum column or a test that hashes migration files.
- `internal/config/load.go:20` reads the entire file before enforcing
  `MaxConfigBytes`; a huge local config can consume memory before rejection.
  Stat/size-check first.
- `internal/config/validate.go:13-18` accepts any non-empty `core.type`;
  unknown backends are only rejected later by the registry. Validate against
  the registry or an explicit allowlist at the composition root.
- `internal/subscription/parser/uri.go:427` strips only lowercase `vmess://`;
  `VMESS://` is detected by the scheme switch but then fails base64 decoding.
  Make the prefix case-insensitive.
- `internal/subscription/parser/helpers.go:20-33` uses `url.ParseQuery`, which
  decodes `+` as space in query values. Providers that emit raw `+` in
  passwords/keys will have credentials silently altered. Document the required
  encoding or use a stricter parser for known fields.
- `internal/subscription/parser/clash.go:453-462` (and HTTP options) assigns
  `path`/`host` without control-character validation, unlike the URI parser.
  The adapter's `validateNodeTextFields` catches this before rendering, so it
  is defense-in-depth rather than a core injection; still, the parser should
  reject invalid transport text before storage.
- `internal/subscription/parser/parser.go:245-275` base64 detection is a
  heuristic; a Clash document with a UTF-8 BOM is not detected as Clash by
  `isClashDocument` (BOM precedes the first key) and may be misclassified.
  Strip the BOM before detection.
- `internal/subscription/parser/parser.go:286-301` `sanitizeReason` only
  redacts from the first `://`; it does not handle credential-looking scalars.
  Combine with P1-2.

## Compliance assessment

| Area | Status | Notes |
|---|---|---|
| SQLite migrations/versioning | Pass with caveats | Numbered embedded migrations, one transaction per file, newer-schema rejection, idempotent tests. `Latest` is manual (P2). |
| SQLite transactions/rollback | Pass | Refresh uses a single transaction, deletes/reinserts associations, orphan GC and selection invalidation atomically; rollback test exists. |
| SQLite deadlock fix | Pass | `ListNodes` closes rows before per-node source queries; `ApplySubscriptionRefresh` closes association rows before writes. |
| SQLite permissions | Partial (P1-4) | Directory/DB/WAL/SHM are private after open; enforcement happens after migrations and relative paths can chmod unintended directories. |
| Source membership / pool / manual nodes | Pass | Many-to-many `node_sources`, `manual` flag, effective-pool predicate, source/node enable flags, orphan GC, manual preservation. |
| Desired connectivity / last selection | Pass with caveat | `INSERT OR IGNORE` initializes auto-connect once; persisted disconnect wins; last selection clears when out of pool. Setter does not validate the ID (P2). |
| Health persistence | Partial (P1-8) | Latest row per `(node_id, check_type)` and nullable latency are correct; in-progress cannot coexist with last state. |
| Parser formats / limits / dedup | Partial (P0-1/P0-4) | URI/base64/Clash, IPv6, escaping, canonical IDs, resource limits, YAML depth/alias guards are good; transport-specific silent drops and parser/adapter option mismatch are blockers. |
| Parser→adapter handoff | Fail (P0-1, P0-2, P0-3) | No cross-package test; common nodes rejected; TUIC broken; `Supports`/`Validate` can disagree with render. |
| Fetch bounds / cancellation | Pass | Context, per-attempt timeout, bounded attempts/backoff, size limit, status retry policy, no environment proxy. |
| TLS / redirects | Partial (P1-5) | TLS verification is on by default; redirects can downgrade HTTPS to HTTP. |
| Refresh atomicity / last-known-good | Partial (P1-9) | Empty/entirely invalid retains last good; partial payloads commit and can shrink the source. |
| Redaction | Partial (P1-2, P1-10) | URL redaction is good; YAML decoder scalar leaks and `Node.Redacted` path/header retention need fixes. |
| Config / XDG / validation | Partial (P1-3, P1-7) | Strict YAML, defaults, XDG overrides, relative-XDG rejection, atomic private writes are good; malformed bracket listener accepted and existing config mode not enforced. |
| Stage 3 tests | Partial | Good unit coverage for storage/parser/subscription/config mechanics; missing parser→adapter handoff, common `udp` flags, TUIC, Hysteria2 username, redirect downgrade, YAML leak, and node-limit tests. |

## What is working well

- The storage boundary is neutral and does not import SQLite/daemon/core code.
- Migrations are versioned, embedded, transactional, and refuse newer schemas.
- Refresh is transactional and the test suite covers injected mid-transaction
  failure with rollback and last-known-good retention.
- Pool semantics correctly distinguish manual nodes, enabled nodes, and enabled
  sources; disabling a source removes its nodes from the pool without deleting
  manual nodes.
- Desired connectivity is initialized once and persisted explicit state wins.
- Last selected node is persisted and cleared when it leaves the effective
  pool; the deadlock found during Stage 3 was correctly fixed by closing rows
  before nested queries.
- Parser canonical IDs are deterministic: host/IP normalization, lowercased
  UUID/fingerprint, sorted headers, stable JSON map encoding, ALPN order
  preserved, and source/display metadata excluded.
- Parser resource limits are real, and yaml.v3's depth/alias protections reject
  deeply nested/self-referential YAML (verified: “exceeded max depth of 10000”
  and “anchor contains itself”).
- Subscription fetch bounds, retry policy, redacted subscription views, and
  sanitized transport errors are solid.
- Config uses strict YAML, explicit duration units, loopback-only SOCKS,
  XDG resolution, atomic `0600` writes, and redacted YAML.

## Required before acceptance

1. Add a parser→adapter contract test for every parser fixture and every
   supported protocol/transport; assert `Supports`, `Validate`, and rendering
   agree. This is the single highest-value fix.
2. Resolve the option model: map or explicitly reject at parse time; stop
   putting harmless/unsupported flags in identity; fix TUIC transport and
   Hysteria2 username handling; make `Supports` imply renderability.
3. Fix the security/quality gaps: redirect downgrade, invalid proxy fail-open,
   DB/WAL permission ordering, relative-path chmod, config file mode, YAML
   scalar redaction, malformed bracket listener.
4. Define and test the partial-refresh policy and wire the configured node
   limit to the adapter.
5. Separate in-progress health state from the last completed state in storage.

## Residual unknowns

- Remote VLESS XHTTP/Hysteria2 interoperability remains unverified by Stage 3;
  this review does not claim it.
- The adapter was changed after `653194e` by Stage 2 remediation. The specific
  handoff defects above reproduce against current HEAD, but adapter line
  numbers in this report refer to `653194e`; re-check after any further adapter
  changes.
- I did not run the full repository suite or the reported race suite; the
  targeted overlay tests above are the evidence for the findings.
