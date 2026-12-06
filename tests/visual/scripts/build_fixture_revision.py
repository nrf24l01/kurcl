#!/usr/bin/env python3
"""Build ONE fixture binary from a clean committed revision and record it.

Owned capture tooling. It never edits product code, never touches the network
and never rebuilds halfway through a matrix.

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
from datetime import datetime, timezone
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(REPO / "scripts"))

from tui_capture import revision as revisionlib  # noqa: E402


def utc_now() -> str:
    return (
        datetime.now(timezone.utc)
        .replace(microsecond=0)
        .isoformat()
        .replace("+00:00", "Z")
    )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repo", default=str(REPO))
    parser.add_argument("--binary", required=True)
    parser.add_argument("--out", required=True)
    parser.add_argument("--go", default=os.environ.get("GO", "go"))
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args(argv)

    repo = Path(args.repo).expanduser().resolve()
    binary = Path(args.binary).expanduser()
    out = Path(args.out).expanduser()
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
        "-o",
        str(binary),
        "./internal/tui/cmd/fixture",
    ]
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
    }
    if args.dry_run:
        print(json.dumps({"status": "planned", **plan}, ensure_ascii=False, sort_keys=True))
        return 0

    out.mkdir(parents=True, exist_ok=True)
    binary.parent.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ)
    env.setdefault("GOFLAGS", "-mod=readonly")
    env.setdefault("CGO_ENABLED", "0")
    env.setdefault("SOURCE_DATE_EPOCH", "0")
    try:
        result = subprocess.run(
            build_command,
            cwd=str(repo),
            env=env,
            capture_output=True,
            text=True,
            timeout=600,
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        print(
            json.dumps(
                {"status": "failed", "error": f"{type(exc).__name__}: {exc}"},
                sort_keys=True,
            )
        )
        return 1
    if result.returncode != 0:
        print(
            json.dumps(
                {
                    "status": "failed",
                    "returncode": result.returncode,
                    "stderr_tail": (result.stderr or result.stdout)[-2000:],
                    **plan,
                },
                ensure_ascii=False,
                sort_keys=True,
            )
        )
        return 1

    version = subprocess.run(
        [args.go, "version"],
        cwd=str(repo),
        capture_output=True,
        text=True,
    ).stdout.strip()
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
        "go_version": version,
        "source_date_epoch": env.get("SOURCE_DATE_EPOCH"),
    }
    revision_path = out / "revision.json"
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
            },
            sort_keys=True,
        )
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())