package endpointdiag

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPinnedDestinationPreservesSNIHost(t *testing.T) {
	curlPath := requireCurl(t)
	const siteName = "diagnostic.test"
	tlsFixture := startTLSFixture(t, siteName, 200, "")
	httpFixture := startHTTPFixture(t, 200, "", false)
	resolver := &staticResolver{addrs: map[string][]netip.Addr{
		"node.test": {netip.MustParseAddr("127.0.0.1")},
	}}
	node := makeTestNode(t, "node.test", siteName, "")

	runner := New(
		WithCurlExecutable(curlPath),
		WithResolver(resolver),
		WithPorts(tlsFixture.port, httpFixture.port),
		WithCAFile(tlsFixture.caFile),
	)
	result, events, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Unavailable || result.ResolveErr != "" {
		t.Fatalf("Run() result = %+v, want available diagnostic", result)
	}

	httpsAttempt, ok := attemptFor(result, SchemeHTTPS)
	if !ok {
		t.Fatalf("no HTTPS attempt in %+v", result.Attempts)
	}
	if !httpsAttempt.Responded() || httpsAttempt.Status == nil || *httpsAttempt.Status != 200 {
		t.Fatalf("HTTPS attempt = %+v, want complete HTTP 200", httpsAttempt)
	}
	if httpsAttempt.Address != "127.0.0.1" || httpsAttempt.Port != int(tlsFixture.port) {
		t.Fatalf("HTTPS attempt destination = %s:%d, want pinned 127.0.0.1:%d",
			httpsAttempt.Address, httpsAttempt.Port, tlsFixture.port)
	}
	if got := tlsFixture.lastSNI(); got != siteName {
		t.Fatalf("TLS SNI = %q, want %q", got, siteName)
	}
	if got := tlsFixture.lastHost(); !strings.HasPrefix(got, siteName+":") {
		t.Fatalf("HTTPS Host = %q, want %q with test port", got, siteName)
	}
	if got := httpFixture.lastHost(); !strings.HasPrefix(got, siteName+":") {
		t.Fatalf("HTTP Host = %q, want %q with test port", got, siteName)
	}
	if calls := resolver.calls(); len(calls) != 1 || calls[0] != "node.test" {
		t.Fatalf("resolver calls = %v, want only the endpoint host node.test", calls)
	}
	if !strings.Contains(eventText(events), "SSL") && !strings.Contains(eventText(events), "TLS") {
		t.Fatalf("transcript lacks actual TLS verbose output: %q", eventText(events))
	}
}

func TestHTTPStatusIsResponse(t *testing.T) {
	curlPath := requireCurl(t)
	for _, status := range []int{200, 403, 404, 500, 503} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			httpFixture := startHTTPFixture(t, status, "", false)
			node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")
			runner := New(
				WithCurlExecutable(curlPath),
				WithPorts(closedPort(t), httpFixture.port),
			)
			result, _, err := runCollect(context.Background(), runner, node)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			attempt, ok := attemptFor(result, SchemeHTTP)
			if !ok {
				t.Fatalf("no HTTP attempt in %+v", result.Attempts)
			}
			if !attempt.Responded() || attempt.Status == nil || *attempt.Status != status {
				t.Fatalf("HTTP attempt = %+v, want complete HTTP %d", attempt, status)
			}
			if attempt.Outcome != StageComplete {
				t.Fatalf("HTTP outcome = %q, want %q", attempt.Outcome, StageComplete)
			}
		})
	}
}

func TestHTTPSFailureDoesNotHideHTTP80Response(t *testing.T) {
	curlPath := requireCurl(t)
	tlsFixture := startTLSFixture(t, "diagnostic.test", 200, "")
	httpFixture := startHTTPFixture(t, 200, "", false)
	node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")

	// Deliberately omit WithCAFile: the fixture certificate must fail strict
	// system-CA verification. AllowInsecure is true on the node and must be
	// ignored by this separate website diagnostic.
	runner := New(
		WithCurlExecutable(curlPath),
		WithPorts(tlsFixture.port, httpFixture.port),
	)
	result, events, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	httpsAttempt, ok := attemptFor(result, SchemeHTTPS)
	if !ok {
		t.Fatalf("no HTTPS attempt in %+v", result.Attempts)
	}
	if httpsAttempt.Responded() || httpsAttempt.Status != nil {
		t.Fatalf("HTTPS attempt = %+v, want TLS failure without HTTP status", httpsAttempt)
	}
	if httpsAttempt.Outcome != StageTLS {
		t.Fatalf("HTTPS outcome = %q, want %q", httpsAttempt.Outcome, StageTLS)
	}
	httpAttempt, ok := attemptFor(result, SchemeHTTP)
	if !ok {
		t.Fatalf("no HTTP attempt in %+v", result.Attempts)
	}
	if !httpAttempt.Responded() || httpAttempt.Status == nil || *httpAttempt.Status != 200 {
		t.Fatalf("HTTP attempt = %+v, want complete HTTP 200", httpAttempt)
	}
	if !strings.Contains(strings.ToLower(eventText(events)), "certificate") {
		t.Fatalf("transcript lacks certificate failure evidence: %q", eventText(events))
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	curlPath := requireCurl(t)
	target := startHTTPFixture(t, 200, "", false)
	redirect := startRedirectFixture(t, 302, fmt.Sprintf("http://127.0.0.1:%d/", target.port))
	node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")
	runner := New(
		WithCurlExecutable(curlPath),
		WithPorts(closedPort(t), redirect.port),
	)
	result, _, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	attempt, _ := attemptFor(result, SchemeHTTP)
	if attempt.Status == nil || *attempt.Status != 302 {
		t.Fatalf("HTTP attempt = %+v, want the unfollowed 302 response", attempt)
	}
	if got := target.lastHost(); got != "" {
		t.Fatalf("redirect target was contacted (%q); redirects must not be followed", got)
	}
}

func TestMissingCurlIsUnavailable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "curl-does-not-exist")
	node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")
	runner := New(WithCurlExecutable(missing))
	result, events, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Unavailable {
		t.Fatalf("Result.Unavailable = false, want true (%+v)", result)
	}
	if result.UnavailableReason == "" {
		t.Fatalf("UnavailableReason is empty")
	}
	if len(result.Attempts) != 0 || len(events) != 0 {
		t.Fatalf("missing curl produced attempts/events: %+v %+v", result.Attempts, events)
	}
}

func TestInvalidNamesAndOptionsNeverReachCurl(t *testing.T) {
	curlPath := requireCurl(t)
	hostileNames := []string{
		"-o/tmp/pwned",
		"--output",
		"--insecure",
		"bad name",
		"name/path",
		"name:443",
		"user@name",
		"name?query=1",
		"name#fragment",
		"name\r\nHost: evil",
		"\x1b[31mname",
		"name;rm -rf /",
		"name$(id)",
		"name\x00",
	}
	for _, hostile := range hostileNames {
		t.Run(fmt.Sprintf("%q", hostile), func(t *testing.T) {
			resolver := &staticResolver{addrs: map[string][]netip.Addr{
				"127.0.0.1": {netip.MustParseAddr("127.0.0.1")},
			}}
			node := makeTestNode(t, "127.0.0.1", hostile, "")
			runner := New(WithCurlExecutable(curlPath), WithResolver(resolver))
			result, events, err := runCollect(context.Background(), runner, node)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if !result.Unavailable {
				t.Fatalf("hostile name %q was accepted: %+v", hostile, result)
			}
			if len(events) != 0 {
				t.Fatalf("hostile name %q produced events: %+v", hostile, events)
			}
			if calls := resolver.calls(); len(calls) != 0 {
				t.Fatalf("hostile name %q reached resolver: %v", hostile, calls)
			}
		})
	}

	t.Run("hostile endpoint server", func(t *testing.T) {
		resolver := &staticResolver{}
		node := makeTestNode(t, "-o/tmp/pwned", "", "")
		runner := New(WithCurlExecutable(curlPath), WithResolver(resolver))
		result, events, err := runCollect(context.Background(), runner, node)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if !result.Unavailable {
			t.Fatalf("hostile endpoint server was accepted: %+v", result)
		}
		if len(events) != 0 || len(resolver.calls()) != 0 {
			t.Fatalf("hostile endpoint server reached execution: events=%+v calls=%v", events, resolver.calls())
		}
	})
}

func TestCurlrcProxyEnvironmentAndCredentialsIsolation(t *testing.T) {
	curlPath := requireCurl(t)
	home := t.TempDir()
	curlrc := "insecure\nproxy = \"http://127.0.0.1:1\"\n"
	if err := os.WriteFile(filepath.Join(home, ".curlrc"), []byte(curlrc), 0o600); err != nil {
		t.Fatalf("WriteFile(.curlrc) error = %v", err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CURL_HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	t.Setenv("https_proxy", "http://127.0.0.1:1")
	t.Setenv("all_proxy", "http://127.0.0.1:1")

	tlsFixture := startTLSFixture(t, "diagnostic.test", 200, testBodySecret)
	httpFixture := startHTTPFixture(t, 200, testBodySecret, false)
	node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")
	runner := New(
		WithCurlExecutable(curlPath),
		WithPorts(tlsFixture.port, httpFixture.port),
	)
	result, events, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	httpsAttempt, _ := attemptFor(result, SchemeHTTPS)
	if httpsAttempt.Responded() {
		t.Fatalf("HTTPS succeeded with an inherited curlrc 'insecure': %+v", httpsAttempt)
	}
	if httpsAttempt.Outcome != StageTLS {
		t.Fatalf("HTTPS outcome = %q, want %q", httpsAttempt.Outcome, StageTLS)
	}
	httpAttempt, _ := attemptFor(result, SchemeHTTP)
	if !httpAttempt.Responded() || httpAttempt.Status == nil || *httpAttempt.Status != 200 {
		t.Fatalf("HTTP attempt = %+v, want direct success despite proxy environment", httpAttempt)
	}

	transcript := eventText(events)
	for _, forbidden := range []string{testSecret, testBodySecret, "proxy env", "Uses proxy"} {
		if strings.Contains(transcript, forbidden) {
			t.Fatalf("transcript leaked %q: %q", forbidden, transcript)
		}
	}
}

func TestCancellationReapsCurlSubprocess(t *testing.T) {
	curlPath := requireCurl(t)
	stall := startStallFixture(t)
	node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")
	runner := New(
		WithCurlExecutable(curlPath),
		WithPorts(stall.port, closedPort(t)),
		WithLimits(Limits{AttemptTimeout: 10 * time.Second, RunTimeout: 20 * time.Second}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type outcome struct {
		result Result
		err    error
	}
	done := make(chan outcome, 1)
	started := time.Now()
	go func() {
		result, _, err := runCollect(ctx, runner, node)
		done <- outcome{result: result, err: err}
	}()

	select {
	case <-stall.accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("curl never connected to the stalled fixture")
	}
	cancel()

	var got outcome
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not return after cancellation")
	}
	if !errors.Is(got.err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", got.err)
	}
	if !got.result.Canceled {
		t.Fatalf("Result.Canceled = false, want true (%+v)", got.result)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("cancellation took %v, want prompt reaping", elapsed)
	}
	select {
	case <-stall.closed:
	case <-time.After(10 * time.Second):
		// The promptness of Run's return is asserted above; allow a slow or
		// contended CI runner more time to finish closing the socket.
		t.Fatal("stalled connection stayed open; curl process was not reaped")
	}
}

func TestCallbackFailureReapsCurlSubprocess(t *testing.T) {
	curlPath := requireCurl(t)
	stall := startStallFixture(t)
	node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")
	runner := New(
		WithCurlExecutable(curlPath),
		WithPorts(stall.port, closedPort(t)),
		WithLimits(Limits{AttemptTimeout: 10 * time.Second, RunTimeout: 20 * time.Second}),
	)

	sentinel := errors.New("stop streaming")
	started := time.Now()
	result, err := runner.Run(context.Background(), node, func(event Event) error {
		if event.Stage == StageTCP || event.Stage == StageTLS {
			return sentinel
		}
		return nil
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Run() error = %v, want sentinel", err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("callback failure took %v, want prompt reaping", elapsed)
	}
	if result.Canceled {
		t.Fatalf("callback failure was reported as user cancellation: %+v", result)
	}
	// The callback can fire on the attempt's stage event before curl's
	// connection reaches the stall fixture. Only assert that a connection which
	// was actually accepted gets closed; otherwise the wait would be on a socket
	// that never existed.
	acceptedConn := false
	select {
	case <-stall.accepted:
		acceptedConn = true
	case <-time.After(10 * time.Second):
	}
	if acceptedConn {
		select {
		case <-stall.closed:
		case <-time.After(10 * time.Second):
			// Run's prompt return is asserted above; allow a contended runner
			// more time to finish closing the accepted socket.
			t.Fatal("stalled connection stayed open; callback failure did not reap curl")
		}
	}
}

func TestAttemptTimeoutThenIndependentHTTPResponse(t *testing.T) {
	curlPath := requireCurl(t)
	stall := startStallFixture(t)
	httpFixture := startHTTPFixture(t, 200, "", false)
	node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")
	runner := New(
		WithCurlExecutable(curlPath),
		WithPorts(stall.port, httpFixture.port),
		WithLimits(Limits{AttemptTimeout: 300 * time.Millisecond, RunTimeout: 5 * time.Second}),
	)
	result, _, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	httpsAttempt, _ := attemptFor(result, SchemeHTTPS)
	if !httpsAttempt.TimedOut {
		t.Fatalf("HTTPS attempt = %+v, want TimedOut", httpsAttempt)
	}
	if httpsAttempt.Responded() || httpsAttempt.Outcome == StageComplete {
		t.Fatalf("HTTPS timed out but reported success: %+v", httpsAttempt)
	}
	if httpsAttempt.Outcome != StageTLS && httpsAttempt.Outcome != StageTCP {
		t.Fatalf("HTTPS timeout outcome = %q, want tcp or tls", httpsAttempt.Outcome)
	}
	httpAttempt, _ := attemptFor(result, SchemeHTTP)
	if !httpAttempt.Responded() || httpAttempt.Status == nil || *httpAttempt.Status != 200 {
		t.Fatalf("HTTP attempt = %+v, want complete 200 after independent timeout", httpAttempt)
	}
	if result.Canceled || result.TimedOut {
		t.Fatalf("run-level cancellation/timeout after one attempt timeout: %+v", result)
	}
}

func TestTranscriptByteCapIsExplicit(t *testing.T) {
	curlPath := requireCurl(t)
	httpFixture := startHTTPFixture(t, 200, "", true)
	node := makeTestNode(t, "127.0.0.1", "diagnostic.test", "")
	const limit = 1024
	runner := New(
		WithCurlExecutable(curlPath),
		WithPorts(closedPort(t), httpFixture.port),
		WithLimits(Limits{MaxTranscriptBytes: limit}),
	)
	result, events, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Truncated {
		t.Fatalf("Result.Truncated = false, want true for a verbose response over %d bytes", limit)
	}
	total := 0
	for _, event := range events {
		total += len(event.Text)
	}
	if total > limit {
		t.Fatalf("emitted text = %d bytes, want <= %d", total, limit)
	}
	if !strings.Contains(strings.ToLower(eventText(events)), "truncated") {
		t.Fatalf("transcript does not explicitly report truncation: %q", eventText(events))
	}
}

func TestAddressAttemptCap(t *testing.T) {
	curlPath := requireCurl(t)
	resolver := &staticResolver{addrs: map[string][]netip.Addr{
		"node.test": {
			netip.MustParseAddr("127.0.0.1"),
			netip.MustParseAddr("127.0.0.2"),
			netip.MustParseAddr("127.0.0.3"),
		},
	}}
	node := makeTestNode(t, "node.test", "diagnostic.test", "")
	runner := New(
		WithCurlExecutable(curlPath),
		WithResolver(resolver),
		WithPorts(closedPort(t), closedPort(t)),
	)
	result, _, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(result.Addresses) != 2 {
		t.Fatalf("Addresses = %v, want two bounded addresses", result.Addresses)
	}
	if len(result.Attempts) != 4 {
		t.Fatalf("Attempts = %d, want 4 (two addresses x two schemes): %+v", len(result.Attempts), result.Attempts)
	}
}

func TestResolveFailureIsExplicitStage(t *testing.T) {
	curlPath := requireCurl(t)
	resolver := &staticResolver{err: errors.New("synthetic DNS failure")}
	node := makeTestNode(t, "node.test", "diagnostic.test", "")
	runner := New(WithCurlExecutable(curlPath), WithResolver(resolver))
	result, events, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.ResolveErr == "" {
		t.Fatalf("ResolveErr is empty: %+v", result)
	}
	if len(result.Attempts) != 0 {
		t.Fatalf("resolve failure produced attempts: %+v", result.Attempts)
	}
	if !strings.Contains(strings.ToLower(eventText(events)), "resolve") {
		t.Fatalf("resolve failure not exposed as a resolve stage: %+v", events)
	}
}

func TestTransportHostFallsBackToWebsiteName(t *testing.T) {
	curlPath := requireCurl(t)
	httpFixture := startHTTPFixture(t, 200, "", false)
	node := makeTestNode(t, "127.0.0.1", "", "transport.example")
	runner := New(
		WithCurlExecutable(curlPath),
		WithPorts(closedPort(t), httpFixture.port),
	)
	result, _, err := runCollect(context.Background(), runner, node)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Name != "transport.example" {
		t.Fatalf("Result.Name = %q, want transport host fallback", result.Name)
	}
	if got := httpFixture.lastHost(); !strings.HasPrefix(got, "transport.example:") {
		t.Fatalf("HTTP Host = %q, want transport.example", got)
	}
}

func TestNoHealthSelectorDaemonOrCoreImports(t *testing.T) {
	forbidden := []string{
		"github.com/nrf24l01/kurcl/internal/core",
		"github.com/nrf24l01/kurcl/internal/healthcheck",
		"github.com/nrf24l01/kurcl/internal/selector",
		"github.com/nrf24l01/kurcl/internal/daemon",
	}
	matches, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	for _, path := range matches {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s) error = %v", path, err)
		}
		for _, importPath := range forbidden {
			if strings.Contains(string(content), `"`+importPath) {
				t.Errorf("%s imports forbidden package %s", path, importPath)
			}
		}
	}
}
