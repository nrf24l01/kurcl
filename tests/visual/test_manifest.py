from __future__ import annotations

import json
from pathlib import Path

from tui_capture.manifest import (
    MANIFEST_SCHEMA,
    merge_manifest,
    new_manifest,
    tool_info,
    validate_manifest,
)

HASH = "0" * 64


def run_record(run_id: str) -> dict:
    return {
        "id": run_id,
        "label": run_id,
        "status": "pass",
        "captures": [f"{run_id}/01-frame"],
    }


def capture_record(run_id: str, *, columns: int = 80, rows: int = 24) -> dict:
    return {
        "id": f"{run_id}/01-frame",
        "run_id": run_id,
        "columns": columns,
        "rows": rows,
        "hashes": {
            "frame": HASH,
            "cells": HASH,
            "text": HASH,
            "ansi": HASH,
            "png": HASH,
            "svg": HASH,
        },
        "validation": {
            "ok": True,
            "max_row_width": columns,
        },
        "sanitization": {"status": "pass"},
        "files": {},
    }


def test_manifest_validation_accepts_a_complete_record() -> None:
    manifest = new_manifest(tool_info(Path.cwd()))
    manifest["runs"].append(run_record("run-a"))
    manifest["captures"].append(capture_record("run-a"))
    assert validate_manifest(manifest) == []


def test_manifest_validation_rejects_missing_hash_and_overflow() -> None:
    manifest = new_manifest(tool_info(Path.cwd()))
    manifest["runs"].append(run_record("run-a"))
    capture = capture_record("run-a")
    capture["hashes"]["frame"] = "short"
    capture["validation"]["max_row_width"] = 999
    manifest["captures"].append(capture)
    issues = validate_manifest(manifest)
    assert any("frame hash" in issue for issue in issues)
    assert any("wider than the terminal" in issue for issue in issues)


def test_merge_manifest_replaces_same_label_and_sorts(tmp_path: Path) -> None:
    path = tmp_path / "manifest.json"
    tool = tool_info(Path.cwd())
    merge_manifest(
        path,
        tool=tool,
        run=run_record("run-b"),
        captures=[capture_record("run-b")],
    )
    merge_manifest(
        path,
        tool=tool,
        run=run_record("run-a"),
        captures=[capture_record("run-a")],
    )
    manifest = json.loads(path.read_text())
    assert [run["id"] for run in manifest["runs"]] == ["run-a", "run-b"]
    merge_manifest(
        path,
        tool=tool,
        run=run_record("run-a"),
        captures=[capture_record("run-a", columns=120, rows=40)],
    )
    manifest = json.loads(path.read_text())
    assert len(manifest["runs"]) == 2
    assert len(manifest["captures"]) == 2
    run_a = next(c for c in manifest["captures"] if c["run_id"] == "run-a")
    assert run_a["columns"] == 120
    assert validate_manifest(manifest) == []


def test_manifest_schema_is_explicit() -> None:
    assert MANIFEST_SCHEMA == "tui-capture/manifest/v1"
    manifest = new_manifest(tool_info(Path.cwd()))
    assert manifest["schema"] == MANIFEST_SCHEMA
