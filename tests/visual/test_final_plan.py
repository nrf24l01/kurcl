from __future__ import annotations

import sys
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "tests" / "visual" / "scripts"))

import aggregate_final  # noqa: E402
import run_final_pngs  # noqa: E402


def test_f15_40x12_is_not_skipped_and_requires_banner_and_url_text() -> None:
    plan = run_final_pngs.build_plan()
    f15 = [item for item in plan if item["fixture"] == "F15"]
    sizes = {(item["width"], item["height"]) for item in f15}
    assert (40, 12) in sizes
    assert len(f15) == 7
    cell = next(item for item in f15 if (item["width"], item["height"]) == (40, 12))
    assert "TEST FIXTURE" in cell["required"]
    assert "http(s) URL" in cell["required"]
    for item in f15:
        assert item["script"] == (
            REPO / "tests" / "visual" / "scripts" / "F15-add-form-close.json"
        )


def test_transition_plan_covers_compact_standard_and_wide() -> None:
    plan = run_final_pngs.build_plan()
    transitions = [item for item in plan if "transition" in item["label"]]
    assert len(transitions) == 9
    sizes = {(item["width"], item["height"]) for item in transitions}
    assert sizes == {(72, 24), (120, 40), (150, 70)}
    by_fixture = {}
    for item in transitions:
        by_fixture.setdefault(item["fixture"], set()).add(tuple(item["phases"]))
    assert by_fixture["F10"] == {("initial", "offline", "recovered")}
    assert by_fixture["F14"] == {("before", "after")}
    for item in transitions:
        assert item["script"].is_file(), item["script"]


def test_required_coverage_is_every_pair_at_seven_sizes_and_four_themes() -> None:
    required = aggregate_final.required_coverage_cells()
    assert len(required) == 31 * 7 * 4
    assert ("F10", "overview", "120x40", "dark") in required
    assert ("F14", "nodes", "40x12", "none") in required
    present = aggregate_final.present_coverage_cells(
        [
            {
                "fixture_id": "F10",
                "screen": "overview",
                "columns": 120,
                "rows": 40,
                "theme": "dark",
            }
        ]
    )
    assert present == {("F10", "overview", "120x40", "dark")}