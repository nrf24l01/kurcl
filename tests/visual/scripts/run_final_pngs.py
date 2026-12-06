#!/usr/bin/env python3
"""Run the representative PNG set for the final visual matrix.

Owned tooling. It only drives scripts/tui-capture; it never builds or edits
product code. Every frame is a real PTY capture of the fixture launcher.

Usage:
  python tests/visual/scripts/run_final_pngs.py --binary /tmp/opencode/kurcl-fixture-final \
      --out docs/screenshots/redesign/final --jobs 3
"""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
TOOL = REPO / "scripts" / "tui-capture"
sys.path.insert(0, str(REPO / "scripts"))
from tui_capture.fixture_contract import (  # noqa: E402
    TRANSITION_PHASES,
    TRANSITION_SCRIPTS,
    TRANSITION_SIZES,
)

SIZES = [
    (60, 18),
    (72, 24),
    (80, 24),
    (100, 30),
    (120, 40),
    (150, 70),
    (40, 12),
]
DIAG_SCRIPT = REPO / "tests" / "visual" / "scripts" / "settings-diagnostics.json"

# (label prefix, fixture, screen, extra required text, script, cells+svg)
GROUPS = [
    ("P-F01-overview", "F01", "overview", ["CONNECTED"], None, True),
    ("P-F01-nodes", "F01", "nodes", ["Nodes (18)"], None, True),
    ("P-F01-subscriptions", "F01", "subscriptions", ["Subscriptions (2)"], None, False),
    ("P-F06-logs", "F06", "logs", ["Logs"], None, False),
    ("P-F07-settings-diagnostics", "F07", "settings-diagnostics", ["Diagnostics"], DIAG_SCRIPT, False),
    ("P-F05-overview", "F05", "overview", ["NO AVAILABLE NODES"], None, False),
    (
        "P-F15-add-form",
        "F15",
        "add-form",
        ["http(s) URL"],
        REPO / "tests" / "visual" / "scripts" / "F15-add-form-close.json",
        False,
    ),
    ("P-F06-settings-diagnostics", "F06", "settings-diagnostics", ["Diagnostics"], DIAG_SCRIPT, False),
    ("P-F11-nodes", "F11", "nodes", ["Nodes (18)"], None, True),
]
THEME_GROUPS = [
    ("P-F01-overview", "F01", "overview", ["CONNECTED"]),
    ("P-F01-nodes", "F01", "nodes", ["Nodes (18)"]),
]
TRANSITION_GROUPS = [
    ("P-F10-overview-transition", "F10", "overview"),
    ("P-F10-logs-transition", "F10", "logs"),
    ("P-F14-nodes-transition", "F14", "nodes"),
]


def size_required(prefix: str, w: int, h: int) -> list[str]:
    req = ["TEST FIXTURE"]
    if w >= 100 and h >= 30 and "diagnostics" in prefix:
        req.append("Runtime")
    if "f11" in prefix.lower() and w >= 60:
        req.append("日本")
    return req


def build_plan() -> list[dict]:
    plan: list[dict] = []
    for prefix, fixture, screen, extra, script, rich in GROUPS:
        for w, h in SIZES:
            plan.append(
                {
                    "label": f"{prefix}-{w}x{h}-dark",
                    "fixture": fixture,
                    "screen": screen,
                    "width": w,
                    "height": h,
                    "theme": "dark",
                    "script": script,
                    "required": size_required(prefix, w, h) + extra,
                    "formats": "png,svg,cells,text,ansi" if rich else "png,text,ansi",
                }
            )
    for prefix, fixture, screen, extra in THEME_GROUPS:
        for theme in ("light", "ansi", "none"):
            plan.append(
                {
                    "label": f"{prefix}-120x40-{theme}",
                    "fixture": fixture,
                    "screen": screen,
                    "width": 120,
                    "height": 40,
                    "theme": theme,
                    "script": None,
                    "required": ["TEST FIXTURE"] + extra,
                    "formats": "png,svg,cells,text,ansi",
                }
            )
    for prefix, fixture, screen in TRANSITION_GROUPS:
        script = REPO / TRANSITION_SCRIPTS[(fixture, screen)]
        phases = list(TRANSITION_PHASES[fixture])
        for w, h in TRANSITION_SIZES:
            plan.append(
                {
                    "label": f"{prefix}-{w}x{h}-dark",
                    "fixture": fixture,
                    "screen": screen,
                    "width": w,
                    "height": h,
                    "theme": "dark",
                    "script": script,
                    "required": ["TEST FIXTURE"],
                    "phases": phases,
                    "formats": "png,svg,cells,text,ansi",
                }
            )
    return plan


def run_one(item: dict, out: Path, binary: str, timeout: int) -> dict:
    runs = out / ".runs"
    runs.mkdir(parents=True, exist_ok=True)
    cmd = [
        sys.executable,
        str(TOOL),
        "capture",
        "--out",
        str(out),
        "--label",
        item["label"],
        "--width",
        str(item["width"]),
        "--height",
        str(item["height"]),
        "--theme",
        item["theme"],
        "--fixture-id",
        item["fixture"],
        "--screen",
        item["screen"],
        "--deterministic",
        "--evidence",
        "fixture",
        "--env-mode",
        "minimal",
        "--formats",
        item["formats"],
        "--manifest",
        str(runs / f"{item['label']}.json"),
        "--no-append",
    ]
    for text in item["required"]:
        cmd.extend(["--require-text", text])
    if item["script"]:
        cmd.extend(["--script", str(item["script"])])
    cmd.extend(["--", binary])
    capture_ids: list[str] = []
    try:
        result = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
        code = result.returncode
        tail = (result.stderr or result.stdout)[-1500:]
        if code == 0:
            try:
                capture_ids = json.loads(result.stdout).get("captures", [])
            except json.JSONDecodeError:
                capture_ids = []
    except subprocess.TimeoutExpired:
        code = 124
        tail = f"timeout after {timeout}s"
    return {
        "label": item["label"],
        "fixture": item["fixture"],
        "screen": item["screen"],
        "width": item["width"],
        "height": item["height"],
        "theme": item["theme"],
        "required": item["required"],
        "phases": item.get("phases"),
        "script": str(item["script"]) if item["script"] else None,
        "captures": capture_ids,
        "frames": len(capture_ids),
        "returncode": code,
        "status": "pass" if code == 0 else "failed",
        "diagnostic": None if code == 0 else tail,
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", required=True)
    parser.add_argument("--out", required=True)
    parser.add_argument("--jobs", type=int, default=3)
    parser.add_argument("--timeout", type=int, default=120)
    args = parser.parse_args(argv)
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    plan = build_plan()
    jobs = max(1, min(4, args.jobs))
    results: list[dict] = []
    with ThreadPoolExecutor(max_workers=jobs) as pool:
        futures = {
            pool.submit(run_one, item, out, args.binary, args.timeout): item
            for item in plan
        }
        for done, future in enumerate(as_completed(futures), start=1):
            item = future.result()
            results.append(item)
            print(
                f"[{done}/{len(plan)}] {item['label']} {item['status']}",
                file=sys.stderr,
                flush=True,
            )
    results.sort(key=lambda r: r["label"])
    failures = [r for r in results if r["status"] != "pass"]
    summary = {
        "schema": "tui-capture/final-png-plan/v1",
        "cells": len(plan),
        "frames": sum(item["frames"] for item in results),
        "passed": len(results) - len(failures),
        "failed": len(failures),
        "jobs": jobs,
        "results": results,
    }
    (out / "png-plan.json").write_text(
        json.dumps(summary, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )
    print(json.dumps({k: summary[k] for k in ("cells", "passed", "failed")}, sort_keys=True))
    return 0 if not failures else 1


if __name__ == "__main__":
    raise SystemExit(main())
