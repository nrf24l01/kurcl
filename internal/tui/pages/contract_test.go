package pages_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

type stubPage struct{}

func (stubPage) Init() tea.Cmd                        { return nil }
func (stubPage) Update(tea.Msg) (pages.Page, tea.Cmd) { return stubPage{}, nil }
func (stubPage) Resize(layout.Rect)                   {}
func (stubPage) View(layout.Rect) string              { return "" }
func (stubPage) SetSnapshot(viewmodel.Snapshot)       {}
func (stubPage) SetTheme(theme.Theme)                 {}
func (stubPage) Focus() keymap.Focus                  { return keymap.FocusPrimary }
func (stubPage) SetFocus(keymap.Focus)                {}
func (stubPage) Hints() []keymap.Action               { return nil }

var _ pages.Page = stubPage{}

type stubModal struct{}

func (stubModal) Kind() keymap.ModalKind                { return keymap.ModalConfirm }
func (stubModal) Update(tea.Msg) (pages.Modal, tea.Cmd) { return stubModal{}, nil }
func (stubModal) View(int, int) string                  { return "" }
func (stubModal) Resize(int, int)                       {}
func (stubModal) DesiredSize(int, int) (int, int, bool) { return 40, 10, false }
func (stubModal) Closed() bool                          { return false }
func (stubModal) Result() tea.Msg                       { return nil }
func (stubModal) ReturnFocus() keymap.Focus             { return keymap.FocusPrimary }
func (stubModal) Destructive() bool                     { return true }
func (stubModal) Reset()                                {}

var _ pages.Modal = stubModal{}

func TestActionTypesAreMessages(t *testing.T) {
	msgs := []tea.Msg{
		pages.SwitchPage{Page: keymap.PageNodes},
		pages.OpenModal{Modal: stubModal{}},
		pages.CloseModal{},
		pages.Notify{Message: "saved"},
		pages.Quit{},
		pages.ReloadSnapshot{},
		pages.ReloadStreams{},
		pages.ReloadConfigView{},
		pages.RequestNodeDetail{NodeID: "node-1"},
		pages.Connect{},
		pages.Disconnect{},
		pages.Reconnect{NodeID: "node-1"},
		pages.SelectNode{NodeID: "node-1"},
		pages.TestNodes{All: true},
		pages.SetNodeEnabled{NodeID: "node-1", Enabled: true},
		pages.AddNode{URI: "vless://example"},
		pages.AddSubscription{URL: "https://provider.example/sub"},
		pages.RemoveSubscription{ID: "sub-1"},
		pages.SetSubscriptionEnabled{ID: "sub-1", Enabled: true},
		pages.RefreshSubscriptions{All: true},
		pages.RestartCore{},
		pages.ReloadConfig{},
		pages.OpBegin{ID: "op-1", Kind: "TEST"},
		pages.OpProgress{ID: "op-1", Completed: 3, Total: 10},
		pages.OpEnd{ID: "op-1"},
		pages.MutationResult{Key: "form-1"},
		pages.OpenAddSubscription{},
		pages.OpenNodeDetail{NodeID: "node-1"},
		pages.OpenSettingsCategory{Name: "core"},
	}
	if len(msgs) == 0 {
		t.Fatal("no messages")
	}
}
