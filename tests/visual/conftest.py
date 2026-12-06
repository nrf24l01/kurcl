from __future__ import annotations

import os
import subprocess
import sys
from pathlib import Path

import pytest

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPTS_DIR = REPO_ROOT / "scripts"
TOOL = SCRIPTS_DIR / "tui-capture"
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))


@pytest.fixture(scope="session")
def repo_root() -> Path:
    return REPO_ROOT


@pytest.fixture(scope="session")
def tool_path() -> Path:
    return TOOL


@pytest.fixture(scope="session")
def selftest_binary(tmp_path_factory: pytest.TempPathFactory) -> Path:
    """Build the real Bubble Tea v2 selftest fixture once per test session."""
    go = os.environ.get("GO", "go")
    build_root = Path("/tmp/opencode/tui-capture-tests")
    build_root.mkdir(parents=True, exist_ok=True)
    cache = build_root / "gocache"
    tmp = build_root / "gotmp"
    cache.mkdir(exist_ok=True)
    tmp.mkdir(exist_ok=True)
    binary = build_root / "bubbletea_selftest"
    env = dict(os.environ)
    env.update(
        {
            "GOCACHE": str(cache),
            "GOTMPDIR": str(tmp),
            "GOFLAGS": "-mod=readonly",
        }
    )
    result = subprocess.run(
        [
            go,
            "build",
            "-trimpath",
            "-o",
            str(binary),
            "./tests/visual/fixtures/bubbletea_selftest",
        ],
        cwd=str(REPO_ROOT),
        env=env,
        capture_output=True,
        text=True,
    )
    if result.returncode != 0:
        pytest.fail(
            "failed to build Bubble Tea selftest fixture:\n"
            + result.stdout
            + result.stderr
        )
    return binary


@pytest.fixture
def capture_cmd(tool_path: Path, selftest_binary: Path):
    """Return a helper that builds a capture CLI invocation."""

    def build(
        out: Path,
        label: str,
        *,
        width: int = 80,
        height: int = 24,
        theme: str = "dark",
        screen: str = "overview",
        fixture_id: str = "F01",
        script: Path | None = None,
        extra: list[str] | None = None,
        argv: list[str] | None = None,
    ) -> list[str]:
        cmd = [
            sys.executable,
            str(tool_path),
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
            fixture_id,
            "--screen",
            screen,
            "--deterministic",
            "--require-text",
            "TEST FIXTURE",
            "--env-mode",
            "minimal",
        ]
        if script is not None:
            cmd.extend(["--script", str(script)])
        if extra:
            cmd.extend(extra)
        cmd.append("--")
        cmd.extend(argv or [str(selftest_binary)])
        return cmd

    return build
