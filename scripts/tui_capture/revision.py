"""Code-revision and build provenance for capture manifests.

The capture matrix must be attributable to one binary built from a clean
committed revision.  This module deliberately separates three things that the
old provenance record conflated:

* tracked source files that are dirty (a build would not be HEAD-exact);
* untracked source files (also not HEAD-exact);
* user-owned untracked material such as ``TUI_SPEC.md``, review reports and the
  local ``fixture`` binary, which are allowed to sit in the worktree but are
  never part of the build.

No network, no product code and no daemon access is involved.
"""

from __future__ import annotations

import hashlib
import io
import re
import shutil
import subprocess
import tarfile
from pathlib import Path, PurePosixPath
from typing import Any, Dict, List, Optional, Sequence

SOURCE_PREFIXES = (
    "api/",
    "cmd/",
    "configs/",
    "deployments/",
    "internal/",
    "migrations/",
    "pkg/",
    "scripts/",
    "tests/",
)
SOURCE_FILES = ("go.mod", "go.sum", "Makefile", "TASK.md")

# Untracked files owned by the human/architect, not by the implementation.
USER_UNTRACKED_PATTERNS = (
    "TUI_SPEC.md",
    "fixture",
    "docs/reports/",
    "docs/redesign/reviews/",
    "docs/redesign/progress.md",
)


class RevisionError(RuntimeError):
    """A committed-tree export or safe extraction failed."""


def _git(repo_root: Path, *args: str) -> Optional[str]:
    try:
        result = subprocess.run(
            ["git", *args],
            cwd=str(repo_root),
            check=True,
            capture_output=True,
            text=True,
            timeout=10,
        )
        # Preserve the leading status column of `git status --porcelain`.
        return result.stdout.rstrip()
    except (subprocess.SubprocessError, OSError):
        return None


def _is_source_path(path: str) -> bool:
    return path in SOURCE_FILES or any(path.startswith(prefix) for prefix in SOURCE_PREFIXES)


def _is_generated(path: str) -> bool:
    return "__pycache__/" in path or path.endswith((".pyc", ".pyo"))


def _is_user_untracked(path: str) -> bool:
    return any(
        path == pattern.rstrip("/") or path.startswith(pattern)
        for pattern in USER_UNTRACKED_PATTERNS
    )


def _validate_archive_member(member: tarfile.TarInfo) -> None:
    name = member.name
    if not name or "\x00" in name:
        raise RevisionError("archive contains an empty or NUL member name")
    path = PurePosixPath(name)
    if path.is_absolute() or name.startswith("/"):
        raise RevisionError(f"archive member is absolute: {name!r}")
    if any(part == ".." for part in path.parts):
        raise RevisionError(f"archive member escapes the destination: {name!r}")
    if member.issym() or member.islnk():
        raise RevisionError(f"archive member is a link: {name!r}")
    if not (member.isfile() or member.isdir()):
        raise RevisionError(f"archive member is not a regular file/directory: {name!r}")


def safe_extract_tar(archive_bytes: bytes, destination: Path) -> int:
    """Extract a trusted git-archive tar without allowing path escapes."""
    destination.mkdir(parents=True, exist_ok=True)
    try:
        archive = tarfile.open(fileobj=io.BytesIO(archive_bytes), mode="r:")
    except tarfile.TarError as exc:
        raise RevisionError(f"invalid tar archive: {exc}") from exc
    with archive:
        members = archive.getmembers()
        for member in members:
            _validate_archive_member(member)
        try:
            archive.extractall(path=str(destination), members=members, filter="data")
        except TypeError:  # pragma: no cover - older Python without extraction filters
            archive.extractall(path=str(destination), members=members)
    for path in destination.rglob("*"):
        if path.is_symlink():
            raise RevisionError(f"extracted a symlink: {path}")
    return len(members)


def export_git_archive(repo_root: Path, head: str, destination: Path) -> Dict[str, Any]:
    """Export exactly one committed HEAD via `git archive`, never the worktree."""
    if not re.fullmatch(r"[0-9a-f]{40}|[0-9a-f]{64}", head or ""):
        raise RevisionError("head must be an exact full commit hash")
    resolved = _git(repo_root, "rev-parse", "--verify", f"{head}^{{commit}}")
    if resolved != head:
        raise RevisionError(
            f"head {head!r} does not resolve to the same committed revision "
            f"({resolved!r})"
        )
    tree = _git(repo_root, "rev-parse", f"{head}^{{tree}}")
    if not tree:
        raise RevisionError(f"cannot read tree for commit {head}")
    try:
        result = subprocess.run(
            ["git", "archive", "--format=tar", head],
            cwd=str(repo_root),
            capture_output=True,
            timeout=120,
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise RevisionError(f"git archive failed: {type(exc).__name__}: {exc}") from exc
    if result.returncode != 0:
        raise RevisionError(
            "git archive failed: "
            + (result.stderr or result.stdout).decode("utf-8", "replace")[-1000:]
        )
    members = safe_extract_tar(result.stdout, destination)
    return {
        "method": "git-archive",
        "head": head,
        "tree": tree,
        "archive_sha256": hashlib.sha256(result.stdout).hexdigest(),
        "archive_bytes": len(result.stdout),
        "members": members,
    }


def _parse_status(status: str) -> List[Dict[str, str]]:
    entries: List[Dict[str, str]] = []
    for line in status.splitlines():
        if len(line) < 4:
            continue
        code = line[:2]
        path = line[3:]
        if " -> " in path:
            path = path.split(" -> ", 1)[1]
        entries.append({"code": code, "path": path})
    return entries


def git_revision(repo_root: Path) -> Dict[str, Any]:
    """Return HEAD, tracked tree hash and a worktree classification."""
    head = _git(repo_root, "rev-parse", "HEAD")
    tree = _git(repo_root, "rev-parse", "HEAD^{tree}")
    status = _git(repo_root, "status", "--porcelain", "--untracked-files=all") or ""
    entries = _parse_status(status)

    tracked_dirty_source = [
        item["path"]
        for item in entries
        if not item["code"].startswith("??")
        and not _is_generated(item["path"])
        and _is_source_path(item["path"])
    ]
    tracked_dirty_other = [
        item["path"]
        for item in entries
        if not item["code"].startswith("??")
        and not _is_generated(item["path"])
        and not _is_source_path(item["path"])
    ]
    untracked_source = [
        item["path"]
        for item in entries
        if item["code"].startswith("??")
        and not _is_generated(item["path"])
        and _is_source_path(item["path"])
    ]
    untracked_user = [
        item["path"]
        for item in entries
        if item["code"].startswith("??")
        and not _is_generated(item["path"])
        and _is_user_untracked(item["path"])
    ]
    untracked_generated = [
        item["path"]
        for item in entries
        if item["code"].startswith("??") and _is_generated(item["path"])
    ]
    untracked_other = [
        item["path"]
        for item in entries
        if item["code"].startswith("??")
        and not _is_generated(item["path"])
        and not _is_source_path(item["path"])
        and not _is_user_untracked(item["path"])
    ]
    clean_source = not tracked_dirty_source and not untracked_source
    return {
        "head": head,
        "tree": tree,
        "clean_source": clean_source,
        "tracked_dirty_source": tracked_dirty_source,
        "untracked_source": untracked_source,
        "tracked_dirty_other": tracked_dirty_other,
        "untracked_user": untracked_user,
        "untracked_generated": untracked_generated,
        "untracked_other": untracked_other,
        "status_entries": entries,
    }


def binary_path(command: Sequence[str]) -> Optional[Path]:
    if not command:
        return None
    candidate = Path(command[0]).expanduser()
    if candidate.is_file():
        return candidate
    found = shutil.which(command[0])
    return Path(found) if found else None


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def record_binary(command: Sequence[str]) -> Dict[str, Any]:
    path = binary_path(command)
    if path is None:
        return {"path": command[0] if command else None, "sha256": None}
    try:
        digest = sha256_file(path)
    except OSError:
        digest = None
    return {"path": str(path), "sha256": digest}


def build_revision_record(
    repo_root: Path, command: Sequence[str]
) -> Dict[str, Any]:
    code_revision = git_revision(repo_root)
    # Keep the per-run manifest compact: the classified lists are enough; the
    # raw status entries would be repeated in every capture record.
    code_revision.pop("status_entries", None)
    return {
        "code_revision": code_revision,
        "binary": record_binary(command),
    }
