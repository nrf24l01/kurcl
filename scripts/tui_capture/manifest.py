"""Machine-readable capture manifest.

The manifest is the index for every artifact: dimensions, theme, fixture and
screen identity, hashes, validation, sanitization, terminal lifecycle and font
provenance.  It is deliberately plain JSON so a CI job or a human can audit it
without running the renderer.
"""

from __future__ import annotations

import hashlib
import json
import os
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Dict, Iterable, List, Optional, Sequence

from . import SCHEMA_VERSION, __version__
from .sanitize import sanitize_metadata_value

MANIFEST_SCHEMA = "tui-capture/manifest/v1"

ENV_ALLOWLIST = {
    "TERM",
    "COLORTERM",
    "NO_COLOR",
    "FORCE_COLOR",
    "CLICOLOR",
    "CLICOLOR_FORCE",
    "LANG",
    "LC_ALL",
    "LC_CTYPE",
    "TZ",
    "SOURCE_DATE_EPOCH",
    "XDG_CONFIG_HOME",
    "XDG_DATA_HOME",
    "XDG_STATE_HOME",
    "XDG_RUNTIME_DIR",
    "KURCL_THEME",
    "KURCL_FIXTURE",
    "KURCL_FIXTURE_ID",
    "KURCL_FIXTURE_SCREEN",
    "KURCL_FIXTURE_SCENARIO",
    "KURCL_FIXTURE_SEED",
    "KURCL_FIXTURE_CLOCK",
    "KURCL_FIXTURE_BANNER",
}
SENSITIVE_ENV_SUBSTRINGS = ("TOKEN", "SECRET", "PASSWORD", "PASSWD", "API_KEY", "PRIVATE")


def utc_now() -> str:
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def canonical_json(value: Any) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def _git(args: Sequence[str], cwd: Path) -> Optional[str]:
    try:
        result = subprocess.run(
            ["git", *args],
            cwd=str(cwd),
            check=True,
            capture_output=True,
            text=True,
            timeout=5,
        )
        return result.stdout.strip()
    except (subprocess.SubprocessError, OSError):
        return None


def tool_info(repo_root: Optional[Path] = None) -> Dict[str, Any]:
    root = repo_root or Path.cwd()
    commit = _git(["rev-parse", "HEAD"], root)
    status = _git(["status", "--porcelain"], root)
    try:
        import pyte
        import PIL
        import wcwidth
        import fontTools

        versions = {
            "pyte": getattr(pyte, "__version__", None)
            or _package_version("pyte"),
            "pillow": PIL.__version__,
            "wcwidth": getattr(wcwidth, "__version__", None) or _package_version("wcwidth"),
            "fonttools": getattr(fontTools, "version", None)
            or _package_version("fonttools"),
        }
    except Exception:
        versions = {}
    return {
        "name": "tui-capture",
        "version": __version__,
        "schema": SCHEMA_VERSION,
        "python": sys.version.split()[0],
        "source_commit": commit,
        "source_dirty": bool(status),
        "dependencies": versions,
    }


def _package_version(name: str) -> Optional[str]:
    try:
        from importlib.metadata import version

        return version(name)
    except Exception:
        return None


def record_env(env: Dict[str, str], *, repo_root: Optional[Path] = None) -> Dict[str, str]:
    recorded: Dict[str, str] = {}
    for key, value in sorted(env.items()):
        if key not in ENV_ALLOWLIST and not key.startswith("KURCL_"):
            continue
        if any(part in key.upper() for part in SENSITIVE_ENV_SUBSTRINGS):
            continue
        clean = sanitize_metadata_value(value, repo_root=repo_root)
        recorded[key] = str(clean)
    return recorded


def record_argv(argv: Sequence[str], *, repo_root: Optional[Path] = None) -> List[str]:
    clean = sanitize_metadata_value(list(argv), repo_root=repo_root)
    return [str(item) for item in clean]


def new_manifest(tool: Dict[str, Any]) -> Dict[str, Any]:
    return {
        "schema": MANIFEST_SCHEMA,
        "tool": tool,
        "runs": [],
        "captures": [],
    }


def load_manifest(path: Path) -> Dict[str, Any]:
    if not path.exists():
        raise FileNotFoundError(path)
    value = json.loads(path.read_text(encoding="utf-8"))
    if value.get("schema") != MANIFEST_SCHEMA:
        raise ValueError(
            f"unsupported manifest schema in {path}: {value.get('schema')!r}"
        )
    return value


def merge_manifest(
    path: Path,
    *,
    tool: Dict[str, Any],
    run: Dict[str, Any],
    captures: Sequence[Dict[str, Any]],
    replace_label: bool = True,
) -> Dict[str, Any]:
    if path.exists():
        manifest = load_manifest(path)
    else:
        manifest = new_manifest(tool)
    manifest["tool"] = tool
    run_id = str(run["id"])
    if replace_label:
        manifest["runs"] = [r for r in manifest.get("runs", []) if r.get("id") != run_id]
        manifest["captures"] = [
            c for c in manifest.get("captures", []) if c.get("run_id") != run_id
        ]
    else:
        existing = {r.get("id") for r in manifest.get("runs", [])}
        if run_id in existing:
            raise ValueError(f"duplicate run id in manifest: {run_id}")
    manifest.setdefault("runs", []).append(run)
    manifest.setdefault("captures", []).extend(captures)
    manifest["runs"].sort(key=lambda item: str(item.get("id", "")))
    manifest["captures"].sort(key=lambda item: str(item.get("id", "")))
    write_manifest(path, manifest)
    return manifest


def write_manifest(path: Path, manifest: Dict[str, Any]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    text = json.dumps(manifest, ensure_ascii=False, indent=2, sort_keys=True) + "\n"
    tmp = path.with_name(path.name + ".tmp")
    tmp.write_text(text, encoding="utf-8")
    os.replace(tmp, path)


def validate_manifest(manifest: Dict[str, Any], *, base_dir: Optional[Path] = None) -> List[str]:
    issues: List[str] = []
    if manifest.get("schema") != MANIFEST_SCHEMA:
        issues.append(f"schema is {manifest.get('schema')!r}, expected {MANIFEST_SCHEMA!r}")
    if not isinstance(manifest.get("tool"), dict):
        issues.append("missing tool object")
    runs = manifest.get("runs")
    captures = manifest.get("captures")
    if not isinstance(runs, list):
        issues.append("runs is not a list")
        runs = []
    if not isinstance(captures, list):
        issues.append("captures is not a list")
        captures = []
    run_ids = {r.get("id") for r in runs if isinstance(r, dict)}
    if len(run_ids) != len(runs):
        issues.append("run ids are missing or duplicated")
    capture_ids = set()
    for capture in captures:
        if not isinstance(capture, dict):
            issues.append("capture is not an object")
            continue
        cid = capture.get("id")
        if not cid:
            issues.append("capture has no id")
        elif cid in capture_ids:
            issues.append(f"duplicate capture id: {cid}")
        capture_ids.add(cid)
        if capture.get("run_id") not in run_ids:
            issues.append(f"capture {cid} references unknown run {capture.get('run_id')!r}")
        columns = capture.get("columns")
        rows = capture.get("rows")
        if not isinstance(columns, int) or columns <= 0:
            issues.append(f"capture {cid} has invalid columns")
        if not isinstance(rows, int) or rows <= 0:
            issues.append(f"capture {cid} has invalid rows")
        validation = capture.get("validation") or {}
        if validation.get("ok") is not True:
            issues.append(f"capture {cid} did not pass grid validation")
        if validation.get("max_row_width", columns) > columns:
            issues.append(f"capture {cid} has a row wider than the terminal")
        hashes = capture.get("hashes") or {}
        for key in ("frame", "cells", "text", "ansi"):
            value = hashes.get(key)
            if not isinstance(value, str) or len(value) != 64:
                issues.append(f"capture {cid} has invalid {key} hash")
        sanitization = capture.get("sanitization") or {}
        if sanitization.get("status") != "pass":
            issues.append(f"capture {cid} sanitization is not pass")
        files = capture.get("files") or {}
        if base_dir is not None:
            for key, value in files.items():
                if not value:
                    continue
                path = (base_dir / str(value)).resolve()
                if not path.is_file():
                    issues.append(f"capture {cid} missing {key} file: {value}")
    return issues


def flatten_capture_index(manifest: Dict[str, Any]) -> List[Dict[str, Any]]:
    return list(manifest.get("captures", []))
