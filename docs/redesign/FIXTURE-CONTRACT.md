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

### 2.1 Live transition control (F10/F14 only)

F10 and F14 are stateful. Their state changes only through the dedicated fixture
launcher's `SIGUSR1` handler; there is no environment variable, scripted key,
wall-clock timer or production API for it.

- **F10 — exactly two signals.** The initial phase is **online** (a normal
  connected snapshot). Signal 1 closes the current event stream and makes
  `Snapshot`/`WatchEvents` return a real client error; the root marks cached
  state stale, shows `DAEMON UNREACHABLE`, disables live actions and runs its
  normal reconnect loop. Signal 2 restores ordinary client responses so the
  root's reconnect performs a fresh resnapshot and returns to `CONNECTED`.
  Further signals are no-ops.
- **F14 — exactly one signal.** The initial 18-node pool renders normally.
  Signal 1 removes the active node and emits a typed `NodesChanged` event on the
  already-open event stream, so the real root event handler requests a
  resnapshot (17 nodes), restores the cursor by stable ID and never calls
  `SelectNode`. Further signals are no-ops.

The fixture binary installs `SIGUSR1` handling only in its live (non
`--render-once`) path and stops/joins that goroutine when its context is
cancelled. `os/signal`/`SIGUSR1` must not appear in the production
`kurctctl` TUI path; a boundary test enforces that only
`internal/tui/cmd/fixture` mentions `SIGUSR1`.

The capture tool must send `SIGUSR1` only to the PTY child whose environment
proves `KURCL_FIXTURE=1` and whose ID is `F10`/`F14`, then wait for the
corresponding visible state (`CONNECTED` → `DAEMON UNREACHABLE`/stale →
`CONNECTED`; or `Nodes (18)` → `Nodes (17)` with the cursor on the nearest row)
before taking each phase screenshot. It must not sleep-and-assume, and it must
not fabricate a before/after frame from separate processes.

Headless `--render-once` deliberately applies one explicit fixture phase
advance through `Client.AdvanceScenario()` and then asks the same client for a
fresh snapshot. It does not loop over a snapshot call count and does not
synthesize rendered state: F10's frame shows the real client error path and
F14's frame shows the 17-node post-removal snapshot.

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
    // DisableLiveTicks turns off reconnect/traffic/spinner/clock ticks for a
    // headless single frame. The live PTY fixture launcher leaves it false so
    // F10's real reconnect loop runs.
    DisableLiveTicks bool
    InitialStale     bool // optional test-only offline first frame; F10 itself starts online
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

type Phase string

const (
    PhaseInitial     Phase = "initial"
    PhaseOnline      Phase = "online"       // F10 before the disconnect
    PhaseOffline     Phase = "offline"      // F10 while Snapshot/events fail
    PhaseRecovered   Phase = "recovered"    // F10 after recovery
    PhaseNodeRemoved Phase = "node-removed" // F14 after the active node disappears
)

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
    Phases        []Phase         // initial phase + one entry per fixture signal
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

// Phase reports the current fixture phase under the client lock.
func (c *Client) Phase() Phase
// AdvanceScenario moves to the next declared phase. It returns false for
// immutable scenarios and after the final phase, so repeated signals never
// remove extra nodes or re-open streams. Snapshot reflects the phase, never a
// count of reads.
func (c *Client) AdvanceScenario() bool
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
| F05 | Four VLESS/XHTTP nodes imported, none loadable | overview, nodes, settings-diagnostics | `key:2` | `4 imported · 0 eligible · 0 loaded · 0 incompatible · 4 untested`; each node is `BLOCKED`/`NOT_LOADED` with a typed `VERSION_MISMATCH` reason; no fabricated ping |
| F06 | Core stopped, daemon alive | overview, logs, settings-diagnostics | `key:4` for logs | Daemon logs visible; core traffic `unavailable — core not running` (not unsupported); core logs reason separate |
| F07 | Core missing/invalid version | overview, settings-diagnostics | `key:5` | Actual binary path / installed version / detection error / required version / version-check state; route to diagnostics |
| F08 | No subscriptions | overview, subscriptions, add-form | `key:3;key:a` | First-run add affordance; real add form opens; masked URL |
| F09 | Refresh failed, old snapshot valid | overview, subscriptions | `key:3` | Prior count preserved; last attempt/error and last success; `Refresh failed — using last valid snapshot` |
| F10 | RPC disconnected then reconnects | overview, logs | none (fixture `SIGUSR1` ×2) | Starts online (`CONNECTED`); signal 1 produces a real client error, so the frame shows `DAEMON UNREACHABLE`, stale cached state and disabled live actions; signal 2 lets the root's real reconnect/resnapshot return to `CONNECTED` |
| F11 | Long names and errors, Unicode | overview, nodes, logs | `key:2` | Nodes carry very long names, CJK (日本語), flag emoji, combining marks, zero-width and a hostile OSC/CSI payload; the table clips by display width, the sanitizer neutralizes control sequences, and full text is in the detail pane |
| F12 | Manual disconnect | overview | none | `DISCONNECTED (manual)`, desired manual-off, no auto-connect claim; `c Connect` |
| F13 | Traffic not implemented by adapter | overview | none | Explicit `Traffic metrics not supported by this core`; other dashboard sections unaffected |
| F14 | Node disappears while selected | nodes | none (fixture `SIGUSR1` ×1) | Starts at `Nodes (18)` with the active node focused; signal 1 emits a typed `NodesChanged`, the real root resnapshots to `Nodes (17)`, the cursor moves to the nearest surviving row and no `SelectNode` RPC is sent; further signals are no-ops |
| F15 | Add/edit form pending or validation error | add-form | `key:a;wait:60;key:tab;wait:30;text:not-a-url;key:enter;key:enter` | Real add form opens, focus advances to the masked URL field, an invalid value is typed, and submit is refused (form stays open, no RPC). Focus remains in the form; safe draft retained; URL stays masked; no token leak. At 40×12 the one-row `TEST FIXTURE` banner stays visible and the form is inset into the remaining 11 rows |

Scenario data rules:

- F01 uses exactly 18 unique nodes and 2 subscriptions; counts are consistent
  across `PoolSummary`, node rows and detail.
- F05 uses four XHTTP nodes with `eligibility=BLOCKED`,
  `load_state=NOT_LOADED`, `compatibility_support=UNKNOWN`,
  `compatibility_reason.code=VERSION_MISMATCH`, `health=UNKNOWN` and
  `tested=false`. `PoolSummary.Incompatible` counts only an explicit
  `NODE_ELIGIBILITY_INCOMPATIBLE`; blocked version nodes are therefore
  `4 imported · 0 eligible · 0 incompatible · 4 untested`, not a false
  incompatible count. Production daemon classification is authoritative and is
  not changed by the fixture.
- F06/F07 never mark daemon logs unsupported; core streams carry their own
  availability.
- F09 keeps the previous node count and last-success value while `last_attempt`
  moves forward with a typed error.
- F10 starts online and only signal 1 sets the root's `Stale`/`RPCOffline` state
  through a real client error; signal 2 clears it through a real fresh snapshot.
  The client keeps failing for every read while offline, so the capture cannot
  pass by advancing a read counter.
- F14's 17-node snapshot is served only in the `node-removed` phase. The removal
  is delivered as a typed `NodesChanged` event on the live stream; headless
  rendering explicitly advances the same phase and re-snapshots.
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

### 6.1 Fullscreen modal banner at 40×12

The frozen capture contract requires `TEST FIXTURE` to be visible in the real
terminal at every size, including when a narrow/short terminal forces a
fullscreen modal (F15). The root therefore reserves exactly one top row for a
non-empty `Options.Banner`, renders the sanitized banner there, and gives the
modal the remaining `height-1` rows (11 at 40×12). This applies only when a
banner is configured (fixture/test); ordinary production `kurctctl` leaves
`Options.Banner` empty and keeps the existing full-screen modal layout
byte-for-byte. The capture check is not relaxed: the banner must be present in
the captured cell grid while the masked URL, validation message and Cancel
button remain reachable.

## 7. Determinism and animation

- `Clock.Now()` is the fixed `KURCL_FIXTURE_CLOCK`; root never calls
  `time.Now` in fixture mode.
- `DisableLiveTicks=true`: no reconnect/traffic/spinner/clock ticks for a
  headless frame. The live fixture launcher keeps it false: F10 must exercise
  the root's real reconnect/resnapshot logic, not a forced frame. Decorative
  motion still respects reduced motion.
- Deterministic transition fixtures never use wall-clock timers to change
  state. State changes only from `SIGUSR1` or a real client response/event.
- Fixture event streams are bounded (64 queued events, oldest dropped) and
  context-cancellable. `AdvanceScenario` and the `SIGUSR1` goroutine are
  thread-safe; the goroutine exits on the launcher context and leaves no
  orphaned process or stream.
- Snapshot results are phase-derived, never read-count-derived. Re-reading the
  same phase returns the same snapshot; offline phase returns the same client
  error every time.
- No random data, no wall-clock timestamps in labels, no map-iteration order in
  rendered output. Sort every slice with a stable key (node ID, subscription
  ID, sequence).
- Traffic history is a fixed sample sequence with explicit gaps, never
  zero-filled.
- A fixture captures the same cell grid on repeated runs; the capture tool
  waits for repeated equal grids and fails otherwise. For a transition it also
  waits for the expected visible phase after each signal.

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
6. `SIGUSR1` is referenced only by `internal/tui/cmd/fixture`; production
   `kurctctl` has no fixture phase signal handler. A boundary test enforces
   this, while the existing SIGINT/SIGTERM handling remains production code.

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
- F14 cursor recovery by stable ID with no `SelectNode` RPC; F10 stale/offline
  and recovered snapshots through real client errors; thread-safe
  `AdvanceScenario` under `-race`; bounded/context-cancelled event streams;
  F15 draft retention, masked URL and secret clearing.
- Tiny 40×12 fullscreen modal: one banner row, 11 modal rows, bounds hold,
  Esc cancels the form and Ctrl+C quits globally; no relaxed capture check.
- F05 pool counts: blocked version nodes are `0 incompatible / 4 untested`;
  every node carries `VERSION_MISMATCH`.
- Nodes detail check reason styling follows the check outcome: a
  `PRIMARY_SUCCEEDED` reason for `NOT_NEEDED` is neutral/muted, an actual
  `FAIL` reason is danger, and no-color output has no ANSI.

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

For F10/F14 the capture tool starts the fixture binary once, sends `SIGUSR1`
to that exact PTY child (only when `KURCL_FIXTURE=1` and the ID is F10/F14),
waits for the expected visible phase, and captures the same process. F10 uses
two signals (`online → offline → recovered`); F14 uses one (`18 → 17 nodes`).
The capture tool owns the concrete script/flags; this document freezes the
launcher signal and visible-state contract. Never combine frames from separate
processes or relaunch the fixture to fake a recovery/removal.

## 11. Change policy

Adding a scenario or step is additive and belongs to the fixture owner. Changing
the activation names, scenario IDs or screen names is a breaking change: update
this document, `docs/redesign/capture-contract.md`, the fixture package and the
screenshot matrix in the same change. Production code must never depend on a
fixture symbol.
