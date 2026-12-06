from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

from tui_capture import revision


def git(repo: Path, *args: str) -> str:
    return subprocess.run(
        ["git", *args],
        cwd=str(repo),
        check=True,
        capture_output=True,
        text=True,
    ).stdout.strip()


def init_repo(tmp_path: Path) -> Path:
    repo = tmp_path / "repo"
    repo.mkdir()
    git(repo, "init", "-q")
    git(repo, "config", "user.email", "capture@example.invalid")
    git(repo, "config", "user.name", "Capture Test")
    (repo / "internal").mkdir()
    (repo / "internal" / "app.go").write_text("package app\n", encoding="utf-8")
    (repo / "go.mod").write_text("module example.invalid/app\n", encoding="utf-8")
    (repo / "README.md").write_text("readme\n", encoding="utf-8")
    git(repo, "add", "internal/app.go", "go.mod", "README.md")
    git(repo, "commit", "-q", "-m", "initial")
    return repo


def test_clean_committed_tree_is_source_clean(tmp_path: Path) -> None:
    repo = init_repo(tmp_path)
    record = revision.git_revision(repo)
    assert record["clean_source"] is True
    assert record["head"] == git(repo, "rev-parse", "HEAD")
    assert record["tree"] == git(repo, "rev-parse", "HEAD^{tree}")
    assert record["tracked_dirty_source"] == []
    assert record["untracked_source"] == []


def test_worktree_classifies_dirty_source_and_user_untracked(tmp_path: Path) -> None:
    repo = init_repo(tmp_path)
    (repo / "internal" / "app.go").write_text("package app\n// dirty\n", encoding="utf-8")
    (repo / "internal" / "new_test.go").write_text("package app\n", encoding="utf-8")
    (repo / "TUI_SPEC.md").write_text("user spec\n", encoding="utf-8")
    (repo / "docs" / "reports").mkdir(parents=True)
    (repo / "docs" / "reports" / "note.md").write_text("report\n", encoding="utf-8")
    (repo / "docs" / "notes.md").write_text("other\n", encoding="utf-8")
    (repo / "README.md").write_text("dirty docs\n", encoding="utf-8")

    record = revision.git_revision(repo)
    assert record["clean_source"] is False
    assert "internal/app.go" in record["tracked_dirty_source"]
    assert "README.md" in record["tracked_dirty_other"]
    assert "internal/new_test.go" in record["untracked_source"]
    assert "TUI_SPEC.md" in record["untracked_user"]
    assert "docs/reports/note.md" in record["untracked_user"]
    assert "docs/notes.md" in record["untracked_other"]


def test_generated_pycache_does_not_become_source_dirt(tmp_path: Path) -> None:
    repo = init_repo(tmp_path)
    cache = repo / "scripts" / "__pycache__"
    cache.mkdir(parents=True)
    (cache / "tool.cpython-314.pyc").write_bytes(b"bytecode")
    record = revision.git_revision(repo)
    assert record["clean_source"] is True
    assert record["untracked_source"] == []
    assert "scripts/__pycache__/tool.cpython-314.pyc" in record["untracked_generated"]


def test_record_binary_hashes_a_file(tmp_path: Path) -> None:
    binary = tmp_path / "fixture"
    binary.write_bytes(b"not a real binary")
    record = revision.record_binary([str(binary)])
    assert record["path"] == str(binary)
    assert record["sha256"] == revision.sha256_file(binary)
    assert len(record["sha256"]) == 64


def test_build_script_refuses_dirty_source(tmp_path: Path) -> None:
    repo = init_repo(tmp_path)
    (repo / "internal" / "app.go").write_text("package app\n// dirty\n", encoding="utf-8")
    script = Path(__file__).resolve().parent / "scripts" / "build_fixture_revision.py"
    result = subprocess.run(
        [
            sys.executable,
            str(script),
            "--repo",
            str(repo),
            "--binary",
            str(tmp_path / "fixture"),
            "--out",
            str(tmp_path / "out"),
            "--dry-run",
        ],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 1
    payload = json.loads(result.stdout)
    assert payload["status"] == "refused"
    assert "internal/app.go" in payload["tracked_dirty_source"]


def test_build_script_dry_run_allows_user_untracked(tmp_path: Path) -> None:
    repo = init_repo(tmp_path)
    (repo / "TUI_SPEC.md").write_text("user spec\n", encoding="utf-8")
    (repo / "docs" / "reports").mkdir(parents=True)
    (repo / "docs" / "reports" / "note.md").write_text("report\n", encoding="utf-8")
    script = Path(__file__).resolve().parent / "scripts" / "build_fixture_revision.py"
    result = subprocess.run(
        [
            sys.executable,
            str(script),
            "--repo",
            str(repo),
            "--binary",
            str(tmp_path / "fixture"),
            "--out",
            str(tmp_path / "out"),
            "--dry-run",
        ],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 0, result.stdout + result.stderr
    payload = json.loads(result.stdout)
    assert payload["status"] == "planned"
    assert payload["clean_source"] is True
    assert "TUI_SPEC.md" in payload["untracked_user"]
    assert "docs/reports/note.md" in payload["untracked_user"]


def test_build_revision_record_omits_raw_status_entries(tmp_path: Path) -> None:
    repo = init_repo(tmp_path)
    binary = tmp_path / "fixture"
    binary.write_bytes(b"binary")
    record = revision.build_revision_record(repo, [str(binary)])
    assert "status_entries" not in record["code_revision"]
    assert record["code_revision"]["head"] == git(repo, "rev-parse", "HEAD")
    assert record["binary"]["sha256"] == revision.sha256_file(binary)


def test_revision_cli_reports_tree_and_binary(tmp_path: Path, tool_path: Path) -> None:
    repo = init_repo(tmp_path)
    binary = tmp_path / "fixture"
    binary.write_bytes(b"binary")
    result = subprocess.run(
        [
            sys.executable,
            str(tool_path),
            "revision",
            "--repo",
            str(repo),
            "--binary",
            str(binary),
        ],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 0, result.stdout + result.stderr
    payload = json.loads(result.stdout)
    assert payload["tree"] == git(repo, "rev-parse", "HEAD^{tree}")
    assert payload["clean_source"] is True
    assert payload["binary"]["sha256"] == revision.sha256_file(binary)
