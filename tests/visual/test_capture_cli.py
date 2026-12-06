from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path

import pytest

from tui_capture.manifest import validate_manifest


def run(cmd: list[str], *, timeout: int = 60) -> subprocess.CompletedProcess[str]:
    return subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)


def test_capture_multiple_frames_resize_and_manifest(
    tmp_path: Path, capture_cmd
) -> None:
    script = tmp_path / "script.json"
    script.write_text(
        json.dumps(
            {
                "schema": "tui-capture/script/v1",
                "version": 1,
                "steps": [
                    {"action": "wait_stable", "timeout_ms": 20000},
                    {"action": "screenshot", "name": "overview"},
                    {"action": "key", "key": "2"},
                    {"action": "screenshot", "name": "nodes"},
                    {"action": "key", "key": "tab"},
                    {"action": "screenshot", "name": "nodes-focus"},
                    {"action": "resize", "width": 120, "height": 40},
                    {"action": "screenshot", "name": "nodes-wide"},
                    {"action": "quit"},
                    {"action": "wait_exit", "timeout_ms": 10000},
                ],
            }
        )
    )
    out = tmp_path / "out"
    result = run(capture_cmd(out, "e2e", script=script))
    assert result.returncode == 0, result.stdout + result.stderr
    summary = json.loads(result.stdout)
    assert summary["status"] == "pass"
    assert len(summary["captures"]) == 4

    manifest = json.loads((out / "manifest.json").read_text())
    assert validate_manifest(manifest, base_dir=out) == []
    assert len(manifest["runs"]) == 1
    captures = manifest["captures"]
    assert [c["name"] for c in captures] == [
        "overview",
        "nodes",
        "nodes-focus",
        "nodes-wide",
    ]
    assert [(c["columns"], c["rows"]) for c in captures] == [
        (80, 24),
        (80, 24),
        (80, 24),
        (120, 40),
    ]
    for capture in captures:
        assert capture["validation"]["ok"] is True
        assert capture["validation"]["all_rows_within_bounds"] is True
        assert capture["styles"]["non_default_cells"] > 0
        assert capture["font"]["cell_width"] > 0
        assert capture["font"]["cell_height"] > 0
        for key in ("cells", "text", "ansi", "png", "svg"):
            path = out / capture["files"][key]
            assert path.is_file(), (key, path)
    nodes = next(c for c in captures if c["name"] == "nodes")
    focus = next(c for c in captures if c["name"] == "nodes-focus")
    assert nodes["styles"]["bg_colors"]
    assert focus["styles"]["bg_colors"]
    assert nodes["hashes"]["frame"] != focus["hashes"]["frame"]

    text = (out / nodes["files"]["text"]).read_text()
    assert "TEST FIXTURE" in text
    assert "Nodes (5)" in text
    assert "Finland 3" in text

    run_record = manifest["runs"][0]
    assert run_record["exit"]["termios_restored"] is True
    assert run_record["exit"]["alt_enter_seen"] is True
    assert run_record["exit"]["alt_exit_seen"] is True
    assert run_record["exit"]["code"] == 0
    assert run_record["deterministic"]["enabled"] is True
    assert run_record["sanitization"]["status"] == "pass"


def test_deterministic_capture_reproduces_frame_and_png(
    tmp_path: Path, capture_cmd
) -> None:
    out = tmp_path / "out"
    cmd = capture_cmd(out, "deterministic", screen="nodes")
    first = run(cmd)
    assert first.returncode == 0, first.stdout + first.stderr
    manifest = json.loads((out / "manifest.json").read_text())
    first_capture = manifest["captures"][0]
    first_frame = first_capture["hashes"]["frame"]
    first_png = first_capture["hashes"]["png"]
    first_det = manifest["runs"][0]["deterministic"]["sha256"]

    second = run(cmd)
    assert second.returncode == 0, second.stdout + second.stderr
    manifest = json.loads((out / "manifest.json").read_text())
    assert len(manifest["runs"]) == 1
    assert len(manifest["captures"]) == 1
    second_capture = manifest["captures"][0]
    assert second_capture["hashes"]["frame"] == first_frame
    assert second_capture["hashes"]["png"] == first_png
    assert manifest["runs"][0]["deterministic"]["sha256"] == first_det


def test_sanitization_failure_writes_no_raw_artifacts(
    tmp_path: Path, tool_path: Path
) -> None:
    out = tmp_path / "out"
    secret = "11111111-1111-4111-8111-111111111111"
    cmd = [
        sys.executable,
        str(tool_path),
        "capture",
        "--out",
        str(out),
        "--label",
        "secret",
        "--width",
        "80",
        "--height",
        "24",
        "--theme",
        "dark",
        "--deterministic",
        "--env-mode",
        "minimal",
        "--",
        "/bin/sh",
        "-c",
        f'printf "vless://{secret}@example.com:443\\n"; read x',
    ]
    result = run(cmd)
    assert result.returncode == 2
    capture_dir = out / "secret"
    assert (capture_dir / "FAILED.json").is_file()
    for suffix in (".png", ".svg", ".cells.json", ".txt", ".ansi"):
        assert not list(capture_dir.glob(f"*{suffix}"))
    failure_text = (capture_dir / "FAILED.json").read_text()
    assert secret not in failure_text
    assert "vless://" not in failure_text
    failure = json.loads(failure_text)
    assert failure["status"] == "failed"
    assert failure["artifacts_written"] is False
    rules = {item["rule"] for item in failure["sanitization"]["violations"]}
    assert "uuid" in rules
    assert "proxy_uri" in rules


def test_manifest_metadata_does_not_record_secret_env(
    tmp_path: Path, capture_cmd
) -> None:
    out = tmp_path / "out"
    cmd = capture_cmd(
        out,
        "metadata",
        extra=["--env", "KURCL_FIXTURE_TOKEN=topsecretvalue", "--env", "SAFE_VALUE=ok"],
    )
    result = run(cmd)
    assert result.returncode == 0, result.stdout + result.stderr
    manifest_text = (out / "manifest.json").read_text()
    assert "topsecretvalue" not in manifest_text
    assert "KURCL_FIXTURE_TOKEN" not in manifest_text
    assert "SAFE_VALUE" not in manifest_text


def test_theme_variants_are_actually_captured(tmp_path: Path, capture_cmd) -> None:
    styles = {}
    texts = {}
    for theme in ("dark", "light", "ansi", "none"):
        out = tmp_path / theme
        result = run(capture_cmd(out, f"theme-{theme}", theme=theme, screen="nodes"))
        assert result.returncode == 0, result.stdout + result.stderr
        manifest = json.loads((out / "manifest.json").read_text())
        capture = manifest["captures"][0]
        styles[theme] = capture["styles"]
        texts[theme] = (out / capture["files"]["text"]).read_text()
    assert styles["dark"]["fg_colors"] != styles["light"]["fg_colors"]
    # TERM=dumb suppresses colour and bold; the UI must remain readable from
    # text and ASCII markers.  The fixture uses ">" instead of "›".
    assert styles["none"]["distinct_fg"] == 0
    assert styles["none"]["distinct_bg"] == 0
    assert styles["none"]["non_default_cells"] == 0
    assert any(name.startswith("bright") for name in styles["ansi"]["fg_colors"])
    assert styles["dark"]["distinct_bg"] >= 1
    assert "TEST FIXTURE" in texts["none"]
    assert ">" in texts["none"]
    # TERM mapping is frozen: xterm-256color / xterm / dumb.
    terms = {}
    for theme in ("dark", "light", "ansi", "none"):
        manifest = json.loads((tmp_path / theme / "manifest.json").read_text())
        terms[theme] = manifest["runs"][0]["terminal"]["term"]
    assert terms == {
        "dark": "xterm-256color",
        "light": "xterm-256color",
        "ansi": "xterm",
        "none": "dumb",
    }


def test_matrix_dry_run_plan(tmp_path: Path, tool_path: Path, selftest_binary: Path) -> None:
    out = tmp_path / "matrix"
    cmd = [
        sys.executable,
        str(tool_path),
        "matrix",
        "--out",
        str(out),
        "--dry-run",
        "--fixtures",
        "F01,F05",
        "--screens",
        "overview,nodes",
        "--sizes",
        "80x24,120x40",
        "--themes",
        "dark,light",
        "--",
        str(selftest_binary),
    ]
    result = run(cmd)
    assert result.returncode == 0, result.stdout + result.stderr
    summary = json.loads(result.stdout)
    assert summary["cells"] == 16
    plan = json.loads((out / "matrix-plan.json").read_text())
    assert plan["fixtures"] == ["F01", "F05"]
    assert set(plan["sizes"]) == {"80x24", "120x40"}
    assert all(item["status"] == "pending" for item in plan["plan"])
    assert any(item["render_png"] for item in plan["plan"])
