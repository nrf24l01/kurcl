"""Terminal palettes used when a cell asks for a named/default color.

The captured application is responsible for choosing semantic colors.  The
renderer only needs a deterministic terminal palette for the values the
terminal itself would resolve: ``default`` and the 16 ANSI names.  Truecolor
and 256-color values arrive from pyte as ``rrggbb`` hex strings.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Dict, Tuple

RGB = Tuple[int, int, int]

# xterm's default 16-color palette.  Deliberately unthemed so ANSI fallback
# captures look like a plain xterm rather than the application's truecolor
# palette.
ANSI_16: Dict[str, str] = {
    "black": "#000000",
    "red": "#cd0000",
    "green": "#00cd00",
    "brown": "#cdcd00",
    "blue": "#0000ee",
    "magenta": "#cd00cd",
    "cyan": "#00cdcd",
    "white": "#e5e5e5",
    "brightblack": "#7f7f7f",
    "brightred": "#ff0000",
    "brightgreen": "#00ff00",
    "brightyellow": "#ffff00",
    "brightblue": "#5c5cff",
    "brightmagenta": "#ff00ff",
    "brightcyan": "#00ffff",
    "brightwhite": "#ffffff",
}

# Common aliases emitted by pyte for the standard 8 colors.
_ALIASES = {
    "yellow": "brown",
    "brightbrown": "brightyellow",
    "brightyellow": "brightyellow",
    "grey": "brightblack",
    "gray": "brightblack",
}


@dataclass(frozen=True)
class Palette:
    name: str
    background: str
    foreground: str
    cursor: str
    ansi: Dict[str, str]
    monochrome: bool = False

    def resolve(self, value: str, *, background: bool = False) -> RGB:
        """Resolve a pyte color token to RGB."""
        if self.monochrome:
            return _rgb(self.background if background else self.foreground)
        if not value or value == "default":
            return _rgb(self.background if background else self.foreground)
        if value.startswith("#"):
            return _rgb(value)
        if len(value) == 6 and all(c in "0123456789abcdefABCDEF" for c in value):
            return _rgb("#" + value)
        key = _ALIASES.get(value.lower(), value.lower())
        if key in self.ansi:
            return _rgb(self.ansi[key])
        if key in ANSI_16:
            return _rgb(ANSI_16[key])
        # Unknown named color: fail loudly rather than silently drawing a
        # misleading screenshot.
        raise ValueError(f"unknown terminal color token: {value!r}")


def _rgb(value: str) -> RGB:
    value = value.lstrip("#")
    if len(value) == 3:
        value = "".join(ch * 2 for ch in value)
    if len(value) != 6:
        raise ValueError(f"invalid RGB color: {value!r}")
    return int(value[0:2], 16), int(value[2:4], 16), int(value[4:6], 16)


def get_palette(name: str) -> Palette:
    name = (name or "dark").lower()
    if name in {"dark", "truecolor-dark"}:
        # Semantic dark tokens from TUI_SPEC.md section 2.1.
        return Palette(
            name="dark",
            background="#11151C",
            foreground="#E2E8F0",
            cursor="#81B7FF",
            ansi=dict(ANSI_16),
        )
    if name in {"light", "truecolor-light"}:
        return Palette(
            name="light",
            background="#FFFFFF",
            foreground="#172033",
            cursor="#245BB5",
            ansi=dict(ANSI_16),
        )
    if name in {"ansi", "ansi16"}:
        return Palette(
            name="ansi",
            background="#000000",
            foreground="#E5E5E5",
            cursor="#FFFFFF",
            ansi=dict(ANSI_16),
        )
    if name in {"none", "no-color", "nocolor", "ascii", "monochrome"}:
        return Palette(
            name="none",
            background="#FFFFFF",
            foreground="#111111",
            cursor="#000000",
            ansi={key: "#111111" for key in ANSI_16},
            monochrome=True,
        )
    raise ValueError(
        f"unknown theme {name!r}; expected dark, light, ansi, or none"
    )
