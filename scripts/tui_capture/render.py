"""Faithful PNG/SVG rendering of an emulated terminal cell grid.

The renderer never invents cells.  It draws exactly the grid produced by pyte,
honours the recorded display-cell width (a wide glyph occupies two cells), and
falls back per cell to any font whose cmap actually covers the character.  A
glyph that no font covers is recorded as missing and left blank; it is never
replaced with a tofu box that could be mistaken for real content.

Every glyph is rasterised into a tile exactly the size of its cell box before
being composited, so painted pixels cannot leak outside the recorded bounds.
"""

from __future__ import annotations

import hashlib
import os
import shutil
import subprocess
import xml.sax.saxutils as xml_escape
from dataclasses import dataclass, field
from pathlib import Path
from typing import Dict, List, Optional, Sequence, Set, Tuple

from PIL import Image, ImageDraw, ImageFont
from fontTools.ttLib import TTFont

from . import fonts as fontlib
from .fonts import CoverageRow, FontFace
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

COLOR_EMOJI_SIZES = (109, 128, 136, 160)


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
    faces: List[FontFace] = field(default_factory=list)
    coverage: List[CoverageRow] = field(default_factory=list)
    notes: List[str] = field(default_factory=list)
    prefer_color_emoji: bool = True
    _handles: Dict[Tuple[str, int], ImageFont.FreeTypeFont] = field(
        default_factory=dict, repr=False
    )
    _masks: Dict[Tuple[str, str, bool, bool, int, int], Image.Image] = field(
        default_factory=dict, repr=False
    )
    _color: Dict[Tuple[str, str, int, int], Image.Image] = field(
        default_factory=dict, repr=False
    )

    # ------------------------------------------------------------------ faces
    @property
    def primary_face(self) -> Optional[FontFace]:
        for face in self.faces:
            if face.path == self.regular_path.resolve():
                return face
        return self.faces[0] if self.faces else None

    def face_for(self, text: str) -> Optional[FontFace]:
        if not text:
            return None
        primary = self.primary_face
        if primary is not None and primary.covers(text):
            return primary
        for face in self.faces:
            if face is primary:
                continue
            if face.covers(text):
                return face
        return None

    def has_glyph(self, char: str) -> bool:
        if not char or char.isspace():
            return True
        return self.face_for(char) is not None

    def missing_glyphs(self, grid: CellGrid) -> List[str]:
        missing: Set[str] = set()
        for line in grid.lines:
            for cell in line:
                if cell.continuation or not cell.text:
                    continue
                if not self.has_glyph(cell.text):
                    missing.add(cell.text)
        return sorted(missing)

    def coverage_rows(self) -> List[CoverageRow]:
        return fontlib.coverage(self.faces)

    def font(self, *, bold: bool = False, italic: bool = False) -> ImageFont.FreeTypeFont:
        if bold and italic:
            return self.bold_italic
        if bold:
            return self.bold
        if italic:
            return self.italic
        return self.regular

    def _face_font(self, face: FontFace, size: int) -> ImageFont.FreeTypeFont:
        key = (str(face.path), size)
        handle = self._handles.get(key)
        if handle is None:
            handle = ImageFont.truetype(str(face.path), size)
            self._handles[key] = handle
        return handle

    def _face_font_primary(
        self, face: FontFace, bold: bool, italic: bool
    ) -> ImageFont.FreeTypeFont:
        if face is self.primary_face:
            return self.font(bold=bold, italic=italic)
        return self._face_font(face, self.size)

    # --------------------------------------------------------------- coverage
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
            "fallback_chain": [face.to_dict() for face in self.faces],
            "coverage": fontlib.coverage_dict(self.coverage_rows()),
            "coverage_missing_categories": [
                row.category for row in self.coverage_rows() if not row.ok
            ],
            "notes": list(self.notes),
            "prefer_color_emoji": self.prefer_color_emoji,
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


def _is_color_bitmap(path: Path) -> bool:
    try:
        tt = TTFont(str(path), fontNumber=0, lazy=True)
        color = any(table in tt for table in ("CBDT", "sbix", "COLR"))
        tt.close()
        return color
    except Exception:
        return False


def load_font_set(
    font_path: Optional[str] = None,
    *,
    size: int = 15,
    allow_non_mono: bool = False,
    font_dir: Optional[str] = None,
    prefer_color_emoji: bool = True,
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
        cmap = set()

    hashes = {
        "regular": _sha256(regular_path),
        "bold": _sha256(bold_path),
        "italic": _sha256(italic_path),
        "bold_italic": _sha256(bold_italic_path),
    }

    previous = os.environ.get("TUI_CAPTURE_FONT_DIR")
    if font_dir:
        os.environ["TUI_CAPTURE_FONT_DIR"] = font_dir
    try:
        faces, notes = fontlib.discover_faces(
            regular_path, prefer_color_emoji=prefer_color_emoji
        )
    finally:
        if font_dir:
            if previous is None:
                os.environ.pop("TUI_CAPTURE_FONT_DIR", None)
            else:
                os.environ["TUI_CAPTURE_FONT_DIR"] = previous

    font_set = FontSet(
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
        faces=faces,
        notes=notes,
        prefer_color_emoji=prefer_color_emoji,
    )
    font_set.coverage = font_set.coverage_rows()
    return font_set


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
    glyph_sources: Dict[str, int] = field(default_factory=dict)
    unicode_categories: Dict[str, Dict[str, object]] = field(default_factory=dict)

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
            "glyph_sources": dict(sorted(self.glyph_sources.items())),
            "unicode_categories": self.unicode_categories,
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


def _tint(mask: Image.Image, color: Tuple[int, int, int]) -> Image.Image:
    tinted = Image.new("RGBA", mask.size, (*color, 0))
    tinted.putalpha(mask)
    return tinted


def _glyph_mask(
    font_set: FontSet,
    face: FontFace,
    text: str,
    *,
    bold: bool,
    italic: bool,
    box_w: int,
    box_h: int,
) -> Image.Image:
    key = (str(face.path), text, bold, italic, box_w, box_h)
    cached = font_set._masks.get(key)
    if cached is not None:
        return cached
    mask = Image.new("L", (box_w, box_h), 0)
    draw = ImageDraw.Draw(mask)
    font = font_set._face_font_primary(face, bold, italic)
    baseline = font_set.ascent
    draw.text((0, baseline), text, font=font, fill=255, anchor="ls")
    font_set._masks[key] = mask
    return mask


def _color_emoji_tile(
    font_set: FontSet,
    face: FontFace,
    text: str,
    *,
    box_w: int,
    box_h: int,
) -> Optional[Image.Image]:
    key = (str(face.path), text, box_w, box_h)
    cached = font_set._color.get(key)
    if cached is not None:
        return cached
    font = None
    native = None
    for size in COLOR_EMOJI_SIZES:
        try:
            font = ImageFont.truetype(str(face.path), size)
            native = size
            break
        except OSError:
            continue
    if font is None or native is None:
        return None
    canvas = Image.new("RGBA", (native + 8, native + 8), (0, 0, 0, 0))
    draw = ImageDraw.Draw(canvas)
    try:
        draw.text((4, 4), text, font=font, embedded_color=True, anchor="la")
    except Exception:
        draw.text((4, 4), text, font=font, anchor="la")
    bbox = canvas.getbbox()
    if bbox is None:
        return None
    glyph = canvas.crop(bbox)
    scale = min(box_w / glyph.width, box_h / glyph.height)
    target_w = max(1, int(glyph.width * scale))
    target_h = max(1, int(glyph.height * scale))
    glyph = glyph.resize((target_w, target_h), Image.LANCZOS)
    tile = Image.new("RGBA", (box_w, box_h), (0, 0, 0, 0))
    tile.paste(glyph, ((box_w - target_w) // 2, (box_h - target_h) // 2), glyph)
    font_set._color[key] = tile
    return tile


def _face_is_color(font_set: FontSet, face: FontFace) -> bool:
    return face.kind == "emoji-color" or _is_color_bitmap(face.path)


def _draw_cell(
    image: Image.Image,
    font_set: FontSet,
    cell: Cell,
    x0: int,
    y0: int,
    box_w: int,
    box_h: int,
    fg: Tuple[int, int, int],
    sources: Dict[str, int],
) -> bool:
    """Draw one cell glyph into an exact-size tile. Returns False if missing."""
    if not cell.text:
        return True
    face = font_set.face_for(cell.text)
    if face is None:
        sources["missing"] = sources.get("missing", 0) + 1
        return False
    if face.kind in {"cjk", "emoji-color"} and face.pinned:
        source_key = f"pinned:{face.family}"
    elif face is font_set.primary_face:
        source_key = "primary"
    else:
        source_key = f"fallback:{face.family}"
    if _face_is_color(font_set, face):
        tile = _color_emoji_tile(font_set, face, cell.text, box_w=box_w, box_h=box_h)
        if tile is not None:
            image.paste(tile, (x0, y0), tile)
            sources[source_key] = sources.get(source_key, 0) + 1
            return True
    mask = _glyph_mask(
        font_set,
        face,
        cell.text,
        bold=cell.bold,
        italic=cell.italics,
        box_w=box_w,
        box_h=box_h,
    )
    tinted = _tint(mask, fg)
    image.paste(tinted, (x0, y0), tinted)
    sources[source_key] = sources.get(source_key, 0) + 1
    return True


def _unused_bounds_check() -> None:  # pragma: no cover - documentation only
    """Painted pixels are clipped by construction: every glyph is drawn into a
    tile of exactly ``box_w × box_h`` and pasted at the cell origin."""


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
    sources: Dict[str, int] = {}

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
            ok = _draw_cell(
                image,
                font_set,
                cell,
                x0,
                y0,
                width_cells * font_set.cell_width,
                font_set.cell_height,
                fg,
                sources,
            )
            if not ok:
                continue
            if cell.underscore:
                draw.line([(x0, y0 + font_set.ascent + 1), (x1 - 1, y0 + font_set.ascent + 1)], fill=fg, width=1)
            if cell.strikethrough:
                draw.line([(x0, y0 + font_set.cell_height // 2), (x1 - 1, y0 + font_set.cell_height // 2)], fill=fg, width=1)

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
        glyph_sources=sources,
        unicode_categories=fontlib.coverage_dict(font_set.coverage),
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
    sources: Dict[str, int] = {}
    for y, line in enumerate(grid.lines):
        y0 = y * font_set.cell_height
        # Backgrounds: merge consecutive cells that share a non-default colour.
        bg_start = None
        bg_key = None
        for x, cell in enumerate(line):
            if cell.continuation:
                continue
            _fg, bg = _resolve_cell_colors(cell, palette)
            width_cells = 2 if cell.width == 2 else 1
            if bg != default_bg:
                if bg_key == bg and bg_start is not None:
                    bg_cells = bg_cells + width_cells
                else:
                    if bg_start is not None:
                        parts.append(
                            f'<rect x="{bg_start}" y="{y0}" width="{bg_cells * font_set.cell_width}" '
                            f'height="{font_set.cell_height}" fill="{_svg_color(bg_key)}"/>'
                        )
                    bg_start = x * font_set.cell_width
                    bg_key = bg
                    bg_cells = width_cells
            elif bg_start is not None:
                parts.append(
                    f'<rect x="{bg_start}" y="{y0}" width="{bg_cells * font_set.cell_width}" '
                    f'height="{font_set.cell_height}" fill="{_svg_color(bg_key)}"/>'
                )
                bg_start = None
                bg_key = None
        if bg_start is not None:
            parts.append(
                f'<rect x="{bg_start}" y="{y0}" width="{bg_cells * font_set.cell_width}" '
                f'height="{font_set.cell_height}" fill="{_svg_color(bg_key)}"/>'
            )

        # Text: merge runs of single-width cells that share a font/colour/style.
        run_text: list[str] = []
        run_attrs: tuple | None = None
        run_x = 0

        def flush_run() -> None:
            nonlocal run_text, run_attrs, run_x
            if not run_text or run_attrs is None:
                run_text = []
                run_attrs = None
                return
            fg_c, face_c, bold_c, italic_c = run_attrs
            attrs = [
                f'x="{run_x}"',
                f'y="{y0 + font_set.ascent}"',
                f'fill="{_svg_color(fg_c)}"',
                f'font-family="{_xml(face_c.family)}, monospace"',
                f'font-size="{font_set.size}"',
                'style="white-space:pre"',
            ]
            if bold_c and face_c is font_set.primary_face:
                attrs.append('font-weight="bold"')
            if italic_c and face_c is font_set.primary_face:
                attrs.append('font-style="italic"')
            parts.append(f"<text {' '.join(attrs)}>{_xml(''.join(run_text))}</text>")
            run_text = []
            run_attrs = None

        for x, cell in enumerate(line):
            if cell.continuation:
                continue
            fg, _bg = _resolve_cell_colors(cell, palette)
            width_cells = 2 if cell.width == 2 else 1
            x0 = x * font_set.cell_width
            if not cell.text:
                flush_run()
                continue
            face = font_set.face_for(cell.text)
            if face is None:
                sources["missing"] = sources.get("missing", 0) + 1
                flush_run()
                continue
            source_key = (
                "primary"
                if face is font_set.primary_face
                else f"fallback:{face.family}"
            )
            sources[source_key] = sources.get(source_key, 0) + 1
            key = (fg, face, cell.bold, cell.italics)
            if width_cells == 1 and run_text and run_attrs == key:
                run_text.append(cell.text)
            else:
                flush_run()
                if width_cells == 1:
                    run_text = [cell.text]
                    run_attrs = key
                    run_x = x0
                else:
                    # Wide glyph: emit alone so its 2-cell advance is explicit.
                    attrs = [
                        f'x="{x0}"',
                        f'y="{y0 + font_set.ascent}"',
                        f'fill="{_svg_color(fg)}"',
                        f'font-family="{_xml(face.family)}, monospace"',
                        f'font-size="{font_set.size}"',
                        'style="white-space:pre"',
                    ]
                    if cell.bold and face is font_set.primary_face:
                        attrs.append('font-weight="bold"')
                    if cell.italics and face is font_set.primary_face:
                        attrs.append('font-style="italic"')
                    parts.append(f"<text {' '.join(attrs)}>{_xml(cell.text)}</text>")
            if cell.underscore:
                flush_run()
                parts.append(
                    f'<line x1="{x0}" y1="{y0 + font_set.ascent + 1}" '
                    f'x2="{x0 + width_cells * font_set.cell_width - 1}" '
                    f'y2="{y0 + font_set.ascent + 1}" stroke="{_svg_color(fg)}"/>'
                )
            if cell.strikethrough:
                flush_run()
                parts.append(
                    f'<line x1="{x0}" y1="{y0 + font_set.cell_height // 2}" '
                    f'x2="{x0 + width_cells * font_set.cell_width - 1}" '
                    f'y2="{y0 + font_set.cell_height // 2}" stroke="{_svg_color(fg)}"/>'
                )
        flush_run()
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
        svg_sha256=_sha256(out_path),
        glyph_sources=sources,
        unicode_categories=fontlib.coverage_dict(font_set.coverage),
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
