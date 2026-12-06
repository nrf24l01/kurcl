#!/usr/bin/env python3
"""Build ONE fixture binary from a clean committed revision and record it.

Owned capture tooling. The build runs in a private `git archive` export of the
recorded HEAD, never in the live worktree: ignored/untracked source, `go.work`
and a dirty worktree cannot alter the compiled binary. It never edits product
code, never touches the network and never rebuilds halfway through a matrix.

Usage:
  python tests/visual/scripts/build_fixture_revision.py \
      --repo . --binary /tmp/opencode/kurcl-fixture-c4 --out /tmp/opencode/c4
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
import tempfile
from datetime import datetime, timezone
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(REPO / "scripts"))

from tui_capture import revision as revisionlib  # noqa: E402

BUILD_GO_ENV = {
    "GOWORK": "off",
    "GOFLAGS": "-mod=readonly",
    "GOENV": "off",
    "GO111MODULE": "on",
    "CGO_ENABLED": "0",
    "SOURCE_DATE_EPOCH": "0",
}


def utc_now() -> str:
    return (
        datetime.now(timezone.utc)
        .replace(microsecond=0)
        .isoformat()
        .replace("+00:00", "Z")
    )


def hermetic_build_env(base: dict[str, str] | None = None) -> dict[str, str]:
    """Keep approved cache/toolchain variables, replace source-affecting ones.

    GOCACHE, GOMODCACHE, GOROOT, GOTOOLCHAIN, GOPATH, GOTMPDIR and similar
    approved toolchain/cache variables are preserved from the caller. GOFLAGS
    is replaced, not extended, so an inherited `-overlay`, `-modfile` or
    `-mod=mod` cannot alter the compiled source. GOENV=off avoids a user go/env
    file doing the same.
    """
    env = dict(os.environ if base is None else base)
    env.update(BUILD_GO_ENV)
    return env


def read_go_version(go: str, cwd: Path, env: dict[str, str]) -> str:
    try:
        result = subprocess.run(
            [go, "version"],
            cwd=str(cwd),
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        return f"error: {type(exc).__name__}: {exc}"
    text = (result.stdout or result.stderr).strip()
    return text if result.returncode == 0 else f"error: {text or result.returncode}"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repo", default=str(REPO))
    parser.add_argument("--binary", required=True)
    parser.add_argument("--out", required=True)
    parser.add_argument("--tmp-root", default="/tmp/opencode")
    parser.add_argument("--go", default=os.environ.get("GO", "go"))
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args(argv)

    repo = Path(args.repo).expanduser().resolve()
    binary = Path(args.binary).expanduser().resolve()
    out = Path(args.out).expanduser().resolve()
    tmp_root = Path(args.tmp_root).expanduser().resolve()
    record = revisionlib.git_revision(repo)
    if not record["clean_source"]:
        print(
            json.dumps(
                {
                    "status": "refused",
                    "reason": "worktree has dirty or untracked source files; "
                    "build one binary from a clean committed revision",
                    "head": record["head"],
                    "tree": record["tree"],
                    "tracked_dirty_source": record["tracked_dirty_source"],
                    "untracked_source": record["untracked_source"],
                },
                ensure_ascii=False,
                sort_keys=True,
            )
        )
        return 1

    build_command = [
        args.go,
        "build",
        "-trimpath",
        "-buildvcs=false",
        "-o",
        str(binary),
        "./internal/tui/cmd/fixture",
    ]
    planned_isolation = {
        "method": "git-archive",
        "head": record["head"],
        "tree": record["tree"],
        "source_worktree_used": False,
        "archive_sha256": None,
    }
    plan = {
        "schema": "tui-capture/build-revision/v1",
        "repo": str(repo),
        "head": record["head"],
        "tree": record["tree"],
        "clean_source": True,
        "tracked_dirty_source": record["tracked_dirty_source"],
        "untracked_source": record["untracked_source"],
        "untracked_user": record["untracked_user"],
        "untracked_generated": record["untracked_generated"],
        "tracked_dirty_other": record["tracked_dirty_other"],
        "untracked_other": record["untracked_other"],
        "binary": str(binary),
        "build_command": build_command,
        "build_isolation": planned_isolation,
    }
    if args.dry_run:
        print(json.dumps({"status": "planned", **plan}, ensure_ascii=False, sort_keys=True))
        return 0

    out.mkdir(parents=True, exist_ok=True)
    binary.parent.mkdir(parents=True, exist_ok=True)
    tmp_root.mkdir(parents=True, exist_ok=True)
    revision_path = out / "revision.json"
    if revision_path.exists():
        revision_path.unlink()
    env = hermetic_build_env()
    isolation: dict[str, object] | None = None
    go_version = "not run"

    with tempfile.TemporaryDirectory(
        prefix="kurcl-fixture-build-", dir=str(tmp_root)
    ) as tmp:
        export = Path(tmp) / "src"
        export.mkdir()
        try:
            archive = revisionlib.export_git_archive(repo, record["head"], export)
        except revisionlib.RevisionError as exc:
            print(
                json.dumps(
                    {
                        "status": "failed",
                        **plan,
                        "error": f"RevisionError: {exc}",
                        "build_isolation": planned_isolation,
                    },
                    ensure_ascii=False,
                    sort_keys=True,
                )
            )
            return 1
        isolation = {
            **archive,
            "source_worktree_used": False,
            "build_cwd": "private git-archive export",
            "version_cwd": "private git-archive export",
            "go_env": dict(BUILD_GO_ENV),
            "cleanup": "private TemporaryDirectory removed",
        }
        try:
            result = subprocess.run(
                build_command,
                cwd=str(export),
                env=env,
                capture_output=True,
                text=True,
                timeout=600,
            )
        except (OSError, subprocess.TimeoutExpired) as exc:
            print(
                json.dumps(
                    {
                        "status": "failed",
                        **plan,
                        "error": f"{type(exc).__name__}: {exc}",
                        "build_isolation": isolation,
                    },
                    ensure_ascii=False,
                    sort_keys=True,
                )
            )
            return 1
        if result.returncode != 0:
            print(
                json.dumps(
                    {
                        "status": "failed",
                        **plan,
                        "returncode": result.returncode,
                        "stderr_tail": (result.stderr or result.stdout)[-2000:],
                        "build_isolation": isolation,
                    },
                    ensure_ascii=False,
                    sort_keys=True,
                )
            )
            return 1
        go_version = read_go_version(args.go, export, env)

    assert isolation is not None
    record_out = {
        "schema": "tui-capture/build-revision/v1",
        "status": "pass",
        "built_at": utc_now(),
        "head": record["head"],
        "tree": record["tree"],
        "clean_source": record["clean_source"],
        "tracked_dirty_source": record["tracked_dirty_source"],
        "untracked_source": record["untracked_source"],
        "tracked_dirty_other": record["tracked_dirty_other"],
        "untracked_user": record["untracked_user"],
        "untracked_generated": record["untracked_generated"],
        "untracked_other": record["untracked_other"],
        "binary": {
            "path": str(binary),
            "sha256": revisionlib.sha256_file(binary),
        },
        "build_command": build_command,
        "build_isolation": isolation,
        "go_version": go_version,
        "source_date_epoch": env.get("SOURCE_DATE_EPOCH"),
    }
    revision_path.write_text(
        json.dumps(record_out, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )
    print(
        json.dumps(
            {
                "status": "pass",
                "revision": str(revision_path),
                "head": record["head"],
                "tree": record["tree"],
                "binary_sha256": record_out["binary"]["sha256"],
                "build_isolation": isolation["method"],
            },
            sort_keys=True,
        )
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())