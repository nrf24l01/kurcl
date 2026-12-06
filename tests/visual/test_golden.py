from __future__ import annotations

import json
import subprocess
from pathlib import Path

from tui_capture.terminal import CellGrid

GOLDEN = Path(__file__).resolve().parent / "golden" / "bubbletea_selftest-nodes-80x24.cells.json"


def test_selftest_nodes_golden_frame_and_focus_semantics(tmp_path: Path, capture_cmd) -> None:
    """Semantic focus golden for the tooling fixture (not product UI evidence).

    The full cell grid is compared, so a colour/focus/background regression in
    the real Bubble Tea process is visible.  The golden is explicitly for the
    selftest fixture and is regenerated only when that fixture changes.
    """
    golden = CellGrid.from_dict(json.loads(GOLDEN.read_text()))
    assert golden.validate().ok

    out = tmp_path / "out"
    result = subprocess.run(
        capture_cmd(out, "golden", screen="nodes"),
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 0, result.stdout + result.stderr
    manifest = json.loads((out / "manifest.json").read_text())
    capture = manifest["captures"][0]
    assert capture["hashes"]["frame"] == golden.frame_sha256()

    # The focused row has a full-row raised background and a leading marker;
    # the active node marker is a separate semantic.  Assert both from the
    # recorded cells, not from a stripped-text-only comparison.
    focus_row = None
    for y, line in enumerate(golden.lines):
        if any(cell.bg == "1b2330" for cell in line):
            focus_row = y
            break
    assert focus_row is not None
    row_text = "".join(
        cell.text for cell in golden.lines[focus_row] if not cell.continuation
    )
    assert "›" in row_text
    assert "Finland 3 · main" in row_text
    assert golden.lines[focus_row][0].bold
