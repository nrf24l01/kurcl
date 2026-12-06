# Final Verification — Kurcl MVP

Date: 2026-12-06
Verifier: independent final-verification worker (no subagents, no implementation edits)
Scope: current working tree of `/home/Technik12345/vscodeprojects/kurcl`, TASK.md §16 acceptance, `docs/implementation-progress.md`, latest stage reports.

Verdict (CURRENT checkpoint, HEAD `4cc3367`): **ACCEPT.** All exact gates PASS on the current tree and an immutable archive, and every previously blocking fail-closed counterexample is fixed and source-confirmed. R-7b is closed at `4cc3367`: one shared primitive (`coreDefinitivelyStopped` / `closeProduction`) is used by `failClosedEmpty`, `failClosedReconcile`, `Disconnect`, `handleFault`, active-node removal and the round empty/no-eligible paths; only `core.StateStopped` is definitive, and `TestFailClosedEmptyAcrossCoreStates` passes for every state plus `Status` error. Prior blockers R-3b (`802832b`), R-7/R-6 (`ca83c07`), I-1 (`4d7a463`), I-2, B-1, M-1/M-1b are all fixed. The pinned v1.19.34 suite is stable (normal+race count=3, startup/negative-control race count=10). The architecture closure re-review at `4cc3367` is **ACCEPT** (no blocking IDs), and the daemon scoped re-review (`docs/reports/stage-4-rereview.md`) has **finalized R-7b CLOSED with no remaining blocker**. Acceptance is therefore **ACCEPT**; the reports/ledger commit is delivery bookkeeping and does not reopen the code gates. See §0. Prior checkpoints are retained below as labelled history.

> No code, test, ledger or report was committed. This file is an untracked report artifact. No index operation was performed. No implementation file was edited. The only tracked dirty file is `docs/reports/final-architecture-review.md` (a review doc, not implementation); full gates were run on both the current tree and an immutable `git archive HEAD` at `4cc3367`.

---

## 0. CURRENT checkpoint — HEAD `4cc3367` (2026-12-06)

### 0.1 Tree, timestamp, environment

- HEAD: `4cc3367645d25e793caa43251f5730cc22dd184b`
  (`fix(stage4): R-7b shared fail-closed primitive; empty pool never NO_AVAILABLE while routing`), branch `master`.
- Dirty: only `docs/reports/final-architecture-review.md` (review doc); no implementation file. Untracked: `docs/reports/final-verification.md`, `docs/reports/pty-smoke.md` + review reports.
- Gates run on the current tree **and** an immutable `git archive HEAD` export.
- Window `09:48:32Z`–`09:50:50Z`; Go `go1.27.4-X:nodwarf5 linux/amd64`, module `go 1.26.0`; `TMPDIR=/tmp/opencode/k` (15 chars, under the 108-byte socket limit).
- Logs: `/tmp/opencode/kurcl-final-verify-2026-12-06/r4-logs/`.

### 0.2 Exact gates — PASS

| Command | Current tree | Immutable archive |
|---|---|---|
| `go build ./cmd/kurcld ./cmd/kurctctl` | 0 | 0 |
| `go test -count=1 -timeout 240s ./...` | 0 | 0 |
| `go vet ./...` | 0 | 0 |
| `go test -race -count=1 -timeout 300s ./...` | 0 | 0 |
| `go mod verify` | 0 (`all modules verified`) | 0 |
| `make build-binaries` | 0 | — |
| `make install DESTDIR=<fresh> PREFIX=/opt/kurcl` | 0 | — |

- Install: exactly **2** executables (`kurcld` 19,411,207 B, `kurctctl` 16,339,207 B), both `0755`; unit `0644`; `ExecStart=/opt/kurcl/bin/kurcld`. Version reports `4cc3367-dirty` only because of the modified review doc.
- Proto: isolated `make generate` exit 0; **13 files** byte-identical before/after; `diff -ru` vs repo `api/gen` exit 0.
- Default suite: **9 skips, 0 failures** (8 opt-in Mihomo + `TestSystemdFreshHomeStartup`).

### 0.3 Pinned Mihomo v1.19.34 — PASS, stable

Pin re-verified: archive sha256 `223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc` (known pin), binary `0a68807c7c93963bb66d07717fe0f3ac3945b422b525f8a1e19438d278d7ae11`, `mihomo -v` = `v1.19.34`.

- Full adapter package **normal count=3**: exit 0 (15.6s).
- Full adapter package **`-race` count=3**: exit 0 (17.3s).
- `TestStartupIgnoresLegacyCachedSelection` + `TestPinnedStoreSelectedRestoresLegacySelectionControl` + `TestRenderDisablesPersistentCoreSelection` **`-race` count=10**: exit 0 (7.8s) — no flakes.

### 0.4 R-7b closed — source-confirmed

- `coreDefinitivelyStopped(ctx)` = `err == nil && status.State == core.StateStopped` (bounded by `CoreOpTimeout`); `closeProduction(ctx,cause)` clears selection, returns only when definitively stopped, else rejects on a detached bounded context, and on reject failure `stopCoreFailClosed(joined)` → `CORE_ERROR`.
- Callers: `failClosedEmpty`, `failClosedReconcile`, `Disconnect`, `handleFault`, active-node removal, round empty/no-eligible. `failClosedEmpty` returns before `NO_AVAILABLE_NODES` when closure fails.
- `TestFailClosedEmptyAcrossCoreStates`: all rows pass (`stopped` no-reject; `ready/error/starting/stopping/degraded/status_error` reject; reject/stop failures → `CORE_ERROR`). `TestDisconnectFailClosedAcrossCoreStates` + `TestDisconnectFailClosedErrorChain` pass.

### 0.5 Acceptance state (CURRENT)

- Exact gates: **PASS**. Pinned suite: **PASS/stable**.
- Fail-closed counterexamples R-3, R-3b, R-7, R-7b, R-6: **all closed** and source-confirmed; B-1, I-1, I-2, M-1, M-1b closed.
- Architecture closure re-review at `4cc3367`: **ACCEPT** (no blocking IDs). Daemon scoped re-review (`docs/reports/stage-4-rereview.md`): **R-7b CLOSED, no remaining blocker**.
- **Acceptance: ACCEPT at code snapshot `4cc3367`.** The documentation/ledger commit (`docs/DELIVERY.md`, ledger, report status) is delivery bookkeeping, not an implementation change, and does not reopen the gates.
- Truthful limits (not defects): `config reload` is restart-only (validates, reports `restart required`, never hot-applies); remote VLESS XHTTP/REALITY, Hysteria2, VMess, Trojan, TUIC interoperability unverified (no env/credentials; local Shadowsocks + `mihomo -t` only); UDP ASSOCIATE not advertised; 128-node default pool (cap 512); reload may disrupt sessions with best-effort rollback.

### 0.6 Evidence notes

- Real-PTY idle CLI+TUI smoke: `docs/reports/pty-smoke.md` — PASS 65/65 at `ca83c07` (real `kurcld`+`kurctctl`, no systemd, no fake server). `4cc3367` changes only daemon fail-closed paths, so this is dated representative evidence, not a re-run at `4cc3367`; it is **not** a live-proxy/traffic claim.
- Fresh-home systemd: not re-run here; prior Stage 7 real `systemd-run --user` fresh-home PASS is dated evidence for an earlier commit.

### 0.7 Log index

`/tmp/opencode/kurcl-final-verify-2026-12-06/r4-logs/`: `00-snapshot.log`, `01-build-test-vet.log`, `02-race-modverify.log`, `03-build-binaries-install.log`, `04-protogen.log`, `05-archive-gates.log`, `06-mihomo-full-count3.log`, `07-mihomo-startup-race-count10.log`, `08-default-skiplist.log`, `09-r7b-matrix.log`.

---

## Previous checkpoint — HEAD `4d7a463` (2026-12-06)

> **Superseded by §0 (`4cc3367`).** At `4d7a463`, R-3b was still open. It was
> fixed at `802832b`, R-6/R-7 at `ca83c07`, R-7b at `4cc3367`; current status is §0. The
> text below is preserved as historical evidence only.

This is the current verification checkpoint. It supersedes the `d2f0e8a`
checkpoint below for gate status, but it is **not** an acceptance sign-off.

### 0.1 Tree and timestamp

- HEAD: `4d7a46313bec83a0b62ef0cf9479d4d1ae74cf44`
  (`fix(stage4): honor RestartCore --no-restore and managed stops (I-1)`),
  branch `master`.
- Tracked/staged diff: **empty** at gate start (`09:11:28Z`).
- Untracked: 24 report artifacts only (no implementation/test file).
- Gate window: `09:11:28Z`–`09:12:00Z` (worktree) and
  `09:17:43Z`–`09:18:20Z` (immutable `git archive HEAD` re-run).
- Environment: Go `go1.27.4-X:nodwarf5 linux/amd64`; module `go 1.26.0`;
  `TMPDIR=/tmp/opencode/kv3`.
- Logs: `/tmp/opencode/kurcl-final-verify-2026-12-06/r2-logs/`.

Fix commits in this checkpoint: `4209a73` (R-1..R-5), `9d56a78` (I2),
`a613250` (CLI B-1), `e5a5bdc`/`1423698` (TUI M-1), `3556012` (docs),
`4d7a463` (I-1).

### 0.2 Exact gates — PASS (exit 0)

Run on the clean worktree and re-confirmed on an immutable `git archive HEAD`
export (`r2-head-export`), exact exit codes:

| Command | Exit |
|---|---|
| `go build ./cmd/kurcld ./cmd/kurctctl` | 0 |
| `go test -count=1 -timeout 240s ./...` | 0 |
| `go vet ./...` | 0 |
| `go test -race -count=1 -timeout 300s ./...` | 0 |
| `go mod verify` | 0 (`all modules verified`) |
| `make build-binaries` | 0 |
| `make install DESTDIR=<fresh> PREFIX=/opt/kurcl` | 0 |

- `make build-binaries`: `kurcld` (19,407,111 B), `kurctctl` (16,335,111 B),
  version `4d7a463`.
- `make install`: exactly **two** executables, both `0755`; unit `0644`;
  `ExecStart=/opt/kurcl/bin/kurcld`; no third binary in `BINDIR`.
- Proto regeneration in an isolated `git archive HEAD`: `make generate` exit 0,
  all 13 `api/gen/kurcl/v1/*.go` byte-identical before/after, `diff -ru` vs the
  repo `api/gen` exit 0.
- Default suite skip list (no `MIHOMO_BINARY`): **9 skips, 0 failures** — the
  eight opt-in Mihomo tests (`TestMihomoIntegrationLifecycle`,
  `TestMihomoIntegrationValidation`, `TestMihomoShadowsocksEndToEnd`,
  `TestPinnedMihomoAcceptsParserFixtureConfig`,
  `TestPinnedMihomoRejectsRawDialerProxy`,
  `TestPinnedMihomoXHTTPCrossFieldRegressions`,
  `TestStartupIgnoresLegacyCachedSelection`,
  `TestPinnedStoreSelectedRestoresLegacySelectionControl`) plus
  `TestSystemdFreshHomeStartup`.

### 0.3 Opt-in pinned Mihomo v1.19.34 — PASS non-race, FLAKY under `-race`

Pin re-verified before use: archive
`/tmp/opencode/kurcl-stage2/mihomo.gz` sha256
`223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc`
(matches the known pin); binary sha256
`0a68807c7c93963bb66d07717fe0f3ac3945b422b525f8a1e19438d278d7ae11`;
`mihomo -v` = `Mihomo Meta v1.19.34`.

- Full package, non-race, first run: **ok 5.289s** (`mihomo_exit=0`).
- Focused verbose (non-race): `TestRenderDisablesPersistentCoreSelection`,
  `TestStartupIgnoresLegacyCachedSelection`,
  `TestPinnedStoreSelectedRestoresLegacySelectionControl` — all **PASS**.
- **Full package `-race` is flaky.** Five consecutive runs: **2 pass / 3 fail**.
  Non-race three runs: **2 pass / 1 fail**. Focused `-race` run passed.
  Concrete failure:
  ```text
  --- FAIL: TestPinnedStoreSelectedRestoresLegacySelectionControl (0.09s)
      startup_failclosed_test.go:403: legacy selectProxy() error =
      mihomo.select: not_found: controller status 404: {"message":"Resource not found"}
  --- FAIL: TestStartupIgnoresLegacyCachedSelection (0.09s)
      startup_failclosed_test.go:253: legacy selectProxy() error = ... 404 ...
  ```
  Both originate in the test helper `writeLegacySelectedCache`, which proceeds to
  `PUT /proxies/KURCL` after only a `/version` readiness probe; the pinned
  controller can answer `/version` before the `KURCL` group is registered,
  returning `404 Resource not found`. This is a **test-harness readiness race**
  (not a demonstrated product defect), but it means the "pinned I2 Mihomo tests
  with `-race`" gate is **not reliably green** and cannot be claimed as passing.
  Evidence: `r2-logs/05..09`.

### 0.4 R-3b (blocking) — `Disconnect` treats `StateError` as stopped

- Code (HEAD `4d7a463`, `internal/daemon/ops.go`):
  `definitelyStopped := statusErr == nil && !status.State.Ready()`.
- `internal/core/types.go`: `func (s State) Ready() bool { return s == StateReady || s == StateDegraded }`;
  `StateError`, `StateStarting`, `StateStopping`, `StateStopped` all return
  `Ready()==false`.
- Therefore `StateError` (and `Starting`/`Stopping`) set `definitelyStopped=true`,
  so `sel.Invalidate` is **skipped**, then the code runs `clearSelection` +
  `setState(StateIdle)`.
- The adapter sets `StateError` when child termination was **not** confirmed
  (`internal/core/mihomo/lifecycle.go:318,529`), so the child may still be
  routing. Result: `Disconnect` reports `IDLE` with a possibly live proxy —
  a fail-open edge that violates TASK §14.
- Reviewer repro (`docs/reports/final-architecture-review.md` closure section):
  fake `Status` returns `StateError` with a live selection → `Disconnect`
  returns `IDLE`, issues no new `Reject`, production selection remains.
- This is **source-confirmed** here, not merely test-derived. The committed
  `TestDisconnectStatusErrorStillFailsClosed` covers a `Status` *error*, not a
  `StateError` status, so the default suite stays green despite R-3b.
- Required fix (owner, not applied here): treat only `core.StateStopped` as
  definitive; attempt `Invalidate` for `Starting`/`Error`/`Stopping`; add a
  `StateError` regression.

### 0.5 M-1b (minor) — TUI log-resync replay can duplicate buffered entries

`docs/reports/final-architecture-review.md` M-1b: dedupe after a resync replay
compares only against the reset cursor, so entries already in the bounded buffer
can be appended again. Cosmetic/bounded; not release-blocking. Being fixed in the
current worktree WIP (not evaluated here).

### 0.6 Closed by this round (per independent closure re-review)

B-1 (CLI terminal sanitization), I-1 (`RestartCore --no-restore` / managed
stops), I-2 (`profile.store-selected:false` + stale `cache.db` removal),
M-1 (TUI log resync core), M-2 (stale docs), R-1, R-2, R-4, R-5 — **FIXED**.
Focused regression tests re-run here and pass (daemon R-3/R-1/R-2/R-4/I-1,
CLI sanitizer/JSON, TUI resync). See `r2-logs/10-focused-fix-regressions.log`.

### 0.7 Recorded environmental flake (not a code failure)

The first clean-export run returned `test_exit=1` / `race_exit=1` solely in
`TestMakeInstallProducesCorrectLayout` with
`link: mapping output file failed: disk quota exceeded` (transient `/tmp` tmpfs
pressure from concurrent workers). `df` showed 8.3 GB free, 50 MB write probes
succeeded, and an immediate re-run of the same immutable export returned all
exit 0. Recorded for honesty; it is not a product failure and was not discarded.

### 0.8 Acceptance state at `4d7a463`

- Default gates: **PASS**.
- Acceptance: **BLOCKED** by R-3b. Do not carry these results past a new commit;
  fresh global gates are required after the R-3b fix lands (and after M-1b, for
  completeness).
- Architecture review: CONDITIONAL (R-3b blocking, M-1b minor); daemon review
  pending; Stage 7 re-review PASS for its scope. No automatic MVP acceptance.

### 0.9 Post-checkpoint advance — NOT verified here

After this checkpoint was captured, HEAD advanced:

- `e567495` `fix(stage6): dedupe log replay with bounded generation-scoped seen set` (M-1b)
- `802832b` `fix(stage4): R-3b fail-closed disconnect only for core.StateStopped` (R-3b)

Source inspection of `802832b` shows the required change is present:
`definitelyStopped := statusErr == nil && status.State == core.StateStopped`
(`internal/daemon/ops.go`), i.e. only `StateStopped` is definitive, with a new
`internal/daemon/disconnect_states_test.go`. **No gates were run on `e567495` or
`802832b` by this worker**; the parent will trigger the post-fix fresh run once
both land. The `4d7a463` results above must **not** be carried forward, and no
acceptance is claimed for the new commits. A fresh run must confirm R-3b and
M-1b with their tests, then repeat the full gate set.

---

# Previous checkpoint — HEAD `d2f0e8a` (preserved evidence)

The sections below are the earlier verification of `d2f0e8a`. They are kept as
historical evidence and are **not** the current status.

## 1. Exact tree under verification (`d2f0e8a` checkpoint)

- HEAD: `d2f0e8a37a779729a7752584bced75a16a8a08b9`
  (`chore(stage7): ignore kurctctl artifact and update ledger client path`)
- Branch: `master`
- Tracked working tree: **clean** (`git diff` and `git diff --cached` empty).
- Untracked: 22 files, all review reports under `docs/reports/` (e.g.
  `stage-1-review.md` … `stage-7-review.md`, `stage-4-rereview.md`,
  `healthcheck-*.md`, `selector-fault-review.md`,
  `recovery-2026-12-06.md`). No untracked implementation or test file in the
  final gate run.
- During verification a concurrent reviewer briefly added
  `tests/integration/zz_shutdown_review_test.go`; it was removed before the
  final gate run in §2. It was never part of the tracked tree and is not an
  implementation change. A stable `git archive HEAD` cross-check (§3) confirms
  the tracked tree independently.
- Timestamps (UTC): first state capture `08:50:27Z`; final current-tree gates
  `08:55:26Z`–`08:55:49Z`.

Environment:

- Go: `go1.27.4-X:nodwarf5 linux/amd64`; module directive `go 1.26.0`.
- OS: Linux amd64. Deployment scope is Linux/systemd only (documented).
- `TMPDIR=/tmp/opencode/kv2` (short, private, writable; not `/tmp/kt`).
- Full logs: `/tmp/opencode/kurcl-final-verify-2026-12-06/logs/`
  (referenced per gate below).

## 1.1 Acceptance qualification — unresolved counterexample blocks acceptance

> **Superseded status (see §0).** At `d2f0e8a` the blocker was R-3 (status
> *error* skipped cleanup). `4209a73` fixed that path, but the follow-up closure
> re-review found **R-3b**; later R-7/R-6/R-7b. All are now fixed by `4cc3367`
> (§0.4). The text below documents the `d2f0e8a`-era qualification and is retained
> as history only.

This verification covers the **HEAD `d2f0e8a` snapshot only**. It is not an
acceptance sign-off.

- **Reviewed snapshot:** HEAD `d2f0e8a`, clean tracked tree at capture time
  (08:50–08:55Z). All §2 gates were green on that snapshot.
- **Blocking counterexample (R-3, P1):** `docs/reports/stage-4-rereview.md`
  R-3 records that `internal/daemon/ops.go` (HEAD `d2f0e8a`) only calls
  `sel.Invalidate` when `core.Status` succeeds and reports `Ready`:
  `if statusErr == nil && status.State.Ready() { … Invalidate … }`. If
  `core.Status` returns an error while the core is still routing (a transient
  controller-status failure), cleanup is skipped and `Disconnect` proceeds to
  `clearSelection` + `setState(StateIdle)`. The daemon reports a successful
  `IDLE` disconnect while the core may still hold a production selection. This
  directly contradicts TASK §14 ("Fail closed … disconnect") and the §16
  acceptance item "Application traffic cannot leak directly". The committed
  `TestDisconnectCleanupSurvivesCallerCancellation` does not exercise a
  `Status`-error branch, so the default suite is green despite the defect.
- **Consequence for this report:** the fail-closed and disconnect acceptance
  rows in §7 are **NOT PASS**. They are **FAIL (explicit counterexample)** even
  though the default tests pass. Default-suite green is not acceptance.
- **No acceptance claim:** do not read §2–§6 green gates as MVP acceptance.
  Acceptance is blocked until R-3 is fixed.
- **Re-run required after fix:** global gates must be repeated fresh on the new
  fix commit — `go build ./cmd/kurcld ./cmd/kurctctl`, `go test -count=1
  -timeout 180s ./...`, `go vet ./...`, `go test -race -count=1 -timeout 240s
  ./...`, `go mod verify`, `make build-binaries`, `make install DESTDIR=…
  PREFIX=…`. This report's results do not carry over to a later commit.
- **Adjacent pending fixes:** the Stage 4 re-review also lists R-1/R-2
  (dangling/stale `Status.Selection` after reload failure and during reconnect)
  and R-4 (finite log replay drops `Sequence`). R-1/R-2 are truthfulness
  residuals; R-4 is a dangling status/log-sequence defect. They should be
  resolved or explicitly accepted in the same fix round; R-3 is the blocker.
- **Whole-project audit pending:** a full-project audit is still outstanding and
  is not performed or implied by this verification.
- **Mid-WIP note:** after this report was captured, the working tree moved to
  uncommitted WIP (`internal/daemon/{ops,reconcile,config,test}.go` modified,
  new `internal/daemon/rereview_regression_test.go`). Those changes were **not**
  run, reviewed or accepted here; they are not part of the verified snapshot.
  Per the brief, gates were not re-run mid-WIP and no implementation file was
  touched.

## 2. Exact gates on the verified snapshot (HEAD `d2f0e8a`)

Final run log: `16-final-current-gates.log`. All commands were run from the
repository root with `TMPDIR=/tmp/opencode/kv2`.

| # | Command | Exit | Result |
|---|---|---|---|
| 1 | `go build ./cmd/kurcld ./cmd/kurctctl` | 0 | PASS |
| 2 | `go test -count=1 -timeout 180s ./...` | 0 | PASS (all packages `ok`; `cmd/kurcld`, `internal/storage`, `migrations`, `internal/rpc/rpctest`, `api/gen/kurcl/v1` have no test files) |
| 3 | `go vet ./...` | 0 | PASS (no output) |
| 4 | `go test -race -count=1 -timeout 240s ./...` | 0 | PASS (all packages `ok`) |
| 5 | `go mod verify` | 0 | `all modules verified` |
| 6 | `make build-binaries` | 0 | `kurcld` and `kurctctl` produced in repo root (git-ignored) |
| 7 | `make install DESTDIR=/tmp/opencode/kurcl-final-verify-2026-12-06/stage PREFIX=/opt/kurcl` | 0 | PASS (see §4) |

Notes:

- Earlier identical runs are logged as `01-build.log`, `03-test.log`,
  `04-vet.log`, `05-race.log`, `06-build-binaries.log`, `07-install.log`; the
  results agree with the final run.
- The acceptance-focused verbose run (`12-acceptance-focused.log`) covered
  `internal/archtest`, `internal/boundarytest`, `internal/selector`,
  `internal/healthcheck`, `internal/daemon`, `cmd/kurctctl`,
  `tests/integration`: **149 PASS, 1 SKIP (`TestSystemdFreshHomeStartup`),
  0 FAIL**, exit 0.
- No platform-specific test failures. The only platform limitation is scope:
  Linux/systemd deployment; no Windows/macOS service integration.

## 3. Stable HEAD-export cross-check

Because the live tree was briefly concurrent, the same gates were also run on
an isolated `git archive HEAD` export
(`/tmp/opencode/kurcl-final-verify-2026-12-06/head-export`), which excludes all
untracked review artifacts. Log: `14-head-export-gates.log`.

- `go build ./cmd/kurcld ./cmd/kurctctl` → 0
- `go test -count=1 -timeout 180s ./...` → 0
- `go vet ./...` → 0
- `go test -race -count=1 -timeout 240s ./...` → 0
- `go mod verify` → `all modules verified`

The export result matches the current-tree result, so the untracked review
reports did not mask or cause any gate outcome.

## 4. Install and systemd unit

`make install DESTDIR=<fresh stage> PREFIX=/opt/kurcl` (log `07-install.log`):

- Installed exactly two executables in `…/opt/kurcl/bin`:
  `kurcld` (0755), `kurctctl` (0755). No other executable in `BINDIR`.
- Installed user unit at
  `…/home/Technik12345/.config/systemd/user/kurcld.service` (0644).
- Generated `ExecStart=/opt/kurcl/bin/kurcld` — matches the installed daemon.
- Unit contents include: `RuntimeDirectory=kurcl`,
  `RuntimeDirectoryMode=0700`, `UMask=0077`, `KillMode=control-group`,
  `TimeoutStopSec=15s`, `NoNewPrivileges=true`, `PrivateTmp=true`,
  `ProtectSystem=full`, `RestrictSUIDSGID=true`, `WantedBy=default.target`;
  no `ProtectHome=read-only`, no `ProtectSystem=strict`, no ignored
  `ReadWritePaths=-%h…` (the Stage 7 P0-1 fix).
- `TestMakeInstallProducesCorrectLayout` also passed in the full suite, which
  covers the default `PREFIX=$(HOME)/.local` path and its matching
  `ExecStart=%h/.local/bin/kurcld`.

Real-binary fresh-home smoke (no systemd, no install; log
`15-freshhome-smoke.log`): a fresh `HOME`/XDG tree was created by the installed
`kurcld`:

- `~/.config/kurcl/config.yaml` 0600; `~/.local/share/kurcl/state.db` 0600
  (WAL/SHM 0600); XDG directories 0700.
- `$XDG_RUNTIME_DIR/kurcl/daemon.sock` present, mode `srw-------` (0600).
- `kurctctl status --json` succeeded and returned
  `DAEMON_STATE_NO_AVAILABLE_NODES` with no nodes/subscriptions (control plane
  available without a core).
- `SIGTERM` → exit 0, socket removed, log ends with
  `rpc server stopped` / `kurcl daemon stopped`.
- The system `/usr/bin/mihomo` was detected as **v1.19.3**, so the adapter
  correctly failed closed (`requires Mihomo v1.19.34 … detected v1.19.3`) and
  advertised no protocol capabilities. This is the intended version gate.

**Not run here:** the opt-in `TestSystemdFreshHomeStartup` (it requires
`systemd-run`/`systemctl`; the brief forbids installing/using actual
user/systemctl). It is skipped in the default suite. The install layout,
sandbox directives and real-binary fresh-home behavior above are verified; an
actual systemd-managed fresh-home start is not independently re-run in this
report.

## 5. Mihomo pin and opt-in integration

The known Stage 2 pin is the v1.19.34 release archive SHA-256
`223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc`.

Verified locally before execution:

- Archive: `/tmp/opencode/kurcl-stage2/mihomo.gz`
  `sha256 = 223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc`
  → **matches the known v1.19.34 pin**; `gzip -t` OK.
- Decompressed binary: `/tmp/opencode/kurcl-stage2/mihomo`
  `sha256 = 0a68807c7c93963bb66d07717fe0f3ac3945b422b525f8a1e19438d278d7ae11`
  (identical to the gzip stream contents); `mihomo -v` reports
  `Mihomo Meta v1.19.34 linux amd64 with go1.26.11`.
- `/usr/bin/mihomo` is **different** (`sha256 = 1ed9568…`, version **v1.19.3**)
  and was **not** used as the verified core.

Opt-in tests (`MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo`):

- `go test -count=1 -timeout 300s ./internal/core/mihomo/...` → **ok**
  (log `08-mihomo-optin.log`).
- `go test -race -count=1 -timeout 300s ./internal/core/mihomo/...` → **ok**
  (log `09-mihomo-optin-race.log`).

Opt-in test skip list when `MIHOMO_BINARY` is unset (log
`10-mihomo-skiplist.log`), all of which **executed and passed** with the
verified binary:

- `TestPinnedMihomoRejectsRawDialerProxy`
- `TestMihomoShadowsocksEndToEnd`
- `TestMihomoIntegrationLifecycle`
- `TestMihomoIntegrationValidation`
- `TestPinnedMihomoAcceptsParserFixtureConfig`
- `TestPinnedMihomoXHTTPCrossFieldRegressions`

These exercise a real pinned Mihomo process, a private controller, a usable
SOCKS5 listener, local Shadowsocks end-to-end routing with exact HTTP 204,
fail-closed `Reject` with **no direct leak**, listener-changing reload, and
stop/reap. VLESS XHTTP/Hysteria2 are accepted by the pinned `mihomo -t` parser
fixtures, but **no remote VLESS XHTTP/Hysteria2 runtime was tested** (see §7).

## 6. Proto generation, rename and boundary checks

### 6.1 `.proto` generation reproducibility

Done in an isolated `git archive HEAD` copy (no git reset, no edits to the
user's tree): `/tmp/opencode/kurcl-final-verify-2026-12-06/protogen`; log
`11-protogen.log`.

- `make generate` exit 0.
- All 13 generated files under `api/gen/kurcl/v1/` had **identical SHA-256
  before and after** regeneration.
- `diff -ru` between the isolated regenerated `api/gen` and the repository
  `api/gen` → **no differences** (exit 0).
- Toolchain used: `protoc 36.1`, `protoc-gen-go v1.36.9`,
  `protoc-gen-go-grpc 1.5.1` (matching the Makefile comments).

### 6.2 Client executable rename

Authoritative names are `kurcld` (daemon) and `kurctctl` (client). Search for
the old working name outside `docs/reports/`:

- Only historical/rename-note references remain: `README.md` explicitly states
  the rename and that no alias is shipped; `docs/implementation-progress.md`
  and the historical plan mention it; `cmd/kurctctl/main_test.go` contains
  **negative** assertions that help/completion do not mention `curclctl`.
- No `cmd/curclctl` directory, no old binary in `Makefile`, unit, install
  output, CLI usage or completion. `cmd/` contains only `kurcld` and
  `kurctctl`.
- `TestBinaryNameIsKurctctl` passed.

### 6.3 CLI/TUI boundary and core abstraction

- `cmd/kurctctl` imports only Cobra, `internal/cli`, `internal/tui`,
  `pkg/client`, stdlib. `internal/cli` imports `pkg/client`, generated proto,
  `internal/config` and stdlib. No CLI/TUI imports of
  `internal/core/mihomo`, `internal/storage`, SQLite, `internal/daemon`,
  `internal/supervisor`, `internal/selector`, `internal/healthcheck`,
  `internal/subscription` or `internal/rpc` (checked with `go list`).
- `internal/tui` production imports only `api/gen/kurcl/v1` and `pkg/client`;
  `TestTUIHasNoBackendImports` passed.
- `internal/archtest` and `internal/boundarytest` passed. They forbid concrete
  adapter imports outside the adapter and the composition root
  (`cmd/kurcld`, `internal/app`), and forbid the test fake in production code.
- The real composition root is driven end-to-end with the neutral fake backend
  in `tests/integration`, proving the daemon/selector/health/storage/RPC path
  does not depend on Mihomo.

## 7. TASK §16 acceptance — line by line

| Acceptance item | Result | Evidence |
|---|---|---|
| `go build ./cmd/kurcld ./cmd/kurctctl`, `go test ./...`, `go vet ./...`, `go test -race ./...` pass; platform limits documented | **PASS** | §2 (exit 0 on current tree); Linux/systemd-only scope documented |
| Both binaries and a usable systemd user unit are installable | **PASS (install/unit/smoke); systemd-managed start not re-run** | §4: exactly 2 executables, unit 0644, `ExecStart` matches, fresh-home real-binary smoke; opt-in systemd test skipped by brief |
| Adding two subscriptions merges nodes; first triggers auto-connect without a manual command | **PASS** | `TestCompositionAutoConnectMergeStickyDisconnectRestart` (2 nodes / 2 subs, `CONNECTED` after first add) |
| Core abstraction replaceable by fake without changing daemon/selector/health/storage/UI; import boundaries enforced | **PASS** | `internal/archtest`, `internal/boundarytest`, fake-driven `tests/integration` |
| Actual Mihomo runs, exposes usable SOCKS5, supports tested VLESS XHTTP/Hysteria2; remote unverified clearly distinguished | **LIMITED / PARTIAL** | Real pinned v1.19.34 SOCKS5 + local Shadowsocks + reject/no-leak + reload PASS; VLESS XHTTP/Hysteria2 only `mihomo -t` schema validation; **remote runtime UNVERIFIED** (no endpoint/credentials configured) |
| Exactly three logical checks work; fallback-only success does not cause failover | **PASS** | `ProbeVPNConnect`/`ProbeFallbackConnect`/`ProbePing` only; `TestCheckerFallbackSuccessOnSameNodeIsDegraded`, `TestFallbackOnlySuccessKeepsActiveDegraded`, `TestCheckerDualFailureIsUnhealthyAndPingFailureIsNotZeroLatency` |
| Fastest healthy candidate wins; faster standby never preempts; failed nodes replaced; no auto-failback | **PASS** | `TestInitialConnectChoosesLowestLatencyAndStaysSticky`, `TestRepeatedDualFailureFailsOverAndDoesNotFailBack`, `TestAddingSubscriptionDoesNotPreemptHealthyActive` |
| Application traffic cannot leak directly when no usable node exists | **PASS at `4cc3367`** (was FAIL at `ca83c07` via R-7b) | Shared primitive `closeProduction`/`coreDefinitivelyStopped`: only `core.StateStopped` is definitive; `TestFailClosedEmptyAcrossCoreStates` (every state + `Status` error, reject/stop success/failure) and `TestDisconnectFailClosedAcrossCoreStates` pass. Historical R-3/R-3b/R-7/R-7b all closed (`4209a73`, `802832b`, `ca83c07`, `4cc3367`). |
| CLI and real Bubble Tea/Bubbles TUI can connect simultaneously; closing either does not disconnect the proxy | **PASS at RPC/model level; real PTY not run** | `TestMultipleEventClientsAreIndependent`, `TestEventReplayMultipleClientsGapAndCancellation`, `TestQuitOnlyExitsUIIssuesNoDisconnect`; no simultaneous real PTY TUI+CLI session |
| Restart restores automatic connectivity or persisted explicit disconnect; stopping the unit terminates the child core | **PASS (core lifecycle); unit stop not run; disconnect fail-closed branch is R-3** | `TestCompositionAutoConnectMergeStickyDisconnectRestart` (persisted disconnect end-to-end), `TestCoreCrashRecoveryRestoresDesiredState`, `TestExplicitDisconnectSurvivesRestart`, `TestCompositionBoundedShutdownNoOrphans`, real Mihomo `Stop` in opt-in integration. The fake-core disconnect path does not exercise a `core.Status` error, so R-3 is not covered by this row. |

TUI mandatory components are genuinely integrated: direct imports of
`charm.land/bubbles/v2/{table,textinput,viewport,spinner,progress,help,key}`,
`bubbletea/v2` and `lipgloss/v2`; `TestComponentsAreRealBubblesInstances` and
the model tests passed.

**Acceptance is NOT PASS at this historical checkpoint.** The table above is the
per-item state at HEAD `d2f0e8a`. At that snapshot the fail-closed row was FAIL
(R-3; then R-3b at `4d7a463`, R-7b at `ca83c07`). **At the current checkpoint
`4cc3367` the fail-closed row is PASS** (R-7b closed; §0.4). Historical note:
the daemon re-review has since finalized R-7b CLOSED, so acceptance is **ACCEPT**
at `4cc3367` (§0.5); this paragraph records the d2f0e8a-era qualification only.

## 8. Remaining limits / findings

1. **Remote VLESS XHTTP / Hysteria2 interoperability is unverified.** No
   remote endpoint environment variable or credentials are configured in this
   environment. Only local pinned-`mihomo -t` schema validation and local
   Shadowsocks end-to-end were exercised. This is the explicitly allowed
   distinction, not a passing remote claim.
2. **Real PTY TUI + CLI simultaneous session not run.** TUI behavior is
   verified through model/update/view tests with the controlled fake RPC
   client, plus multi-client daemon/RPC tests; no real terminal session was
   driven end-to-end.
3. **systemd-managed fresh-home startup not re-run here.** The opt-in
   `TestSystemdFreshHomeStartup` was skipped because it uses
   `systemd-run`/`systemctl`. Install layout, sandbox directives and a direct
   real-binary fresh-home smoke passed; the Stage 7 report contains a prior
   manual smoke.
4. **README UDP wording is inaccurate (documentation defect, non-blocking for
   the TCP MVP).** `README.md` lines 399–401 say “nodes requesting `udp: true`
   are rejected”, but the pinned adapter accepts and renders `udp: true` for
   supported protocols (e.g. Shadowsocks/VLESS) while the SOCKS5 listener still
   does **not** advertise UDP ASSOCIATE (`listener.udp=false`,
   `udpAssociate=false`). The listener-level TCP-only claim is correct; the
   “rejected” sentence should be corrected.
5. **Verified core path is only `/tmp/opencode/kurcl-stage2/mihomo`.** The
   system `/usr/bin/mihomo` is v1.19.3 and unverified; the daemon correctly
   fails closed for it. Do not treat that binary as the pinned core.
6. **Concurrent review artifacts.** `docs/reports/stage-4-rereview.md` and
   other untracked review reports are present/being produced by other workers.
   They are not implementation files and were excluded from the stable export
   gates. A temporary `zz_shutdown_review_test.go` appeared and was removed
   during verification; it was not in the final gate run.
7. **Fail-closed counterexamples all closed.** R-3 (`4209a73`), R-3b
   (`802832b`), R-7/R-6 (`ca83c07`), **R-7b (`4cc3367`, shared
   `coreDefinitivelyStopped`/`closeProduction` primitive)**, M-1b
   (`e567495`/`ca81046`). Only `core.StateStopped` is definitive; empty-pool and
   disconnect paths reject/stop across every state. Matrix tests pass (§0.4).
8. **Reviews / acceptance (current).** Stage 7 re-review PASSES its scope
   (`docs/reports/stage-7-rereview.md`); the architecture closure re-review at
   `4cc3367` is **ACCEPT** (no blocking IDs); the daemon scoped re-review
   (`docs/reports/stage-4-rereview.md`) has finalized **R-7b CLOSED with no
   remaining blocker**. **Acceptance is ACCEPT at code snapshot `4cc3367`**
   (§0.5); the reports/ledger commit is bookkeeping. Truthful limits remain
   (restart-only config apply; unverified remote protocols; no UDP ASSOCIATE).

## 9. Log index

All under `/tmp/opencode/kurcl-final-verify-2026-12-06/logs/`:

| Log | Content |
|---|---|
| `00-git-state.log` | initial HEAD, branch, status, tracked diff |
| `01-build.log` | `go build ./cmd/kurcld ./cmd/kurctctl` |
| `02-modverify.log` | `go mod verify` |
| `03-test.log` | first `go test -count=1 -timeout 180s ./...` |
| `04-vet.log` | `go vet ./...` |
| `05-race.log` | first `go test -race -count=1 -timeout 240s ./...` |
| `06-build-binaries.log` | `make build-binaries` |
| `07-install.log` | `make install DESTDIR=… PREFIX=/opt/kurcl`, perms, `ExecStart` |
| `08-mihomo-optin.log` | opt-in pinned Mihomo integration |
| `09-mihomo-optin-race.log` | opt-in pinned Mihomo integration (`-race`) |
| `10-mihomo-skiplist.log` | opt-in skip list without `MIHOMO_BINARY` |
| `11-protogen.log` | isolated `make generate` reproducibility |
| `12-acceptance-focused.log` | verbose acceptance packages (149 PASS, 1 SKIP, 0 FAIL) |
| `13-git-state-after.log` | status after first gate run (concurrent artifacts noted) |
| `14-head-export-gates.log` | stable `git archive HEAD` gate cross-check |
| `15-freshhome-smoke.log` | real `kurcld` fresh-home smoke + SIGTERM |
| `16-final-current-gates.log` | **final current-tree gates (primary evidence)** |

Latest checkpoint (`4d7a463`) logs under
`/tmp/opencode/kurcl-final-verify-2026-12-06/r2-logs/`:

| Log | Content |
|---|---|
| `00-snapshot.log` | HEAD `4d7a463`, branch, empty tracked diff, untracked list |
| `01-build-test-vet.log` | build/test/vet on the worktree (exit 0) |
| `02-race-modverify.log` | `-race` + `go mod verify` (exit 0) |
| `03-build-binaries-install.log` | `make build-binaries`, `make install`, perms, `ExecStart` |
| `04-protogen.log` | isolated `make generate` reproducibility (13 files identical) |
| `05-mihomo-optin.log` | opt-in v1.19.34 non-race pass + focused startup/negative-control |
| `06-mihomo-optin-race.log` | opt-in `-race`: full-package flake + focused pass |
| `07-mihomo-race-repro.log` | 3x full-package `-race` repro (404 group race) |
| `08-mihomo-nonrace-repro.log` | 3x full-package non-race repro |
| `09-mihomo-race-5x.log` | 5x `-race` summary: 2 pass / 3 fail |
| `10-focused-fix-regressions.log` | R-3/R-1/R-2/R-4/I-1 + CLI sanitize + TUI resync pass |
| `11-head-export-gates.log` | immutable `git archive HEAD` gate cross-check |
| `12-clean-head-exitcodes.log` | first export run: transient disk-quota failure |
| `13-clean-head-exitcodes-rerun.log` | re-run: all exit 0 (environmental flake confirmed) |
| `14-default-skiplist.log` | 9 skips (8 opt-in Mihomo + systemd), 0 failures |

No credentials, tokens, subscription URLs or secret values are included in
this report. The only paths/hashes shown are local build/verification
artifacts.
