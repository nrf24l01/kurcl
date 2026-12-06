# Kurcl TUI page contract (frozen)

Status: **frozen for parallel page work.** This document is the interface
between the root shell (`internal/tui`) and every feature page. It is
authoritative for Go names/signatures and for ownership boundaries. Visual and
interaction semantics remain in `docs/redesign/DESIGN.md`; wire semantics remain
in `docs/redesign/API-CONTRACT.md`.

Date: 2026-12-06
Client: `kurctctl` (never `curclctl`).
Pinned stack: `charm.land/bubbletea/v2 v2.2.0`,
`charm.land/bubbles/v2 v2.2.2`, `charm.land/lipgloss/v2 v2.1.1`,
`github.com/charmbracelet/x/ansi v0.12.0`, and for complex forms
`charm.land/huh/v2 v2.0.3`.

Compiled contract packages:

```text
internal/tui/viewmodel   immutable projection from kurcl.v1 protobuf
internal/tui/pages       Page/Dep/Modal/FormAdapter/action types
internal/tui/theme       foundation-owned
internal/tui/layout      foundation-owned
internal/tui/components  foundation-owned
internal/tui/keymap      foundation-owned
```

`internal/tui.Client` is a type alias for `pages.Client`. The production entry
point stays:

```go
func tui.Run(ctx context.Context, client tui.Client) error
```

## 1. Import paths

```go
import (
    tea "charm.land/bubbletea/v2"

    "github.com/Technik12345/kurcl/internal/tui/components"
    "github.com/Technik12345/kurcl/internal/tui/keymap"
    "github.com/Technik12345/kurcl/internal/tui/layout"
    "github.com/Technik12345/kurcl/internal/tui/pages"
    "github.com/Technik12345/kurcl/internal/tui/theme"
    "github.com/Technik12345/kurcl/internal/tui/viewmodel"
    "github.com/Technik12345/kurcl/pkg/client"
)
```

Pages may import `api/gen/kurcl/v1` **only** because `pages.Client` signatures
use protobuf request/response types. Page `View` and page state must use
`viewmodel` values, not protobuf messages.

Forbidden in `internal/tui/pages/...` (enforced by `internal/tui/boundary_test.go`
after root replacement):

```text
internal/core            internal/core/mihomo     internal/daemon
internal/storage         internal/selector        internal/healthcheck
internal/supervisor      internal/subscription    internal/rpc
internal/app             modernc.org/sqlite
```

No SQLite, no daemon internals, no Mihomo import, no core config rendering, no
process supervision, no journald shell-out.

## 2. `pages` public types (exact)

```go
package pages

type Clock interface {
    Now() time.Time
}

type RealClock struct{}
func (RealClock) Now() time.Time

type Client interface {
    Snapshot(context.Context) (*kurclv1.GetSnapshotResponse, error)
    Connect(context.Context) (*kurclv1.ConnectResponse, error)
    Disconnect(context.Context) (*kurclv1.DisconnectResponse, error)
    Reconnect(context.Context, string) (*kurclv1.ReconnectResponse, error)

    GetNode(context.Context, string) (*kurclv1.GetNodeResponse, error)
    AddNode(context.Context, string) (*kurclv1.AddNodeResponse, error)
    SelectNode(context.Context, string) (*kurclv1.SelectNodeResponse, error)
    EnableNode(context.Context, string) (*kurclv1.EnableNodeResponse, error)
    DisableNode(context.Context, string) (*kurclv1.DisableNodeResponse, error)
    TestNodes(context.Context, *kurclv1.TestNodesRequest) (client.Stream[*kurclv1.TestEvent], error)

    AddSubscription(context.Context, *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error)
    RemoveSubscription(context.Context, *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error)
    EnableSubscription(context.Context, string) (*kurclv1.EnableSubscriptionResponse, error)
    DisableSubscription(context.Context, string) (*kurclv1.DisableSubscriptionResponse, error)
    RefreshSubscriptions(context.Context, *kurclv1.RefreshSubscriptionsRequest) (client.Stream[*kurclv1.RefreshEvent], error)

    CoreStatus(context.Context) (*kurclv1.GetCoreStatusResponse, error)
    RestartCore(context.Context, bool) (*kurclv1.RestartCoreResponse, error)

    GetConfig(context.Context) (*kurclv1.GetConfigResponse, error)
    ReloadConfig(context.Context, string) (*kurclv1.ReloadConfigResponse, error)

    WatchEvents(context.Context, *kurclv1.WatchEventsRequest) (client.Stream[*kurclv1.Event], error)
    WatchLogs(context.Context, *kurclv1.WatchLogsRequest) (client.Stream[*kurclv1.LogEntry], error)
    WatchTraffic(context.Context, *kurclv1.WatchTrafficRequest) (client.Stream[*kurclv1.TrafficSample], error)
}

type ExtendedAPI interface {
    Client
    EditSubscription(context.Context, *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error)
    CoreDiagnostics(context.Context) (*kurclv1.GetCoreDiagnosticsResponse, error)
}
func AsExtended(Client) (ExtendedAPI, bool)

type Deps struct {
    Client Client
    Clock  Clock
    Theme  theme.Theme
    Keys   keymap.KeyMap
}

type Page interface {
    Init() tea.Cmd
    Update(tea.Msg) (Page, tea.Cmd)
    Resize(rect layout.Rect)
    View(rect layout.Rect) string
    SetSnapshot(viewmodel.Snapshot)
    SetTheme(theme.Theme)
    Focus() keymap.Focus
    SetFocus(keymap.Focus)
    Hints() []keymap.Action
}
```

Rules:

- `View(rect)` must return exactly `rect.W` display cells per line and at most
  `rect.H` lines. Use `components.FitBlock`, `components.Clip`, and
  `components.WrapBlock`; never byte-slice.
- `Resize` is the only place page widgets (Bubbles table/viewport/textinput)
  receive new dimensions. `View` is pure and does not resize or start work.
- `SetSnapshot` is called after every snapshot/stream projection. Copy only the
  fields you need; never mutate the snapshot or retain aliases to its slices.
- `Update` returns `pages.Page` (the receiver) for the interface; concrete page
  methods return the interface value, not their own pointer type.
- `Hints` returns only actions that currently work. Root intersects this with
  the central keymap and uses it for generated help; never return hidden or
  no-op keys.
- `Focus`/`SetFocus` use `keymap.Focus` values: `FocusPrimary`,
  `FocusDetail`, `FocusActions`, `FocusText`. Root restores focus after a modal
  closes.

## 3. Immutable projection (`viewmodel`)

```go
func viewmodel.Project(resp *kurclv1.GetSnapshotResponse, now time.Time) Snapshot
func viewmodel.ProjectNodeDetail(d *kurclv1.NodeDetail, activeID string, now time.Time) NodeDetailView
func viewmodel.ProjectConfig(r *kurclv1.GetConfigResponse) ConfigView
func viewmodel.ProjectLogEntry(e *kurclv1.LogEntry) LogEntryView
func viewmodel.ProjectTrafficSample(s *kurclv1.TrafficSample) TrafficSampleView
func viewmodel.ChecksFor(d NodeDetailView) ChecksView

type Snapshot struct {
    Revision    uint64
    Status      DaemonView
    Pool        PoolView
    Nodes       []NodeView
    Subs        []SubscriptionView
    Checks      ChecksView
    Traffic     TrafficView
    Logs        LogsView
    Config      ConfigView
    Diagnostics DiagnosticsView
    Operations  []OperationView
    Details     map[string]NodeDetailView
    Stale       bool
    RPCOffline  bool
    LastEventAt *time.Time
    CapturedAt  time.Time
}

func (Snapshot) Node(id string) (NodeView, bool)
func (Snapshot) Subscription(id string) (SubscriptionView, bool)
func (Snapshot) Detail(id string) (NodeDetailView, bool)
func (Snapshot) ActiveNodeID() string
func (Snapshot) ActiveNode() (NodeView, bool)
func (Snapshot) Operation(id string) (OperationView, bool)
func (Snapshot) RunningOperations() []OperationView
```

Key view types (full field lists are in
`internal/tui/viewmodel/types.go`; that file is the source of truth):

```go
type DaemonView struct {
    State State; Desired Desired; Core CoreStatusView; Selection SelectionView
    SOCKS5Address string; SOCKS5 SOCKS5View; Uptime time.Duration
    EventSequence uint64; AppVersion, ConfigPath, LastError string
    Revision uint64; RetryPhase string; RetryAt *time.Time; RetryAttempt int32
    Pool PoolView; Operations []OperationView
    TrafficStream, LogStream CapabilityStatusView
    LogHistory LogHistoryView; LogSources []LogSourceView
}

type NodeView struct {
    ID, Name string; Enabled bool
    Protocol Protocol; Transport Transport; Security Security
    Server string; Port uint32; Health Health
    LatencyMS *float64; LastChecked *time.Time
    SourceIDs []string; Active bool; HealthReason string; Warnings []string
    Eligibility Eligibility; EligibilityReason Reason
    LoadState LoadState
    CompatibilitySupport CapabilitySupport; CompatibilityReason Reason
    Tested, Loaded, InPool bool
    CooldownUntil *time.Time
}

type CheckView struct {
    NodeID string; Kind CheckKind; Outcome CheckOutcome
    At *time.Time; Duration time.Duration; LatencyMS *float64
    StatusCode, ExpectedStatus int32; Stale bool
    Failure Reason; ErrorCategory, Target string
    SamplesTotal, SamplesFailed uint32; InProgress bool
}

type ChecksView struct {
    NodeID string; Present bool
    Primary, Fallback, Ping CheckView
    CheckedAt *time.Time
}

type SubscriptionView struct {
    ID, Name, RedactedURL string; Enabled bool
    NodeCount, SharedNodeCount uint32; Revision uint64
    LastAttempt, LastSuccess, NextRefresh *time.Time
    RefreshInterval time.Duration; FetchMode string
    LastError string; LastErrorDetail Reason
}
func (SubscriptionView) ExclusiveNodeCount() uint32

type TrafficView struct {
    Support CapabilitySupport; Availability Availability; Reason Reason
    UpRate, DownRate float64; SessionUp, SessionDown uint64
    ActiveConns uint32; Samples []TrafficSampleView
    Stale, Reset bool; LastSampleAt *time.Time
}

type LogsView struct {
    Stream CapabilityStatusView; History LogHistoryView
    Sources []LogSourceView; Entries []LogEntryView
    Stale bool; LastAt *time.Time
}

type DiagnosticsView struct {
    CoreID, BinaryPath, InstalledVersion, VersionDetectionError, RequiredVersion string
    ProcessState CoreState; VersionCheck CapabilityStatusView
    LastValidationError, LastStartError string
    Capabilities []CapabilityStatusView; Loaded bool
}
```

Semantics the pages must honor:

- `State`, `Desired`, `Health`, `CheckOutcome`, `Eligibility`, `LoadState`,
  `CapabilitySupport`, `Availability`, `OperationState`, `ListenerState` are
  typed strings whose values match the proto enum names without prefixes.
  Switch on them; never parse human messages.
- `NodeView.Active` is derived from `Status.Selection.NodeID` by `Project`.
  Focus/cursor is page state and is never the active marker.
- `NodeView.LatencyMS == nil` renders `—`; never `0 ms`.
- Ineligible/incompatible nodes keep `Health` independent; do not paint them as
  `UNHEALTHY`.
- `ChecksView` is built from `Snapshot.Details[activeNodeID]` via `ChecksFor`.
  If `Present` is false, render `Not tested`/`Loading` as appropriate, not
  failure.
- `TrafficView.Samples` is owned by root (fixed 60s ring, gaps not zeros).
  `Project` only initializes capability/reason fields.
- `LogsView.Entries` is owned by root (bounded ring). `Project` only initializes
  stream/history/source fields.
- `ConfigView`/`DiagnosticsView.Loaded` distinguishes "not fetched yet" from a
  real empty value.
- `Snapshot.Stale`/`RPCOffline` are set by root on stream loss; pages disable
  live-only actions and show a stale marker.

## 4. Root actions (exact `tea.Msg` values pages return)

Pages return these from `Update` (usually inside a `tea.Cmd` or directly).
Root handles them in its single `Update` and performs RPC/stream work only in
`tea.Cmd`.

```go
package pages

type SwitchPage struct{ Page keymap.Page }
type OpenModal struct{ Modal Modal }
type CloseModal struct{}
type Notify struct{ Message, Detail string; Status theme.Status }
type Quit struct{}

type ReloadSnapshot struct{}
type ReloadStreams struct{}
type ReloadConfigView struct{}
type RequestNodeDetail struct{ NodeID string }

type Connect struct{}
type Disconnect struct{}
type Reconnect struct{ NodeID string }
type SelectNode struct{ NodeID string }

type TestNodes struct{ NodeIDs []string; All bool }
type SetNodeEnabled struct{ NodeID string; Enabled bool }
type AddNode struct{ URI string }

type AddSubscription struct {
    URL, Name string; Enabled bool; FetchMode string
    // RefreshInterval is the parsed, validated per-source interval. Zero means
    // "use the daemon default"; root must never substitute a fixed interval.
    RefreshInterval time.Duration
}
type EditSubscription struct {
    ID string
    ExpectedRevision uint64
    Name *string
    URL *string
    ReplaceURL bool
    Enabled *bool
    RefreshInterval *time.Duration
    FetchMode *string
}
type RemoveSubscription struct{ ID string }
type SetSubscriptionEnabled struct{ ID string; Enabled bool }
type RefreshSubscriptions struct{ IDs []string; All bool }

type RestartCore struct{}
type ReloadConfig struct{}

type OpBegin struct { ID, Kind string; EntityIDs []string; Total uint32 }
type OpProgress struct{ ID string; Completed, Total uint32 }
type OpEnd struct{ ID string; Err error }

type MutationResult struct {
    Key, Kind, EntityID, Message string
    Err error
}

type OpenAddSubscription struct{}
type OpenNodeDetail struct{ NodeID string }
type OpenSettingsCategory struct{ Name string }

type OpMessage interface{ OperationID() string }

type AddFormOpener interface{ OpenAddForm() (Modal, tea.Cmd) }
type NodeDetailOpener interface{ OpenNodeDetail(nodeID string) tea.Cmd }
type CategoryOpener interface{ OpenCategory(name string) }
```

Behavior:

- `Connect`, `Disconnect`, `Reconnect`, `SelectNode`, `TestNodes`,
  `RefreshSubscriptions`, `RestartCore`, and config reload are executed by root
  so pending IDs, cancellation and stale-result rejection live in one place.
- `AddNode`, `SetNodeEnabled`, `Add/Edit/Remove/SetSubscriptionEnabled` are
  short mutations. Root executes them, then emits `MutationResult` to every
  page and reloads the snapshot. Pages correlate by their own `Key`.
- `OpBegin/OpProgress/OpEnd` let a page register its own tracked request when it
  calls `Deps.Client` directly. Prefer root actions for streams.
- `OpMessage.OperationID()` on a page result message clears the root pending
  entry.
- `Quit` is TUI-only. It must never send `Disconnect`; `Ctrl+C` and `q` both
  cancel this process's streams only.
- `Notify` is transient; a persistent error stays in page content.

## 5. Ownership

Root owns:

```text
one tea.Program and the single authoritative viewmodel.Snapshot
snapshot request + event/log/traffic stream lifecycle and resync
cancellation contexts, generation counters, reconnect backoff
navigation (current keymap.Page), focus restoration
modal stack (max 2: confirm over form), overlay placement and key routing
pending operations keyed by ID, operation spinner state, notifications
theme detection/selection and keymap construction
layout.Compute on tea.WindowSizeMsg
RPC execution for every root action above
```

Pages own:

```text
Bubbles widgets (table/list/viewport/textinput/spinner/progress) and their
dimensions inside the page body
cursor/selection/focus inside the page, scroll offsets
filter/search/sort menus and drafts
form drafts and field-level validation (including embedded Huh forms)
page-local detail cache only if it does not duplicate Snapshot.Details
pure View composition
```

Pages must not:

```text
import a backend, daemon, storage or core adapter
read/write SQLite or XDG files
make network calls in View or Update (only tea.Cmd)
mutate protobuf snapshots
own a second tea.Program or a stream receiver goroutine
set the active production node as a side effect of cursor movement
```

## 6. Key routing and focus

Root routing order per `tea.KeyPressMsg`:

1. `Ctrl+C` (`ActionForceQuit`): cancel this TUI's contexts and quit. The
   daemon/proxy keep running. This works in every context, including forms.
2. If a modal is open: send the key to the top modal's `Update`. No global or
   background-page binding fires. `Esc` is the modal's cancel; root closes the
   layer when `Modal.Closed()` becomes true and calls `Modal.Reset()`.
3. If the active page reports `Focus() == keymap.FocusText`: printable keys go
   to the page (Bubbles textinput) first. Only `Esc` (cancel), `Ctrl+C` and the
   page's text-key handling are considered; `q`, `c`, `R`, digits and other
   global keys must not fire while typing.
4. Normal mode only:
   - `1`–`5` → `SwitchPage` (Overview, Nodes, Subscriptions, Logs, Settings).
   - `Tab`/`Shift+Tab` → page focus cycle via `Page.SetFocus`; Tab never
     switches top-level pages.
   - `?` → root help modal built from `keymap.FullHelpFor` and the page's
     `Hints()`.
   - `q` → `Quit` (TUI only).
5. Everything else → `Page.Update(msg)`. Pages resolve page actions with
   `Deps.Keys.MatchPage(msg, currentPage)` and never intercept text that a
   focused textinput should receive.

Contract rules:

- `Enter` is `ActionInspect`: it opens details/inspects. It never selects a
  production node.
- `s` (Nodes) requests explicit production selection. If it replaces a healthy
  active node, the page opens a destructive confirm (default Cancel) before
  emitting `SelectNode`.
- `Esc` closes the top layer and restores focus/cursor to the originating
  control (modal → detail → search → normal).
- `R` is page-owned: reconnect on Overview, refresh-all on Subscriptions. They
  must never share a binding.
- `f` is the filter menu; `o` is the Nodes sort menu; `Space` is
  pause/enable; `l` is the Logs level filter.
- Keys with no effect must produce a visible explanation, not be swallowed.

## 7. Modal stack and overlays

```go
type Modal interface {
    Kind() keymap.ModalKind
    Update(tea.Msg) (Modal, tea.Cmd)
    View(width, height int) string
    Resize(width, height int)
    DesiredSize(termW, termH int) (width, height int, fullscreen bool)
    Closed() bool
    Result() tea.Msg
    ReturnFocus() keymap.Focus
    Destructive() bool
    Reset()
}
```

Root behavior:

- Pushes `OpenModal{Modal}`. Max stack depth 2 (a confirm over a form). A
  deeper push is rejected with `Notify`, never silently dropped.
- Records the **origin page** with each pushed modal. On close, focus is
  restored on the origin page, not merely on whatever page is currently active.
- On every resize, recomputes `DesiredSize`, clamps to `termW-4 × termH-4`,
  calls `Modal.Resize`, then `Modal.View`.
- At `termW < 60 || termH < 18` or when the desired size does not fit, renders
  a deterministic full-screen dialog inside the body rect. It never concatenates
  the modal below a full-height screen.
- Centered overlays use Lip Gloss v2 layers via
  `components.RenderOverlay(background, components.Overlay{Content, Rect,
  Fullscreen}, termW, termH)`.
- On close: calls `Reset()` (clear secrets), pops, restores
  `ReturnFocus` on the origin page, then dispatches `Result()` **exactly once**:
  1. a root action (`pages.Connect`, `OpenModal`, ...) is executed by root;
  2. otherwise, if the result is `pages.PageMessage{PageID, Msg}`, it is
     delivered to that page's `Update`;
  3. otherwise it is delivered to the **origin page's** `Update` (for example
     the Logs source/level chooser result).
  Unknown results are never silently discarded, and background keys are never
  routed as part of this dispatch.
- A destructive confirm defaults to Cancel. `Enter` must not confirm a
  destructive action unless the visible default is Confirm; `y` only when the
  dialog shows it.
- A pending request disables the confirm action but keeps Cancel available.
  Canceling a request is not a claim that the daemon canceled an accepted
  operation.

### 7.1 Result delivery ownership (no double delivery)

- `MutationResult` is delivered by **root**: root forwards it to the top modal
  first (so a successful form closes immediately without a keypress), then to
  every page. Pages must not re-forward a `MutationResult` into a modal they
  created; the modal receives it from root. A page may keep a pointer to its
  active form only for state the page renders itself.
- A form ignores results that do not match its kind/entity and ignores results
  after it has closed, so duplicate forwarding cannot double-apply. New code
  must still avoid the duplicate path: root owns modal delivery.
- `Modal.Result()` is dispatched once by root as described above; pages must not
  also act on the same message through a second channel.
- Root executes every command returned by `Page.Update` and `Modal.Update`; a
  page returning `OpenModal` must also return the modal's `Init()` command in
  the same `tea.Cmd` (root batches it). Root does not call `Init()` a second
  time, so forms are not double-initialized.

## 8. Complex forms: Huh v2 adapter contract (binding decision)

The user explicitly requires Huh for complex multi-field forms. Huh v2.0.3 is
accepted. The known `Update(tea.Msg) (huh.Model, tea.Cmd)` signature is **not**
a rejection criterion: a form modal adapts the returned `huh.Model` back to its
concrete type. Do not describe Huh as unsupported.

Ownership:

- Subscriptions worker owns `internal/tui/forms` and the Huh-based Add/Edit
  subscription modals.
- Forms worker adds `charm.land/huh/v2 v2.0.3` to `go.mod`/`go.sum` **exactly
  once** (or root adds it once before hand-off). No competing `go mod tidy` by
  another worker.
- Root does **not** import Huh. Root only sees `pages.Modal`.
- Single-line URL and search fields remain Bubbles `textinput`; Huh is for
  multi-field forms and confirmations where it clearly improves the workflow.

`pages.FormAdapter` is the explicit adapter surface:

```go
type FormAdapter interface {
    Init() tea.Cmd
    Update(tea.Msg) (FormAdapter, tea.Cmd)
    View(width, height int) string
    Valid() bool
    Submit() tea.Msg
    Reset()
}

type FormModal interface {
    Modal
    Form() FormAdapter
    Submit() tea.Msg
}
```

A Huh modal implements `pages.Modal` (and optionally `FormModal`) like this:

```go
func (m *AddFormModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
    if _, ok := msg.(tea.KeyPressMsg); ok {
        // The Huh form owns every key while the modal is open. Root has
        // already excluded Ctrl+C and background routing.
    }
    next, cmd := m.form.Update(msg)
    if f, ok := next.(*huh.Form); ok {
        m.form = f
    }
    if m.form.State == huh.StateCompleted && !m.submitted {
        m.submitted = true
        return m, func() tea.Msg { return m.submitAction() }
    }
    if m.form.State == huh.StateAborted {
        m.closed = true
    }
    return m, cmd
}
```

Rules:

- Exactly one form focus model is active at a time. While a modal is open, root
  suspends the page's focus: page widgets receive no keys and keep their state.
  The Huh form's own focus controller runs inside the modal only.
- No nested `tea.Program`. `huh.Form` is updated as a value through the modal;
  root's program remains the only event loop.
- Root captures all keys while the modal is open and forwards them to
  `Modal.Update`. Background keys are not swallowed silently; they are simply
  not routed.
- On success: the form clears sensitive buffers via `Reset()`, closes, and
  returns the typed action (`AddSubscription`/`EditSubscription`). On cancel:
  `Reset()` runs before close. On recoverable server error: the modal stays
  open, keeps the safe draft, and shows the error; it never logs or echoes the
  URL.
- Edit mode never round-trips the stored URL. The URL field starts empty/masked;
  leaving it untouched sends `replace_url=false`.
- Form drafts are never written to fixtures, screenshots, logs or disk.

## 9. Pending operations and stale results

- Every long-running request has a stable operation ID (daemon-provided when
  available, otherwise a root-local ID for a request that has no server
  operation).
- Root tracks `map[string]OperationView` seeded from `Snapshot.Operations` and
  updated by `TestEvent`/`RefreshEvent`/snapshot revisions. Late events for an
  older operation ID are ignored.
- `ACCEPTED` and `RUNNING` are distinct from `SUCCEEDED`/`FAILED`/`CANCELED`.
  UI cancellation is a request, not an assertion.
- Progress is real `completed/total`; never a timer or synthetic percentage.
  Unknown totals render an indeterminate state, not a fake percent.
- Duplicate destructive actions are disabled while pending; unrelated pages
  remain interactive. There is no single global blocking flag.
- A short mutation uses local pending keyed by entity ID and reconciles on the
  next snapshot revision; it does not require a server operation ID.

## 10. Cross-page actions

`OpenAddSubscription` → root switches to `PageSubscriptions`, asserts
`AddFormOpener`, calls `OpenAddForm`, pushes the modal.
`OpenNodeDetail{NodeID}` → root switches to `PageNodes`, asserts
`NodeDetailOpener`, calls `OpenNodeDetail`.
`OpenSettingsCategory{Name}` → root switches to `PageSettings`, asserts
`CategoryOpener`, calls `OpenCategory`.

Pages may also emit `SwitchPage` directly. The target page must be usable
without a second constructor call.

## 11. Fixtures and production boundary

- `internal/tui/fixtures` and `internal/tui/cmd/fixture` are test/screenshot
  only. `cmd/kurctctl` must never import them; a boundary test enforces it.
- No production env var or flag enables fake data.
- Fixture scenarios use the real root model, real pages, real components and a
  deterministic fake `pages.Client`; they are labeled `TEST FIXTURE` on screen.
- See `docs/redesign/FIXTURE-CONTRACT.md` for exact scenario flags, dimensions
  and input scripts.

## 12. Root integration checklist

1. Build one `theme.Theme` and `keymap.Default()` at startup; pass them through
   `Deps`.
2. On `tea.WindowSizeMsg`, call `layout.Compute(w,h)`; call `Page.Resize` with
   `Layout.Body` (or the page-specific main/detail rect) before `View`.
3. Maintain one `viewmodel.Snapshot`. On snapshot/event/log/traffic messages,
   update it, then call `SetSnapshot` on every page.
4. Render shell regions in order: Header, Tabs, Divider, Body, FooterSeparator,
   Footer. Assert the final block is exactly `w × h`.
5. Route keys in the order in §6. Modal first, text input second, global
   navigation third, page last.
6. Execute root actions in `tea.Cmd`; never block `Update`.
7. On quit, cancel root contexts, close streams, restore the terminal, and send
   no disconnect RPC.
8. Run `go build ./...`, `go test ./internal/tui/...`, `go vet ./...` and the
   golden/geometry tests before changing this contract.

## 13. Change policy

This contract is frozen for the parallel page workers. Additive changes are
allowed only with a matching implementation in `internal/tui/pages` and
`internal/tui/viewmodel` in the same commit. Breaking changes require a note in
`docs/redesign/progress.md` and coordination with the root owner. Do not edit
foundation packages (`theme`, `layout`, `components`, `keymap`) from a page
worker.
