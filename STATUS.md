# Kurcl project status

**As of:** 2026-12-06 18:47 UTC  
**Repository HEAD:** `7062dd2`  
**Latest source change:** `6152e03` (the visual-matrix commit `7062dd2` changed evidence/assets, not product code)  
**Overall status:** working implementation; **full TUI visual acceptance is not complete**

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

Commands were run directly on this tree at the timestamp above, with
`TMPDIR=/tmp/opencode/k` to keep Unix-socket paths within limits.

| Command | Result |
|---|---|
| `go build ./cmd/kurcld ./cmd/kurctctl` | **PASS** (exit 0) |
| `go test -count=1 -timeout 240s ./...` | **PASS** (all packages, exit 0) |
| `go vet ./...` | **PASS** (exit 0) |
| `go test -race -count=1 -timeout 300s ./...` | **PASS** (all packages, exit 0) |

The passing run includes the two currently untracked regression tests
`internal/tui/detail_age_refresh_test.go` and
`internal/tui/viewmodel/project_extended_test.go`. They are real tests, not
probes, and must be committed by their owner before the tree is complete.

Earlier evidence additionally includes:

- Pinned Mihomo v1.19.34 integration tests, local Shadowsocks AEAD, fail-closed
  startup/restart with a legacy cache, reload/listener changes and Hysteria2
  correct-pin/wrong-pin QUIC tests.
- Established installation, versioned migrations, proto generation and
  systemd user-unit checks from `docs/reports/final-verification.md` and
  `docs/reports/stage-7-rereview.md`.
- Real isolated-daemon PTY captures with concurrent `kurctctl status --json`,
  a clean TUI quit and clean daemon SIGTERM.

## 3. TUI visual acceptance — incomplete

The final real-PTY matrix is recorded in
`docs/screenshots/redesign/final/`. Its own verdict is
`PASS_WITH_DOCUMENTED_DEFECT`: **506 of 507 captures passed**.

| Block | Planned | Passed | Failed |
|---|---:|---:|---:|
| Frozen dark matrix (31 scenario/screen pairs × 11 sizes) | 341 | 340 | 1 |
| Theme matrix (31 pairs × 120×40 × light/ANSI/no-color) | 93 | 93 | 0 |
| Representative PNG plan | 70 | 70 | 0 |
| Real daemon | 3 | 3 | 0 |
| **Total** | **507** | **506** | **1** |

Open visual-evidence gaps:

1. **F15 add-form at 40×12 is a capture-contract failure.** The form itself is
   visible and usable in its fullscreen modal, but the fixture banner is hidden,
   so the capture tool correctly rejects the frame as evidence. The frozen
   capture contract needs an explicit decision for fullscreen overlays, or the
   overlay must retain a visible fixture banner.
2. **F10 only captures the offline/stale phase.** The fixture never simulates
   the reconnect-to-online transition required by scenario F10.
3. **F14 captures the initial 18-node pool.** The actual row-disappearance
   transition is only exercised by headless tests, not by a live PTY capture.
4. **The capture binary is not HEAD-exact.** It was built at `b440b81` with six
   dirty files; `15bc4f3`, `1556aef`, `a468956` and `6152e03` landed afterward.
   A HEAD-exact recapture is required before final visual sign-off.
5. The PNGs have not been accepted by the human reviewer as the final visual
   deliverable. Passing cell-bound/metadata checks is not the same as visual
   approval.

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
- `TUI_SPEC.md`, `docs/redesign/reviews/`, and the root `fixture` build artifact
  are untracked. `fixture` is a 24 MB local ELF binary and should not be
  committed. The review artifacts and permanent regression tests should be
  committed separately by their owners.
- The wider Mihomo adapter accepts only pinned v1.19.34. Other versions are
  reported as version-blocked with the detected version and reason rather than
  being silently treated as unsupported.

## 5. Remaining work, in priority order

1. **Resolve the F15 40×12 fixture-banner/capture contract** without faking the
   overlay or weakening provenance.
2. **Implement live F10 reconnect and F14 row-disappearance fixtures/scripts**
   and capture their intended final states.
3. **Rebuild from the final HEAD and rerun the full required matrix** (7 sizes,
   119/120/95/96 boundaries, all themes, representative PNGs and real daemon).
   Then have the human reviewer inspect the images.
4. **Commit the two untracked permanent regression tests** and the review
   artifacts; do not commit the `fixture` binary or `TUI_SPEC.md` without the
   user's decision.
5. Rerun final project gates on the committed tree: build, full tests, vet,
   race, `go mod verify`, isolated proto regeneration, staged installation and
   verified pinned-Mihomo integration.
6. Confirm any remaining optional limitations with the user, especially remote
   protocol credentials and the certificate-pin mismatch on the supplied HY2
   endpoint.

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

GOCACHE=/tmp/opencode/tui-capture-build/cache \
GOTMPDIR=/tmp/opencode/tui-capture-build/tmp GOFLAGS=-mod=readonly \
  go build -trimpath -o /tmp/opencode/kurcl-fixture-final ./internal/tui/cmd/fixture

TOOL=/tmp/opencode/tui-capture-venv/bin/python
OUT=docs/screenshots/redesign/final

$TOOL scripts/tui-capture smoke-fixtures --out /tmp/opencode/final/smoke \
  --size 80x24 -- /tmp/opencode/kurcl-fixture-final

$TOOL scripts/tui-capture validate --manifest $OUT/manifest.json --check-files
```

The exact matrix and real-daemon capture commands are in
`docs/screenshots/redesign/final/README.md` §7.
