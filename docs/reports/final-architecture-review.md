# Final Whole-Project Architecture Review — Kurcl

Date: 2026-12-06
Reviewer: independent final architecture/security audit (no implementation edits)
Snapshot: committed HEAD `d2f0e8a` (`chore(stage7): ignore kurctctl artifact and update ledger client path`).
The live worktree was mid-edit for the assigned Stage 4 fixes (`internal/daemon`
uncommitted changes) and did not compile at audit time (`internal/daemon/ops.go`
had an unused `errors` import). All source assertions and repros below use an
isolated `git archive HEAD` copy; the uncommitted daemon WIP was not evaluated
and is not counted against this review.

Method: read `TASK.md`, `docs/implementation-progress.md`, `README.md`, the latest
stage reports/reviews, and the whole committed tree; exercised targeted repros
only for suspected cross-layer defects; ran no broad duplicate gates because an
independent verification worker is already running them. No repository files
were modified except this report.

## Verdict

- **Spec compliance: CONDITIONAL FAIL.** The mandatory architecture and the
  backend-neutral composition are real and enforced. One release-blocking
  security defect remains in the CLI (untrusted subscription display fields are
  rendered raw to the terminal), and two cross-layer lifecycle defects remain
  (`core restart --no-restore` is not honored; startup/crash-restart relies on a
  cached Mihomo selection being rejected before the listener can serve traffic).
  The assigned Stage 4 residuals (R-1/R-2/R-3, finite log sequence) are still
  pending in the committed tree and are not re-counted here.
- **Architecture: PASS.** Adapter-only composition, domain neutrality, fake
  interchangeability and import boundaries are correct and test-enforced.
- **Code quality: PASS with defects.** The implementation is unusually coherent:
  typed contracts, bounded resources, explicit fail-closed semantics, strong
  redaction and meaningful tests. The remaining defects are narrow but
  release-relevant; none require redesign.
- **Final acceptance: NOT YET.** Accept after the Blocking/Important items below
  are fixed, the daemon R-1/R-2/R-3 + log-sequence fixes are committed, and the
  exact gates are rerun on that new commit. `kurctctl` is the correct executable
  name per the user correction and current `TASK.md`; this is not a deviation.

## Compliance matrix

| Area | Result | Evidence |
|---|---|---|
| Adapter only in composition; domain neutral | **PASS** | Only `cmd/kurcld/main.go` imports `internal/core/mihomo`; `internal/app` imports SQLite but no adapter; `internal/archtest` and `internal/boundarytest` enforce the boundary. `internal/daemon`, `selector`, `healthcheck`, `subscription`, `rpc`, `cli`, `tui` import no concrete backend. |
| Fake backend interchangeable through the real daemon/RPC | **PASS** | `tests/integration/composition_test.go` registers the neutral fake through the real `core.Registry`, `app.Runtime`, gRPC server and shared client; no Mihomo code in the path. |
| Autoconnect, merge without preemption, sticky selection, persisted disconnect | **PASS** | Composition test plus daemon `autoconnect_test.go`/`recovery_test.go`; membership changes keep a still-eligible active node and only replace it after invalidation. |
| Failover, dual-target fallback, global primary outage, freshness/generation | **PASS** | `healthcheck.Checker` runs primary then same-node fallback; `DEGRADED` stays eligible; selector ranks only fresh comparable ping and uses generation/`activeSince` guards. |
| Serialized commands, cancellation, crash/restart reconciliation | **PASS with the restart exception below** | Single control loop (`internal/daemon/service.go`), durable `submit`, revision-guarded rounds, lifecycle retry. Core restart has the defect in I-1. |
| Fail-closed production routing / no DIRECT | **PASS** | `renderRuntime` uses one `select` group with `REJECT` first and `default-selected`, `MATCH,KURCL`, no `DIRECT`; readiness and reload confirm `REJECT`; `Reject` stops the core if rejection cannot be verified. Startup cache race is I-2. |
| Three logical health checks | **PASS** | Exactly `vpn_connect`, `fallback_connect`, `ping`; fallback-only success is `DEGRADED` and does not fail over; ping is proxied HTTPS median with cold semantics. |
| Untrusted input, credentials, redaction | **FAIL (CLI terminal rendering)** | Parser/adapter/RPC/storage redaction is strong, but CLI human output is unsanitized (B-1). TUI sanitizes correctly. |
| Bounded CPU/probes/logs/queues/fetch/sockets/shutdown | **PASS** | Scheduler queue/concurrency bounds, probe deadlines, bounded event/log hubs, bounded fetch size/attempts/concurrency, one probe listener per node (hard cap 512), supervisor process-group stop, app stop budget 13s below unit `TimeoutStopSec=15s`. |
| CLI + TUI concurrent, no independent core | **PASS** | Both use `pkg/client` over the Unix socket; TUI quit cancels only its own RPC context; no CLI/TUI code starts a proxy or opens the DB. |
| Deployment/rootless/install name | **PASS (design), runtime fresh-home test opt-in** | Unit has no `ProtectHome=read-only`, uses `ProtectSystem=full`, `KillMode=control-group`, `UMask=0077`; `make install` installs `kurcld`/`kurctctl` and generates the matching `ExecStart`. The `systemd-run --user` fresh-home regression is opt-in and was not run here. |
| Config reload truthfulness | **PASS** | `internal/app/config.go` validates the backend against the registry, never writes an unapplied candidate, always reports `Applied=false` for live-policy changes with restart-required warnings; README matches. |
| Docs truthful | **PASS** | Reload/deployment docs are truthful; the Stage 6 ledger row and README rename note were corrected by the Stage 7 parent in `3556012` (M-2). |

## Findings (prioritized)

### B-1 (Blocking, security) — CLI renders untrusted subscription display fields without terminal sanitization

**Where**

- `internal/subscription/parser/uri.go:170` — URI node name comes from the
  decoded fragment with no control-character check.
- `internal/subscription/parser/clash.go:100,309` — Clash `name` is copied into
  `node.New`; `server`/`servername` likewise pass through.
- `internal/node/model.go:163-180` — `Node.Validate`/`ValidateConnection` do not
  validate the display `Name` or reject control characters in `Server`/SNI.
- `internal/rpc/convert.go:312` — `nodeSummaryToProto` copies `n.Name` verbatim
  (and `:308-330` copies server/SNI fields).
- `internal/cli/nodes.go:60,274,278,290` and `internal/cli/output.go:141` —
  human output prints `GetName()`, `GetServer()`, `GetServerName()` raw.
- `internal/cli/subscription.go:52` — subscription `LastError` is printed raw.
- Contrast: the TUI sanitizes at render (`internal/tui/update.go:1667`,
  `internal/tui/views.go:312`, `internal/tui/sanitize.go`), and `--json` is safe
  because protobuf JSON escapes controls.

**Reproduction (isolated overlay test, no repo edits)**

A URI fragment `#evil%1b%5b31mRED%1b%5b0m` parses successfully and yields:

```text
name="evil\x1b[31mRED\x1b[0m" containsESC=true
```

A Clash entry with `name: "evil\e[31mRED\e[0m"`, `server: "evil\e[31m.example"`
and `servername: "sni\e[0m.example"` also parses; all three fields retain ESC.
`kurctctl nodes list`, `nodes show` and `status` then write those bytes to the
terminal; a malicious subscription provider can therefore inject CSI/OSC
sequences (title/clipboard manipulation, output spoofing) after the user adds
that source.

**Impact:** violates TASK §14 (“Treat imported content as untrusted”) and the
security claim that imported content cannot affect terminal state. TUI is safe;
CLI is the gap. This is release-blocking for a client that consumes third-party
subscriptions.

**Fix direction:** sanitize every human-readable CLI string (strip C0/C1, ESC,
DEL and bidi/format controls; keep printable Unicode), ideally with the same
policy as `internal/tui/sanitize.go`, or reject control characters in
`node.Name`/server/SNI at the parser boundary. Add a regression test with an ESC
in a URI fragment and in a Clash `name`/`server`/`servername`.

### I-1 (Important) — `core restart --no-restore` is not honored; deliberate stop is reported as `CORE_ERROR`

**Where**

- `internal/daemon/ops.go:146-180` — `RestartCore` stops the core, then either
  starts a round (`restore`) or sets `StateIdle`; it never clears the health
  scheduler’s active node and never marks the stop as deliberate.
- `internal/daemon/reconcile.go:552-558` — `handleCoreLifecycle` treats every
  `LifecycleStopped` while not closing as an unexpected error:
  `CORE_ERROR`, `bumpRetry`.
- The retry loop (`internal/daemon/service.go`) then reconnects because desired
  connectivity is still `connected`.

**Reproduction (isolated HEAD archive)**

```text
immediately after RestartCore(false): state=CORE_ERROR core=stopped
after advance 1: state=CONNECTED core=ready
...
CONFIRMED: --no-restore does not leave the daemon IDLE with a stopped core
```

With `restore=true` the command also returns/observes `CORE_ERROR` immediately
and recovers only through the retry timer. With persisted `disconnected`,
`RestartCore(false)` still reports `CORE_ERROR` instead of `IDLE`.

**Impact:** the documented CLI flag (“leave the core stopped and desired
connectivity unchanged”, `internal/cli/core.go`) is false; the daemon treats its
own successful stop as a crash. No traffic leak, but a required command has
incorrect semantics and status truthfulness.

**Fix direction:** mark an expected stop/restart (generation or `stopping`
flag), ignore/consume the corresponding `LifecycleStopped`, clear the scheduler
active node (`sched.Update(Update{})`), and suppress retry while the core is
intentionally stopped. Add tests for `restore=false` with connected and
disconnected desired state, and for default restart reaching `CONNECTED` without
a transient `CORE_ERROR`.

### I-2 (Important, defense-in-depth) — Startup/crash-restart can expose a cached Mihomo selection before `REJECT` is confirmed

**Where**

- `internal/core/mihomo/render.go:125` — `profile.store-selected: true`.
- `internal/core/mihomo/lifecycle.go:641-663` — readiness calls
  `confirmReject` only after the controller API answers; the SOCKS listener is
  created by Mihomo from the same config and may already be live.
- `internal/core/mihomo/lifecycle.go:30-170` — `Start` and supervisor restart
  readiness use that same path; `handleRestartReady` rejects after readiness.

**Reproduction (real Mihomo, local, opt-in cache check)**

Using `/usr/bin/mihomo` (`v1.19.3`; the pinned `v1.19.34` is not installed in
this environment), with `profile.store-selected: true` and a `select` group:

```text
before select: now=REJECT
after select:  now=k_test
restart first /proxies/KURCL response: now=k_test
log order: RESTful API listening ... SOCKS proxy listening ... (16 ms later)
```

Mihomo restores the cached selection on process start. Kurcl’s only protection
is `confirmReject` in readiness. If that reject loses the race with listener
creation, or fails and retries, application traffic can briefly use the cached
node before the daemon’s fresh selection. The stage-2 report’s claim that a
cached selection “cannot silently resume” is therefore not fully proven; this
audit did not demonstrate an actual leaked request, so it is classified
Important rather than Blocking.

**Impact:** weakens the strict startup fail-closed requirement and the “do not
blindly restore a stale node on daemon restart” rule. The node is normally still
an eligible proxy (removed/disabled nodes are absent from the rendered config
and fall back to `REJECT`), so this is a transient unintended-node window, not a
DIRECT leak.

**Fix direction:** set `store-selected: false` (the adapter already explicitly
restores `prevSelected` after reload at `lifecycle.go:420-450`, and
`default-selected: REJECT` then covers startup), or start with a REJECT-only
config and reload the node set after readiness. Add a pinned-version restart
race test that attempts a SOCKS request before readiness completes.

### M-1 (Minor) — TUI log stream cannot recover once its cursor falls out of the replay window

**Status: FIXED in `e5a5bdc`** (Stage 6 owner). See the post-audit addendum below.

**Where**

- `internal/tui/update.go:1387-1414` — any log-stream error schedules a reconnect
  with the same `lastLogSeq`.
- `internal/tui/update.go:1515-1526` — reconnect calls `watchLogsCmd(...,
  lastLogSeq)`.
- `internal/daemon/test.go:279` — `SubscribeLimit(after.Sequence, 0)`.
- `internal/events/hub.go:167-170` — a cursor older than the retained window
  returns `ErrResyncRequired`.
- `internal/rpc/errors.go:134-172` — `ErrResyncRequired` is not classified and
  becomes `codes.Internal`; the TUI treats it as a generic stream error.

**Impact:** if the daemon logs more than the 1024-entry log window while the TUI
log stream is disconnected, every reconnect fails with the same stale cursor and
the Logs view never resumes until a new snapshot generation (daemon restart) or
TUI restart. The event stream already handles resync correctly; the log stream
does not.

**Fix direction:** on `ErrResyncRequired` (or any log stream error), reset
`lastLogSeq`/request a fresh snapshot and restart the log stream from the new
generation, or expose a typed resync status. Add a TUI test with a fake stream
that returns resync once and then succeeds.

### M-2 (Minor, docs) — Stale Stage 6 ledger row and README rename note

**Status: README/ledger corrected by the Stage 7 parent in `3556012`.** No
Stage 6 edit was made to those parent-owned files.

- `docs/implementation-progress.md:12` still says Stage 6 is “IN PROGRESS
  (concurrent owner)” with WIP wording, although `internal/tui` is committed and
  has a re-review (`03c9872`, `docs/reports/stage-6-rereview.md`).
- `README.md:21` says “Earlier TASK wording used the working name `curclctl`”;
  the current `TASK.md` already specifies `kurctctl`. The rename is correct and
  needs no alias; the historical sentence is now misleading.
- The Stage 7 review (`docs/reports/stage-7-review.md`) records FAIL at
  `a410c0e`; remediation is in `7ce5f5c`, but there is no final Stage 7
  acceptance document. Final acceptance remains pending the new commit.

## Known/assigned findings — not re-counted

The following are already reported and being fixed by the daemon owner; they are
not duplicated as new cross-layer findings:

- **R-3 (P1):** `Disconnect` skips `Invalidate` when `core.Status` errors and
  reports `IDLE` (`internal/daemon/ops.go:66-79` at HEAD).
- **R-1 (P2):** reload failure leaves `Status.Selection` naming the removed
  node.
- **R-2 (P2):** `Status.Selection` is stale during a reconnect/round start.
- **Finite log replay loses `Sequence`.**

The live worktree diff addresses these (and adds `CoreReloadTimeout`), but it was
mid-edit and did not compile at audit time. Final acceptance must use the new
committed tree and rerun the exact gates.

## Verified passes (source-level)

- **Architecture/boundaries:** `internal/archtest/imports_test.go` and
  `internal/boundarytest/imports_test.go`; only `cmd/kurcld` imports the concrete
  adapter, `internal/app` imports SQLite, and the fake is test-only. The daemon,
  selector, health, storage, subscription, RPC, CLI and TUI remain neutral.
- **Autoconnect/sticky/persist:** `tests/integration/composition_test.go`,
  `internal/daemon/autoconnect_test.go`, `recovery_test.go`,
  `concurrency_test.go`; first usable source connects, a second source merges
  without preempting, explicit disconnect persists, and concurrent commands
  linearize.
- **Health/selector:** three checks; fallback-only success is `DEGRADED` and does
  not fail over; two dual-target failures fail over; standby speed never
  preempts; missing/stale ping ranks after fresh comparable ping; cooldowns are
  bounded; results are generation/`activeSince` guarded.
- **Fail-closed/no DIRECT:** `internal/core/mihomo/render.go` group/rules;
  `Reject` confirms the REJECT proxy and stops the core on failure;
  `Probe` uses node-bound private listeners or the confirmed production path and
  never changes production selection.
- **Redaction/security (non-CLI):** `internal/node/redact.go` clears credentials
  and credential-like headers/options; RPC omits credentials and scrubs URLs and
  `key=value` secrets; subscription URLs are stored private and displayed
  host-only; runtime/DB/WAL files are `0600` in `0700` directories; the daemon
  socket uses a private parent, `0600`, a lock and `SameFile` cleanup.
- **Bounded resources/shutdown:** event/log hubs, per-subscriber queues, probe
  concurrency/deadlines, fetch size/attempt/concurrency, one probe listener per
  node (cap 512), supervisor process-group termination, and a 13s app stop
  budget below the unit’s 15s `TimeoutStopSec`.
- **CLI/TUI:** shared typed client, no independent core; TUI genuinely uses
  Bubbles `table`, `viewport`, `textinput`, `spinner`, `progress`, `help`, `key`
  and Lip Gloss; quitting the TUI only cancels its RPC context.
- **Deployment/config:** rootless unit with `ProtectSystem=full`, no
  `ProtectHome=read-only`; `make install` installs `kurcld` and `kurctctl` with a
  matching generated `ExecStart`; `config reload` validates the backend, never
  writes an unapplied candidate, and reports `applied=false` with restart
  reasons; README matches these semantics.

## Protocol verification status (must not be overstated)

- **Verified locally:** Shadowsocks (`aes-256-gcm` AEAD) against a real pinned
  Mihomo binary, including production routing, exact status, standby isolation,
  no direct leak, listener-changing reload and restart after reload (Stage 2
  final review; `internal/core/mihomo/integration_ss_test.go`, opt-in
  `MIHOMO_BINARY`). Local parser/render/`mihomo -t` schema coverage exists for
  VLESS/VMess/Trojan/TUIC/Hysteria2/XHTTP.
- **Not verified remotely:** VLESS XHTTP, VLESS REALITY/Vision, Hysteria2,
  VMess, Trojan and TUIC against real endpoints. Parser support, local
  integration and `mihomo -t` are not proof of remote interoperability.
- The environment’s `/usr/bin/mihomo` is `v1.19.3`, not the pinned `v1.19.34`;
  this audit did not re-run the pinned integration suite. The I-2 cache behavior
  should be rechecked with the pinned binary.

## Remaining requirements / precise limitations

1. Fix B-1, I-1 and I-2; commit the daemon R-1/R-2/R-3 + log-sequence fixes;
   then rerun `go build ./cmd/kurcld ./cmd/kurctctl`, `go test ./...`,
   `go vet ./...`, `go test -race ./...` on that commit. M-1 is fixed in
   `e5a5bdc` (see addendum).
2. Run the opt-in fresh-home `systemd-run --user` deployment test and, if
   available, the pinned `v1.19.34` integration/restart-race test.
3. Documented/accepted MVP limitations remain: `config reload` is
   validate-and-restart-required (no hot apply); UDP ASSOCIATE is not
   advertised; one probe listener per node caps the default pool at 128 (hard
   cap 512); reload may disrupt sessions and rollback is best-effort; remote
   protocol interoperability is unverified.
4. M-2 documentation corrections landed in `3556012` (parent-owned README/ledger).

## Acceptance

**Conditional.** Kurcl is **not accepted as-is**. Accept after:

- B-1 is fixed (CLI output sanitization or parser-level control rejection) with a
  regression test;
- I-1 is fixed (`--no-restore` leaves the daemon `IDLE` with the core stopped;
  default restart does not transiently report `CORE_ERROR`) with tests;
- I-2 is addressed (`store-selected: false` or two-phase fail-closed start) and
  verified against pinned Mihomo;
- the assigned Stage 4 R-1/R-2/R-3 and finite-log-sequence fixes are committed;
- the exact gates above pass on the new commit and the fresh-home/rootless unit
  check is run.

The architecture itself does not need redesign: the adapter boundary, neutral
domain, fake interchangeability and import enforcement meet the mandatory
constraints. The remaining work is narrow, testable remediation plus final
gate evidence.


---

## Post-audit addendum — M-1 closure (Stage 6 owner)

Date: 2026-12-06
Commit: `e5a5bdc` (`fix(stage6): recover log stream from resync cursor`)
Scope: `internal/tui` only. No daemon, RPC, CLI, storage, app or config edits.

### What was wrong

The TUI reconnected a failed log stream with the same `lastLogSeq`. Once that
cursor fell outside the daemon's retained replay window (1024 entries), every
reconnect returned `events.ErrResyncRequired` and the Logs view never resumed
until a daemon restart or TUI restart. The event stream already handled resync;
the log stream did not.

### Typed API finding

`pkg/client` has **no exported `ErrResyncRequired`** sentinel. The daemon's
`events.ErrResyncRequired` reaches the client as a `client.RPCError` / gRPC
status (`codes.Internal`, message containing `resync`). The TUI therefore
detects the resync condition through the typed error/status message
(`isLogResyncError`) and documents that Stage 7 should export a proper sentinel;
the TUI will prefer it when available. No daemon import was added.

### Fix behavior

- On a log resync error with a non-zero cursor: reset `lastLogSeq` to `0`,
  append exactly one bounded `source=tui` WARN marker, keep the error visible in
  the Logs header, and resubscribe once to the real stream from the retained
  window.
- Replayed entries are deduped by sequence; the bounded 2000-entry buffer,
  pause/follow state and event cursor (`lastEventSeq`) are untouched.
- Reconnects remain exponentially bounded. A resync at cursor `0` is not a
  stale-cursor problem: after three attempts the TUI stops retrying and shows
  `logs unavailable until the next snapshot refresh`, instead of looping.
- `codes.Unimplemented` still permanently marks logs unsupported.
- A successful resubscribe clears the resync counter and resumes the real
  stream.

### Regression tests (observed RED before the fix)

- `TestReviewLogResyncResetsCursorAndResubscribes` — fake client records the
  first subscribe at the stale cursor (resync), then verifies the next subscribe
  is `0`, installs the real stream and accepts a new entry with sequence 1.
- `TestReviewLogResyncDoesNotLoopOnReplayDuplicates` — replay from 0 does not
  duplicate already-buffered entries.
- `TestReviewLogResyncStopsOnCancel` — a canceled TUI issues no resubscribe.
- `TestReviewIsLogResyncErrorTyped` — typed `client.RPCError`, gRPC status and
  unrelated errors.
- `TestReviewPersistentLogResyncStopsRetrying` — persistent resync at cursor 0
  stops with a visible reason.
- `TestReviewLogsPreserveNewlineAndTab`, `TestReviewLogsViewShowsBufferedLogsOnSwitch`
  continue to pass; event cursor and pause/follow assertions are part of the
  first test.

### Scoped verification

```sh
gofmt -l internal/tui                         # clean
go vet ./internal/tui                         # pass
go test ./internal/tui -count=1 -timeout 120s # ok, 82 tests
go test -race ./internal/tui -count=1 -timeout 180s  # ok
```

### README / ledger

`README.md` and `docs/implementation-progress.md` were corrected by the Stage 7
parent in `3556012`: README uses `kurctctl` with no alias and documents delta
traffic; the ledger Stage 6 row is `IMPLEMENTED (review approved)` and still
correctly notes that whole-project acceptance depends on the final audit's
remaining B-1/I-1/I-2 items. Both files are parent-owned; no README or ledger
edit was made by this Stage 6 closure.

---

## Scoped closure re-review — final audit findings (post-fix)

Date: 2026-12-06
Snapshot: committed HEAD `4d7a463` (`fix(stage4): honor RestartCore --no-restore
and managed stops (I-1)`). Worktree clean except untracked review artifacts.
Scope: independent verification of the fixes for this report's findings
(B-1, I-1, I-2, M-1, M-2) and the assigned daemon residuals (R-1..R-5). No
implementation edits and no subagents. This section supersedes the earlier
"Acceptance" status; the earlier text is kept as the historical audit record.

Method: read each fix commit and diff, read the changed files at HEAD, ran the
scoped package tests/race/vet, and ran targeted repros through temporary
`-overlay` test files (no repository test files were added or modified). Broad
global gates are intentionally left to the independent verification worker that
is running them next.

### Closure status

| Finding | Fix commit | Independent verdict | Evidence / residual |
|---|---|---|---|
| **B-1** CLI terminal injection | `a613250` | **FIXED** | `internal/cli/sanitize.go` applies the TUI-equivalent policy at every human sink; `--json` is untouched. Scoped tests pass for 15 payloads across 7 commands plus an error path, and the JSON test proves valid, ESC-free, unmutated values. A scan of `internal/cli` found no remaining raw untrusted `Fprint*` sink. |
| **I-2** startup cached selection | `9d56a78` | **FIXED in code; pinned evidence opt-in** | `render.go:130` sets `profile.store-selected: false`; `lifecycle.go:68-75` removes a stale `cache.db` before spawn; `TestRenderDisablesPersistentCoreSelection` passes. Independent real-core check with the local `v1.19.3` binary: a legacy `cache.db` written by a `store-selected: true` run is ignored and the group's first response is `now=REJECT`. The commit's pinned `v1.19.34` tests skip here (`MIHOMO_BINARY` unset), so the pinned run is not independently reproduced; the local evidence and source gating are consistent. |
| **M-1** TUI log resync | `e5a5bdc`, `e567495` | **FIXED (M-1b closed)** | Cursor reset, one bounded marker, bounded retries and a persistent-resync stop are implemented (`e5a5bdc`). M-1b replay duplication is closed in `e567495`: a bounded generation-scoped seen set (`maxLogEntries + 64`, FIFO-pruned) suppresses already-buffered sequences while advancing `lastLogSeq` to consume the backlog; a new `snapshot_id` clears the set; sequence-0 markers are untracked. Tests: `TestFinalAuditLogResyncReplayNotDuplicated` (pre-buffered 10 replayed after reset stays single, 11 accepted), `TestFinalAuditLogSeenResetsOnNewGeneration` (new generation 10 accepted), `TestFinalAuditLogSeenBounded`, `TestFinalAuditLogGapMarkersSeqZeroDoNotCollide`, `TestFinalAuditLogRecoveryPreservesStateAndResetsOnSnapshot`, plus the five `e5a5bdc` resync tests. |
| **M-2** stale docs | `3556012`, `1423698` | **FIXED** | README names `kurctctl`/`kurcld` without the outdated rename note; Stage 6 ledger row is `IMPLEMENTED (review approved)`; Stage 7 report no longer claims final gates. |
| **R-3** disconnect fail-closed | `4209a73`, `802832b` | **FIXED (R-3b closed)** | The reported path is fixed in `4209a73`: a `core.Status` error now attempts `Invalidate`, and an unverifiable reject stops the core and keeps `CORE_ERROR`. The R-3b fail-open edge (treating `StateError` as proof nothing routes) is fixed in `802832b`: `definitelyStopped` now requires `core.StateStopped`; `Starting`/`Error`/`Stopping` attempt `Invalidate`/reject. `internal/daemon/disconnect_states_test.go` covers the states; `go test ./internal/daemon` passes at `802832b`. Verified by the daemon owner, not re-audited here beyond that scoped run. |
| **R-1** stale selection after reload failure | `4209a73` | **FIXED** | `TestReloadFailureClearsStatusSelection` passes; selection and `NodeView.Active` clear. |
| **R-2** stale selection during reconnect | `4209a73` | **FIXED** | `TestReconnectStartClearsStatusSelection` passes; status matches `sel.Active()`/`core.Selected()`. |
| **R-4** finite log sequence | `4209a73` | **FIXED** | `TestFiniteLogReplayPreservesSequence` passes with non-zero monotonic sequences. |
| **R-5** unbounded reload | `4209a73` | **FIXED** | `CoreReloadTimeout` (default 30s) bounds membership reload; `TestUnresponsiveReloadIsBounded` passes. Additive config field; composition uses the default. |
| **I-1** `restart --no-restore` | `4d7a463` | **FIXED** | Independent repro: after `RestartCore(false)` the daemon reports `IDLE`, core `stopped`, `desired=connected`, `selection=nil`; it stays `IDLE`/stopped across 10 retry advances and a membership change; explicit `Connect` restores `CONNECTED`. Committed tests cover restore, no-restore, disconnected desired, unexpected stop (`CORE_ERROR`) and crash recovery. Docs (`daemon-contract.md`, `stage-4.md`) match: desired is unchanged, suppression is in-memory, a daemon restart re-honors persisted desired. |

### I-1 lifecycle observation (non-blocking)

The managed-stop credit (`managed.go`, `reconcile.go:584`) is exercised only by
the test fake: the Mihomo adapter emits no `LifecycleStopped` (only
`LifecycleExited`/`Error`/`Degraded`), so in production the credit accumulates
and is never consumed. Production I-1 correctness therefore comes from the
absence of that event plus `restartSuppressed`; the credit mechanism is harmless
but not load-bearing for the real backend. A no-op `core.Stop()` (already
stopped) also leaves a credit behind, which could mask a later unexpected
`LifecycleStopped` in a backend that emits one. Neither affects the current
Mihomo adapter; noted for future adapters.

### Exact scoped verification run here

```text
$ go build ./...                                             exit 0
$ go vet ./internal/daemon ./internal/cli ./internal/tui ./internal/core/mihomo  exit 0
$ go test -count=1 ./internal/daemon ./internal/cli ./internal/tui
ok  internal/daemon 2.180s / internal/cli 0.042s / internal/tui 3.967s
$ go test -race -count=1 ./internal/daemon ./internal/cli ./internal/tui
ok  internal/daemon 3.171s / internal/cli 1.049s / internal/tui 11.877s
$ go test -count=1 ./tests/integration ./internal/app ./internal/rpc ./pkg/client
ok  all four packages
$ go test -count=1 ./internal/core/mihomo
ok  internal/core/mihomo 2.132s
    (TestStartupIgnoresLegacyCachedSelection and the negative control SKIP:
     MIHOMO_BINARY is not set in this environment)
```

Targeted verbose runs: all new daemon restart/rereview tests pass; all five TUI
resync tests pass; the CLI injection/JSON tests pass. Independent repros:
`RestartCore(false)` hold (IDLE/stopped/no implicit restart), `StateError`
disconnect fail-open (R-3b), replay duplicate after log resync (M-1b), and the
local `v1.19.3` `store-selected: false` REJECT check.

### M-1b fix verification (`e567495`)

Scope: `internal/tui` only (`format.go`, `model.go`, `update.go`, new
`final_audit_test.go`). No daemon/RPC/CLI/storage/app edits and no subagents.

What changed: replay dedupe no longer relies on the reset cursor. `appendLog`
records each non-zero sequence in a bounded per-generation seen set
(`maxLogEntries + 64`, FIFO-pruned). A replayed buffered sequence advances
`lastLogSeq` to consume the backlog but is not appended; a genuinely new
sequence is accepted. A new daemon `snapshot_id` clears the set, and locally
generated gap markers use sequence `0` and are never tracked.

Observed RED before the fix (pre-buffered seq 10 duplicated after reset+replay),
then GREEN:

```text
$ go test ./internal/tui -run TestFinalAudit -count=1 -v
--- PASS: TestFinalAuditLogResyncReplayNotDuplicated
--- PASS: TestFinalAuditLogSeenResetsOnNewGeneration
--- PASS: TestFinalAuditLogSeenBounded
--- PASS: TestFinalAuditLogGapMarkersSeqZeroDoNotCollide
--- PASS: TestFinalAuditLogRecoveryPreservesStateAndResetsOnSnapshot
$ go test ./internal/tui -count=1 -timeout 120s          # ok, 87 tests
$ go test -race ./internal/tui -count=1 -timeout 180s    # ok
$ go vet ./internal/tui                                  # pass
$ gofmt -l internal/tui                                  # clean
$ go build ./...                                         # exit 0
```

Global gates were rerun on the final tree (`e567495`) with a short TMPDIR:

```text
$ TMPDIR=/tmp/kr go test ./... -count=1 -timeout 120s        # all packages ok
$ TMPDIR=/tmp/kr go test -race ./... -count=1 -timeout 120s  # all packages ok
$ TMPDIR=/tmp/kr go vet ./...                                # exit 0
$ TMPDIR=/tmp/kr go build ./cmd/kurcld ./cmd/kurctctl        # ok
```

A long `TMPDIR` (e.g. under `~/.cache/...`) exceeds the 108-byte Unix socket
path limit and makes `internal/rpc` socket tests fail with `bind: invalid
argument`; that is environmental, not a code defect. With a short TMPDIR every
package passes, including `internal/rpc`, `internal/daemon` and
`tests/integration`.

### Remaining items and verdict

- **R-3b: FIXED in `802832b`** (daemon owner). `Disconnect` now treats only
  `core.StateStopped` as definitively stopped and attempts `Invalidate`/reject
  for `Starting`/`Error`/`Stopping`; `internal/daemon/disconnect_states_test.go`
  covers the state matrix and the scoped daemon suite passes. Not re-audited
  beyond that run in this Stage 6 pass.
- **M-1b (Minor): FIXED in `e567495`.** Replay after a resync cursor reset is
  now deduped with a bounded generation-scoped seen set (`maxLogEntries + 64`,
  FIFO-pruned). The earlier addendum wording is superseded by this section; the
  implementation now actually does not re-append already-buffered entries, still
  advances `lastLogSeq` to consume the backlog, accepts genuinely new entries,
  clears the set on a new `snapshot_id`, and never tracks sequence-0 gap
  markers. Covered by the five `TestFinalAuditLog*` tests above.
- **Pinned protocol evidence:** the opt-in `v1.19.34` startup/crash tests and the
  remote VLESS XHTTP/Hysteria2/VMess/Trojan/TUIC endpoints remain unverified in
  this environment (no pinned binary, no remote credentials). The README and
  Stage 2 report state this truthfully. Local Shadowsocks and the local
  `v1.19.3` cache check support, but do not replace, the pinned run.
- **Global Go gates** (`go test ./...`, `go test -race ./...`, `go vet ./...`,
  both binaries) were rerun and pass on `e567495` (short TMPDIR; see above).
  The fresh-home `systemd-run --user` check and `make install` into a real prefix
  remain operator/Stage 7 deployment checks and were not run in this container.

**Final verdict: PASS for the scoped findings, with deployment/pinned evidence
still operator-owned.**

- Architecture: **PASS** (unchanged; adapter boundary, neutrality, fake
  interchangeability and import enforcement remain correct).
- Code quality: **PASS**; M-1b is closed in `e567495` and R-3b in `802832b`.
- Spec compliance: **PASS for this finding set.** B-1, I-1, I-2, M-1/M-1b, M-2,
  R-1/R-2/R-3/R-4/R-5 are closed. Global Go gates pass on the final tree.
  Remaining non-code evidence is explicitly opt-in/operator-owned: pinned
  `v1.19.34` and remote protocol interoperability, fresh-home `systemd-run
  --user`, and `make install` into a real prefix. `kurctctl` is the correct
  client name; config reload remains restart-only/validate-only as documented.

---

## Final residual closure — R-3b and M-1b (post-fix verification)

Date: 2026-12-06
Snapshot: committed HEAD `802832b` (`fix(stage4): R-3b fail-closed disconnect
only for core.StateStopped`), which includes `e567495` (`fix(stage6): dedupe log
replay with bounded generation-scoped seen set`). Worktree changes at review
time: this report, Stage 6/`tui-contract` doc updates, and a **test-only**
adapter-harness fix in `internal/core/mihomo/startup_failclosed_test.go` (see
"Pinned harness" below). No product (non-test) source is modified.

Method: read both fix diffs and the changed files, ran the committed regression
tests, re-ran the exact prior counterexamples through temporary `-overlay` tests
(no repository test files added), and ran scoped build/vet/test/race. No
implementation edits, no subagents.

### R-3b — verified closed

- **Code:** `internal/daemon/ops.go:75` now uses
  `definitelyStopped := statusErr == nil && status.State == core.StateStopped`.
  Every other state (`Ready`, `Degraded`, `Starting`, `Stopping`, `Error`) and an
  unknown state (`Status` error) attempts `sel.Invalidate`/`Reject` on a detached
  bounded context. On unverifiable fail-closed it now also clears the reported
  selection before `stopCoreFailClosed`, and still returns `CORE_ERROR` with the
  error chain — never `IDLE` while a selection is live.
- **Contract:** `docs/reports/daemon-contract.md:267-277` and
  `docs/reports/stage-4.md` state the same rule, including "`StateError` means
  child termination was *not* confirmed".
- **Table test:** `TestDisconnectFailClosedAcrossCoreStates` covers every defined
  `core.State` plus a `Status` error, with and without a live selection and with
  reject/stop failure. Verified assertions: only `StateStopped` skips `Reject`;
  all others attempt it; a failed reject attempts `Stop`; the daemon never reports
  `IDLE` while `core.Selected` is live; status selection is always cleared;
  desired disconnect is always persisted. `TestDisconnectFailClosedErrorChain`
  proves the typed error chain. All rows pass.
- **Independent counterexample (previously failing):** a core whose `Status`
  reports `StateError` while a selection is live now yields
  `rejects_delta=1`, no live selection afterwards, and no fail-open `IDLE` with
  routing still active. Output:

  ```text
  state=IDLE err=<nil> rejects_delta=1 live_selection_after=false
  ```

  (`IDLE` is correct here only because the reject succeeded and the selection is
  gone; the earlier defect was `IDLE` with `live_selection_after=true` and
  `rejects_delta=0`.)

### M-1b — verified closed

- **Code:** `internal/tui/update.go:1713-1749` adds a bounded,
  generation-scoped seen-sequence set (`maxLogEntries + maxLogSeenSlack = 2064`,
  FIFO-pruned). Replayed sequences advance `lastLogSeq` to consume the backlog but
  are not appended; sequence `0` gap markers are never tracked; the set is
  cleared in `resetStreamCursors` on a new snapshot generation. The bound is
  slightly above the 2000-entry buffer, so every buffered sequence stays tracked
  while pruning stays bounded.
- **Tests:** `TestFinalAuditLogResyncReplayNotDuplicated`,
  `TestFinalAuditLogSeenResetsOnNewGeneration`, `TestFinalAuditLogSeenBounded`,
  `TestFinalAuditLogGapMarkersSeqZeroDoNotCollide`,
  `TestFinalAuditLogRecoveryPreservesStateAndResetsOnSnapshot`, plus the earlier
  five resync tests — all pass.
- **Independent counterexample (previously failing):** pre-buffered sequence 10,
  cursor reset to 0, replay of sequence 10 now appends once (count = 1), the
  cursor advances to 10, sequence 11 is accepted, and a new generation accepts a
  reused sequence 10. Output: `entries with sequence 10 after replay: 1,
  lastLogSeq=10`.
- **Generation correctness:** dedupe is scoped to the snapshot generation because
  only a daemon restart/snapshot change calls `resetStreamCursors`; within one
  generation daemon log sequences are monotonic, so suppressing a repeated
  sequence cannot drop a genuinely new entry.

### Scoped verification run here

```text
$ go build ./...                                   exit 0
$ go vet ./internal/daemon ./internal/tui ./internal/core/mihomo   exit 0
$ go test -count=1 ./internal/daemon ./internal/tui ./internal/cli \
      ./internal/core/mihomo ./tests/integration
ok  daemon 2.330s / tui 6.651s / cli 0.092s / mihomo 2.254s / integration 9.745s
$ go test -race -count=1 ./internal/daemon ./internal/tui
ok  daemon 3.412s / tui 32.880s
$ MIHOMO_BINARY=/usr/bin/mihomo go test -run 'TestStartupIgnoresLegacyCachedSelection|TestPinnedStoreSelectedRestoresLegacySelectionControl' ./internal/core/mihomo
--- SKIP: MIHOMO_BINARY is not the pinned v1.19.34: Mihomo Meta v1.19.3 ...
```

### Pinned harness (test-only, not a product defect)

The verifier's pinned-startup flake is under fix by the adapter test owner in an
**uncommitted test-only** change to
`internal/core/mihomo/startup_failclosed_test.go`: it replaces a `/version`
readiness wait (which can answer before proxy groups are registered and caused a
`404` on the group query) with bounded polling for the `KURCL` selector and its
expected members, polling for the group selection, and polling for the persisted
`cache.db` selection, plus bounded process-exit waits. No adapter product code
changed. This environment has only `v1.19.3`, so the pinned `v1.19.34` tests
skip; **fresh stable pinned evidence is still required** before claiming pinned
integration gates. This is an evidence gap, not a new architecture failure.

### Final verdict

**ACCEPT — no blocking findings remain.**

- Architecture: **PASS** (adapter-only composition, domain neutrality, fake
  interchangeability, enforced import boundaries).
- Code quality: **PASS** (B-1, I-1, I-2, M-1, M-1b, R-1, R-2, R-3, R-3b, R-4,
  R-5 independently closed; no redesign).
- Spec compliance: **PASS**, conditional only on fresh evidence: run the global
  gates (`go test ./...`, `go vet ./...`, `go test -race ./...`), the fresh-home
  `systemd-run --user` check and `make install`, and a stable pinned `v1.19.34`
  run of the fixed startup/crash harness — all on the final commit.

Truthful, documented limitations (not defects, not blocking): configuration
changes are apply-by-restart only (`config reload` validates and reports
`restart required`, never hot-applies); remote VLESS XHTTP/REALITY, Hysteria2,
VMess, Trojan and TUIC interoperability is unverified (no remote credentials;
local Shadowsocks and `mihomo -t` schema coverage only); UDP ASSOCIATE is not
advertised; one probe listener per node caps the default pool at 128 (hard cap
512); reload may disrupt sessions and rollback is best-effort. The client
executable is `kurctctl`.

---

## Acceptance re-opened — R-7 (P1) and R-6 (P2)

Date: 2026-12-06
Snapshot: committed HEAD `ca81046` (includes `802832b` R-3b and `e567495` M-1b).
The daemon re-reviewer (`docs/reports/stage-4-rereview.md`, new R-6/R-7) found
two adjacent daemon defects. Both were reproduced independently here through
temporary `-overlay` tests; no repository test files or implementation were
modified. The earlier B-1/I-1/I-2/R-3b/M-1b closures remain valid.

### R-7 (P1, fail-closed) — pre-`Reload` membership failure clears status but leaves the old core routing

**Where:** `internal/daemon/reconcile.go:405-434` (`handleMembershipChanged`),
`internal/daemon/reconcile.go:258-335` (`ensureCore`), and
`internal/daemon/reconcile.go` `filterSupported`.

`ensureCore` calls `filterSupported`, which calls `core.Capabilities` **before**
any `Reload`/`Start`/`Stop` or fail-closed reject. If that call fails (or
`store.Pool` fails), `ensureCore` returns an error; `handleMembershipChanged`
only does `clearSelection` + `setError(CORE_ERROR)` + retry. The core's live
production selection is never rejected, so a node that was just disabled remains
the routing target while status says `CORE_ERROR` with no selection.

**Independent repro** (two nodes, connected to A; disable A; force
`Capabilities` to return `ErrorKindUnavailable`; `NotifyPoolChanged`):

```text
state=CORE_ERROR statusSelection=<nil>
coreSelected="9c5e…" coreSelectedLive=true activeWas="9c5e…"
R7 CONFIRMED: disabled node is still the live production selection after
Capabilities error
```

**Impact:** violates the mandatory fail-closed rule — production traffic
continues to a disabled node and the daemon reports `CORE_ERROR`. This is a
release-blocking P1 until fixed. Fix direction (owner): centralize
membership-reconcile failure handling so **every** pre-`Reload` error path
(`Pool`, `Capabilities`, `Supports`, listener validation) runs the same
detached fail-closed `Invalidate`/`Reject` (stopping the core if unverifiable)
before clearing the reported selection; bound the `Capabilities` call with
`CoreOpTimeout`.

### R-6 (P2) — no-op deliberate stop leaves a managed-stop credit that masks the next unexpected stop

**Where:** `internal/daemon/managed.go:6-23`, `internal/daemon/ops.go:173`
(`RestartCore`), `internal/daemon/reconcile.go:271,302,332,731,750`.

`noteManagedStop` increments unconditionally before `core.Stop`. When the core
is already stopped, `Stop` is a no-op but the credit remains. A later unmatched
`LifecycleStopped` is then consumed as "expected" instead of raising
`CORE_ERROR`.

**Independent repro** (connected → `RestartCore(false)` → second
`RestartCore(false)` while already stopped → emit an unexpected
`LifecycleStopped`):

```text
managedStops credit after no-op stop = 1
state after unexpected LifecycleStopped = IDLE
R6 CONFIRMED: leaked managed-stop credit masked an unexpected LifecycleStopped
```

**Impact:** a genuine unexpected stop can be silently ignored (state stays
`IDLE`/`CONNECTED` instead of `CORE_ERROR`). No direct traffic leak observed, but
it defeats stop-vs-crash detection. Fix direction (owner): bind the suppression
to the specific stop generation/instance (credit only when a stop actually
transitioned the core, and clear/expire credits that are not consumed), rather
than an unbounded counter.

### Status of this review

- **Prior closures unchanged:** B-1, I-1, I-2, M-1, M-1b, R-1, R-2, R-3, R-3b,
  R-4, R-5 remain independently verified.
- **New blocking:** **R-7 (P1)** — fail-closed violation on pre-`Reload`
  membership errors. **R-6 (P2)** — masked unexpected stop.
- **Scoped gates re-run at `ca81046`:** `go test` on daemon/tui/cli/integration
  is green, but green tests do not cover R-7/R-6; the targeted repros above are
  the evidence.

**Final verdict: ACCEPTANCE CONDITIONAL (re-opened on R-7).** Do not accept the
daemon until R-7 is fixed with central fail-closed membership-error handling and
a regression covering `Capabilities`/`Pool`/`Supports` failures, and R-6 is fixed
with generation-bound stop suppression. After the new commit: rerun the targeted
R-7/R-6 repros plus the global gates (`go test ./...`, `go vet ./...`,
`go test -race ./...`), the fresh-home `systemd-run --user` + `make install`
check, and a stable pinned `v1.19.34` startup/crash run. The architecture and all
other closures are unaffected; no broad re-review is required.

Documented, non-blocking limitations remain truthful: config reload is
validate/restart-only (no hot apply); remote VLESS XHTTP/REALITY, Hysteria2,
VMess, Trojan and TUIC interoperability is unverified (local Shadowsocks +
`mihomo -t` only); UDP ASSOCIATE is not advertised; the default runtime pool is
128 nodes (hard cap 512); reload may disrupt sessions with best-effort rollback.
The client executable is `kurctctl`.

---

## R-7 / R-6 closure — scoped independent verification

Date: 2026-12-06
Snapshot: committed HEAD `ca83c07` (`fix(stage4): R-7 fail-closed on any reconcile
failure; R-6 generation-tagged stop credits`), which includes the test-only
pinned-harness stabilizations `58d23e2` and `e4bc78e`. No implementation edits,
no subagents, no new broad review. Only this report was modified.

### R-7 (P1) — verified closed on both entry paths

**Code:** a single `failClosedReconcile(ctx, cause)` in
`internal/daemon/reconcile.go` clears the reported selection, clears the
scheduler active target, rejects production on a detached bounded context, and
calls `stopCoreFailClosed(errors.Join(cause, rejectErr))` when reject cannot be
verified. It is invoked from `handleMembershipChanged` for `store.Pool` errors
and from every `ensureCore` failure, and from `applyRound` when a round result is
marked `failClosed` (`runRound` sets that for `Pool` and `ensureCore` errors).
`filterSupported` bounds `core.Capabilities` with `CoreOpTimeout`. A failed
subscription *fetch* is not routed through this path, so a healthy active node
stays sticky.

**Prior counterexample (membership, unmodified scenario):** two nodes, connected
to A, disable A, force `Capabilities` to return `ErrorKindUnavailable`,
`NotifyPoolChanged` →

```text
state=CORE_ERROR statusSelection=<nil>
coreSelectedErr=Selected: no_selection: no production node is selected
```

The core no longer has a live production route (previously it still routed to
the disabled node). **Fixed.**

**Round path (new, same class):** force `Capabilities` to fail and call
`Reconnect` while connected →

```text
round-path failure: state=CORE_ERROR selection=<nil> core route cleared
```

**Committed regression:** `TestMembershipReconcileFailureFailsClosed` (rows
`capabilities_error`, `reload_unavailable`, `reload_validation_error`,
`store_pool_error`; each asserts no live route and cleared selection),
`TestMembershipReconcileFailureWithRejectFailureStopsCore`, and the positive
control `TestFailedSubscriptionFetchKeepsHealthyActive` (sticky A retained). All
pass.

### R-6 (P2) — verified closed

**Code:** credits are now a single generation-tagged slot
(`expectedStopSet`/`expectedStopGen`/`appliedGen` in
`internal/daemon/managed.go`). `managedStop` records the credit before `Stop` and
discards it on failure; `noteManagedStop` records nothing when `Status` reports
`StateStopped`; a successful `Start`/`Reload` calls `clearManagedStops`; and
`consumeManagedStop(event.Generation)` refuses a credit for a different
generation. A delayed stop from an older instance is ignored via
`isStaleLifecycleGeneration`. Real crashes use `LifecycleExited` and are never
filtered.

**Prior counterexample (no-op stop then unexpected stop):** connected →
`RestartCore(false)` → wait for the first credit to be consumed → second
`RestartCore(false)` on the already-stopped core →

```text
no credit after no-op stop
unexpected stop surfaced as CORE_ERROR
```

(An earlier attempt of this repro read the credit before the first
`LifecycleStopped` was consumed and reported a false positive; with the event
drained first, no credit is left and the unexpected stop is surfaced.)

**True crash still surfaced:** after a managed stop and a reconnect, an emitted
`LifecycleExited` still reaches `CORE_ERROR` (`true crash surfaced as
CORE_ERROR`).

**Committed regression:** `TestNoOpManagedStopDoesNotMaskUnexpectedStop`,
`TestRepeatedNoOpStopDoesNotAccumulateCredits`,
`TestFailedManagedStopDoesNotMaskUnexpectedStop` — all pass.

### Docs consistency

`docs/reports/daemon-contract.md` and `docs/reports/stage-4.md` describe exactly
the implemented behavior: fail-closed on any reconciliation pipeline error
(`Pool`/`List`/`Get`, `Capabilities`, `Supports`, `Validate`, `Reload`, `Start`),
subscription-fetch failures excluded, generation-tagged credits with no-op/failed
stop handling, and `CoreOpTimeout` bounding `Capabilities`. No claim exceeds the
code.

### Pinned harness (test-only)

`58d23e2` and `e4bc78e` touch only `internal/core/mihomo/startup_failclosed_test.go`
and `docs/reports/stage-2.md` — verified by name-only diff; no product file
changed. They replace the `/version` readiness wait with bounded polling of the
`KURCL` selector/members, group selection and persisted `cache.db`, and make the
post-`Select` routing probe retry while the outbound path warms. The pre-`Select`
zero-upstream poller and its assertions are unchanged. The verifier's stable
pinned runs (race ×10 batches, full adapter race ×3) are the required fresh
evidence for that harness; they are not reproducible here because this
environment has only Mihomo `v1.19.3`, so the pinned tests skip locally.

### Scoped verification at `ca83c07`

```text
$ go build ./...                                                     exit 0
$ go vet ./internal/daemon ./internal/core/mihomo ./internal/tui ./internal/cli  exit 0
$ go test -count=1 ./internal/daemon ./internal/tui ./internal/cli \
      ./internal/core/mihomo ./tests/integration
ok  daemon 2.570s / tui 6.762s / cli 0.075s / mihomo 2.268s / integration 8.624s
$ go test -race -count=1 ./internal/daemon
ok  daemon 3.539s
```

### Final verdict

**ACCEPT.** No blocking findings remain.

- Architecture: **PASS** (unchanged: adapter-only composition, neutral domain,
  fake interchangeability, enforced import boundaries).
- Code quality: **PASS.** All prior and reopened findings are independently
  closed: B-1, I-1, I-2, M-1, M-1b, R-1, R-2, R-3, R-3b, R-4, R-5, **R-6,
  R-7**.
- Spec compliance: **PASS**, conditional only on the fresh global evidence still
  running: `go test ./...`, `go vet ./...`, `go test -race ./...`, the fresh-home
  `systemd-run --user` + `make install` check, and the stable pinned `v1.19.34`
  run already reported by the verifier. These are evidence steps, not open
  defects.

Documented, truthful, non-blocking limitations: config changes are applied by
daemon restart only (`config reload` validates and reports `restart required`,
never hot-applies); remote VLESS XHTTP/REALITY, Hysteria2, VMess, Trojan and TUIC
interoperability is unverified (local Shadowsocks and `mihomo -t` schema coverage
only); UDP ASSOCIATE is not advertised; the default runtime pool is 128 nodes
(hard cap 512); reload may disrupt sessions with best-effort rollback. The client
executable is `kurctctl`.

---

## R-7b closure — shared fail-closed primitive (scoped verification)

Date: 2026-12-06
Snapshot: committed HEAD `4cc3367` (`fix(stage4): R-7b shared fail-closed
primitive; empty pool never NO_AVAILABLE while routing`). No implementation
edits, no subagents, no new broad review. Only this report was modified.

### What R-7b was

`failClosedEmpty` still inferred "stopped" from `!State.Ready()`, so an empty
effective pool (last node disabled/removed, or all nodes incompatible) combined
with a `Status` error or an `Error`/`Starting`/`Stopping` core skipped `Reject`
and reported `NO_AVAILABLE_NODES` while the core kept routing the last node.

### Code verified

- `coreDefinitivelyStopped(ctx)` (`internal/daemon/reconcile.go`) is the single
  predicate: true only for a nil `Status` error **and** `core.StateStopped`, with
  the `Status` call bounded by `CoreOpTimeout`.
- `closeProduction(ctx, cause)` clears the reported selection, returns when the
  core is definitively stopped, otherwise rejects on a detached bounded context,
  and on reject failure calls `stopCoreFailClosed(joined)` (sets `CORE_ERROR`
  with the joined chain) and returns the failure.
- Every fail-closed path now routes through it: `failClosedEmpty`,
  `failClosedReconcile`, `Disconnect`, `handleFault`, the active-node-removal
  branch, and the round empty/no-eligible paths (`runRound` sets `empty`;
  `applyRound` calls `failClosedEmpty`).
- Callers do not overwrite a failure: `failClosedEmpty` returns immediately when
  `closeProduction` fails, and `Disconnect` returns before `setState(IDLE)`.
- `docs/reports/daemon-contract.md` and `docs/reports/stage-4.md` describe
  exactly this behavior.

### Independent counterexamples (temporary overlay tests, no repo test edits)

1. **Last node disabled + `Status` error, reject succeeds** →
   `state=NO_AVAILABLE_NODES selection=<nil> rejects_delta=1 live=false`.
   No live route, reject attempted, selection cleared.
2. **Last node disabled + `StateError` + reject fails** →
   `immediate=CORE_ERROR settled=CORE_ERROR stops=1 live=false`.
   `CORE_ERROR` (not `NO_AVAILABLE`), core stopped, no live route, and the state
   is not overwritten after settling.
3. **Only `StateStopped` skips reject** →
   `state=NO_AVAILABLE_NODES rejects_delta=0` with no live route.
4. **`Disconnect` through the shared primitive** (`StateError` + reject failure)
   → `CORE_ERROR`, non-nil error, never `IDLE` (R-3b preserved).

Committed `TestFailClosedEmptyAcrossCoreStates` covers every `core.State` plus a
`Status` error with live/non-live selection and reject/stop success/failure; all
rows pass. The corrected `TestMembershipReconcileFailureWithRejectFailureStopsCore`
now genuinely fails `Reject` and asserts `Stop` + `CORE_ERROR`.

### Prior closures re-checked at `4cc3367`

All pass: `TestMembershipReconcileFailureFailsClosed` (Capabilities/Reload
unavailable/Reload invalid/Pool), `TestFailedSubscriptionFetchKeepsHealthyActive`,
the R-6 trio, `TestDisconnectFailClosedAcrossCoreStates` + error chain, the I-1
restart/crash set, and the independent R-7/R-6 counterexample repros.

### Scoped gates at `4cc3367`

```text
$ go build ./...                                                     exit 0
$ go vet ./internal/daemon ./internal/core/mihomo ./internal/tui ./internal/cli  exit 0
$ go test -count=1 ./internal/daemon ./internal/tui ./internal/cli \
      ./internal/core/mihomo ./tests/integration
ok  daemon 2.529s / tui 4.260s / cli 0.013s / mihomo 2.130s / integration 5.487s
$ go test -race -count=1 ./internal/daemon
ok  daemon 3.530s
```

### Evidence note

- Pinned harness stabilizations `58d23e2`/`e4bc78e` are test+docs only and are
  accepted; pinned `v1.19.34` runs are the verifier's evidence (local binary is
  `v1.19.3`, so pinned tests skip here).
- `docs/reports/pty-smoke.md` records a real-binary, real-PTY idle CLI+TUI smoke
  (65/65) at `ca83c07`. `4cc3367` changes only daemon fail-closed paths, not CLI
  or TUI, so that smoke remains representative; a re-run at final HEAD is
  optional evidence, not a defect.

### Current verdict

**ACCEPT — no blocking prior IDs remain.**

- Architecture: **PASS** (unchanged).
- Code quality: **PASS.** Closed: B-1, I-1, I-2, M-1, M-1b, R-1, R-2, R-3,
  R-3b, R-4, R-5, R-6, R-7, **R-7b**.
- Spec compliance: **PASS**, conditional only on the fresh global gates still
  running at `4cc3367` (`go test ./...`, `go vet ./...`, `go test -race ./...`,
  fresh-home `systemd-run --user` + `make install`) — evidence steps, not open
  defects.

Truthful, non-blocking limitations unchanged: restart-only config apply
(`config reload` validates and reports `restart required`, never hot-applies);
remote VLESS XHTTP/REALITY, Hysteria2, VMess, Trojan and TUIC interoperability
unverified (local Shadowsocks + `mihomo -t` only); UDP ASSOCIATE not advertised;
128-node default runtime pool (hard cap 512); reload may disrupt sessions with
best-effort rollback. Client executable is `kurctctl`.
