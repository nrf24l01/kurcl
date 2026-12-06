package settings

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

var testNow = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func field(key, label, value string) viewmodel.ConfigFieldView {
	return viewmodel.ConfigFieldView{Key: key, Label: label, Value: value, ReadOnly: true}
}

func secretField(key, label, value string) viewmodel.ConfigFieldView {
	f := field(key, label, value)
	f.Secret = true
	return f
}

func cat(name, label string, fields ...viewmodel.ConfigFieldView) viewmodel.ConfigCategoryView {
	return viewmodel.ConfigCategoryView{Name: name, Label: label, Fields: fields}
}

func baseConfig() viewmodel.ConfigView {
	return viewmodel.ConfigView{
		Loaded:   true,
		ReadOnly: true,
		Path:     "/home/user/.config/kurcl/config.yaml",
		Revision: 12,
		Status:   viewmodel.ConfigApplyNotApplied,
		YAML:     "daemon:\n  auto_connect: true\ncore:\n  type: mihomo\n",
		Categories: []viewmodel.ConfigCategoryView{
			cat("general", "General", field("auto_connect", "Auto connect", "true")),
			cat("socks5", "SOCKS5",
				field("listen", "Listen", "127.0.0.1"),
				field("port", "Port", "1080"),
				field("direct_fallback", "Direct fallback", "disabled"),
				field("udp_associate", "UDP associate", "unknown"),
			),
			cat("core", "Core", field("binary", "Binary", "/usr/bin/mihomo")),
			cat("selector", "Selection",
				field("strategy", "Strategy", "sticky-lowest-latency"),
				field("selection_timeout", "Selection timeout", "60s"),
				field("cooldown.initial", "Cooldown initial", "30s"),
				field("cooldown.maximum", "Cooldown maximum", "5m"),
			),
			cat("healthcheck", "Health check",
				field("active_interval", "Active interval", "10s"),
				field("standby_interval", "Standby interval", "2m"),
				field("concurrency", "Concurrency", "8"),
				field("failure_threshold", "Failure threshold", "2"),
				field("max_result_age", "Max result age", "2m"),
				field("vpn_connect.url", "VPN URL", "https://www.gstatic.com/generate_204"),
				field("fallback_connect.url", "Fallback URL", "https://cp.cloudflare.com/generate_204"),
				field("ping.url", "Ping URL", "https://www.gstatic.com/generate_204"),
				field("ping.samples", "Ping samples", "3"),
				field("ping.aggregation", "Ping aggregation", "median"),
				field("vpn_connect.timeout", "VPN timeout", "5s"),
			),
			cat("subscriptions", "Subscriptions",
				field("refresh_interval", "Refresh interval", "6h"),
				field("fetch_mode", "Fetch mode", "direct"),
				field("max_nodes", "Max nodes", "5000"),
			),
			cat("logging", "Logging",
				field("level", "Level", "info"),
				field("format", "Format", "text"),
			),
		},
	}
}

func baseSnapshot() viewmodel.Snapshot {
	cfg := baseConfig()
	checks := viewmodel.ChecksView{
		NodeID: "node-1", Present: true,
		Primary:  viewmodel.CheckView{Kind: viewmodel.CheckKindVPN, Outcome: viewmodel.CheckOutcomePass, Target: "https://www.gstatic.com/generate_204", ExpectedStatus: 204, StatusCode: 204, LatencyMS: ptr(24.0)},
		Fallback: viewmodel.CheckView{Kind: viewmodel.CheckKindFallback, Outcome: viewmodel.CheckOutcomeNotNeeded},
		Ping:     viewmodel.CheckView{Kind: viewmodel.CheckKindPing, Outcome: viewmodel.CheckOutcomePass, LatencyMS: ptr(24.0), SamplesTotal: 3, SamplesFailed: 0},
	}
	diag := viewmodel.DiagnosticsView{
		CoreID: "mihomo", BinaryPath: "/usr/bin/mihomo", InstalledVersion: "v1.19.34", RequiredVersion: "v1.19.34",
		ProcessState: viewmodel.CoreStateStopped,
		VersionCheck: viewmodel.CapabilityStatusView{Name: "Version check", Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityReady},
		Capabilities: []viewmodel.CapabilityStatusView{
			{Name: "Runtime selection", Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityStopped, Reason: viewmodel.Reason{Code: viewmodel.ReasonCoreStopped, Message: "core not running"}},
			{Name: "VLESS / XHTTP", Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityStopped, Reason: viewmodel.Reason{Code: viewmodel.ReasonCoreStopped}},
			{Name: "Traffic stream", Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityStopped, Reason: viewmodel.Reason{Code: viewmodel.ReasonCoreStopped}},
			{Name: "Daemon logs", Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityReady, Reason: viewmodel.Reason{Code: viewmodel.ReasonNone, Message: "independent of core"}},
		},
		Loaded: true,
	}
	return viewmodel.Snapshot{
		Revision: 6,
		Status: viewmodel.DaemonView{
			State:         viewmodel.StateConnected,
			Desired:       viewmodel.DesiredAuto,
			AppVersion:    "0.4.0",
			ConfigPath:    cfg.Path,
			Uptime:        18*time.Minute + 42*time.Second,
			Core:          viewmodel.CoreStatusView{ID: "mihomo", Version: "v1.19.34", State: viewmodel.CoreStateStopped},
			SOCKS5Address: "127.0.0.1:1080",
			SOCKS5:        viewmodel.SOCKS5View{ConfiguredAddress: "127.0.0.1:1080", State: viewmodel.ListenerConfigured},
			Selection:     viewmodel.SelectionView{NodeID: "node-1", Generation: 4, SelectedAt: &testNow},
			TrafficStream: viewmodel.CapabilityStatusView{Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityStopped, Reason: viewmodel.Reason{Code: viewmodel.ReasonCoreStopped}},
			LogStream:     viewmodel.CapabilityStatusView{Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityReady},
			LogSources: []viewmodel.LogSourceView{
				{Source: "daemon", Status: viewmodel.CapabilityStatusView{Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityReady}},
				{Source: "core", Status: viewmodel.CapabilityStatusView{Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityStopped, Reason: viewmodel.Reason{Code: viewmodel.ReasonCoreStopped, Message: "core is stopped"}}},
			},
		},
		Pool:        viewmodel.PoolView{Imported: 18, Eligible: 18, Loaded: 0, Tested: 0, Incompatible: 4},
		Checks:      checks,
		Config:      cfg,
		Diagnostics: diag,
	}
}

func ptr[T any](v T) *T { return &v }

func newSettings(t *testing.T, snap viewmodel.Snapshot) *Model {
	t.Helper()
	m := New(pages.Deps{Clock: pages.RealClock{}, Theme: theme.DarkTheme(), Keys: keymap.Default()}).(*Model)
	m.SetSnapshot(snap)
	return m
}

func resizeSettings(m *Model, w, h int) layout.Rect {
	body := layout.Compute(w, h).Body
	if body.Empty() {
		body = layout.Rect{W: max(1, w), H: max(1, h)}
	}
	m.Resize(body)
	return body
}

func assertBounds(t *testing.T, out string, rect layout.Rect) {
	t.Helper()
	if rect.Empty() {
		if out != "" {
			t.Fatalf("empty rect rendered %q", out)
		}
		return
	}
	lines := strings.Split(out, "\n")
	if len(lines) != rect.H {
		t.Fatalf("height = %d, want %d\n%s", len(lines), rect.H, out)
	}
	for i, line := range lines {
		if got := components.CellWidth(line); got != rect.W {
			t.Fatalf("line %d width = %d, want %d: %q", i, got, rect.W, line)
		}
	}
}

func keyMsg(c rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: c, Text: string(c)} }

func cmdMsg(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("nil command")
	}
	return cmd()
}

func lineWith(out, needle string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

func TestF06SettingsLogsIndependentOfCore(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryLogging)
	out := m.View(rect)
	assertBounds(t, out, rect)
	daemon := lineWith(out, "Daemon log stream")
	if !strings.Contains(daemon, "READY") || !strings.Contains(daemon, "SUPPORTED") {
		t.Fatalf("daemon log stream = %q", daemon)
	}
	core := lineWith(out, "Core log source")
	if !strings.Contains(core, "STOPPED") || !strings.Contains(core, "SUPPORTED") {
		t.Fatalf("core log source = %q", core)
	}
	if strings.Contains(core, "UNSUPPORTED") {
		t.Fatalf("core stopped incorrectly rendered as unsupported: %q", core)
	}
	if !strings.Contains(out, "CORE_STOPPED") {
		t.Fatalf("typed core reason missing:\n%s", out)
	}
}

func TestF07VersionDetectionBlocked(t *testing.T) {
	snap := baseSnapshot()
	snap.Diagnostics.InstalledVersion = ""
	snap.Diagnostics.VersionDetectionError = "exec: \"mihomo\": executable file not found in $PATH"
	snap.Diagnostics.RequiredVersion = "1.19.34"
	snap.Diagnostics.ProcessState = viewmodel.CoreStateError
	snap.Diagnostics.VersionCheck = viewmodel.CapabilityStatusView{
		Name: "Version check", Support: viewmodel.SupportUnknown, Availability: viewmodel.AvailabilityBlocked,
		Reason: viewmodel.Reason{Code: viewmodel.ReasonVersionDetectionFailed, Message: "cannot determine installed version"},
	}
	snap.Diagnostics.Capabilities[0] = viewmodel.CapabilityStatusView{
		Name: "Runtime selection", Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityBlocked,
		Reason: viewmodel.Reason{Code: viewmodel.ReasonVersionMismatch, Message: "declared minimum 1.19.34"},
	}
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory("diagnostics")
	out := m.View(rect)
	assertBounds(t, out, rect)
	if !strings.Contains(out, "executable file not found") {
		t.Fatalf("detection error missing:\n%s", out)
	}
	if !strings.Contains(out, "1.19.34") {
		t.Fatalf("required version missing:\n%s", out)
	}
	if !strings.Contains(out, "VERSION_DETECTION_FAILED") {
		t.Fatalf("version reason code missing:\n%s", out)
	}
	row := lineWith(m.detailContent, "Runtime selection")
	if strings.Contains(row, "UNSUPPORTED") {
		t.Fatalf("version-blocked feature mislabeled unsupported: %q", row)
	}
	if !strings.Contains(row, "SUPPORTED") || !strings.Contains(row, "BLOCKED") {
		t.Fatalf("capability axes not separate: %q", row)
	}
}

func TestF13TrafficUnsupportedDistinctUnknown(t *testing.T) {
	snap := baseSnapshot()
	snap.Status.TrafficStream = viewmodel.CapabilityStatusView{
		Support: viewmodel.SupportUnsupported, Availability: viewmodel.AvailabilityReady,
		Reason: viewmodel.Reason{Code: viewmodel.ReasonCapabilityUnsupported, Message: "adapter does not implement traffic metrics"},
	}
	snap.Diagnostics.Capabilities = append([]viewmodel.CapabilityStatusView{
		{Name: "Traffic stream", Support: viewmodel.SupportUnsupported, Availability: viewmodel.AvailabilityReady, Reason: viewmodel.Reason{Code: viewmodel.ReasonCapabilityUnsupported, Message: "adapter does not implement traffic metrics"}},
		{Name: "Future feature", Support: viewmodel.SupportUnknown, Availability: viewmodel.AvailabilityUnknown, Reason: viewmodel.Reason{Code: viewmodel.ReasonCapabilityUnknown}},
	}, snap.Diagnostics.Capabilities...)
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryDiagnostics)
	out := m.View(rect)
	traffic := lineWith(m.detailContent, "Traffic stream")
	if !strings.Contains(traffic, "UNSUPPORTED") || !strings.Contains(traffic, "READY") {
		t.Fatalf("traffic unsupported row = %q", traffic)
	}
	future := lineWith(m.detailContent, "Future feature")
	if !strings.Contains(future, "UNKNOWN") {
		t.Fatalf("unknown row = %q", future)
	}
	if strings.Contains(future, "UNSUPPORTED") {
		t.Fatalf("unknown mislabeled unsupported: %q", future)
	}
	if !strings.Contains(out, "CAPABILITY_UNSUPPORTED") {
		t.Fatalf("typed unsupported reason missing:\n%s", out)
	}
}

func TestReloadRequiresConfirmationAndDoesNotMutateAppliedConfig(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	resizeSettings(m, 120, 40)
	before := m.snap.config
	next, cmd := m.Update(keyMsg('L'))
	m = next.(*Model)
	msg := cmdMsg(t, cmd)
	open, ok := msg.(pages.OpenModal)
	if !ok {
		t.Fatalf("L returned %#v", msg)
	}
	if _, ok := msg.(pages.ReloadConfig); ok {
		t.Fatal("L must not execute reload before confirmation")
	}
	modal, ok := open.Modal.(*confirmModal)
	if !ok {
		t.Fatalf("modal = %T", open.Modal)
	}
	if !reflect.DeepEqual(m.snap.config, before) {
		t.Fatal("applied config mutated before RPC")
	}
	// Default focus is Cancel: Enter must not confirm.
	nextModal, _ := modal.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	modal = nextModal.(*confirmModal)
	if modal.Closed() {
		t.Fatal("Enter confirmed a destructive reload while focus was Cancel")
	}
	nextModal, _ = modal.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	modal = nextModal.(*confirmModal)
	nextModal, _ = modal.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	modal = nextModal.(*confirmModal)
	if !modal.Closed() {
		t.Fatal("confirm did not close")
	}
	if _, ok := modal.Result().(pages.ReloadConfig); !ok {
		t.Fatalf("result = %#v", modal.Result())
	}
	if !reflect.DeepEqual(m.snap.config, before) {
		t.Fatal("applied config mutated by confirmation")
	}
	if !reflect.DeepEqual(m.snap.config.YAML, before.YAML) {
		t.Fatal("YAML mutated")
	}
}

func TestRestartAndEditControls(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	resizeSettings(m, 120, 40)
	next, cmd := m.Update(keyMsg('C'))
	m = next.(*Model)
	open := cmdMsg(t, cmd).(pages.OpenModal)
	modal := open.Modal.(*confirmModal)
	if !modal.Destructive() {
		t.Fatal("core restart must be marked destructive")
	}
	nextModal, _ := modal.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	modal = nextModal.(*confirmModal)
	nextModal, _ = modal.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	modal = nextModal.(*confirmModal)
	if _, ok := modal.Result().(pages.RestartCore); !ok {
		t.Fatalf("result = %#v", modal.Result())
	}

	next, cmd = m.Update(keyMsg('e'))
	m = next.(*Model)
	notify, ok := cmdMsg(t, cmd).(pages.Notify)
	if !ok {
		t.Fatal("e must explain the read-only policy, not open a fake editor")
	}
	if !strings.Contains(strings.ToLower(notify.Message), "read-only") {
		t.Fatalf("notify = %#v", notify)
	}
	if strings.Contains(notify.Detail, "config edit") {
		t.Fatalf("suggested a nonexistent command: %q", notify.Detail)
	}
	if !strings.Contains(notify.Detail, "kurctctl config reload") {
		t.Fatalf("real reload workflow missing: %q", notify.Detail)
	}
	if !strings.Contains(notify.Detail, m.snap.config.Path) {
		t.Fatalf("real config path missing: %q", notify.Detail)
	}
}

func TestRPCofflineDisablesLiveActions(t *testing.T) {
	snap := baseSnapshot()
	snap.RPCOffline = true
	snap.Stale = true
	m := newSettings(t, snap)
	resizeSettings(m, 120, 40)
	for _, a := range m.Hints() {
		if a == keymap.ActionReloadConfig || a == keymap.ActionRestartCore {
			t.Fatalf("live action %s advertised while RPC offline", a)
		}
	}
	next, cmd := m.Update(keyMsg('L'))
	m = next.(*Model)
	msg := cmdMsg(t, cmd)
	if _, ok := msg.(pages.OpenModal); ok {
		t.Fatal("reload modal opened while RPC offline")
	}
	if _, ok := msg.(pages.Notify); !ok {
		t.Fatalf("offline reload must explain, got %#v", msg)
	}
	if out := m.View(m.rect); !strings.Contains(out, "RPC OFFLINE") && !strings.Contains(out, "RPC offline") {
		t.Fatalf("offline state missing:\n%s", out)
	}
}

func TestDraftRevisionGuard(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	before := m.snap.config
	if err := m.ValidateDraft(Draft{Revision: 99}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("mismatched revision err = %v, want ErrRevisionConflict", err)
	}
	if err := m.ValidateDraft(Draft{Revision: 12}); !errors.Is(err, ErrReadOnlyConfig) {
		t.Fatalf("read-only err = %v, want ErrReadOnlyConfig", err)
	}
	if m.WriteSupported() {
		t.Fatal("write path advertised without a typed RPC")
	}
	if !reflect.DeepEqual(m.snap.config, before) {
		t.Fatal("draft validation mutated applied config")
	}
}

func TestRestartRequiredNeverClaimsApplied(t *testing.T) {
	snap := baseSnapshot()
	snap.Config.Status = viewmodel.ConfigApplyApplied
	snap.Config.RestartRequired = []string{"core.binary"}
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryGeneral)
	out := m.View(rect)
	if !strings.Contains(out, "restart required") && !strings.Contains(out, "Restart required") {
		t.Fatalf("restart requirement missing:\n%s", out)
	}
	if !strings.Contains(out, "NOT APPLIED — restart required") {
		t.Fatalf("UI claimed runtime applied:\n%s", out)
	}
	if strings.Contains(out, "Apply state") && strings.Contains(strings.SplitN(out, "Apply state", 2)[1], "APPLIED") && !strings.Contains(out, "NOT APPLIED") {
		t.Fatalf("APPLIED prefix leaked with restart required:\n%s", out)
	}
}

func TestHealthCheckAppliedValuesAndNotNeeded(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryHealth)
	_ = m.View(rect)
	// The detail viewport is bounded; assert the full built content rather than
	// only the first screenful.
	for _, want := range []string{"https://www.gstatic.com/generate_204", "10s", "8", "2", "5s", "3", "median", "NOT NEEDED"} {
		if !strings.Contains(m.detailContent, want) {
			t.Fatalf("missing applied value %q:\n%s", want, m.detailContent)
		}
	}
	snap := baseSnapshot()
	snap.Config.Categories = nil
	m2 := newSettings(t, snap)
	resizeSettings(m2, 120, 40)
	m2.OpenCategory(CategoryHealth)
	_ = m2.View(m2.rect)
	if !strings.Contains(m2.detailContent, "Not reported by daemon") {
		t.Fatalf("missing-field state not explicit:\n%s", m2.detailContent)
	}
	if strings.Contains(m2.detailContent, "10s") {
		t.Fatalf("fabricated default interval:\n%s", m2.detailContent)
	}
}

func TestReadOnlyAndSecretFields(t *testing.T) {
	snap := baseSnapshot()
	snap.Config.Categories = append(snap.Config.Categories, cat("advanced", "Advanced", secretField("api_token", "API token", "super-secret-value")))
	m := newSettings(t, snap)
	rect := resizeSettings(m, 100, 30)
	m.OpenCategory(CategorySubscriptions)
	out := m.View(rect)
	if !strings.Contains(out, "Read-only") {
		t.Fatalf("read-only explanation missing:\n%s", out)
	}
	if strings.Contains(out, "super-secret-value") {
		t.Fatalf("secret value rendered:\n%s", out)
	}
}

func TestCategoryOpenAndCompactBack(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	rect := resizeSettings(m, 80, 24)
	if m.split {
		t.Fatal("80 columns must use the compact list/detail mode")
	}
	out := m.View(rect)
	assertBounds(t, out, rect)
	if !strings.Contains(out, "Categories") {
		t.Fatalf("category list missing:\n%s", out)
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(*Model)
	if !m.detailOpen || m.focus != keymap.FocusDetail {
		t.Fatal("Enter must open detail in compact mode")
	}
	out = m.View(rect)
	assertBounds(t, out, rect)
	if !strings.Contains(out, "Daemon") {
		t.Fatalf("detail not rendered:\n%s", out)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(*Model)
	if m.detailOpen {
		t.Fatal("Esc must return to the category list")
	}
	out = m.View(rect)
	if !strings.Contains(out, "Categories") {
		t.Fatalf("list not restored:\n%s", out)
	}
}

func TestOpenCategoryAliases(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	resizeSettings(m, 80, 24)
	m.OpenCategory("core diagnostics")
	if m.selectedCategory().name != CategoryDiagnostics {
		t.Fatalf("selected %q", m.selectedCategory().name)
	}
	m.OpenCategory("health")
	if m.selectedCategory().name != CategoryHealth {
		t.Fatalf("health alias selected %q", m.selectedCategory().name)
	}
	m.OpenCategory("raw yaml")
	if m.selectedCategory().name != CategoryRaw {
		t.Fatalf("raw alias selected %q", m.selectedCategory().name)
	}
}

func TestThemeAndSizeBounds(t *testing.T) {
	snap := baseSnapshot()
	for _, th := range theme.AllVariants() {
		for _, size := range [][2]int{{60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}, {40, 12}, {119, 30}, {120, 30}, {95, 24}, {96, 24}} {
			m := newSettings(t, snap)
			m.SetTheme(th)
			rect := resizeSettings(m, size[0], size[1])
			for _, category := range m.categories {
				m.OpenCategory(category.name)
				out := m.View(rect)
				assertBounds(t, out, rect)
				if th.Profile == theme.ProfileNone && strings.Contains(out, "\x1b[") {
					t.Fatalf("no-color output contains ANSI at %dx%d", size[0], size[1])
				}
				if out != m.View(rect) {
					t.Fatalf("View not pure for %s/%dx%d", category.name, size[0], size[1])
				}
			}
		}
	}
}

func TestFocusAndSplitBoundaries(t *testing.T) {
	snap := baseSnapshot()
	m := newSettings(t, snap)
	resizeSettings(m, 80, 24)
	if m.split {
		t.Fatal("80 columns must stay compact")
	}
	resizeSettings(m, 120, 30)
	if !m.split {
		t.Fatal("120 columns must split")
	}
	m.SetFocus(keymap.FocusPrimary)
	outPrimary := m.View(m.rect)
	if !strings.Contains(outPrimary, theme.DarkTheme().Symbols.Focus) {
		t.Fatalf("focused category marker missing:\n%s", outPrimary)
	}
	m.SetFocus(keymap.FocusDetail)
	outDetail := m.View(m.rect)
	if outPrimary == outDetail {
		t.Fatal("focus is not visually distinct")
	}
	if !hasHint(m.Hints(), keymap.ActionBack) {
		t.Fatal("Back hint missing for detail focus")
	}
	if hasHint(m.Hints(), keymap.ActionEdit) {
		t.Fatal("Edit hint advertised without a write RPC")
	}
	// 95/96 transition.
	m.SetFocus(keymap.FocusPrimary)
	resizeSettings(m, 95, 24)
	if m.split {
		t.Fatal("95 columns must stay compact")
	}
	resizeSettings(m, 96, 24)
	if !m.split {
		t.Fatal("96 columns must split when minimums fit")
	}
}

func hasHint(hints []keymap.Action, a keymap.Action) bool {
	for _, h := range hints {
		if h == a {
			return true
		}
	}
	return false
}

func TestTinyAllCategoriesNoTrap(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	rect := resizeSettings(m, 40, 12)
	for _, category := range m.categories {
		m.OpenCategory(category.name)
		out := m.View(rect)
		assertBounds(t, out, rect)
		if out == "" {
			t.Fatalf("empty tiny view for %s", category.name)
		}
	}
}

func TestGeneralAutoConnectConfiguredVsDesired(t *testing.T) {
	snap := baseSnapshot()
	snap.Config.Categories = append(snap.Config.Categories, cat("general", "General",
		field("auto_connect", "Auto connect", "true"),
		field("language", "Language", "en"),
	))
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryGeneral)
	_ = m.View(rect)
	if !strings.Contains(m.detailContent, "Auto connect (configured)") || !strings.Contains(m.detailContent, "true") {
		t.Fatalf("configured auto-connect missing:\n%s", m.detailContent)
	}
	if !strings.Contains(m.detailContent, "Desired connectivity") || !strings.Contains(m.detailContent, "AUTO") {
		t.Fatalf("desired connectivity missing:\n%s", m.detailContent)
	}
	if !strings.Contains(m.detailContent, "Language") {
		t.Fatalf("remaining general field missing:\n%s", m.detailContent)
	}
}

func TestDiagnosticsRejectedCountAndAppliedTruth(t *testing.T) {
	snap := baseSnapshot()
	snap.Pool.Incompatible = 4
	snap.Config.Status = viewmodel.ConfigApplyApplied
	snap.Config.RestartRequired = []string{"core.binary"}
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryDiagnostics)
	_ = m.View(rect)
	if !strings.Contains(m.detailContent, "Rejected / incompatible") || !strings.Contains(m.detailContent, "4") {
		t.Fatalf("rejected count missing:\n%s", m.detailContent)
	}
	if !strings.Contains(m.detailContent, "NOT APPLIED — restart required") {
		t.Fatalf("diagnostics claimed applied:\n%s", m.detailContent)
	}
	if strings.Contains(m.detailContent, "Apply state        APPLIED") {
		t.Fatalf("APPLIED prefix leaked in diagnostics:\n%s", m.detailContent)
	}
}

func TestRawFooterOfflineDoesNotAdvertiseActions(t *testing.T) {
	snap := baseSnapshot()
	snap.RPCOffline = true
	snap.Stale = true
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryRaw)
	out := m.View(rect)
	if !strings.Contains(out, "RPC offline") {
		t.Fatalf("offline footer missing:\n%s", out)
	}
	if strings.Contains(out, "L reload") || strings.Contains(out, "C restart") {
		t.Fatalf("offline footer advertises disabled actions:\n%s", out)
	}
	assertBounds(t, out, rect)
}

func TestWildcardBindWarnsNonLoopback(t *testing.T) {
	for _, addr := range []string{":1080", "0.0.0.0:1080", "[::]:1080"} {
		snap := baseSnapshot()
		snap.Status.SOCKS5 = viewmodel.SOCKS5View{ConfiguredAddress: addr, State: viewmodel.ListenerConfigured}
		m := newSettings(t, snap)
		rect := resizeSettings(m, 120, 40)
		m.OpenCategory(CategorySOCKS5)
		_ = m.View(rect)
		if !strings.Contains(m.detailContent, "not loopback") {
			t.Fatalf("wildcard bind %q not warned:\n%s", addr, m.detailContent)
		}
	}
	for _, addr := range []string{"127.0.0.1:1080", "localhost:1080", "[::1]:1080"} {
		snap := baseSnapshot()
		snap.Status.SOCKS5 = viewmodel.SOCKS5View{ConfiguredAddress: addr, State: viewmodel.ListenerConfigured}
		m := newSettings(t, snap)
		rect := resizeSettings(m, 120, 40)
		m.OpenCategory(CategorySOCKS5)
		_ = m.View(rect)
		if strings.Contains(m.detailContent, "not loopback") {
			t.Fatalf("loopback bind %q wrongly warned:\n%s", addr, m.detailContent)
		}
	}
}

func TestConfirmReturnFocusMatchesOrigin(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	resizeSettings(m, 120, 40)
	for _, focus := range []keymap.Focus{keymap.FocusPrimary, keymap.FocusDetail, keymap.FocusActions} {
		m.SetFocus(focus)
		next, cmd := m.Update(keyMsg('L'))
		m = next.(*Model)
		open := cmdMsg(t, cmd).(pages.OpenModal)
		modal := open.Modal.(*confirmModal)
		if got := modal.ReturnFocus(); got != focus {
			t.Fatalf("ReturnFocus = %v, want %v", got, focus)
		}
	}
}

func TestConfirmShiftTabMovesFocusBackwards(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	resizeSettings(m, 120, 40)
	next, cmd := m.Update(keyMsg('C'))
	m = next.(*Model)
	modal := cmdMsg(t, cmd).(pages.OpenModal).Modal.(*confirmModal)
	if modal.focus != focusCancel {
		t.Fatal("default focus must be Cancel")
	}
	nextModal, _ := modal.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	modal = nextModal.(*confirmModal)
	if modal.focus != focusConfirm {
		t.Fatal("Tab did not move to Confirm")
	}
	nextModal, _ = modal.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	modal = nextModal.(*confirmModal)
	if modal.focus != focusCancel {
		t.Fatal("Shift+Tab did not move back to Cancel")
	}
}
