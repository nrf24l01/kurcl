from __future__ import annotations

import os
import sys
from pathlib import Path

import pytest

from tui_capture.pty_session import PtySession

CHILD = Path(__file__).resolve().parent / "fixtures" / "pty_term_child.py"


def env() -> dict[str, str]:
    return {
        "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
        "HOME": os.environ.get("HOME", "/tmp"),
        "LANG": "C.UTF-8",
        "LC_ALL": "C.UTF-8",
        "TERM": "xterm-256color",
    }


def session(mode: str, *, columns: int = 40, rows: int = 12) -> PtySession:
    return PtySession(
        [sys.executable, str(CHILD), "--mode", mode],
        env=env(),
        cwd=str(CHILD.parent),
        columns=columns,
        rows=rows,
    )


def test_child_quit_restores_termios() -> None:
    pty = session("restore")
    pty.start()
    try:
        grid = pty.wait_stable(timeout_ms=10000)
        assert "READY" in grid.plain_text()
        pty.send_key("q")
        exit_record = pty.wait_exit(timeout_ms=10000)
    finally:
        if pty.process is not None and pty.process.poll() is None:
            pty.close(graceful_key=None)
    assert exit_record.code == 0
    assert exit_record.signal is None
    assert exit_record.timed_out is False
    assert exit_record.termios_restored is True
    assert "DONE" in pty.raw_bytes().decode("utf-8", errors="replace")


def test_resize_is_delivered_to_child() -> None:
    pty = session("size", columns=40, rows=12)
    pty.start()
    try:
        grid = pty.wait_stable(timeout_ms=10000)
        assert "SIZE 40x12" in grid.plain_text()
        seq = pty.resize(80, 24)
        grid = pty.wait_stable(timeout_ms=10000, since_seq=seq)
        assert "SIZE 80x24" in grid.plain_text()
        assert (grid.columns, grid.rows) == (80, 24)
        pty.send_key("q")
        exit_record = pty.wait_exit(timeout_ms=10000)
    finally:
        if pty.process is not None and pty.process.poll() is None:
            pty.close(graceful_key=None)
    assert exit_record.code == 0
    assert exit_record.termios_restored is True


def test_alternate_screen_is_tracked() -> None:
    pty = session("alt")
    pty.start()
    try:
        grid = pty.wait_stable(timeout_ms=10000)
        assert "ALT" in grid.plain_text()
        assert pty.emulator.screen.alt_screen_active
        pty.send_key("q")
        exit_record = pty.wait_exit(timeout_ms=10000)
    finally:
        if pty.process is not None and pty.process.poll() is None:
            pty.close(graceful_key=None)
    assert exit_record.code == 0
    assert exit_record.alt_enter_seen
    assert exit_record.alt_exit_seen
    assert exit_record.alt_screen_seen
    assert exit_record.termios_restored is True


def test_unknown_key_is_rejected() -> None:
    pty = session("restore")
    pty.start()
    try:
        pty.wait_stable(timeout_ms=10000)
        with pytest.raises(ValueError):
            pty.send_key("not-a-key")
        pty.send_key("q")
        pty.wait_exit(timeout_ms=10000)
    finally:
        if pty.process is not None and pty.process.poll() is None:
            pty.close(graceful_key=None)
