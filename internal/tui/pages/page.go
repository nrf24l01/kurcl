// Package pages defines the frozen contract between the root shell and the
// feature pages (Overview, Nodes, Subscriptions, Logs, Settings).
//
// Root owns the authoritative snapshot, session/stream lifecycle, navigation,
// the modal stack and pending operations keyed by ID. Pages own their widgets,
// cursor, scroll offsets, filter/sort drafts and form drafts, and render pure
// views from viewmodel.Snapshot.
//
// The contract is intentionally small and stable so independent page workers
// can implement pages without editing root.
package pages

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
	"github.com/nrf24l01/kurcl/pkg/client"
)

// Clock is the deterministic time source. Production uses RealClock; fixtures
// use a fixed clock.
type Clock interface {
	Now() time.Time
}

// RealClock is the production clock.
type RealClock struct{}

// Now returns the wall-clock time.
func (RealClock) Now() time.Time { return time.Now() }

// Client is the typed RPC surface pages may use for single-request mutations.
// Long-running streams and test/refresh operations are owned by root; pages
// request them with the action messages in actions.go.
//
// The signatures mirror pkg/client.API so *client.Client satisfies this
// interface without an adapter.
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
	ReloadConfig(context.Context, string, bool) (*kurclv1.ReloadConfigResponse, error)
	UpdateConfig(context.Context, uint64, []*kurclv1.ConfigFieldUpdate) (*kurclv1.UpdateConfigResponse, error)

	WatchEvents(context.Context, *kurclv1.WatchEventsRequest) (client.Stream[*kurclv1.Event], error)
	WatchLogs(context.Context, *kurclv1.WatchLogsRequest) (client.Stream[*kurclv1.LogEntry], error)
	WatchTraffic(context.Context, *kurclv1.WatchTrafficRequest) (client.Stream[*kurclv1.TrafficSample], error)
}

// ExtendedAPI is the optional API surface added by the API worker. It is kept
// optional so existing fakes that implement only Client still compile. Use
// AsExtended to feature-detect it.
type ExtendedAPI interface {
	Client
	EditSubscription(context.Context, *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error)
	CoreDiagnostics(context.Context) (*kurclv1.GetCoreDiagnosticsResponse, error)
}

// AsExtended feature-detects the extended API.
func AsExtended(c Client) (ExtendedAPI, bool) {
	e, ok := c.(ExtendedAPI)
	return e, ok
}

// Deps is the immutable dependency bundle passed to every page constructor.
// Root builds it once; pages must not mutate it.
type Deps struct {
	Client Client
	Clock  Clock
	Theme  theme.Theme
	Keys   keymap.KeyMap
}

// Page is the root-facing page contract.
//
// View must return exactly rect.W x rect.H display cells (root measures it).
// SetSnapshot must not retain a pointer to the slice or mutate it; pages copy
// only what they need and treat the snapshot as read-only.
type Page interface {
	// Init returns the page's startup commands (for example a detail request).
	Init() tea.Cmd
	// Update handles messages routed to this page and returns the next page
	// value plus commands. Root forwards every non-global message here.
	Update(tea.Msg) (Page, tea.Cmd)
	// Resize updates page-owned widget dimensions. Root calls it on every
	// tea.WindowSizeMsg and whenever the body geometry changes. Pages must not
	// resize widgets inside View.
	Resize(rect layout.Rect)
	// View renders the page body inside rect. It is pure.
	View(rect layout.Rect) string
	// SetSnapshot replaces the immutable projection.
	SetSnapshot(viewmodel.Snapshot)
	// SetTheme updates the theme (background detection or user preference).
	SetTheme(theme.Theme)
	// Focus reports the currently focused region.
	Focus() keymap.Focus
	// SetFocus sets focus (root restores it after a modal closes).
	SetFocus(keymap.Focus)
	// Hints returns the page-owned actions currently enabled. Root passes this
	// through keymap.HintsFor/FullHelpFor to generate contextual help.
	Hints() []keymap.Action
}

// Modal is a page-owned modal layer hosted by root. Root owns placement and key
// routing; the modal owns its content, draft and pending state.
//
// Rules:
//   - Root sends every key except Ctrl+C to Modal.Update while the modal is
//     open. Background widgets do not receive keys.
//   - The modal returns a full-screen or centered content block; root clamps
//     DesiredSize to the terminal and centers it with Lip Gloss layers.
//   - Cancel is the default focus for destructive confirms.
//   - Reset must clear sensitive buffers (URLs, tokens) on cancel and success.
//   - A modal must never start a nested tea.Program.
type Modal interface {
	// Kind identifies the layer for keymap dispatch and help.
	Kind() keymap.ModalKind
	// Update handles all non-emergency input while the modal is open.
	Update(tea.Msg) (Modal, tea.Cmd)
	// View renders the modal content at the exact width/height cells.
	View(width, height int) string
	// Resize updates form/widget dimensions. Root calls it before View when the
	// terminal or clamped modal size changes. It must not perform I/O.
	Resize(width, height int)
	// DesiredSize returns the preferred content size. Root clamps it and falls
	// back to full-screen below 60x18 or when it does not fit.
	DesiredSize(termW, termH int) (width, height int, fullscreen bool)
	// Closed reports whether the modal has finished.
	Closed() bool
	// Result is emitted once when the modal closes; may be nil.
	Result() tea.Msg
	// ReturnFocus is the focus root restores on close.
	ReturnFocus() keymap.Focus
	// Destructive marks a confirm whose default action is Cancel.
	Destructive() bool
	// Reset clears sensitive draft buffers.
	Reset()
}

// FormAdapter adapts a multi-field form (including an embedded Huh v2 form) to
// the modal host without a nested Bubble Tea program.
//
// Huh v2's Update returns huh.Model, not tea.Model. The form modal MUST adapt
// that value back to its concrete type inside its own Update:
//
//	next, cmd := m.huh.Update(msg)
//	if f, ok := next.(*huh.Form); ok {
//	    m.huh = f
//	}
//	return m, cmd
//
// Root never imports Huh and never calls huh APIs directly. It only sees Modal.
type FormAdapter interface {
	// Init returns the form's startup command (focus/blink). Root batches it
	// into the program on push.
	Init() tea.Cmd
	// Update forwards one message and returns the next adapter.
	Update(tea.Msg) (FormAdapter, tea.Cmd)
	// View renders the form at the exact content size.
	View(width, height int) string
	// Valid reports whether all fields satisfy validation.
	Valid() bool
	// Submit returns the typed root action (for example AddSubscription) after
	// successful validation, or nil while invalid.
	Submit() tea.Msg
	// Reset clears sensitive fields.
	Reset()
}

// FormModal is the optional interface a Huh-based page modal may implement. It
// lets the owning page drive the embedded form while root treats it as a plain
// Modal.
type FormModal interface {
	Modal
	Form() FormAdapter
	Submit() tea.Msg
}

// OpMessage is implemented by page result messages that complete a tracked
// operation. Root clears the pending entry keyed by OperationID.
type OpMessage interface {
	OperationID() string
}

// PageMessage wraps a page-owned message that a modal returns through
// Modal.Result. Root routes it to the page identified by PageID (the keymap
// Page ordinal) exactly once. Pages should use this when a modal result is not
// a root action; root otherwise falls back to the modal's origin page.
type PageMessage struct {
	PageID int
	Msg    tea.Msg
}

// LayoutAware is an optional page capability. Root calls SetLayout on every
// resize before Resize/View so a page can use the shell's computed Main/Detail
// rectangles instead of recomputing terminal geometry. Pages that do not need
// the split can ignore it.
type LayoutAware interface {
	SetLayout(layout.Layout)
}

// SnapshotAware is an optional capability for a modal that needs the latest
// projection (for example a form recovering from a revision conflict). Root
// forwards the snapshot after every successful reload without overwriting the
// user's draft.
type SnapshotAware interface {
	SetSnapshot(viewmodel.Snapshot)
}

// ThemeAware is an optional capability for a modal that must follow a theme
// change while it is open.
type ThemeAware interface {
	SetTheme(theme.Theme)
}

// SnapshotCommands is an optional page capability. After root replaces the
// snapshot it calls AfterSnapshot on the active page and batches the returned
// command. Pages use it to request data they need for the current view (for
// example the selected node detail) without starting I/O from SetSnapshot.
type SnapshotCommands interface {
	AfterSnapshot() tea.Cmd
}

// Compile-time integration check: the shared client satisfies the page
// contract without an adapter.
var _ Client = (*client.Client)(nil)

// FrameSeed is implemented by the deterministic fixture client so a headless
// single-frame render can include the stream-derived state a settled live
// session would show, without executing blocking stream commands.
type FrameSeed interface {
	SeedFrame() FrameSeedData
}

// FrameSeedData is fixture-only projection data. Production never implements
// this interface.
type FrameSeedData struct {
	Logs        []viewmodel.LogEntryView
	Traffic     []viewmodel.TrafficSampleView
	Activity    []viewmodel.ActivityView
	Details     map[string]viewmodel.NodeDetailView
	SessionUp   uint64
	SessionDown uint64
}
