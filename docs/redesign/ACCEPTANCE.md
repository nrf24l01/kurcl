# TUI delivery acceptance — 2026-12-07

**Architect verdict: ACCEPTED for the implemented redesign.**
Product-source revision: `306019341a8a2cb276b1adf026f8d792402ff8b8`.
Evidence commit: `b0ca0912bfdc106246fe1921dc8067a4a1648d09`.
Subsequent acceptance-document commits do not change compiled source.

## Verification

The architect independently ran build, full normal tests, full race tests and
vet after the evidence commit; all passed. Python visual-tool tests: 117 passed.
Module verification, verified pinned-Mihomo v1.19.34 race integration, isolated
proto regeneration and staged install passed at the identical product source.
No host service was activated.

The architect independently validated the committed manifest with
`--check-files`: zero issues. Index assertions confirm PASS, zero gaps,
failures, manifest/provenance issues and one reviewed source revision.

- 868/868 required cells: 31 scenario/screen pairs × seven sizes × four themes.
- 496 additional breakpoint-boundary cells.
- 78/78 representative PNG-plan cells; 96 PNGs total, 54 SVGs.
- Nine transition runs / 24 frames; three real-daemon captures.
- 1,445 runs / 1,460 frames overall.

Fixture binary SHA-256:
`f73247875ef4bef2aae205be113f531e4ee1f5d246c866abe5c7f6feb540de80`.
It was built from an isolated committed archive. The real-daemon binaries were
built separately from the clean same-revision live tree; that distinction is
recorded, not represented as an archive build.

## Actual image inspection

This is architect image inspection, not a claim that the user approved every
PNG or that every one of the 96 PNGs was manually inspected.

The architect opened representative final PNGs directly:

- Real-daemon Overview and Diagnostics: missing-core traffic is unavailable
  with its version-detection reason; Diagnostics agrees on SUPPORTED/UNKNOWN.
- F10 Overview offline/recovered: cached state remains visible, RPC outage and
  disabled live actions are explicit, then normal connected controls return.
- F14 Nodes after removal: count is 17 and cursor is on the surviving alternate;
  detail and notice remain coherent.
- F15 40×12: in-terminal fixture banner, masked field, URL validation and
  Cancel/submit remain visible.
- Overview light/ANSI, Nodes no-color, dark Subscriptions and Logs;
  compact 60×18, wide 150×70 and Unicode Nodes at 72×24.

The previous missing-banner, static-transition, dirty-build and contradictory
traffic-state blockers are closed. Bounds/provenance checks cover the full
matrix; inspection checks representative appearance, not merely metadata.
Narrow layouts shorten labels and long explanatory text; Diagnostics/detail
views expose the underlying typed reasons.

## Scope and limits

The daemon/core boundary, sticky selection and fail-closed routing remain
unchanged. Fixture data is explicitly labelled and isolated from production.
Real-daemon evidence is idle/first-use with a missing core, **not** connected
remote-proxy evidence. Local pinned-core integrations provide separate runtime
proof; provider-wide remote interoperability is not claimed.

Config apply remains restart-required; SOCKS5 UDP ASSOCIATE is not implemented.
The supplied HY2 pin mismatch requires provider correction, not pin bypass.
No push, deployment or history rewrite is authorized. The previously documented
history/privacy decision must be resolved before publishing.
