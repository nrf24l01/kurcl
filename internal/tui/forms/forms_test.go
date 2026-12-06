package forms

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
	"github.com/Technik12345/kurcl/pkg/client"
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
	if action.Name != nil || action.Enabled != nil || action.RefreshInterval != nil || action.FetchMode != nil {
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

func TestRevisionConflictRequestsReloadWithoutOverwriting(t *testing.T) {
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
	if gotCmd == nil {
		t.Fatal("conflict did not request a snapshot reload")
	}
	if _, ok := gotCmd().(pages.ReloadSnapshot); !ok {
		t.Fatalf("conflict cmd = %T, want pages.ReloadSnapshot", gotCmd())
	}

	m.SetSnapshot(viewmodel.Snapshot{Subs: []viewmodel.SubscriptionView{{ID: "sub-1", Revision: 4, Name: "Old", Enabled: true, RefreshInterval: 6 * time.Hour, FetchMode: "direct"}}})
	action := m.Submit().(pages.EditSubscription)
	if action.ExpectedRevision != 4 {
		t.Fatalf("expected revision not refreshed: %+v", action)
	}
	if !action.ReplaceURL {
		t.Fatalf("explicit replacement lost after conflict: %+v", action)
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

func TestConfirmDestructiveDefaultsToCancel(t *testing.T) {
	m := NewConfirm(testDeps(), ConfirmOptions{
		Title: "Remove subscription?", Message: "Remove it?", Destructive: true, Irreversible: true,
		Action: pages.RemoveSubscription{ID: "sub-1"},
	})
	m = sendModal(t, m, key("enter")).(*ConfirmModal)
	if !m.Closed() || m.Result() != nil {
		t.Fatalf("Enter on default Cancel must not confirm: closed=%v result=%T", m.Closed(), m.Result())
	}

	m = NewConfirm(testDeps(), ConfirmOptions{
		Title: "Remove subscription?", Message: "Remove it?", Destructive: true, Irreversible: true,
		Action: pages.RemoveSubscription{ID: "sub-1"},
	})
	m = sendModal(t, m, key("tab")).(*ConfirmModal)
	m = sendModal(t, m, key("enter")).(*ConfirmModal)
	got, ok := m.Result().(pages.RemoveSubscription)
	if !ok || got.ID != "sub-1" {
		t.Fatalf("confirm result = %T %+v", m.Result(), m.Result())
	}
}

func TestConfirmNonDestructiveYWorks(t *testing.T) {
	m := NewConfirm(testDeps(), ConfirmOptions{
		Title: "Enable?", Message: "Enable it?",
		Action: pages.SetSubscriptionEnabled{ID: "sub-1", Enabled: true},
	})
	m = sendModal(t, m, key("y")).(*ConfirmModal)
	if _, ok := m.Result().(pages.SetSubscriptionEnabled); !ok {
		t.Fatalf("y did not confirm a non-destructive action: %T", m.Result())
	}
}

func TestModalRenderFitsEverySizeAndTheme(t *testing.T) {
	sizes := [][2]int{{40, 12}, {60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}}
	for _, th := range theme.AllVariants() {
		deps := testDeps()
		deps.Theme = th
		m := NewAddSubscription(deps, SubscriptionOptions{ProxyAvailable: true})
		m.name = "Personal"
		m.url = "https://provider.example/secret"
		for _, size := range sizes {
			m.Resize(size[0], size[1])
			out := m.View(size[0], size[1])
			assertBlock(t, out, size[0], size[1])
			if th.IsNoColor() && strings.Contains(out, "\x1b[") {
				t.Fatalf("no-color modal emitted ANSI at %dx%d:\n%q", size[0], size[1], out)
			}
		}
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

func send(t *testing.T, m *SubscriptionModal, msg tea.Msg) {
	t.Helper()
	m = sendModal(t, m, msg).(*SubscriptionModal)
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
	if action := m.Submit().(pages.EditSubscription); action.ReplaceURL {
		t.Fatalf("untouched edit replaces the URL: %+v", action)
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
