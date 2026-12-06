# Stage 5 final review — gRPC server, shared client, CLI

Reviewed commits: `b873e25` (`fix(stage5): socket ownership, centralized
redaction, error/exit/stream edges`), the Stage 5 TUI wiring commit `b2a382e`,
and the final-minors commit `bceb3b7` (`fix(stage5): final review minors
R-2/R-3/R-4/R-5/P3-2`), against `docs/reports/stage-5.md`,
`docs/reports/stage-5-rereview.md` and `docs/reports/node-redaction.md`.
Review date: 2026-12-06.
Reviewer scope: Stage 5-owned paths only (`internal/rpc/**`, `pkg/client/**`,
`internal/cli/**`, `cmd/curclctl/**`, `internal/rpc/contract/**`) against TASK
§9, §11, §14. No implementation file was edited by this review; no subagents.
Stage 5 paths are clean in the working tree.

## Verdict

- **Spec compliance: PASS.** Every prior P1/P2 finding is fixed in code and is
  covered by a committed regression test. The centralized node-redaction
  re-review is fully satisfied.
- **Code quality: PASS.** The final-minors commit `bceb3b7` closes the last
  tracked items (P3-2/R-1 and hardening notes R-2..R-5); only two cosmetic nits
  remain and no defect was introduced. Stage 5 is accepted as complete.
- The missing real daemon composition is **not** a Stage 5 defect: the
  `contract` is implementable (`contract_test.go`) and the composition root is
  owned by Stage 4/7. `go build ./cmd/kurcld` currently fails in
  `internal/daemon` WIP (see "External state"), which is outside this scope.

## Verification (scoped, exact, no broad WIP tests)

```text
$ go build ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl
exit 0

$ go vet ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl
exit 0

$ go test -count=1 -timeout 120s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl
ok  internal/rpc           0.328s
ok  internal/rpc/contract  0.003s
?   internal/rpc/rpctest  [no test files]
ok  pkg/client             0.387s
ok  internal/cli           0.006s
ok  cmd/curclctl           0.004s

$ go test -race -count=1 -timeout 150s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl
ok  (all packages, race clean)

$ go test -count=20 -run TestConcurrentStartsOnlyOneOwnsSocket ./internal/rpc
ok  internal/rpc  0.084s
```

Targeted regression runs (all PASS): `TestSanitizeMessage` (auth/proxy/cookie/
set-cookie/multiline/api_key), `TestSanitizeMessageKeepsBenignText`,
`TestNodeDetailRedactionParityWithNodeRedacted` (query/session/fragment/ordinary
paths), `TestNodeDetailRedactsTransportPath`,
`TestCoreUnavailableIsNotDaemonUnavailable`, `TestStreamCloseCancelsBackend`,
`TestConcurrentStartsOnlyOneOwnsSocket`,
`TestStopDoesNotDeleteReplacementSocket`, `TestStopBoundedWithOpenStream`,
`TestStopContextIsBoundedWithoutCallerDeadline`,
`TestStopContextRespectsCallerDeadline`,
`TestServerSocketPrivacyLiveCollisionAndCleanup`,
`TestServerRemovesOnlyStaleSocket`, `TestServerRefusesSymlinkAndRegularFile`,
`TestServerRefusesSymlinkRuntimeDirectory`.

Import boundary:

```text
$ go list -deps ./internal/rpc ./internal/cli ./pkg/client \
    | grep -E 'core/mihomo|storage/sqlite|internal/app$|internal/daemon$|internal/supervisor$'
(empty — boundary intact)
$ go test ./internal/archtest ./internal/boundarytest   -> ok
$ go mod verify                                         -> all modules verified
```

Real exit codes (built binary, no `go run` masking):

```text
$ curclctl nodes show            -> 2
$ curclctl definitely-not-a-command -> 2
$ curclctl status --badflag      -> 2
$ curclctl status (no daemon)    -> 3 + systemctl hint
```

Primitive sanity outside the repo: `flock(LOCK_EX|LOCK_NB)` on two independent
`os.OpenFile` handles of the same path conflicts (second blocks), and the lock
is released on close, so there is no permanent stale lock. This is the exact
mechanism `acquireSocketLock` uses.

## Compliance matrix (requested checks)

| Check | Result | Evidence |
|---|---|---|
| flock held for server lifetime; concurrent starts serialized | **PASS** | `socket.go:58-66,97,103-117`; `ownership.lock` released only in `release()`. `server_test.go:207-287`; 20× stable. |
| No unlink of another live socket | **PASS** | Lock acquired before probe/unlink; a second daemon fails at `flock` with `ErrSocketInUse` before any unlink (`socket.go:123-144`). |
| No unlink of a replacement/foreign socket | **PASS** | `SetUnlinkOnClose(false)` right after listen (`socket.go:82-84`); `release()` unlinks only via `removeOwnedSocket` + `os.SameFile` + owner check (`socket.go:293-314`); `TestStopDoesNotDeleteReplacementSocket`. |
| `SetUnlinkOnClose(false)` | **PASS** | `socket.go:82`, before any close path. |
| Stale unlink re-validated | **PASS** | `os.SameFile(info, current)` immediately before remove (`socket.go:223-239`). |
| Lock file ownership / symlink safety | **PASS** | `Lstat` rejects symlink/non-regular and `O_NOFOLLOW` closes the open race; opened fd re-validated regular + current uid; `0600` via fd `chmod`; `0700` runtime dir enforced (`socket.go`). Tests: symlink/dir rejection, mode tightening, lock mode/ownership. |
| Whole auth-header redaction | **PASS** | `authHeaderPattern` redacts to end of line for Authorization/Proxy-Authorization/Cookie/Set-Cookie (`errors.go:55,72`); table tests. |
| Custom `Bearer` header via `Node.Redacted` parity | **PASS** | `nodeDetailToProto` serializes `value.Node.Redacted()` (`convert.go:334-343`); `mapHeaders`/`mapProtocolOptions` are pure copies; parity + leak test. |
| Typed core-unavailable, not daemon hint | **PASS** | Client returns `*RPCError` from attached detail; `codes.Unavailable` → `ErrDaemonUnavailable` only without detail (`client/errors.go:80-105`); CLI core hint, exit 4 (`cli.go:212-227,240-246`). |
| `Stream.Close` actually cancels | **PASS** | Each stream derives a cancelable child ctx; `recvStream.Close` cancels then `CloseSend` (`client.go:250-260,386-422,425-446`); `TestStreamCloseCancelsBackend`. |
| Missing positional args exit 2 | **PASS** | `positional()` wraps every `Args` (`cli.go:163-170`, all commands); `TestMissingPositionalArgumentExitsTwo`; binary-verified. |
| Long ops not capped at 10m | **PASS** | `streamingContext` (no deadline) for `nodes test`/`sub refresh`; `unaryContext` 3m for mutations, caller deadline honored (`cli.go:248-267`); context tests. |
| Bounded server `Stop` | **PASS** | `Config.StopTimeout` (5s default), `stopContext`, force `grpc.Stop` (`server.go:20-33,156-196`); bounded-stop tests. |
| Real TUI callback wired to `pkg/client.API` | **PASS** | `newRoot`/`newTUICallback` → `tui.Run(ctx, api)` (`cmd/curclctl/main.go`); `var _ Client = (*client.Client)(nil)` (`internal/tui/client.go:67`); build proves `client.API` satisfies `tui.Client`; `main_test.go`. |

## Prior finding disposition

| ID | Finding | Status |
|---|---|---|
| P1-1 | Socket probe/unlink/listen TOCTOU; two daemons started | **Resolved** — lifetime flock + SameFile re-validation; 12-way concurrent test, 20×. |
| P1-2 | `net.Listen` unlink-on-close deleted a replacement socket | **Resolved** — `SetUnlinkOnClose(false)` + lock-held SameFile removal; replacement test. |
| P1-3 | `sanitizeMessage` leaked auth-scheme tokens | **Resolved** — whole auth/cookie values redacted; table + benign-text tests. |
| P1-4 | Down core reported as daemon-unreachable | **Resolved** — structured detail preferred; core hint + exit 4. |
| P2-1 | 10-minute cap truncated batch test/refresh | **Resolved** — streaming vs unary contexts. |
| P2-2 | Missing positional args exited 1 | **Resolved** — exit 2, binary-verified. |
| P3-1 | `Stream.Close` was only `CloseSend` | **Resolved** — derived cancel context; backend-observed cancel. |
| P3-2 | `FieldError.Redacted` always `true` | **Resolved (minor)** — `bceb3b7` documents truthful "rejected value withheld" semantics and sets `RejectedValue: ""` explicitly (`errors.go`). No leak path exists. |
| P3-3 | WS/XHTTP path not redacted in node detail | **Resolved** — via `node.Redacted()` + warning; parity test. |
| P3-4 | `Stop` unbounded without caller deadline | **Resolved** — `StopTimeout`. |
| P3-5 | Nondeterministic log field order | **Resolved** — keys sorted (`cli/monitor.go`). |
| Re-review 1-4 | RPC must serialize `node.Redacted`, delete private helpers, add parity/leak tests | **Resolved** — all four acceptance criteria met; `grep` shows no `redactTransportPath`/`tokenLikePathSegment`/`safeHeaders`/`safeProtocolOptions`. |

## Minor closure (bceb3b7)

`bceb3b7` (`fix(stage5): final review minors`) addresses R-1/R-2/R-3/R-4/R-5 —
i.e. P3-2 plus the four hardening notes below — in four files only:
`internal/rpc/socket.go`, `internal/rpc/errors.go`, `internal/rpc/socket_test.go`,
`docs/reports/stage-5.md`. No refactor; accepted behavior preserved.

| ID | Original note | Disposition in `bceb3b7` |
|---|---|---|
| R-1 / P3-2 | `FieldError.Redacted` always `true` | **Resolved** — documented as "the rejected value was withheld" (never a sensitivity claim); `RejectedValue` set to `""` explicitly. `Redacted=true` with empty value is proto-intended. |
| R-2 | Lock opened without symlink rejection | **Resolved** — `Lstat` rejects symlink/non-regular with `ErrUnsafeSocketPath`, then `O_CREATE\|O_RDWR\|O_NOFOLLOW`; opened fd re-validated (regular, current uid); pre-existing wider mode tightened via `file.Chmod(0o600)` on the fd (path race avoided). |
| R-3 | `removeIfOwned` owner-only cleanup | **Resolved** — `prepareSocket` records the created socket `FileInfo`; `removeIfOwned(path, original)` now requires `os.SameFile` + same-owner Unix socket, symmetric with `removeOwnedSocket`. |
| R-4 | No lock mode/ownership test | **Resolved** — asserts lock is a current-uid regular file `0600`; plus `TestAcquireSocketLockRejectsSymlinkAndNonRegular` (symlink, dir) and `TestAcquireSocketLockTightensMode` (0644→0600). |
| R-5 | Space-separated auth scheme missed | **Resolved** — new `authSchemePattern` handles `Authorization Bearer <tok>` / `Proxy-Authorization Basic <b64>`; `authHeaderPattern` tightened to `[ \t]*[:=][^\r\n]*` so the name→separator match cannot cross a line and the value stays line-bounded; Cookie/Set-Cookie remain whole-value. |

Verification I ran on `bceb3b7` (scoped only):

```text
$ go build ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl   -> 0
$ go vet   ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl   -> 0
$ go test -count=1 ./internal/rpc/...                                              -> ok
```

Targeted new/changed tests all PASS: `TestPrepareSocketCreatesPrivateDirAndSocket`
(now lock assertions), `TestAcquireSocketLockRejectsSymlinkAndNonRegular`
(symlink + directory), `TestAcquireSocketLockTightensMode`,
`TestRemoveIfOwnedRequiresSameFile` (records original, swaps replacement, proves
the replacement survives, then removes on matching info), and the
`TestSanitizeMessage` additions (`authorization bearer no separator`,
`proxy authorization basic no separator`, `cookie boundary`); the benign-text
test still passes. Existing `TestConcurrentStartsOnlyOneOwnsSocket` and
`TestStopDoesNotDeleteReplacementSocket` remain green. Prior scoped/race evidence
from the worker is consistent and not contradicted.

### Introduced defects

**None found.** The four hardening changes are additive and preserve the
accepted semantics:

- `O_NOFOLLOW` closes the `Lstat`→`open` race; the `Lstat` pre-check gives
  `ErrUnsafeSocketPath` rather than a raw `ELOOP`, and the fd re-check means the
  decision is made on the opened file, not the path.
- Recording `createdInfo` before `chmod`/`verifySocket` is correct: `chmod` does
  not change the inode, so `SameFile` still matches the created socket, and a
  same-uid replacement is preserved.
- The auth regexes remain linear and line-bounded; no new catastrophic
  backtracking (both are simple `[^\r\n]*` / `[^\s,;]+` tails).

Two non-defect nits (no action required): (1) the R-2 comment "never widens" is
imprecise for a pre-existing `0400` lock (chmod to `0600` adds owner write; same
uid only), and (2) the `cookie boundary keeps suffix text` subtest name implies
suffix preservation but the whole line after `Cookie:` is redacted, which is the
intended conservative behavior.

## Historical notes (resolved above)

The findings below were raised in the first final-review pass and are kept for
traceability; each is resolved in `bceb3b7` as recorded in the closure table.

### R-1 — `FieldError.Redacted` is always `true` (prior P3-2)

`internal/rpc/errors.go` originally set `Redacted: true` on every field error
without documenting why. Since `RejectedValue` is never populated, there was no
leak, but the flag was semantically unexplained. Now documented and made
explicit.

### R-2 — Lock file is opened without symlink rejection (hardening)

`socket.go` originally used `os.OpenFile(lockPath, O_CREATE|O_RDWR, 0600)`,
which follows a symlink at `daemon.sock.lock`. The runtime dir is forced to
`0700`/current-owned and the opened file's owner was checked, so this was only
same-uid defense-in-depth, never cross-user escalation. Now `Lstat`-rejected and
opened with `O_NOFOLLOW`.

### R-3 — `removeIfOwned` error paths are owner-checked but not SameFile-guarded

Used only on `chmod`/`verifySocket` failure right after `net.Listen` while the
lock is held; it removed any same-owner Unix socket at the path. Now
`SameFile`-guarded against the recorded created socket.

### R-4 — No explicit lock-file mode/ownership regression test

Coverage gap only; code was correct. Now asserted.

### R-5 — Free-form sanitizer requires `:`/`=` after an auth keyword

Only affected unconventional free-form error/log text; structured headers were
already covered by `node.Redacted()`. Now covered by `authSchemePattern`.

## Coverage note

`sensitiveLogKey` (for free-form daemon log fields) duplicates the `internal/node`
token list. It is documented as a mirror and tested indirectly; there is no test
asserting the two lists stay in sync. Acceptable for now, but a shared exported
predicate would prevent drift.

## External state (not a Stage 5 defect)

- `go build ./cmd/kurcld` fails in `internal/daemon` (`s.setDesired`/
  `s.coreLogLoop` undefined). That package is concurrently owned WIP; the Stage 5
  packages and `cmd/curclctl` build and pass cleanly. The RPC `contract` is
  implementable (`contract_test.go`), so nothing in Stage 5 blocks completion.
- `tests/integration` and repository-wide `go test ./...` remain gated on that
  WIP; not re-run here by design.

## Bottom line

`b873e25` closes every must-fix finding from `docs/reports/stage-5-review.md`
and fully satisfies `docs/reports/stage-5-rereview.md`: socket ownership is an
exclusive, lifetime-held lock with unlink-on-close disabled and `SameFile`-
guarded removal; node redaction is centralized through `Node.Redacted()` with a
proven parity test; core-unavailable is a typed application error with the right
CLI hint; streams cancel on `Close`; usage errors exit 2; long operations have no
artificial CLI cap; and `Stop` is bounded.

`bceb3b7` closes the remaining minors (P3-2/R-1 and R-2..R-5) with a narrow,
additive change limited to `internal/rpc/socket.go`, `internal/rpc/errors.go`,
`internal/rpc/socket_test.go` and `docs/reports/stage-5.md`. The lock is now
`O_NOFOLLOW` with fd-level regular/owner validation and fd `chmod`, error-path
socket cleanup is `SameFile`-guarded, lock mode/ownership is tested, space-
separated auth headers are redacted with a bounded line-scoped pattern, and the
`FieldError.Redacted` semantics are documented. Scoped build/vet/test pass; the
concurrent-start and replacement-stop regressions remain green. **No defect was
introduced.** Stage 5 is accepted as complete; only two cosmetic nits (imprecise
"never widens" comment; a subtest name implying suffix preservation) remain,
with the `sensitiveLogKey` duplication as a low-priority maintainability note.
