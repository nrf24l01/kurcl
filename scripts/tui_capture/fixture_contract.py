"""Frozen fixture contract metadata for the capture toolchain.

This module mirrors `docs/redesign/FIXTURE-CONTRACT.md`.  It contains no fake
UI data and does not implement a fixture: the root worker owns
`internal/tui/cmd/fixture` and `internal/tui/fixtures`.  The capture tool only
needs to know which scenario/screen combinations exist so a matrix plan and a
readiness smoke cannot silently ask for a screen that the frozen contract does
not define.

If the contract changes, update this table and
`docs/redesign/capture-contract.md` in the same change.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Dict, Optional, Tuple

FIXTURE_CONTRACT_PATH = "docs/redesign/FIXTURE-CONTRACT.md"
FIXTURE_BINARY_PATH = "internal/tui/cmd/fixture"

SCREENS: Tuple[str, ...] = (
    "overview",
    "nodes",
    "subscriptions",
    "add-form",
    "logs",
    "settings-diagnostics",
)

# Required terminal cell sizes, in the order the contract lists them.
SIZES: Tuple[Tuple[int, int], ...] = (
    (60, 18),
    (72, 24),
    (80, 24),
    (100, 30),
    (120, 40),
    (150, 70),
    (40, 12),
)

# Resize transitions required while editing / navigating.
BOUNDARY_SIZES: Tuple[Tuple[int, int], ...] = ((119, 30), (120, 30), (95, 30), (96, 30))

THEMES: Tuple[str, ...] = ("dark", "light", "ansi", "none")

# Restricted live-transition fixtures.  Their dedicated launcher is the only
# code that handles SIGUSR1; the capture tool only sends it to its own PTY child.
TRANSITION_FIXTURES: Tuple[str, ...] = ("F10", "F14")
TRANSITION_PHASES: Dict[str, Tuple[str, ...]] = {
    "F10": ("initial", "offline", "recovered"),
    "F14": ("before", "after"),
}
TRANSITION_SIZES: Tuple[Tuple[int, int], ...] = ((72, 24), (120, 40), (150, 70))
TRANSITION_SCRIPTS: Dict[Tuple[str, str], str] = {
    ("F10", "overview"): "tests/visual/scripts/F10-overview-transition.json",
    ("F10", "logs"): "tests/visual/scripts/F10-logs-transition.json",
    ("F14", "nodes"): "tests/visual/scripts/F14-nodes-transition.json",
}

# The fixed fixture clock and banner are part of the frozen activation surface.
FIXED_CLOCK = "2026-01-01T00:00:00Z"
FIXTURE_BANNER = "TEST FIXTURE"
FIXTURE_SEED = "0"


@dataclass(frozen=True)
class ScenarioContract:
    id: str
    name: str
    screens: Tuple[str, ...]
    initial_input: Optional[str] = None
    notes: str = ""

    def to_dict(self) -> Dict[str, object]:
        return {
            "id": self.id,
            "name": self.name,
            "screens": list(self.screens),
            "initial_input": self.initial_input,
            "notes": self.notes,
        }


SCENARIOS: Dict[str, ScenarioContract] = {
    "F01": ScenarioContract(
        "F01",
        "Connected, 18 nodes, 2 subscriptions",
        ("overview", "nodes", "subscriptions", "settings-diagnostics"),
    ),
    "F02": ScenarioContract(
        "F02",
        "Initial connection, partial test progress",
        ("overview",),
    ),
    "F03": ScenarioContract(
        "F03",
        "Primary failed, fallback passed",
        ("overview", "nodes"),
        initial_input="key:2",
    ),
    "F04": ScenarioContract(
        "F04",
        "Active node fails both checks",
        ("overview", "nodes"),
        initial_input="key:2",
    ),
    "F05": ScenarioContract(
        "F05",
        "Four VLESS/XHTTP nodes imported, none loadable",
        ("overview", "nodes", "settings-diagnostics"),
        initial_input="key:2",
    ),
    "F06": ScenarioContract(
        "F06",
        "Core stopped, daemon alive",
        ("overview", "logs", "settings-diagnostics"),
        initial_input="key:4",
    ),
    "F07": ScenarioContract(
        "F07",
        "Core missing/invalid version",
        ("overview", "settings-diagnostics"),
        initial_input="key:5",
    ),
    "F08": ScenarioContract(
        "F08",
        "No subscriptions",
        ("overview", "subscriptions", "add-form"),
        initial_input="key:3;key:a",
    ),
    "F09": ScenarioContract(
        "F09",
        "Refresh failed, old snapshot valid",
        ("overview", "subscriptions"),
        initial_input="key:3",
    ),
    "F10": ScenarioContract(
        "F10",
        "RPC disconnected then reconnects",
        ("overview", "logs"),
        notes=(
            "dedicated launcher advances on SIGUSR1: initial online -> "
            "offline/stale -> recovered online; exactly two signals"
        ),
    ),
    "F11": ScenarioContract(
        "F11",
        "Long names and errors, Unicode",
        ("overview", "nodes", "logs"),
        initial_input="key:2",
    ),
    "F12": ScenarioContract(
        "F12",
        "Manual disconnect",
        ("overview",),
    ),
    "F13": ScenarioContract(
        "F13",
        "Traffic not implemented by adapter",
        ("overview",),
    ),
    "F14": ScenarioContract(
        "F14",
        "Node disappears while selected",
        ("nodes",),
        notes=(
            "dedicated launcher removes the selected node on the first SIGUSR1 "
            "and resnapshots 18 -> 17; exactly one signal, no further removal"
        ),
    ),
    "F15": ScenarioContract(
        "F15",
        "Add/edit form pending or validation error",
        ("add-form",),
        initial_input="key:a;wait:60;key:tab;wait:30;text:not-a-url;key:enter;key:enter",
    ),
}

FIXTURE_IDS: Tuple[str, ...] = tuple(sorted(SCENARIOS))


def lookup(fixture_id: str) -> Optional[ScenarioContract]:
    return SCENARIOS.get((fixture_id or "").strip().upper())


def must_lookup(fixture_id: str) -> ScenarioContract:
    scenario = lookup(fixture_id)
    if scenario is None:
        raise ValueError(
            f"unknown fixture id {fixture_id!r}; expected one of "
            + ", ".join(FIXTURE_IDS)
        )
    return scenario


def require_screen(fixture_id: str, screen: str) -> ScenarioContract:
    scenario = must_lookup(fixture_id)
    if screen not in scenario.screens:
        raise ValueError(
            f"fixture {scenario.id} does not define screen {screen!r}; "
            f"contract screens: {', '.join(scenario.screens)}"
        )
    return scenario


def plan_default_screens(fixture_id: str, requested: Optional[str]) -> Tuple[str, ...]:
    """Return requested screens, defaulting to the fixture's frozen screens."""
    scenario = must_lookup(fixture_id)
    if not requested:
        return scenario.screens
    names = tuple(item.strip() for item in requested.split(",") if item.strip())
    unknown = [name for name in names if name not in SCREENS]
    if unknown:
        raise ValueError(f"unknown screen names: {', '.join(unknown)}")
    return names
