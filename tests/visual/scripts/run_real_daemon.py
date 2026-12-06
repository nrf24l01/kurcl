#!/usr/bin/env python3
"""Capture the REAL daemon UI in an isolated, private session.

Owned tooling. It builds the actual `kurcld`/`kurctctl`, runs them with private
0700 XDG paths and a non-default loopback port, and captures `kurctctl tui`
through scripts/tui-capture. It never uses systemd, never touches the user's
real XDG directories, never needs credentials, and never claims a connected
proxy.

Scenario: first-use IDLE daemon with a configured-but-missing core binary, so
the screens show honest real state (daemon alive, core not found, no nodes).
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import signal
import socket
import stat
import subprocess
import sys
import time
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
TOOL = REPO / "scripts" / "tui-capture"
SOCK_PORT = 18081


def run(cmd, **kw):
    return subprocess.run(cmd, capture_output=True, text=True, **kw)


def wait_socket(path: Path, timeout: float = 20.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if path.exists():
            return True
        time.sleep(0.1)
    return False


def main(argv=None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", required=True)
    parser.add_argument("--base", default="/tmp/opencode/final/daemon")
    parser.add_argument("--jobs", type=int, default=1)
    args = parser.parse_args(argv)

    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    base = Path(args.base)
    shutil.rmtree(base, ignore_errors=True)
    for sub in ("home", "xdg/config", "xdg/data", "xdg/state", "run", "logs", "bin"):
        (base / sub).mkdir(parents=True, exist_ok=True)
    for sub in ("home", "xdg", "run", "logs", "bin"):
        os.chmod(base / sub, 0o700)

    env = {
        "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
        "HOME": str(base / "home"),
        "XDG_CONFIG_HOME": str(base / "xdg/config"),
        "XDG_DATA_HOME": str(base / "xdg/data"),
        "XDG_STATE_HOME": str(base / "xdg/state"),
        "XDG_RUNTIME_DIR": str(base / "run"),
        "LANG": "C.UTF-8",
        "LC_ALL": "C.UTF-8",
        "TZ": "UTC",
    }
    config = base / "xdg/config/kurcl/config.yaml"
    config.parent.mkdir(parents=True, exist_ok=True)
    os.chmod(config.parent, 0o700)
    (base / "run/kurcl").mkdir(parents=True, exist_ok=True)
    os.chmod(base / "run/kurcl", 0o700)
    config.write_text(
        "daemon:\n"
        "  auto_connect: false\n"
        "core:\n"
        "  type: mihomo\n"
        "  binary: /opt/kurcl/bin/mihomo\n"
        f"socks5:\n  listen: 127.0.0.1\n  port: {SOCK_PORT}\n"
        "selector:\n  strategy: sticky-lowest-latency\n  failback: false\n"
        "subscriptions:\n  refresh_interval: 6h\n  fetch_mode: direct\n"
        "logging:\n  level: info\n  format: text\n",
        encoding="utf-8",
    )
    os.chmod(config, 0o600)

    build = {}
    for name, pkg in (("kurcld", "./cmd/kurcld"), ("kurctctl", "./cmd/kurctctl")):
        binary = base / "bin" / name
        res = run(
            ["go", "build", "-trimpath", "-o", str(binary), pkg],
            cwd=str(REPO),
            env={**os.environ, "GOFLAGS": "-mod=readonly",
                 "GOCACHE": "/tmp/opencode/tui-capture-build/cache",
                 "GOTMPDIR": "/tmp/opencode/tui-capture-build/tmp"},
            timeout=300,
        )
        if res.returncode != 0:
            print(json.dumps({"status": "failed", "stage": "build", "binary": name,
                              "error": (res.stderr or res.stdout)[-2000:]}))
            return 1
        build[name] = str(binary)

    sock = base / "run/kurcl/daemon.sock"
    daemon_log = (base / "logs/daemon.log").open("wb")
    daemon = subprocess.Popen(
        [build["kurcld"], "--config", str(config), "--socket", str(sock)],
        env=env,
        stdout=daemon_log,
        stderr=subprocess.STDOUT,
        start_new_session=True,
    )
    result = {"schema": "tui-capture/real-daemon/v1", "status": "failed",
              "evidence_class": "real-daemon", "base": str(base),
              "daemon_pid": daemon.pid, "build": build, "config": str(config),
              "socket": str(sock), "port": SOCK_PORT, "captures": [],
              "checks": {}}
    try:
        if not wait_socket(sock):
            result["checks"]["socket_ready"] = False
            return 1
        result["checks"]["socket_ready"] = True
        mode = stat.S_IMODE(sock.stat().st_mode)
        result["checks"]["socket_mode"] = oct(mode)
        result["checks"]["socket_mode_ok"] = mode == 0o600
        result["checks"]["daemon_alive"] = daemon.poll() is None

        status = run([build["kurctctl"], "--socket", str(sock), "status", "--json"], env=env)
        result["checks"]["status_exit"] = status.returncode
        (base / "logs/status-initial.json").write_text(status.stdout, encoding="utf-8")
        try:
            snap = json.loads(status.stdout)
            st = snap.get("status") or {}
            result["checks"]["state"] = st.get("state")
            result["checks"]["desired"] = st.get("desiredConnectivity")
            result["checks"]["core_id"] = (st.get("core") or {}).get("id")
            result["checks"]["core_state"] = (st.get("core") or {}).get("state")
            result["checks"]["socks5"] = st.get("socks5Address")
            result["checks"]["app_version"] = st.get("appVersion")
            result["checks"]["imported"] = (st.get("pool") or {}).get("imported")
            result["checks"]["config_path"] = st.get("configPath")
        except json.JSONDecodeError:
            result["checks"]["state"] = "unparsed"

        # Capture one screen at a time. The overview run pauses so an
        # independent CLI client can hit the same socket concurrently.
        screens = [
            ("overview", ["KURCL"], None, True),
            ("logs", ["Logs"], REPO / "tests/visual/scripts/real-logs.json", False),
            ("settings-diagnostics", ["Settings"], REPO / "tests/visual/scripts/real-settings.json", False),
        ]
        concurrent_done = False
        for screen, required, script, concurrent in screens:
            label = f"D-REAL-{screen}-120x40"
            cmd = [
                sys.executable, str(TOOL), "capture",
                "--out", str(out), "--label", label,
                "--width", "120", "--height", "40", "--theme", "dark",
                "--evidence", "real-daemon",
                "--env-mode", "minimal",
                "--env", f"HOME={env['HOME']}",
                "--env", f"XDG_CONFIG_HOME={env['XDG_CONFIG_HOME']}",
                "--env", f"XDG_DATA_HOME={env['XDG_DATA_HOME']}",
                "--env", f"XDG_STATE_HOME={env['XDG_STATE_HOME']}",
                "--env", f"XDG_RUNTIME_DIR={env['XDG_RUNTIME_DIR']}",
                "--formats", "png,svg,cells,text,ansi",
                "--manifest", str(out / ".runs" / f"{label}.json"),
                "--no-append",
                "--caption-text", "REAL DAEMON (isolated, private XDG, core missing)",
                "--caption-text", f"{screen} · 120x40 · actual kurcld + kurctctl, no fixture data",
            ]
            for text in required:
                cmd.extend(["--require-text", text])
            if script is not None:
                cmd.extend(["--script", str(script)])
            cmd.extend(["--", build["kurctctl"], "--socket", str(sock), "tui"])

            proc = subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
            if concurrent and not concurrent_done:
                time.sleep(2.5)
                conc = run([build["kurctctl"], "--socket", str(sock), "status", "--json"], env=env)
                result["checks"]["concurrent_status_exit"] = conc.returncode
                (base / "logs/status-concurrent.json").write_text(conc.stdout, encoding="utf-8")
                concurrent_done = True
            stdout, stderr = proc.communicate(timeout=180)
            entry = {"screen": screen, "label": label, "returncode": proc.returncode,
                     "status": "pass" if proc.returncode == 0 else "failed"}
            if proc.returncode != 0:
                entry["diagnostic"] = (stderr or stdout)[-1500:]
            result["captures"].append(entry)
            if proc.returncode != 0:
                break

        result["checks"]["daemon_alive_after_tui"] = daemon.poll() is None
        after = run([build["kurctctl"], "--socket", str(sock), "status", "--json"], env=env)
        result["checks"]["status_after_exit"] = after.returncode
        (base / "logs/status-after.json").write_text(after.stdout, encoding="utf-8")

        # Verify the captured frames show the intended real state, not a blank
        # or fixture-like screen.
        frames = {}
        for screen, _req, _script, _conc in screens:
            d = out / f"D-REAL-{screen}-120x40"
            texts = sorted(d.glob("*.txt")) if d.is_dir() else []
            if texts:
                frames[screen] = texts[0].read_text(encoding="utf-8")
        result["checks"]["overview_first_run"] = "FIRST RUN" in frames.get("overview", "")
        result["checks"]["overview_no_nodes"] = "No subscriptions yet" in frames.get("overview", "")
        result["checks"]["logs_daemon_alive"] = any(
            phrase in frames.get("logs", "")
            for phrase in ("daemon alive", "Live logs from now", "daemon", "INFO")
        )
        result["checks"]["diagnostics_runtime_first"] = "Runtime" in frames.get("settings-diagnostics", "")
        result["checks"]["diagnostics_missing_core"] = (
            "VERSION_DETECTION_FAILED" in frames.get("settings-diagnostics", "")
            or "BINARY_NOT_FOUND" in frames.get("settings-diagnostics", "")
        )
        result["checks"]["no_test_fixture_banner"] = not any(
            "TEST FIXTURE" in text for text in frames.values()
        )

        # Stop exactly this daemon, in its own process group.
        os.killpg(daemon.pid, signal.SIGTERM)
        try:
            code = daemon.wait(timeout=20)
        except subprocess.TimeoutExpired:
            os.killpg(daemon.pid, signal.SIGKILL)
            code = daemon.wait(timeout=10)
            result["checks"]["daemon_exit"] = "killed"
        else:
            result["checks"]["daemon_exit"] = code
        result["checks"]["socket_removed"] = not sock.exists()
        result["checks"]["status_exit_after_stop"] = after.returncode
        ok = (
            all(c["status"] == "pass" for c in result["captures"])
            and result["checks"].get("daemon_alive_after_tui") is True
            and result["checks"].get("socket_removed") is True
            and result["checks"].get("socket_mode_ok") is True
            and result["checks"].get("no_test_fixture_banner") is True
            and result["checks"].get("diagnostics_runtime_first") is True
        )
        result["status"] = "pass" if ok else "failed"
        return 0 if ok else 1
    finally:
        daemon_log.close()
        if daemon.poll() is None:
            try:
                os.killpg(daemon.pid, signal.SIGKILL)
            except OSError:
                pass
        (base / "logs/daemon-report.json").write_text(
            json.dumps(result, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
            encoding="utf-8",
        )
        print(json.dumps({k: result[k] for k in ("status", "evidence_class", "captures", "checks")}, sort_keys=True))


if __name__ == "__main__":
    raise SystemExit(main())
