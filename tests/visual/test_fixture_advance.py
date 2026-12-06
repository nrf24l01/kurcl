"""Tests for the restricted fixture_advance capture action.

The action is deliberately narrow: it sends SIGUSR1 to the exact PTY child
owned by one capture run, only for fixture evidence F10/F14 with
KURCL_FIXTURE=1 provenance.  These tests use the deterministic test child, not
the root worker's fixture binary, so they can run before C1 lands.
"""

from __future__ import annotations

import inspect
import json
import os
import subprocess
import sys
from pathlib import Path

import pytest

from tui_capture.manifest import validate_manifest
from tui_capture.pty_session import PtySession
from tui_capture.script import ScriptContext, ScriptError, load_script

CHILD = Path(__file__).resolve().parent / "fixtures" / "pty_term_child.py"


def write_script(tmp_path: Path, steps: list[dict], name: str = "script.json") -> Path:
    path = tmp_path / name
    path.write_text(
        json.dumps(
            {"schema": "tui-capture/script/v1", "version": 1, "steps": steps}
        ),
        encoding="utf-8",
    )
    return path


def fixture_context(
    fixture_id: str = "F10",
    *,
    evidence_class: str = "fixture",
    provenance: bool = True,
) -> ScriptContext:
    return ScriptContext(
        evidence_class=evidence_class,
        fixture_id=fixture_id,
        fixture_provenance=provenance,
    )


def transition_steps(fixture_id: str) -> list[dict]:
    if fixture_id == "F10":
        phases = ["initial", "offline", "recovered"]
    else:
        phases = ["before", "after"]
    steps: list[dict] = [{"action": "wait_stable", "timeout_ms": 20000}]
    for index, phase in enumerate(phases):
        steps.append({"action": "screenshot", "name": phase, "phase": phase})
        if index < len(phases) - 1:
            steps.append({"action": "fixture_advance", "phase": phases[index + 1]})
    steps.extend(
        [
            {"action": "quit"},
            {"action": "wait_exit", "timeout_ms": 10000},
        ]
    )
    return steps


def test_fixture_advance_requires_fixture_evidence(tmp_path: Path) -> None:
    script = write_script(tmp_path, transition_steps("F10"))
    with pytest.raises(ScriptError, match="evidence_class=fixture"):
        load_script(script, context=fixture_context(evidence_class="real-daemon"))


def test_fixture_advance_rejects_wrong_fixture_ids(tmp_path: Path) -> None:
    for fixture_id in ("F01", "F11", "F15"):
        script = write_script(
            tmp_path,
            [{"action": "fixture_advance"}],
            name=f"{fixture_id}.json",
        )
        with pytest.raises(ScriptError, match="F10 or F14"):
            load_script(script, context=fixture_context(fixture_id))


def test_fixture_advance_requires_kurcl_fixture_provenance(tmp_path: Path) -> None:
    script = write_script(tmp_path, transition_steps("F10"))
    with pytest.raises(ScriptError, match="KURCL_FIXTURE=1"):
        load_script(script, context=fixture_context(provenance=False))


def test_fixture_advance_rejects_signal_or_pid_fields(tmp_path: Path) -> None:
    for extra in ({"signal": "SIGTERM"}, {"pid": 1}, {"target": "parent"}):
        script = write_script(
            tmp_path,
            [{"action": "fixture_advance", **extra}],
            name="bad.json",
        )
        with pytest.raises(ScriptError, match="only action/phase"):
            load_script(script, context=fixture_context("F10"))


def test_f10_transition_requires_exactly_two_signals(tmp_path: Path) -> None:
    steps = [
        {"action": "wait_stable"},
        {"action": "screenshot", "name": "initial", "phase": "initial"},
        {"action": "fixture_advance", "phase": "offline"},
        {"action": "screenshot", "name": "offline", "phase": "offline"},
        {"action": "quit"},
    ]
    script = write_script(tmp_path, steps)
    with pytest.raises(ScriptError, match="exactly two fixture_advance"):
        load_script(script, context=fixture_context("F10"))


def test_f10_requires_a_frame_between_the_two_signals(tmp_path: Path) -> None:
    steps = [
        {"action": "screenshot", "name": "initial", "phase": "initial"},
        {"action": "fixture_advance", "phase": "offline"},
        {"action": "fixture_advance", "phase": "recovered"},
        {"action": "screenshot", "name": "offline", "phase": "offline"},
        {"action": "screenshot", "name": "recovered", "phase": "recovered"},
    ]
    script = write_script(tmp_path, steps)
    with pytest.raises(ScriptError, match="between each advance"):
        load_script(script, context=fixture_context("F10"))


def test_f10_transition_accepts_two_signals(tmp_path: Path) -> None:
    script = write_script(tmp_path, transition_steps("F10"))
    steps = load_script(script, context=fixture_context("F10"))
    assert [s["action"] for s in steps].count("fixture_advance") == 2


def test_f14_transition_requires_exactly_one_signal(tmp_path: Path) -> None:
    steps = [
        {"action": "wait_stable"},
        {"action": "screenshot", "name": "before", "phase": "before"},
        {"action": "fixture_advance", "phase": "after"},
        {"action": "screenshot", "name": "after", "phase": "after"},
        {"action": "fixture_advance", "phase": "after-again"},
        {"action": "screenshot", "name": "after-again", "phase": "after"},
        {"action": "quit"},
    ]
    script = write_script(tmp_path, steps)
    with pytest.raises(ScriptError, match="exactly one fixture_advance"):
        load_script(script, context=fixture_context("F14"))


def test_f14_transition_accepts_one_signal(tmp_path: Path) -> None:
    script = write_script(tmp_path, transition_steps("F14"))
    steps = load_script(script, context=fixture_context("F14"))
    assert [s["action"] for s in steps].count("fixture_advance") == 1


def test_transition_screenshots_require_phase_labels(tmp_path: Path) -> None:
    steps = [
        {"action": "screenshot", "name": "initial"},
        {"action": "fixture_advance"},
        {"action": "screenshot", "name": "offline", "phase": "offline"},
        {"action": "fixture_advance"},
        {"action": "screenshot", "name": "recovered", "phase": "recovered"},
    ]
    script = write_script(tmp_path, steps)
    with pytest.raises(ScriptError, match="requires a phase"):
        load_script(script, context=fixture_context("F10"))


def test_transition_phases_must_be_in_order(tmp_path: Path) -> None:
    steps = [
        {"action": "screenshot", "name": "offline", "phase": "offline"},
        {"action": "fixture_advance"},
        {"action": "screenshot", "name": "initial", "phase": "initial"},
        {"action": "fixture_advance"},
        {"action": "screenshot", "name": "recovered", "phase": "recovered"},
    ]
    script = write_script(tmp_path, steps)
    with pytest.raises(ScriptError, match="phase order"):
        load_script(script, context=fixture_context("F10"))


@pytest.mark.parametrize(
    "fixture_id,name",
    [
        ("F10", "F10-overview-transition.json"),
        ("F10", "F10-logs-transition.json"),
        ("F14", "F14-nodes-transition.json"),
    ],
)
def test_shipped_transition_scripts_validate(fixture_id: str, name: str) -> None:
    path = Path(__file__).resolve().parent / "scripts" / name
    steps = load_script(path, context=fixture_context(fixture_id))
    assert any(step["action"] == "fixture_advance" for step in steps)


def test_screenshot_assertions_are_validated(tmp_path: Path) -> None:
    script = write_script(
        tmp_path,
        [
            {
                "action": "screenshot",
                "name": "frame",
                "phase": "initial",
                "require_regex": ["Nodes \\(18\\)"],
                "forbid_text": ["Nodes (17)"],
            }
        ],
    )
    steps = load_script(script, context=fixture_context("F10"))
    assert steps[0]["require_regex"] == ["Nodes \\(18\\)"]

    bad = write_script(
        tmp_path,
        [{"action": "screenshot", "name": "frame", "require_regex": ["("]}],
        name="bad-regex.json",
    )
    with pytest.raises(ScriptError, match="invalid require_regex"):
        load_script(bad, context=fixture_context("F10"))

    bad_forbid = write_script(
        tmp_path,
        [{"action": "screenshot", "name": "frame", "forbid_text": "not-a-list"}],
        name="bad-forbid.json",
    )
    with pytest.raises(ScriptError, match="forbid_text must be a list"):
        load_script(bad_forbid, context=fixture_context("F10"))


# --------------------------------------------------------------------- PTY ---


def child_env(fixture_id: str | None = "F10") -> dict[str, str]:
    env = {
        "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
        "HOME": os.environ.get("HOME", "/tmp"),
        "LANG": "C.UTF-8",
        "LC_ALL": "C.UTF-8",
        "TERM": "xterm-256color",
    }
    if fixture_id is not None:
        env["KURCL_FIXTURE"] = "1"
        env["KURCL_FIXTURE_ID"] = fixture_id
    return env


def advance_session(fixture_id: str | None = "F10") -> PtySession:
    return PtySession(
        [sys.executable, str(CHILD), "--mode", "advance"],
        env=child_env(fixture_id),
        cwd=str(CHILD.parent),
        columns=80,
        rows=24,
    )


def test_pty_fixture_advance_targets_exact_owned_child() -> None:
    pty = advance_session()
    pty.start()
    try:
        grid = pty.wait_stable(timeout_ms=10000)
        assert "STATE ONLINE" in grid.plain_text()
        pid = pty.process.pid
        seq = pty.fixture_advance()
        grid = pty.wait_stable(timeout_ms=10000, since_seq=seq)
        assert "STATE OFFLINE" in grid.plain_text()
        seq = pty.fixture_advance()
        grid = pty.wait_stable(timeout_ms=10000, since_seq=seq)
        assert "STATE ONLINE" in grid.plain_text()
        assert pty.process.pid == pid
        assert pty.fixture_advances == 2
        pty.send_key("q")
        exit_record = pty.wait_exit(timeout_ms=10000)
    finally:
        if pty.process is not None and pty.process.poll() is None:
            pty.close(graceful_key=None)
    assert exit_record.code == 0


def test_pty_fixture_advance_rejects_wrong_fixture() -> None:
    pty = advance_session("F01")
    pty.start()
    try:
        pty.wait_stable(timeout_ms=10000)
        with pytest.raises(RuntimeError, match="F10 or F14"):
            pty.fixture_advance()
        pty.send_key("q")
        pty.wait_exit(timeout_ms=10000)
    finally:
        if pty.process is not None and pty.process.poll() is None:
            pty.close(graceful_key=None)


def test_pty_fixture_advance_requires_provenance() -> None:
    pty = advance_session(None)
    pty.start()
    try:
        pty.wait_stable(timeout_ms=10000)
        with pytest.raises(RuntimeError, match="KURCL_FIXTURE=1"):
            pty.fixture_advance()
        pty.send_key("q")
        pty.wait_exit(timeout_ms=10000)
    finally:
        if pty.process is not None and pty.process.poll() is None:
            pty.close(graceful_key=None)


def test_pty_fixture_advance_after_child_exit_is_safe(monkeypatch) -> None:
    pty = advance_session()
    pty.start()
    pty.wait_stable(timeout_ms=10000)
    pty.send_key("q")
    pty.wait_exit(timeout_ms=10000)

    def fail_kill(*_args, **_kwargs):
        pytest.fail("fixture_advance must not signal an exited child")

    monkeypatch.setattr("tui_capture.pty_session.os.kill", fail_kill)
    with pytest.raises(RuntimeError, match="already exited"):
        pty.fixture_advance()


def test_fixture_advance_accepts_no_target_arguments() -> None:
    parameters = inspect.signature(PtySession.fixture_advance).parameters
    assert list(parameters) == ["self"]


# --------------------------------------------------------------- CLI E2E ---


def test_capture_transition_manifest_records_phases_and_same_process(
    tmp_path: Path, tool_path: Path
) -> None:
    script = write_script(
        tmp_path,
        [
            {"action": "wait_stable", "timeout_ms": 20000},
            {
                "action": "screenshot",
                "name": "initial",
                "phase": "initial",
                "require_text": ["TEST FIXTURE", "STATE ONLINE"],
            },
            {"action": "fixture_advance", "phase": "offline"},
            {"action": "wait_stable", "timeout_ms": 20000},
            {"action": "wait_for_text", "text": "STATE OFFLINE", "timeout_ms": 20000},
            {
                "action": "screenshot",
                "name": "offline",
                "phase": "offline",
                "require_text": ["STATE OFFLINE"],
            },
            {"action": "fixture_advance", "phase": "recovered"},
            {"action": "wait_stable", "timeout_ms": 20000},
            {"action": "wait_for_text", "text": "STATE ONLINE", "timeout_ms": 20000},
            {
                "action": "screenshot",
                "name": "recovered",
                "phase": "recovered",
                "require_text": ["STATE ONLINE"],
                "forbid_text": ["STATE OFFLINE"],
            },
            {"action": "quit"},
            {"action": "wait_exit", "timeout_ms": 10000},
        ],
    )
    out = tmp_path / "out"
    cmd = [
        sys.executable,
        str(tool_path),
        "capture",
        "--out",
        str(out),
        "--label",
        "transition",
        "--width",
        "80",
        "--height",
        "24",
        "--theme",
        "dark",
        "--fixture-id",
        "F10",
        "--screen",
        "overview",
        "--deterministic",
        "--evidence",
        "fixture",
        "--env-mode",
        "minimal",
        "--script",
        str(script),
        "--",
        sys.executable,
        str(CHILD),
        "--mode",
        "advance",
    ]
    result = subprocess.run(cmd, capture_output=True, text=True, timeout=120)
    assert result.returncode == 0, result.stdout + result.stderr
    manifest = json.loads((out / "manifest.json").read_text())
    assert validate_manifest(manifest, base_dir=out) == []
    assert [c["phase"] for c in manifest["captures"]] == [
        "initial",
        "offline",
        "recovered",
    ]
    for capture in manifest["captures"]:
        assert capture["assertions"]["phase"] == capture["phase"]
        assert capture["assertions"]["require_text_ok"] is True
        assert capture["assertions"]["forbid_text_ok"] is True
    transition = manifest["runs"][0]["transition"]
    assert transition["signal"] == "SIGUSR1"
    assert transition["fixture_advance_signals"] == 2
    assert transition["same_process"] is True
    assert transition["pid"] == transition["pid"]
    assert transition["phases"] == ["initial", "offline", "recovered"]


def test_cli_rejects_fixture_advance_for_real_daemon(
    tmp_path: Path, tool_path: Path
) -> None:
    script = write_script(tmp_path, [{"action": "fixture_advance"}])
    result = subprocess.run(
        [
            sys.executable,
            str(tool_path),
            "capture",
            "--out",
            str(tmp_path / "out"),
            "--label",
            "bad",
            "--evidence",
            "real-daemon",
            "--script",
            str(script),
            "--",
            "/bin/true",
        ],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 1
    assert "evidence_class=fixture" in result.stdout


def test_cli_rejects_fixture_advance_for_non_transition_fixture(
    tmp_path: Path, tool_path: Path
) -> None:
    script = write_script(tmp_path, [{"action": "fixture_advance"}])
    result = subprocess.run(
        [
            sys.executable,
            str(tool_path),
            "capture",
            "--out",
            str(tmp_path / "out"),
            "--label",
            "bad",
            "--fixture-id",
            "F01",
            "--screen",
            "overview",
            "--deterministic",
            "--evidence",
            "fixture",
            "--script",
            str(script),
            "--",
            "/bin/true",
        ],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 1
    assert "F10 or F14" in result.stdout
