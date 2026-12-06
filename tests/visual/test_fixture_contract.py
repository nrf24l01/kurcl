from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

import pytest

from tui_capture import fixture_contract


def run(cmd: list[str], *, timeout: int = 120) -> subprocess.CompletedProcess[str]:
    return subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)


def test_fixture_table_matches_the_frozen_contract() -> None:
    assert fixture_contract.FIXTURE_IDS == tuple(f"F{i:02d}" for i in range(1, 16))
    assert fixture_contract.SCREENS == (
        "overview",
        "nodes",
        "subscriptions",
        "add-form",
        "logs",
        "settings-diagnostics",
    )
    assert fixture_contract.SIZES == (
        (60, 18),
        (72, 24),
        (80, 24),
        (100, 30),
        (120, 40),
        (150, 70),
        (40, 12),
    )
    assert fixture_contract.BOUNDARY_SIZES == ((119, 30), (120, 30), (95, 30), (96, 30))
    assert fixture_contract.THEMES == ("dark", "light", "ansi", "none")
    assert fixture_contract.FIXED_CLOCK == "2026-01-01T00:00:00Z"
    assert fixture_contract.FIXTURE_BANNER == "TEST FIXTURE"
    assert fixture_contract.FIXTURE_SEED == "0"


@pytest.mark.parametrize(
    "fixture_id,screens",
    [
        ("F01", ("overview", "nodes", "subscriptions", "settings-diagnostics")),
        ("F02", ("overview",)),
        ("F03", ("overview", "nodes")),
        ("F14", ("nodes",)),
        ("F15", ("add-form",)),
    ],
)
def test_scenario_screens(fixture_id: str, screens: tuple[str, ...]) -> None:
    scenario = fixture_contract.must_lookup(fixture_id)
    assert scenario.screens == screens
    assert scenario.id == fixture_id


def test_transition_contract_mirror() -> None:
    assert fixture_contract.TRANSITION_FIXTURES == ("F10", "F14")
    assert fixture_contract.TRANSITION_PHASES == {
        "F10": ("initial", "offline", "recovered"),
        "F14": ("before", "after"),
    }
    assert fixture_contract.TRANSITION_SIZES == ((72, 24), (120, 40), (150, 70))
    for fixture_id, screens in (("F10", ("overview", "logs")), ("F14", ("nodes",))):
        for screen in screens:
            script = fixture_contract.TRANSITION_SCRIPTS[(fixture_id, screen)]
            assert script.startswith("tests/visual/scripts/")
    f15 = fixture_contract.must_lookup("F15")
    assert f15.initial_input == (
        "key:a;wait:60;key:tab;wait:30;text:not-a-url;key:enter;key:enter"
    )


def test_unknown_fixture_and_unlisted_screen_are_errors() -> None:
    with pytest.raises(ValueError):
        fixture_contract.must_lookup("F99")
    with pytest.raises(ValueError):
        fixture_contract.require_screen("F02", "nodes")
    with pytest.raises(ValueError):
        fixture_contract.require_screen("F01", "not-a-screen")


def test_capture_rejects_unknown_fixture_id(tmp_path: Path, tool_path: Path) -> None:
    result = run(
        [
            sys.executable,
            str(tool_path),
            "capture",
            "--out",
            str(tmp_path / "out"),
            "--label",
            "bad-fixture",
            "--fixture-id",
            "F99",
            "--screen",
            "overview",
            "--",
            "/bin/true",
        ]
    )
    assert result.returncode == 1
    payload = json.loads(result.stdout)
    assert "unknown fixture id" in payload["error"]


def test_capture_requires_screen_and_determinism(
    tmp_path: Path, tool_path: Path
) -> None:
    base = [
        sys.executable,
        str(tool_path),
        "capture",
        "--out",
        str(tmp_path / "out"),
        "--label",
        "incomplete",
        "--fixture-id",
        "F01",
    ]
    missing_screen = run([*base, "--deterministic", "--", "/bin/true"])
    assert missing_screen.returncode == 1
    assert "requires --screen" in json.loads(missing_screen.stdout)["error"]

    missing_deterministic = run(
        [*base, "--screen", "overview", "--", "/bin/true"]
    )
    assert missing_deterministic.returncode == 1
    assert "requires --deterministic" in json.loads(missing_deterministic.stdout)["error"]


def test_capture_rejects_unlisted_screen(tmp_path: Path, tool_path: Path) -> None:
    result = run(
        [
            sys.executable,
            str(tool_path),
            "capture",
            "--out",
            str(tmp_path / "out"),
            "--label",
            "bad-screen",
            "--fixture-id",
            "F02",
            "--screen",
            "nodes",
            "--",
            "/bin/true",
        ]
    )
    assert result.returncode == 1
    payload = json.loads(result.stdout)
    assert "does not define screen" in payload["error"]


def test_capture_rejects_conflicting_contract_env(
    tmp_path: Path, tool_path: Path
) -> None:
    result = run(
        [
            sys.executable,
            str(tool_path),
            "capture",
            "--out",
            str(tmp_path / "out"),
            "--label",
            "bad-env",
            "--fixture-id",
            "F01",
            "--screen",
            "overview",
            "--env",
            "KURCL_FIXTURE_SEED=1",
            "--",
            "/bin/true",
        ]
    )
    assert result.returncode == 1
    payload = json.loads(result.stdout)
    assert "conflicts with the fixture contract" in payload["error"]


def test_matrix_uses_per_fixture_screens(
    tmp_path: Path, tool_path: Path, selftest_binary: Path
) -> None:
    out = tmp_path / "matrix"
    result = run(
        [
            sys.executable,
            str(tool_path),
            "matrix",
            "--out",
            str(out),
            "--dry-run",
            "--fixtures",
            "F01,F02",
            "--sizes",
            "80x24",
            "--themes",
            "dark",
            "--",
            str(selftest_binary),
        ]
    )
    assert result.returncode == 0, result.stdout + result.stderr
    plan = json.loads((out / "matrix-plan.json").read_text())
    assert plan["fixture_contract"] == "docs/redesign/FIXTURE-CONTRACT.md"
    assert plan["scenario_screens"]["F01"] == [
        "overview",
        "nodes",
        "subscriptions",
        "settings-diagnostics",
    ]
    assert plan["scenario_screens"]["F02"] == ["overview"]
    assert len(plan["plan"]) == 5
    assert {item["screen"] for item in plan["plan"] if item["fixture"] == "F02"} == {
        "overview"
    }


def test_matrix_all_screens_override_can_be_explicit(
    tmp_path: Path, tool_path: Path, selftest_binary: Path
) -> None:
    out = tmp_path / "matrix"
    result = run(
        [
            sys.executable,
            str(tool_path),
            "matrix",
            "--out",
            str(out),
            "--dry-run",
            "--fixtures",
            "F02",
            "--screens",
            "all",
            "--sizes",
            "80x24",
            "--themes",
            "dark",
            "--",
            str(selftest_binary),
        ]
    )
    assert result.returncode == 1
    assert "does not define screen" in (result.stdout + result.stderr)


def test_matrix_representative_png_policy_is_bounded(
    tmp_path: Path, tool_path: Path, selftest_binary: Path
) -> None:
    out = tmp_path / "matrix"
    result = run(
        [
            sys.executable,
            str(tool_path),
            "matrix",
            "--out",
            str(out),
            "--dry-run",
            "--fixtures",
            "F01",
            "--sizes",
            "60x18,72x24,120x40,150x70",
            "--themes",
            "dark,light,ansi,none",
            "--",
            str(selftest_binary),
        ]
    )
    assert result.returncode == 0, result.stdout + result.stderr
    plan = json.loads((out / "matrix-plan.json").read_text())
    pngs = [item for item in plan["plan"] if item["render_png"]]
    cells = plan["plan"]
    assert len(cells) == 4 * 4 * 4
    # 4 screens x 3 representative sizes in the base theme, plus overview at
    # 120x40 in the other three themes.
    assert len(pngs) == 12 + 3
    assert {item["theme"] for item in cells} == set(fixture_contract.THEMES)


def test_smoke_fixtures_runs_against_a_test_binary(
    tmp_path: Path, tool_path: Path, selftest_binary: Path
) -> None:
    out = tmp_path / "smoke"
    result = run(
        [
            sys.executable,
            str(tool_path),
            "smoke-fixtures",
            "--out",
            str(out),
            "--fixtures",
            "F02",
            "--screens",
            "overview",
            "--size",
            "60x18",
            "--",
            str(selftest_binary),
        ]
    )
    assert result.returncode == 0, result.stdout + result.stderr
    summary = json.loads(result.stdout)
    assert summary["status"] == "pass"
    assert summary["cells"] == 1
    report = json.loads((out / "smoke-report.json").read_text())
    assert report["fixture_contract"] == "docs/redesign/FIXTURE-CONTRACT.md"
    assert report["results"][0]["fixture"] == "F02"
    assert report["results"][0]["screen"] == "overview"
    manifest = json.loads((out / "manifest.json").read_text())
    assert manifest["runs"][0]["evidence_class"] == "fixture"
    assert manifest["runs"][0]["fixture_contract"] == "docs/redesign/FIXTURE-CONTRACT.md"
