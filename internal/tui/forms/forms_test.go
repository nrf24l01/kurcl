package forms

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/charmbracelet/x/ansi"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
	"github.com/nrf24l01/kurcl/pkg/client"
)

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

func testDeps() pages.Deps {
	return pages.Deps{
		Client: baseClient{},
		Clock:  fixedClock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		Theme:  theme.DarkTheme(),
		Keys:   keymap.Default(),
	}
}

// baseClient implements pages.Client by embedding the interface (nil); these
// tests never perform RPC. It deliberately does not implement ExtendedAPI.
type baseClient struct{ pages.Client }

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEsc}
	case "ctrl+r":
		return tea.KeyPressMsg{Code: 'r', Mod: 4}
	case "ctrl+l":
		return tea.KeyPressMsg{Code: 'l', Mod: 4}
	default:
		r := []rune(s)[0]
		return tea.KeyPressMsg{Code: r, Text: s}
	}
}

func TestAddFormMasksAndRevealsURLThroughCurrentFocusedField(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	_ = m.Init()
	m.Resize(72, 24)

	// Move from the name field to the URL field.
	focusURL(t, m)
	send(t, m, tea.PasteMsg{Content: "https://user:pass@example.test/sub?x=1+2"})
	if got, want := m.url, "https://user:pass@example.test/sub?x=1+2"; got != want {
		t.Fatalf("pasted URL = %q, want %q", got, want)
	}

	masked := m.View(72, 24)
	if strings.Contains(masked, "pass@example.test") {
		t.Fatalf("masked form leaked the URL credential:\n%s", masked)
	}
	if !strings.Contains(masked, "*") {
		t.Fatalf("masked form did not render a mask:\n%s", masked)
	}

	send(t, m, key("ctrl+r"))
	revealed := m.View(72, 24)
	if !strings.Contains(revealed, "pass@example.test") {
		t.Fatalf("Ctrl+R did not reveal the focused URL:\n%s", revealed)
	}

	send(t, m, key("ctrl+r"))
	if again := m.View(72, 24); strings.Contains(again, "pass@example.test") {
		t.Fatalf("second Ctrl+R did not hide the URL:\n%s", again)
	}
}

func TestBracketedPastePreservesPercentAndPlus(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.Resize(72, 24)
	focusURL(t, m)
	raw := "https://u:p%2Bx@example.test/a+b?q=1+2&z=%20"
	send(t, m, tea.PasteMsg{Content: raw})
	if m.url != raw {
		t.Fatalf("paste normalized URL: got %q, want %q", m.url, raw)
	}
}

func TestAddSubmitReturnsTypedActionAndDoesNotCloseLocally(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.name = "Personal"
	m.url = "https://provider.example/sub"
	action, ok := m.Submit().(pages.AddSubscription)
	if !ok {
		t.Fatalf("Submit returned %T, want pages.AddSubscription", m.Submit())
	}
	if action.URL != "https://provider.example/sub" || action.Name != "Personal" || !action.Enabled || action.FetchMode != "direct" {
		t.Fatalf("unexpected add action: %+v", action)
	}
	if m.Closed() {
		t.Fatal("form closed on local submit before the RPC result")
	}
}

func TestInvalidURLDoesNotSubmit(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.url = "not-a-url"
	if got := m.Submit(); got != nil {
		t.Fatalf("invalid URL submitted: %T", got)
	}
	m.url = "https://"
	if got := m.Submit(); got != nil {
		t.Fatalf("URL without host submitted: %T", got)
	}
	m.url = "https://ok.example/a\nb"
	if got := m.Submit(); got != nil {
		t.Fatalf("multiline URL submitted: %T", got)
	}
}

func TestEditKeepsServerSecretUnlessReplaced(t *testing.T) {
	sub := viewmodel.SubscriptionView{
		ID: "sub-1", Name: "Personal", Enabled: true, Revision: 7,
		RefreshInterval: 6 * time.Hour, FetchMode: "direct", NodeCount: 12,
	}
	m := NewEditSubscription(testDeps(), sub, SubscriptionOptions{})
	if got := m.Submit(); got != nil {
		t.Fatalf("no-op edit submitted %T, want nil", got)
	}

	// Change one non-secret field: the untouched URL must still retain the
	// server secret (ReplaceURL=false, URL=nil).
	m.name = "Personal renamed"
	action, ok := m.Submit().(pages.EditSubscription)
	if !ok {
		t.Fatalf("Submit returned %T, want pages.EditSubscription", m.Submit())
	}
	if action.ID != "sub-1" || action.ExpectedRevision != 7 {
		t.Fatalf("bad identity: %+v", action)
	}
	if action.ReplaceURL || action.URL != nil {
		t.Fatalf("unchanged URL must retain the server secret: %+v", action)
	}
	if action.Name == nil || *action.Name != "Personal renamed" {
		t.Fatalf("edited name missing: %+v", action)
	}
	if action.Enabled != nil || action.RefreshInterval != nil || action.FetchMode != nil {
		t.Fatalf("unchanged fields must be nil: %+v", action)
	}

	m.url = "https://new.example/sub"
	replaced := m.Submit().(pages.EditSubscription)
	if !replaced.ReplaceURL || replaced.URL == nil || *replaced.URL != "https://new.example/sub" {
		t.Fatalf("explicit replacement not represented: %+v", replaced)
	}
}

func TestFormRetainsUntilMatchingMutationResult(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.url = "https://provider.example/sub"
	m.submitted = true
	m.pending = true

	// Duplicate submit key while pending must not close the form.
	send(t, m, key("enter"))
	if m.Closed() {
		t.Fatal("form closed while a mutation was pending")
	}

	// An unrelated mutation is ignored.
	send(t, m, pages.MutationResult{Kind: "subscription.remove", EntityID: "other"})
	if m.Closed() {
		t.Fatal("form closed on an unrelated mutation result")
	}

	send(t, m, pages.MutationResult{Kind: "subscription.add", EntityID: "sub-9"})
	if !m.Closed() {
		t.Fatal("form did not close after a successful matching mutation")
	}
	if m.url != "" || m.name != "" {
		t.Fatalf("sensitive buffers not cleared on success: %q %q", m.name, m.url)
	}
}

func TestServerErrorKeepsDraftAndCanRetry(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.name = "Draft"
	m.url = "https://provider.example/secret?token=abc"
	m.submitted = true
	m.pending = true

	send(t, m, pages.MutationResult{Kind: "subscription.add", Err: errors.New("provider rejected the URL")})
	if m.Closed() {
		t.Fatal("form closed on recoverable server error")
	}
	if m.name != "Draft" || m.url != "https://provider.example/secret?token=abc" {
		t.Fatalf("draft not retained: %q %q", m.name, m.url)
	}
	if !strings.Contains(m.View(72, 24), "provider rejected") {
		t.Fatalf("server error not rendered:\n%s", m.View(72, 24))
	}
	if got := m.Submit(); got == nil {
		t.Fatal("form cannot be retried after rebuild")
	}
}

func TestRevisionConflictKeepsOldBaselineAndBlocksOverwrite(t *testing.T) {
	sub := viewmodel.SubscriptionView{ID: "sub-1", Name: "Old", Enabled: true, Revision: 3, RefreshInterval: 6 * time.Hour, FetchMode: "direct"}
	m := NewEditSubscription(testDeps(), sub, SubscriptionOptions{})
	m.name = "My draft"
	m.url = "https://new.example/sub"
	m.submitted = true
	m.pending = true

	_, gotCmd := m.Update(pages.MutationResult{
		Kind: "subscription.edit", EntityID: "sub-1",
		Err: &client.RPCError{Code: kurclv1.ErrorCode_ERROR_CODE_REVISION_CONFLICT, Message: "stale revision"},
	})
	if m.Closed() {
		t.Fatal("conflict closed the form")
	}
	if m.name != "My draft" || m.url != "https://new.example/sub" {
		t.Fatalf("draft overwritten on conflict: %q %q", m.name, m.url)
	}
	if m.baseRevision != 3 {
		t.Fatalf("conflict auto-adopted revision %d, want 3", m.baseRevision)
	}
	if m.Submit() != nil {
		t.Fatal("conflicted draft submitted without an explicit reload")
	}
	if !cmdContains(gotCmd, func(msg tea.Msg) bool { _, ok := msg.(pages.ReloadSnapshot); return ok }) {
		t.Fatalf("conflict cmd did not request snapshot reload")
	}

	// A fresh snapshot with newer Name/Enabled/FetchMode must not rebase the
	// dirty draft or enable a submit that would overwrite those newer fields.
	m.SetSnapshot(viewmodel.Snapshot{Subs: []viewmodel.SubscriptionView{{
		ID: "sub-1", Revision: 4, Name: "New", Enabled: false,
		RefreshInterval: 6 * time.Hour, FetchMode: "proxy",
	}}})
	if m.baseRevision != 3 || m.baseName != "Old" || !m.baseEnabled || m.baseFetch != "direct" {
		t.Fatalf("snapshot auto-rebased baseline: rev=%d name=%q enabled=%v fetch=%q", m.baseRevision, m.baseName, m.baseEnabled, m.baseFetch)
	}
	if m.Submit() != nil {
		t.Fatal("stale draft submitted after a newer snapshot")
	}

	// Explicit reload (Ctrl+L then y) discards the draft and adopts revision 4.
	send(t, m, key("ctrl+l"))
	if !m.confirmReload {
		t.Fatal("Ctrl+L did not ask for confirmation")
	}
	send(t, m, key("y"))
	if m.confirmReload || m.conflict || m.serverChanged {
		t.Fatalf("explicit reload did not clear conflict state: %+v", m)
	}
	if m.baseRevision != 4 || m.url != "" || m.baseName != "New" || m.baseEnabled || m.baseFetch != "proxy" {
		t.Fatalf("reload did not adopt latest baseline/clear URL: rev=%d url=%q name=%q enabled=%v fetch=%q", m.baseRevision, m.url, m.baseName, m.baseEnabled, m.baseFetch)
	}
	if got := m.Submit(); got != nil {
		t.Fatalf("reloaded clean form submitted a no-op: %T", got)
	}

	// Only the field the user actually edits after reload is sent.
	m.name = "Mine"
	action := m.Submit().(pages.EditSubscription)
	if action.ExpectedRevision != 4 || action.Name == nil || *action.Name != "Mine" {
		t.Fatalf("post-reload edit wrong: %+v", action)
	}
	if action.Enabled != nil || action.FetchMode != nil || action.RefreshInterval != nil || action.ReplaceURL {
		t.Fatalf("untouched newer server fields would be overwritten: %+v", action)
	}
}

func TestSnapshotDriftWhileDirtyNeverRebases(t *testing.T) {
	sub := viewmodel.SubscriptionView{ID: "sub-1", Name: "Old", Enabled: true, Revision: 3, RefreshInterval: 6 * time.Hour, FetchMode: "direct"}
	m := NewEditSubscription(testDeps(), sub, SubscriptionOptions{})
	m.name = "Draft"
	m.SetSnapshot(viewmodel.Snapshot{Subs: []viewmodel.SubscriptionView{{
		ID: "sub-1", Revision: 5, Name: "Server", Enabled: false,
		RefreshInterval: 12 * time.Hour, FetchMode: "proxy",
	}}})
	if m.baseRevision != 3 || !m.serverChanged || m.baseName != "Old" {
		t.Fatalf("dirty drift rebased baseline: rev=%d changed=%v name=%q", m.baseRevision, m.serverChanged, m.baseName)
	}
	if m.Submit() != nil {
		t.Fatal("dirty drift allowed submit against an unseen revision")
	}
}

func TestNoOpEditDoesNotEmitOrSubmit(t *testing.T) {
	sub := viewmodel.SubscriptionView{ID: "sub-1", Name: "Same", Enabled: true, Revision: 7, RefreshInterval: 6 * time.Hour, FetchMode: "direct"}
	m := NewEditSubscription(testDeps(), sub, SubscriptionOptions{})
	if m.Submit() != nil {
		t.Fatal("no-op edit produced an action")
	}
	// Simulate Huh completion on the last field.
	m.submitted = false
	m.pending = false
	m.form.State = huh.StateCompleted
	out, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_ = out
	if m.pending || m.submitted {
		t.Fatal("no-op edit entered a pending RPC state")
	}
	if !cmdEmitsNotify(cmd, "No changes to save.") {
		t.Fatalf("no-op completion did not notify, cmd=%T", cmd)
	}
	if m.Closed() {
		t.Fatal("no-op edit silently closed as if saved")
	}
}

func TestEditFormInitializesFirstFieldImmediately(t *testing.T) {
	sub := viewmodel.SubscriptionView{ID: "sub-1", Name: "Old", Enabled: true, Revision: 3, RefreshInterval: 6 * time.Hour, FetchMode: "direct"}
	m := NewEditSubscription(testDeps(), sub, SubscriptionOptions{})
	m.Resize(72, 24)
	_ = m.Init()
	send(t, m, tea.KeyPressMsg{Code: 'X', Text: "X"})
	if m.name != "OldX" {
		t.Fatalf("edit form first field not initialized; name=%q", m.name)
	}
}

func TestRebuiltFormTypingWorksWithoutTabWorkaround(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.Resize(72, 24)
	_ = m.Init()
	send(t, m, tea.KeyPressMsg{Code: 'A', Text: "A"})
	m.submitted = true
	m.pending = true
	send(t, m, pages.MutationResult{Kind: "subscription.add", Err: errors.New("boom")})
	if m.name != "A" {
		t.Fatalf("draft not retained across rebuild: %q", m.name)
	}
	send(t, m, tea.KeyPressMsg{Code: 'B', Text: "B"})
	if m.name != "AB" {
		t.Fatalf("typing after error rebuild failed without Tab: name=%q", m.name)
	}
}

func TestOfflineFormCannotSubmit(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{Offline: true})
	m.url = "https://provider.example/sub"
	if m.Submit() != nil {
		t.Fatal("offline form submitted a typed action")
	}
	m.form.State = huh.StateCompleted
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.pending || m.submitted {
		t.Fatal("offline form entered a pending RPC state")
	}
}

func TestAddActionCarriesRefreshInterval(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.url = "https://provider.example/sub"
	m.interval = "1h30m"
	action, ok := m.Submit().(pages.AddSubscription)
	if !ok {
		t.Fatalf("Submit returned %T", m.Submit())
	}
	if action.RefreshInterval != 90*time.Minute {
		t.Fatalf("RefreshInterval = %v, want 1h30m", action.RefreshInterval)
	}
}

func sendModal(t *testing.T, modal pages.Modal, msg tea.Msg) pages.Modal {
	t.Helper()
	out, _ := modal.Update(msg)
	if out == nil {
		t.Fatal("modal disappeared")
	}
	return out
}

func send(t *testing.T, m *SubscriptionModal, msg tea.Msg) {
	t.Helper()
	_ = sendModal(t, m, msg).(*SubscriptionModal)
}

func focusURL(t *testing.T, m *SubscriptionModal) {
	t.Helper()
	if m.form == nil {
		t.Fatal("no form")
	}
	m.form.NextField()
	if f := m.form.GetFocusedField(); f == nil || f.GetKey() != "url" {
		t.Fatalf("focus = %v, want url", f)
	}
}

func execMessages(cmd tea.Cmd) []tea.Msg {
	var out []tea.Msg
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		switch v := msg.(type) {
		case nil:
		case tea.BatchMsg:
			for _, child := range v {
				run(child)
			}
		default:
			// Huh may return its unexported sequenceMsg (a []tea.Cmd). Reflect
			// over command slices so tests execute the real command chain.
			rv := reflect.ValueOf(msg)
			if rv.IsValid() && rv.Kind() == reflect.Slice && rv.Len() > 0 {
				if _, ok := rv.Index(0).Interface().(tea.Cmd); ok {
					for i := 0; i < rv.Len(); i++ {
						if child, ok := rv.Index(i).Interface().(tea.Cmd); ok {
							run(child)
						}
					}
					return
				}
			}
			out = append(out, msg)
		}
	}
	run(cmd)
	return out
}

func cmdContains(cmd tea.Cmd, want func(tea.Msg) bool) bool {
	for _, msg := range execMessages(cmd) {
		if want(msg) {
			return true
		}
	}
	return false
}

func cmdEmitsNotify(cmd tea.Cmd, message string) bool {
	for _, msg := range execMessages(cmd) {
		if n, ok := msg.(pages.Notify); ok && n.Message == message {
			return true
		}
	}
	return false
}

func assertBlock(t *testing.T, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("render height = %d, want %d", len(lines), h)
	}
	for i, line := range lines {
		if got := displayWidth(line); got != w {
			t.Fatalf("line %d width = %d, want %d: %q", i, got, w, line)
		}
	}
}

func displayWidth(s string) int { return components.CellWidth(s) }

func TestTypingGlobalLettersStaysInTheForm(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	_ = m.Init()
	m.Resize(72, 24)
	focusURL(t, m)
	for _, r := range "qcR1" {
		send(t, m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if m.Closed() {
		t.Fatal("typing q/c/R/1 in a text field closed the modal")
	}
	if !strings.Contains(m.url, "qcR1") {
		t.Fatalf("typed text not retained: %q", m.url)
	}
}

func TestEditFormNeverContainsStoredURLAndStartsWithEmptyField(t *testing.T) {
	sub := viewmodel.SubscriptionView{
		ID: "sub-1", Name: "Personal", Enabled: true, Revision: 2,
		RedactedURL:     "https://user:secret@provider.example/private",
		RefreshInterval: 6 * time.Hour, FetchMode: "direct",
	}
	m := NewEditSubscription(testDeps(), sub, SubscriptionOptions{})
	if m.url != "" {
		t.Fatalf("edit form initialized with a URL: %q", m.url)
	}
	out := m.View(72, 24)
	for _, secret := range []string{"secret", "private", "user:"} {
		if strings.Contains(out, secret) {
			t.Fatalf("edit form leaked %q:\n%s", secret, out)
		}
	}
	if got := m.Submit(); got != nil {
		t.Fatalf("untouched edit submitted %T", got)
	}
}

func TestPasteCannotInjectTerminalControlSequences(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	_ = m.Init()
	m.Resize(72, 24)
	focusURL(t, m)
	send(t, m, tea.PasteMsg{Content: "https://example.test/a\x1b[31mb\x07c"})
	if strings.Contains(m.url, "\x1b") || strings.Contains(m.url, "\x07") {
		t.Fatalf("control sequence retained in URL: %q", m.url)
	}
	// Reveal explicitly; the sanitized text must still not contain SGR/OSC.
	send(t, m, key("ctrl+r"))
	if out := m.View(72, 24); strings.Contains(out, "\x1b[31m") {
		t.Fatalf("paste injected ANSI into the form:\n%q", out)
	}
}

func TestFieldValidationErrorIsVisibleAndBlocksAdvance(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	_ = m.Init()
	m.Resize(72, 24)
	focusURL(t, m)
	send(t, m, key("enter")) // empty URL is invalid in add mode
	if len(m.form.Errors()) == 0 {
		t.Fatal("empty URL did not produce a validation error")
	}
	out := m.View(72, 24)
	if !strings.Contains(out, "source URL is required") {
		t.Fatalf("validation error not visible:\n%s", out)
	}
	if f := m.form.GetFocusedField(); f == nil || f.GetKey() != "url" {
		t.Fatalf("validation moved focus away from url: %v", f)
	}
}

func TestValidationErrorVisibleAtEverySizeAndTheme(t *testing.T) {
	sizes := [][2]int{{40, 12}, {60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}}
	for _, th := range theme.AllVariants() {
		deps := testDeps()
		deps.Theme = th
		m := NewAddSubscription(deps, SubscriptionOptions{})
		_ = m.Init()
		for _, size := range sizes {
			m.Resize(size[0], size[1])
			focusURL(t, m)
			send(t, m, key("enter"))
			out := m.View(size[0], size[1])
			if !strings.Contains(out, "source URL is required") {
				t.Fatalf("validation error missing at %dx%d theme=%v:\n%s", size[0], size[1], th.Profile, out)
			}
			assertBlock(t, out, size[0], size[1])
			m = NewAddSubscription(deps, SubscriptionOptions{})
			m.Resize(size[0], size[1])
		}
	}
}

func TestRevealHidesWhenLeavingURLField(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	_ = m.Init()
	m.Resize(72, 24)
	focusURL(t, m)
	send(t, m, tea.PasteMsg{Content: "https://user:pass@example.test/sub"})
	send(t, m, key("ctrl+r"))
	if !strings.Contains(m.View(72, 24), "pass@example.test") {
		t.Fatal("reveal did not show URL")
	}
	// Advance to the next field (root executes Huh's NextField command).
	send(t, m, key("enter"))
	m.form.NextField()
	if got := focusedKey(m.form); got == "url" {
		t.Fatalf("focus did not advance from url (got %q)", got)
	}
	if m.reveal {
		t.Fatal("reveal flag persisted after leaving URL")
	}
	if out := m.View(72, 24); strings.Contains(out, "pass@example.test") {
		t.Fatalf("revealed secret stayed visible after blur:\n%s", out)
	}
}

func TestServerErrorRedactsURLSecrets(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.name = "draft"
	m.url = "https://new.example/sub"
	m.submitted = true
	m.pending = true
	send(t, m, pages.MutationResult{Kind: "subscription.add", Err: errors.New("rejected https://user:pass@provider.example/private?token=abc")})
	out := m.View(80, 24)
	for _, secret := range []string{"pass@", "/private", "token=abc"} {
		if strings.Contains(out, secret) {
			t.Fatalf("server error leaked %q:\n%s", secret, out)
		}
	}
}

func TestSuccessAndResetDestroyRenderedSecretBuffers(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	_ = m.Init()
	m.Resize(72, 24)
	focusURL(t, m)
	send(t, m, tea.PasteMsg{Content: "https://user:pass@example.test/sub"})
	send(t, m, key("ctrl+r"))
	if !strings.Contains(m.View(72, 24), "pass@example.test") {
		t.Fatal("precondition: URL not revealed")
	}
	m.submitted = true
	m.pending = true
	send(t, m, pages.MutationResult{Kind: "subscription.add", EntityID: "s1"})
	if out := m.View(72, 24); strings.Contains(out, "pass@example.test") {
		t.Fatalf("secret remained renderable after success:\n%s", out)
	}
	m.Reset()
	if out := m.View(72, 24); strings.Contains(out, "pass@example.test") {
		t.Fatalf("secret remained renderable after Reset:\n%s", out)
	}
}

func TestCancelClearsSecretBuffers(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.url = "https://user:pass@example.test/sub"
	send(t, m, key("esc"))
	if !m.Closed() {
		t.Fatal("Esc did not cancel the modal")
	}
	if m.url != "" {
		t.Fatalf("secret URL retained after cancel: %q", m.url)
	}
	if m.Result() != nil {
		t.Fatalf("cancel should not emit an action, got %T", m.Result())
	}
}

func TestConfirmDestructiveDefaultsToCancelAndShowsIrreversibleWarning(t *testing.T) {
	m := NewConfirm(testDeps(), ConfirmOptions{
		Title: "Remove subscription?", Message: `Remove source "Personal"?`,
		Detail:      "12 nodes are associated with this source. 2 shared nodes remain. The active node may be replaced. The current active node is associated with this source.",
		Destructive: true, Irreversible: true,
		Action: pages.RemoveSubscription{ID: "sub-1"},
	})
	// y is not advertised for destructive confirms and must not confirm.
	sendModal(t, m, key("y"))
	if m.Closed() || m.Result() != nil {
		t.Fatalf("y confirmed a destructive dialog: closed=%v result=%T", m.Closed(), m.Result())
	}
	// Enter on the default Cancel focus must cancel, not remove.
	sendModal(t, m, key("enter"))
	if !m.Closed() || m.Result() != nil {
		t.Fatalf("Enter on default Cancel confirmed: closed=%v result=%T", m.Closed(), m.Result())
	}

	m = NewConfirm(testDeps(), ConfirmOptions{
		Title: "Remove subscription?", Message: `Remove source "Personal"?`,
		Detail:      "12 nodes are associated with this source. 2 shared nodes remain. The active node may be replaced. The current active node is associated with this source.",
		Destructive: true, Irreversible: true,
		Action: pages.RemoveSubscription{ID: "sub-1"},
	})
	out := m.View(40, 12)
	if !strings.Contains(out, "This cannot be undone.") {
		t.Fatalf("irreversible warning clipped at 40x12:\n%s", out)
	}
	if strings.Contains(out, "y confirm") || strings.Contains(out, "y/enter") {
		t.Fatalf("footer advertises an undiscoverable y shortcut:\n%s", out)
	}
	// Focus is visible and explicit: Tab then Enter confirms.
	sendModal(t, m, key("tab"))
	sendModal(t, m, key("enter"))
	got, ok := m.Result().(pages.RemoveSubscription)
	if !ok || got.ID != "sub-1" {
		t.Fatalf("explicit confirm result = %T %+v", m.Result(), m.Result())
	}
}

func TestConfirmRenderFitsEverySizeAndTheme(t *testing.T) {
	sizes := [][2]int{{40, 12}, {60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}}
	for _, th := range theme.AllVariants() {
		deps := testDeps()
		deps.Theme = th
		m := NewConfirm(deps, ConfirmOptions{
			Title: "Remove subscription?", Message: `Remove source "Personal"?`,
			Detail:      "12 nodes are associated with this source. 2 shared nodes remain. The active node may be replaced.",
			Destructive: true, Irreversible: true,
			Action: pages.RemoveSubscription{ID: "s1"},
		})
		for _, size := range sizes {
			m.Resize(size[0], size[1])
			out := m.View(size[0], size[1])
			assertBlock(t, out, size[0], size[1])
			if !strings.Contains(out, "This cannot be undone.") {
				t.Fatalf("irreversible warning missing at %dx%d profile=%v", size[0], size[1], th.Profile)
			}
			if th.IsNoColor() && strings.Contains(out, "\x1b[") {
				t.Fatalf("no-color confirm emitted ANSI at %dx%d", size[0], size[1])
			}
		}
	}
}

func TestRebuiltFormPreservesURLFocusAfterError(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.Resize(72, 24)
	_ = m.Init()
	focusURL(t, m)
	send(t, m, tea.PasteMsg{Content: "https://provider.example/sub"})
	m.submitted = true
	m.pending = true
	send(t, m, pages.MutationResult{Kind: "subscription.add", Err: errors.New("boom")})
	if got := focusedKey(m.form); got != "url" {
		t.Fatalf("focus after error = %q, want url", got)
	}
	send(t, m, tea.KeyPressMsg{Code: 'X', Text: "X"})
	if !strings.HasSuffix(m.url, "X") {
		t.Fatalf("typing after error at URL did not work: %q", m.url)
	}
}

func TestDesiredSizeRespectsDesignCaps(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{ProxyAvailable: true})
	cases := []struct {
		termW, termH int
		wantW, wantH int
		full         bool
	}{
		{120, 40, 72, 20, false},
		{150, 70, 72, 20, false},
		{100, 30, 72, 20, false},
		{80, 24, 72, 20, false},
		{72, 24, 68, 20, false},
		{60, 18, 56, 14, false},
		{40, 12, 40, 12, true},
	}
	for _, c := range cases {
		w, h, full := m.DesiredSize(c.termW, c.termH)
		if w != c.wantW || h != c.wantH || full != c.full {
			t.Fatalf("DesiredSize(%d,%d) = (%d,%d,%v), want (%d,%d,%v)", c.termW, c.termH, w, h, full, c.wantW, c.wantH, c.full)
		}
		if !full {
			if h > 20 || w > 72 || h > c.termH-4 || w > c.termW-4 {
				t.Fatalf("DesiredSize(%d,%d) exceeds DESIGN caps: (%d,%d)", c.termW, c.termH, w, h)
			}
		}
	}
}

func TestExactHeight20KeepsEveryFocusedFieldAndFooterVisible(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{ProxyAvailable: true})
	w, h, full := m.DesiredSize(120, 40)
	if full || w != 72 || h != 20 {
		t.Fatalf("DesiredSize = (%d,%d,%v)", w, h, full)
	}
	m.Resize(w, h)
	_ = m.Init()
	titles := map[string]string{
		"name":     "Display name (optional)",
		"url":      "Source URL",
		"fetch":    "Fetch mode",
		"interval": "Refresh interval",
		"enabled":  "Enabled",
	}
	seen := map[string]bool{}
	for i := 0; i < 6; i++ {
		key := focusedKey(m.form)
		if title, ok := titles[key]; ok {
			seen[key] = true
			out := m.View(w, h)
			if !strings.Contains(out, title) {
				t.Fatalf("focused field %q not visible at exact %dx%d:\n%s", key, w, h, out)
			}
			if !strings.Contains(out, "[ Cancel ]") || !strings.Contains(out, "[ Add subscription ]") {
				t.Fatalf("footer buttons hidden while focus=%q:\n%s", key, out)
			}
			assertBlock(t, out, w, h)
		}
		m.form.NextField()
	}
	for key := range titles {
		if !seen[key] {
			t.Fatalf("field %q never received focus", key)
		}
	}
}

func TestResizeWhileEditingKeepsFocusedURLAndMaskedDraft(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.Resize(72, 20)
	_ = m.Init()
	focusURL(t, m)
	send(t, m, tea.PasteMsg{Content: "https://user:pass@example.test/sub?x=1"})
	for _, size := range [][2]int{{72, 20}, {56, 14}, {44, 12}, {72, 20}} {
		m.Resize(size[0], size[1])
		out := m.View(size[0], size[1])
		assertBlock(t, out, size[0], size[1])
		if !strings.Contains(out, "Source URL") {
			t.Fatalf("focused URL field scrolled out at %dx%d:\n%s", size[0], size[1], out)
		}
		if !strings.Contains(out, "*") {
			t.Fatalf("masked URL input not visible at %dx%d:\n%s", size[0], size[1], out)
		}
		if strings.Contains(out, "pass@example.test") {
			t.Fatalf("masked URL leaked at %dx%d", size[0], size[1])
		}
		if !strings.Contains(out, "[ Cancel ]") || !strings.Contains(out, "[ Add subscription ]") {
			t.Fatalf("footer missing after resize at %dx%d", size[0], size[1])
		}
		if got := focusedKey(m.form); got != "url" {
			t.Fatalf("focus changed after resize to %q, want url", got)
		}
	}
}

func TestValidationErrorVisibleAtExactHeight20(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.Resize(72, 20)
	_ = m.Init()
	focusURL(t, m)
	send(t, m, key("enter"))
	out := m.View(72, 20)
	if !strings.Contains(out, "source URL is required") {
		t.Fatalf("validation error hidden at exact 72x20:\n%s", out)
	}
	if !strings.Contains(out, "[ Cancel ]") || !strings.Contains(out, "[ Add subscription ]") {
		t.Fatalf("footer hidden with validation error:\n%s", out)
	}
	assertBlock(t, out, 72, 20)
}

func TestExactHeight20EditFieldsResizeAndFooter(t *testing.T) {
	sub := viewmodel.SubscriptionView{
		ID: "sub-1", Name: "Personal", Enabled: true, Revision: 4,
		RedactedURL: "https://provider.example/private", RefreshInterval: 6 * time.Hour, FetchMode: "direct",
	}
	m := NewEditSubscription(testDeps(), sub, SubscriptionOptions{ProxyAvailable: true})
	w, h, full := m.DesiredSize(120, 40)
	if full || w != 72 || h != 20 {
		t.Fatalf("DesiredSize = (%d,%d,%v)", w, h, full)
	}
	m.Resize(w, h)
	_ = m.Init()
	titles := map[string]string{
		"name":     "Display name (optional)",
		"url":      "Source URL",
		"fetch":    "Fetch mode",
		"interval": "Refresh interval",
		"enabled":  "Enabled",
	}
	for i := 0; i < 6; i++ {
		key := focusedKey(m.form)
		if title, ok := titles[key]; ok {
			out := m.View(w, h)
			if !strings.Contains(out, title) {
				t.Fatalf("edit focused field %q not visible at %dx%d:\n%s", key, w, h, out)
			}
			if !strings.Contains(out, "[ Save changes ]") {
				t.Fatalf("edit footer hidden while focus=%q:\n%s", key, out)
			}
			assertBlock(t, out, w, h)
		}
		m.form.NextField()
	}
}

func TestExplicitReloadFromSnapshotRebuildsFocusForTyping(t *testing.T) {
	sub := viewmodel.SubscriptionView{ID: "sub-1", Name: "Old", Enabled: true, Revision: 3, RefreshInterval: 6 * time.Hour, FetchMode: "direct"}
	m := NewEditSubscription(testDeps(), sub, SubscriptionOptions{})
	m.Resize(72, 20)
	_ = m.Init()
	m.name = "Draft"
	m.submitted = true
	m.pending = true
	send(t, m, pages.MutationResult{
		Kind: "subscription.edit", EntityID: "sub-1",
		Err: &client.RPCError{Code: kurclv1.ErrorCode_ERROR_CODE_REVISION_CONFLICT, Message: "stale"},
	})
	// Ctrl+L before newer data arrives, then the page/root forwards it.
	send(t, m, key("ctrl+l"))
	send(t, m, key("y"))
	if !m.wantReload {
		t.Fatal("reload not pending before snapshot")
	}
	m.SetSnapshot(viewmodel.Snapshot{Subs: []viewmodel.SubscriptionView{{
		ID: "sub-1", Revision: 4, Name: "New", Enabled: false,
		RefreshInterval: 6 * time.Hour, FetchMode: "proxy",
	}}})
	if m.baseRevision != 4 || m.wantReload || m.name != "New" || m.url != "" {
		t.Fatalf("snapshot reload not applied: rev=%d name=%q url=%q wantReload=%v", m.baseRevision, m.name, m.url, m.wantReload)
	}
	send(t, m, tea.KeyPressMsg{Code: 'Z', Text: "Z"})
	if m.name != "NewZ" {
		t.Fatalf("typing after snapshot reload did not work: %q", m.name)
	}
}

func TestConfirmDesiredSizeRespectsDialogCap(t *testing.T) {
	m := NewConfirm(testDeps(), ConfirmOptions{
		Title: "Remove subscription?", Message: "Remove it?",
		Detail:      strings.Repeat("long detail about impact and active node ", 8),
		Destructive: true, Irreversible: true,
		Action: pages.RemoveSubscription{ID: "s1"},
	})
	for _, c := range []struct{ tw, th, w int }{
		{120, 40, 72},
		{150, 70, 72},
		{72, 24, 68},
		{60, 18, 56},
	} {
		w, h, full := m.DesiredSize(c.tw, c.th)
		if full || w != c.w || h > 20 || h > c.th-4 {
			t.Fatalf("Confirm DesiredSize(%d,%d) = (%d,%d,%v), want width %d and height <= min(20,H-4)", c.tw, c.th, w, h, full, c.w)
		}
		m.Resize(w, h)
		out := m.View(w, h)
		assertBlock(t, out, w, h)
		plain := ansi.Strip(out)
		if !strings.Contains(plain, "This cannot be undone.") || !strings.Contains(plain, "[ Cancel ]") {
			t.Fatalf("warning/footer missing at %dx%d:\n%s", w, h, plain)
		}
	}
}

func TestMultilinePasteIsRejectedNotConcatenated(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.Resize(72, 20)
	_ = m.Init()
	focusURL(t, m)
	send(t, m, tea.PasteMsg{Content: "https://a.example/one\nhttps://b.example/two"})
	if strings.ContainsAny(m.url, "\r\n\x00") {
		t.Fatalf("multiline paste left line breaks in the URL: %q", m.url)
	}
	if got := m.Submit(); got != nil {
		t.Fatalf("multiline paste produced a submittable action: %T", got)
	}
	out := m.View(72, 20)
	if strings.Contains(out, "a.example/one https://b.example/two\n") {
		t.Fatal("multiline paste rendered as a second line")
	}
	assertBlock(t, out, 72, 20)
}

// runAsyncCommands is the test-side equivalent of the root runtime: it executes
// commands returned by Update concurrently and feeds the resulting non-key
// messages back to the modal, exactly like root's modal host. It is bounded and
// never blocks on animation ticks (cursor.Blink is a 530 ms tea.Tick); such
// commands are dropped after a short wait instead of freezing the loop.
func runAsyncCommands(t *testing.T, m *SubscriptionModal, cmd tea.Cmd) *SubscriptionModal {
	t.Helper()
	_, out := runAsyncCollect(t, m, cmd)
	return out
}

// runAsyncCollect is runAsyncCommands plus the typed root actions emitted along
// the way. Root intercepts page/root actions before routing other messages to
// the modal; this mirrors that order.
func runAsyncCollect(t *testing.T, m *SubscriptionModal, cmd tea.Cmd) ([]tea.Msg, *SubscriptionModal) {
	t.Helper()
	var emitted []tea.Msg
	queue := []tea.Cmd{cmd}
	for steps := 0; steps < 32 && len(queue) > 0; steps++ {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		ch := make(chan tea.Msg, 1)
		go func(c tea.Cmd) { ch <- c() }(c)
		var msg tea.Msg
		select {
		case msg = <-ch:
		case <-time.After(60 * time.Millisecond):
			// Animation tick (e.g. cursor blink); the runtime handles it
			// asynchronously and it must not gate navigation.
			continue
		}
		switch v := msg.(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, v...)
		default:
			switch v.(type) {
			case pages.AddSubscription, pages.EditSubscription,
				pages.RemoveSubscription, pages.SetSubscriptionEnabled,
				pages.Notify, pages.ReloadSnapshot:
				emitted = append(emitted, v)
				continue
			}
			out, next := m.Update(v)
			m = out.(*SubscriptionModal)
			queue = append(queue, next)
		}
	}
	return emitted, m
}

// TestUpdateNeverBlocksOnReturnedCommands is the latency regression: Update
// must return immediately and hand every command to the runtime. Cursor blink
// is 530 ms; a synchronous execution would freeze root's Update for that long.
func TestUpdateNeverBlocksOnReturnedCommands(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{ProxyAvailable: true})
	m.Resize(72, 20)
	_ = m.Init()
	m.name = "Personal"
	m.url = "https://provider.example/sub"

	start := time.Now()
	out, cmd := m.Update(key("tab"))
	elapsed := time.Since(start)
	m = out.(*SubscriptionModal)
	if elapsed > 250*time.Millisecond {
		t.Fatalf("Update(Tab) blocked for %v; must return well under the 530ms blink tick regardless of runtime contention", elapsed)
	}
	if cmd == nil {
		t.Fatal("Update(Tab) returned no command; navigation must be propagated to the runtime")
	}
	if got := focusedKey(m.form); got != "url" {
		t.Fatalf("after Tab focus = %q, want url", got)
	}

	// The returned command must be honoured asynchronously; the runtime applies
	// it and focus stays on URL.
	m = runAsyncCommands(t, m, cmd)
	if got := focusedKey(m.form); got != "url" {
		t.Fatalf("async navigation moved focus to %q", got)
	}

	// Typing still reaches the URL field after async navigation.
	start = time.Now()
	out, cmd = m.Update(tea.PasteMsg{Content: "https://provider.example/sub"})
	if d := time.Since(start); d > 250*time.Millisecond {
		t.Fatalf("Update(Paste) blocked for %v", d)
	}
	m = out.(*SubscriptionModal)
	m = runAsyncCommands(t, m, cmd)
	if m.url != "https://provider.example/sub" {
		t.Fatalf("typed URL = %q", m.url)
	}
}

// TestTabAndEnterCompleteThroughReturnedCommands proves the full workflow is
// driven by returned commands (never by executing them inside Update).
func TestTabAndEnterCompleteThroughReturnedCommands(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{ProxyAvailable: true})
	m.Resize(72, 20)
	_ = m.Init()
	send(t, m, tea.KeyPressMsg{Code: 'N', Text: "N"})

	out, cmd := m.Update(key("tab"))
	m = out.(*SubscriptionModal)
	m = runAsyncCommands(t, m, cmd)
	if got := focusedKey(m.form); got != "url" {
		t.Fatalf("after async Tab focus = %q, want url", got)
	}
	out, cmd = m.Update(tea.PasteMsg{Content: "https://provider.example/sub"})
	m = out.(*SubscriptionModal)
	m = runAsyncCommands(t, m, cmd)

	for _, want := range []string{"fetch", "interval", "enabled"} {
		out, cmd = m.Update(key("tab"))
		m = out.(*SubscriptionModal)
		m = runAsyncCommands(t, m, cmd)
		if got := focusedKey(m.form); got != want {
			t.Fatalf("after async Tab focus = %q, want %q", got, want)
		}
	}

	// Enter on the last field: Update returns a completion command, the runtime
	// applies it, and exactly one typed action is emitted.
	out, cmd = m.Update(key("enter"))
	m = out.(*SubscriptionModal)
	if m.pending || m.submitted {
		t.Fatal("Update executed the completion command synchronously")
	}
	if cmd == nil {
		t.Fatal("Enter returned no command")
	}
	emitted, m := runAsyncCollect(t, m, cmd)
	if !m.pending || !m.submitted {
		t.Fatalf("completion not applied by runtime: pending=%v submitted=%v state=%v", m.pending, m.submitted, m.form.State)
	}
	adds := 0
	for _, msg := range emitted {
		if a, ok := msg.(pages.AddSubscription); ok {
			adds++
			if a.URL != "https://provider.example/sub" || a.Name != "N" {
				t.Fatalf("action = %+v", a)
			}
		}
	}
	if adds != 1 {
		t.Fatalf("emitted %d add actions, want exactly 1 (%v)", adds, emitted)
	}
	if m.Submit() != nil {
		t.Fatal("completed form still emits a duplicate action")
	}
}

// TestInvalidFieldBlocksTabAndShowsError proves interception preserves Huh
// validation: an invalid URL keeps focus and renders the field error.
func TestInvalidFieldBlocksTabAndShowsError(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{})
	m.Resize(72, 20)
	_ = m.Init()
	focusURL(t, m)
	send(t, m, tea.PasteMsg{Content: "not-a-url"})
	out, _ := m.Update(key("tab"))
	m = out.(*SubscriptionModal)
	if got := focusedKey(m.form); got != "url" {
		t.Fatalf("invalid URL advanced focus to %q", got)
	}
	if !strings.Contains(m.View(72, 20), "http(s) URL") {
		t.Fatalf("validation error not rendered:\n%s", m.View(72, 20))
	}
}

// TestServerErrorRedactsSchemeLessURLCredentials guards the form-side second
// line of defence: a daemon message that omits the scheme must still not leak a
// path, query or token.
func TestServerErrorRedactsSchemeLessURLCredentials(t *testing.T) {
	for _, in := range []string{
		"failed provider.example/private?token=abc",
		"failed https://user:pass@provider.example/private?token=abc",
		"provider.example/a/b?x=1",
	} {
		out := redactText(in)
		for _, secret := range []string{"private", "token=abc", "pass@", "/a/b", "?x=1"} {
			if strings.Contains(out, secret) {
				t.Fatalf("redactText(%q) leaked %q: %q", in, secret, out)
			}
		}
	}
	if got := redactText("provider.example/private?token=abc"); !strings.Contains(got, "origin unavailable") {
		t.Fatalf("scheme-less URL not replaced with a marker: %q", got)
	}
}

func TestSchemeLessErrorWithCredentialsIsRedacted(t *testing.T) {
	out := redactText("user:pass@provider.example/private?token=abc")
	for _, secret := range []string{"pass@", "private", "token=abc"} {
		if strings.Contains(out, secret) {
			t.Fatalf("redactText leaked %q: %q", secret, out)
		}
	}
}

// TestUpdateReturnsFastAcrossNavigationAndCompletion bounds every Update path
// (navigation, typing, completion, cancel, reveal) well under the 530 ms blink
// delay, so root's event loop can never be frozen by a modal.
func TestUpdateReturnsFastAcrossNavigationAndCompletion(t *testing.T) {
	m := NewAddSubscription(testDeps(), SubscriptionOptions{ProxyAvailable: true})
	m.Resize(72, 20)
	_ = m.Init()
	m.name = "Personal"
	m.url = "https://provider.example/sub"

	steps := []tea.Msg{
		key("tab"), key("tab"), key("tab"), key("tab"),
		key("shift+tab"), key("shift+tab"),
		tea.PasteMsg{Content: "x"},
		key("enter"),
	}
	for i, msg := range steps {
		start := time.Now()
		out, cmd := m.Update(msg)
		if d := time.Since(start); d > 100*time.Millisecond {
			t.Fatalf("step %d (%T) blocked for %v", i, msg, d)
		}
		m = out.(*SubscriptionModal)
		m = runAsyncCommands(t, m, cmd)
	}

	// q/c/R/1 typed into a field must stay content, never global actions.
	for _, r := range "qcR1" {
		out, cmd := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = out.(*SubscriptionModal)
		m = runAsyncCommands(t, m, cmd)
	}
	if !strings.Contains(m.url+m.name+m.interval, "qcR1") {
		t.Fatalf("typed characters lost: name=%q url=%q interval=%q", m.name, m.url, m.interval)
	}
}
