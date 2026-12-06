from __future__ import annotations

from pathlib import Path

import pytest

from tui_capture.palette import get_palette
from tui_capture.render import load_font_set, render_both
from tui_capture.terminal import CaptureEmulator


@pytest.fixture(scope="module")
def font_set():
    return load_font_set(size=15)


def make_grid(data: bytes, columns: int = 20, rows: int = 4):
    emulator = CaptureEmulator(columns, rows)
    emulator.feed(data)
    return emulator.grid()


def test_font_is_monospaced_and_cell_metrics(font_set) -> None:
    assert font_set.cell_width > 0
    assert font_set.cell_height > 0
    widths = {round(font_set.regular.getlength(chr(cp)), 2) for cp in range(32, 127)}
    assert len(widths) == 1
    assert font_set.family


def test_png_and_svg_dimensions_and_determinism(tmp_path: Path, font_set) -> None:
    grid = make_grid(b"\x1b[31mred\x1b[0m \x1b[1mbold\x1b[0m")
    palette = get_palette("dark")
    first_png = tmp_path / "first.png"
    first_svg = tmp_path / "first.svg"
    result = render_both(
        grid,
        png_path=first_png,
        svg_path=first_svg,
        font_set=font_set,
        palette=palette,
        caption=["TEST FIXTURE F01 · overview", "rendered from cells"],
        label="test",
        capture_name="overview",
        fixture_id="F01",
        screen="overview",
        theme="dark",
    )
    assert result.width == grid.columns * font_set.cell_width
    assert result.height == grid.rows * font_set.cell_height + result.caption_height
    assert first_png.is_file()
    assert first_svg.is_file()
    svg = first_svg.read_text(encoding="utf-8")
    assert "TEST FIXTURE F01" in svg
    assert "<rect" in svg
    assert "<text" in svg

    second_png = tmp_path / "second.png"
    second_svg = tmp_path / "second.svg"
    second = render_both(
        grid,
        png_path=second_png,
        svg_path=second_svg,
        font_set=font_set,
        palette=palette,
        caption=["TEST FIXTURE F01 · overview", "rendered from cells"],
        label="test",
        capture_name="overview",
        fixture_id="F01",
        screen="overview",
        theme="dark",
    )
    assert second.png_sha256 == result.png_sha256
    assert second.svg_sha256 == result.svg_sha256


def test_svg_escapes_external_text(tmp_path: Path, font_set) -> None:
    grid = make_grid(b"<tag> & \"quote\"")
    svg = tmp_path / "escape.svg"
    render_both(
        grid,
        png_path=tmp_path / "escape.png",
        svg_path=svg,
        font_set=font_set,
        palette=get_palette("dark"),
    )
    text = svg.read_text(encoding="utf-8")
    assert "&lt;" in text
    assert "&gt;" in text
    assert "&amp;" in text
    assert "&quot;" in text


def test_invalid_grid_is_refused(tmp_path: Path, font_set) -> None:
    grid = make_grid(b"x")
    grid.cursor_x = 999
    with pytest.raises(ValueError):
        render_both(
            grid,
            png_path=tmp_path / "bad.png",
            svg_path=None,
            font_set=font_set,
            palette=get_palette("dark"),
        )


def test_missing_glyph_is_reported(tmp_path: Path, font_set) -> None:
    # A private-use codepoint that no bundled font covers, so the check always
    # exercises the real missing-glyph path.
    char = "\U0010FFFD"
    assert not font_set.has_glyph(char)
    grid = make_grid(char.encode("utf-8"))
    result = render_both(
        grid,
        png_path=tmp_path / "missing.png",
        svg_path=None,
        font_set=font_set,
        palette=get_palette("dark"),
    )
    assert char in result.missing_glyphs


def test_light_and_no_color_palettes(tmp_path: Path, font_set) -> None:
    grid = make_grid(b"\x1b[31mred\x1b[0m")
    for theme in ("dark", "light", "ansi", "none"):
        result = render_both(
            grid,
            png_path=tmp_path / f"{theme}.png",
            svg_path=None,
            font_set=font_set,
            palette=get_palette(theme),
        )
        assert result.png_sha256
