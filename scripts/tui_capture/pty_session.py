"""Real Linux PTY driver for a Bubble Tea child process.

No shell is involved.  The child gets a real pty slave as stdin/stdout/stderr
and becomes a session leader with that pty as its controlling terminal, so
Bubble Tea sees a genuine terminal.  Output is fed to the pyte emulator and the
raw bytes are retained as the ANSI transcript.
"""

from __future__ import annotations

import errno
import fcntl
import os
import signal
import struct
import subprocess
import termios
import threading
import time
from dataclasses import dataclass, field
from typing import Dict, Iterable, List, Optional, Sequence

from .script import FIXTURE_ADVANCE_IDS
from .terminal import CaptureEmulator, CellGrid

KEY_BYTES: Dict[str, bytes] = {
    "enter": b"\r",
    "return": b"\r",
    "tab": b"\t",
    "shift+tab": b"\x1b[Z",
    "backtab": b"\x1b[Z",
    "esc": b"\x1b",
    "escape": b"\x1b",
    "space": b" ",
    "backspace": b"\x7f",
    "delete": b"\x1b[3~",
    "insert": b"\x1b[2~",
    "home": b"\x1b[H",
    "end": b"\x1b[F",
    "pgup": b"\x1b[5~",
    "pageup": b"\x1b[5~",
    "pgdown": b"\x1b[6~",
    "pagedown": b"\x1b[6~",
    "up": b"\x1b[A",
    "down": b"\x1b[B",
    "right": b"\x1b[C",
    "left": b"\x1b[D",
    "ctrl+a": b"\x01",
    "ctrl+b": b"\x02",
    "ctrl+c": b"\x03",
    "ctrl+d": b"\x04",
    "ctrl+e": b"\x05",
    "ctrl+f": b"\x06",
    "ctrl+g": b"\x07",
    "ctrl+h": b"\x08",
    "ctrl+k": b"\x0b",
    "ctrl+l": b"\x0c",
    "ctrl+n": b"\x0e",
    "ctrl+o": b"\x0f",
    "ctrl+p": b"\x10",
    "ctrl+q": b"\x11",
    "ctrl+r": b"\x12",
    "ctrl+s": b"\x13",
    "ctrl+t": b"\x14",
    "ctrl+u": b"\x15",
    "ctrl+v": b"\x16",
    "ctrl+w": b"\x17",
    "ctrl+x": b"\x18",
    "ctrl+y": b"\x19",
    "ctrl+z": b"\x1a",
}


@dataclass
class TermiosSnapshot:
    iflag: int
    oflag: int
    cflag: int
    lflag: int
    ispeed: int
    ospeed: int
    cc: List[bytes]

    @classmethod
    def capture(cls, fd: int) -> "TermiosSnapshot":
        values = termios.tcgetattr(fd)
        return cls(
            iflag=values[0],
            oflag=values[1],
            cflag=values[2],
            lflag=values[3],
            ispeed=values[4],
            ospeed=values[5],
            cc=[bytes([item]) if isinstance(item, int) else bytes(item) for item in values[6]],
        )

    def to_dict(self) -> Dict[str, object]:
        return {
            "iflag": self.iflag,
            "oflag": self.oflag,
            "cflag": self.cflag,
            "lflag": self.lflag,
            "ispeed": self.ispeed,
            "ospeed": self.ospeed,
            "echo": bool(self.lflag & termios.ECHO),
            "icanon": bool(self.lflag & termios.ICANON),
            "isig": bool(self.lflag & termios.ISIG),
            "iexten": bool(self.lflag & termios.IEXTEN),
        }

    def same_as(self, other: "TermiosSnapshot") -> bool:
        return (
            self.iflag == other.iflag
            and self.oflag == other.oflag
            and self.cflag == other.cflag
            and self.lflag == other.lflag
            and self.ispeed == other.ispeed
            and self.ospeed == other.ospeed
            and self.cc == other.cc
        )


@dataclass
class PtyExit:
    code: Optional[int]
    signal: Optional[int]
    timed_out: bool
    duration_ms: int
    termios_initial: TermiosSnapshot
    termios_final: TermiosSnapshot
    termios_restored: bool
    alt_screen_seen: bool
    alt_enter_seen: bool
    alt_exit_seen: bool
    cursor_hidden_seen: bool
    cursor_shown_seen: bool
    synchronized_output_seen: bool
    feed_errors: List[str] = field(default_factory=list)

    def to_dict(self) -> Dict[str, object]:
        return {
            "code": self.code,
            "signal": self.signal,
            "timed_out": self.timed_out,
            "duration_ms": self.duration_ms,
            "termios_initial": self.termios_initial.to_dict(),
            "termios_final": self.termios_final.to_dict(),
            "termios_restored": self.termios_restored,
            "alt_screen_seen": self.alt_screen_seen,
            "alt_enter_seen": self.alt_enter_seen,
            "alt_exit_seen": self.alt_exit_seen,
            "cursor_hidden_seen": self.cursor_hidden_seen,
            "cursor_shown_seen": self.cursor_shown_seen,
            "synchronized_output_seen": self.synchronized_output_seen,
            "feed_errors": list(self.feed_errors),
        }


class PtySession:
    def __init__(
        self,
        argv: Sequence[str],
        *,
        env: Dict[str, str],
        cwd: Optional[str],
        columns: int,
        rows: int,
    ) -> None:
        if not argv:
            raise ValueError("empty command")
        self.argv = list(argv)
        self.env = dict(env)
        self.cwd = cwd
        self.columns = columns
        self.rows = rows

        self.master: Optional[int] = None
        self.term_fd: Optional[int] = None
        self.process: Optional[subprocess.Popen[bytes]] = None
        self.emulator = CaptureEmulator(columns, rows)
        self._lock = threading.RLock()
        self._cond = threading.Condition(self._lock)
        self._reader: Optional[threading.Thread] = None
        self._raw = bytearray()
        self._stop_reader = False
        self._change_seq = 0
        self._output_seq = 0
        self._last_output = 0.0
        self._ever_output = False
        self._process_exited = False
        self._exit_code: Optional[int] = None
        self._started_at = 0.0
        self._ended_at = 0.0
        self._termios_initial: Optional[TermiosSnapshot] = None
        self._termios_final: Optional[TermiosSnapshot] = None
        self._finalized = False
        self._fixture_advances = 0

    # ------------------------------------------------------------------ start
    def start(self) -> None:
        master, slave = os.openpty()
        self.master = master
        self.term_fd = os.dup(slave)
        self._termios_initial = TermiosSnapshot.capture(self.term_fd)
        self._set_winsize(slave, self.rows, self.columns)

        env = dict(self.env)
        env.setdefault("TERM", "xterm-256color")
        env.setdefault("COLORTERM", "truecolor")
        env.setdefault("LANG", "C.UTF-8")
        env.setdefault("LC_ALL", "C.UTF-8")
        env["LINES"] = str(self.rows)
        env["COLUMNS"] = str(self.columns)
        if self.cwd:
            env["PWD"] = self.cwd

        def child_setup() -> None:
            os.setsid()
            try:
                # fd 0 is the pty slave in the child and is guaranteed to
                # survive close_fds; the parent's duplicate may not.
                fcntl.ioctl(0, termios.TIOCSCTTY, 0)
            except OSError:
                pass

        self._started_at = time.monotonic()
        self.process = subprocess.Popen(
            self.argv,
            stdin=slave,
            stdout=slave,
            stderr=slave,
            cwd=self.cwd,
            env=env,
            start_new_session=False,
            preexec_fn=child_setup,
            close_fds=True,
        )
        os.close(slave)
        self._reader = threading.Thread(
            target=self._read_loop,
            name="tui-capture-pty-reader",
            daemon=True,
        )
        self._reader.start()

    # ------------------------------------------------------------------- read
    def _read_loop(self) -> None:
        assert self.master is not None
        while not self._stop_reader:
            try:
                data = os.read(self.master, 65536)
            except OSError as exc:
                if exc.errno in {errno.EIO, errno.EBADF}:
                    break
                if exc.errno == errno.EINTR:
                    continue
                break
            if not data:
                break
            with self._cond:
                self._raw.extend(data)
                self.emulator.feed(data)
                self._change_seq += 1
                self._output_seq += 1
                self._last_output = time.monotonic()
                self._ever_output = True
                self._cond.notify_all()

    # --------------------------------------------------------------- snapshots
    def snapshot(self) -> CellGrid:
        with self._cond:
            return self.emulator.grid()

    def change_seq(self) -> int:
        with self._cond:
            return self._output_seq

    def raw_bytes(self) -> bytes:
        with self._cond:
            return bytes(self._raw)

    def last_output_age_ms(self) -> float:
        with self._cond:
            if not self._ever_output:
                return float("inf")
            return (time.monotonic() - self._last_output) * 1000.0

    # ---------------------------------------------------------------- waiting
    def wait_stable(
        self,
        *,
        quiet_ms: int = 300,
        timeout_ms: int = 20000,
        stable_frames: int = 2,
        interval_ms: int = 100,
        since_seq: Optional[int] = None,
        min_wait_ms: int = 0,
    ) -> CellGrid:
        if stable_frames < 1:
            raise ValueError("stable_frames must be >= 1")
        deadline = time.monotonic() + timeout_ms / 1000.0
        start = time.monotonic()
        last_hash: Optional[str] = None
        stable_count = 0
        with self._cond:
            while True:
                now = time.monotonic()
                if now >= deadline:
                    raise TimeoutError(
                        f"terminal did not become stable within {timeout_ms} ms "
                        f"(last output {self.last_output_age_ms():.0f} ms ago)"
                    )
                if self._process_exited and not self._ever_output:
                    raise RuntimeError(
                        "child exited before producing terminal output"
                    )
                if since_seq is not None and self._output_seq <= since_seq:
                    self._cond.wait(min(0.05, max(0.001, deadline - now)))
                    continue
                if not self._ever_output or (now - start) * 1000.0 < min_wait_ms:
                    self._cond.wait(min(0.05, max(0.001, deadline - now)))
                    continue
                quiet = (now - self._last_output) * 1000.0
                if quiet < quiet_ms:
                    self._cond.wait(
                        min(quiet_ms / 1000.0, max(0.001, deadline - now))
                    )
                    continue
                seq = self._change_seq
                current_hash = self.emulator.grid().frame_sha256()
                if current_hash == last_hash:
                    stable_count += 1
                else:
                    last_hash = current_hash
                    stable_count = 1
                if stable_count >= stable_frames:
                    return self.emulator.grid()
                self._cond.wait(interval_ms / 1000.0)
                if self._change_seq != seq:
                    last_hash = None
                    stable_count = 0

    def wait_for_text(self, text: str, *, timeout_ms: int = 20000) -> CellGrid:
        deadline = time.monotonic() + timeout_ms / 1000.0
        with self._cond:
            while True:
                grid = self.emulator.grid()
                if text in grid.plain_text(trim=False):
                    return grid
                if self._process_exited:
                    raise RuntimeError(
                        f"child exited before text {text!r} appeared"
                    )
                if time.monotonic() >= deadline:
                    raise TimeoutError(
                        f"text {text!r} did not appear within {timeout_ms} ms"
                    )
                self._cond.wait(0.05)

    # ------------------------------------------------------------------ input
    def send_key(self, token: str) -> None:
        data = self.key_bytes(token)
        self._write(data)

    def send_text(self, text: str, *, bracketed: bool = False) -> None:
        if bracketed:
            data = b"\x1b[200~" + text.encode("utf-8") + b"\x1b[201~"
        else:
            data = text.encode("utf-8")
        self._write(data)

    def key_bytes(self, token: str) -> bytes:
        token = token.strip()
        if token.startswith("text:"):
            return token[len("text:") :].encode("utf-8")
        lower = token.lower()
        if lower in KEY_BYTES:
            return KEY_BYTES[lower]
        if lower.startswith("ctrl+") and len(lower) == 6:
            ch = lower[-1]
            if "a" <= ch <= "z":
                return bytes([ord(ch) - ord("a") + 1])
        if len(token) == 1:
            return token.encode("utf-8")
        raise ValueError(f"unknown key token: {token!r}")

    def _write(self, data: bytes) -> None:
        if self.master is None:
            raise RuntimeError("session not started")
        os.write(self.master, data)

    # ------------------------------------------------------- fixture advance
    @property
    def fixture_advances(self) -> int:
        return self._fixture_advances

    def fixture_advance(self) -> int:
        """Send SIGUSR1 to the exact PTY child owned by this session.

        There is intentionally no signal or PID parameter.  The action is
        available only when the child environment proves fixture provenance
        and the fixture contract allows the transition (F10/F14); an exited
        child is a hard error rather than a signal sent to a reused PID.
        """
        if self.process is None:
            raise RuntimeError("session not started")
        if self.env.get("KURCL_FIXTURE") != "1":
            raise RuntimeError(
                "fixture_advance requires KURCL_FIXTURE=1 provenance"
            )
        fixture_id = (self.env.get("KURCL_FIXTURE_ID") or "").strip().upper()
        if fixture_id not in FIXTURE_ADVANCE_IDS:
            raise RuntimeError(
                "fixture_advance is restricted to fixture IDs F10 or F14"
            )
        pid = self.process.pid
        if self.process.poll() is not None:
            raise RuntimeError(
                f"cannot advance fixture: child process {pid} already exited"
            )
        with self._cond:
            # Return the sequence observed before the signal.  wait_stable must
            # wait for output produced after this point; if the child responds
            # before we reacquire the lock, its output already satisfies that.
            before_seq = self._output_seq
        try:
            os.kill(pid, signal.SIGUSR1)
        except ProcessLookupError as exc:
            raise RuntimeError(
                f"cannot advance fixture: child process {pid} is gone"
            ) from exc
        with self._cond:
            self._fixture_advances += 1
            self._last_output = time.monotonic()
            self._cond.notify_all()
            return before_seq

    # ----------------------------------------------------------------- resize
    def resize(self, columns: int, rows: int) -> int:
        if self.master is None:
            raise RuntimeError("session not started")
        with self._cond:
            self.columns = columns
            self.rows = rows
            self._set_winsize(self.master, rows, columns)
            self.emulator.resize(columns, rows)
            # Require fresh output after a resize; the application must repaint
            # for the new dimensions to be meaningful.  Do not increment the
            # output sequence: only bytes read from the child count as proof
            # that it repainted.
            self._last_output = time.monotonic()
            self._cond.notify_all()
            return self._output_seq

    @staticmethod
    def _set_winsize(fd: int, rows: int, columns: int) -> None:
        packed = struct.pack("HHHH", rows, columns, 0, 0)
        fcntl.ioctl(fd, termios.TIOCSWINSZ, packed)

    # ------------------------------------------------------------------- exit
    def wait_exit(self, timeout_ms: int = 10000) -> PtyExit:
        if self.process is None:
            raise RuntimeError("session not started")
        timed_out = False
        try:
            self.process.wait(timeout=timeout_ms / 1000.0)
        except subprocess.TimeoutExpired:
            timed_out = True
            self._terminate(3000)
        self._finalize()
        return self._exit_record(timed_out=timed_out)

    def close(
        self,
        *,
        graceful_key: Optional[str] = "q",
        graceful_timeout_ms: int = 5000,
        terminate_timeout_ms: int = 3000,
    ) -> PtyExit:
        if self.process is None:
            raise RuntimeError("session not started")
        if self.process.poll() is None:
            if graceful_key:
                try:
                    self.send_key(graceful_key)
                except (OSError, ValueError):
                    pass
            try:
                self.process.wait(timeout=graceful_timeout_ms / 1000.0)
            except subprocess.TimeoutExpired:
                self._terminate(terminate_timeout_ms)
        self._finalize()
        return self._exit_record(timed_out=False)

    def _terminate(self, timeout_ms: int) -> None:
        if self.process is None or self.process.poll() is not None:
            return
        try:
            os.killpg(self.process.pid, signal.SIGTERM)
        except OSError:
            try:
                self.process.terminate()
            except OSError:
                pass
        try:
            self.process.wait(timeout=timeout_ms / 1000.0)
            return
        except subprocess.TimeoutExpired:
            pass
        try:
            os.killpg(self.process.pid, signal.SIGKILL)
        except OSError:
            try:
                self.process.kill()
            except OSError:
                pass
        try:
            self.process.wait(timeout=2.0)
        except subprocess.TimeoutExpired:
            pass

    def _finalize(self) -> None:
        if self._finalized:
            return
        self._finalized = True
        self._ended_at = time.monotonic()
        if self.term_fd is not None:
            try:
                self._termios_final = TermiosSnapshot.capture(self.term_fd)
            except OSError:
                self._termios_final = self._termios_initial
            try:
                os.close(self.term_fd)
            except OSError:
                pass
            self.term_fd = None
        self._stop_reader = True
        if self.master is not None:
            try:
                os.close(self.master)
            except OSError:
                pass
            self.master = None
        if self._reader is not None:
            self._reader.join(timeout=2.0)
        with self._cond:
            self._process_exited = True
            self._cond.notify_all()

    def _exit_record(self, *, timed_out: bool) -> PtyExit:
        raw = self.raw_bytes()
        process = self.process
        code = process.returncode if process is not None else None
        sig = None
        if code is not None and code < 0:
            sig = -code
            code = None
        initial = self._termios_initial
        final = self._termios_final or initial
        assert initial is not None and final is not None
        return PtyExit(
            code=code,
            signal=sig,
            timed_out=timed_out,
            duration_ms=int((self._ended_at - self._started_at) * 1000),
            termios_initial=initial,
            termios_final=final,
            termios_restored=initial.same_as(final),
            alt_screen_seen=bool(self.emulator.screen.alt_screen_seen),
            alt_enter_seen=_contains_any(raw, (b"\x1b[?1049h", b"\x1b[?1047h", b"\x1b[?47h")),
            alt_exit_seen=_contains_any(raw, (b"\x1b[?1049l", b"\x1b[?1047l", b"\x1b[?47l")),
            cursor_hidden_seen=b"\x1b[?25l" in raw,
            cursor_shown_seen=b"\x1b[?25h" in raw,
            synchronized_output_seen=b"\x1b[?2026h" in raw,
            feed_errors=list(self.emulator.feed_errors),
        )


def _contains_any(haystack: bytes, needles: Iterable[bytes]) -> bool:
    return any(needle in haystack for needle in needles)
