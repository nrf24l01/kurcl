"""Font resolution, fallback chains and optional pinned font assets.

The renderer must draw *every* recorded cell, including CJK and emoji, without
requiring a patched Nerd Font.  Core text uses an unpatched monospace font;
missing scripts fall back per cell to any system font whose cmap actually
contains the codepoint.  Coverage is decided by the font cmap (and a non-
``.notdef`` glyph name), never by "did it paint pixels" — a .notdef tofu box
paints pixels too.

Optional pinned fonts (Noto Sans CJK, Noto Color Emoji) can be fetched into a
private cache by ``scripts/tui-capture-fonts``.  Downloaded files are data, not
executables, are never installed system-wide, and their upstream URL, revision,
license and SHA-256 are recorded in the cache metadata and the capture
manifest.
"""

from __future__ import annotations

import hashlib
import json
import os
import shutil
import subprocess
from dataclasses import dataclass, field
from pathlib import Path
from typing import Dict, Iterable, List, Optional, Sequence, Tuple

from fontTools.ttLib import TTFont

DEFAULT_FONT_DIR = Path("/tmp/opencode/tui-capture-fonts")

# ---------------------------------------------------------------------------
# Pinned optional assets.  These are recorded, not silently downloaded by the
# capture command.  `scripts/tui-capture-fonts` performs the download and
# verifies SHA-256 before the renderer will use the file.
# ---------------------------------------------------------------------------

PINNED_FONTS: Dict[str, Dict[str, str]] = {
    "NotoSansCJKsc-Regular.otf": {
        "kind": "cjk",
        "url": (
            "https://cdn.jsdelivr.net/gh/googlefonts/noto-cjk@Sans2.004/"
            "Sans/OTF/SimplifiedChinese/NotoSansCJKsc-Regular.otf"
        ),
        "upstream": "https://github.com/googlefonts/noto-cjk",
        "revision": "Sans2.004",
        "license": "SIL Open Font License 1.1",
        "license_url": (
            "https://raw.githubusercontent.com/googlefonts/noto-cjk/"
            "Sans2.004/LICENSE"
        ),
        "sha256": "2c76254f6fc379fddfce0a7e84fb5385bb135d3e399294f6eeb6680d0365b74b",
        "bytes": "16437364",
        "family": "Noto Sans CJK SC",
        "data_only": "true",
    },
    "NotoColorEmoji.ttf": {
        "kind": "emoji-color",
        "url": (
            "https://raw.githubusercontent.com/googlefonts/noto-emoji/"
            "v2026-09-24-unicode18_0/2D/fonts/NotoColorEmoji.ttf"
        ),
        "upstream": "https://github.com/googlefonts/noto-emoji",
        "revision": "v2026-09-24-unicode18_0",
        "license": "SIL Open Font License 1.1",
        "license_url": (
            "https://raw.githubusercontent.com/googlefonts/noto-emoji/"
            "v2026-09-24-unicode18_0/LICENSE"
        ),
        "sha256": "15671215ab769fdc7162a045d56fd7d7e477c51b04e6b3c761d914d8fdd6cc44",
        "bytes": "10730124",
        "family": "Noto Color Emoji",
        "data_only": "true",
    },
}

PINNED_LICENSES: Dict[str, Dict[str, str]] = {
    "noto-cjk-LICENSE": {
        "url": (
            "https://raw.githubusercontent.com/googlefonts/noto-cjk/"
            "Sans2.004/LICENSE"
        ),
        "revision": "Sans2.004",
        "sha256": "6a73f9541c2de74158c0e7cf6b0a58ef774f5a780bf191f2d7ec9cc53efe2bf2",
    },
    "noto-emoji-LICENSE": {
        "url": (
            "https://raw.githubusercontent.com/googlefonts/noto-emoji/"
            "v2026-09-24-unicode18_0/LICENSE"
        ),
        "revision": "v2026-09-24-unicode18_0",
        "sha256": "500bb1ccf43df7bbb522112f9133a52b16e1c35e809632f5d8609b179152de5b",
    },
}

# Probe set for the doctor and for `--require-unicode`.  Deliberately small and
# human-auditable; each category is a claim the renderer can actually check.
COVERAGE_PROBES: Dict[str, Tuple[str, ...]] = {
    "ascii": tuple("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!?.,:;()[]{}"),
    "latin-ext": tuple("é ł č ş"),
    "greek": tuple("λ Ω π Σ"),
    "cyrillic": tuple("д Я ж"),
    "box-drawing": tuple("─│┌┐└┘├┤┬┴┼━"),
    "block-elements": tuple("▁▂▃▅▇█░▒▓"),
    "arrows": tuple("←→↑↓↔"),
    "geometric": tuple("●○◆◇■□▪"),
    "math": tuple("∑√∞≈≠≤≥"),
    "cjk": tuple("界漢字日本語"),
    "fullwidth": tuple("！？（）："),
    "emoji": tuple("😀🚀✅❌⚠"),
    "flags": tuple("🇫🇮"),
    "combining": tuple("e\u0301a\u0308n\u0303"),
}

# Category groups used by the Unicode gate.
UNICODE_REQUIRED_CATEGORIES = (
    "ascii",
    "box-drawing",
    "block-elements",
    "arrows",
    "geometric",
    "cjk",
    "emoji",
    "combining",
)


@dataclass
class FontFace:
    path: Path
    family: str
    kind: str
    sha256: str
    cmap: Dict[int, str] = field(default_factory=dict)
    upstream: Optional[str] = None
    revision: Optional[str] = None
    license: Optional[str] = None
    license_url: Optional[str] = None
    pinned: bool = False
    sources: Tuple[str, ...] = ()

    def glyph_name(self, char: str) -> Optional[str]:
        if len(char) != 1:
            return None
        return self.cmap.get(ord(char))

    def covers(self, text: str) -> bool:
        if not text:
            return False
        for char in text:
            if char.isspace():
                continue
            name = self.glyph_name(char)
            if name is None or name == ".notdef":
                return False
        return True

    def to_dict(self) -> Dict[str, object]:
        return {
            "path": str(self.path),
            "family": self.family,
            "kind": self.kind,
            "sha256": self.sha256,
            "pinned": self.pinned,
            "upstream": self.upstream,
            "revision": self.revision,
            "license": self.license,
            "license_url": self.license_url,
            "sources": list(self.sources),
            "cmap_codepoints": len(self.cmap),
        }


@dataclass
class CoverageRow:
    category: str
    chars: Tuple[str, ...]
    missing: Tuple[str, ...]

    @property
    def covered(self) -> int:
        return len(self.chars) - len(self.missing)

    @property
    def total(self) -> int:
        return len(self.chars)

    @property
    def ok(self) -> bool:
        return not self.missing

    def to_dict(self) -> Dict[str, object]:
        return {
            "category": self.category,
            "covered": self.covered,
            "total": self.total,
            "ok": self.ok,
            "missing": list(self.missing),
        }


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def font_dir() -> Path:
    return Path(os.environ.get("TUI_CAPTURE_FONT_DIR", str(DEFAULT_FONT_DIR))).expanduser()


def load_face(
    path: Path,
    *,
    kind: str = "fallback",
    pinned_meta: Optional[Dict[str, str]] = None,
) -> Optional[FontFace]:
    try:
        tt = TTFont(str(path), fontNumber=0, lazy=True)
        cmap = dict(tt.getBestCmap() or {})
        family = tt["name"].getDebugName(1) or path.stem
        tt.close()
    except Exception:
        return None
    if not cmap:
        return None
    digest = sha256_file(path)
    meta = pinned_meta or {}
    return FontFace(
        path=path.resolve(),
        family=family,
        kind=kind,
        sha256=digest,
        cmap=cmap,
        upstream=meta.get("upstream"),
        revision=meta.get("revision"),
        license=meta.get("license"),
        license_url=meta.get("license_url"),
        pinned=bool(meta),
        sources=("pinned-cache",) if meta else ("system",),
    )


def _system_font_files() -> List[Path]:
    files: List[Path] = []
    fc_list = shutil.which("fc-list")
    if fc_list:
        try:
            result = subprocess.run(
                [fc_list, "--format", "%{file}\n"],
                capture_output=True,
                text=True,
                timeout=15,
            )
            files.extend(Path(line) for line in result.stdout.splitlines() if line)
        except (subprocess.SubprocessError, OSError):
            pass
    if not files:
        for root in ("/usr/share/fonts", "/usr/local/share/fonts"):
            base = Path(root)
            if base.is_dir():
                files.extend(base.rglob("*.ttf"))
                files.extend(base.rglob("*.otf"))
                files.extend(base.rglob("*.ttc"))
    seen = set()
    unique = []
    for path in files:
        key = str(path)
        if key in seen or not path.is_file():
            continue
        seen.add(key)
        unique.append(path)
    return unique


def _fc_match(pattern: str) -> Optional[Path]:
    fc_match = shutil.which("fc-match")
    if not fc_match:
        return None
    try:
        result = subprocess.run(
            [fc_match, "-f", "%{file}", pattern],
            capture_output=True,
            text=True,
            timeout=10,
        )
        path = Path(result.stdout.strip())
        if path.is_file():
            return path
    except (subprocess.SubprocessError, OSError):
        pass
    return None


def discover_faces(
    primary_path: Optional[Path] = None,
    *,
    prefer_color_emoji: bool = False,
) -> Tuple[List[FontFace], List[str]]:
    """Build the ordered fallback chain and return (faces, notes).

    Order: pinned CJK/emoji, explicit primary, curated system fonts, then any
    other system font that covers CJK or emoji (so a minimal install still
    works).  ASCII/most Latin always come from the primary monospace face.
    """
    notes: List[str] = []
    faces: List[FontFace] = []
    seen: set[Tuple[Path, str]] = set()

    def add(path: Optional[Path], kind: str, meta: Optional[Dict[str, str]] = None) -> None:
        if path is None:
            return
        if not path.is_file():
            return
        key = (path.resolve(), kind)
        if key in seen:
            return
        face = load_face(path, kind=kind, pinned_meta=meta)
        if face is None:
            notes.append(f"unreadable font skipped: {path}")
            return
        seen.add(key)
        faces.append(face)

    cache = font_dir()
    for name, meta in PINNED_FONTS.items():
        path = cache / name
        if not path.is_file():
            continue
        if sha256_file(path) != meta["sha256"]:
            notes.append(f"pinned font hash mismatch, ignored: {path}")
            continue
        add(path, meta["kind"], meta)

    if primary_path is not None:
        add(primary_path, "primary")

    curated = [
        # Monospace CJK is ideal, but almost none are installed; these are
        # ordered as scalable CJK fallbacks.
        "/usr/share/fonts/opentype/noto/NotoSansMonoCJKsc-Regular.otf",
        "/usr/share/fonts/noto/NotoSansMonoCJKsc-Regular.otf",
        "/usr/share/fonts/truetype/noto/Noto Sans Mono CJK SC.ttf",
        "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
        "/usr/share/fonts/noto/NotoSansCJK-Regular.ttc",
        "/usr/share/fonts/noto/NotoSans-Regular.ttf",
        "/usr/share/fonts/TTF/NanumGothic.ttf",
        "/usr/share/fonts/truetype/nanum/NanumGothic.ttf",
        "/usr/share/fonts/TTF/NanumSquareR.ttf",
        # Symbol coverage.
        "/usr/share/fonts/noto/NotoSansSymbols-Regular.ttf",
        "/usr/share/fonts/noto/NotoSansSymbols2-Regular.ttf",
        "/usr/share/fonts/TTF/DejaVuSans.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    ]
    emoji_candidates = [
        "/usr/share/fonts/noto/NotoColorEmoji.ttf",
        "/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf",
        "/usr/share/fonts/TTF/DejaVuSans.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    ]
    ordered = emoji_candidates + curated if prefer_color_emoji else curated + emoji_candidates
    for candidate in ordered:
        add(Path(candidate), "fallback")

    for pattern in ("sans:lang=zh-cn", "sans:lang=ja", "emoji"):
        add(_fc_match(pattern), "fallback")

    if not any(face.covers("界") for face in faces):
        for path in _system_font_files():
            face = load_face(path, kind="fallback")
            if face is None:
                continue
            if face.covers("界") or face.covers("😀"):
                key = (face.path, "fallback")
                if key in seen:
                    continue
                seen.add(key)
                faces.append(face)
                notes.append(f"discovered fallback: {face.path}")
                if any(f.covers("界") for f in faces) and any(
                    f.covers("😀") for f in faces
                ):
                    break
    return faces, notes


def coverage(faces: Sequence[FontFace]) -> List[CoverageRow]:
    rows: List[CoverageRow] = []
    for category, chars in COVERAGE_PROBES.items():
        missing = tuple(
            char
            for char in chars
            if not any(face.covers(char) for face in faces)
        )
        rows.append(CoverageRow(category=category, chars=chars, missing=missing))
    return rows


def coverage_dict(rows: Sequence[CoverageRow]) -> Dict[str, Dict[str, object]]:
    return {row.category: row.to_dict() for row in rows}


def missing_categories(
    rows: Sequence[CoverageRow], required: Iterable[str]
) -> List[str]:
    wanted = set(required)
    return [row.category for row in rows if row.category in wanted and not row.ok]


def coverage_for_text(
    faces: Sequence[FontFace], text: str
) -> Tuple[List[str], List[str]]:
    """Return (per-char font family choices, missing chars)."""
    choices: List[str] = []
    missing: List[str] = []
    for char in text:
        if char.isspace():
            choices.append(faces[0].family if faces else "")
            continue
        chosen = None
        for face in faces:
            if face.covers(char):
                chosen = face
                break
        if chosen is None:
            missing.append(char)
            choices.append("")
        else:
            choices.append(chosen.family)
    return choices, missing


def pinned_status() -> Dict[str, Dict[str, object]]:
    cache = font_dir()
    status: Dict[str, Dict[str, object]] = {}
    for name, meta in PINNED_FONTS.items():
        path = cache / name
        entry: Dict[str, object] = {
            "path": str(path),
            "exists": path.is_file(),
            "url": meta["url"],
            "upstream": meta["upstream"],
            "revision": meta["revision"],
            "license": meta["license"],
            "license_url": meta["license_url"],
            "expected_sha256": meta["sha256"],
            "expected_bytes": int(meta["bytes"]),
            "data_only": True,
        }
        if path.is_file():
            actual = sha256_file(path)
            entry["actual_sha256"] = actual
            entry["actual_bytes"] = path.stat().st_size
            entry["sha256_ok"] = actual == meta["sha256"]
        status[name] = entry
    for name, meta in PINNED_LICENSES.items():
        path = cache / "licenses" / name
        status[name] = {
            "path": str(path),
            "exists": path.is_file(),
            "url": meta["url"],
            "revision": meta["revision"],
            "expected_sha256": meta["sha256"],
            "actual_sha256": sha256_file(path) if path.is_file() else None,
        }
    return status


def cache_metadata() -> Optional[Dict[str, object]]:
    path = font_dir() / "metadata.json"
    if not path.is_file():
        return None
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return None
