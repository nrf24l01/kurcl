#!/bin/sh
# Capture the README screenshots from the synthetic TUI fixture.
#
# All data is generated fixture data (documentation IP ranges 198.51.100.0/24
# and 203.0.113.0/24, provider.example, TEST FIXTURE banner). Nothing here reads
# a real subscription, proxy or daemon state.
#
# Requires: the capture venv and the fixture binary.
#   go build -o /tmp/opencode/kurcl-fixture ./internal/tui/cmd/fixture
#   PYTHONDONTWRITEBYTECODE=1 /tmp/opencode/tui-capture-venv/bin/python \
#     scripts/tui-capture capture ... --
set -eu

REPO=$(cd "$(dirname "$0")/.." && pwd)
PY=${PY:-/tmp/opencode/tui-capture-venv/bin/python}
BIN=${BIN:-/tmp/opencode/kurcl-fixture}
OUT="$REPO/docs/screenshots/readme"

capture() {
  label=$1; screen=$2; w=$3; h=$4; theme=$5
  PYTHONDONTWRITEBYTECODE=1 TMPDIR=/tmp/opencode/k "$PY" "$REPO/scripts/tui-capture" capture \
    --out "$OUT" --label "$label" --width "$w" --height "$h" --theme "$theme" \
    --fixture-id F01 --screen "$screen" --deterministic --evidence fixture \
    --env-mode minimal --formats png,text --require-text "TEST FIXTURE" \
    --no-append -- "$BIN"
}

capture overview-120x40-dark overview 120 40 dark
capture nodes-120x40-dark nodes 120 40 dark
capture settings-120x40-dark settings-diagnostics 120 40 dark
capture overview-80x24-dark overview 80 24 dark
capture overview-120x40-light overview 120 40 light
capture overview-120x40-none overview 120 40 none
