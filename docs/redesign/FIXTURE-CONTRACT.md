# Kurcl TUI deterministic fixture contract

Status: **frozen for the UI, capture and page workers.** Fixtures are
test/screenshot infrastructure only. They are never reachable from the
production `kurctctl` binary, never read the real daemon, network, SQLite, XDG
config or credentials, and never contain fake data in the shipped application.

Date: 2026-12-06
Related: `docs/redesign/PAGE-CONTRACT.md`,
`docs/redesign/capture-contract.md`, `docs/redesign/DESIGN.md` §13.

## 1. Goals and non-goals

Goals:

- Run the **real** root model, real pages, real Bubbles widgets, real Lip Gloss
  theme and the real Update/View loop.
- Make every render deterministic: fixed clock, fixed seed, no wall-clock text,
  no random traffic, no animation-dependent output.
- Cover `F01`–`F15`, six screens, seven required sizes and four theme modes.
- Produce a real PTY capture through `scripts/tui-capture` (owner: screenshot
  worker), not a synthesized image.
- Keep fixtures out of production imports and out of the installed binary.

Non-goals:

- A second renderer, HTML mock, static image generator or screenshot-only model.
- Fake daemon behavior in production behind an environment variable.
- Real provider URLs, UUIDs, credentials, tokens or private keys in fixtures.
- Replacing daemon integration tests; fixtures test presentation and
  interaction, not the daemon.

## 2. Activation (exact flags and environment)

The fixture launcher is a separate main package:

```text
internal/tui/cmd/fixture
```

It is built independently (`go build ./internal/tui/cmd/fixture`) and is never
imported by `cmd/kurctctl` or installed by the release target.

Environment (authoritative for the capture matrix):

| Variable | Required | Exact meaning |
|---|---|---|
| `KURCL_FIXTURE=1` | yes | Enter deterministic fixture mode. Must be `1`; any other value is an error. |
| `KURCL_FIXTURE_ID` | yes | `F01` … `F15`. Unknown ID is a startup error listing valid IDs. |
| `KURCL_FIXTURE_SCENARIO` | yes | Stable scenario name; may equal the ID. |
| `KURCL_FIXTURE_SCREEN` | yes | `overview`, `nodes`, `subscriptions`, `add-form`, `logs`, `settings-diagnostics`. |
| `KURCL_FIXTURE_SEED=0` | yes | No randomness. Any seed other than `0` is a startup error. |
| `KURCL_FIXTURE_CLOCK=2026-01-01T00:00:00Z` | yes | RFC3339 UTC. All timestamps, ages, uptimes, “next check/refresh” derive from it. |
| `KURCL_FIXTURE_BANNER=TEST FIXTURE` | yes | Visible label on every screen, including 60×18 and 40×12. |
| `KURCL_THEME` | yes | `dark`, `light`, `ansi`, `none`. |
| `NO_COLOR=1` | for `none` | No color; ASCII markers/labels remain. |
| `TERM` | tool-set | `xterm-256color` for truecolor/ansi, `xterm` for `ansi`, `dumb` for `none`. |

CLI flags (equivalent, for manual runs and unit tests):

```text
--fixture-id F01
--screen overview
--theme dark
--seed 0
--clock 2026-01-01T00:00:00Z
--banner "TEST FIXTURE"
--width 120 --height 40      # headless fallback only; real PTY wins for captures
--input "key:2;key:tab;resize:150x70"
```

Precedence: CLI flag overrides environment; environment overrides the scenario
default. Missing required values are a startup error; never guess.

`--width/--height` inject a synthetic `tea.WindowSizeMsg` only when no real PTY
size is available (unit tests). The screenshot tool always uses a real PTY.

## 3. Launcher API

`internal/tui` exposes a fixture-safe entry point that does **not** import the
fixtures package:

```go
// internal/tui/run.go
type Options struct {
    Theme         theme.Options
    ThemeExplicit bool // fixture sets true; production detects from terminal
    InitialPage   keymap.Page
    Clock         pages.Clock
    Banner        string
    ReducedMotion bool
    // DisableLiveTicks turns off reconnect/traffic/spinner ticks. Fixture mode
    // sets it true; production leaves it false.
    DisableLiveTicks bool
    InitialStale     bool // F10: first snapshot is stale/offline
    InitialWidth     int  // headless fallback; a real PTY size always wins
    InitialHeight    int
}

func Run(ctx context.Context, client Client) error
func RunWithOptions(ctx context.Context, client Client, opts Options) error

// RenderOnce drives the real root model headlessly and returns one frame.
// It is used by the fixture binary's --render-once and by golden tests.
func RenderOnce(ctx context.Context, client Client, opts Options, width, height int) (string, error)
```

The fixture binary wires:

```go
scenario := fixtures.MustLookup(fixtures.ID(os.Getenv("KURCL_FIXTURE_ID")))
fake := fixtures.NewClient(scenario, fixedClock)
err := tui.RunWithOptions(ctx, fake, tui.Options{
    Theme:            scenario.ThemeOptions(),
    InitialPage:      scenario.Page(),
    Clock:            fixedClock,
    Banner:           "TEST FIXTURE",
    ReducedMotion:    true,
    DisableLiveTicks: true,
})
```

`internal/tui` must not import `internal/tui/fixtures` or
`internal/tui/cmd/fixture`. The fake client implements `pages.Client` (and
`pages.ExtendedAPI`) and returns scenario data through the real protobuf
response types, so `viewmodel.Project` and every page run unchanged.

## 4. Fixtures package API

```go
package fixtures

type ID string

const (
    F01 ID = "F01"
    // … F02 … F15
)

type Screen string

const (
    ScreenOverview            Screen = "overview"
    ScreenNodes               Screen = "nodes"
    ScreenSubscriptions       Screen = "subscriptions"
    ScreenAddForm             Screen = "add-form"
    ScreenLogs                Screen = "logs"
    ScreenSettingsDiagnostics Screen = "settings-diagnostics"
)

type Size struct{ W, H int }

type Step struct {
    Action string // key | type | resize | wait
    Value  string // key name, text, "WxH", or milliseconds
}

type Scenario struct {
    ID            ID
    Name          string
    Screens       []Screen
    DefaultTheme  string          // dark | light | ansi | none
    DefaultSize   Size
    InitialPage   keymap.Page
    Input         map[Screen][]Step
    Requires      []string        // e.g. "nodes", "logs", "config"
}

func Lookup(id ID) (Scenario, bool)
func MustLookup(id ID) Scenario
func All() []ID

// NewClient returns a deterministic fake implementing pages.Client and
// pages.ExtendedAPI. It records calls for assertions and never touches the
// network, disk or a real daemon.
func NewClient(s Scenario, clock pages.Clock) *Client
```

Data builders return real `kurclv1.GetSnapshotResponse` / `GetNodeResponse` /
`GetConfigResponse` values for each scenario. They may use helper constructors
but must not invent production data paths. No `time.Now`, no `math/rand`, no
environment-dependent values.

## 5. Scenario matrix

Every scenario supplies at least one screen. The capture matrix must render each
listed screen at `60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12` in the
scenario's theme; representative PNGs use the sizes in
`docs/redesign/capture-contract.md` §2.3.

| ID | Scenario | Screens | Initial input | Expected visible result |
|---|---|---|---|---|
| F01 | Connected, 18 nodes, 2 subscriptions | overview, nodes, subscriptions, settings-diagnostics | none | Active node, real checks/latency, endpoint, traffic and pool summary; `● ACTIVE` distinct from focus |
| F02 | Initial connection, partial test progress | overview | none | Phase + true `completed/total`; no false `CONNECTED`; indeterminate is not a fake percent |
| F03 | Primary failed, fallback passed | overview, nodes | `key:2` for nodes | `DEGRADED` but connected; fallback `PASS`; no automatic switch |
| F04 | Active node fails both checks | overview, nodes | `key:2` | `FAILOVER` phase, candidate progress, next attempt; no fake `CONNECTED` |
| F05 | Four VLESS/XHTTP nodes imported, none loadable | overview, nodes, settings-diagnostics | `key:2` | `4 imported · 0 eligible · 0 loaded · 4 incompatible`; precise version/compatibility reason; no fabricated ping |
| F06 | Core stopped, daemon alive | overview, logs, settings-diagnostics | `key:4` for logs | Daemon logs visible; core traffic `unavailable — core not running` (not unsupported); core logs reason separate |
| F07 | Core missing/invalid version | overview, settings-diagnostics | `key:5` | Actual binary path / installed version / detection error / required version / version-check state; route to diagnostics |
| F08 | No subscriptions | overview, subscriptions, add-form | `key:3;key:a` | First-run add affordance; real add form opens; masked URL |
| F09 | Refresh failed, old snapshot valid | overview, subscriptions | `key:3` | Prior count preserved; last attempt/error and last success; `Refresh failed — using last valid snapshot` |
| F10 | RPC disconnected then reconnects | overview, logs | none | The fixture client errors on Snapshot so the frame shows `DAEMON UNREACHABLE` with a stale marker and disabled live actions (not a false online state); scenario activity reports the disconnect/reconnect transition |
| F11 | Long names and errors, Unicode | overview, nodes, logs | `key:2` | Nodes carry very long names, CJK (日本語), flag emoji, combining marks, zero-width and a hostile OSC/CSI payload; the table clips by display width, the sanitizer neutralizes control sequences, and full text is in the detail pane |
| F12 | Manual disconnect | overview | none | `DISCONNECTED (manual)`, desired manual-off, no auto-connect claim; `c Connect` |
| F13 | Traffic not implemented by adapter | overview | none | Explicit `Traffic metrics not supported by this core`; other dashboard sections unaffected |
| F14 | Node disappears while selected | nodes | `key:2` | The headless renderer applies the scenario's second snapshot (the active node removed) so the frame shows 17 nodes with the cursor moved to the nearest surviving row and production selection unchanged |
| F15 | Add/edit form pending or validation error | add-form | `key:a;wait:60;key:tab;wait:30;text:not-a-url;key:enter;key:enter` | Real add form opens, a bounded wait lets Huh take focus, Tab moves to the URL field, the invalid value is typed into the masked URL input, and submit is refused (form stays open, no RPC). Focus remains in the form; safe draft retained; URL stays masked; no token leak |

Scenario data rules:

- F01 uses exactly 18 unique nodes and 2 subscriptions; counts are consistent
  across `PoolSummary`, node rows and detail.
- F05 uses four XHTTP nodes with `eligibility=INCOMPATIBLE/BLOCKED`,
  `load_state=NOT_LOADED`, `compatibility_support=UNKNOWN`,
  `compatibility_reason.code=VERSION_MISMATCH`, `health=UNKNOWN`.
- F06/F07 never mark daemon logs unsupported; core streams carry their own
  availability.
- F09 keeps the previous node count and last-success value while `last_attempt`
  moves forward with a typed error.
- F10 sets `Snapshot.Stale=true`/`RPCOffline=true` and disables live actions;
  reconnect clears it after a fresh snapshot.
- F13 uses `traffic_stream.support=UNSUPPORTED` (not merely stopped).
- F03/F04 use `CheckOutcome` values, not aggregate `HealthState`, for the check
  rows.
- Every scenario includes visible `TEST FIXTURE`.
- Activity history is scenario-specific (`fixtures.ActivityFor`): F01 shows the
  connected-pool events; F05/F06/F07/F10/F12/F14 show their own state changes;
  F08 has none. A scenario never displays another scenario's pool history.

## 6. Input script grammar

The fixture binary applies each scenario's script itself, after the first
snapshot, through the real root key router (`Options.AutoInput`), so a live PTY
capture shows the intended interactive state without the capture tool sending
keys. `kurcl-fixture --list` prints `ID<TAB>name<TAB>script` where `script` is
the stable `kind:value;kind:value` form below; the capture tool records that
string as run metadata.

Steps are applied strictly in order: each step's own command messages (opening
a modal, form init/focus) are processed before the next step. A step that opens
a modal therefore precedes the following keys.

F15 script (exact, stable):

```text
key:a;wait:60;key:tab;wait:30;text:not-a-url;key:enter;key:enter
```

- `key:a` — Subscriptions page opens the real Add subscription form (Huh).
- `wait:60` — bounded wait for the asynchronous Huh form to initialize and take
  focus (the form's focus/blink commands run off the event loop).
- `key:tab` — move focus from the optional Display name field to Source URL.
- `wait:30` — bounded wait for the focus advance to apply before typing.
- `text:not-a-url` — type an invalid value into the masked URL input.
- `key:enter;key:enter` — attempt submit twice; the form validates and refuses
  to advance/close. The modal stays open with the masked draft and no
  AddSubscription RPC is sent.

Each step is applied strictly in order and is separated by a small advance so
the previous step's own command messages (OpenModal, form init/focus) are
processed first. The script is rendered by `kurcl-fixture --list` and must not
hardcode a fake error; it drives the real form through the real key router.



`--input` and `Scenario.Input` use semicolon-separated steps:

```text
key:<name>        send a key: 1..5, tab, shift+tab, esc, enter, q, c, s, t,
                  T, f, o, r, R, a, d, e, space, up, down, /, ?, ctrl+c
type:<text>       type literal text into the focused textinput
resize:<W>x<H>    send tea.WindowSizeMsg
wait:<ms>         deterministic delay for layout settling (not for data)
```

The capture tool normally sends keys itself; `--input` exists for Go tests and
manual reproduction. Inputs never bypass key routing: they are delivered as
`tea.KeyPressMsg` to the same root `Update`.

## 7. Determinism and animation

- `Clock.Now()` is the fixed `KURCL_FIXTURE_CLOCK`; root never calls
  `time.Now` in fixture mode.
- `DisableLiveTicks=true`: no reconnect/traffic/spinner/clock ticks. Spinners
  are rendered static (reduced motion).
- No random data, no wall-clock timestamps in labels, no map-iteration order in
  rendered output. Sort every slice with a stable key (node ID, subscription
  ID, sequence).
- Traffic history is a fixed sample sequence with explicit gaps, never
  zero-filled.
- A fixture captures the same cell grid on repeated runs; the capture tool
  waits for repeated equal grids and fails otherwise.

## 8. Security and redaction

- No UUIDs, proxy URIs, credentials, tokens, private keys, pins or full
  subscription URLs in any fixture, golden, log or screenshot.
- Subscription origins use `.example` hosts (`https://provider.example/…`).
  Endpoints use documentation ranges (`192.0.2.0/24`, `2001:db8::/32`) or
  `example.net`.
- Names and errors may include Unicode and control-sequence injection tests,
  but the sanitizer must neutralize C0/C1/CSI/OSC/DCS/bidi before styling.
- The capture scanner in `scripts/tui_capture/sanitize.py` is a second line of
  defence; the UI must redact and sanitize first.
- Sensitive form buffers are cleared on cancel/success and never appear in
  golden output or call logs.

## 9. Boundaries and tests

Mandatory boundary checks:

1. `cmd/kurctctl` does not import `internal/tui/fixtures` or
   `internal/tui/cmd/fixture` (AST import test).
2. `internal/tui` (production root) does not import `internal/tui/fixtures`.
3. Only `_test.go` files and `internal/tui/cmd/fixture` may import `fixtures`.
4. No environment variable in production `kurctctl` switches to fixture data.
5. The fixture binary builds with `go build ./internal/tui/cmd/fixture` and is
   not part of the install target.

Fixture tests:

- Table-driven `Lookup`/`MustLookup` and scenario validation (screens, sizes,
  required fields, no duplicate IDs).
- Fake client implements `pages.Client` and `pages.ExtendedAPI`; compile-time
  assertion plus call-log tests.
- Golden render for each scenario/screen at the seven sizes, normalized text
  plus semantic style assertions (focus row, active marker, status color/ASCII).
- Geometry: every line fits display width; total height ≤ terminal height;
  footer reachable; modal fits or scrolls; no negative widget size.
- Interaction scripts: `q/c/R/1` typed in a URL/search field does not
  quit/connect/refresh/switch; Tab stays within a page; Esc closes top layer and
  restores focus; `s` on a healthy active node opens a Cancel-default confirm;
  `Enter` never selects production.
- F14 cursor recovery by stable ID; F10 stale/disabled live actions; F15 draft
  retention and secret clearing.

## 10. Capture commands

The screenshot worker owns `scripts/tui-capture`, `tests/visual/` and
`docs/screenshots/`. The UI provides the fixture binary and scenarios.

Headless single-frame render (no TTY required; useful for text goldens and
smoke checks):

```sh
go build -o /tmp/opencode/kurcl-fixture ./internal/tui/cmd/fixture
/tmp/opencode/kurcl-fixture --render-once --fixture-id F01 --screen overview \
  --theme dark --width 120 --height 40
```

Real PTY capture through the fixture binary:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture capture \
  --out docs/screenshots/redesign \
  --label F01-overview-120x40-dark \
  --width 120 --height 40 --theme dark \
  --fixture-id F01 --screen overview \
  --deterministic --require-text 'TEST FIXTURE' \
  --env-mode minimal \
  -- /tmp/opencode/kurcl-fixture
```

Fixture captures are labeled “fixture” in the verification report. A real
daemon capture is separate and must be labeled “real daemon (sanitized)”.

## 11. Change policy

Adding a scenario or step is additive and belongs to the fixture owner. Changing
the activation names, scenario IDs or screen names is a breaking change: update
this document, `docs/redesign/capture-contract.md`, the fixture package and the
screenshot matrix in the same change. Production code must never depend on a
fixture symbol.
