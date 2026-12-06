"""Command-line interface for the Kurcl TUI capture toolchain."""

from __future__ import annotations

import argparse
import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Set, Tuple

from . import __version__
from . import fixture_contract
from . import fonts as fontlib
from . import revision as revisionlib
from .manifest import (
    MANIFEST_SCHEMA,
    merge_manifest,
    record_argv,
    record_env,
    sha256_bytes,
    sha256_file,
    tool_info,
    utc_now,
    validate_manifest,
    write_manifest,
)
from .palette import get_palette
from .pty_session import PtyExit, PtySession
from .render import load_font_set, render_both, render_png, render_svg
from .sanitize import (
    DEFAULT_ALLOWED_HOSTS,
    DEFAULT_ALLOWED_SUFFIXES,
    SanitizationError,
    Violation,
    assert_artifacts_clean,
    compile_custom_patterns,
    sanitize_metadata_value,
    sanitize_path,
    sanitize_text,
    scan_raw_ansi,
    scan_text,
)
from .script import ScriptContext, ScriptError, default_steps, load_script
from .terminal import CellGrid

FORMATS = {"png", "svg", "cells", "text", "ansi"}


class CaptureError(RuntimeError):
    pass


@dataclass
class CaptureOptions:
    out: Path
    label: str
    columns: int
    rows: int
    theme: str
    argv: List[str]
    fixture_id: Optional[str] = None
    fixture_scenario: Optional[str] = None
    screen: Optional[str] = None
    script: Optional[Path] = None
    quiet_ms: int = 300
    timeout_ms: int = 20000
    stable_frames: int = 2
    stable_interval_ms: int = 100
    min_wait_ms: int = 0
    env_overrides: Dict[str, str] = field(default_factory=dict)
    env_mode: str = "inherit"
    cwd: Optional[str] = None
    font: Optional[str] = None
    font_size: int = 15
    allow_non_mono: bool = False
    formats: Set[str] = field(default_factory=lambda: set(FORMATS))
    caption: Optional[bool] = None
    caption_text: List[str] = field(default_factory=list)
    require_text: List[str] = field(default_factory=list)
    require_glyph_coverage: bool = False
    require_unicode: bool = False
    required_categories: List[str] = field(default_factory=list)
    emoji_style: str = "auto"
    font_dir: Optional[str] = None
    allowed_hosts: List[str] = field(default_factory=lambda: sorted(DEFAULT_ALLOWED_HOSTS))
    custom_redactions: List[Any] = field(default_factory=list)
    manifest: Optional[Path] = None
    append: bool = True
    deterministic: bool = False
    graceful_key: Optional[str] = "q"
    no_quit: bool = False
    evidence_class: str = "unspecified"
    allow_unlisted_screen: bool = False


def safe_component(value: str, *, fallback: str = "capture") -> str:
    cleaned = re.sub(r"[^A-Za-z0-9._-]+", "-", value).strip(".-")
    if not cleaned or cleaned in {".", ".."}:
        cleaned = fallback
    return cleaned[:120]


def _parse_env(values: Sequence[str]) -> Dict[str, str]:
    result: Dict[str, str] = {}
    for item in values:
        if "=" not in item:
            raise CaptureError(f"--env expects KEY=VALUE, got {item!r}")
        key, value = item.split("=", 1)
        if not key or not re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", key):
            raise CaptureError(f"invalid environment variable name: {key!r}")
        result[key] = value
    return result


def _parse_formats(value: str) -> Set[str]:
    formats = {item.strip().lower() for item in value.split(",") if item.strip()}
    unknown = formats - FORMATS
    if unknown:
        raise CaptureError(f"unknown formats: {', '.join(sorted(unknown))}")
    if not formats:
        raise CaptureError("at least one format is required")
    return formats


def build_env(options: CaptureOptions) -> Dict[str, str]:
    if options.env_mode == "minimal":
        env: Dict[str, str] = {
            "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
            "HOME": os.environ.get("HOME", str(Path.home())),
            "LANG": "C.UTF-8",
            "LC_ALL": "C.UTF-8",
            "TZ": "UTC",
        }
        for key in ("XDG_RUNTIME_DIR", "TMPDIR"):
            if key in os.environ:
                env[key] = os.environ[key]
    else:
        env = dict(os.environ)

    # Fixture selection and theme are explicit capture inputs, never inherited
    # accidentally from the caller's shell.
    for key in list(env):
        if key.startswith("KURCL_FIXTURE"):
            env.pop(key, None)
    env.pop("KURCL_THEME", None)

    # TERM mapping is frozen by docs/redesign/FIXTURE-CONTRACT.md §2.
    env["TERM"] = "xterm-256color"
    env.pop("NO_COLOR", None)
    env.pop("FORCE_COLOR", None)
    env.pop("CLICOLOR", None)
    env.pop("CLICOLOR_FORCE", None)
    if options.theme in {"dark", "light"}:
        env["COLORTERM"] = "truecolor"
    elif options.theme == "ansi":
        # Force a 16-colour profile rather than a 256-colour one.
        env.pop("COLORTERM", None)
        env["TERM"] = "xterm"
    elif options.theme == "none":
        env.pop("COLORTERM", None)
        env["NO_COLOR"] = "1"
        env["TERM"] = "dumb"
    env["KURCL_THEME"] = options.theme

    if options.fixture_id:
        scenario = fixture_contract.must_lookup(options.fixture_id)
        env["KURCL_FIXTURE"] = "1"
        env["KURCL_FIXTURE_ID"] = scenario.id
        env["KURCL_FIXTURE_SCENARIO"] = options.fixture_scenario or scenario.id
        env["KURCL_FIXTURE_BANNER"] = fixture_contract.FIXTURE_BANNER
        env["KURCL_FIXTURE_SEED"] = fixture_contract.FIXTURE_SEED
        if (
            options.screen
            and not options.allow_unlisted_screen
            and options.screen not in scenario.screens
        ):
            raise CaptureError(
                f"fixture {scenario.id} does not define screen {options.screen!r}; "
                f"contract screens: {', '.join(scenario.screens)}"
            )
    if options.screen:
        env["KURCL_FIXTURE_SCREEN"] = options.screen
    if options.deterministic:
        env["SOURCE_DATE_EPOCH"] = "0"
        env["KURCL_FIXTURE_CLOCK"] = fixture_contract.FIXED_CLOCK
        env["KURCL_FIXTURE_SEED"] = fixture_contract.FIXTURE_SEED
        env["TZ"] = "UTC"
    env.update(options.env_overrides)
    _validate_fixture_env(env, options)
    return env


def _validate_fixture_env(env: Dict[str, str], options: CaptureOptions) -> None:
    """Reject an override that contradicts the frozen fixture activation."""
    if not options.fixture_id:
        return
    expected = {
        "KURCL_FIXTURE": "1",
        "KURCL_FIXTURE_ID": fixture_contract.must_lookup(options.fixture_id).id,
        "KURCL_FIXTURE_SEED": fixture_contract.FIXTURE_SEED,
        "KURCL_FIXTURE_BANNER": fixture_contract.FIXTURE_BANNER,
        "KURCL_THEME": options.theme,
    }
    if options.deterministic:
        expected["KURCL_FIXTURE_CLOCK"] = fixture_contract.FIXED_CLOCK
    for key, want in expected.items():
        got = env.get(key)
        if got != want:
            raise CaptureError(
                f"environment override {key}={got!r} conflicts with the fixture "
                f"contract (expected {want!r})"
            )


def _caption_lines(
    options: CaptureOptions,
    capture_name: str,
    columns: int,
    rows: int,
    screen: Optional[str] = None,
) -> Optional[List[str]]:
    screen = screen or options.screen
    if options.caption is False:
        return None
    if options.caption_text:
        return list(options.caption_text)
    if options.evidence_class == "toolchain-selftest":
        fixture = f"TOOLCHAIN SELFTEST {options.fixture_id or ''}".strip()
        screen_part = f" · {screen}" if screen else ""
        return [
            f"NOT REDESIGN EVIDENCE · {fixture}{screen_part} · {columns}x{rows} · {options.theme}",
            f"label: {options.label} · real PTY capture of a test-only Bubble Tea fixture",
        ]
    if options.caption is True or options.fixture_id:
        fixture = f"TEST FIXTURE {options.fixture_id}" if options.fixture_id else "CAPTURE"
        screen_part = f" · {screen}" if screen else ""
        return [
            f"{fixture}{screen_part} · {capture_name} · {columns}x{rows} · {options.theme}",
            f"label: {options.label} · rendered from recorded terminal cells, not a mockup",
        ]
    return None


def _write_failure(
    options: CaptureOptions,
    *,
    error_type: str,
    message: str,
    violations: Sequence[Violation] = (),
    extra: Optional[Dict[str, Any]] = None,
) -> Path:
    out_dir = options.out / safe_component(options.label)
    out_dir.mkdir(parents=True, exist_ok=True)
    clean_message, _ = sanitize_text(message)
    record: Dict[str, Any] = {
        "schema": "tui-capture/failure/v1",
        "status": "failed",
        "label": options.label,
        "error": {"type": error_type, "message": clean_message},
        "sanitization": {
            "status": "fail" if violations else "not_run",
            "violations": [v.to_dict() for v in violations],
        },
        "artifacts_written": False,
    }
    if extra:
        record.update(extra)
    path = out_dir / "FAILED.json"
    path.write_text(
        json.dumps(record, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )
    return path


def _capture_name(base: str, used: Set[str]) -> str:
    name = safe_component(base, fallback="frame")
    if name not in used:
        used.add(name)
        return name
    index = 2
    while f"{name}-{index}" in used:
        index += 1
    result = f"{name}-{index}"
    used.add(result)
    return result


def run_capture(options: CaptureOptions) -> Dict[str, Any]:
    if options.columns < 1 or options.rows < 1:
        raise CaptureError("width and height must be positive")
    if options.columns < 20 or options.rows < 5:
        raise CaptureError("refusing to capture a terminal smaller than 20x5")
    if options.evidence_class not in EVIDENCE_CLASSES + ("unspecified",):
        raise CaptureError(
            f"unknown evidence class {options.evidence_class!r}; "
            f"expected one of {', '.join(EVIDENCE_CLASSES)}"
        )
    if options.fixture_id:
        options.fixture_id = fixture_contract.must_lookup(options.fixture_id).id
    if options.evidence_class == "unspecified" and options.fixture_id:
        options.evidence_class = "fixture"
    options.out.mkdir(parents=True, exist_ok=True)
    font_set = load_font_set(
        options.font,
        size=options.font_size,
        allow_non_mono=options.allow_non_mono,
        font_dir=options.font_dir,
        prefer_color_emoji=options.emoji_style in {"auto", "color"},
    )
    required = list(options.required_categories)
    if options.require_unicode:
        required = list(dict.fromkeys(required + list(fontlib.UNICODE_REQUIRED_CATEGORIES)))
    if required:
        rows = font_set.coverage
        missing = fontlib.missing_categories(rows, required)
        if missing:
            detail = {
                row.category: list(row.missing)
                for row in rows
                if row.category in missing
            }
            _write_failure(
                options,
                error_type="UnicodeCoverageError",
                message=(
                    "required Unicode categories are not covered by any font: "
                    + ", ".join(missing)
                ),
                extra={"unicode_missing": detail, "required_categories": required},
            )
            raise CaptureError(
                "Unicode coverage incomplete; refusing to claim the capture is "
                "visually verified (missing: " + ", ".join(missing) + ")"
            )
    palette = get_palette(options.theme)
    env = build_env(options)
    if options.fixture_id and not options.screen:
        raise CaptureError(
            "fixture capture requires --screen: the frozen contract requires "
            "KURCL_FIXTURE_SCREEN"
        )
    if options.fixture_id and not options.deterministic:
        raise CaptureError(
            "fixture capture requires --deterministic: the frozen contract "
            "requires KURCL_FIXTURE_CLOCK/SEED"
        )

    script_context = ScriptContext(
        evidence_class=options.evidence_class,
        fixture_id=options.fixture_id,
        fixture_provenance=env.get("KURCL_FIXTURE") == "1",
    )
    if options.script:
        steps = load_script(options.script, context=script_context)
        script_source = str(options.script)
    else:
        steps = default_steps(
            quiet_ms=options.quiet_ms,
            timeout_ms=options.timeout_ms,
            stable_frames=options.stable_frames,
            interval_ms=options.stable_interval_ms,
            min_wait_ms=options.min_wait_ms,
            quit=not options.no_quit,
        )
        script_source = "default"

    session = PtySession(
        options.argv,
        env=env,
        cwd=options.cwd,
        columns=options.columns,
        rows=options.rows,
    )
    captures: List[Dict[str, Any]] = []
    used_names: Set[str] = set()
    dirty_seq: Optional[int] = None
    exit_record: Optional[PtyExit] = None
    started_at = None if options.deterministic else utc_now()
    started_mono = time.monotonic()

    try:
        session.start()
        for index, step in enumerate(steps):
            action = step["action"]
            if action in {"wait", "sleep"}:
                time.sleep(int(step["ms"]) / 1000.0)
            elif action == "wait_stable":
                session.wait_stable(
                    quiet_ms=int(step.get("quiet_ms", options.quiet_ms)),
                    timeout_ms=int(step.get("timeout_ms", options.timeout_ms)),
                    stable_frames=int(step.get("stable_frames", options.stable_frames)),
                    interval_ms=int(step.get("interval_ms", options.stable_interval_ms)),
                    min_wait_ms=int(step.get("min_wait_ms", options.min_wait_ms)),
                    since_seq=dirty_seq,
                )
                dirty_seq = None
            elif action == "screenshot":
                name = _capture_name(str(step["name"]), used_names)
                if step.get("stable", True):
                    session.wait_stable(
                        quiet_ms=int(step.get("quiet_ms", options.quiet_ms)),
                        timeout_ms=int(step.get("timeout_ms", options.timeout_ms)),
                        stable_frames=int(step.get("stable_frames", options.stable_frames)),
                        interval_ms=int(step.get("interval_ms", options.stable_interval_ms)),
                        min_wait_ms=int(step.get("min_wait_ms", options.min_wait_ms)),
                        since_seq=dirty_seq,
                    )
                    dirty_seq = None
                grid = session.snapshot()
                validation = grid.validate()
                if not validation.ok:
                    raise CaptureError(
                        "captured grid is out of bounds: "
                        + "; ".join(validation.issues[:8])
                    )
                required_texts = list(options.require_text) + list(
                    step.get("require_text", [])
                )
                forbidden_texts = list(step.get("forbid_text", []))
                required_regex = list(step.get("require_regex", []))
                plain = grid.plain_text(trim=False)
                for text in required_texts:
                    if text not in plain:
                        raise CaptureError(
                            f"required text {text!r} is not visible in capture {name!r}"
                        )
                for text in forbidden_texts:
                    if text in plain:
                        raise CaptureError(
                            f"forbidden text {text!r} is visible in capture {name!r}"
                        )
                for pattern in required_regex:
                    if re.search(pattern, plain) is None:
                        raise CaptureError(
                            f"required regex {pattern!r} does not match capture {name!r}"
                        )
                raw_now = session.raw_bytes()
                captures.append(
                    {
                        "name": name,
                        "screen": step.get("screen") or options.screen,
                        "phase": step.get("phase"),
                        "grid": grid,
                        "missing_glyphs": font_set.missing_glyphs(grid),
                        "ansi_start": captures[-1]["ansi_end"] if captures else 0,
                        "ansi_end": len(raw_now),
                        "step_index": index,
                        "assertions": {
                            "phase": step.get("phase"),
                            "require_text": required_texts,
                            "require_text_ok": True,
                            "forbid_text": forbidden_texts,
                            "forbid_text_ok": True,
                            "require_regex": required_regex,
                            "require_regex_ok": True,
                        },
                    }
                )
                dirty_seq = None
            elif action == "key":
                dirty_seq = session.change_seq()
                session.send_key(str(step["key"]))
            elif action == "type":
                dirty_seq = session.change_seq()
                session.send_text(
                    str(step["text"]), bracketed=bool(step.get("bracketed", False))
                )
            elif action == "resize":
                dirty_seq = session.resize(int(step["width"]), int(step["height"]))
            elif action in {"wait_for_text", "assert_text"}:
                session.wait_for_text(
                    str(step["text"]),
                    timeout_ms=int(step.get("timeout_ms", options.timeout_ms)),
                )
            elif action == "fixture_advance":
                dirty_seq = session.fixture_advance()
            elif action == "quit":
                dirty_seq = session.change_seq()
                session.send_key(str(step.get("key", "q")))
            elif action == "wait_exit":
                exit_record = session.wait_exit(
                    timeout_ms=int(step.get("timeout_ms", 10000))
                )
            else:  # pragma: no cover - validated earlier
                raise CaptureError(f"unsupported step action: {action}")
        if exit_record is None:
            exit_record = session.close(
                graceful_key=options.graceful_key,
                graceful_timeout_ms=5000,
                terminate_timeout_ms=3000,
            )
    except Exception as exc:
        if exit_record is None:
            try:
                exit_record = session.close(
                    graceful_key=None,
                    graceful_timeout_ms=500,
                    terminate_timeout_ms=3000,
                )
            except Exception:
                exit_record = None
        _write_failure(
            options,
            error_type=type(exc).__name__,
            message=str(exc),
            extra={"steps_executed": len(captures)},
        )
        raise

    raw_ansi = session.raw_bytes()
    if not captures:
        _write_failure(
            options,
            error_type="CaptureError",
            message="capture script produced no screenshots",
        )
        raise CaptureError("capture script produced no screenshots")

    # Scan before writing any artifact.  A screenshot must not be published if
    # the terminal contained a secret, even if the UI normally redacts it.
    violations: List[Violation] = []
    violations.extend(
        scan_raw_ansi(
            raw_ansi,
            context="ansi",
            allowed_hosts=options.allowed_hosts,
            extra_patterns=options.custom_redactions,
        )
    )
    for capture in captures:
        violations.extend(
            scan_text(
                capture["grid"].plain_text(trim=False),
                context=f"cells:{capture['name']}",
                allowed_hosts=options.allowed_hosts,
                extra_patterns=options.custom_redactions,
            )
        )
    if violations:
        _write_failure(
            options,
            error_type="SanitizationError",
            message="captured terminal content contains forbidden material",
            violations=violations,
        )
        raise SanitizationError(violations)

    # Render and write artifacts.
    capture_dir = options.out / safe_component(options.label)
    shutil.rmtree(capture_dir, ignore_errors=True)
    capture_dir.mkdir(parents=True, exist_ok=True)
    session_ansi_path = capture_dir / "session.ansi"
    session_ansi_path.write_bytes(raw_ansi)

    run_id = safe_component(options.label)
    capture_records: List[Dict[str, Any]] = []
    for index, capture in enumerate(captures, start=1):
        name = capture["name"]
        grid: CellGrid = capture["grid"]
        prefix = f"{index:02d}-{name}"
        capture_id = f"{run_id}/{prefix}"
        validation = grid.validate()
        text_value = grid.plain_text(trim=True)
        cells_value = grid.canonical_json()
        ansi_slice = raw_ansi[capture["ansi_start"] : capture["ansi_end"]]

        files: Dict[str, Optional[str]] = {}
        hashes: Dict[str, str] = {}
        render_result = None

        hashes["ansi"] = sha256_bytes(ansi_slice)
        if "ansi" in options.formats:
            path = capture_dir / f"{prefix}.ansi"
            path.write_bytes(ansi_slice)
            files["ansi"] = _rel(path, options.out)

        # The canonical cell grid is always hashed.  The file itself is only
        # written when requested: the full matrix keeps text/metadata to stay
        # within an artifact budget, while representative frames keep cells.
        hashes["cells"] = sha256_bytes(cells_value.encode("utf-8"))
        if "cells" in options.formats:
            cells_path = capture_dir / f"{prefix}.cells.json"
            cells_path.write_text(cells_value + "\n", encoding="utf-8")
            files["cells"] = _rel(cells_path, options.out)

        text_path = capture_dir / f"{prefix}.txt"
        text_path.write_text(text_value, encoding="utf-8")
        files["text"] = _rel(text_path, options.out)
        hashes["text"] = sha256_file(text_path)

        if "png" in options.formats or "svg" in options.formats:
            png_path = capture_dir / f"{prefix}.png"
            svg_path = capture_dir / f"{prefix}.svg"
            caption = _caption_lines(
                options, name, grid.columns, grid.rows, capture.get("screen")
            )
            render_kwargs = dict(
                font_set=font_set,
                palette=palette,
                caption=caption,
                label=options.label,
                capture_name=name,
                fixture_id=options.fixture_id,
                screen=capture.get("screen"),
                theme=options.theme,
            )
            if "png" in options.formats and "svg" in options.formats:
                render_result = render_both(
                    grid, png_path=png_path, svg_path=svg_path, **render_kwargs
                )
            elif "png" in options.formats:
                render_result = render_png(
                    grid, png_path, **render_kwargs
                )
            else:
                render_result = render_svg(
                    grid, svg_path, **render_kwargs
                )
            if "png" in options.formats:
                files["png"] = _rel(png_path, options.out)
                hashes["png"] = render_result.png_sha256
            if "svg" in options.formats:
                files["svg"] = _rel(svg_path, options.out)
                hashes["svg"] = render_result.svg_sha256
            if (
                options.require_glyph_coverage or options.require_unicode
            ) and render_result.missing_glyphs:
                shutil.rmtree(capture_dir, ignore_errors=True)
                _write_failure(
                    options,
                    error_type="GlyphCoverageError",
                    message="captured text contains glyphs no font covers: "
                    + ", ".join(repr(ch) for ch in render_result.missing_glyphs[:12]),
                    extra={
                        "missing_glyphs": render_result.missing_glyphs[:64],
                        "unicode_categories": render_result.unicode_categories,
                    },
                )
                raise CaptureError(
                    "capture contains missing glyphs; it is not a complete "
                    "Unicode visual verification"
                )

        capture_records.append(
            {
                "id": capture_id,
                "run_id": run_id,
                "name": name,
                "index": index,
                "evidence_class": options.evidence_class,
                "fixture_id": options.fixture_id,
                "scenario": options.fixture_scenario or options.fixture_id,
                "screen": capture.get("screen"),
                "phase": capture.get("phase"),
                "step_index": capture.get("step_index"),
                "assertions": capture.get("assertions"),
                "theme": options.theme,
                "columns": grid.columns,
                "rows": grid.rows,
                "cursor": {
                    "x": grid.cursor_x,
                    "y": grid.cursor_y,
                    "hidden": grid.cursor_hidden,
                },
                "title": grid.title,
                "alt_screen": grid.alt_screen,
                "files": files,
                "hashes": {
                    **hashes,
                    "frame": grid.frame_sha256(),
                },
                "validation": {
                    **validation.to_dict(),
                    "all_rows_within_bounds": validation.ok
                    and validation.max_row_width <= grid.columns,
                },
                "styles": grid.style_stats(),
                "font": {
                    "family": font_set.family,
                    "size": font_set.size,
                    "cell_width": font_set.cell_width,
                    "cell_height": font_set.cell_height,
                    "missing_glyphs": capture["missing_glyphs"],
                    "glyph_sources": render_result.glyph_sources if render_result else {},
                },
                "unicode": {
                    "required": options.require_unicode,
                    "required_categories": required,
                    "categories": fontlib.coverage_dict(font_set.coverage),
                    "missing_glyphs": capture["missing_glyphs"],
                    "status": "pass" if not capture["missing_glyphs"] else "missing",
                },
                "render": render_result.to_dict() if render_result else None,
                "sanitization": {"status": "pass", "violations": []},
            }
        )

    # Write the standalone run record and the merged manifest.
    exit_dict = exit_record.to_dict() if exit_record else {}
    if options.deterministic:
        exit_dict["duration_ms"] = 0
    scenario_contract = (
        fixture_contract.lookup(options.fixture_id) if options.fixture_id else None
    )
    advance_steps = [
        step for step in steps if step.get("action") == "fixture_advance"
    ]
    transition_phases = [
        capture["phase"] for capture in captures if capture.get("phase")
    ]
    repo_root = Path(__file__).resolve().parents[2]
    revision_record = revisionlib.build_revision_record(repo_root, options.argv)
    transition_record = None
    if advance_steps:
        transition_record = {
            "signal": "SIGUSR1",
            "fixture_advance_signals": len(advance_steps),
            "same_process": True,
            "evidence": "one PTY child advanced in place; before/after frames share this run",
            "pid": session.process.pid if session.process is not None else None,
            "phases": transition_phases,
        }
    run_record: Dict[str, Any] = {
        "id": run_id,
        "label": options.label,
        "evidence_class": options.evidence_class,
        "fixture_contract": fixture_contract.FIXTURE_CONTRACT_PATH
        if options.fixture_id
        else None,
        "fixture_id": options.fixture_id,
        "scenario": options.fixture_scenario or options.fixture_id,
        "scenario_contract": scenario_contract.to_dict() if scenario_contract else None,
        "screen": options.screen,
        "theme": options.theme,
        "command": record_argv(options.argv),
        "code_revision": revision_record["code_revision"],
        "binary": revision_record["binary"],
        "cwd": sanitize_path(options.cwd or os.getcwd()),
        "env": record_env(env),
        "env_mode": options.env_mode,
        "terminal": {
            "columns": options.columns,
            "rows": options.rows,
            "term": env.get("TERM"),
            "colorterm": env.get("COLORTERM"),
            "no_color": bool(env.get("NO_COLOR")),
        },
        "started_at": started_at,
        "finished_at": None if options.deterministic else utc_now(),
        "duration_ms": 0
        if options.deterministic
        else int((time.monotonic() - started_mono) * 1000),
        "deterministic": {
            "enabled": options.deterministic,
            "quiet_ms": options.quiet_ms,
            "stable_frames": options.stable_frames,
            "stable_interval_ms": options.stable_interval_ms,
            "frame_hashes": [record["hashes"]["frame"] for record in capture_records],
            "sha256": sha256_bytes(
                "".join(record["hashes"]["frame"] for record in capture_records).encode()
            ),
        },
        "exit": exit_dict,
        "font": font_set.to_dict(),
        "unicode": {
            "required": options.require_unicode,
            "required_categories": required,
            "categories": fontlib.coverage_dict(font_set.coverage),
            "missing_categories": [
                row.category for row in font_set.coverage if not row.ok
            ],
            "status": "pass"
            if not fontlib.missing_categories(font_set.coverage, required)
            else "incomplete",
        },
        "fonts": {
            "primary": font_set.family,
            "fallback_chain": [face.to_dict() for face in font_set.faces],
            "pinned_cache": fontlib.pinned_status(),
            "cache_metadata": fontlib.cache_metadata(),
            "prefer_color_emoji": font_set.prefer_color_emoji,
        },
        "sanitization": {
            "status": "pass",
            "allowed_hosts": sorted(options.allowed_hosts),
            "allowed_suffixes": sorted(DEFAULT_ALLOWED_SUFFIXES),
            "custom_redactions": len(options.custom_redactions),
        },
        "script": {
            "source": script_source,
            "steps": sanitize_metadata_value(steps),
        },
        "transition": transition_record,
        "session_ansi": {
            "path": _rel(session_ansi_path, options.out) if session_ansi_path else None,
            "sha256": sha256_file(session_ansi_path) if session_ansi_path else None,
            "bytes": len(raw_ansi),
        },
        "captures": [record["id"] for record in capture_records],
        "status": "pass",
    }

    # Sanitize metadata and verify the final manifest text before publishing.
    run_record = sanitize_metadata_value(run_record)
    capture_records = sanitize_metadata_value(capture_records)
    manifest_path = options.manifest or (options.out / "manifest.json")
    if not options.append and manifest_path.exists():
        manifest_path.unlink()
    manifest_preview = {
        "schema": MANIFEST_SCHEMA,
        "tool": tool_info(Path.cwd()),
        "runs": [run_record],
        "captures": capture_records,
    }
    manifest_text = json.dumps(
        manifest_preview, ensure_ascii=False, indent=2, sort_keys=True
    )
    try:
        assert_artifacts_clean(
            raw_ansi=raw_ansi,
            grid_text="\n".join(c["grid"].plain_text(trim=False) for c in captures),
            manifest_text=manifest_text,
            allowed_hosts=options.allowed_hosts,
            extra_patterns=options.custom_redactions,
        )
    except SanitizationError as exc:
        shutil.rmtree(capture_dir, ignore_errors=True)
        _write_failure(
            options,
            error_type="SanitizationError",
            message="manifest or artifacts failed final sanitization",
            violations=exc.violations,
        )
        raise

    (capture_dir / "run.json").write_text(
        json.dumps(run_record, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )
    manifest = merge_manifest(
        manifest_path,
        tool=tool_info(Path.cwd()),
        run=run_record,
        captures=capture_records,
        replace_label=options.append,
    )
    return {
        "status": "pass",
        "label": options.label,
        "manifest": str(manifest_path),
        "run": run_record["id"],
        "captures": [record["id"] for record in capture_records],
        "exit": exit_dict,
        "deterministic": run_record["deterministic"],
        "sanitization": "pass",
    }


def _rel(path: Optional[Path], base: Path) -> Optional[str]:
    if path is None:
        return None
    try:
        return str(path.resolve().relative_to(base.resolve()))
    except ValueError:
        return str(path)


def _load_grid(path: Path) -> CellGrid:
    value = json.loads(path.read_text(encoding="utf-8"))
    return CellGrid.from_dict(value)


def cmd_capture(args: argparse.Namespace) -> int:
    argv = list(args.argv or [])
    if argv and argv[0] == "--":
        argv = argv[1:]
    if args.command_string:
        if argv:
            raise CaptureError("use either --command or a trailing -- command, not both")
        argv = shlex.split(args.command_string)
    if not argv:
        raise CaptureError("no command supplied; pass --command or -- <argv...>")
    options = CaptureOptions(
        out=Path(args.out).expanduser(),
        label=args.label,
        columns=args.width,
        rows=args.height,
        theme=args.theme,
        argv=argv,
        fixture_id=args.fixture_id,
        fixture_scenario=args.fixture_scenario,
        screen=args.screen,
        script=Path(args.script).expanduser() if args.script else None,
        quiet_ms=args.settle_ms,
        timeout_ms=args.timeout_ms,
        stable_frames=args.stable_frames,
        stable_interval_ms=args.stable_interval_ms,
        min_wait_ms=args.min_wait_ms,
        env_overrides=_parse_env(args.env or []),
        env_mode=args.env_mode,
        cwd=args.cwd,
        font=args.font,
        font_size=args.font_size,
        allow_non_mono=args.allow_non_mono,
        formats=_parse_formats(args.formats),
        caption=args.caption,
        caption_text=list(args.caption_text or []),
        require_text=list(args.require_text or []),
        require_glyph_coverage=args.require_glyph_coverage,
        require_unicode=args.require_unicode,
        required_categories=list(args.require_category or []),
        emoji_style=args.emoji_style,
        font_dir=args.font_dir,
        allowed_hosts=list(args.allow_url_host or []) + sorted(DEFAULT_ALLOWED_HOSTS),
        custom_redactions=compile_custom_patterns(args.redact or []),
        manifest=Path(args.manifest).expanduser() if args.manifest else None,
        append=not args.no_append,
        deterministic=args.deterministic,
        graceful_key=None if args.no_quit else args.graceful_key,
        no_quit=args.no_quit,
        evidence_class=args.evidence,
        allow_unlisted_screen=args.allow_unlisted_screen,
    )
    try:
        result = run_capture(options)
    except SanitizationError:
        print(json.dumps({"status": "failed", "error": "sanitization"}, sort_keys=True))
        return 2
    except (CaptureError, ScriptError) as exc:
        print(json.dumps({"status": "failed", "error": str(exc)}, sort_keys=True))
        return 1
    print(json.dumps(result, ensure_ascii=False, sort_keys=True))
    return 0


def cmd_render(args: argparse.Namespace) -> int:
    grid = _load_grid(Path(args.cells).expanduser())
    validation = grid.validate()
    if not validation.ok:
        print(json.dumps({"status": "failed", "validation": validation.to_dict()}, sort_keys=True))
        return 1
    font_set = load_font_set(
        args.font,
        size=args.font_size,
        allow_non_mono=args.allow_non_mono,
        font_dir=args.font_dir,
        prefer_color_emoji=args.emoji_style in {"auto", "color"},
    )
    palette = get_palette(args.theme)
    out = Path(args.out).expanduser()
    svg = Path(args.svg).expanduser() if args.svg else None
    caption = None
    if args.caption:
        caption = [
            f"{args.fixture_id or 'CAPTURE'} · {args.capture_name} · "
            f"{grid.columns}x{grid.rows} · {args.theme}",
            "rendered from recorded terminal cells, not a mockup",
        ]
    result = render_both(
        grid,
        png_path=out,
        svg_path=svg,
        font_set=font_set,
        palette=palette,
        caption=caption,
        label=args.label,
        capture_name=args.capture_name,
        fixture_id=args.fixture_id,
        screen=args.screen,
        theme=args.theme,
    )
    if result.missing_glyphs and args.require_unicode:
        print(
            json.dumps(
                {
                    "status": "failed",
                    "error": "missing glyphs",
                    "render": result.to_dict(),
                },
                ensure_ascii=False,
                sort_keys=True,
            )
        )
        return 1
    print(json.dumps({"status": "pass", "render": result.to_dict()}, ensure_ascii=False, sort_keys=True))
    return 0


def cmd_doctor(args: argparse.Namespace) -> int:
    """Report font coverage, fallback chain and optional pinned fonts."""
    try:
        font_set = load_font_set(
            args.font,
            size=args.font_size,
            allow_non_mono=args.allow_non_mono,
            font_dir=args.font_dir,
            prefer_color_emoji=args.emoji_style in {"auto", "color"},
        )
    except (FileNotFoundError, ValueError) as exc:
        print(
            json.dumps(
                {"status": "failed", "error": f"{type(exc).__name__}: {exc}"},
                sort_keys=True,
            )
        )
        return 1
    rows = font_set.coverage
    required = list(args.require_category or [])
    if args.require_unicode:
        required = list(
            dict.fromkeys(required + list(fontlib.UNICODE_REQUIRED_CATEGORIES))
        )
    missing = fontlib.missing_categories(rows, required)
    pinned = fontlib.pinned_status()
    pinned_problems = [
        name
        for name, entry in pinned.items()
        if entry.get("exists")
        and entry.get("expected_sha256")
        and not entry.get("sha256_ok", entry.get("actual_sha256") == entry.get("expected_sha256"))
    ]
    report = {
        "schema": "tui-capture/doctor/v1",
        "status": "pass" if not missing and not pinned_problems else "incomplete",
        "primary": {
            "family": font_set.family,
            "path": str(font_set.regular_path),
            "size": font_set.size,
            "cell_width": font_set.cell_width,
            "cell_height": font_set.cell_height,
            "monospace": True,
            "sha256": font_set.sha256,
        },
        "fallback_chain": [face.to_dict() for face in font_set.faces],
        "coverage": fontlib.coverage_dict(rows),
        "required_categories": required,
        "missing_categories": missing,
        "missing_chars": {
            row.category: list(row.missing)
            for row in rows
            if not row.ok
        },
        "pinned_fonts": pinned,
        "pinned_problems": pinned_problems,
        "cache_metadata": fontlib.cache_metadata(),
        "notes": list(font_set.notes),
        "limitations": [
            "Coverage is cmap/glyph-name based; a .notdef box is not accepted as coverage.",
            "Color emoji are downscaled from a bitmap strike and are host-font dependent.",
            "Regional-indicator flags may occupy separate cells because pyte reports them that way.",
        ],
    }
    print(json.dumps(report, ensure_ascii=False, sort_keys=True))
    return 0 if report["status"] == "pass" else 1


def cmd_validate(args: argparse.Namespace) -> int:
    if args.cells:
        grid = _load_grid(Path(args.cells).expanduser())
        validation = grid.validate()
        print(json.dumps({"status": "pass" if validation.ok else "failed", "validation": validation.to_dict()}, sort_keys=True))
        return 0 if validation.ok else 1
    if args.manifest:
        path = Path(args.manifest).expanduser()
        manifest = json.loads(path.read_text(encoding="utf-8"))
        issues = validate_manifest(manifest, base_dir=path.parent if args.check_files else None)
        print(json.dumps({"status": "pass" if not issues else "failed", "issues": issues}, sort_keys=True))
        return 0 if not issues else 1
    raise CaptureError("validate requires --cells or --manifest")


def cmd_hash(args: argparse.Namespace) -> int:
    result = {}
    for item in args.paths:
        path = Path(item).expanduser()
        if not path.is_file():
            raise CaptureError(f"not a file: {item}")
        result[str(path)] = sha256_file(path)
    print(json.dumps(result, ensure_ascii=False, sort_keys=True))
    return 0


def cmd_revision(args: argparse.Namespace) -> int:
    repo = Path(args.repo).expanduser()
    record = revisionlib.git_revision(repo)
    binary = None
    if args.binary:
        path = Path(args.binary).expanduser()
        if not path.is_file():
            raise CaptureError(f"not a file: {args.binary}")
        binary = {"path": str(path), "sha256": revisionlib.sha256_file(path)}
    record["binary"] = binary
    print(json.dumps(record, ensure_ascii=False, sort_keys=True))
    return 0


FIXTURES = list(fixture_contract.FIXTURE_IDS)
SCREENS = list(fixture_contract.SCREENS)
SIZES = list(fixture_contract.SIZES)
BOUNDARY_SIZES = list(fixture_contract.BOUNDARY_SIZES)
THEMES = list(fixture_contract.THEMES)
REPRESENTATIVE_FIXTURES = {"F01", "F05", "F06", "F08", "F09", "F15"}
REPRESENTATIVE_SIZES = {(72, 24), (120, 40), (150, 70)}
EVIDENCE_CLASSES = ("fixture", "toolchain-selftest", "real-daemon")


def _parse_sizes(value: Optional[str]) -> List[Tuple[int, int]]:
    if not value:
        return list(SIZES)
    result = []
    for item in value.split(","):
        item = item.strip()
        if not item:
            continue
        match = re.fullmatch(r"(\d+)x(\d+)", item)
        if not match:
            raise CaptureError(f"invalid size {item!r}; expected WxH")
        result.append((int(match.group(1)), int(match.group(2))))
    return result


def _parse_list(value: Optional[str], default: Sequence[str]) -> List[str]:
    if not value:
        return list(default)
    return [item.strip() for item in value.split(",") if item.strip()]


def _load_scenario_themes(path: Optional[str]) -> Dict[str, str]:
    if not path:
        return {}
    value = json.loads(Path(path).expanduser().read_text(encoding="utf-8"))
    if not isinstance(value, dict):
        raise CaptureError("--scenario-themes file must be a JSON object")
    result: Dict[str, str] = {}
    for fixture_id, theme in value.items():
        fixture_contract.must_lookup(str(fixture_id))
        if theme not in fixture_contract.THEMES:
            raise CaptureError(
                f"scenario theme for {fixture_id} is {theme!r}; "
                f"expected one of {', '.join(fixture_contract.THEMES)}"
            )
        result[str(fixture_id).upper()] = str(theme)
    return result


def _screens_for(fixture_id: str, requested: Optional[str]) -> List[str]:
    scenario = fixture_contract.must_lookup(fixture_id)
    if not requested:
        return list(scenario.screens)
    if requested.strip().lower() == "all":
        return list(SCREENS)
    names = [item.strip() for item in requested.split(",") if item.strip()]
    unknown = [name for name in names if name not in SCREENS]
    if unknown:
        raise CaptureError(f"unknown screen names: {', '.join(unknown)}")
    return names


def _matrix_plan(args: argparse.Namespace) -> List[Dict[str, Any]]:
    fixtures = _parse_list(args.fixtures, FIXTURES)
    sizes = _parse_sizes(args.sizes)
    if args.boundary:
        sizes = sizes + [size for size in BOUNDARY_SIZES if size not in sizes]
    explicit_themes = _parse_list(args.themes, [])
    scenario_themes = _load_scenario_themes(args.scenario_themes)
    plan = []
    for fixture in fixtures:
        scenario = fixture_contract.must_lookup(fixture)
        screens = _screens_for(fixture, args.screens)
        for screen in screens:
            if screen not in scenario.screens:
                raise CaptureError(
                    f"fixture {fixture} does not define screen {screen!r}; "
                    f"contract screens: {', '.join(scenario.screens)}"
                )
            base_theme = scenario_themes.get(
                fixture, explicit_themes[0] if explicit_themes else "dark"
            )
            themes = explicit_themes or [base_theme]
            for width, height in sizes:
                for theme in themes:
                    representative = (
                        args.asset_policy == "all"
                        or (
                            fixture in REPRESENTATIVE_FIXTURES
                            and (width, height) in REPRESENTATIVE_SIZES
                            and theme == base_theme
                        )
                        or (
                            fixture in REPRESENTATIVE_FIXTURES
                            and screen == "overview"
                            and (width, height) == (120, 40)
                            and theme in {"dark", "light", "ansi", "none"}
                        )
                    )
                    plan.append(
                        {
                            "fixture": fixture,
                            "screen": screen,
                            "width": width,
                            "height": height,
                            "theme": theme,
                            "label": f"{fixture}-{screen}-{width}x{height}-{theme}",
                            "render_png": bool(representative),
                            "status": "pending",
                        }
                    )
    return plan


def cmd_matrix(args: argparse.Namespace) -> int:
    plan = _matrix_plan(args)
    out = Path(args.out).expanduser()
    out.mkdir(parents=True, exist_ok=True)
    plan_path = out / "matrix-plan.json"
    plan_sizes = sorted({(item["width"], item["height"]) for item in plan})
    plan_themes = sorted({item["theme"] for item in plan})
    plan_record = {
        "schema": "tui-capture/matrix/v1",
        "generated_by": f"tui-capture {__version__}",
        "fixture_contract": fixture_contract.FIXTURE_CONTRACT_PATH,
        "fixture_binary": fixture_contract.FIXTURE_BINARY_PATH,
        "asset_policy": args.asset_policy,
        "fixtures": sorted({item["fixture"] for item in plan}),
        "scenario_screens": {
            fixture_id: list(fixture_contract.must_lookup(fixture_id).screens)
            for fixture_id in sorted({item["fixture"] for item in plan})
        },
        "screens": sorted({item["screen"] for item in plan}),
        "sizes": [f"{w}x{h}" for w, h in plan_sizes],
        "themes": plan_themes,
        "scenario_themes": _load_scenario_themes(args.scenario_themes),
        "plan": plan,
    }
    plan_path.write_text(
        json.dumps(plan_record, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )
    if args.dry_run:
        print(
            json.dumps(
                {
                    "status": "planned",
                    "plan": str(plan_path),
                    "cells": len(plan),
                    "pngs": sum(1 for item in plan if item["render_png"]),
                },
                sort_keys=True,
            )
        )
        return 0
    if not args.command_string and not args.argv:
        raise CaptureError("matrix run requires --command or -- <argv...>")
    base_argv = list(args.argv or [])
    if base_argv and base_argv[0] == "--":
        base_argv = base_argv[1:]
    if args.command_string:
        base_argv = shlex.split(args.command_string)
    wrapper = Path(__file__).resolve().parent.parent / "tui-capture"
    jobs = max(1, min(4, int(getattr(args, "jobs", 1) or 1)))
    cell_formats = getattr(args, "cell_formats", "text,ansi") or "text,ansi"
    png_formats = getattr(args, "png_formats", "png,svg,cells,text,ansi") or "png,svg,cells,text,ansi"
    runs_dir = out / ".runs"
    runs_dir.mkdir(parents=True, exist_ok=True)

    def run_item(index: int, item: Dict[str, Any]) -> Dict[str, Any]:
        run_manifest = runs_dir / f"{safe_component(item['label'])}.json"
        cmd = [
            sys.executable,
            str(wrapper),
            "capture",
            "--out",
            str(out),
            "--label",
            item["label"],
            "--width",
            str(item["width"]),
            "--height",
            str(item["height"]),
            "--theme",
            item["theme"],
            "--fixture-id",
            item["fixture"],
            "--screen",
            item["screen"],
            "--deterministic",
            "--evidence",
            args.evidence,
            "--env-mode",
            args.env_mode,
            "--formats",
            png_formats if item["render_png"] else cell_formats,
            "--require-text",
            fixture_contract.FIXTURE_BANNER,
            "--manifest",
            str(run_manifest),
            "--no-append",
            "--",
            *base_argv,
        ]
        try:
            result = subprocess.run(
                cmd, capture_output=True, text=True, timeout=args.run_timeout
            )
        except subprocess.TimeoutExpired:
            item["status"] = "timeout"
            item["stderr_tail"] = f"capture exceeded {args.run_timeout}s"
            return item
        item["status"] = "pass" if result.returncode == 0 else "failed"
        item["returncode"] = result.returncode
        if result.returncode != 0:
            item["stderr_tail"] = (result.stderr or result.stdout)[-2000:]
        return item

    failures = 0
    completed = 0
    pending = [item for item in plan if item["status"] == "pending"]
    from concurrent.futures import ThreadPoolExecutor, as_completed

    with ThreadPoolExecutor(max_workers=jobs) as pool:
        futures = {
            pool.submit(run_item, index, item): (index, item)
            for index, item in enumerate(pending, start=1)
        }
        for future in as_completed(futures):
            index, item = futures[future]
            try:
                item = future.result()
            except Exception as exc:  # pragma: no cover - defensive
                item["status"] = "failed"
                item["stderr_tail"] = f"{type(exc).__name__}: {exc}"
            completed += 1
            if item["status"] != "pass":
                failures += 1
            plan_record["completed"] = completed
            plan_record["failures"] = failures
            plan_path.write_text(
                json.dumps(plan_record, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
                encoding="utf-8",
            )
            print(
                f"[{completed}/{len(pending)}] {item['label']} {item['status']}",
                file=sys.stderr,
                flush=True,
            )
            if failures and args.fail_fast:
                for f in futures:
                    f.cancel()
                break

    # Aggregate the per-run manifests into one index.  Runs are merged
    # sequentially so the shared manifest file is never written concurrently.
    tool = tool_info(Path.cwd())
    for item in plan:
        run_manifest = runs_dir / f"{safe_component(item['label'])}.json"
        if not run_manifest.is_file():
            continue
        try:
            single = json.loads(run_manifest.read_text(encoding="utf-8"))
        except json.JSONDecodeError:
            continue
        for run in single.get("runs", []):
            merge_manifest(
                out / "manifest.json",
                tool=tool,
                run=run,
                captures=[
                    c for c in single.get("captures", []) if c.get("run_id") == run.get("id")
                ],
                replace_label=True,
            )
    plan_record["jobs"] = jobs
    plan_record["cell_formats"] = cell_formats
    plan_record["png_formats"] = png_formats
    plan_record["completed"] = completed
    plan_record["failures"] = failures
    plan_path.write_text(
        json.dumps(plan_record, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )
    print(
        json.dumps(
            {
                "status": "pass" if failures == 0 else "failed",
                "plan": str(plan_path),
                "cells": len(plan),
                "completed": completed,
                "failures": failures,
                "jobs": jobs,
            },
            sort_keys=True,
        )
    )
    return 0 if failures == 0 else 1


def cmd_smoke_fixtures(args: argparse.Namespace) -> int:
    """Readiness smoke for the root worker's `internal/tui/cmd/fixture` binary.

    It is a capture-tool check, not a fixture implementation: one real-PTY
    capture per frozen scenario/screen at a single size, requiring the visible
    `TEST FIXTURE` label and a well-formed manifest.  It writes no PNG by
    default so it stays cheap enough to run before the full matrix.
    """
    out = Path(args.out).expanduser()
    out.mkdir(parents=True, exist_ok=True)
    base_argv = list(args.argv or [])
    if base_argv and base_argv[0] == "--":
        base_argv = base_argv[1:]
    if args.command_string:
        base_argv = shlex.split(args.command_string)
    if not base_argv:
        raise CaptureError("smoke-fixtures requires --command or -- <argv...>")
    width, height = _parse_sizes(args.size)[0]
    themes = _parse_list(args.themes, [])
    fixtures = _parse_list(args.fixtures, FIXTURES)
    wrapper = Path(__file__).resolve().parent.parent / "tui-capture"
    results: List[Dict[str, Any]] = []
    failures = 0
    for fixture in fixtures:
        scenario = fixture_contract.must_lookup(fixture)
        screens = _screens_for(fixture, args.screens)
        for screen in screens:
            if screen not in scenario.screens:
                raise CaptureError(
                    f"fixture {fixture} does not define screen {screen!r}"
                )
            theme = themes[0] if themes else "dark"
            label = f"smoke-{fixture}-{screen}-{width}x{height}-{theme}"
            cmd = [
                sys.executable,
                str(wrapper),
                "capture",
                "--out",
                str(out),
                "--label",
                label,
                "--width",
                str(width),
                "--height",
                str(height),
                "--theme",
                theme,
                "--fixture-id",
                fixture,
                "--screen",
                screen,
                "--deterministic",
                "--evidence",
                args.evidence,
                "--env-mode",
                "minimal",
                "--formats",
                "cells,text,ansi",
                "--require-text",
                fixture_contract.FIXTURE_BANNER,
                "--",
                *base_argv,
            ]
            started = time.monotonic()
            result = subprocess.run(cmd, capture_output=True, text=True)
            elapsed_ms = int((time.monotonic() - started) * 1000)
            record: Dict[str, Any] = {
                "fixture": fixture,
                "screen": screen,
                "theme": theme,
                "label": label,
                "returncode": result.returncode,
                "duration_ms": elapsed_ms,
                "status": "pass" if result.returncode == 0 else "failed",
            }
            if result.returncode == 0:
                try:
                    summary = json.loads(result.stdout)
                except json.JSONDecodeError:
                    summary = {}
                record["captures"] = summary.get("captures", [])
                record["manifest"] = summary.get("manifest")
            else:
                failures += 1
                record["error"] = (result.stderr or result.stdout)[-2000:]
                if args.fail_fast:
                    results.append(record)
                    break
            results.append(record)
            print(
                f"[{len(results)}] {label} {record['status']}",
                file=sys.stderr,
                flush=True,
            )
        if failures and args.fail_fast:
            break
    report = {
        "schema": "tui-capture/fixture-smoke/v1",
        "fixture_contract": fixture_contract.FIXTURE_CONTRACT_PATH,
        "fixture_binary": fixture_contract.FIXTURE_BINARY_PATH,
        "command": record_argv(base_argv),
        "size": f"{width}x{height}",
        "themes": themes or ["dark"],
        "status": "pass" if failures == 0 else "failed",
        "failures": failures,
        "cells": len(results),
        "results": sanitize_metadata_value(results),
    }
    report_path = out / "smoke-report.json"
    report_path.write_text(
        json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )
    print(
        json.dumps(
            {
                "status": report["status"],
                "report": str(report_path),
                "cells": report["cells"],
                "failures": failures,
            },
            sort_keys=True,
        )
    )
    return 0 if failures == 0 else 1


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="tui-capture",
        description="Capture a real Bubble Tea PTY session and render it faithfully.",
    )
    parser.add_argument("--version", action="version", version=f"tui-capture {__version__}")
    sub = parser.add_subparsers(dest="command", required=True)

    cap = sub.add_parser("capture", help="run a command in a real PTY and capture frames")
    cap.add_argument("--out", required=True, help="artifact directory")
    cap.add_argument("--label", required=True, help="run label and artifact directory name")
    cap.add_argument("--width", type=int, default=80)
    cap.add_argument("--height", type=int, default=24)
    cap.add_argument("--theme", choices=["dark", "light", "ansi", "none"], default="dark")
    cap.add_argument("--fixture-id", default=None)
    cap.add_argument("--fixture-scenario", default=None)
    cap.add_argument("--screen", default=None)
    cap.add_argument("--script", default=None)
    cap.add_argument("--command", dest="command_string", default=None)
    cap.add_argument("--env", action="append", default=[])
    cap.add_argument("--env-mode", choices=["inherit", "minimal"], default="inherit")
    cap.add_argument("--cwd", default=None)
    cap.add_argument("--font", default=None)
    cap.add_argument("--font-size", type=int, default=15)
    cap.add_argument("--allow-non-mono", action="store_true")
    cap.add_argument("--formats", default="png,svg,cells,text,ansi")
    cap.add_argument("--settle-ms", type=int, default=300)
    cap.add_argument("--timeout-ms", type=int, default=20000)
    cap.add_argument("--stable-frames", type=int, default=2)
    cap.add_argument("--stable-interval-ms", type=int, default=100)
    cap.add_argument("--min-wait-ms", type=int, default=0)
    cap.add_argument("--caption", dest="caption", action="store_true", default=None)
    cap.add_argument("--no-caption", dest="caption", action="store_false")
    cap.add_argument("--caption-text", action="append", default=[])
    cap.add_argument("--require-text", action="append", default=[])
    cap.add_argument("--require-glyph-coverage", action="store_true")
    cap.add_argument("--require-unicode", action="store_true")
    cap.add_argument("--require-category", action="append", default=[])
    cap.add_argument("--emoji-style", choices=["auto", "color", "mono"], default="auto")
    cap.add_argument("--font-dir", default=None)
    cap.add_argument("--allow-url-host", action="append", default=[])
    cap.add_argument("--redact", action="append", default=[])
    cap.add_argument("--manifest", default=None)
    cap.add_argument("--no-append", action="store_true")
    cap.add_argument("--deterministic", action="store_true")
    cap.add_argument("--evidence", choices=list(EVIDENCE_CLASSES) + ["unspecified"], default="unspecified")
    cap.add_argument("--allow-unlisted-screen", action="store_true")
    cap.add_argument("--graceful-key", default="q")
    cap.add_argument("--no-quit", action="store_true")
    cap.add_argument("argv", nargs=argparse.REMAINDER, help="command after --")

    ren = sub.add_parser("render", help="render a recorded cells.json to PNG/SVG")
    ren.add_argument("--cells", required=True)
    ren.add_argument("--out", required=True)
    ren.add_argument("--svg", default=None)
    ren.add_argument("--font", default=None)
    ren.add_argument("--font-size", type=int, default=15)
    ren.add_argument("--allow-non-mono", action="store_true")
    ren.add_argument("--theme", choices=["dark", "light", "ansi", "none"], default="dark")
    ren.add_argument("--label", default="")
    ren.add_argument("--capture-name", default="frame")
    ren.add_argument("--fixture-id", default=None)
    ren.add_argument("--screen", default=None)
    ren.add_argument("--caption", action="store_true")
    ren.add_argument("--require-unicode", action="store_true")
    ren.add_argument("--emoji-style", choices=["auto", "color", "mono"], default="auto")
    ren.add_argument("--font-dir", default=None)

    val = sub.add_parser("validate", help="validate a cells.json or a manifest")
    val.add_argument("--cells", default=None)
    val.add_argument("--manifest", default=None)
    val.add_argument("--check-files", action="store_true")

    doc = sub.add_parser(
        "doctor",
        help="report font coverage, fallback chain and pinned font status",
    )
    doc.add_argument("--font", default=None)
    doc.add_argument("--font-size", type=int, default=15)
    doc.add_argument("--allow-non-mono", action="store_true")
    doc.add_argument("--font-dir", default=None)
    doc.add_argument("--emoji-style", choices=["auto", "color", "mono"], default="auto")
    doc.add_argument("--require-unicode", action="store_true")
    doc.add_argument("--require-category", action="append", default=[])

    has = sub.add_parser("hash", help="sha256 files")
    has.add_argument("paths", nargs="+")

    rev = sub.add_parser(
        "revision",
        help="report HEAD/tree and classify dirty vs user-untracked worktree files",
    )
    rev.add_argument("--repo", default=".")
    rev.add_argument("--binary", default=None)

    mat = sub.add_parser("matrix", help="plan or run the fixture/size/theme matrix")
    mat.add_argument("--out", required=True)
    mat.add_argument("--fixtures", default=None)
    mat.add_argument("--screens", default=None)
    mat.add_argument("--sizes", default=None)
    mat.add_argument("--themes", default=None)
    mat.add_argument("--scenario-themes", default=None)
    mat.add_argument("--env-mode", choices=["inherit", "minimal"], default="minimal")
    mat.add_argument("--evidence", choices=list(EVIDENCE_CLASSES), default="fixture")
    mat.add_argument("--boundary", action="store_true")
    mat.add_argument("--asset-policy", choices=["representative", "all"], default="representative")
    mat.add_argument("--jobs", type=int, default=1, help="bounded parallel captures (1-4)")
    mat.add_argument("--cell-formats", default="text,ansi")
    mat.add_argument("--png-formats", default="png,svg,cells,text,ansi")
    mat.add_argument("--run-timeout", type=int, default=120)
    mat.add_argument("--dry-run", action="store_true")
    mat.add_argument("--fail-fast", action="store_true")
    mat.add_argument("--command", dest="command_string", default=None)
    mat.add_argument("argv", nargs=argparse.REMAINDER)

    smoke = sub.add_parser(
        "smoke-fixtures",
        help="capture every frozen scenario/screen once to check fixture readiness",
    )
    smoke.add_argument("--out", required=True)
    smoke.add_argument("--fixtures", default=None)
    smoke.add_argument("--screens", default=None)
    smoke.add_argument("--size", default="80x24")
    smoke.add_argument("--themes", default=None)
    smoke.add_argument("--evidence", choices=list(EVIDENCE_CLASSES), default="fixture")
    smoke.add_argument("--fail-fast", action="store_true")
    smoke.add_argument("--command", dest="command_string", default=None)
    smoke.add_argument("argv", nargs=argparse.REMAINDER)
    return parser


def main(argv: Optional[Sequence[str]] = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        if args.command == "capture":
            return cmd_capture(args)
        if args.command == "render":
            return cmd_render(args)
        if args.command == "validate":
            return cmd_validate(args)
        if args.command == "doctor":
            return cmd_doctor(args)
        if args.command == "hash":
            return cmd_hash(args)
        if args.command == "revision":
            return cmd_revision(args)
        if args.command == "matrix":
            return cmd_matrix(args)
        if args.command == "smoke-fixtures":
            return cmd_smoke_fixtures(args)
    except CaptureError as exc:
        print(json.dumps({"status": "failed", "error": str(exc)}, sort_keys=True), file=sys.stderr)
        return 1
    except SanitizationError as exc:
        print(json.dumps({"status": "failed", "error": "sanitization", "violations": [v.to_dict() for v in exc.violations]}, sort_keys=True))
        return 2
    except KeyboardInterrupt:
        return 130
    except Exception as exc:
        # Rendering can fail after some artifacts have been written (for
        # example an unknown ANSI colour).  Do not leave a partial, misleading
        # screenshot directory behind.
        out_dir = getattr(args, "out", None)
        label = getattr(args, "label", None)
        if out_dir and label:
            capture_dir = Path(out_dir).expanduser() / safe_component(label)
            if not (capture_dir / "FAILED.json").exists():
                shutil.rmtree(capture_dir, ignore_errors=True)
        print(
            json.dumps(
                {"status": "failed", "error": f"{type(exc).__name__}: {exc}"},
                sort_keys=True,
            )
        )
        return 1
    return 1
