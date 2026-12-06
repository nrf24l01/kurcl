from __future__ import annotations

import io
import json
import os
import re
import shutil
import subprocess
import sys
import tarfile
import textwrap
from pathlib import Path

import pytest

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


def init_buildable_repo(tmp_path: Path) -> Path:
    repo = tmp_path / "build-repo"
    repo.mkdir()
    git(repo, "init", "-q")
    git(repo, "config", "user.email", "capture@example.invalid")
    git(repo, "config", "user.name", "Capture Test")
    (repo / "go.mod").write_text(
        "module example.invalid/fixture\n\ngo 1.21\n", encoding="utf-8"
    )
    fixture = repo / "internal" / "tui" / "cmd" / "fixture"
    fixture.mkdir(parents=True)
    (fixture / "main.go").write_text(
        'package main\n\nimport "fmt"\n\nfunc main() { fmt.Println("archive-built") }\n',
        encoding="utf-8",
    )
    (repo / ".gitignore").write_text("ignored.go\n", encoding="utf-8")
    git(repo, "add", "go.mod", ".gitignore", "internal/tui/cmd/fixture/main.go")
    git(repo, "commit", "-q", "-m", "initial")
    return repo


def make_tar(entries) -> bytes:
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode="w") as archive:
        for entry in entries:
            if isinstance(entry, tuple):
                name, data = entry
                info = tarfile.TarInfo(name)
                info.size = len(data)
                archive.addfile(info, io.BytesIO(data))
            else:
                archive.addfile(entry)
    return buffer.getvalue()


def write_fake_go(path: Path) -> None:
    path.write_text(
        textwrap.dedent(
            """\
            #!/bin/sh
            {
              echo "CALL cwd=$PWD args=$*"
              echo "ENV GOFLAGS=${GOFLAGS-} GOWORK=${GOWORK-} GOENV=${GOENV-} CGO_ENABLED=${CGO_ENABLED-} SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH-} GO111MODULE=${GO111MODULE-} GOCACHE=${GOCACHE-} GOROOT=${GOROOT-}"
              echo "FILES"
              find . -type f | sort
            } >> "${PROBE_LOG:?}"
            if [ "$1" = "build" ]; then
              if [ "${PROBE_FAIL_BUILD:-0}" = "1" ]; then exit 7; fi
              shift
              out=""
              while [ $# -gt 0 ]; do
                case "$1" in
                  -o) out="$2"; shift 2 ;;
                  *) shift ;;
                esac
              done
              [ -n "$out" ] || exit 9
              printf "fake binary" > "$out"
              exit 0
            fi
            if [ "$1" = "version" ]; then
              echo "go version fake-go"
              exit 0
            fi
            exit 8
            """
        ),
        encoding="utf-8",
    )
    path.chmod(0o755)


def test_export_git_archive_contains_committed_only(tmp_path: Path) -> None:
    repo = init_buildable_repo(tmp_path)
    (repo / "internal" / "tui" / "cmd" / "fixture" / "ignored.go").write_text(
        "package main\n\nfunc main() {}\n", encoding="utf-8"
    )
    (repo / "internal" / "untracked.go").write_text("package internal\n", encoding="utf-8")
    (repo / "go.work").write_text("go 1.21\n\nuse ./missing\n", encoding="utf-8")
    head = git(repo, "rev-parse", "HEAD")
    destination = tmp_path / "export"
    destination.mkdir()

    meta = revision.export_git_archive(repo, head, destination)

    assert meta["method"] == "git-archive"
    assert meta["head"] == head
    assert meta["tree"] == git(repo, "rev-parse", "HEAD^{tree}")
    assert len(meta["archive_sha256"]) == 64
    assert meta["members"] > 0
    assert (destination / "go.mod").is_file()
    assert (destination / "internal" / "tui" / "cmd" / "fixture" / "main.go").is_file()
    assert not (destination / "internal" / "tui" / "cmd" / "fixture" / "ignored.go").exists()
    assert not (destination / "internal" / "untracked.go").exists()
    assert not (destination / "go.work").exists()


def test_safe_extract_rejects_traversal_absolute_and_symlink(tmp_path: Path) -> None:
    destination = tmp_path / "safe"
    with pytest.raises(revision.RevisionError):
        revision.safe_extract_tar(make_tar([("../escape.txt", b"evil")]), destination)
    with pytest.raises(revision.RevisionError):
        revision.safe_extract_tar(make_tar([("/tmp/escape.txt", b"evil")]), destination)
    link = tarfile.TarInfo("link")
    link.type = tarfile.SYMTYPE
    link.linkname = "/etc/passwd"
    with pytest.raises(revision.RevisionError):
        revision.safe_extract_tar(make_tar([link]), destination)
    assert not (tmp_path / "escape.txt").exists()


def test_build_script_uses_git_archive_cwd_and_hermetic_env(tmp_path: Path) -> None:
    repo = init_buildable_repo(tmp_path)
    fixture = repo / "internal" / "tui" / "cmd" / "fixture"
    (fixture / "ignored.go").write_text("package main\n\nfunc main() {}\n", encoding="utf-8")
    (repo / "go.work").write_text("go 1.21\n\nuse ./missing\n", encoding="utf-8")
    (repo / "TUI_SPEC.md").write_text("user owned\n", encoding="utf-8")
    fake_go = tmp_path / "fake-go"
    write_fake_go(fake_go)
    probe = tmp_path / "probe.log"
    binary = tmp_path / "bin" / "fixture"
    out = tmp_path / "out"
    tmp_root = tmp_path / "tmp-root"
    gocache = tmp_path / "approved-gocache"
    goroot = tmp_path / "approved-goroot"
    env = dict(
        os.environ,
        PROBE_LOG=str(probe),
        GOFLAGS="-overlay=/bad -modfile=/bad -mod=mod",
        GOWORK="/bad/go.work",
        GOENV="/bad/go/env",
        GOCACHE=str(gocache),
        GOROOT=str(goroot),
    )
    script = Path(__file__).resolve().parent / "scripts" / "build_fixture_revision.py"
    result = subprocess.run(
        [
            sys.executable,
            str(script),
            "--repo",
            str(repo),
            "--binary",
            str(binary),
            "--out",
            str(out),
            "--tmp-root",
            str(tmp_root),
            "--go",
            str(fake_go),
        ],
        env=env,
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 0, result.stdout + result.stderr
    payload = json.loads(result.stdout)
    assert payload["status"] == "pass"
    revision_record = json.loads((out / "revision.json").read_text())
    isolation = revision_record["build_isolation"]
    assert isolation["method"] == "git-archive"
    assert isolation["head"] == git(repo, "rev-parse", "HEAD")
    assert isolation["tree"] == git(repo, "rev-parse", "HEAD^{tree}")
    assert isolation["source_worktree_used"] is False
    assert len(isolation["archive_sha256"]) == 64
    assert isolation["members"] > 0
    assert revision_record["binary"]["path"] == str(binary.resolve())
    assert revision_record["binary"]["sha256"] == revision.sha256_file(binary)

    text = probe.read_text()
    calls = [line for line in text.splitlines() if line.startswith("CALL ")]
    assert len(calls) == 2
    for line in calls:
        cwd = Path(re.search(r"cwd=(\S+)", line).group(1)).resolve()
        assert cwd != repo.resolve()
        assert tmp_root.resolve() in cwd.parents
    envs = [line for line in text.splitlines() if line.startswith("ENV ")]
    assert len(envs) == 2
    for line in envs:
        assert "GOFLAGS=-mod=readonly" in line
        assert "GOWORK=off" in line
        assert "GOENV=off" in line
        assert "CGO_ENABLED=0" in line
        assert "SOURCE_DATE_EPOCH=0" in line
        assert "GO111MODULE=on" in line
        assert f"GOCACHE={gocache}" in line
        assert f"GOROOT={goroot}" in line
    assert "./go.mod" in text
    assert "./internal/tui/cmd/fixture/main.go" in text
    assert "ignored.go" not in text
    assert "go.work" not in text
    assert "TUI_SPEC.md" not in text
    assert list(tmp_root.glob("kurcl-fixture-build-*")) == []


def test_build_script_failure_cleans_private_export(tmp_path: Path) -> None:
    repo = init_buildable_repo(tmp_path)
    fake_go = tmp_path / "fake-go"
    write_fake_go(fake_go)
    probe = tmp_path / "probe.log"
    tmp_root = tmp_path / "tmp-root"
    env = dict(os.environ, PROBE_LOG=str(probe), PROBE_FAIL_BUILD="1")
    script = Path(__file__).resolve().parent / "scripts" / "build_fixture_revision.py"
    result = subprocess.run(
        [
            sys.executable,
            str(script),
            "--repo",
            str(repo),
            "--binary",
            str(tmp_path / "bin" / "fixture"),
            "--out",
            str(tmp_path / "out"),
            "--tmp-root",
            str(tmp_root),
            "--go",
            str(fake_go),
        ],
        env=env,
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert result.returncode == 1
    payload = json.loads(result.stdout)
    assert payload["status"] == "failed"
    assert payload["build_isolation"]["method"] == "git-archive"
    assert list(tmp_root.glob("kurcl-fixture-build-*")) == []


def test_build_script_refuses_untracked_source(tmp_path: Path) -> None:
    repo = init_buildable_repo(tmp_path)
    (repo / "internal" / "tui" / "cmd" / "fixture" / "untracked.go").write_text(
        "package main\n\nfunc main() {}\n", encoding="utf-8"
    )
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
    assert "internal/tui/cmd/fixture/untracked.go" in payload["untracked_source"]


def test_real_git_archive_build_smoke(tmp_path: Path) -> None:
    go = shutil.which("go")
    if not go:
        pytest.skip("go toolchain not available")
    repo = init_buildable_repo(tmp_path)
    script = Path(__file__).resolve().parent / "scripts" / "build_fixture_revision.py"
    out = tmp_path / "out"
    binary = tmp_path / "bin" / "fixture"
    tmp_root = tmp_path / "tmp-root"
    result = subprocess.run(
        [
            sys.executable,
            str(script),
            "--repo",
            str(repo),
            "--binary",
            str(binary),
            "--out",
            str(out),
            "--tmp-root",
            str(tmp_root),
            "--go",
            go,
        ],
        capture_output=True,
        text=True,
        timeout=300,
    )
    assert result.returncode == 0, result.stdout + result.stderr
    payload = json.loads(result.stdout)
    assert payload["status"] == "pass"
    revision_record = json.loads((out / "revision.json").read_text())
    assert revision_record["build_isolation"]["method"] == "git-archive"
    assert revision_record["build_isolation"]["source_worktree_used"] is False
    assert revision_record["binary"]["sha256"] == revision.sha256_file(binary)
    assert list(tmp_root.glob("kurcl-fixture-build-*")) == []
    run = subprocess.run([str(binary)], capture_output=True, text=True, timeout=30)
    assert run.returncode == 0
    assert run.stdout.strip() == "archive-built"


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
