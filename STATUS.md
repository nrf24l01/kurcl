# Kurcl project status

**As of:** 2026-12-07

**Released:** `v0.1.1` — <https://github.com/nrf24l01/kurcl/releases/tag/v0.1.1>
(initial `v0.1.0`; linux/amd64 and linux/arm64 archives with SHA-256 checksums,
built by GitHub Actions after the full test, race and pinned-Mihomo gates).
`v0.1.1` adds the late-health-observation fix for removed nodes. Repository and
module path: `github.com/nrf24l01/kurcl`.

**Accepted product-source revision:** `f682086` (endpoint diagnostics and routing).
Independent component reviews cover the implementation through `b3fb8a6` and
`be627b9`; `f682086` is the architect's tested mode-footer wording correction.

**Overall status:** implemented, independently code-reviewed and architect-accepted.
`v0.1.1` predates the in-app Mihomo installer and full settings editor; both are
on `master` and will ship in the next release.
Latest feature evidence: `e61b548`; acceptance:
`docs/reports/endpoint-routing-acceptance.md`.
Previous redesign evidence remains `b0ca091`, with its separate acceptance at
`docs/redesign/ACCEPTANCE.md`.

## In-app Mihomo install and editable settings — 2026-12-07

- `kurctctl core install-mihomo` (and **`I`** on Settings) downloads the pinned
  Mihomo v1.19.34 archive, verifies its SHA-256 and `-v` output, and installs
  only the binary, by default to `~/.local/bin/mihomo`. It never edits
  `core.binary`, starts a core or restarts the daemon. An existing matching
  binary short-circuits without network; a different one is refused unless
  `--force`.
- **`e` on Settings** lists every configuration key (daemon, core, SOCKS5,
  selector, health checks, subscriptions, logging) with its type, and edits one
  value at a time through the typed `ConfigService.Update` RPC. The candidate is
  validated as a whole, saved atomically with 0600 permissions, and reported as
  `RESTART_REQUIRED` when it differs from the running daemon; the UI never
  claims a saved edit is live. `kurctctl config settings` lists keys and values;
  `kurctctl config set key=value` saves them with optional revision CAS.
- Secrets stay redacted in every view and the redaction placeholder is rejected
  as an edit, so it can never be persisted as a real secret.
- Verified end-to-end against a real daemon: list, multi-key save, on-disk
  values, revision-conflict rejection, invalid-value rejection, on-disk
  projection after save, and a real pinned download + re-install short-circuit.
  Full normal and race suites, `go vet` and `go mod verify` pass.

## Endpoint diagnostics and routing — accepted 2026-12-07

- Actual daemon-side curl tests the SNI/Host website against endpoint IPs on
  HTTPS 443 and HTTP 80; `D` in Nodes and `nodes diagnose` expose stages,
  timings and sanitized output. DIRECT website responses never change tunnel
  health. Strict website system-CA checks do not replace tunnel security.
- Sticky, persistent single pin and verified-member round-robin are visible
  and editable through `m` and `routing show/set`; policy intent persists.
- Policy and balanced membership updates never implicitly reload/restart the
  core. Deferred/unloaded members need explicit core reconfiguration; stopped
  single/balancer cores require explicit connect/restart. Disconnected policy
  edits remain inactive. Pin drafts use stable IDs and never silently retarget.
- Independent security/lifecycle/UI reviews approved their scoped revisions.
  At final product source `f682086`, the architect ran build, full normal/race
  tests, vet, module verification, pinned Mihomo v1.19.34 race integration,
  isolated proto regeneration, staged install and 117 visual-tool tests: PASS.
- Final evidence: 18 real fixture-PTY runs, 65 frames, manifest/file validation
  PASS; architect inspected representative diagnostic, routing, compact,
  no-color/light, Settings and F14 pin-transition PNGs. These are explicitly
  synthetic fixtures, not proof of a remote live tunnel. No deployment.

The older sections below describe the independently accepted redesign baseline,
including its revision-specific verification and wider capture matrix.

This document is the current status summary. It supersedes the earlier
"ACCEPT at `4cc3367`" wording in `docs/implementation-progress.md` for the
post-redesign TUI work; that earlier acceptance remains valid only as
historical baseline evidence for the pre-redesign implementation.

## 1. What is implemented

Kurcl is implemented as two Go executables:

- `kurcld` — the long-lived user daemon. It owns configuration, SQLite state,
  subscriptions, the core supervisor, health checks, sticky selection, the
  event/log/traffic stream and the managed SOCKS5 core.
- `kurctctl` — the Cobra CLI and Bubble Tea TUI. It uses the shared typed gRPC
  client over a private Unix socket and never reads the database, starts a core
  or renders core configuration directly.

The daemon/core boundary remains backend-neutral:

- `core.Core` contract, backend registry/factory, `core/fake` test backend and
  the Mihomo adapter.
- Domain packages (daemon, selector, health checks, storage, subscriptions,
  RPC, CLI, TUI) do not import the concrete Mihomo adapter. Import-boundary
  tests enforce this; composition is the only adapter-importing layer.
- The selector remains `sticky-lowest-latency`, with fail-closed production
  rejection, cooldowns and verified selection.

The TUI redesign replaced the old diagnostic text stack with:

- A shared application shell, semantic dark/light/ANSI/no-color themes,
  measured responsive layouts, contextual keymap/help, focus management and
  modal stack.
- Overview, Nodes, Subscriptions, Logs and Settings/Diagnostics pages with
  Bubbles tables, viewports, inputs, spinners/progress and `DataTable`
  semantics.
- Embedded Huh v2 forms for add/edit subscription, with masked URL input,
  explicit reveal, keep-secret edits, revision-conflict handling and recoverable
  errors. Forms no longer execute returned `tea.Cmd`s inside `Update`.
- Typed daemon projection for capability support vs runtime availability,
  per-check outcomes, node eligibility/load state, operations, subscription
  revisions, daemon log availability and traffic counters.

Hysteria2 certificate pinning is implemented as a distinct neutral
`CertificateSHA256` field. It is enforced independently of `insecure=1`;
malformed or explicitly empty pins are rejected rather than silently dropped.

## 2. Verification on the current working tree

Commands were run directly at reviewed revision `3060193`, with
`TMPDIR=/tmp/opencode/k` to keep Unix-socket paths within limits.

| Command | Result |
|---|---|
| `go build ./cmd/kurcld ./cmd/kurctctl` | **PASS** (exit 0) |
| `go test -count=1 -timeout 240s ./...` | **PASS** (all packages, exit 0) |
| `go vet ./...` | **PASS** (exit 0) |
| `go test -race -count=1 -timeout 300s ./...` | **PASS** (all packages, exit 0) |
| `go mod verify` | **PASS** |
| `MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo go test -race -count=1 -timeout 240s ./internal/core/mihomo` | **PASS**, verified v1.19.34 |
| Isolated `git archive 3060193` proto regeneration | **PASS**, identical committed bindings |
| Isolated staged `make install` | **PASS**, modes, both version commands and unit ExecStart verified; no host installation |
| Python visual-tool tests | **117 PASS** before corrected-source recapture |

The passing run includes the now-committed permanent regression tests
`internal/tui/detail_age_refresh_test.go` and
`internal/tui/viewmodel/project_extended_test.go`.
A fake-clock synchronization failure exposed during fresh race verification
was reproduced and fixed without changing production scheduler behavior:
`abf583d`; independent review approved; the target passed 1,000 race-enabled
repetitions and the final full race suite passed afterward.

Earlier evidence additionally includes:

- Pinned Mihomo v1.19.34 integration tests, local Shadowsocks AEAD, fail-closed
  startup/restart with a legacy cache, reload/listener changes and Hysteria2
  correct-pin/wrong-pin QUIC tests.
- Established installation, versioned migrations, proto generation and
  systemd user-unit checks from `docs/reports/final-verification.md` and
  `docs/reports/stage-7-rereview.md`.
- Real isolated-daemon PTY captures with concurrent `kurctctl status --json`,
  a clean TUI quit and clean daemon SIGTERM.

## 3. TUI visual acceptance

The old 506/507 evidence is superseded. F15 retains its in-terminal fixture
banner at 40×12 without weakening guards; F10 reconnects through the real root
loop; F14 removes a row through a typed event and resnapshot without selecting
a production node. Capture scripts prove both sides in one owned PTY process.
The fixture builder now exports a committed tree with `git archive`, and
aggregation rejects missing or mixed source/binary provenance.

The first regenerated matrix passed all 868 required size/theme cells and
496 boundary cells. Architect PNG inspection then found a real missing-core
traffic capability mismatch, fixed and independently approved in `3060193`.
The corrected-source recapture passed: 868/868 required cells, 496 boundary
cells, 78/78 PNG-plan cells, 24 transition frames and three real-daemon captures.
There are 96 PNGs and 1,460 frames overall; manifest validation reports zero
issues, and provenance agrees on `3060193`. The architect directly inspected
representative final PNGs, including the corrected real-daemon state.
See `docs/redesign/ACCEPTANCE.md` for the precise inspection scope and limits.

## 4. Known limitations and unverified items

- **Remote protocol interoperability is partly unverified.** VLESS XHTTP and
  Hysteria2 have parser/schema and local pinned-core coverage, but no complete
  remote credential-backed matrix. On the user-supplied Hysteria2 endpoint, the
  QUIC handshake reached the server and failed with a certificate-pin mismatch.
  The pin is enforced; it was not stripped, and the endpoint remains
  unverified/unusable until the provider pin or endpoint is corrected. No raw
  endpoint secrets are recorded in this repository.
- The user-supplied subscription was parsed as four VLESS/XHTTP nodes; bounded
  production-path checks succeeded for two and failed with TLS EOF/timeouts for
  two at that time. This is not a full remote interoperability claim.
- **Config reload is validate/restart-only.** The daemon reports
  `applied=false` and restart-required instead of hot-applying runtime changes.
- **SOCKS5 UDP ASSOCIATE is not implemented/advertised.** Per-node UDP flags
  are preserved for the backend; the client listener is TCP CONNECT only.
- Runtime pool capacity defaults to 128 nodes with a 512 hard adapter cap.
  Excess nodes remain visible with an actionable exclusion reason.
- REALITY `spx` and any provider `dialer-proxy` value are per-node
  incompatibilities for the current pinned Mihomo adapter, not silently
  dropped.
- The real-daemon capture is an idle/first-run case (configured core missing),
  not a screenshot of a live connected proxy.
- User-owned `TUI_SPEC.md` and the root `fixture` local ELF artifact are not
  included in implementation commits. No publishing or history rewrite is
  authorized by this delivery.
- The wider Mihomo adapter accepts only pinned v1.19.34. Other versions are
  reported as version-blocked with the detected version and reason rather than
  being silently treated as unsupported.

## 5. Remaining delivery gates and user decisions

1. No remaining implementation or visual-evidence blockers are known for this
   delivered redesign. User review of the screenshots is welcome but is not
   represented as already obtained.
2. Remote provider pin/endpoint correction remains a user/provider decision;
   the mismatching HY2 certificate is not bypassed.
3. Before any publishing, resolve the previously documented history/privacy
   decision concerning a certificate fingerprint replaced by synthetic data.
   No push, deployment or history rewrite has occurred.

## 6. Evidence links

- Current redesign design and contracts: `docs/redesign/`
- Implementation plan: `docs/superpowers/plans/2026-12-06-tui-redesign.md`
- Root review closure: `docs/redesign/reviews/root-review.md`
- API review: `docs/redesign/reviews/api-review.md`
- Subscription/forms review: `docs/redesign/reviews/subscriptions-review.md`
- Logs/Settings review: `docs/redesign/reviews/logs-settings-review.md`
- Foundation review: `docs/redesign/reviews/foundation-review.md`
- Hysteria2 security review: `docs/redesign/reviews/hysteria-review.md`
- Final visual matrix: `docs/screenshots/redesign/final/README.md`
- Baseline delivery and limitations: `docs/DELIVERY.md`
- Historical final verification: `docs/reports/final-verification.md`

## 7. Reproduction (current tooling)

```sh
scripts/tui-capture-setup
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture-fonts

TOOL=/tmp/opencode/tui-capture-venv/bin/python
OUT=docs/screenshots/redesign/final

$TOOL tests/visual/scripts/build_fixture_revision.py --repo . \
  --binary /tmp/opencode/kurcl-fixture-final --out /tmp/opencode/final-build

$TOOL scripts/tui-capture smoke-fixtures --out /tmp/opencode/final/smoke \
  --size 80x24 -- /tmp/opencode/kurcl-fixture-final

$TOOL scripts/tui-capture validate --manifest $OUT/manifest.json --check-files
```

The exact matrix, transitions, build-record aggregation and real-daemon capture
commands are in `docs/redesign/closure-capture.md` §5.
