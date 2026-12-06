"""Capture scripts: a tiny deterministic action list for the PTY driver."""

from __future__ import annotations

import json
import re
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Tuple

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
    "fixture_advance",
    "quit",
    "wait_exit",
}

# The only fixtures whose dedicated launcher handles SIGUSR1.  This is a
# deliberately small allowlist, not a general signal channel.
FIXTURE_ADVANCE_IDS: Tuple[str, ...] = ("F10", "F14")
TRANSITION_PHASES: Dict[str, Tuple[str, ...]] = {
    "F10": ("initial", "offline", "recovered"),
    "F14": ("before", "after"),
}


class ScriptError(ValueError):
    pass


@dataclass(frozen=True)
class ScriptContext:
    """Capture-run facts a restricted action needs to validate itself.

    ``fixture_provenance`` means the child environment contains
    ``KURCL_FIXTURE=1``; it is not inferred from a file name or label.
    """

    evidence_class: str = "unspecified"
    fixture_id: Optional[str] = None
    fixture_provenance: bool = False

    def allows_fixture_advance(self) -> bool:
        return (
            self.evidence_class == "fixture"
            and (self.fixture_id or "").strip().upper() in FIXTURE_ADVANCE_IDS
            and self.fixture_provenance
        )


def load_script(
    path: Path, *, context: Optional[ScriptContext] = None
) -> List[Dict[str, Any]]:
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
        validate_step(step, index, context)
    validate_transition_script(steps, context)
    return steps


def validate_step(
    step: Any, index: int, context: Optional[ScriptContext] = None
) -> None:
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
        if "require_text" in step:
            _require_text_list(step, "require_text", index)
        if "forbid_text" in step:
            _require_text_list(step, "forbid_text", index)
        if "require_regex" in step:
            _require_regex_list(step, index)
        if "phase" in step:
            if not isinstance(step["phase"], str) or not step["phase"].strip():
                raise ScriptError(
                    f"step {index}: screenshot.phase must be a non-empty string"
                )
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
    elif action == "fixture_advance":
        _reject_extra_keys(step, {"action", "phase"}, index, action)
        if "phase" in step and (
            not isinstance(step["phase"], str) or not step["phase"].strip()
        ):
            raise ScriptError(
                f"step {index}: fixture_advance.phase must be a non-empty string"
            )
        if context is None or not context.allows_fixture_advance():
            raise ScriptError(
                f"step {index}: fixture_advance is restricted to "
                "evidence_class=fixture, fixture IDs F10 or F14, and "
                "KURCL_FIXTURE=1 provenance"
            )
    elif action == "quit":
        if "key" in step and not isinstance(step["key"], str):
            raise ScriptError(f"step {index}: quit.key must be a string")
    elif action == "wait_exit":
        if "timeout_ms" in step:
            _require_int(step, "timeout_ms", index, minimum=1)


def validate_transition_script(
    steps: Sequence[Dict[str, Any]], context: Optional[ScriptContext]
) -> None:
    """Keep F10/F14 transition scripts honest and phase-labelled.

    The launcher owns the actual state transition; this validator only makes
    sure a capture run cannot claim a before/after comparison from unrelated
    frames.  A transition run must contain the exact number of advances for its
    fixture and screenshots on both sides of every advance.
    """
    advances = [
        index for index, step in enumerate(steps) if step.get("action") == "fixture_advance"
    ]
    if not advances:
        return
    if context is None:
        raise ScriptError("fixture_advance requires an explicit capture context")
    fixture_id = (context.fixture_id or "").strip().upper()
    expected = TRANSITION_PHASES.get(fixture_id)
    if expected is None:
        raise ScriptError(
            "fixture_advance is restricted to fixture IDs F10 or F14"
        )
    if fixture_id == "F10" and len(advances) != 2:
        raise ScriptError(
            "F10 transition requires exactly two fixture_advance signals "
            "(online -> offline -> recovered online)"
        )
    if fixture_id == "F14" and len(advances) != 1:
        raise ScriptError(
            "F14 transition requires exactly one fixture_advance signal "
            "(18 nodes -> 17, no further removal)"
        )

    screenshots = [
        (index, step)
        for index, step in enumerate(steps)
        if step.get("action") == "screenshot"
    ]
    if not screenshots:
        raise ScriptError("transition script requires screenshots")
    for index, step in screenshots:
        if not step.get("phase"):
            raise ScriptError(
                f"step {index}: screenshot in a transition script requires a phase"
            )
    if not any(index < advances[0] for index, _ in screenshots):
        raise ScriptError("transition script requires a screenshot before the first advance")
    if not any(index > advances[-1] for index, _ in screenshots):
        raise ScriptError("transition script requires a screenshot after the last advance")
    for left, right in zip(advances, advances[1:]):
        if not any(left < index < right for index, _ in screenshots):
            raise ScriptError(
                "transition script requires a screenshot between each advance"
            )

    phase_index = 0
    for _, step in screenshots:
        phase = str(step.get("phase"))
        if phase_index < len(expected) and phase == expected[phase_index]:
            phase_index += 1
    if phase_index != len(expected):
        raise ScriptError(
            "transition screenshot phase order must be "
            + " -> ".join(expected)
            + f" for {fixture_id}"
        )


def _require_int(step: Dict[str, Any], key: str, index: int, *, minimum: int) -> None:
    value = step.get(key)
    if not isinstance(value, int) or isinstance(value, bool):
        raise ScriptError(f"step {index}: {key} must be an integer")
    if value < minimum:
        raise ScriptError(f"step {index}: {key} must be >= {minimum}")


def _require_text_list(step: Dict[str, Any], key: str, index: int) -> None:
    value = step.get(key)
    if not isinstance(value, list):
        raise ScriptError(f"step {index}: {key} must be a list")
    for item in value:
        if not isinstance(item, str) or not item:
            raise ScriptError(
                f"step {index}: {key} entries must be non-empty strings"
            )


def _require_regex_list(step: Dict[str, Any], index: int) -> None:
    value = step.get("require_regex")
    if not isinstance(value, list):
        raise ScriptError(f"step {index}: require_regex must be a list")
    for item in value:
        if not isinstance(item, str) or not item:
            raise ScriptError(
                f"step {index}: require_regex entries must be non-empty strings"
            )
        try:
            re.compile(item)
        except re.error as exc:
            raise ScriptError(
                f"step {index}: invalid require_regex {item!r}: {exc}"
            ) from exc


def _reject_extra_keys(
    step: Dict[str, Any], allowed: set[str], index: int, action: str
) -> None:
    extra = set(step) - allowed
    if extra:
        raise ScriptError(
            f"step {index}: {action} accepts only action/phase; "
            f"unexpected keys: {', '.join(sorted(extra))}"
        )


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
