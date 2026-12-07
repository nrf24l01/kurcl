package tui

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/charmbracelet/x/ansi"
	"google.golang.org/protobuf/types/known/durationpb"
)

// diagFakeClient is a pages.Client plus a controllable EndpointDiagnosticAPI.
// It never implements a production diagnostic path.
type diagFakeClient struct {
	pages.Client
	mu     sync.Mutex
	calls  []string
	openFn func(context.Context, *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error)
}

func (c *diagFakeClient) DiagnoseEndpoint(ctx context.Context, req *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error) {
	c.mu.Lock()
	c.calls = append(c.calls, "DiagnoseEndpoint:"+req.GetNodeId())
	c.mu.Unlock()
	if c.openFn != nil {
		return c.openFn(ctx, req)
	}
	return nil, errors.New("test diagnostic open not configured")
}

func (c *diagFakeClient) recordedCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

// legacyClient intentionally exposes only pages.Client (no EndpointDiagnosticAPI).
type legacyClient struct{ pages.Client }

type testDiagStream struct {
	mu     sync.Mutex
	items  []*kurclv1.EndpointDiagnosticEvent
	err    error
	idx    int
	closed chan struct{}
	once   sync.Once
}

func newTestDiagStream(items []*kurclv1.EndpointDiagnosticEvent, err error) *testDiagStream {
	return &testDiagStream{items: items, err: err, closed: make(chan struct{})}
}

func (s *testDiagStream) Recv() (*kurclv1.EndpointDiagnosticEvent, error) {
	s.mu.Lock()
	if s.idx < len(s.items) {
		ev := s.items[s.idx]
		s.idx++
		s.mu.Unlock()
		return ev, nil
	}
	err := s.err
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	<-s.closed
	return nil, io.EOF
}

func (s *testDiagStream) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

func (s *testDiagStream) isClosed() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

func diagnosticFinalForTest(nodeID string, httpsOutcome kurclv1.EndpointDiagnosticStage, httpsErr string, httpStatus int32) *kurclv1.EndpointDiagnosticResult {
	status := httpStatus
	return &kurclv1.EndpointDiagnosticResult{
		NodeId:    nodeID,
		Name:      "Test node",
		Addresses: []string{"198.51.100.10"},
		Attempts: []*kurclv1.EndpointDiagnosticAttempt{
			{
				Scheme:       kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS,
				Address:      "198.51.100.10",
				Port:         443,
				Outcome:      httpsOutcome,
				ExitCode:     60,
				Error:        httpsErr,
				Elapsed:      durationpb.New(21 * time.Millisecond),
				TlsHandshake: durationpb.New(13 * time.Millisecond),
			},
			{
				Scheme:     kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP,
				Address:    "198.51.100.10",
				Port:       80,
				Outcome:    kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE,
				HttpStatus: &status,
				Elapsed:    durationpb.New(12 * time.Millisecond),
				FirstByte:  durationpb.New(4 * time.Millisecond),
			},
		},
		Elapsed: durationpb.New(33 * time.Millisecond),
	}
}

func loadFixtureModel(t *testing.T, id fixtures.ID, w, h int) (*Model, *fixtures.Client) {
	t.Helper()
	return newModelForTest(t, id, w, h)
}

func openDiagnosticForTest(t *testing.T, m *Model) {
	t.Helper()
	if _, cmd := m.Update(keyRune('2')); cmd != nil {
		drain(context.Background(), m, []tea.Cmd{cmd}, 64)
	}
	if m.page != keymap.PageNodes {
		t.Fatalf("page = %v, want Nodes", m.page)
	}
	_, cmd := m.Update(keyRune('D'))
	if cmd == nil {
		t.Fatal("D produced no diagnostic command")
	}
	if err := drain(context.Background(), m, []tea.Cmd{cmd}, 256); err != nil {
		t.Fatalf("drain diagnostic: %v", err)
	}
	if len(m.modals) != 1 {
		t.Fatalf("diagnostic modal not open: %d modals", len(m.modals))
	}
}

func TestDiagnoseKeyBindingHelpAndDetailAffordance(t *testing.T) {
	km := keymap.Default()
	key := keyRune('D')
	if !km.Matches(key, keymap.ActionDiagnose) {
		t.Fatal("D does not match ActionDiagnose")
	}
	if action, ok := km.MatchPage(key, keymap.PageNodes); !ok || action != keymap.ActionDiagnose {
		t.Fatalf("MatchPage(D, Nodes) = %v,%v; want diagnose", action, ok)
	}

	m, _ := loadFixtureModel(t, fixtures.F01, 120, 40)
	if _, cmd := m.Update(keyRune('2')); cmd != nil {
		drain(context.Background(), m, []tea.Cmd{cmd}, 64)
	}
	np := m.activePage()
	found := false
	for _, a := range np.Hints() {
		if a == keymap.ActionDiagnose {
			found = true
		}
	}
	if !found {
		t.Fatalf("nodes page hints omit diagnose: %v", np.Hints())
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "D DIRECT") {
		t.Fatalf("visible detail/footer affordance missing:\n%s", plain)
	}
	_, _ = m.Update(keyRune('?'))
	help, ok := m.modals[0].(*helpModal)
	if !ok {
		t.Fatal("help modal not opened")
	}
	if !strings.Contains(strings.Join(help.lines, " "), "DIRECT diagnostic") {
		t.Fatalf("contextual help omits diagnose: %v", help.lines)
	}
}

func TestDiagnoseOnFocusedDetailStartsDirectDiagnostic(t *testing.T) {
	m, fake := loadFixtureModel(t, fixtures.F01, 120, 40)
	_, cmd := m.Update(keyRune('2'))
	drain(context.Background(), m, []tea.Cmd{cmd}, 64)
	_, cmd = m.Update(keyCode(tea.KeyEnter)) // inspect focused row
	drain(context.Background(), m, []tea.Cmd{cmd}, 64)
	np := m.activePage()
	if np.Focus() != keymap.FocusDetail {
		t.Fatalf("focus = %v, want detail", np.Focus())
	}
	_, cmd = m.Update(keyRune('D'))
	if cmd == nil {
		t.Fatal("D on focused detail produced no command")
	}
	if err := drain(context.Background(), m, []tea.Cmd{cmd}, 256); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if len(m.modals) != 1 {
		t.Fatalf("diagnostic modal not open from detail: %d", len(m.modals))
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "HTTPS 443") || !strings.Contains(plain, "HTTP 80") {
		t.Fatalf("diagnostic modal missing per-scheme summaries:\n%s", plain)
	}
	for _, call := range fake.Calls() {
		if strings.HasPrefix(call, "SelectNode") || call == "TestNodes" || call == "Connect" || call == "Reconnect" {
			t.Fatalf("diagnostic triggered %q", call)
		}
	}
}

func TestDiagnoseFixtureShowsBothSchemeOutcomes(t *testing.T) {
	m, fake := loadFixtureModel(t, fixtures.F01, 120, 40)
	openDiagnosticForTest(t, m)
	plain := ansi.Strip(m.View().Content)
	for _, want := range []string{
		"Endpoint diagnostic", "Finland 3", "DIRECT", "not proxy health",
		"HTTPS 443", "HTTP 80", "failed at tls", "responded HTTP 403",
		"COMPLETE", "system CA", "REALITY", "credentials", "pins", "ALPN",
		"TEST FIXTURE",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("diagnostic view missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "vless://") || strings.Contains(plain, "provider.example") {
		t.Fatalf("diagnostic view leaked a URL/credential field:\n%s", plain)
	}
	calls := fake.Calls()
	found := false
	for _, call := range calls {
		if call == "DiagnoseEndpoint:n-fi-3-main" {
			found = true
		}
		if strings.HasPrefix(call, "SelectNode") || call == "TestNodes" ||
			call == "EnableNode:n-fi-3-main" || call == "DisableNode:n-fi-3-main" ||
			call == "Connect" || call == "Reconnect" {
			t.Fatalf("diagnostic action recorded a routing/probe call %q", call)
		}
	}
	if !found {
		t.Fatalf("fixture diagnostic was not requested: %v", calls)
	}
	if m.page != keymap.PageNodes {
		t.Fatalf("diagnostic changed page to %v", m.page)
	}
}

func TestDiagnoseWorksWithStoppedCoreAndDisabledNode(t *testing.T) {
	// F06 has a stopped core; the diagnostic must still be available.
	m, _ := loadFixtureModel(t, fixtures.F06, 120, 40)
	openDiagnosticForTest(t, m)
	plain := ansi.Strip(m.View().Content)
	if strings.Contains(plain, "UNAVAILABLE") {
		t.Fatalf("stopped core wrongly made diagnostic unavailable:\n%s", plain)
	}
	if !strings.Contains(plain, "COMPLETE") {
		t.Fatalf("stopped-core diagnostic did not complete:\n%s", plain)
	}

	// A disabled node is diagnosable through the typed action (request carries
	// only the actual node ID; no selection/test side effect).
	m2, fake := loadFixtureModel(t, fixtures.F01, 120, 40)
	_, cmd := m2.Update(pages.DiagnoseEndpoint{NodeID: "n-ch-2"})
	if cmd == nil {
		t.Fatal("disabled-node diagnostic produced no command")
	}
	if err := drain(context.Background(), m2, []tea.Cmd{cmd}, 256); err != nil {
		t.Fatalf("drain: %v", err)
	}
	plain = ansi.Strip(m2.View().Content)
	if !strings.Contains(plain, "COMPLETE") || !strings.Contains(plain, "Switzerland 2") {
		t.Fatalf("disabled node was not diagnosed:\n%s", plain)
	}
	for _, call := range fake.Calls() {
		if strings.HasPrefix(call, "SelectNode") || call == "TestNodes" || call == "EnableNode:n-ch-2" {
			t.Fatalf("disabled-node diagnostic triggered %q", call)
		}
	}
}

func TestDiagnoseMissingAPIReportsUnavailable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := testClock()
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	legacy := legacyClient{Client: fake}
	m := NewWithOptions(ctx, cancel, legacy, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      keymap.PageNodes,
		Clock:            clock,
		ReducedMotion:    true,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	resp, err := fake.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	_, cmd := m.Update(pages.DiagnoseEndpoint{NodeID: "n-fi-3-main"})
	if cmd == nil {
		t.Fatal("missing-API diagnostic produced no command")
	}
	if err := drain(context.Background(), m, []tea.Cmd{cmd}, 256); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if len(m.modals) != 1 {
		t.Fatalf("unavailable diagnostic modal missing: %d", len(m.modals))
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "UNAVAILABLE") || !strings.Contains(plain, "not support") {
		t.Fatalf("missing API did not report explicit unavailable:\n%s", plain)
	}
}

func TestDiagnoseOfflineRPCRefusedWithoutCall(t *testing.T) {
	m, fake := loadFixtureModel(t, fixtures.F01, 120, 40)
	m.snap.RPCOffline = true
	before := len(fake.Calls())
	_, cmd := m.Update(pages.DiagnoseEndpoint{NodeID: "n-fi-3-main"})
	if cmd == nil {
		t.Fatal("offline diagnostic produced no explanation")
	}
	if got := len(fake.Calls()); got != before {
		t.Fatalf("offline diagnostic reached the client: %d -> %d", before, got)
	}
	if len(m.modals) != 0 {
		t.Fatal("offline diagnostic opened a modal")
	}
	if !m.toast.visible || !strings.Contains(strings.ToLower(m.toast.message), "unreachable") {
		t.Fatalf("offline diagnostic toast = %+v", m.toast)
	}
}

func TestDiagnoseLateOpenAfterCloseIsClosedAndIgnored(t *testing.T) {
	clock := testClock()
	fixture := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	openStarted := make(chan struct{})
	fake := &diagFakeClient{Client: fixture, openFn: func(ctx context.Context, req *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error) {
		close(openStarted)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      keymap.PageNodes,
		Clock:            clock,
		ReducedMotion:    true,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	resp, _ := fixture.Snapshot(ctx)
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	_, openCmd := m.Update(pages.DiagnoseEndpoint{NodeID: "n-fi-3-main"})
	if openCmd == nil {
		t.Fatal("no open command")
	}
	_, _ = m.Update(keyCode(tea.KeyEsc))
	if len(m.modals) != 0 {
		t.Fatal("Esc did not close the diagnostic")
	}
	msg := openCmd()
	if _, ok := msg.(diagnosticOpenMsg); !ok {
		t.Fatalf("open command returned %T", msg)
	}
	_, _ = m.Update(msg)
	if len(m.modals) != 0 {
		t.Fatal("late open after close reopened a dialog")
	}
	if !m.diag.active && m.diag.stream != nil {
		t.Fatal("late open retained a stream")
	}
}

func TestDiagnoseCancelDuringRecvCleansUp(t *testing.T) {
	clock := testClock()
	fixture := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	stream := newTestDiagStream(nil, nil)
	fake := &diagFakeClient{Client: fixture, openFn: func(context.Context, *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error) {
		return stream, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      keymap.PageNodes,
		Clock:            clock,
		ReducedMotion:    true,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	resp, _ := fixture.Snapshot(ctx)
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	_, openCmd := m.Update(pages.DiagnoseEndpoint{NodeID: "n-fi-3-main"})
	_, recvCmd := m.Update(openCmd())
	if recvCmd == nil {
		t.Fatal("open produced no receive command")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- recvCmd() }()
	_, _ = m.Update(keyCode(tea.KeyEsc))
	select {
	case msg := <-done:
		_, _ = m.Update(msg)
	case <-time.After(2 * time.Second):
		t.Fatal("blocked receive did not unblock after Esc")
	}
	if !stream.isClosed() {
		t.Fatal("Esc did not close the diagnostic stream")
	}
	if len(m.modals) != 0 {
		t.Fatal("Esc did not close the diagnostic modal")
	}
}

func TestDiagnoseCanceledStateIsDistinct(t *testing.T) {
	dm := newDiagnosticModal(theme.DarkTheme(), keymap.Default(), 1, "n-fi-3-main", "Finland 3 · main")
	dm.Resize(72, 24)
	dm.finishStream(context.Canceled)
	plain := ansi.Strip(dm.View(72, 24))
	if !strings.Contains(plain, "CANCELED") {
		t.Fatalf("canceled state not distinct:\n%s", plain)
	}
}

func TestDiagnoseStaleEventCannotAttachToReplacement(t *testing.T) {
	clock := testClock()
	fixture := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	oldStream := newTestDiagStream(nil, nil)
	newStream := newTestDiagStream(nil, nil)
	openCount := 0
	fake := &diagFakeClient{Client: fixture, openFn: func(context.Context, *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error) {
		openCount++
		if openCount == 1 {
			return oldStream, nil
		}
		return newStream, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      keymap.PageNodes,
		Clock:            clock,
		ReducedMotion:    true,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	resp, _ := fixture.Snapshot(ctx)
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})

	_, openCmd := m.Update(pages.DiagnoseEndpoint{NodeID: "n-fi-3-main"})
	_, recvCmd := m.Update(openCmd())
	if recvCmd == nil {
		t.Fatal("first diagnostic produced no recv command")
	}
	oldID := m.diag.id
	_, _ = m.Update(keyCode(tea.KeyEsc)) // close first; old stream is canceled

	_, openCmd2 := m.Update(pages.DiagnoseEndpoint{NodeID: "n-at-2"})
	_, recvCmd2 := m.Update(openCmd2())
	if recvCmd2 == nil {
		t.Fatal("second diagnostic produced no recv command")
	}
	if m.diag.id == oldID {
		t.Fatal("diagnostic request identity was not replaced")
	}

	// A late event from the first request must not mutate the replacement.
	m.Update(diagnosticEventMsg{id: oldID, stream: oldStream, event: &kurclv1.EndpointDiagnosticEvent{
		NodeId: "n-fi-3-main", Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS,
		Stage: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS, Text: "STALE EVENT",
	}})
	plain := ansi.Strip(m.View().Content)
	if strings.Contains(plain, "STALE EVENT") {
		t.Fatalf("stale event attached to replacement modal:\n%s", plain)
	}
	if !strings.Contains(plain, "Austria 2") {
		t.Fatalf("replacement diagnostic lost its node identity:\n%s", plain)
	}
}

func TestDiagnoseTranscriptBoundedAndUTF8Safe(t *testing.T) {
	th := theme.DarkTheme()
	dm := newDiagnosticModal(th, keymap.Default(), 1, "n-fi-3-main", "Finland 3 · main")
	dm.Resize(72, 24)
	huge := strings.Repeat("界", maxDiagnosticTranscriptBytes/3+2048)
	dm.applyEvent(&kurclv1.EndpointDiagnosticEvent{
		Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS,
		Stage:  kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS,
		Text:   huge,
	})
	if dm.transcriptBytes > maxDiagnosticTranscriptBytes {
		t.Fatalf("transcript bytes = %d, cap %d", dm.transcriptBytes, maxDiagnosticTranscriptBytes)
	}
	var all strings.Builder
	for _, line := range dm.lines {
		all.WriteString(line.text)
	}
	if !utf8.ValidString(all.String()) {
		t.Fatal("transcript byte cap split a UTF-8 rune")
	}
	if !strings.Contains(all.String(), "界") {
		t.Fatal("transcript cap dropped the retained tail")
	}
	dm.applyEvent(&kurclv1.EndpointDiagnosticEvent{
		Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP,
		Stage:  kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_REQUEST,
		Text:   "safe\x1b[31mred\x07text",
	})
	for _, line := range dm.lines {
		if strings.Contains(line.text, "\x1b") {
			t.Fatalf("transcript retained a terminal escape: %q", line.text)
		}
	}
}

func TestDiagnoseTimeoutAndTruncatedAreDistinct(t *testing.T) {
	th := theme.DarkTheme()
	dm := newDiagnosticModal(th, keymap.Default(), 1, "n-fi-3-main", "Finland 3 · main")
	dm.Resize(72, 24)
	dm.applyEvent(&kurclv1.EndpointDiagnosticEvent{
		Final: &kurclv1.EndpointDiagnosticResult{
			NodeId: "n-fi-3-main", Name: "Finland 3 · main",
			TimedOut: true, Truncated: true, Elapsed: durationpb.New(time.Second),
		},
	})
	plain := ansi.Strip(dm.View(72, 24))
	if !strings.Contains(plain, "TIMED OUT") {
		t.Fatalf("timeout not distinct:\n%s", plain)
	}
	if !strings.Contains(plain, "truncated") {
		t.Fatalf("truncated not distinct:\n%s", plain)
	}
}

func TestDiagnoseModalSizesThemesAndBanner(t *testing.T) {
	for _, size := range []struct{ w, h int }{{40, 12}, {72, 24}} {
		for _, profile := range []theme.Profile{theme.ProfileTrueColor, theme.ProfileNone} {
			t.Run(string(rune('0'+profile))+sizeString(size.w, size.h), func(t *testing.T) {
				m, _ := loadFixtureModel(t, fixtures.F01, size.w, size.h)
				m.opts.Banner = "TEST FIXTURE"
				m.banner = "TEST FIXTURE"
				if profile == theme.ProfileNone {
					th := theme.NoColorTheme(theme.ModeDark)
					m.theme = th
					m.opts.Theme = theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileNone}
					m.opts.ThemeExplicit = true
					for _, p := range m.pages {
						p.SetTheme(th)
					}
				}
				openDiagnosticForTest(t, m)
				out := m.View().Content
				if profile == theme.ProfileNone && strings.Contains(out, "\x1b[") {
					t.Fatal("no-color diagnostic emitted ANSI")
				}
				lines := strings.Split(out, "\n")
				if len(lines) != size.h {
					t.Fatalf("%dx%d: %d lines", size.w, size.h, len(lines))
				}
				for i, line := range lines {
					if got := components.CellWidth(line); got > size.w {
						t.Fatalf("%dx%d row %d width %d > %d: %q", size.w, size.h, i, got, size.w, line)
					}
				}
				plain := ansi.Strip(out)
				if !strings.Contains(plain, "TEST FIXTURE") {
					t.Fatalf("%dx%d: fixture banner missing:\n%s", size.w, size.h, plain)
				}
				for _, want := range []string{"DIRECT", "HTTPS 443", "HTTP 80"} {
					if !strings.Contains(plain, want) {
						t.Fatalf("%dx%d: missing %q:\n%s", size.w, size.h, want, plain)
					}
				}
			})
		}
	}
}

func TestDiagnoseQuitCancelsAndCleansUp(t *testing.T) {
	clock := testClock()
	fixture := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	stream := newTestDiagStream(nil, nil)
	fake := &diagFakeClient{Client: fixture, openFn: func(context.Context, *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error) {
		return stream, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      keymap.PageNodes,
		Clock:            clock,
		ReducedMotion:    true,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	resp, _ := fixture.Snapshot(ctx)
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	_, openCmd := m.Update(pages.DiagnoseEndpoint{NodeID: "n-fi-3-main"})
	_, recvCmd := m.Update(openCmd())
	if recvCmd == nil {
		t.Fatal("no recv command")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- recvCmd() }()
	_, quitCmd := m.Update(ctrlC())
	if quitCmd == nil || quitCmd() != tea.Quit() {
		t.Fatal("Ctrl+C did not quit")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("recv did not unblock after quit")
	}
	if !stream.isClosed() {
		t.Fatal("quit did not close the diagnostic stream")
	}
	if m.diag.active {
		t.Fatal("quit left the diagnostic active")
	}
}

func TestDiagnoseCloseRestoresFocusAndNavigation(t *testing.T) {
	m, _ := loadFixtureModel(t, fixtures.F01, 120, 40)
	openDiagnosticForTest(t, m)
	if len(m.modals) != 1 {
		t.Fatal("diagnostic not open")
	}
	_, _ = m.Update(keyCode(tea.KeyEsc))
	if len(m.modals) != 0 {
		t.Fatal("Esc did not close the diagnostic")
	}
	if m.diag.active || m.diag.stream != nil {
		t.Fatal("closed diagnostic left active stream state")
	}
	if m.quitting {
		t.Fatal("closing the diagnostic quit the TUI")
	}
	// Normal navigation and help still work after close.
	_, _ = m.Update(keyRune('1'))
	if m.page != keymap.PageOverview {
		t.Fatalf("navigation after close went to %v", m.page)
	}
	_, _ = m.Update(keyRune('?'))
	if len(m.modals) != 1 {
		t.Fatal("help did not open after diagnostic close")
	}
	if _, ok := m.modals[0].(*helpModal); !ok {
		t.Fatalf("unexpected modal %T", m.modals[0])
	}
}

func TestDiagnoseLowercaseDIsNotDiagnose(t *testing.T) {
	km := keymap.Default()
	if km.Matches(keyRune('d'), keymap.ActionDiagnose) {
		t.Fatal("lowercase d must remain the remove binding, not diagnose")
	}
	if !km.Matches(keyRune('d'), keymap.ActionRemove) {
		t.Fatal("lowercase d no longer matches remove")
	}
}

func TestDiagnoseSummarySanitizesUntrustedNodeIdentity(t *testing.T) {
	// Node names/IDs come from subscriptions and are untrusted: an embedded CSI
	// clear-screen or OSC clipboard sequence must never reach the summary.
	name := "evil\x1b[2Jname"
	id := "id\x1b]52;c;ZWNobw==\x07x\x9b2J"
	dm := newDiagnosticModal(theme.NoColorTheme(theme.ModeDark), keymap.Default(), 1, id, name)
	dm.Resize(72, 24)
	for _, line := range dm.summaryLines(72) {
		assertNoTerminalControl(t, "summary", line)
	}
	view := dm.View(72, 24)
	assertNoTerminalControl(t, "no-color view", view)
	if !strings.Contains(view, "evil") || !strings.Contains(view, "name") {
		t.Fatalf("sanitized identity lost readable text:\n%s", view)
	}
	if !strings.Contains(view, "Node:") {
		t.Fatalf("node summary line missing:\n%s", view)
	}
}

func TestDiagnoseSummarySanitizesUnavailableError(t *testing.T) {
	dm := newDiagnosticModal(theme.NoColorTheme(theme.ModeDark), keymap.Default(), 1, "n-1", "Node one")
	dm.Resize(72, 24)
	dm.setUnavailable(errors.New("dial failed \x1b]52;c;ZWNobw==\x07\x1b[2Jsecret\nsecond"))
	summary := strings.Join(dm.summaryLines(72), "\n")
	assertNoTerminalControl(t, "unavailable summary", summary)
	if !strings.Contains(summary, "UNAVAILABLE") {
		t.Fatalf("unavailable state missing:\n%s", summary)
	}
	if !strings.Contains(summary, "dial failed") {
		t.Fatalf("unavailable reason lost readable text:\n%s", summary)
	}
	if strings.Count(summary, "\n") != len(dm.summaryLines(72))-1 {
		t.Fatalf("unavailable reason injected extra summary lines:\n%s", summary)
	}
}

func TestDiagnoseSummarySanitizesStreamError(t *testing.T) {
	dm := newDiagnosticModal(theme.NoColorTheme(theme.ModeDark), keymap.Default(), 1, "n-1", "Node one")
	dm.Resize(72, 24)
	dm.finishStream(errors.New("boom\x1b[31mred\x07\ninjected\x9b2J"))
	summary := strings.Join(dm.summaryLines(72), "\n")
	assertNoTerminalControl(t, "stream-error summary", summary)
	if !strings.Contains(summary, "STREAM ERROR") {
		t.Fatalf("stream error state missing:\n%s", summary)
	}
	if !strings.Contains(summary, "boom") {
		t.Fatalf("stream error lost readable text:\n%s", summary)
	}
	if strings.Count(summary, "\n") != len(dm.summaryLines(72))-1 {
		t.Fatalf("stream error injected extra summary lines:\n%s", summary)
	}
}

func TestDiagnoseSummaryKeepsTrustedStyles(t *testing.T) {
	dm := newDiagnosticModal(theme.DarkTheme(), keymap.Default(), 1, "n-fi-3-main", "Finland 3 · main")
	dm.Resize(72, 24)
	view := dm.View(72, 24)
	if !strings.Contains(view, "\x1b[") {
		t.Fatal("truecolor diagnostic lost trusted styling")
	}
	if !strings.Contains(ansi.Strip(view), "Finland 3 · main") {
		t.Fatalf("normal identity missing:\n%s", ansi.Strip(view))
	}
}

func TestDiagnoseAddressRetentionBounded(t *testing.T) {
	dm := newDiagnosticModal(theme.DarkTheme(), keymap.Default(), 1, "n-1", "Node one")
	dm.Resize(72, 24)
	huge := strings.Repeat("a", 4*maxDiagnosticTranscriptBytes)
	for i := 0; i < 50; i++ {
		dm.applyEvent(&kurclv1.EndpointDiagnosticEvent{
			Scheme:  kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS,
			Stage:   kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TCP,
			Address: huge,
			Text:    "line",
		})
	}
	if dm.transcriptBytes > maxDiagnosticTranscriptBytes {
		t.Fatalf("retained bytes = %d, cap %d", dm.transcriptBytes, maxDiagnosticTranscriptBytes)
	}
	for _, line := range dm.lines {
		if len(line.address) > maxDiagnosticAddressBytes {
			t.Fatalf("retained address length = %d, cap %d", len(line.address), maxDiagnosticAddressBytes)
		}
	}
}

func TestDiagnoseOpenWithStreamAndErrorClosesStream(t *testing.T) {
	clock := testClock()
	fixture := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	stream := newTestDiagStream(nil, nil)
	fake := &diagFakeClient{Client: fixture, openFn: func(context.Context, *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error) {
		return stream, errors.New("partial failure")
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      keymap.PageNodes,
		Clock:            clock,
		ReducedMotion:    true,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	resp, _ := fixture.Snapshot(ctx)
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	_, openCmd := m.Update(pages.DiagnoseEndpoint{NodeID: "n-fi-3-main"})
	m.Update(openCmd())
	if !stream.isClosed() {
		t.Fatal("open with both stream and error leaked the stream")
	}
}

func assertNoTerminalControl(t *testing.T, what, s string) {
	t.Helper()
	if strings.ContainsRune(s, 0x1b) {
		t.Fatalf("%s contains a raw ESC:\n%q", what, s)
	}
	for _, r := range s {
		if r < 0x20 && r != '\n' {
			t.Fatalf("%s contains a raw C0 control %U:\n%q", what, r, s)
		}
		if r >= 0x80 && r <= 0x9f {
			t.Fatalf("%s contains a raw C1 control %U:\n%q", what, r, s)
		}
		if r == 0x7f {
			t.Fatalf("%s contains DEL:\n%q", what, s)
		}
	}
}

func sizeString(w, h int) string {
	return string(rune('0'+w/10)) + "x" + string(rune('0'+h/10))
}
