from __future__ import annotations

import hashlib
import json
import subprocess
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


def test_provenance_crosscheck_detects_mixed_runs() -> None:
    runs = [
        {
            "id": "a",
            "code_revision": {"head": "a" * 40, "tree": "b" * 40},
            "binary": {"sha256": "c" * 64},
        },
        {
            "id": "b",
            "code_revision": {"head": "d" * 40, "tree": "e" * 40},
            "binary": {"sha256": "f" * 64},
        },
    ]
    issues, prov = aggregate_final.provenance_issues(
        runs,
        expected_head="a" * 40,
        expected_tree="b" * 40,
        expected_binary_sha="c" * 64,
    )
    assert prov["consistent"] is False
    assert any("mixed code_revision.head" in issue for issue in issues)
    assert any("mixed code_revision.tree" in issue for issue in issues)
    assert any("mixed binary.sha256" in issue for issue in issues)
    assert any("do not match build-record head" in issue for issue in issues)


def test_provenance_crosscheck_flags_runs_without_revision() -> None:
    issues, prov = aggregate_final.provenance_issues(
        [{"id": "old-run", "binary": {"sha256": "c" * 64}}],
        expected_head="a" * 40,
        expected_tree="b" * 40,
        expected_binary_sha="c" * 64,
    )
    assert prov["missing_provenance"] == ["old-run"]
    assert any("missing HEAD/tree/binary provenance" in issue for issue in issues)


def test_real_daemon_binary_is_not_confused_with_fixture_binary() -> None:
    runs = [
        {
            "id": "fixture",
            "evidence_class": "fixture",
            "code_revision": {"head": "a" * 40, "tree": "b" * 40},
            "binary": {"sha256": "c" * 64},
        },
        {
            "id": "real",
            "evidence_class": "real-daemon",
            "code_revision": {"head": "a" * 40, "tree": "b" * 40},
            "binary": {"sha256": "d" * 64},
        },
    ]
    issues, prov = aggregate_final.provenance_issues(
        runs, expected_head="a" * 40, expected_tree="b" * 40,
        expected_binary_sha="c" * 64,
    )
    assert issues == []
    assert prov["binary_sha256"] == ["c" * 64]
    assert prov["real_daemon_binary_sha256"] == ["d" * 64]
    assert prov["consistent"] is True


def test_aggregate_cli_uses_build_record_and_crosschecks_runs(tmp_path: Path) -> None:
    out = tmp_path / "out"
    runs_dir = out / ".runs"
    runs_dir.mkdir(parents=True)
    binary = tmp_path / "fixture"
    binary.write_bytes(b"fixture binary")
    binary_sha = hashlib.sha256(binary.read_bytes()).hexdigest()
    head = "1" * 40
    tree = "2" * 40
    run_manifest = {
        "schema": "tui-capture/manifest/v1",
        "tool": {},
        "runs": [
            {
                "id": "run",
                "code_revision": {"head": head, "tree": tree},
                "binary": {"sha256": binary_sha},
            }
        ],
        "captures": [],
    }
    (runs_dir / "run.json").write_text(json.dumps(run_manifest), encoding="utf-8")
    build_record = tmp_path / "revision.json"
    build_record.write_text(
        json.dumps(
            {
                "head": head,
                "tree": tree,
                "binary": {"sha256": binary_sha},
                "build_isolation": {"method": "git-archive"},
            }
        ),
        encoding="utf-8",
    )
    script = REPO / "tests" / "visual" / "scripts" / "aggregate_final.py"
    result = subprocess.run(
        [
            sys.executable,
            str(script),
            "--out",
            str(out),
            "--binary",
            str(binary),
            "--build-record",
            str(build_record),
        ],
        capture_output=True,
        text=True,
        timeout=120,
    )
    # Empty captures produce coverage gaps, so the aggregate correctly fails;
    # provenance itself must be clean and come from the build record.
    assert result.returncode == 1
    index = json.loads((out / "index.json").read_text())
    assert index["provenance_issues"] == []
    assert index["run_provenance"]["heads"] == [head]
    assert index["run_provenance"]["trees"] == [tree]
    assert index["build_record"]["head"] == head
    assert index["build_record"]["method"] == "git-archive"