# Endpoint diagnostics and routing acceptance

Accepted by the architect, 2026-12-07.

Product source: `f68208645492e51a33a104f7dc9ff1b3b78f9e98`.
Final fixture evidence: `e61b548`; subsequent acceptance/documentation edits
do not change product source.

## Delivered

- Actual bounded curl, daemon/RPC/CLI streaming and cancellable `D` modal:
  direct website tests on endpoint-IP HTTPS 443 and HTTP 80, precise stages,
  timings, sanitized transcript and any-status HTTP response semantics.
  Website checks never mark a failed proxy tunnel healthy.
- Richer semantic terminal colors, including ANSI and no-color behavior.
- Persistent sticky/single/round-robin intent, mode chooser on Overview and
  Settings Selection, configured/effective/apply-state projection and separate
  pin/member markers. Missing draft pins block apply rather than retarget.
- Live balanced provider membership with no automatic config reload/restart.
  Unloaded desired nodes remain explicitly deferred; automatic retries cannot
  inherit explicit-connect lifecycle permission. Failed member shrink rejects
  production instead of restoring invalid members; empty membership is honest.

## Review and verification

Independent scoped reviews approved curl security/bounds, daemon diagnostic
integration, TUI transcript sanitization, neutral/core routing and transactional
reload rollback, persistent daemon policy/recovery (`b3fb8a6`) and stable-ID
mode UI (`be627b9`). Reviewers had read-only access and could not execute shell
tests; the architect executed the checks below directly.

Final copy-only correction `f682086` was found during PNG inspection: single
mode must not say automatic failover is enabled. Its regression failed before
the change; full TUI normal/race tests passed afterward. Final integrated
checks ran against this product source:

| Check | Result |
|---|---|
| Build both executables | PASS |
| `go test -count=1 -timeout 240s ./...` | PASS |
| `go test -race -count=1 -timeout 300s ./...` | PASS |
| `go vet ./...`; `go mod verify` | PASS |
| Pinned Mihomo v1.19.34 full adapter race suite | PASS |
| Isolated `git archive f682086` protobuf regeneration | Identical |
| Isolated staged install, both versions, file modes, unit ExecStart | PASS |
| Python visual-tool tests | 117 PASS |

Mihomo archive SHA-256:
`223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc`.
Focused recovery tests also passed 20 race-enabled repetitions before the
copy-only correction. No installed host service was activated.

## Visual evidence

[Index and reproduction](../screenshots/endpoint-routing/README.md):
18 real fixture-PTY runs, 65 PNG/text/ANSI frames, one source/binary hash.
Manifest validation with `--check-files` returned no issues. All runs exited
normally without timeout and restored termios.

The architect directly inspected final PNGs for:

- Single and round-robin Overview with truthful mode-specific footers.
- Applied single mode at 40×12 and diagnostic output at 40×12 no-color.
- Light-theme diagnostic output and both 443/80 outcomes.
- Balanced Settings Selection with configured/effective routing.
- F14 removal transition preserving the drafted alternative node ID.

Earlier inspection also covered chooser, Nodes pin markers and disconnected
inactive intent. Final captures were regenerated after the footer correction.
At 40×12 some labels/footer text are necessarily clipped; required modal state
and diagnostic scheme summaries remain visible and content scrolls.

These are visibly labelled **TEST FIXTURE**, not live-network evidence.
Actual local daemon→RPC→curl behavior is covered by integration tests; pinned
local Mihomo tests cover live provider updates/distribution and surviving
established streams. No successful private remote tunnel is claimed.

## Intentional limits

Curl must be installed for direct diagnostics. A successful website response
does not validate REALITY, ALPN, tunnel credentials or certificate pins.
Single mode never falls back to another node. In single/balancer mode, stopped
core recovery and loading deferred nodes require explicit user action; no
policy retry silently restarts/reconfigures it.

No push, deployment, remote credential test or certificate-pin bypass occurred.
User-owned `TUI_SPEC.md` and `fixture` were preserved.
