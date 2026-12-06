"""Terminal emulation and cell-grid extraction.

pyte performs the VT parsing.  This module wraps pyte with the small amount of
behaviour the capture tool needs to be honest about:

* alternate-screen switching (pyte 0.8.2 does not implement 47/1047/1049),
* a canonical, serializable cell grid with explicit wide-character
  continuation cells,
* hard display-cell width validation so a screenshot cannot silently claim a
  row is inside the terminal when it is not.
"""

from __future__ import annotations

import copy
import hashlib
import json
import re
import unicodedata
from collections import defaultdict
from dataclasses import dataclass, field
from typing import Any, Dict, Iterable, List, Optional, Sequence

import pyte
from pyte import modes as pymodes
from pyte.screens import Char, Cursor, StaticDefaultDict
from wcwidth import wcswidth

from . import CELLS_SCHEMA

# Private mode numbers we care about.  pyte shifts private modes by five bits,
# so they must be intercepted before the base class does that.
_ALT_SCREEN_MODES = {47, 1047, 1049}


class CaptureScreen(pyte.Screen):
    """pyte Screen with alternate-screen save/restore."""

    def __init__(self, columns: int, lines: int) -> None:
        self._main_buffer: Optional[Dict[int, StaticDefaultDict[int, Char]]] = None
        self._main_cursor: Optional[Cursor] = None
        self._main_margins = None
        self.alt_screen_active = False
        self.alt_screen_seen = False
        super().__init__(columns, lines)

    def _new_buffer(self) -> Dict[int, StaticDefaultDict[int, Char]]:
        return defaultdict(lambda: StaticDefaultDict(self.default_char))

    def _enter_alt_screen(self) -> None:
        if self.alt_screen_active:
            return
        self._main_buffer = self.buffer
        self._main_cursor = copy.copy(self.cursor)
        self._main_margins = self.margins
        self.buffer = self._new_buffer()
        self.cursor = Cursor(0, 0, self.default_char)
        self.margins = None
        self.alt_screen_active = True
        self.alt_screen_seen = True

    def _leave_alt_screen(self) -> None:
        if not self.alt_screen_active:
            return
        if self._main_buffer is not None:
            self.buffer = self._main_buffer
        if self._main_cursor is not None:
            self.cursor = self._main_cursor
        self.margins = self._main_margins
        self._main_buffer = None
        self._main_cursor = None
        self._main_margins = None
        self.alt_screen_active = False

    def set_mode(self, *modes: int, **kwargs: Any) -> None:  # type: ignore[override]
        if kwargs.get("private") and any(m in _ALT_SCREEN_MODES for m in modes):
            self._enter_alt_screen()
        super().set_mode(*modes, **kwargs)

    def reset_mode(self, *modes: int, **kwargs: Any) -> None:  # type: ignore[override]
        if kwargs.get("private") and any(m in _ALT_SCREEN_MODES for m in modes):
            self._leave_alt_screen()
        super().reset_mode(*modes, **kwargs)

    def resize(self, lines: Optional[int] = None, columns: Optional[int] = None) -> None:  # type: ignore[override]
        # Keep the saved main buffer in step with a resize while in the
        # alternate screen.  pyte's own resize only touches the active buffer.
        super().resize(lines=lines, columns=columns)
        if self._main_buffer is not None:
            self._main_buffer = self._resize_buffer(
                self._main_buffer,
                columns if columns is not None else self.columns,
                lines if lines is not None else self.lines,
            )

    def _resize_buffer(
        self,
        buffer: Dict[int, StaticDefaultDict[int, Char]],
        columns: int,
        lines: int,
    ) -> Dict[int, StaticDefaultDict[int, Char]]:
        new_buffer: Dict[int, StaticDefaultDict[int, Char]] = defaultdict(
            lambda: StaticDefaultDict(self.default_char)
        )
        for y in range(min(lines, self.lines)):
            old_line = buffer.get(y)
            if old_line is None:
                continue
            new_line = StaticDefaultDict(self.default_char)
            for x in range(min(columns, self.columns)):
                new_line[x] = old_line[x]
            new_buffer[y] = new_line
        return new_buffer


@dataclass(frozen=True)
class Cell:
    text: str
    fg: str = "default"
    bg: str = "default"
    bold: bool = False
    italics: bool = False
    underscore: bool = False
    strikethrough: bool = False
    reverse: bool = False
    blink: bool = False
    continuation: bool = False
    width: int = 1

    def flags(self) -> str:
        out = []
        if self.bold:
            out.append("b")
        if self.italics:
            out.append("i")
        if self.underscore:
            out.append("u")
        if self.strikethrough:
            out.append("s")
        if self.reverse:
            out.append("r")
        if self.blink:
            out.append("k")
        if self.continuation:
            out.append("c")
        return "".join(out)

    def to_tuple(self) -> List[Any]:
        return [self.text, self.fg, self.bg, self.flags()]

    @classmethod
    def from_tuple(cls, value: Sequence[Any]) -> "Cell":
        text = str(value[0])
        fg = str(value[1])
        bg = str(value[2])
        flags = str(value[3]) if len(value) > 3 else ""
        return cls(
            text=text,
            fg=fg,
            bg=bg,
            bold="b" in flags,
            italics="i" in flags,
            underscore="u" in flags,
            strikethrough="s" in flags,
            reverse="r" in flags,
            blink="k" in flags,
            continuation="c" in flags,
            width=0 if "c" in flags else _cell_width(text),
        )


@dataclass
class GridValidation:
    columns: int
    rows: int
    row_widths: List[int]
    max_row_width: int
    min_row_width: int
    clipped_wide_cells: int = 0
    wide_overlaps: int = 0
    zero_width_cells: int = 0
    control_chars: int = 0
    cursor_in_bounds: bool = True
    issues: List[str] = field(default_factory=list)

    @property
    def ok(self) -> bool:
        return not self.issues

    def to_dict(self) -> Dict[str, Any]:
        return {
            "ok": self.ok,
            "columns": self.columns,
            "rows": self.rows,
            "row_widths": self.row_widths,
            "max_row_width": self.max_row_width,
            "min_row_width": self.min_row_width,
            "clipped_wide_cells": self.clipped_wide_cells,
            "wide_overlaps": self.wide_overlaps,
            "zero_width_cells": self.zero_width_cells,
            "control_chars": self.control_chars,
            "cursor_in_bounds": self.cursor_in_bounds,
            "issues": self.issues,
        }


@dataclass
class CellGrid:
    columns: int
    rows: int
    lines: List[List[Cell]]
    cursor_x: int
    cursor_y: int
    cursor_hidden: bool
    title: str
    alt_screen: bool
    clipped_wide_cells: int = 0
    wide_overlaps: int = 0
    zero_width_cells: int = 0

    def to_dict(self) -> Dict[str, Any]:
        return {
            "schema": CELLS_SCHEMA,
            "columns": self.columns,
            "rows": self.rows,
            "cursor": {
                "x": self.cursor_x,
                "y": self.cursor_y,
                "hidden": self.cursor_hidden,
            },
            "title": self.title,
            "alt_screen": self.alt_screen,
            "lines": [
                {"cells": [cell.to_tuple() for cell in line]} for line in self.lines
            ],
        }

    @classmethod
    def from_dict(cls, value: Dict[str, Any]) -> "CellGrid":
        if value.get("schema") != CELLS_SCHEMA:
            raise ValueError(
                f"unsupported cells schema: {value.get('schema')!r}"
            )
        cursor = value.get("cursor") or {}
        return cls(
            columns=int(value["columns"]),
            rows=int(value["rows"]),
            lines=[
                [Cell.from_tuple(cell) for cell in line.get("cells", [])]
                for line in value.get("lines", [])
            ],
            cursor_x=int(cursor.get("x", 0)),
            cursor_y=int(cursor.get("y", 0)),
            cursor_hidden=bool(cursor.get("hidden", True)),
            title=str(value.get("title", "")),
            alt_screen=bool(value.get("alt_screen", False)),
        )

    def canonical_json(self) -> str:
        return json.dumps(
            self.to_dict(),
            ensure_ascii=False,
            sort_keys=True,
            separators=(",", ":"),
        )

    def frame_sha256(self) -> str:
        return hashlib.sha256(self.canonical_json().encode("utf-8")).hexdigest()

    def plain_lines(self, *, trim: bool = False) -> List[str]:
        lines = []
        for line in self.lines:
            text = "".join(cell.text for cell in line if not cell.continuation)
            if trim:
                text = text.rstrip()
            lines.append(text)
        return lines

    def plain_text(self, *, trim: bool = False) -> str:
        return "\n".join(self.plain_lines(trim=trim)) + "\n"

    def style_stats(self) -> Dict[str, Any]:
        fg: set[str] = set()
        bg: set[str] = set()
        bold = italics = underscore = strikethrough = reverse = blink = 0
        non_default = 0
        for line in self.lines:
            for cell in line:
                if cell.continuation:
                    continue
                if cell.fg != "default":
                    fg.add(cell.fg)
                if cell.bg != "default":
                    bg.add(cell.bg)
                if cell.bold:
                    bold += 1
                if cell.italics:
                    italics += 1
                if cell.underscore:
                    underscore += 1
                if cell.strikethrough:
                    strikethrough += 1
                if cell.reverse:
                    reverse += 1
                if cell.blink:
                    blink += 1
                if (
                    cell.fg != "default"
                    or cell.bg != "default"
                    or cell.bold
                    or cell.italics
                    or cell.underscore
                    or cell.strikethrough
                    or cell.reverse
                    or cell.blink
                ):
                    non_default += 1
        return {
            "distinct_fg": len(fg),
            "distinct_bg": len(bg),
            "fg_colors": sorted(fg),
            "bg_colors": sorted(bg),
            "bold_cells": bold,
            "italic_cells": italics,
            "underline_cells": underscore,
            "strikethrough_cells": strikethrough,
            "reverse_cells": reverse,
            "blink_cells": blink,
            "non_default_cells": non_default,
        }

    def validate(self) -> GridValidation:
        issues: List[str] = []
        row_widths: List[int] = []
        if len(self.lines) != self.rows:
            issues.append(
                f"grid has {len(self.lines)} lines, expected {self.rows}"
            )
        clipped = self.clipped_wide_cells
        overlaps = self.wide_overlaps
        zero_width = self.zero_width_cells
        control = 0

        for y, line in enumerate(self.lines):
            if len(line) != self.columns:
                issues.append(
                    f"row {y} has {len(line)} cells, expected {self.columns}"
                )
            width_total = 0
            expect_continuation = False
            for x, cell in enumerate(line):
                if cell.continuation:
                    if not expect_continuation:
                        issues.append(
                            f"row {y} column {x}: orphan wide-character continuation"
                        )
                    expect_continuation = False
                    continue
                if expect_continuation:
                    issues.append(
                        f"row {y} column {x}: missing continuation after wide character"
                    )
                    expect_continuation = False
                width = _cell_width(cell.text)
                if width < 0:
                    issues.append(
                        f"row {y} column {x}: unprintable character {cell.text!r}"
                    )
                    width = 1
                if width == 0 and cell.text:
                    zero_width += 1
                if width == 2:
                    expect_continuation = True
                width_total += width
                if _has_control(cell.text):
                    control += 1
            if expect_continuation:
                issues.append(
                    f"row {y}: wide character at last column has no room"
                )
            row_widths.append(width_total)
            if width_total != self.columns:
                issues.append(
                    f"row {y} display width is {width_total}, expected {self.columns}"
                )
        if not (0 <= self.cursor_x < self.columns and 0 <= self.cursor_y < self.rows):
            issues.append(
                f"cursor ({self.cursor_x},{self.cursor_y}) outside "
                f"{self.columns}x{self.rows}"
            )
        if control:
            issues.append(f"grid contains {control} control character cell(s)")
        if not row_widths:
            row_widths = [0] * self.rows
        return GridValidation(
            columns=self.columns,
            rows=self.rows,
            row_widths=row_widths,
            max_row_width=max(row_widths) if row_widths else 0,
            min_row_width=min(row_widths) if row_widths else 0,
            clipped_wide_cells=clipped,
            wide_overlaps=overlaps,
            zero_width_cells=zero_width,
            control_chars=control,
            cursor_in_bounds=0 <= self.cursor_x < self.columns
            and 0 <= self.cursor_y < self.rows,
            issues=issues,
        )


# pyte 0.8.2 mis-parses the xterm modifyOtherKeys sequences
# ``CSI > 4 m`` / ``CSI > 4 ; 2 m`` as SGR 4 (underline), because it does not
# model the ``>`` private prefix.  Bubble Tea v2 emits them on startup.  They
# have no visual effect, so they are removed before pyte sees them.  The raw
# transcript retains the original bytes.
_GT_CSI_RE = re.compile(rb"\x1b\[>[0-9;]*[A-Za-z]")
_GT_CSI_PREFIX_RE = re.compile(rb"\x1b\[>[0-9;]*\Z")


class CaptureEmulator:
    """A pyte-backed terminal emulator with a lock-free caller contract.

    The caller (``PtySession``) serializes ``feed`` and ``grid`` with its own
    lock.  Keeping locking out of this class makes it usable in unit tests.
    """

    def __init__(self, columns: int, rows: int) -> None:
        self.columns = columns
        self.rows = rows
        self.screen = CaptureScreen(columns, rows)
        self.stream = pyte.ByteStream(self.screen)
        self.feed_errors: List[str] = []
        self._pending_gt = b""
        self.ignored_gt_sequences = 0

    def resize(self, columns: int, rows: int) -> None:
        self.columns = columns
        self.rows = rows
        self.screen.resize(columns=columns, lines=rows)

    def _filter_nonvisual_csi(self, data: bytes) -> bytes:
        buf = self._pending_gt + data
        self._pending_gt = b""
        if not buf:
            return b""
        index = buf.rfind(b"\x1b[>")
        if index != -1:
            tail = buf[index:]
            if _GT_CSI_PREFIX_RE.fullmatch(tail):
                # Hold an incomplete ``CSI > ...`` sequence until the next
                # read so a split escape cannot leak into pyte.
                self._pending_gt = tail
                buf = buf[:index]
        buf, count = _GT_CSI_RE.subn(b"", buf)
        self.ignored_gt_sequences += count
        return buf

    def feed(self, data: bytes) -> None:
        try:
            self.stream.feed(self._filter_nonvisual_csi(data))
        except Exception as exc:  # pragma: no cover - defensive against pyte
            # Keep the session alive; the transcript remains available and the
            # grid validation will show what was captured.
            self.feed_errors.append(f"{type(exc).__name__}: {exc}")

    def grid(self) -> CellGrid:
        return _grid_from_screen(self.screen, self.columns, self.rows)


def _grid_from_screen(screen: CaptureScreen, columns: int, rows: int) -> CellGrid:
    lines: List[List[Cell]] = []
    clipped = 0
    overlaps = 0
    zero_width = 0

    for y in range(rows):
        source = screen.buffer[y]
        line: List[Cell] = []
        x = 0
        while x < columns:
            char: Char = source[x]
            text = char.data
            width = _cell_width(text) if text else 0
            if width < 0:
                width = 1
            if width == 0 and text:
                # pyte normally merges combining marks into the previous cell.
                zero_width += 1
                width = 1
            if width == 2:
                if x == columns - 1:
                    # A wide glyph cannot occupy the final cell.  Clip it
                    # rather than emit a row wider than the terminal.
                    clipped += 1
                    line.append(_make_cell(" ", char, width=1))
                    x += 1
                    continue
                next_char: Char = source[x + 1]
                if next_char.data not in ("", " "):
                    overlaps += 1
                    line.append(_make_cell(" ", char, width=1))
                    x += 1
                    continue
                line.append(_make_cell(text, char, width=2))
                line.append(
                    Cell(
                        text="",
                        fg=char.fg,
                        bg=char.bg,
                        continuation=True,
                        width=0,
                    )
                )
                x += 2
                continue
            if width == 0:
                # Empty stub that was not consumed above: represent it as a
                # continuation cell so the row still has `columns` cells.
                line.append(
                    Cell(
                        text="",
                        fg=char.fg,
                        bg=char.bg,
                        continuation=True,
                        width=0,
                    )
                )
                x += 1
                continue
            line.append(_make_cell(text, char, width=1))
            x += 1
        # Defensive: keep exactly `columns` cells even if the loop above
        # changed shape unexpectedly.
        if len(line) > columns:
            line = line[:columns]
        while len(line) < columns:
            line.append(Cell(text=" "))
        lines.append(line)

    cursor = screen.cursor
    return CellGrid(
        columns=columns,
        rows=rows,
        lines=lines,
        cursor_x=max(0, min(columns - 1, cursor.x)),
        cursor_y=max(0, min(rows - 1, cursor.y)),
        cursor_hidden=bool(cursor.hidden),
        title=screen.title or "",
        alt_screen=bool(screen.alt_screen_active),
        clipped_wide_cells=clipped,
        wide_overlaps=overlaps,
        zero_width_cells=zero_width,
    )


def _make_cell(text: str, char: Char, *, width: int) -> Cell:
    return Cell(
        text=text,
        fg=char.fg,
        bg=char.bg,
        bold=bool(char.bold),
        italics=bool(char.italics),
        underscore=bool(char.underscore),
        strikethrough=bool(char.strikethrough),
        reverse=bool(char.reverse),
        blink=bool(char.blink),
        continuation=False,
        width=width,
    )


def _cell_width(text: str) -> int:
    if text == "":
        return 0
    width = wcswidth(text)
    if width < 0:
        # wcswidth returns -1 for a string containing a non-printable
        # character.  Keep a non-negative width so validation can report the
        # control character separately.
        return 1
    return width


def _has_control(text: str) -> bool:
    for ch in text:
        category = unicodedata.category(ch)
        if category in {"Cc", "Cf"} and ch not in {"\u200d", "\ufe0f"}:
            return True
    return False


def summarize_modes(screen: pyte.Screen) -> Dict[str, bool]:
    return {
        "autowrap": pymodes.DECAWM in screen.mode,
        "insert": pymodes.IRM in screen.mode,
        "origin": pymodes.DECOM in screen.mode,
        "cursor_visible": not screen.cursor.hidden,
    }


def iter_cells(grid: CellGrid) -> Iterable[Cell]:
    for line in grid.lines:
        yield from line
