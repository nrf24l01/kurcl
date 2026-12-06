package forms

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
	"github.com/Technik12345/kurcl/pkg/client"
)

// DefaultRefreshInterval is the TUI default used by the add form when the
// caller does not supply an interval.
const DefaultRefreshInterval = 6 * time.Hour

// SubscriptionOptions configures an add/edit form from real capability data.
// No field is faked: an unsupported fetch mode or an offline daemon is rendered
// as a visible explanation and the submitted action is not modified to pretend
// otherwise.
type SubscriptionOptions struct {
	// ProxyAvailable includes "Through active proxy" only when the daemon can
	// actually fetch through the active proxy.
	ProxyAvailable bool
	// Offline means the daemon is unreachable. The form stays usable as a draft
	// but submission must not be reported as accepted.
	Offline bool
	// DefaultInterval is the initial refresh interval for an add form. Zero
	// uses DefaultRefreshInterval.
	DefaultInterval time.Duration
}

// SubscriptionModal is the add/edit subscription form. It is a pages.Modal and
// a pages.FormModal. It never closes merely because Huh reached
// huh.StateCompleted; it closes only after root forwards a matching
// pages.MutationResult, or when the user cancels.
type SubscriptionModal struct {
	deps pages.Deps
	opts SubscriptionOptions

	edit            bool
	subID           string
	revision        uint64
	origin          string
	original        viewmodel.SubscriptionView
	initialInterval string

	name     string
	url      string
	enabled  bool
	interval string
	fetch    string

	// reveal is an explicit user action. It is never enabled by default.
	reveal bool
	// submitted becomes true after the form completes and the typed action is
	// emitted. It stays true while root executes the mutation.
	submitted bool
	pending   bool
	closed    bool
	result    tea.Msg

	errText string
	hint    string

	form   *huh.Form
	formW  int
	formH  int
	width  int
	height int

	lastFormView string
}

var (
	_ pages.Modal     = (*SubscriptionModal)(nil)
	_ pages.FormModal = (*SubscriptionModal)(nil)
)

// NewAddSubscription builds the real add-subscription form.
func NewAddSubscription(deps pages.Deps, opts SubscriptionOptions) *SubscriptionModal {
	m := &SubscriptionModal{
		deps:     deps,
		opts:     opts,
		enabled:  true,
		interval: formatInterval(optsDefault(opts)),
		fetch:    "direct",
	}
	m.buildForm()
	m.Resize(72, 22)
	return m
}

// NewEditSubscription builds the edit form for sub. The stored URL is never
// passed into the form; leaving the URL field empty retains the server-side
// secret (ReplaceURL=false).
func NewEditSubscription(deps pages.Deps, sub viewmodel.SubscriptionView, opts SubscriptionOptions) *SubscriptionModal {
	sub = sanitizeSubscription(sub)
	interval := sub.RefreshInterval
	if interval <= 0 {
		interval = optsDefault(opts)
	}
	fetch := normalizeFetchMode(sub.FetchMode)
	m := &SubscriptionModal{
		deps:            deps,
		opts:            opts,
		edit:            true,
		subID:           sub.ID,
		revision:        sub.Revision,
		origin:          safeOrigin(sub.RedactedURL),
		original:        sub,
		name:            sub.Name,
		enabled:         sub.Enabled,
		interval:        formatInterval(interval),
		fetch:           fetch,
		initialInterval: formatInterval(interval),
	}
	if !opts.ProxyAvailable && fetch == "proxy" {
		// The daemon reports proxy mode but this client cannot offer the
		// alternative. Keep the current value; do not silently rewrite it.
		m.hint = "Fetch mode is fixed by the daemon for this source."
	}
	m.buildForm()
	m.Resize(72, 24)
	return m
}

func optsDefault(opts SubscriptionOptions) time.Duration {
	if opts.DefaultInterval > 0 {
		return opts.DefaultInterval
	}
	return DefaultRefreshInterval
}

// Kind identifies the modal layer.
func (m *SubscriptionModal) Kind() keymap.ModalKind {
	if m.edit {
		return keymap.ModalEditSubscription
	}
	return keymap.ModalAddSubscription
}

// DesiredSize returns the preferred content size; root clamps it and uses a
// full-screen dialog when the terminal is too small.
func (m *SubscriptionModal) DesiredSize(termW, termH int) (int, int, bool) {
	if termW < 60 || termH < 18 {
		return max(1, termW), max(1, termH), true
	}
	w := clamp(72, 44, max(44, min(88, termW-8)))
	if w > termW-4 {
		w = max(1, termW-4)
	}
	h := 24
	if m.opts.Offline || m.edit {
		h++
	}
	h = clamp(h, 14, max(14, min(30, termH-4)))
	if h > termH-4 {
		h = max(1, termH-4)
	}
	return w, h, false
}

// Resize updates the embedded Huh form's width and height. The focused field
// remains visible because Huh scrolls its own group viewport.
func (m *SubscriptionModal) Resize(width, height int) {
	m.width = max(1, width)
	m.height = max(1, height)
	m.syncFormSize()
}

// Form exposes the low-level adapter. Root normally drives Modal.Update.
func (m *SubscriptionModal) Form() pages.FormAdapter { return huhAdapter{m: m} }

// Init starts the embedded form (focus, blink, dynamic field updates).
func (m *SubscriptionModal) Init() tea.Cmd {
	if m.form == nil {
		return nil
	}
	return m.form.Init()
}

// Submit returns the typed add/edit action when the draft is valid.
func (m *SubscriptionModal) Submit() tea.Msg {
	if m.form == nil || m.closed {
		return nil
	}
	if len(m.form.Errors()) > 0 {
		return nil
	}
	if !m.edit && !validateURL(m.url) {
		return nil
	}
	if m.edit && m.url != "" && !validateURL(m.url) {
		return nil
	}
	return m.action()
}

// Update handles every non-emergency key while root has the modal on top of the
// stack. Huh owns field focus and editing; the modal owns completion, pending,
// cancel and recoverable server errors.
func (m *SubscriptionModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	if m.closed {
		return m, nil
	}

	switch msg := msg.(type) {
	case pages.MutationResult:
		return m.mutationResult(msg)
	case tea.PasteMsg:
		// External subscription URLs are untrusted. Sanitize pasted text before
		// Huh/Bubbles store or render it; percent escapes and "+" are preserved.
		msg.Content = components.SanitizeLine(msg.Content)
		if msg.Content == "" {
			return m, nil
		}
		// Continue into the embedded form with the sanitized paste.
	case tea.KeyPressMsg:
		key := msg.Keystroke()
		if key == "esc" {
			m.cancel()
			return m, nil
		}
		if key == "ctrl+r" {
			m.toggleReveal()
			return m, nil
		}
		if m.reveal && (key == "enter" || key == "tab" || key == "shift+tab") {
			// Hide before leaving the URL field so a revealed secret never stays
			// visible while another field is being edited.
			m.hideReveal()
		}
		if m.pending {
			// Duplicate submit keys must not start another mutation. The form
			// is retained; Esc above can still close the layer without claiming
			// the accepted daemon operation was canceled.
			return m, nil
		}
	}

	if m.form == nil {
		return m, nil
	}
	prevFocus := focusedKey(m.form)
	if v := m.form.View(); v != "" {
		m.lastFormView = v
	}
	next, cmd := m.form.Update(msg)
	if f, ok := next.(*huh.Form); ok {
		m.form = f
	}
	if m.reveal && focusedKey(m.form) != "url" {
		m.hideReveal()
	} else if prevFocus == "url" && focusedKey(m.form) != "url" {
		m.reveal = false
	}
	m.syncFormSize()

	switch m.form.State {
	case huh.StateCompleted:
		if !m.submitted {
			m.submitted = true
			m.pending = true
			m.errText = ""
			m.hint = ""
			m.syncFormSize()
			return m, m.submitCmd()
		}
	case huh.StateAborted:
		m.cancel()
		return m, nil
	}
	return m, cmd
}

// View renders the dialog content at exactly width x height cells. Root owns
// the final screen overlay placement.
func (m *SubscriptionModal) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if m.form == nil {
		return components.FitBlock("", width, height)
	}

	inner := components.PanelInner(layout.Rect{X: 0, Y: 0, W: width, H: height}, 1, 0, false)
	innerW := max(1, inner.W)
	innerH := max(0, inner.H-2) // panel title + footer

	hint := ""
	if len(m.form.Errors()) > 0 && !m.pending {
		hint = ""
	} else if m.pending {
		hint = m.spinnerText() + " Waiting for the daemon result · Esc closes this view"
	} else {
		hint = "Esc cancel · Ctrl+R reveal/hide URL · Enter next/submit"
	}

	body := make([]string, 0, innerH)
	if note := m.notes(innerW); note != "" {
		body = append(body, strings.Split(note, "\n")...)
	}
	body = append(body, components.WrapBlock(m.formView(), innerW, m.formH+1, 0))
	if err := m.errorView(innerW); err != "" {
		body = append(body, strings.Split(err, "\n")...)
	}
	if h := components.ClipTail(hint, innerW, m.deps.Theme.Symbols.Ellipsis); h != "" {
		body = append(body, m.deps.Theme.Styles.Muted.Render(h))
	}
	bodyText := components.FitBlock(strings.Join(body, "\n"), innerW, innerH)

	title := "Add subscription"
	submitLabel := "Add subscription"
	if m.edit {
		title = "Edit subscription"
		submitLabel = "Save changes"
	}
	footer := m.footer(submitLabel)
	return components.BoundedPanel(m.deps.Theme, components.PanelSpec{
		Rect:      layout.Rect{X: 0, Y: 0, W: width, H: height},
		Title:     title,
		Body:      bodyText,
		Footer:    footer,
		Focused:   true,
		PaddingH:  1,
		FooterRaw: true,
	})
}

// Closed reports whether the modal finished.
func (m *SubscriptionModal) Closed() bool { return m.closed }

// Result is emitted once when root pops the layer. Successful mutations are
// reported by root's own MutationResult handling; the form returns no duplicate
// notification.
func (m *SubscriptionModal) Result() tea.Msg { return m.result }

// ReturnFocus restores the table cursor after the modal closes.
func (m *SubscriptionModal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }

// Destructive is false: adding/editing is not a destructive confirmation.
func (m *SubscriptionModal) Destructive() bool { return false }

// Reset clears sensitive draft buffers. It is idempotent and safe to call after
// success or cancel. It deliberately leaves Result intact for root to read.
func (m *SubscriptionModal) Reset() {
	m.clearSecret()
	m.interval = ""
	m.initialInterval = ""
	m.pending = false
	m.submitted = false
	m.errText = ""
}

// SetSnapshot is the optional recovery hook for edit conflicts. Root may call
// it after an explicit snapshot reload; it updates the expected revision
// without overwriting the user's draft.
func (m *SubscriptionModal) SetSnapshot(snapshot viewmodel.Snapshot) {
	if !m.edit || m.subID == "" {
		return
	}
	sub, ok := snapshot.Subscription(m.subID)
	if !ok || sub.Revision == 0 {
		return
	}
	if sub.Revision != m.revision {
		sub = sanitizeSubscription(sub)
		m.revision = sub.Revision
		m.original = sub
		if m.errText != "" {
			m.errText = "Source changed on the daemon; the revision was refreshed. Review the draft and submit again."
		}
	}
	if m.origin == "" {
		m.origin = safeOrigin(sub.RedactedURL)
	}
}

func (m *SubscriptionModal) mutationResult(res pages.MutationResult) (pages.Modal, tea.Cmd) {
	if !m.submitted && !m.pending {
		return m, nil
	}
	if !m.matchesMutation(res) {
		return m, nil
	}
	if res.Err == nil {
		m.pending = false
		m.submitted = false
		m.closed = true
		m.result = nil
		m.clearSecret()
		return m, nil
	}

	m.pending = false
	m.submitted = false
	m.errText = errorText(res.Err)
	m.syncFormSize()

	if isRevisionConflict(res.Err) {
		m.errText = "This source changed on the daemon (revision conflict). It was not overwritten; a fresh snapshot is being loaded. Review the draft and retry when the revision is refreshed."
		m.rebuildForm()
		return m, func() tea.Msg { return pages.ReloadSnapshot{} }
	}
	// Huh cannot un-complete a completed form. Rebuild from the pointer-bound
	// draft so the safe text is preserved and the user can retry.
	m.rebuildForm()
	return m, nil
}

func (m *SubscriptionModal) matchesMutation(res pages.MutationResult) bool {
	kind := strings.ToLower(strings.TrimSpace(res.Kind))
	if m.edit {
		if kind != "" && kind != "subscription.edit" {
			return false
		}
		if res.EntityID != "" && m.subID != "" && res.EntityID != m.subID {
			return false
		}
		return true
	}
	if kind != "" && kind != "subscription.add" {
		return false
	}
	return true
}

func (m *SubscriptionModal) action() tea.Msg {
	if m.edit {
		return m.editAction()
	}
	return pages.AddSubscription{
		URL:       m.url,
		Name:      strings.TrimSpace(m.name),
		Enabled:   m.enabled,
		FetchMode: normalizeFetchMode(m.fetch),
	}
}

func (m *SubscriptionModal) editAction() pages.EditSubscription {
	action := pages.EditSubscription{
		ID:               m.subID,
		ExpectedRevision: m.revision,
	}
	if name := strings.TrimSpace(m.name); name != m.original.Name {
		action.Name = &name
	}
	if m.enabled != m.original.Enabled {
		enabled := m.enabled
		action.Enabled = &enabled
	}
	if d, err := parseInterval(m.interval); err == nil && m.interval != m.initialInterval {
		action.RefreshInterval = &d
	}
	if fetch := normalizeFetchMode(m.fetch); fetch != "" && fetch != normalizeFetchMode(m.original.FetchMode) {
		action.FetchMode = &fetch
	}
	if m.url != "" {
		u := m.url
		action.URL = &u
		action.ReplaceURL = true
	}
	return action
}

func (m *SubscriptionModal) submitCmd() tea.Cmd {
	action := m.Submit()
	if action == nil {
		m.pending = false
		m.submitted = false
		m.rebuildForm()
		return nil
	}
	return func() tea.Msg { return action }
}

func (m *SubscriptionModal) retry() {
	m.submitted = false
	m.pending = false
	m.errText = ""
	m.syncFormSize()
}

func (m *SubscriptionModal) cancel() {
	m.closed = true
	m.result = nil
	m.clearSecret()
}

func (m *SubscriptionModal) clearSecret() {
	m.url = ""
	m.reveal = false
	m.name = ""
	m.form = nil
	m.lastFormView = ""
	m.hint = ""
}

// toggleReveal explicitly reveals or hides the URL while it is the focused
// field. Huh replaces field pointers on every update, so we re-fetch the
// focused field each time and force a benign rebuild; never retain the pointer.
func focusedKey(f *huh.Form) string {
	if f == nil {
		return ""
	}
	if field := f.GetFocusedField(); field != nil {
		return field.GetKey()
	}
	return ""
}

func (m *SubscriptionModal) hideReveal() {
	m.reveal = false
	if strings.HasPrefix(m.hint, "URL revealed") {
		m.hint = ""
	}
	if m.form == nil {
		return
	}
	if in, ok := m.form.GetFocusedField().(*huh.Input); ok && in.GetKey() == "url" {
		in.EchoMode(huh.EchoModePassword)
		m.form.Update(tea.WindowSizeMsg{Width: m.formW, Height: m.formH})
	}
}

func (m *SubscriptionModal) toggleReveal() {
	if m.form == nil {
		return
	}
	in, ok := m.form.GetFocusedField().(*huh.Input)
	if !ok || in.GetKey() != "url" {
		m.hint = "Focus the URL field (Tab/Shift+Tab), then Ctrl+R to reveal or hide it."
		m.syncFormSize()
		return
	}
	m.reveal = !m.reveal
	if m.reveal {
		in.EchoMode(huh.EchoModeNormal)
		m.hint = "URL revealed for this edit only. Ctrl+R hides it again."
	} else {
		in.EchoMode(huh.EchoModePassword)
		m.hint = ""
	}
	// Force Huh's group viewport to rebuild; the focused field stays focused.
	m.form.Update(tea.WindowSizeMsg{Width: m.formW, Height: m.formH})
	m.syncFormSize()
}

func (m *SubscriptionModal) buildForm() {
	fields := []huh.Field{
		huh.NewInput().
			Key("name").
			Title("Display name (optional)").
			Placeholder("Personal").
			Value(&m.name).
			CharLimit(120),
		huh.NewInput().
			Key("url").
			Title("Source URL").
			Placeholder("https://provider.example/subscription").
			Value(&m.url).
			EchoMode(huh.EchoModePassword).
			CharLimit(8192).
			Validate(validateURLField(m.edit)),
	}
	if m.opts.ProxyAvailable || m.edit {
		fetchOptions := []huh.Option[string]{
			huh.NewOption("Direct", "direct"),
		}
		if m.opts.ProxyAvailable {
			fetchOptions = append(fetchOptions, huh.NewOption("Through active proxy", "proxy"))
		} else if m.fetch == "proxy" {
			fetchOptions = append(fetchOptions, huh.NewOption("Through active proxy (current)", "proxy"))
		}
		if m.fetch != "direct" && m.fetch != "proxy" {
			fetchOptions = append(fetchOptions, huh.NewOption(m.fetch, m.fetch))
		}
		fields = append(fields, huh.NewSelect[string]().
			Key("fetch").
			Title("Fetch mode").
			Options(fetchOptions...).
			Value(&m.fetch).
			Height(4))
	} else {
		// Direct is the only daemon-supported bootstrap mode. Keep a fixed,
		// visible value instead of a no-op selector.
		fields = append(fields, huh.NewNote().
			Title("Fetch mode").
			Description("Direct (only mode available for this daemon)"))
	}
	fields = append(fields,
		huh.NewInput().
			Key("interval").
			Title("Refresh interval").
			Placeholder("6h").
			Value(&m.interval).
			CharLimit(16).
			Validate(validateIntervalField),
		huh.NewConfirm().
			Key("enabled").
			Title("Enabled").
			Affirmative("Yes").
			Negative("No").
			Value(&m.enabled),
	)

	group := huh.NewGroup(fields...).
		WithShowHelp(false).
		WithShowErrors(true)
	m.lastFormView = ""
	m.form = huh.NewForm(group).
		WithShowHelp(false).
		WithShowErrors(true).
		WithTheme(huhTheme(m.deps.Theme))
	m.syncFormSize()
}

func (m *SubscriptionModal) rebuildForm() {
	if m.form == nil {
		return
	}
	focused := ""
	if f := m.form.GetFocusedField(); f != nil {
		focused = f.GetKey()
	}
	m.buildForm()
	m.focusKey(focused)
	m.syncFormSize()
}

// focusKey moves Huh's own focus back to the named field after a rebuild. Huh
// has no exported focus-by-key call, so this uses its synchronous NextField
// command (which returns a message only, never starts a program).
func (m *SubscriptionModal) focusKey(key string) {
	if key == "" || m.form == nil {
		return
	}
	for i := 0; i < 8; i++ {
		f := m.form.GetFocusedField()
		if f == nil || f.GetKey() == key {
			return
		}
		m.form.NextField()
	}
}

func (m *SubscriptionModal) syncFormSize() {
	if m.form == nil || m.width <= 0 || m.height <= 0 {
		return
	}
	inner := components.PanelInner(layout.Rect{X: 0, Y: 0, W: m.width, H: m.height}, 1, 0, false)
	bodyH := max(0, inner.H-2) // title + footer
	notes := m.notes(max(1, inner.W))
	noteRows := 0
	if notes != "" {
		noteRows = components.Lines(notes)
	}
	errRows := 0
	if err := m.errorView(max(1, inner.W)); err != "" {
		errRows = components.Lines(err)
	}
	hintRows := 1
	if m.form != nil && len(m.form.Errors()) > 0 {
		// Huh moves the validation footer into the group view; drop our hint
		// line so the error remains visible instead of being clipped.
		hintRows = 0
	}
	reserved := noteRows + errRows + hintRows + 1 // Huh frame slack
	m.formW = max(1, inner.W)
	m.formH = max(2, bodyH-reserved)
	m.form.WithWidth(m.formW)
	m.form.WithHeight(m.formH)
}

func (m *SubscriptionModal) notes(width int) string {
	var lines []string
	if m.opts.Offline {
		lines = append(lines, m.deps.Theme.Styles.Danger.Render(components.Wrap("DAEMON UNREACHABLE — this form is a local draft. Reconnect before submitting.", width)))
	}
	if m.edit {
		if m.origin != "" {
			lines = append(lines, m.deps.Theme.Styles.Muted.Render(components.ClipTail("Current source: "+m.origin, width, m.deps.Theme.Symbols.Ellipsis)))
		}
		lines = append(lines, m.deps.Theme.Styles.Muted.Render(components.Wrap("The stored URL is not loaded. Leave the URL field empty to keep it; type a replacement only if you intend to replace it.", width)))
	} else {
		lines = append(lines, m.deps.Theme.Styles.Muted.Render(components.Wrap("Paste the full subscription URL. Credentials stay private and are never shown in lists.", width)))
	}
	if m.hint != "" {
		lines = append(lines, m.deps.Theme.Styles.Warning.Render(components.Wrap(m.hint, width)))
	}
	if m.opts.ProxyAvailable {
		lines = append(lines, m.deps.Theme.Styles.Muted.Render("Through active proxy uses the current working SOCKS5 path."))
	}
	return strings.Join(lines, "\n")
}

func (m *SubscriptionModal) formView() string {
	if m.form != nil {
		if v := m.form.View(); v != "" {
			return v
		}
	}
	return m.lastFormView
}

func (m *SubscriptionModal) errorView(width int) string {
	if m.errText == "" {
		return ""
	}
	return m.deps.Theme.Styles.Danger.Render(components.Wrap(m.errText, width))
}

func (m *SubscriptionModal) footer(submitLabel string) string {
	t := m.deps.Theme
	cancel := t.Styles.Button.Render("[ Cancel ]")
	submit := t.Styles.ButtonPrimary.Render("[ " + submitLabel + " ]")
	if m.pending {
		return cancel + " " + t.Styles.ButtonDisabled.Render("[ "+m.spinnerText()+" Working ]")
	}
	if m.opts.Offline {
		return cancel + " " + t.Styles.ButtonDisabled.Render("[ "+submitLabel+" ]")
	}
	return cancel + " " + submit
}

func (m *SubscriptionModal) spinnerText() string {
	if m.deps.Theme.ReducedMotion {
		return m.deps.Theme.Symbols.Ellipsis
	}
	return "|"
}

// huhAdapter is the explicit pages.FormAdapter bridge. It never owns a program;
// it only adapts Huh's Update return type for callers that drive Form().
type huhAdapter struct{ m *SubscriptionModal }

func (a huhAdapter) Init() tea.Cmd { return a.m.Init() }

func (a huhAdapter) Update(msg tea.Msg) (pages.FormAdapter, tea.Cmd) {
	if a.m.form == nil || a.m.closed {
		return a, nil
	}
	next, cmd := a.m.form.Update(msg)
	if f, ok := next.(*huh.Form); ok {
		a.m.form = f
	}
	a.m.syncFormSize()
	return a, cmd
}

func (a huhAdapter) View(width, height int) string {
	if a.m.form == nil {
		return components.FitBlock("", width, height)
	}
	return components.FitBlock(a.m.form.View(), width, height)
}

func (a huhAdapter) Valid() bool { return a.m.Submit() != nil }

func (a huhAdapter) Submit() tea.Msg { return a.m.Submit() }

func (a huhAdapter) Reset() { a.m.Reset() }

func validateURLField(edit bool) func(string) error {
	return func(value string) error {
		if value == "" && edit {
			return nil
		}
		if value == "" {
			return errors.New("source URL is required")
		}
		if !validateURL(value) {
			return errors.New("enter a single-line http(s) URL with a host")
		}
		return nil
	}
}

func validateURL(value string) bool {
	if value == "" || strings.ContainsAny(value, "\r\n\x00 \t") {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	u, err := url.Parse(value)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

func validateIntervalField(value string) error {
	_, err := parseInterval(value)
	return err
}

func parseInterval(value string) (time.Duration, error) {
	trimmed := strings.TrimSpace(value)
	if strings.HasSuffix(trimmed, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(trimmed, "d"))
		if err != nil {
			return 0, fmt.Errorf("refresh interval must look like 30m, 6h or 1d")
		}
		trimmed = strconv.Itoa(n*24) + "h"
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("refresh interval must look like 30m, 6h or 1d")
	}
	if d < time.Minute {
		return 0, fmt.Errorf("refresh interval must be at least 1m")
	}
	if d > 30*24*time.Hour {
		return 0, fmt.Errorf("refresh interval must be at most 720h")
	}
	return d, nil
}

func formatInterval(d time.Duration) string {
	if d <= 0 {
		d = DefaultRefreshInterval
	}
	if d%time.Hour == 0 {
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	if d%time.Minute == 0 {
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return d.String()
}

func normalizeFetchMode(value string) string {
	value = components.SanitizeLine(value)
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "proxy", "through_proxy", "through-proxy":
		return "proxy"
	case "direct", "":
		return "direct"
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

func sanitizeSubscription(sub viewmodel.SubscriptionView) viewmodel.SubscriptionView {
	sub.Name = components.SanitizeLine(sub.Name)
	sub.FetchMode = components.SanitizeLine(sub.FetchMode)
	sub.RedactedURL = components.SanitizeLine(sub.RedactedURL)
	return sub
}

func safeOrigin(redacted string) string {
	redacted = strings.TrimSpace(redacted)
	if redacted == "" {
		return ""
	}
	u, err := url.Parse(redacted)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	var rpcErr *client.RPCError
	if errors.As(err, &rpcErr) {
		if rpcErr.Message != "" {
			return redactText(components.SanitizeLine(rpcErr.Message))
		}
		return redactText(components.SanitizeLine(err.Error()))
	}
	if errors.Is(err, context.Canceled) {
		return "request canceled"
	}
	return redactText(components.SanitizeLine(err.Error()))
}

var urlPattern = regexp.MustCompile(`(?i)https?://[^\s"\']+`)

func redactText(text string) string {
	return urlPattern.ReplaceAllStringFunc(text, func(match string) string {
		trimmed := strings.TrimRight(match, "),.;:")
		suffix := match[len(trimmed):]
		origin := safeOrigin(trimmed)
		if origin == "" {
			origin = "https://…"
		}
		return origin + suffix
	})
}

func isRevisionConflict(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *client.RPCError
	if errors.As(err, &rpcErr) {
		return rpcErr.Code == kurclv1.ErrorCode_ERROR_CODE_REVISION_CONFLICT
	}
	return false
}

func clamp(v, low, high int) int {
	if high < low {
		high = low
	}
	return min(max(v, low), high)
}
