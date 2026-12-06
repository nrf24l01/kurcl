from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path

import pytest
from PIL import Image

from tui_capture import fonts as fontlib
from tui_capture.palette import get_palette
from tui_capture.render import load_font_set, render_both, render_png
from tui_capture.terminal import CaptureEmulator

FONT_DIR = Path("/tmp/opencode/tui-capture-fonts")


def make_grid(data: bytes, columns: int = 30, rows: int = 4):
    emulator = CaptureEmulator(columns, rows)
    emulator.feed(data)
    return emulator.grid()


def painted_bbox(image: Image.Image, background) -> tuple[int, int, int, int] | None:
    px = image.load()
    minx = miny = 10**9
    maxx = maxy = -1
    for y in range(image.height):
        for x in range(image.width):
            if px[x, y] != background:
                minx = min(minx, x)
                maxx = max(maxx, x)
                miny = min(miny, y)
                maxy = max(maxy, y)
    if maxx < 0:
        return None
    return minx, miny, maxx, maxy


@pytest.fixture(scope="module")
def font_set():
    return load_font_set(size=15)


def test_primary_font_is_unpatched_monospace(font_set) -> None:
    assert "Nerd" not in font_set.family
    widths = {round(font_set.regular.getlength(chr(cp)), 2) for cp in range(32, 127)}
    assert len(widths) == 1


def test_face_for_uses_cmap_not_tofu(font_set) -> None:
    # JetBrains Mono has no CJK/emoji glyph; a fallback face must cover them.
    assert font_set.has_glyph("A")
    assert font_set.has_glyph("界")
    assert font_set.has_glyph("😀")
    assert font_set.face_for("界") is not None
    assert font_set.face_for("😀") is not None


def test_coverage_categories_are_complete(font_set) -> None:
    rows = font_set.coverage_rows()
    by_cat = {row.category: row for row in rows}
    for category in fontlib.UNICODE_REQUIRED_CATEGORIES:
        assert category in by_cat
        assert by_cat[category].ok, (category, by_cat[category].missing)


def test_cjk_and_emoji_render_inside_their_cells(tmp_path: Path, font_set) -> None:
    grid = make_grid("A界😀B".encode("utf-8"), columns=10, rows=2)
    assert grid.validate().ok
    # Wide glyphs occupy two cells; pyte records the continuation.
    assert grid.lines[0][1].width == 2
    assert grid.lines[0][2].continuation
    assert grid.lines[0][3].width == 2
    assert grid.lines[0][4].continuation
    assert grid.lines[0][5].text == "B"
    grid.cursor_hidden = True

    out = tmp_path / "cells.png"
    result = render_png(
        grid,
        out,
        font_set=font_set,
        palette=get_palette("dark"),
        caption=None,
    )
    assert result.missing_glyphs == []
    image = Image.open(out).convert("RGB")
    bg = get_palette("dark").resolve("default", background=True)
    bbox = painted_bbox(image, bg)
    assert bbox is not None
    minx, miny, maxx, maxy = bbox
    # Painted pixels must stay inside the grid, never past the last cell.
    assert 0 <= minx <= maxx < grid.columns * font_set.cell_width
    assert 0 <= miny <= maxy < grid.rows * font_set.cell_height
    # Each wide cell must have ink, and the blank cell after B must be empty.
    cw = font_set.cell_width
    for x in (1, 3):
        cell_left = x * cw
        cell_right = cell_left + 2 * cw - 1
        row_pixels = [
            px
            for y in range(font_set.cell_height)
            for px in range(cell_left, cell_right + 1)
            if image.getpixel((px, y)) != bg
        ]
        assert row_pixels, f"expected ink for wide cell at {x}"
    assert grid.lines[0][6].text == " "
    assert all(
        image.getpixel((px, y)) == bg
        for y in range(font_set.cell_height)
        for px in range(6 * cw, 7 * cw)
    )


def test_combining_mark_stays_one_cell(tmp_path: Path, font_set) -> None:
    grid = make_grid("e\u0301".encode("utf-8"), columns=6, rows=2)
    assert grid.lines[0][0].text == "é"
    assert grid.lines[0][0].width == 1
    assert grid.lines[0][1].text == " "
    result = render_png(
        grid,
        tmp_path / "combining.png",
        font_set=font_set,
        palette=get_palette("dark"),
    )
    assert result.missing_glyphs == []


def test_missing_glyph_is_blank_and_reported(tmp_path: Path, font_set) -> None:
    # A private-use codepoint that no bundled font should cover.
    char = "\uE123"
    grid = make_grid(char.encode("utf-8"), columns=4, rows=2)
    grid.cursor_hidden = True
    result = render_png(
        grid,
        tmp_path / "missing.png",
        font_set=font_set,
        palette=get_palette("dark"),
    )
    assert char in result.missing_glyphs
    bg = get_palette("dark").resolve("default", background=True)
    image = Image.open(tmp_path / "missing.png").convert("RGB")
    assert painted_bbox(image, bg) is None, "missing glyph must not paint tofu"


def test_glyph_sources_are_recorded(tmp_path: Path, font_set) -> None:
    grid = make_grid("A界😀".encode("utf-8"), columns=8, rows=2)
    result = render_png(
        grid,
        tmp_path / "sources.png",
        font_set=font_set,
        palette=get_palette("dark"),
    )
    assert result.glyph_sources.get("primary", 0) >= 1
    assert any(key.startswith("pinned:") for key in result.glyph_sources)


def test_svg_uses_fallback_family(tmp_path: Path, font_set) -> None:
    grid = make_grid("界".encode("utf-8"), columns=4, rows=2)
    svg = tmp_path / "cjk.svg"
    render_both(
        grid,
        png_path=tmp_path / "cjk.png",
        svg_path=svg,
        font_set=font_set,
        palette=get_palette("dark"),
    )
    text = svg.read_text(encoding="utf-8")
    assert "界" in text
    assert "Noto Sans CJK SC" in text


def test_pinned_status_and_metadata() -> None:
    status = fontlib.pinned_status()
    for name in fontlib.PINNED_FONTS:
        entry = status[name]
        assert entry["exists"] is True
        assert entry["sha256_ok"] is True
        assert entry["data_only"] is True
        assert entry["revision"]
        assert entry["license"] == "SIL Open Font License 1.1"
        assert entry["url"].startswith("https://")
    meta = fontlib.cache_metadata()
    assert meta is not None
    assert meta["data_only"] is True
    assert meta["installed_system_wide"] is False


def test_fonts_are_not_executable() -> None:
    for name in fontlib.PINNED_FONTS:
        path = FONT_DIR / name
        mode = path.stat().st_mode
        assert not (mode & 0o111), f"{name} must not be executable"


def test_font_download_script_check_mode(tool_path: Path) -> None:
    script = Path(__file__).resolve().parents[2] / "scripts" / "tui-capture-fonts"
    result = subprocess.run(
        [sys.executable, str(script), "--check"],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 0, result.stdout + result.stderr
    report = json.loads(result.stdout)
    assert report["status"] == "pass"
    assert report["data_only"] is True
    assert report["installed_system_wide"] is False
