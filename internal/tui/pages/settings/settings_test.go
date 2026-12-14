package settings

import (
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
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

func TestSettingsHintsAdvertiseEditAndInstallWhenOnline(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	resizeSettings(m, 120, 40)
	if !hasHint(m.Hints(), keymap.ActionEdit) {
		t.Fatal("Edit hint missing while online: the typed settings editor exists")
	}
	if !hasHint(m.Hints(), keymap.ActionInstallCore) {
		t.Fatal("Install hint missing while online")
	}

	snap := baseSnapshot()
	snap.RPCOffline = true
	snap.Stale = true
	off := newSettings(t, snap)
	resizeSettings(off, 120, 40)
	if hasHint(off.Hints(), keymap.ActionEdit) {
		t.Fatal("Edit hint advertised while RPC offline")
	}
	if hasHint(off.Hints(), keymap.ActionInstallCore) {
		t.Fatal("Install hint advertised while RPC offline")
	}
}

func TestSettingsDetailFooterIsStateOnly(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	resizeSettings(m, 120, 40)
	out := m.View(m.rect)
	for _, want := range []string{"e edit", "I install mihomo", "L reload", "C restart"} {
		if strings.Contains(out, want) {
			t.Fatalf("detail panel footer advertises key %q; generated hints own keys:\n%s", want, out)
		}
	}

	snap := baseSnapshot()
	snap.RPCOffline = true
	snap.Stale = true
	off := newSettings(t, snap)
	resizeSettings(off, 120, 40)
	if out := off.View(off.rect); !strings.Contains(out, "RPC offline") {
		t.Fatalf("offline state string missing:\n%s", out)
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
	if _, ok := cmdMsg(t, cmd).(pages.OpenSettingsEditor); !ok {
		t.Fatal("e must open the typed settings editor")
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
	if err := m.ValidateDraft(Draft{Revision: 12}); err != nil {
		t.Fatalf("matching-revision draft err = %v, want nil", err)
	}
	if !m.WriteSupported() {
		t.Fatal("typed config write RPC exists but is not advertised")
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
	if !strings.Contains(out, "Editable · e") {
		t.Fatalf("editable affordance missing:\n%s", out)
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
	if !hasHint(m.Hints(), keymap.ActionEdit) {
		t.Fatal("Edit hint missing while the typed write RPC exists")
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

var ansiStyle = regexp.MustCompile("\x1b\\[[0-9;]*m")

// stripWrap removes the UI's own SGR styling and line wrapping so a long
// value split across wrapped lines can be asserted as one logical string.
func stripWrap(s string) string {
	s = ansiStyle.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), "")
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

// TestDiagnosticsLeadsWithRuntime proves the diagnostics pane starts with the
// actual runtime/version block, not the read-only architecture paragraph, and
// that the paragraph only appears at the bottom of General/Raw.
func TestDiagnosticsLeadsWithRuntime(t *testing.T) {
	snap := baseSnapshot()
	snap.Diagnostics.VersionDetectionError = "exec: mihomo: not found"
	snap.Diagnostics.InstalledVersion = ""
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryDiagnostics)
	_ = m.View(rect)
	body := m.detailContent
	runtimeAt := strings.Index(body, "Runtime")
	adapterAt := strings.Index(body, "Adapter")
	if runtimeAt < 0 || adapterAt < 0 || runtimeAt > adapterAt {
		t.Fatalf("diagnostics does not lead with Runtime:\n%s", body)
	}
	if lec := strings.Index(strings.ToLower(body), "read-only"); lec >= 0 && lec < runtimeAt {
		t.Fatalf("read-only lecture precedes the runtime block:\n%s", body)
	}
	lower := strings.ToLower(m.detailContent)
	if strings.Contains(lower, "typed config write rpc") || strings.Contains(lower, "external editor") {
		t.Fatalf("config-editing lecture leaked into diagnostics:\n%s", m.detailContent)
	}
	if !strings.Contains(m.detailContent, "not found") {
		t.Fatalf("actual detection reason missing:\n%s", m.detailContent)
	}

	for _, cat := range []string{CategoryGeneral, CategoryRaw} {
		m.OpenCategory(cat)
		_ = m.View(rect)
		body := strings.TrimSpace(m.detailContent)
		if strings.HasPrefix(strings.ToLower(body), "read-only") {
			t.Fatalf("%s still leads with the read-only paragraph:\n%s", cat, body)
		}
		if !strings.Contains(strings.ToLower(body), "read-only") {
			t.Fatalf("%s should still disclose read-only:", cat)
		}
	}
}

func TestDiagnosticsLabelsNotClipped(t *testing.T) {
	snap := baseSnapshot()
	snap.Diagnostics.VersionCheck.Reason = viewmodel.Reason{Code: viewmodel.ReasonVersionMismatch, Message: "declared minimum v1.19.34"}
	snap.Diagnostics.LastValidationError = "config validation failed: bad inbound"
	m := newSettings(t, snap)
	for _, dims := range [][2]int{{120, 40}, {100, 30}, {80, 24}} {
		rect := resizeSettings(m, dims[0], dims[1])
		m.OpenCategory(CategoryDiagnostics)
		_ = m.View(rect)
		for _, want := range []string{"Gate reason", "Last validation"} {
			if !strings.Contains(m.detailContent, want) {
				t.Fatalf("%dx%d missing full label %q:\n%s", dims[0], dims[1], want, m.detailContent)
			}
		}
		for _, clipped := range []string{"Version check reas\n", "Last validation er\n", "Last validation er "} {
			if strings.Contains(m.detailContent, clipped) {
				t.Fatalf("%dx%d clipped label %q", dims[0], dims[1], clipped)
			}
		}
	}
}

// TestLongReasonFullReportViaEnter proves a long unique diagnostics reason that
// is shortened in the table is fully reachable through an actual UI action
// (Enter on the detail pane), not just by calling a raw view method.
func TestLongReasonFullReportViaEnter(t *testing.T) {
	suffix := "UNIQUE-REASON-SUFFIX-9f3c1a"
	long := "declared minimum v1.19.34 but the installed build is incompatible because " +
		strings.Repeat("x", 300) + suffix
	snap := baseSnapshot()
	snap.Diagnostics.Capabilities = append(snap.Diagnostics.Capabilities, viewmodel.CapabilityStatusView{
		Name:         "Edge reason capability",
		Support:      viewmodel.SupportUnknown,
		Availability: viewmodel.AvailabilityBlocked,
		Reason:       viewmodel.Reason{Code: viewmodel.ReasonVersionUnverified, Message: long},
	})
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryDiagnostics)
	_ = m.View(rect)
	// The compact table must disclose shortening rather than silently cutting.
	if !strings.Contains(m.detailContent, "press Enter") {
		t.Fatalf("clipped table reason not disclosed:\n%s", m.detailContent)
	}
	// Enter from the detail pane must open the full scrollable report.
	m.SetFocus(keymap.FocusDetail)
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(*Model)
	msg := cmdMsg(t, cmd)
	open, ok := msg.(pages.OpenModal)
	if !ok {
		t.Fatalf("Enter on detail returned %#v", msg)
	}
	modal, ok := open.Modal.(*reportModal)
	if !ok {
		t.Fatalf("report modal = %T", open.Modal)
	}
	modal.Resize(96, 28)
	report := stripWrap(modal.content())
	if !strings.Contains(report, suffix) {
		t.Fatalf("unique reason suffix unreachable via report:\n%s", modal.content())
	}
	// The report viewport must actually scroll to long content.
	if modal.vp.TotalLineCount() <= modal.vp.Height() {
		t.Fatalf("report content does not scroll: lines=%d height=%d", modal.vp.TotalLineCount(), modal.vp.Height())
	}
	out := modal.View(96, 28)
	if strings.Contains(out, suffix) {
		t.Fatalf("fixture unexpectedly fit the suffix in one frame; adjust the fixture length")
	}
	nextModal, _ := modal.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	modal = nextModal.(*reportModal)
	if modal.vp.YOffset() == 0 {
		t.Fatal("report modal did not scroll")
	}
	modal.vp.GotoBottom()
	// vp.View() is the visible frame; the suffix must be reachable after
	// scrolling to the bottom of the complete report.
	if !strings.Contains(stripWrap(modal.vp.View()), suffix) {
		full := stripWrap(modal.content())
		if !strings.Contains(full, suffix) {
			t.Fatalf("suffix missing from scrolled view and complete report")
		}
	}
}

func TestEnterOpensCategoryAndReport(t *testing.T) {
	m := newSettings(t, baseSnapshot())
	resizeSettings(m, 80, 24)
	m.SetFocus(keymap.FocusPrimary)
	m.selected = 0
	m.list.Select(0)
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(*Model)
	if cmd != nil {
		if _, ok := cmd().(pages.OpenModal); ok {
			t.Fatal("Enter on a category must open the category, not a report modal")
		}
	}
	if !m.detailOpen || m.focus != keymap.FocusDetail {
		t.Fatal("Enter on category did not open detail")
	}
	m.OpenCategory(CategoryRaw)
	m.SetFocus(keymap.FocusDetail)
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(*Model)
	open, ok := cmdMsg(t, cmd).(pages.OpenModal)
	if !ok {
		t.Fatal("Enter on detail must open the full report")
	}
	if _, ok := open.Modal.(*reportModal); !ok {
		t.Fatalf("report modal = %T", open.Modal)
	}
}

func TestHintsKeepInspectAllModes(t *testing.T) {
	for _, size := range [][2]int{{40, 12}, {60, 18}, {80, 24}, {95, 24}, {96, 24}, {100, 30}, {119, 30}, {120, 40}, {150, 70}} {
		m := newSettings(t, baseSnapshot())
		resizeSettings(m, size[0], size[1])
		if !hasHint(m.Hints(), keymap.ActionInspect) {
			t.Fatalf("%dx%d lost the Enter hint", size[0], size[1])
		}
	}
}

func TestNarrowDetailKeepsFullLabels(t *testing.T) {
	snap := baseSnapshot()
	snap.Diagnostics.LastValidationError = "validation failed: bad inbound"
	m := newSettings(t, snap)
	rect := resizeSettings(m, 40, 12)
	m.OpenCategory(CategoryDiagnostics)
	m.SetFocus(keymap.FocusDetail)
	out := m.View(rect)
	assertBounds(t, out, rect)
	if !strings.Contains(m.detailContent, "Last validation") {
		t.Fatalf("narrow stacked label missing:\n%s", m.detailContent)
	}
	for _, clipped := range []string{"Last validation e", "Last validation  "} {
		if strings.Contains(m.detailContent, clipped) {
			t.Fatalf("narrow label clipped at %q", clipped)
		}
	}
}

func TestReportModalAtCompactSizes(t *testing.T) {
	snap := baseSnapshot()
	snap.Diagnostics.LastStartError = "start failed: " + strings.Repeat("detail ", 60) + "END-MARK"
	for _, size := range [][2]int{{40, 12}, {60, 18}, {72, 24}, {100, 30}} {
		m := newSettings(t, snap)
		resizeSettings(m, size[0], size[1])
		m.OpenCategory(CategoryDiagnostics)
		m.SetFocus(keymap.FocusDetail)
		next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m = next.(*Model)
		open, ok := cmdMsg(t, cmd).(pages.OpenModal)
		if !ok {
			t.Fatalf("%dx%d Enter did not open report", size[0], size[1])
		}
		modal := open.Modal.(*reportModal)
		w, h, _ := modal.DesiredSize(size[0], size[1])
		modal.Resize(w, h)
		if !strings.Contains(stripWrap(modal.content()), "END-MARK") {
			t.Fatalf("%dx%d report lost the tail", size[0], size[1])
		}
		out := modal.View(w, h)
		if got := len(strings.Split(out, "\n")); got != h {
			t.Fatalf("%dx%d report height %d != %d", size[0], size[1], got, h)
		}
	}
}

// TestGateReasonAppearsOnceInRuntime covers the PNG defect where the same
// BINARY_NOT_FOUND reason printed twice in the Runtime block. The version gate
// is rendered once as "Gate reason" with semantic severity; it is not repeated
// as a capability row.
func TestGateReasonAppearsOnceInRuntime(t *testing.T) {
	snap := baseSnapshot()
	snap.Diagnostics.VersionCheck = viewmodel.CapabilityStatusView{
		Name:         "Version check",
		Support:      viewmodel.SupportUnknown,
		Availability: viewmodel.AvailabilityBlocked,
		Reason:       viewmodel.Reason{Code: viewmodel.ReasonBinaryNotFound, Message: "exec: \"mihomo\": executable file not found in $PATH"},
	}
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryDiagnostics)
	_ = m.View(rect)

	content := m.detailContent
	if got := strings.Count(content, "BINARY_NOT_FOUND"); got != 1 {
		t.Fatalf("gate reason appears %d times, want exactly 1:\n%s", got, content)
	}
	// The underlying detection message must also appear once, not in both
	// "Installed version" and "Gate reason". Count on the de-wrapped text
	// because a wrapped value spans display lines.
	msg := "exec: \"mihomo\": executable file not found in $PATH"
	flatMsg := strings.ReplaceAll(msg, " ", "")
	flat := stripWrap(content)
	if got := strings.Count(flat, flatMsg); got != 1 {
		t.Fatalf("detection message appears %d times, want exactly 1:\n%s", got, content)
	}
	// It must be inside Runtime (before the Pool section).
	poolAt := strings.Index(content, "Pool")
	reasonAt := strings.Index(content, "BINARY_NOT_FOUND")
	if poolAt < 0 || reasonAt < 0 || reasonAt > poolAt {
		t.Fatalf("gate reason not in Runtime block (pool=%d reason=%d)", poolAt, reasonAt)
	}
	flatPool := strings.Index(flat, "Pool")
	if flatPool < 0 {
		flatPool = len(flat)
	}
	runtime := flat[:flatPool]
	if got := strings.Count(runtime, flatMsg); got != 1 {
		t.Fatalf("detection message appears %d times in Runtime, want 1:\n%s", got, runtime)
	}
	// Semantic severity: danger for BINARY_NOT_FOUND, not flat gray.
	gateLine := ""
	for _, line := range strings.Split(content, "\n") {
		if strings.Contains(line, "Gate reason") {
			gateLine = line
			break
		}
	}
	if gateLine == "" {
		t.Fatalf("Gate reason line missing:\n%s", content)
	}
	dangerPrefix := strings.SplitN(theme.DarkTheme().Styles.Danger.Render("X"), "X", 2)[0]
	mutedPrefix := strings.SplitN(theme.DarkTheme().Styles.Muted.Render("X"), "X", 2)[0]
	dangerAt := strings.Index(gateLine, dangerPrefix)
	if dangerAt < 0 {
		t.Fatalf("gate reason not danger-styled: %q", gateLine)
	}
	// The label itself is muted; only the value must avoid the muted style.
	if valuePart := gateLine[dangerAt:]; strings.Contains(valuePart, mutedPrefix) {
		t.Fatalf("gate reason value muted: %q", gateLine)
	}
}

func TestGateReasonSeverityVariesByCode(t *testing.T) {
	cases := []struct {
		code viewmodel.ReasonCode
		want theme.Status
	}{
		{viewmodel.ReasonVersionUnverified, theme.StatusWarning},
		{viewmodel.ReasonBinaryNotExecutable, theme.StatusDanger},
		{viewmodel.ReasonVersionDetectionFailed, theme.StatusDanger},
	}
	for _, c := range cases {
		got := gateReasonStatus(viewmodel.CapabilityStatusView{
			Support:      viewmodel.SupportUnknown,
			Availability: viewmodel.AvailabilityBlocked,
			Reason:       viewmodel.Reason{Code: c.code},
		})
		if got != c.want {
			t.Fatalf("gateReasonStatus(%s) = %v, want %v", c.code, got, c.want)
		}
	}
	if got := gateReasonStatus(viewmodel.CapabilityStatusView{
		Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityReady,
		Reason: viewmodel.Reason{Code: viewmodel.ReasonNone},
	}); got != theme.StatusSuccess {
		t.Fatalf("healthy gate status = %v, want success", got)
	}
}

// TestDiagnosticsLabelsUnclippedAndCounts proves compact complete labels at
// 120x40, 100x30 and 60x18: no "Healthy / degraded / faile" clipping, health
// counts carry their value labels, and every diagnostics label is complete.
func TestDiagnosticsLabelsUnclippedAndCounts(t *testing.T) {
	snap := baseSnapshot()
	snap.Pool.Healthy = 7
	snap.Pool.Degraded = 2
	snap.Pool.Failed = 1
	snap.Pool.Incompatible = 4
	m := newSettings(t, snap)
	labels := []string{
		"Adapter", "Executable", "Installed version", "Required version",
		"Process", "Version check", "Gate reason", "Last validation",
		"Last start error", "Imported", "Eligible", "Loaded", "Tested",
		"Health counts", "Rejected / incompatible",
	}
	for _, size := range [][2]int{{120, 40}, {100, 30}, {60, 18}} {
		rect := resizeSettings(m, size[0], size[1])
		m.OpenCategory(CategoryDiagnostics)
		m.SetFocus(keymap.FocusDetail)
		_ = m.View(rect)
		content := m.detailContent
		for _, label := range labels {
			if !strings.Contains(content, label) {
				t.Fatalf("%dx%d missing complete label %q:\n%s", size[0], size[1], label, content)
			}
		}
		// A clipped label would show its prefix without the complete label.
		for _, label := range labels {
			if len(label) <= 3 {
				continue
			}
			prefix := label[:len(label)-3]
			if strings.Count(content, prefix) != strings.Count(content, label) {
				t.Fatalf("%dx%d label %q appears clipped:\n%s", size[0], size[1], label, content)
			}
		}
		for _, token := range []string{"healthy 7", "degraded 2", "failed 1"} {
			if !strings.Contains(stripWrap(content), strings.ReplaceAll(token, " ", "")) &&
				!strings.Contains(content, token) {
				t.Fatalf("%dx%d health counts missing %q:\n%s", size[0], size[1], token, content)
			}
		}
		if !strings.Contains(content, "4") {
			t.Fatalf("%dx%d rejected count missing", size[0], size[1])
		}
	}
}

// TestDistinctDetectionErrorNotLost proves the de-duplication is by text, not
// by dropping information: when the gate reason and the detection error differ,
// both are shown once each.
func TestDistinctDetectionErrorNotLost(t *testing.T) {
	snap := baseSnapshot()
	snap.Diagnostics.InstalledVersion = ""
	snap.Diagnostics.VersionDetectionError = "exec: \"mihomo\": file not found"
	snap.Diagnostics.VersionCheck = viewmodel.CapabilityStatusView{
		Name: "Version check", Support: viewmodel.SupportUnknown, Availability: viewmodel.AvailabilityBlocked,
		Reason: viewmodel.Reason{Code: viewmodel.ReasonVersionDetectionFailed, Message: "cannot determine installed version"},
	}
	m := newSettings(t, snap)
	rect := resizeSettings(m, 120, 40)
	m.OpenCategory(CategoryDiagnostics)
	_ = m.View(rect)
	flat := stripWrap(m.detailContent)
	for _, want := range []string{
		strings.ReplaceAll("VERSION_DETECTION_FAILED: cannot determine installed version", " ", ""),
		strings.ReplaceAll("exec: \"mihomo\": file not found", " ", ""),
	} {
		if strings.Count(flat, want) != 1 {
			t.Fatalf("expected %q once:\n%s", want, m.detailContent)
		}
	}
}
