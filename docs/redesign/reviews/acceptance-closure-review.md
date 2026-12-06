# Acceptance closure review

Reviewer: independent `wf-reviewer`, session
`ses_db30efb93ffeedJ9oVDlqpYoIC`.
Reviewed range: `378d1e1..64ce6e6`. Verdict: **CHANGES_REQUIRED**.
The reviewer had read-only tools and did not execute checks; architect-run
checks are recorded separately in `docs/redesign/progress.md`.

## Blocking finding

`tests/visual/scripts/build_fixture_revision.py:68–109` checks cleanliness but
builds in the live repository. Ignored Go source or an untracked `go.work` can
affect the binary without changing the recorded committed head/tree.

Required correction: export the recorded commit using `git archive`, build in
that isolated export, retain dirty-source refusal, and test the isolation.
No checkout/reset of the user's worktree. Preserve head/tree, binary SHA-256
and evidence class in capture manifests.

## Inspected without blocking findings

- F10 phase-derived client errors, real root reconnect and resnapshot.
- F14 typed event, 18→17 resnapshot, cursor survival, no selection side effect.
- Fixture-only signal handler, bounded streams and cancellation.
- Tiny fixture banner, modal field/mask/Cancel/Esc/Ctrl+C, production path unchanged.
- F05 blocked versus incompatible counts and outcome-based check-reason styling.
- Permanent regression tests; compact manifest provenance retains required fields.

Optional observations: assert validation text in the tiny root regression;
pass the build-record revision explicitly to aggregation rather than infer
head-at-build from current HEAD.

Final screenshots were not reviewed or accepted. C4 remains blocked on the
provenance correction and independent re-review.

## Round 2 — APPROVED

Exact reviewed revision: `c8cf4128eff61bdf4326c75ce5e4dfd8b29dc7e4`.
The same independent reviewer inspected the finding, fix and affected regression
tests. The archive-isolated build blocker is closed; no blocking defect remains
in the scoped implementation/tooling review.

Build and version commands execute in a private export of the exact recorded
commit, with safe archive extraction and explicit Go module/environment flags.
Failed builds cannot retain stale build records. The record retains source
head/tree, archive digest and binary SHA-256. Aggregation uses the build record
and rejects missing/mixed source or fixture-binary provenance; real-daemon
captures may have their own binary with matching source revision.

The reviewer could not execute commands in its read-only session.
The architect independently ran the Python visual-tool suite at this revision:
**117 passed**. No Go production source changed during this fix.

This approval unlocks C4; it does not approve screenshots not yet regenerated.
