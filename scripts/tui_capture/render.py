"""Faithful PNG/SVG rendering of an emulated terminal cell grid.

The renderer never invents cells.  It draws exactly the grid produced by pyte,
with a real monospace font, and fails when the grid is not internally
consistent.  Missing glyphs are recorded rather than silently replaced with a
different character.
"""

from __future__ import annotations

import hashlib
import os
import shutil
import subprocess
import xml.sax.saxutils as xml_escape
from dataclasses import dataclass, field
from pathlib import Path
from typing import Dict, Iterable, List, Optional, Sequence, Set, Tuple

from PIL import Image, ImageDraw, ImageFont
from fontTools.ttLib import TTFont

from .palette import Palette, get_palette
from .terminal import Cell, CellGrid

FONT_CANDIDATES = (
    "/usr/share/fonts/TTF/JetBrainsMono-Regular.ttf",
    "/usr/share/fonts/truetype/jetbrains-mono/JetBrainsMono-Regular.ttf",
    "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
    "/usr/share/fonts/TTF/DejaVuSansMono.ttf",
    "/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf",
    "/usr/share/fonts/liberation/LiberationMono-Regular.ttf",
    "/usr/share/fonts/noto/NotoSansMono-Regular.ttf",
)


@dataclass
class FontSet:
    regular_path: Path
    bold_path: Path
    italic_path: Path
    bold_italic_path: Path
    size: int
    regular: ImageFont.FreeTypeFont
    bold: ImageFont.FreeTypeFont
    italic: ImageFont.FreeTypeFont
    bold_italic: ImageFont.FreeTypeFont
    cell_width: int
    cell_height: int
    ascent: int
    descent: int
    family: str
    sha256: Dict[str, str] = field(default_factory=dict)
    cmap: Set[int] = field(default_factory=set)

    def font(self, *, bold: bool = False, italic: bool = False) -> ImageFont.FreeTypeFont:
        if bold and italic:
            return self.bold_italic
        if bold:
            return self.bold
        if italic:
            return self.italic
        return self.regular

    def has_glyph(self, char: str) -> bool:
        if not char or char.isspace():
            return True
        return all(ord(cp) in self.cmap for cp in char)

    def missing_glyphs(self, grid: CellGrid) -> List[str]:
        missing: Set[str] = set()
        for line in grid.lines:
            for cell in line:
                if cell.continuation or not cell.text:
                    continue
                if not self.has_glyph(cell.text):
                    missing.add(cell.text)
        return sorted(missing)

    def to_dict(self) -> Dict[str, object]:
        return {
            "family": self.family,
            "size": self.size,
            "cell_width": self.cell_width,
            "cell_height": self.cell_height,
            "ascent": self.ascent,
            "descent": self.descent,
            "files": {
                "regular": str(self.regular_path),
                "bold": str(self.bold_path),
                "italic": str(self.italic_path),
                "bold_italic": str(self.bold_italic_path),
            },
            "sha256": dict(sorted(self.sha256.items())),
            "glyph_coverage": {
                "cmap_codepoints": len(self.cmap),
                "cjk_sample": self.has_glyph("界"),
                "emoji_sample": self.has_glyph("😀"),
            },
        }


def discover_font(explicit: Optional[str] = None) -> Path:
    if explicit:
        path = Path(explicit).expanduser()
        if not path.is_file():
            raise FileNotFoundError(f"font not found: {path}")
        return path.resolve()
    env = os.environ.get("TUI_CAPTURE_FONT")
    if env:
        path = Path(env).expanduser()
        if not path.is_file():
            raise FileNotFoundError(f"TUI_CAPTURE_FONT not found: {path}")
        return path.resolve()
    for candidate in FONT_CANDIDATES:
        path = Path(candidate)
        if path.is_file():
            return path.resolve()
    fc_match = shutil.which("fc-match")
    if fc_match:
        try:
            result = subprocess.run(
                [fc_match, "-f", "%{file}", "monospace"],
                check=True,
                capture_output=True,
                text=True,
                timeout=5,
            )
            path = Path(result.stdout.strip())
            if path.is_file():
                return path.resolve()
        except (subprocess.SubprocessError, OSError):
            pass
    raise FileNotFoundError(
        "no monospace font found; pass --font or set TUI_CAPTURE_FONT"
    )


def _variant_path(regular: Path, suffix: str) -> Path:
    name = regular.name
    stem = regular.stem
    if stem.endswith("-Regular"):
        candidate = regular.with_name(stem[: -len("-Regular")] + suffix + regular.suffix)
    elif stem.endswith("Regular"):
        candidate = regular.with_name(stem[: -len("Regular")] + suffix + regular.suffix)
    else:
        candidate = regular.with_name(stem + suffix + regular.suffix)
    return candidate if candidate.is_file() else regular


def _sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def load_font_set(
    font_path: Optional[str] = None,
    *,
    size: int = 15,
    allow_non_mono: bool = False,
) -> FontSet:
    regular_path = discover_font(font_path)
    bold_path = _variant_path(regular_path, "-Bold")
    italic_path = _variant_path(regular_path, "-Italic")
    bold_italic_path = _variant_path(regular_path, "-BoldItalic")

    regular = ImageFont.truetype(str(regular_path), size)
    bold = ImageFont.truetype(str(bold_path), size)
    italic = ImageFont.truetype(str(italic_path), size)
    bold_italic = ImageFont.truetype(str(bold_italic_path), size)

    widths = {round(regular.getlength(chr(cp)), 2) for cp in range(32, 127)}
    if len(widths) > 1 and not allow_non_mono:
        raise ValueError(
            f"font {regular_path} is not monospaced (ASCII widths: {sorted(widths)[:5]})"
        )
    cell_width = max(1, int(round(regular.getlength("M"))))
    ascent, descent = regular.getmetrics()
    cell_height = max(1, ascent + descent)
    family = regular.getname()[0] or regular_path.stem

    cmap: Set[int] = set()
    try:
        tt = TTFont(str(regular_path), fontNumber=0)
        best = tt.getBestCmap() or {}
        cmap = set(best.keys())
        tt.close()
    except Exception:
        # Coverage is advisory; rendering still works with Pillow's fallback.
        cmap = set()

    hashes = {
        "regular": _sha256(regular_path),
        "bold": _sha256(bold_path),
        "italic": _sha256(italic_path),
        "bold_italic": _sha256(bold_italic_path),
    }
    return FontSet(
        regular_path=regular_path,
        bold_path=bold_path,
        italic_path=italic_path,
        bold_italic_path=bold_italic_path,
        size=size,
        regular=regular,
        bold=bold,
        italic=italic,
        bold_italic=bold_italic,
        cell_width=cell_width,
        cell_height=cell_height,
        ascent=ascent,
        descent=descent,
        family=family,
        sha256=hashes,
        cmap=cmap,
    )


@dataclass
class RenderResult:
    png_path: Optional[Path]
    svg_path: Optional[Path]
    width: int
    height: int
    grid_width: int
    grid_height: int
    caption_height: int
    missing_glyphs: List[str]
    png_sha256: str = ""
    svg_sha256: str = ""

    def to_dict(self) -> Dict[str, object]:
        return {
            "png": str(self.png_path) if self.png_path else None,
            "svg": str(self.svg_path) if self.svg_path else None,
            "width": self.width,
            "height": self.height,
            "grid_width": self.grid_width,
            "grid_height": self.grid_height,
            "caption_height": self.caption_height,
            "missing_glyphs": self.missing_glyphs,
            "png_sha256": self.png_sha256,
            "svg_sha256": self.svg_sha256,
        }


def _resolve_cell_colors(cell: Cell, palette: Palette) -> Tuple[Tuple[int, int, int], Tuple[int, int, int]]:
    fg = palette.resolve(cell.fg, background=False)
    bg = palette.resolve(cell.bg, background=True)
    if cell.reverse:
        fg, bg = bg, fg
    return fg, bg


def _caption_text(
    caption: Optional[Sequence[str]],
    *,
    label: str,
    capture_name: str,
    fixture_id: Optional[str],
    screen: Optional[str],
    theme: str,
    columns: int,
    rows: int,
) -> List[str]:
    if caption is None:
        return []
    if isinstance(caption, str):
        return [caption]
    lines = list(caption)
    if lines:
        return lines
    fixture = f"TEST FIXTURE {fixture_id}" if fixture_id else "CAPTURE"
    screen_part = f" · {screen}" if screen else ""
    return [
        f"{fixture}{screen_part} · {capture_name} · {columns}x{rows} · {theme}",
        f"label: {label} · rendered from recorded terminal cells, not a mockup",
    ]


def render_png(
    grid: CellGrid,
    out_path: Path,
    *,
    font_set: FontSet,
    palette: Palette,
    caption: Optional[Sequence[str]] = None,
    label: str = "",
    capture_name: str = "",
    fixture_id: Optional[str] = None,
    screen: Optional[str] = None,
    theme: str = "dark",
) -> RenderResult:
    validation = grid.validate()
    if not validation.ok:
        raise ValueError(
            "refusing to render an out-of-bounds grid: "
            + "; ".join(validation.issues[:5])
        )

    grid_w = grid.columns * font_set.cell_width
    grid_h = grid.rows * font_set.cell_height
    caption_lines = _caption_text(
        caption,
        label=label,
        capture_name=capture_name,
        fixture_id=fixture_id,
        screen=screen,
        theme=theme,
        columns=grid.columns,
        rows=grid.rows,
    )
    caption_font = ImageFont.truetype(str(font_set.regular_path), max(10, font_set.size - 4))
    caption_line_h = max(12, font_set.cell_height - 3)
    caption_h = 0 if not caption_lines else 8 + caption_line_h * len(caption_lines)
    total_w = grid_w
    total_h = grid_h + caption_h

    image = Image.new("RGB", (total_w, total_h), palette.resolve("default", background=True))
    draw = ImageDraw.Draw(image)

    for y, line in enumerate(grid.lines):
        for x, cell in enumerate(line):
            if cell.continuation:
                continue
            fg, bg = _resolve_cell_colors(cell, palette)
            width_cells = 2 if cell.width == 2 else 1
            x0 = x * font_set.cell_width
            y0 = y * font_set.cell_height
            x1 = x0 + width_cells * font_set.cell_width
            y1 = y0 + font_set.cell_height
            if bg != palette.resolve("default", background=True):
                draw.rectangle([x0, y0, x1 - 1, y1 - 1], fill=bg)
            if not cell.text:
                continue
            font = font_set.font(bold=cell.bold, italic=cell.italics)
            baseline = y0 + font_set.ascent
            draw.text((x0, y0), cell.text, font=font, fill=fg, anchor="la")
            if cell.underscore:
                draw.line(
                    [(x0, baseline + 1), (x1 - 1, baseline + 1)],
                    fill=fg,
                    width=1,
                )
            if cell.strikethrough:
                draw.line(
                    [(x0, y0 + font_set.cell_height // 2), (x1 - 1, y0 + font_set.cell_height // 2)],
                    fill=fg,
                    width=1,
                )

    if not grid.cursor_hidden and 0 <= grid.cursor_y < grid.rows and 0 <= grid.cursor_x < grid.columns:
        x0 = grid.cursor_x * font_set.cell_width
        y0 = grid.cursor_y * font_set.cell_height
        draw.rectangle(
            [x0, y0, x0 + font_set.cell_width - 1, y0 + font_set.cell_height - 1],
            outline=palette.resolve(palette.cursor),
            width=2,
        )

    if caption_lines:
        draw.rectangle(
            [0, grid_h, total_w - 1, total_h - 1],
            fill=palette.resolve("default", background=True),
        )
        draw.line(
            [(0, grid_h), (total_w - 1, grid_h)],
            fill=palette.resolve("default", background=True),
            width=1,
        )
        y = grid_h + 4
        for line in caption_lines:
            draw.text(
                (font_set.cell_width, y),
                line,
                font=caption_font,
                fill=palette.resolve("default", background=False),
                anchor="la",
            )
            y += caption_line_h

    out_path.parent.mkdir(parents=True, exist_ok=True)
    image.save(out_path, format="PNG", optimize=False, compress_level=9)
    digest = _sha256(out_path)
    return RenderResult(
        png_path=out_path,
        svg_path=None,
        width=total_w,
        height=total_h,
        grid_width=grid_w,
        grid_height=grid_h,
        caption_height=caption_h,
        missing_glyphs=font_set.missing_glyphs(grid),
        png_sha256=digest,
    )


def _svg_color(value: Tuple[int, int, int]) -> str:
    return "#%02x%02x%02x" % value


def _xml(value: str) -> str:
    return xml_escape.escape(value, {'"': "&quot;"})


def render_svg(
    grid: CellGrid,
    out_path: Path,
    *,
    font_set: FontSet,
    palette: Palette,
    caption: Optional[Sequence[str]] = None,
    label: str = "",
    capture_name: str = "",
    fixture_id: Optional[str] = None,
    screen: Optional[str] = None,
    theme: str = "dark",
) -> RenderResult:
    validation = grid.validate()
    if not validation.ok:
        raise ValueError(
            "refusing to render an out-of-bounds grid: "
            + "; ".join(validation.issues[:5])
        )
    grid_w = grid.columns * font_set.cell_width
    grid_h = grid.rows * font_set.cell_height
    caption_lines = _caption_text(
        caption,
        label=label,
        capture_name=capture_name,
        fixture_id=fixture_id,
        screen=screen,
        theme=theme,
        columns=grid.columns,
        rows=grid.rows,
    )
    caption_font_size = max(10, font_set.size - 4)
    caption_line_h = max(12, font_set.cell_height - 3)
    caption_h = 0 if not caption_lines else 8 + caption_line_h * len(caption_lines)
    total_w = grid_w
    total_h = grid_h + caption_h

    parts: List[str] = []
    parts.append('<?xml version="1.0" encoding="UTF-8"?>')
    parts.append(
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{total_w}" height="{total_h}" '
        f'viewBox="0 0 {total_w} {total_h}" role="img">'
    )
    title = f"{fixture_id or 'Kurcl'} {capture_name}".strip()
    parts.append(f"<title>{_xml(title)}</title>")
    parts.append(
        "<desc>Rendered from recorded terminal cells by tui-capture; not a mockup.</desc>"
    )
    parts.append(
        f'<rect x="0" y="0" width="{total_w}" height="{total_h}" '
        f'fill="{_svg_color(palette.resolve("default", background=True))}"/>'
    )
    default_bg = palette.resolve("default", background=True)
    default_fg = palette.resolve("default", background=False)
    family = _xml(font_set.family)
    for y, line in enumerate(grid.lines):
        for x, cell in enumerate(line):
            if cell.continuation:
                continue
            fg, bg = _resolve_cell_colors(cell, palette)
            width_cells = 2 if cell.width == 2 else 1
            x0 = x * font_set.cell_width
            y0 = y * font_set.cell_height
            if bg != default_bg:
                parts.append(
                    f'<rect x="{x0}" y="{y0}" width="{width_cells * font_set.cell_width}" '
                    f'height="{font_set.cell_height}" fill="{_svg_color(bg)}"/>'
                )
            if not cell.text:
                continue
            if (
                cell.text == " "
                and not cell.underscore
                and not cell.strikethrough
            ):
                continue
            attrs = [
                f'x="{x0}"',
                f'y="{y0 + font_set.ascent}"',
                f'fill="{_svg_color(fg)}"',
                f'font-family="{family}, monospace"',
                f'font-size="{font_set.size}"',
            ]
            if cell.bold:
                attrs.append('font-weight="bold"')
            if cell.italics:
                attrs.append('font-style="italic"')
            parts.append(f"<text {' '.join(attrs)}>{_xml(cell.text)}</text>")
            if cell.underscore:
                parts.append(
                    f'<line x1="{x0}" y1="{y0 + font_set.ascent + 1}" '
                    f'x2="{x0 + width_cells * font_set.cell_width - 1}" '
                    f'y2="{y0 + font_set.ascent + 1}" stroke="{_svg_color(fg)}"/>'
                )
            if cell.strikethrough:
                parts.append(
                    f'<line x1="{x0}" y1="{y0 + font_set.cell_height // 2}" '
                    f'x2="{x0 + width_cells * font_set.cell_width - 1}" '
                    f'y2="{y0 + font_set.cell_height // 2}" stroke="{_svg_color(fg)}"/>'
                )
    if not grid.cursor_hidden and 0 <= grid.cursor_y < grid.rows and 0 <= grid.cursor_x < grid.columns:
        x0 = grid.cursor_x * font_set.cell_width
        y0 = grid.cursor_y * font_set.cell_height
        parts.append(
            f'<rect x="{x0}" y="{y0}" width="{font_set.cell_width}" '
            f'height="{font_set.cell_height}" fill="none" '
            f'stroke="{_svg_color(palette.resolve(palette.cursor))}" stroke-width="2"/>'
        )
    if caption_lines:
        parts.append(
            f'<rect x="0" y="{grid_h}" width="{total_w}" height="{caption_h}" '
            f'fill="{_svg_color(default_bg)}"/>'
        )
        y = grid_h + 4
        for line in caption_lines:
            parts.append(
                f'<text x="{font_set.cell_width}" y="{y + caption_font_size}" '
                f'fill="{_svg_color(default_fg)}" font-family="{family}, monospace" '
                f'font-size="{caption_font_size}">{_xml(line)}</text>'
            )
            y += caption_line_h
    parts.append("</svg>")
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text("\n".join(parts) + "\n", encoding="utf-8")
    return RenderResult(
        png_path=None,
        svg_path=out_path,
        width=total_w,
        height=total_h,
        grid_width=grid_w,
        grid_height=grid_h,
        caption_height=caption_h,
        missing_glyphs=font_set.missing_glyphs(grid),
        png_sha256="",
        svg_sha256=_sha256(out_path),
    )


def render_both(
    grid: CellGrid,
    *,
    png_path: Path,
    svg_path: Optional[Path],
    font_set: FontSet,
    palette: Palette,
    caption: Optional[Sequence[str]] = None,
    label: str = "",
    capture_name: str = "",
    fixture_id: Optional[str] = None,
    screen: Optional[str] = None,
    theme: str = "dark",
) -> RenderResult:
    result = render_png(
        grid,
        png_path,
        font_set=font_set,
        palette=palette,
        caption=caption,
        label=label,
        capture_name=capture_name,
        fixture_id=fixture_id,
        screen=screen,
        theme=theme,
    )
    if svg_path is not None:
        svg_result = render_svg(
            grid,
            svg_path,
            font_set=font_set,
            palette=palette,
            caption=caption,
            label=label,
            capture_name=capture_name,
            fixture_id=fixture_id,
            screen=screen,
            theme=theme,
        )
        result.svg_path = svg_path
        result.svg_sha256 = svg_result.svg_sha256
    return result
