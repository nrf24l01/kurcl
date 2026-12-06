"""Tiny PTY child used by the capture toolchain unit tests.

It is not product code.  Modes:
  restore : enter raw mode, print READY, wait for q, restore termios.
  size    : print terminal size, report SIGWINCH sizes, wait for q.
  alt     : enter the alternate screen, print ALT, wait for q, leave it.
  advance : redraw TEST FIXTURE / STATE ONLINE, and on each SIGUSR1 redraw
            STATE OFFLINE then STATE ONLINE.  Used to test the restricted
            fixture_advance capture action without the real fixture binary.
"""

from __future__ import annotations

import argparse
import os
import signal
import sys
import termios
import tty


def write(text: str) -> None:
    os.write(1, text.encode("utf-8"))


def wait_quit() -> None:
    while True:
        try:
            char = os.read(0, 1)
        except OSError:
            return
        if not char or char in (b"q", b"Q", b"\x03"):
            return


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--mode", choices=["restore", "size", "alt", "advance"], required=True
    )
    args = parser.parse_args()

    if args.mode == "restore":
        fd = sys.stdin.fileno()
        old = termios.tcgetattr(fd)
        tty.setraw(fd)
        write("READY\r\n")
        wait_quit()
        termios.tcsetattr(fd, termios.TCSADRAIN, old)
        write("DONE\r\n")
        return 0

    fd = sys.stdin.fileno()
    old = termios.tcgetattr(fd)
    tty.setcbreak(fd)
    try:
        if args.mode == "size":
            def report(_signum, _frame):
                size = os.get_terminal_size(1)
                write(f"SIZE {size.columns}x{size.lines}\r\n")

            signal.signal(signal.SIGWINCH, report)
            report(0, None)
            wait_quit()
            return 0

        if args.mode == "alt":
            write("\x1b[?1049h")
            write("ALT\r\n")
            wait_quit()
            write("\x1b[?1049l")
            return 0

        if args.mode == "advance":
            state = {"count": 0}

            def draw() -> None:
                write("\x1b[2J\x1b[H")
                write("TEST FIXTURE\r\n")
                if state["count"] == 1:
                    write("STATE OFFLINE\r\n")
                else:
                    write("STATE ONLINE\r\n")

            def advance(_signum, _frame) -> None:
                state["count"] += 1
                draw()

            signal.signal(signal.SIGUSR1, advance)
            draw()
            wait_quit()
            return 0
    finally:
        termios.tcsetattr(fd, termios.TCSADRAIN, old)

    return 1


if __name__ == "__main__":
    raise SystemExit(main())
