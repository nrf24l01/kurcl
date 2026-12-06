"""Capture scripts: a tiny deterministic action list for the PTY driver."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence

SCRIPT_SCHEMA = "tui-capture/script/v1"
ACTIONS = {
    "wait",
    "sleep",
    "wait_stable",
    "screenshot",
    "key",
    "type",
    "resize",
    "wait_for_text",
    "assert_text",
    "quit",
    "wait_exit",
}


class ScriptError(ValueError):
    pass


def load_script(path: Path) -> List[Dict[str, Any]]:
    value = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(value, dict):
        raise ScriptError("script must be a JSON object")
    if value.get("schema") not in (None, SCRIPT_SCHEMA):
        raise ScriptError(f"unsupported script schema: {value.get('schema')!r}")
    if value.get("version") not in (None, 1):
        raise ScriptError(f"unsupported script version: {value.get('version')!r}")
    steps = value.get("steps")
    if not isinstance(steps, list):
        raise ScriptError("script.steps must be a list")
    for index, step in enumerate(steps):
        validate_step(step, index)
    return steps


def validate_step(step: Any, index: int) -> None:
    if not isinstance(step, dict):
        raise ScriptError(f"step {index} is not an object")
    action = step.get("action")
    if action not in ACTIONS:
        raise ScriptError(f"step {index} has unknown action {action!r}")
    if action in {"wait", "sleep"}:
        _require_int(step, "ms", index, minimum=0)
    elif action == "wait_stable":
        for key in ("quiet_ms", "timeout_ms", "stable_frames", "interval_ms", "min_wait_ms"):
            if key in step:
                _require_int(step, key, index, minimum=0)
        if "stable_frames" in step and step["stable_frames"] < 1:
            raise ScriptError(f"step {index}: stable_frames must be >= 1")
    elif action == "screenshot":
        if not isinstance(step.get("name"), str) or not step["name"]:
            raise ScriptError(f"step {index}: screenshot.name must be a non-empty string")
        if "require_text" in step and not isinstance(step["require_text"], list):
            raise ScriptError(f"step {index}: screenshot.require_text must be a list")
    elif action == "key":
        if not isinstance(step.get("key"), str) or not step["key"]:
            raise ScriptError(f"step {index}: key.key must be a non-empty string")
    elif action == "type":
        if not isinstance(step.get("text"), str):
            raise ScriptError(f"step {index}: type.text must be a string")
    elif action == "resize":
        _require_int(step, "width", index, minimum=1)
        _require_int(step, "height", index, minimum=1)
    elif action in {"wait_for_text", "assert_text"}:
        if not isinstance(step.get("text"), str) or not step["text"]:
            raise ScriptError(f"step {index}: {action}.text must be a non-empty string")
        if "timeout_ms" in step:
            _require_int(step, "timeout_ms", index, minimum=1)
    elif action == "quit":
        if "key" in step and not isinstance(step["key"], str):
            raise ScriptError(f"step {index}: quit.key must be a string")
    elif action == "wait_exit":
        if "timeout_ms" in step:
            _require_int(step, "timeout_ms", index, minimum=1)


def _require_int(step: Dict[str, Any], key: str, index: int, *, minimum: int) -> None:
    value = step.get(key)
    if not isinstance(value, int) or isinstance(value, bool):
        raise ScriptError(f"step {index}: {key} must be an integer")
    if value < minimum:
        raise ScriptError(f"step {index}: {key} must be >= {minimum}")


def default_steps(
    *,
    name: str = "frame",
    quiet_ms: int = 300,
    timeout_ms: int = 20000,
    stable_frames: int = 2,
    interval_ms: int = 100,
    min_wait_ms: int = 0,
    quit: bool = True,
) -> List[Dict[str, Any]]:
    steps: List[Dict[str, Any]] = [
        {
            "action": "wait_stable",
            "quiet_ms": quiet_ms,
            "timeout_ms": timeout_ms,
            "stable_frames": stable_frames,
            "interval_ms": interval_ms,
            "min_wait_ms": min_wait_ms,
        },
        {"action": "screenshot", "name": name},
    ]
    if quit:
        steps.extend(
            [
                {"action": "quit"},
                {"action": "wait_exit", "timeout_ms": 10000},
            ]
        )
    return steps


def script_to_json(steps: Sequence[Dict[str, Any]]) -> str:
    return json.dumps(
        {"schema": SCRIPT_SCHEMA, "version": 1, "steps": list(steps)},
        ensure_ascii=False,
        indent=2,
        sort_keys=True,
    ) + "\n"
