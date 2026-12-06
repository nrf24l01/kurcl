# Stage 7 Re-review — Composition, Deployment, Integration, Docs

Date: 2026-12-06
Commits reviewed: `7ce5f5c` (`fix(stage7): review remediation, safe reload,
deployment and traffic tests`) and `d2f0e8a` (`chore(stage7): ignore kurctctl
artifact and update ledger client path`). The later Stage 7 doc-only commit
`9affc31` (`docs(stage7): correct UDP limitation wording`) is noted where it
changes the README/test wording.
Scope: `internal/app/**`, `cmd/kurcld/**`, `deployments/**`, `Makefile`,
`README.md`, `tests/integration/**`, `docs/reports/stage-7.md`, and the
`api/proto/kurcl/v1/common.proto` comment change.
Method: full read of `TASK.md`, `docs/reports/stage-7.md`, the previous
`docs/reports/stage-7-review.md`, and both commit diffs; gates and targeted
reproductions run against an isolated `git archive` of `d2f0e8a` (the live tree
was concurrently edited by the Stage 4 worker and is not used for gate evidence).
No implementation file was modified and no subagents were used. Temporary repro
tests were created only in the isolated archive and removed.

## Verdict

- **Spec compliance: PASS for the named commits.** The prior P0 (fresh-install
  systemd startup) and P1 (truthful reload, docs) blockers are fixed and
  verified. The composition root remains thin, the fake backend is replaceable
  through the real daemon/RPC, and the reload contract is now truthful:
  restart-to-apply, `applied=false`, no write, no runtime mutation, registry
  validation before any write.
- **Code quality: PASS with minor residuals.** The remaining items are P2/P3
  hardening, documentation precision, and test-robustness notes, not blockers.
- **Remaining prior blockers: none at P0/P1.** The previously listed P2s are
  fixed, partially fixed, or explicitly documented as limitations. The still-open
  residuals are listed below and do not block Stage 7 acceptance at these
  commits.

`config reload` is intentionally **restart-only**: it validates and reports
`restart required` but never hot-applies or rewrites a divergent file. This is a
documented MVP limitation, not a claim of hot apply.

## Prior findings disposition

| Prior finding | Status | Evidence |
|---|---|---|
| P0-1 — fresh install fails under the unit (`ProtectHome=read-only`, ignored `ReadWritePaths`) | **FIXED** | Unit uses `ProtectSystem=full` and no `ProtectHome` (`deployments/systemd/kurcld.service:24-31`). `TestSystemdFreshHomeStartup` passes with a fresh home outside `/tmp`; the deterministic `TestFreshInstallCreatesPrivateState` passes by default. |
| P1-1 — `config reload` reports applied without applying; unknown backend can brick restart | **FIXED** | `internal/app/config.go:76-124` validates the registry before writing, never writes, returns `Applied=false` + `RestartRequired`, and leaves `cfgNow` unchanged. Tests: `TestReloadNoOpIsNotAppliedAndDoesNotReloadCore`, `TestReloadUnknownBackendIsRejectedWithoutPersisting`, `TestReloadRestartRequiredIsNotApplied`, `TestReloadOnDiskDriftReportsRestartRequiredAndShowsActive`, `TestReloadLoggingOnlyDoesNotReloadCore`. |
| P1-2 — README claimed live reload and wrong shutdown order | **FIXED** | `README.md:228-253` now states restart-to-apply, validation-only reload, no write on divergence, and active-config `config show`. Shutdown order matches the code (RPC → service/core → DB). |
| P2-1 — core runtime dir/socket not wired from `config.Paths` | **DOCUMENTED LIMITATION** | Core files remain under `$XDG_RUNTIME_DIR/kurcl/core/`; `config.Paths.CoreSocket` is dead. Now explicitly documented in `README.md:108-111` and `docs/reports/stage-7.md:191-193`. Functional, but a spec-layout deviation. |
| P2-2 — shutdown not bounded end-to-end | **PARTIALLY FIXED** | `Runtime.Stop` uses a 13s default below the unit's 15s (`internal/app/app.go:34-41,285-328`), RPC → service/core → DB order, DB closed only after service stop. Residual: the daemon's reject (3s) and core stop (6s) use detached contexts, so the app's 13s is not a strict total bound (see R-1). |
| P2-3 — core started before RPC socket ownership | **FIXED** | `Runtime.Start` calls `r.rpc.Start()` before `r.service.Start` (`internal/app/app.go:246-269`); `TestDuplicateStartDoesNotStartCore` proves a duplicate daemon never starts a second core. |
| P2-4 — `ensurePrivateDir` weaker than config/RPC helpers | **FIXED (with residual)** | `internal/app/app.go:350-376` now rejects symlinks and foreign owners and enforces 0700. It still chmods an existing directory (see R-4). |
| P2-5 — XDG/package install gaps | **PARTIALLY FIXED** | `Makefile:12-14` honors `XDG_CONFIG_HOME` for `UNIT_DIR`; unit no longer hardcodes read-only home. `DESTDIR` layout still places the unit under `$(DESTDIR)$(HOME)/.config/systemd/user`; documented via `UNIT_DIR` override. README install bullet still says `$(HOME)/.config/systemd/user` (R-5). |
| P2-6 — deployment tests were string-only | **FIXED** | `TestMakeInstallProducesCorrectLayout` runs real `make install` for explicit and default `PREFIX`, checks 0755/0644 and `ExecStart`; `TestFreshInstallCreatesPrivateState` checks private dirs/DB/socket; opt-in `TestSystemdFreshHomeStartup` exercises `systemd-run --user`. |
| P2-7 — report global-gate status stale | **FIXED (gates pass); report text stale (R-7)** | Full `go test ./...` and `go test -race ./...` pass in the isolated `d2f0e8a` archive. The report's `zz_rereview_test.go` caveat (`docs/reports/stage-7.md:164-168`) is now stale. |
| P2-8 — false subscription reload warning | **FIXED** | `restartRequiredReasons` now reports `subscription fetch/refresh` as restart-required (`internal/app/config.go:150-152`); no claim that new operations pick up changes. |
| P2-9 — idempotency/concurrency edges | **FIXED (with residual)** | `lifecycleMu` serializes `Start`/`Stop`; `startErr` preserves the first failure (`internal/app/app.go:81-89,246-269,285-328`). Caller deadline is not honored for the detached core stop (R-1). |
| P2-10 — dead/unused surface | **PARTIALLY FIXED** | `Runtime.cfg`/`ver`/`stopped` removed; `WriteSampleConfig` and `config.Paths.CoreSocket` remain unused (minor). |
| P2-11 — config dir not ensured by `app.New` | **FIXED** | `internal/app/app.go:126-137` ensures the config parent, data, state and runtime dirs. |
| P2-12 — RPC-failure path leaked the store | **FIXED** | `Start` closes the owned store on RPC/service start failure (`internal/app/app.go:250-261`). |
| P2-13 — RPC/DB shutdown race | **IMPROVED** | DB closes only after `service.Stop`; RPC is force-stopped after 4s (`internal/app/app.go:306-320`). A handler that ignores cancellation could still touch the store in theory (minor). |

## Compliance matrix

| Requirement | Result | Evidence |
|---|---|---|
| Thin composition root; no domain policy; only `cmd/kurcld` imports the concrete adapter | **PASS** | `internal/app` imports neutral packages; `cmd/kurcld/main.go:27` is the only non-adapter Mihomo import; `internal/archtest` and `internal/boundarytest` enforce it. |
| Fake backend replaceable through the real daemon/RPC | **PASS** | `tests/integration/composition_test.go` registers `internal/core/fake` and drives the real `app.Runtime`, gRPC server and `pkg/client`. |
| Real subscriptions, auto-connect, sticky selection, persisted disconnect | **PASS** | Composition tests cover first-sub auto-connect, merge without preemption, sticky active node, persisted disconnect and reconnect after restart. |
| `config reload` validates/applies or rolls back truthfully | **PASS (restart-only)** | `internal/app/config.go:76-124`; registry validated before write; `Applied=false`; no file write; no runtime mutation; no membership signal. Tests in `tests/integration/reload_test.go`. |
| Unknown backend cannot brick the next start | **PASS** | `Reload` rejects before writing (`internal/app/config.go:94-100`); `app.New` validates the registry before filesystem side effects (`internal/app/app.go:115-120`); `TestReloadUnknownBackendIsRejectedWithoutPersisting`. |
| No-op reload does not reload the core | **PASS** | `Reload` returns "unchanged" and `daemon.ReloadConfig` signals only when `Applied && MembershipChanged` (`internal/daemon/config_ops.go:59-61`); `TestReloadNoOpIsNotAppliedAndDoesNotReloadCore`. |
| `GetConfig` drift warning; active config shown | **PASS** | `internal/app/config.go:29-68`; `TestReloadOnDiskDriftReportsRestartRequiredAndShowsActive`, `TestViewWarnsWhenDiskDiffers`. |
| Node capacity/exclusions visible | **PASS** | `internal/app/convert.go:18-37`, `internal/daemon/reconcile.go:280-311`; capacity test polls the exclusion warning. |
| Incompatible nodes visible | **PASS** | `internal/daemon/status.go:213-230` exposes `Supports` reasons; nodes remain stored. |
| Traffic bytes are deltas end-to-end; proto/TUI contract | **PASS** | `core.TrafficSample` counters pass through `internal/app/convert.go` and `internal/rpc/convert.go`; proto comment (`api/proto/kurcl/v1/common.proto:277-280`); `TestTrafficMonitorPreservesDeltasEndToEnd` drives the real daemon + gRPC + client with the test-only fake core (no real Mihomo traffic stream is asserted here). |
| systemd unit rootless, hardened, fresh-home-safe | **PASS (tradeoff)** | `ProtectSystem=full`, no `ProtectHome`, `NoNewPrivileges`, `PrivateTmp`, `RestrictSUIDSGID`, `UMask=0077`, `KillMode=control-group`, `TimeoutStopSec=15s`; `TestSystemdUnitIsRootlessAndHardened`. Home remains accessible (R-8). |
| Install PREFIX/DESTDIR/ExecStart/permissions | **PASS** | `make install` produced 0755 binaries, 0644 unit, matching `ExecStart` for explicit and default `PREFIX`; no downloads. |
| Shutdown: RPC → core → DB, 13s < 15s | **PASS (with R-1 caveat)** | `internal/app/app.go:285-328`; measured 6s with a 20s-blocking core and 9s with a slow RPC stream + 3s reject + 6s core stop; `TestCompositionBoundedShutdownNoOrphans`. |
| RPC ownership before core start; duplicate does not start a core | **PASS** | `internal/app/app.go:246-269`; `TestDuplicateStartDoesNotStartCore`. |
| Client exact `kurctctl`; no alias | **PASS** | `cmd/kurctctl`, `internal/cli/cli.go:94`, `Makefile:51,84`, `.gitignore`, README note; `TestBinaryNameIsKurctctl`; old name only in historical docs/explicit note. |
| Fresh FS/install tests actual default pass | **PASS** | `TestFreshInstallCreatesPrivateState` and `TestMakeInstallProducesCorrectLayout` pass by default (not `-short`). |
| Real user systemd fresh-namespace opt-in | **PASS when runnable; explicit caveat** | `TestSystemdFreshHomeStartup` skips by default. Passes with `KURCLD_BINARY` and `TMPDIR` outside `/tmp`; fails with `TMPDIR=/tmp/kt` because `PrivateTmp=yes` hides the temp home (R-2). |
| No fake/hardcoded data in production | **PASS** | No `fake`, `mock`, demo URIs or random traffic in `internal/app`/`cmd/kurcld`; fake is test-only. |
| Truthful docs/limitations | **PASS** | README restart-only reload, UDP wording (`9affc31`), unverified remote interop, node cap, core runtime path. Minor doc drift in R-5/R-7. |

## Evidence

### Gates at `d2f0e8a` (isolated archive)

Environment: Go 1.27.4; module `go 1.26.0`; short `TMPDIR=/tmp/kt` for Unix
socket path limits.

```text
$ go build ./...                                             exit 0
$ go vet ./...                                               exit 0
$ go build ./cmd/kurcld ./cmd/kurctctl                       exit 0
$ TMPDIR=/tmp/kt go test -count=1 -timeout 900s ./...        all packages ok
$ TMPDIR=/tmp/kt go test -race -count=1 -timeout 1200s ./... all packages ok
```

The live working tree was mid-WIP for the Stage 4 daemon worker during this
review and was not used for gate evidence; the Stage 7 paths at `d2f0e8a` are
unchanged in the named commits.

### Targeted Stage 7 tests (all PASS)

```text
TestSystemdUnitIsRootlessAndHardened
TestMakeInstallProducesCorrectLayout/{explicit-prefix,default-prefix}
TestReadmeDocumentsTruthfulLimitations
TestFreshInstallCreatesPrivateState
TestDuplicateStartDoesNotStartCore
TestReloadNoOpIsNotAppliedAndDoesNotReloadCore
TestReloadUnknownBackendIsRejectedWithoutPersisting
TestReloadRestartRequiredIsNotApplied
TestReloadOnDiskDriftReportsRestartRequiredAndShowsActive
TestReloadLoggingOnlyDoesNotReloadCore
TestReloadMissingFileIsRejected
TestTrafficMonitorPreservesDeltasEndToEnd
```

### Install

`make install` for `PREFIX=/opt/kurcl` and for the default `PREFIX` produced
0755 `kurcld`/`kurctctl`, a 0644 unit, and `ExecStart` matching the installed
binary path. `DESTDIR` was honored.

### Fresh-home systemd (opt-in)

- Passes when the binary and temp home are visible inside the unit:
  `KURCL_SYSTEMD_TEST=1 KURCLD_BINARY=/home/.../kurcld-review TMPDIR=/home/.../tmpkd go test -run TestSystemdFreshHomeStartup ./tests/integration/` → PASS.
- Fails with the report's short `TMPDIR=/tmp/kt`: `PrivateTmp=yes` gives the
  unit a private `/tmp`, so the temp home and a binary placed under `/tmp` are
  not visible. The daemon logs show it did start and create config/RPC inside
  its private namespace; the host test path never appears. This is a test-harness
  limitation, not a product failure.
- `TestFreshInstallCreatesPrivateState` is the deterministic default half and
  passes without systemd.

### Shutdown measurements (targeted, temporary repro)

- Core `Stop` blocking 20s: `Runtime.Stop` returns in ~6s (the core stop budget
  expired, so `Stop` returned a bounded error) — under the unit's 15s.
- Slow RPC stream + 3s selector reject + 6s core stop: ~9s.
- Normal fake core: `TestCompositionBoundedShutdownNoOrphans` asserts <10s.

## Remaining P2/P3 residuals (not blockers)

1. **R-1 — the app's 13s deadline is not a strict total shutdown bound.**
   `internal/app/app.go:293-320` uses one `stopCtx` (13s) for RPC drain and the
   daemon service's goroutine wait, but `internal/daemon/service.go:318-325`
   uses detached contexts for `sel.Invalidate` (selector `RejectTimeout` 3s,
   `internal/selector/config.go:48`) and `core.Stop` (6s). Realistic worst-case
   is 4s RPC + 3s reject + 6s core = 13s, leaving 2s before the unit's 15s
   `TimeoutStopSec`; a slow daemon `wg.Wait` could still exceed 15s and hit
   systemd SIGKILL before the DB closes. A caller-supplied `Stop(ctx)` deadline
   is likewise not applied to the detached core stop. Consider deriving the
   reject/core-stop budgets from the remaining `stopCtx` and documenting the
   arithmetic.
2. **R-2 — the opt-in systemd test is not robust to `TMPDIR` under `/tmp` and to
   a binary under `/tmp`.** `tests/integration/deploy_test.go:232-300` sets
   `PrivateTmp=yes` and uses `t.TempDir()`; with the recommended short
   `TMPDIR=/tmp/kt` the temp home is hidden. The test also needs `KURCLD_BINARY`
   outside `/tmp`. Document this, or create the temp home outside `/tmp` and
   place the binary outside `/tmp` in the test. It is skipped by default, so the
   default gates are unaffected.
3. **R-3 — core runtime layout is a documented spec deviation.**
   `config.Paths.CoreSocket` (`internal/config/paths.go:17,67`) is dead; the
   Mihomo adapter uses `$XDG_RUNTIME_DIR/kurcl/core/core.sock` via
   `DefaultRuntimeDir()` (`internal/core/mihomo/config.go:149-155`). README and
   the Stage 7 report now document this, so it is a known limitation, not a
   silent surprise.
4. **R-4 — `app.ensurePrivateDir` chmods an existing directory.**
   `internal/app/app.go:354-374` tightens any existing directory to 0700, unlike
   `config.ensurePrivateDir`, which only tightens a directory it just created.
   The `cmd/kurcld` path is guarded because `config.LoadOrCreate` refuses a
   shared parent first, but a direct `app.New` caller passing `ConfigFile:
   /tmp/x.yaml` (or `DataDir: /tmp`) could tighten `/tmp`. Reuse the config
   helper's "only tighten created dirs" rule.
5. **R-5 — README install bullet does not mention `XDG_CONFIG_HOME`.**
   `README.md:74-76` says `$(HOME)/.config/systemd/user/kurcld.service`, while
   `Makefile:12-14` honors `XDG_CONFIG_HOME`. Minor doc drift; the Makefile
   comment and the install target are correct.
6. **R-6 — stale "applies" comments.** `internal/daemon/config_ops.go:15,39`
   and `internal/app/rpc_adapters.go:243` still say reload "applies", while the
   implementation is restart-only validation. Also `internal/app/config.go:54-56`
   says the drift check is "without side effects", but `config.Load` may chmod
   the file to 0600. Comment-only.
7. **R-7 — the Stage 7 report's `zz_rereview_test.go` caveat is stale.**
   `docs/reports/stage-7.md:164-168` says `internal/daemon` fails an untracked
   re-review test; no such file exists at `d2f0e8a` and the full gates pass.
   Keep the report aligned with the committed tree.
8. **R-8 — `ProtectHome` is removed entirely.** The unit is rootless and keeps
   `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=full`, `RestrictSUIDSGID`,
   `UMask=0077`; home is fully accessible. This is the documented tradeoff that
   makes first-run XDG creation work. A stricter future variant
   (`ProtectHome=read-only` + `ConfigurationDirectory=`/`StateDirectory=` +
   a writable data path) was not adopted; note it as a hardening opportunity.
9. **R-9 — `TestMakeInstallProducesCorrectLayout` is not fully hermetic.**
   It builds `kurcld`/`kurctctl` into the repo root and runs `make clean` in
   cleanup (`tests/integration/deploy_test.go:147-151,162-176`). One full-suite
   run produced a transient `install: cannot stat 'kurcld'` in the
   `default-prefix` subtest; repeated targeted and full runs passed. Consider
   building into a temp `BINDIR` or making the test tolerate a shared build
   directory.
10. **R-10 — `TestSystemdUnitIsRootlessAndHardened` does not forbid
    `ProtectHome=yes`/`tmpfs`.** It forbids `ProtectHome=read-only` and
    `ProtectSystem=strict` (`tests/integration/deploy_test.go:90-106`), which is
    the regression that mattered, but a future `ProtectHome=yes` would also
    break fresh-home startup and pass this test.
11. **R-11 — `TestReloadRestartRequiredIsNotApplied` does not pre-create the
    config file**, so its "not written" assertion is weaker than it looks
    (`tests/integration/reload_test.go:94-123`). The on-disk drift test
    (`:128-166`) covers the preserve-file case; add the pre-created-file case
    for the replacement path.
12. **R-12 — `Runtime.Start` exposes the RPC socket before `service.Start`
    completes.** `Status` is safe (returns `STARTING`), but `Connect`/`Disconnect`
    can return `ErrNotRunning` in the small window before the service starts
    (`internal/app/app.go:250-255`). This is the deliberate cost of
    "RPC ownership before core start"; a bind-then-serve split would remove the
    window if desired.

## Remaining prior blockers

- **P0:** none.
- **P1:** none.
- **P2:** the prior P2 list is fixed, partially fixed, or explicitly documented.
  The residuals above (R-1..R-12) are quality/hardening/test-robustness items, not
  release blockers for Stage 7 at `7ce5f5c`/`d2f0e8a`.
- **Cross-stage:** MVP acceptance still depends on the concurrent Stage 4
  re-review and final global sign-off, as the Stage 7 report states. The live
  HEAD advanced to `4209a73` (`fix(stage4): resolve re-review R-1..R-5`) while
  this review ran; re-run the global gates on the final tree.

## Recommendation

Accept Stage 7 at `7ce5f5c`/`d2f0e8a` (with the `9affc31` README UDP wording
correction) as passing its scope. Before final MVP sign-off, address R-1 (make
the shutdown budget a true total bound or document the arithmetic), R-2 (make
the opt-in systemd test robust to `TMPDIR`/`PrivateTmp`), and R-4 (reuse the
config helper's directory rule), then re-run the global gates on the final tree.
