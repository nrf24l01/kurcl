package pages

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
)

// Root actions are typed tea.Msg values pages return from Update. Root handles
// them in Update, executes any RPC/stream work inside tea.Cmd, and updates the
// authoritative snapshot. Pages never mutate root state directly.
//
// All RPC-triggering actions are executed by root so that pending operations,
// cancellation and stale-result rejection are owned in one place.

// SwitchPage requests a top-level page change.
type SwitchPage struct{ Page keymap.Page }

// OpenModal pushes a page-owned modal onto the root modal stack.
type OpenModal struct{ Modal Modal }

// CloseModal pops the top modal layer.
type CloseModal struct{}

// Notify shows a transient notification. It never replaces a persistent error.
type Notify struct {
	Message string
	Detail  string
	Status  theme.Status
}

// Quit closes the TUI only. It must never send Disconnect or stop the daemon.
type Quit struct{}

// ReloadSnapshot requests a fresh GetSnapshot (for example after a mutation).
type ReloadSnapshot struct{}

// ReloadStreams requests a full stream re-establishment and snapshot resync.
type ReloadStreams struct{}

// ReloadConfigView requests GetConfig.
type ReloadConfigView struct{}

// Tick is forwarded by root about once per second while the TUI is visible.
// Pages use it to restart a real-work spinner or refresh age labels. It is not
// emitted in fixture mode.
type Tick struct{}

// RequestNodeDetail requests GetNode for a node; root caches it in
// Snapshot.Details and calls SetSnapshot on every page.
type RequestNodeDetail struct{ NodeID string }

// Connect enables desired connectivity.
type Connect struct{}

// Disconnect disables desired connectivity without stopping the daemon.
type Disconnect struct{}

// Reconnect starts a fresh selection, optionally preferring NodeID.
type Reconnect struct{ NodeID string }

// SelectNode explicitly selects a production node. Movement alone never
// triggers this action.
type SelectNode struct{ NodeID string }

// DiagnoseEndpoint requests a DIRECT endpoint/SNI diagnostic for one stored
// node. It is independent of production selection, proxy health and the core
// lifecycle; root owns the cancellable diagnostic stream.
type DiagnoseEndpoint struct{ NodeID string }

// OpenSettingsEditor opens the root-owned editor for every editable
// configuration setting. It never parses YAML; edits go through the typed
// config.Update RPC and are saved to disk (applied on restart).
type OpenSettingsEditor struct{}

// OpenInstallCore opens the root-owned confirmation that downloads the pinned
// core binary into the user's local bin directory.
type OpenInstallCore struct{}

// InstallMihomo downloads and installs the pinned core binary to Dir (default
// ~/.local/bin). It changes no configuration and does not restart the daemon.
type InstallMihomo struct{ Dir string }

// OpenRoutingMode opens the root-owned live routing mode/pin dialog. It is a
// typed action, not a hidden key handler; root captures the snapshot generation
// and performs any apply asynchronously through the optional RoutingAPI.
type OpenRoutingMode struct{}

// TestNodes starts a probe operation. All=true means every eligible node; the
// operation never changes production selection.
type TestNodes struct {
	NodeIDs []string
	All     bool
}

// SetNodeEnabled enables or disables an administrative node.
type SetNodeEnabled struct {
	NodeID  string
	Enabled bool
}

// AddNode imports one proxy URI.
type AddNode struct{ URI string }

// AddSubscription creates a subscription. Enabled/FetchMode carry the form
// values; Name is optional.
type AddSubscription struct {
	URL       string
	Name      string
	Enabled   bool
	FetchMode string
	// RefreshInterval is the parsed, validated per-source interval from the
	// form. Zero means "use the daemon default"; root must never substitute a
	// fixed interval of its own.
	RefreshInterval time.Duration
}

// EditSubscription applies a typed edit. Nil optional fields mean "unchanged".
// ReplaceURL=false keeps the server-side secret and ignores URL.
type EditSubscription struct {
	ID               string
	ExpectedRevision uint64
	Name             *string
	URL              *string
	ReplaceURL       bool
	Enabled          *bool
	RefreshInterval  *time.Duration
	FetchMode        *string
}

// RemoveSubscription removes a source while keeping manual nodes.
type RemoveSubscription struct{ ID string }

// SetSubscriptionEnabled enables or disables a source.
type SetSubscriptionEnabled struct {
	ID      string
	Enabled bool
}

// RefreshSubscriptions refreshes the given sources, or all when All is true.
type RefreshSubscriptions struct {
	IDs []string
	All bool
}

// RestartCore restarts the core and restores connectivity.
type RestartCore struct{}

// ReloadConfig validates/reloads the on-disk config (read-only in this release).
type ReloadConfig struct{ Confirm bool }

// OpBegin registers a tracked operation with root. ID must be stable and unique
// for the request; EntityIDs identify affected rows. Total is a real counter
// when known, never a synthetic percentage.
type OpBegin struct {
	ID        string
	Kind      string
	EntityIDs []string
	Total     uint32
}

// OpProgress updates a tracked operation with real completed/total counters.
type OpProgress struct {
	ID        string
	Completed uint32
	Total     uint32
}

// OpEnd completes a tracked operation. Root clears the pending entry and shows
// a notification when Err is non-nil.
type OpEnd struct {
	ID  string
	Err error
}

// MutationResult is delivered by root to the page that owns a short mutation
// (add/edit/remove subscription, add/enable/disable node). Key is the caller's
// correlation key; pages ignore results for other keys. Root forwards this
// message to every page's Update.
type MutationResult struct {
	Key      string
	Kind     string
	EntityID string
	Message  string
	Err      error
}

// OpenAddSubscription asks root to switch to Subscriptions and open its real
// add form. Used by Overview on first run.
type OpenAddSubscription struct{}

// OpenNodeDetail asks root to switch to Nodes and open the detail pane for a
// node. Used by Overview failure actions.
type OpenNodeDetail struct{ NodeID string }

// OpenSettingsCategory asks root to switch to Settings and select a category.
type OpenSettingsCategory struct{ Name string }

// Optional page capabilities. Root type-asserts the target page and uses these
// when it services cross-page actions such as OpenAddSubscription.

// AddFormOpener is implemented by the Subscriptions page.
type AddFormOpener interface {
	// OpenAddForm returns a modal ready to push and its startup command.
	OpenAddForm() (Modal, tea.Cmd)
}

// NodeDetailOpener is implemented by the Nodes page.
type NodeDetailOpener interface {
	// OpenNodeDetail selects the node and opens the detail pane.
	OpenNodeDetail(nodeID string) tea.Cmd
}

// CategoryOpener is implemented by the Settings page.
type CategoryOpener interface {
	// OpenCategory selects a settings category.
	OpenCategory(name string)
}
