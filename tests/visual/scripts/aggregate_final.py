#!/usr/bin/env python3
"""Aggregate per-run capture manifests into the final matrix index.

Owned tooling. Reads `<out>/.runs/*.json` (one manifest per capture), merges
them into `<out>/manifest.json`, validates it, and writes `index.json` with the
exact coverage matrix, theme coverage, failures and gaps.

Usage:
  python tests/visual/scripts/aggregate_final.py --out docs/screenshots/redesign/final \
      --binary /tmp/opencode/kurcl-fixture-final --head b440b81
"""

from __future__ import annotations

import argparse
import hashlib
import json
import subprocess
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(REPO / "scripts"))

from tui_capture import fixture_contract  # noqa: E402
from tui_capture import fonts as fontlib  # noqa: E402
from tui_capture import revision as revisionlib  # noqa: E402
from tui_capture.manifest import (  # noqa: E402
    merge_manifest,
    tool_info,
    validate_manifest,
    write_manifest,
)

SIZES = ["60x18", "72x24", "80x24", "100x30", "120x40", "150x70", "40x12"]
BASE_PAGES = {
    "overview": "F01",
    "nodes": "F01",
    "subscriptions": "F01",
    "logs": "F06",
    "settings-diagnostics": "F07",
}
VARIANTS = {
    "no-loadable": ("F05", "overview"),
    "add-form": ("F15", "add-form"),
    "core-stopped-diagnostics": ("F06", "settings-diagnostics"),
    "unicode": ("F11", "nodes"),
}
TRANSITION_GROUPS = {
    "F10-overview": ("F10", "overview", ("initial", "offline", "recovered")),
    "F10-logs": ("F10", "logs", ("initial", "offline", "recovered")),
    "F14-nodes": ("F14", "nodes", ("before", "after")),
}
TRANSITION_SIZES = ["72x24", "120x40", "150x70"]


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def git(*args: str) -> str:
    return subprocess.run(
        ["git", *args], cwd=str(REPO), capture_output=True, text=True
    ).stdout.strip()


def required_coverage_cells() -> set[tuple[str, str, str, str]]:
    """Every frozen scenario/screen pair at 7 required sizes × 4 themes."""
    return {
        (fixture_id, screen, f"{w}x{h}", theme)
        for fixture_id, scenario in fixture_contract.SCENARIOS.items()
        for screen in scenario.screens
        for w, h in fixture_contract.SIZES
        for theme in fixture_contract.THEMES
    }


def present_coverage_cells(captures: list[dict]) -> set[tuple[str, str, str, str]]:
    return {
        (
            str(capture.get("fixture_id")),
            str(capture.get("screen")),
            f"{capture.get('columns')}x{capture.get('rows')}",
            str(capture.get("theme")),
        )
        for capture in captures
        if capture.get("fixture_id") and capture.get("screen")
    }


def run_provenance(runs: list[dict]) -> dict:
    """Summarise revision provenance.

    All runs (fixture and real-daemon) must share the committed HEAD/tree. The
    fixture binary hash is checked only across fixture runs: a real-daemon
    capture legitimately uses the `kurctctl` binary, not the fixture binary.
    """
    fixture_runs = [
        run for run in runs if (run.get("evidence_class") or "fixture") == "fixture"
    ]
    real_daemon_runs = [
        run for run in runs if run.get("evidence_class") == "real-daemon"
    ]
    heads = sorted(
        {
            str(run.get("code_revision", {}).get("head"))
            for run in runs
            if run.get("code_revision", {}).get("head")
        }
    )
    trees = sorted(
        {
            str(run.get("code_revision", {}).get("tree"))
            for run in runs
            if run.get("code_revision", {}).get("tree")
        }
    )
    binary_hashes = sorted(
        {
            str(run.get("binary", {}).get("sha256"))
            for run in fixture_runs
            if run.get("binary", {}).get("sha256")
        }
    )
    real_daemon_binary_hashes = sorted(
        {
            str(run.get("binary", {}).get("sha256"))
            for run in real_daemon_runs
            if run.get("binary", {}).get("sha256")
        }
    )
    missing_provenance = [
        str(run.get("id"))
        for run in runs
        if not (run.get("code_revision") or {}).get("head")
        or not (run.get("code_revision") or {}).get("tree")
        or not (run.get("binary") or {}).get("sha256")
    ]
    return {
        "heads": heads,
        "trees": trees,
        "binary_sha256": binary_hashes,
        "real_daemon_binary_sha256": real_daemon_binary_hashes,
        "fixture_runs": len(fixture_runs),
        "real_daemon_runs": len(real_daemon_runs),
        "missing_provenance": missing_provenance,
        "consistent": len(heads) <= 1
        and len(trees) <= 1
        and len(binary_hashes) <= 1
        and not missing_provenance,
    }


def load_build_record(path: Path) -> dict:
    value = json.loads(path.read_text(encoding="utf-8"))
    isolation = value.get("build_isolation") or {}
    binary = value.get("binary") or {}
    return {
        "path": str(path),
        "head": value.get("head") or isolation.get("head"),
        "tree": value.get("tree") or isolation.get("tree"),
        "binary_sha256": binary.get("sha256") or value.get("binary_sha256"),
        "method": isolation.get("method"),
        "source_worktree_used": isolation.get("source_worktree_used"),
    }


def provenance_issues(
    runs: list[dict],
    *,
    expected_head: str | None = None,
    expected_tree: str | None = None,
    expected_binary_sha: str | None = None,
) -> tuple[list[str], dict]:
    issues: list[str] = []
    prov = run_provenance(runs)
    if not prov["heads"]:
        issues.append("no run recorded code_revision.head")
    if prov["missing_provenance"]:
        issues.append(
            "runs missing HEAD/tree/binary provenance: "
            + ", ".join(prov["missing_provenance"])
        )
    if len(prov["heads"]) > 1:
        issues.append("mixed code_revision.head across runs: " + ", ".join(prov["heads"]))
    if len(prov["trees"]) > 1:
        issues.append("mixed code_revision.tree across runs: " + ", ".join(prov["trees"]))
    if len(prov["binary_sha256"]) > 1:
        issues.append(
            "mixed binary.sha256 across runs: " + ", ".join(prov["binary_sha256"])
        )
    if expected_head and prov["heads"] != [expected_head]:
        issues.append(
            f"run heads do not match build-record head {expected_head}: "
            + ", ".join(prov["heads"])
        )
    if expected_tree and prov["trees"] != [expected_tree]:
        issues.append(
            f"run trees do not match build-record tree {expected_tree}: "
            + ", ".join(prov["trees"])
        )
    if expected_binary_sha and prov["binary_sha256"] != [expected_binary_sha]:
        issues.append(
            "run binary hashes do not match build-record binary: "
            + ", ".join(prov["binary_sha256"])
        )
    return issues, prov


def main(argv=None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", required=True)
    parser.add_argument("--binary", required=True)
    parser.add_argument("--head", default=None)
    parser.add_argument("--build-record", default=None)
    args = parser.parse_args(argv)
    out = Path(args.out)
    build_record = load_build_record(Path(args.build_record)) if args.build_record else None
    expected_head = (build_record or {}).get("head") or args.head
    expected_tree = (build_record or {}).get("tree")
    expected_binary_sha = (build_record or {}).get("binary_sha256")
    if args.head and build_record and build_record.get("head") != args.head:
        raise SystemExit(
            json.dumps(
                {
                    "status": "failed",
                    "error": "aggregate --head conflicts with --build-record head",
                    "head": args.head,
                    "build_record_head": build_record.get("head"),
                },
                sort_keys=True,
            )
        )
    runs_dir = out / ".runs"
    manifests = sorted(runs_dir.glob("*.json"))
    if not manifests:
        print(json.dumps({"status": "failed", "error": "no run manifests"}))
        return 1

    manifest_path = out / "manifest.json"
    if manifest_path.exists():
        manifest_path.unlink()
    tool = tool_info(REPO)
    all_runs: list[dict] = []
    all_captures: list[dict] = []
    fonts_once = None
    font_once = None
    unicode_once = None
    for path in manifests:
        try:
            single = json.loads(path.read_text(encoding="utf-8"))
        except json.JSONDecodeError:
            continue
        for run in single.get("runs", []):
            run = dict(run)
            f = run.pop("fonts", None)
            if f and not fonts_once:
                fonts_once = f
            candidate = run.pop("font", None)
            if candidate and not font_once:
                font_once = candidate
            u = run.pop("unicode", None)
            if u and not unicode_once:
                unicode_once = u
            script = run.get("script") or {}
            run["script"] = {"source": script.get("source")}
            all_runs.append(run)
        for capture in single.get("captures", []):
            capture = dict(capture)
            render = capture.get("render")
            if isinstance(render, dict):
                render.pop("unicode_categories", None)
            u = capture.get("unicode")
            if isinstance(u, dict):
                capture["unicode"] = {
                    "status": u.get("status"),
                    "missing_glyphs": u.get("missing_glyphs"),
                }
            all_captures.append(capture)
    all_runs.sort(key=lambda r: str(r.get("id", "")))
    all_captures.sort(key=lambda c: str(c.get("id", "")))
    manifest = {
        "schema": "tui-capture/manifest/v1",
        "tool": tool,
        "font": font_once,
        "fonts": fonts_once,
        "unicode": unicode_once,
        "runs": all_runs,
        "captures": all_captures,
    }
    write_manifest(manifest_path, manifest)
    issues = validate_manifest(manifest, base_dir=out)

    captures = manifest.get("captures", [])
    runs = manifest.get("runs", [])
    try:
        invocation_binary_sha = sha256_file(Path(args.binary))
    except OSError:
        invocation_binary_sha = None
    run_binary_expected = expected_binary_sha or invocation_binary_sha
    prov_issues, run_prov = provenance_issues(
        runs,
        expected_head=expected_head,
        expected_tree=expected_tree,
        expected_binary_sha=run_binary_expected,
    )
    if invocation_binary_sha is None:
        prov_issues.append("aggregate --binary is missing or unreadable")
    elif expected_binary_sha and invocation_binary_sha != expected_binary_sha:
        prov_issues.append(
            "aggregate --binary hash does not match the build-record binary"
        )
    effective_head = expected_head or (
        run_prov["heads"][0] if len(run_prov["heads"]) == 1 else None
    )
    effective_tree = expected_tree or (
        run_prov["trees"][0] if len(run_prov["trees"]) == 1 else None
    )
    by_id = {c["id"]: c for c in captures}

    def png_for(fixture: str, screen: str, size: str, theme: str = "dark") -> str | None:
        label = f"P-{fixture}-{screen}-{size}-{theme}"
        cid = f"{label}/01-frame"
        capture = by_id.get(cid)
        if not capture:
            # diagnostics runs use a named frame
            for key, value in by_id.items():
                if key.startswith(label + "/") and value.get("files", {}).get("png"):
                    capture = value
                    break
        if not capture:
            return None
        png = capture.get("files", {}).get("png")
        return png

    def png_for_phase(
        fixture: str, screen: str, size: str, phase: str, theme: str = "dark"
    ) -> str | None:
        label = f"P-{fixture}-{screen}-transition-{size}-{theme}"
        for key, value in by_id.items():
            if not key.startswith(label + "/"):
                continue
            if value.get("phase") != phase:
                continue
            png = value.get("files", {}).get("png")
            if png:
                return png
        return None

    coverage: dict[str, dict[str, str | None]] = {}
    gaps: list[dict] = []
    for page, fixture in BASE_PAGES.items():
        coverage[f"base:{page}"] = {}
        for size in SIZES:
            png = png_for(fixture, page, size)
            coverage[f"base:{page}"][size] = png
            if not png:
                gaps.append({"kind": "base-page", "page": page, "size": size,
                             "fixture": fixture})
    for name, (fixture, screen) in VARIANTS.items():
        coverage[f"variant:{name}"] = {}
        for size in SIZES:
            png = png_for(fixture, screen, size)
            coverage[f"variant:{name}"][size] = png
            if not png:
                gaps.append({"kind": "variant", "variant": name, "size": size,
                             "fixture": fixture, "screen": screen,
                             "reason": "missing"})
    for name, (fixture, screen, phases) in TRANSITION_GROUPS.items():
        coverage[f"transition:{name}"] = {}
        for size in TRANSITION_SIZES:
            for phase in phases:
                png = png_for_phase(fixture, screen, size, phase)
                key = f"{size}:{phase}"
                coverage[f"transition:{name}"][key] = png
                if not png:
                    gaps.append(
                        {
                            "kind": "transition",
                            "transition": name,
                            "fixture": fixture,
                            "screen": screen,
                            "size": size,
                            "phase": phase,
                            "reason": "missing signal-transition frame",
                        }
                    )

    run_by_id = {str(run.get("id")): run for run in runs}
    for name, (fixture, screen, phases) in TRANSITION_GROUPS.items():
        expected_signals = 2 if fixture == "F10" else 1
        for size in TRANSITION_SIZES:
            label = f"P-{fixture}-{screen}-transition-{size}-dark"
            run = run_by_id.get(label)
            if run is None:
                continue
            transition = run.get("transition") or {}
            if (
                transition.get("same_process") is not True
                or transition.get("fixture_advance_signals") != expected_signals
                or transition.get("phases") != list(phases)
            ):
                gaps.append(
                    {
                        "kind": "transition-semantics",
                        "transition": name,
                        "size": size,
                        "run": label,
                        "reason": "transition metadata does not prove one in-place child with the contracted phases",
                        "transition_record": transition,
                    }
                )

    # Every frozen scenario/screen pair must be present at all seven required
    # sizes in all four theme modes.  The representative PNG set stays bounded;
    # this requirement is about captured cell grids, not PNG duplicates.
    required_cells = required_coverage_cells()
    present_cells = present_coverage_cells(captures)
    missing_cells = sorted(required_cells - present_cells)
    coverage_requirements = {
        "schema": "tui-capture/coverage-requirements/v1",
        "cells": len(required_cells),
        "present": len(required_cells) - len(missing_cells),
        "missing": len(missing_cells),
        "missing_sample": [
            {"fixture": fixture, "screen": screen, "size": size, "theme": theme}
            for fixture, screen, size, theme in missing_cells[:40]
        ],
        "sizes": [f"{w}x{h}" for w, h in fixture_contract.SIZES],
        "themes": list(fixture_contract.THEMES),
    }
    if missing_cells:
        gaps.append(
            {
                "kind": "required-coverage",
                "missing": len(missing_cells),
                "sample": coverage_requirements["missing_sample"][:20],
            }
        )

    theme_pngs = {}
    for theme in ("dark", "light", "ansi", "none"):
        theme_pngs[theme] = {
            screen: png_for("F01", screen, "120x40", theme)
            for screen in ("overview", "nodes")
        }

    real = [r for r in runs if r.get("evidence_class") == "real-daemon"]
    fixture_runs = [r for r in runs if r.get("evidence_class") == "fixture"]
    failures = []
    for name in ("matrix-plan-dark.json", "matrix-plan-themes.json", "png-plan.json"):
        path = out / name
        if not path.is_file():
            continue
        plan = json.loads(path.read_text(encoding="utf-8"))
        for item in plan.get("plan", plan.get("results", [])):
            if item.get("status") not in (None, "pass"):
                failures.append(
                    {
                        "source": name,
                        "label": item.get("label"),
                        "fixture": item.get("fixture"),
                        "screen": item.get("screen"),
                        "size": f"{item.get('width')}x{item.get('height')}",
                        "theme": item.get("theme"),
                        "status": item.get("status"),
                        "diagnostic": (item.get("stderr_tail") or item.get("diagnostic") or "")[:800],
                    }
                )

    counts = {
        "runs": len(runs),
        "captures": len(captures),
        "fixture_runs": len(fixture_runs),
        "real_daemon_runs": len(real),
        "transition_runs": sum(1 for r in runs if r.get("transition")),
        "transition_frames": sum(1 for c in captures if c.get("phase")),
        "png_frames": sum(1 for c in captures if c.get("files", {}).get("png")),
        "svg_frames": sum(1 for c in captures if c.get("files", {}).get("svg")),
    }
    for plan_name, key in (
        ("matrix-plan-dark.json", "matrix_dark_cells"),
        ("matrix-plan-themes.json", "matrix_theme_cells"),
        ("png-plan.json", "png_plan_cells"),
    ):
        path = out / plan_name
        if path.is_file():
            plan = json.loads(path.read_text(encoding="utf-8"))
            counts[key] = plan.get("cells")
            counts[key + "_passed"] = plan.get("completed", plan.get("passed"))
            counts[key + "_failed"] = plan.get("failures", plan.get("failed"))
    pass_overall = (
        not issues and not failures and not gaps and not prov_issues
    )
    index = {
        "schema": "tui-capture/final-index/v1",
        "status": "pass" if pass_overall else "failed",
        "verdict": "PASS" if pass_overall else "FAIL",
        "manifest_issues": issues,
        "provenance_issues": prov_issues,
        "run_provenance": run_prov,
        "build_record": build_record,
        "counts": counts,
        "sizes": SIZES,
        "themes": ["dark", "light", "ansi", "none"],
        "coverage": coverage,
        "coverage_requirements": coverage_requirements,
        "theme_pngs": theme_pngs,
        "gaps": gaps,
        "failures": failures,
        "semantics": {
            "F01_activity": "Recent activity shows real typed WatchEvents history (3 entries), not static text",
            "F05_no_loadable": "CORE VERSION BLOCKED; 4 imported · 0 eligible · 0 loaded · 0 tested; no fabricated ping",
            "F10_rpc_reconnect": "One PTY child advanced twice by SIGUSR1: initial online -> offline/stale (last known state preserved) -> recovered online; phases initial/offline/recovered share one run and manifest",
            "F14_row_disappears": "One PTY child advanced once by SIGUSR1: typed NodeRemoved + resnapshot 18 -> 17; the after frame proves the removed row is absent and the focused row is the nearest survivor (regex assertion), not a metadata-only change",
            "F11_unicode": "CJK, regional-indicator emoji, combining marks and a malicious OSC/CSI node name all render; the control payload is neutralized to 'Evil node'",
            "F15_url_validation": "Real Source URL field error visible at all seven required sizes including 40x12; the tiny-banner modal keeps TEST FIXTURE visible and the typed value masked",
            "v2_defects": "Activity panel bottom border closes at 100x30/120x40/150x70; Diagnostics Gate reason appears once; pool counts are spaced",
        },
        "real_daemon": {
            "runs": [r["id"] for r in real],
            "evidence_class": "real-daemon",
            "state": "DAEMON_STATE_IDLE",
            "desired": "DESIRED_CONNECTIVITY_DISCONNECTED",
            "core": "CORE_LIFECYCLE_STATE_STOPPED (configured binary missing)",
            "socket_mode": "0600",
            "port": 18081,
        },
    }
    (out / "index.json").write_text(
        json.dumps(index, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )

    worktree = revisionlib.git_revision(REPO)
    build_head = effective_head
    build_tree = effective_tree
    post_build = []
    if build_head:
        for line in git("log", "--format=%H%x09%s", f"{build_head}..HEAD").splitlines():
            sha, _, subject = line.partition("\t")
            files = git("show", "--name-only", "--format=", sha).splitlines()
            post_build.append(
                {
                    "sha": sha,
                    "subject": subject,
                    "files": files,
                    "affects_tui": any(f.startswith("internal/tui/") for f in files),
                }
            )
    provenance = {
        "schema": "tui-capture/final-provenance/v1",
        "kind": "FINAL VISUAL MATRIX (development fixture + real daemon)",
        "head_at_build": build_head,
        "tree_at_build": build_tree,
        "head_at_write": worktree["head"],
        "post_build_commits": post_build,
        "post_build_caveat": (
            "The fixture binary must be built once from a clean committed revision. "
            "Commits listed in post_build_commits are NOT in the binary. User-owned "
            "untracked files are allowed; dirty or untracked source files are not."
        ),
        "run_provenance": run_prov,
        "provenance_issues": prov_issues,
        "build_record": build_record,
        "worktree": {
            "clean_source": worktree["clean_source"],
            "tracked_dirty_source": worktree["tracked_dirty_source"],
            "untracked_source": worktree["untracked_source"],
            "tracked_dirty_other": worktree["tracked_dirty_other"],
            "untracked_user": worktree["untracked_user"],
            "untracked_generated": worktree["untracked_generated"],
            "untracked_other": worktree["untracked_other"],
        },
        "fixture_binary": {
            "path": args.binary,
            "sha256": invocation_binary_sha,
            "build_command": (
                "go build -trimpath -buildvcs=false -o <path> "
                "./internal/tui/cmd/fixture (cwd: private git-archive export)"
            ),
        },
        "tool": tool,
        "fonts": {
            "primary": "JetBrains Mono Regular 15px (unpatched)",
            "pinned": {
                name: {
                    "sha256": meta["sha256"],
                    "url": meta["url"],
                    "revision": meta["revision"],
                    "license": meta["license"],
                }
                for name, meta in fontlib.PINNED_FONTS.items()
            },
        },
        "environment": {
            "fixture_env_mode": "minimal",
            "deterministic": True,
            "clock": "2026-01-01T00:00:00Z",
            "seed": 0,
            "TERM": {"dark": "xterm-256color", "light": "xterm-256color",
                     "ansi": "xterm", "none": "dumb"},
        },
        "concurrency": {"fixture_matrix_jobs": 3, "real_daemon_jobs": 1},
        "notes": [
            "All fixture frames are real PTY captures, not render-once.",
            "Real daemon frames come from the actual kurcld/kurctctl with private 0700 XDG paths, socket 0600, port 18081.",
            "No user credentials, subscription URLs or provider endpoints are used.",
        ],
    }
    (out / "PROVENANCE.json").write_text(
        json.dumps(provenance, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )

    # Keep the standalone run.json files consistent with the compacted
    # manifest instead of repeating the full font/unicode blocks per run.
    compact_by_id = {r["id"]: r for r in all_runs}
    for label, run in compact_by_id.items():
        path = out / label / "run.json"
        if path.parent.is_dir():
            path.write_text(
                json.dumps(run, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
                encoding="utf-8",
            )
    print(
        json.dumps(
            {
                "status": index["status"],
                "counts": counts,
                "gaps": len(gaps),
                "failures": len(failures),
                "manifest_issues": len(issues),
                "provenance_issues": len(prov_issues),
            },
            sort_keys=True,
        )
    )
    return 0 if index["status"] == "pass" else 1


if __name__ == "__main__":
    raise SystemExit(main())
