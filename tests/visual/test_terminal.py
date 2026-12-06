from __future__ import annotations

import json

import pytest

from tui_capture.terminal import CaptureEmulator, Cell, CellGrid


def grid_for(data: bytes, columns: int = 20, rows: int = 4) -> CellGrid:
    emulator = CaptureEmulator(columns, rows)
    emulator.feed(data)
    return emulator.grid()


def test_text_colors_truecolor_and_named() -> None:
    grid = grid_for(
        b"\x1b[31mred\x1b[0m "
        b"\x1b[38;2;1;2;3mX\x1b[0m "
        b"\x1b[48;5;22mBG\x1b[0m"
    )
    assert grid.lines[0][0].text == "r"
    assert grid.lines[0][0].fg == "red"
    assert grid.lines[0][4].text == "X"
    assert grid.lines[0][4].fg == "010203"
    assert grid.lines[0][6].text == "B"
    assert grid.lines[0][6].bg == "005f00"
    assert grid.validate().ok


def test_bold_italic_underline_reverse_and_cursor() -> None:
    grid = grid_for(b"\x1b[1;3;4;7mZ\x1b[0m\x1b[2;3H")
    cell = grid.lines[0][0]
    assert cell.text == "Z"
    assert cell.bold and cell.italics and cell.underscore and cell.reverse
    assert grid.cursor_x == 2
    assert grid.cursor_y == 1
    assert grid.validate().ok


def test_modify_other_keys_is_not_underline() -> None:
    # Regression: pyte 0.8.2 treats CSI > 4 m as SGR 4 unless filtered.
    grid = grid_for(b"\x1b[>4m\x1b[>4;2mX")
    assert grid.lines[0][0].text == "X"
    assert not grid.lines[0][0].underscore
    assert grid.style_stats()["underline_cells"] == 0


def test_split_modify_other_keys_sequence_is_filtered() -> None:
    emulator = CaptureEmulator(10, 2)
    emulator.feed(b"\x1b[>")
    emulator.feed(b"4;2mX")
    grid = emulator.grid()
    assert grid.lines[0][0].text == "X"
    assert not grid.lines[0][0].underscore
    assert emulator.ignored_gt_sequences == 1


def test_wide_character_has_continuation_and_fits() -> None:
    grid = grid_for("A界B".encode("utf-8"), columns=10, rows=2)
    assert grid.lines[0][0].text == "A"
    assert grid.lines[0][1].text == "界"
    assert grid.lines[0][1].width == 2
    assert grid.lines[0][2].continuation
    assert grid.lines[0][3].text == "B"
    validation = grid.validate()
    assert validation.ok
    assert validation.max_row_width == 10


def test_wide_character_at_last_column_is_clipped_not_overflowed() -> None:
    grid = grid_for(b"\x1b[1;10H" + "界".encode("utf-8"), columns=10, rows=2)
    assert grid.clipped_wide_cells == 1
    assert grid.lines[0][9].text == " "
    validation = grid.validate()
    assert validation.ok
    assert validation.max_row_width == 10


def test_combining_mark_is_combined() -> None:
    grid = grid_for("e\u0301".encode("utf-8"), columns=10, rows=2)
    assert grid.lines[0][0].text == "é"
    assert grid.lines[0][0].width == 1
    assert grid.validate().ok


def test_alt_screen_save_and_restore() -> None:
    emulator = CaptureEmulator(20, 4)
    emulator.feed(b"MAIN")
    emulator.feed(b"\x1b[?1049h")
    emulator.feed(b"ALT")
    alt = emulator.grid()
    assert "ALT" in alt.plain_text()
    assert "MAIN" not in alt.plain_text()
    assert alt.alt_screen
    assert emulator.screen.alt_screen_seen
    emulator.feed(b"\x1b[?1049l")
    restored = emulator.grid()
    assert "MAIN" in restored.plain_text()
    assert not restored.alt_screen


def test_resize_updates_dimensions_and_keeps_grid_valid() -> None:
    emulator = CaptureEmulator(20, 4)
    emulator.feed(b"hello")
    emulator.resize(40, 10)
    grid = emulator.grid()
    assert (grid.columns, grid.rows) == (40, 10)
    assert len(grid.lines) == 10
    assert all(len(line) == 40 for line in grid.lines)
    assert grid.validate().ok


def test_grid_roundtrip_and_frame_hash_is_stable() -> None:
    grid = grid_for(b"\x1b[32mgreen\x1b[0m \x1b[1mbold\x1b[0m")
    encoded = grid.canonical_json()
    decoded = CellGrid.from_dict(json.loads(encoded))
    assert decoded.canonical_json() == encoded
    assert decoded.frame_sha256() == grid.frame_sha256()
    assert grid.plain_text(trim=True).startswith("green bold")


def test_out_of_bounds_cursor_is_reported() -> None:
    grid = grid_for(b"x")
    grid.cursor_x = 999
    validation = grid.validate()
    assert not validation.ok
    assert not validation.cursor_in_bounds
    assert any("cursor" in issue for issue in validation.issues)


def test_control_character_is_reported() -> None:
    grid = grid_for(b"x")
    grid.lines[0][0] = Cell(text="\x07")
    validation = grid.validate()
    assert not validation.ok
    assert validation.control_chars == 1
