package mihomo

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

const trafficPayloadSize = 32 * 1024

// TestMihomoTrafficTotalsMatchRealBytes proves the adapter's traffic deltas are
// derived from the pinned core's cumulative upTotal/downTotal and measured in
// real bytes. It generates known local Shadowsocks HTTPS traffic and checks:
//   - the raw /traffic totals advance by at least the application payload
//     (backend byte counters include protocol/TLS overhead);
//   - the adapter's emitted DownBytes sum is at least the payload (no blip
//     undercount) and does not exceed the raw total delta by more than a window;
//   - every emitted sample carries a real positive interval (no fabricated 1ms).
func TestMihomoTrafficTotalsMatchRealBytes(t *testing.T) {
	binary := requirePinnedMihomo(t)
	ss := startShadowsocksTestServer(t, "traffic-password")
	t.Cleanup(ss.Close)

	payload := make([]byte, trafficPayloadSize)
	for i := range payload {
		payload[i] = byte('a' + i%26)
	}
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(target.Close)
	roots := x509.NewCertPool()
	roots.AddCert(target.Certificate())

	coreImpl, err := New(Config{
		BinaryPath:     binary,
		RuntimeDir:     t.TempDir(),
		StartTimeout:   45 * time.Second,
		StopTimeout:    10 * time.Second,
		APITimeout:     5 * time.Second,
		ProbeTimeout:   8 * time.Second,
		ProbeRootCAs:   roots,
		InitialBackoff: 200 * time.Millisecond,
		MaxBackoff:     2 * time.Second,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	nodeImpl := realShadowsocksNode(t, "traffic", ss.Addr(), "traffic-password")
	socksPort := freeTCPPort(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := coreImpl.Start(ctx, core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{nodeImpl},
		Listener:   core.ListenerConfig{Socks5Address: fmt.Sprintf("127.0.0.1:%d", socksPort)},
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer stopCancel()
		_ = coreImpl.Stop(stopCtx)
	})
	if err := coreImpl.Select(ctx, nodeImpl.ID); err != nil {
		t.Fatalf("Select: %v", err)
	}

	// Raw pinned /traffic stream: the source of truth for units.
	rawCtx, rawCancel := context.WithCancel(ctx)
	defer rawCancel()
	rawBody, err := coreImpl.api.stream(rawCtx, "/traffic", nil)
	if err != nil {
		t.Fatalf("raw /traffic stream: %v", err)
	}
	defer rawBody.Close()
	rawScanner := bufio.NewScanner(rawBody)
	rawScanner.Buffer(make([]byte, 4096), maxStreamLineBytes)
	readRawTotal := func() (int64, bool) {
		for rawScanner.Scan() {
			var line trafficLine
			if err := json.Unmarshal(rawScanner.Bytes(), &line); err != nil {
				continue
			}
			if line.DownTotal != nil {
				return *line.DownTotal, true
			}
		}
		return 0, false
	}
	baseline, ok := readRawTotal()
	if !ok {
		t.Fatalf("no baseline downTotal from /traffic")
	}

	// Adapter stream (starts priming on its own first tick).
	samples, err := coreImpl.WatchTraffic(ctx)
	if err != nil {
		t.Fatalf("WatchTraffic: %v", err)
	}

	// Let the adapter prime before generating traffic. Both /traffic readers
	// tick every second; two raw ticks guarantee the adapter has seen at least
	// one sample and established its baseline, so the generated traffic is
	// measured as deltas rather than folded into the priming sample.
	for i := 0; i < 2; i++ {
		baseline, ok = readRawTotal()
		if !ok {
			t.Fatalf("raw /traffic stream ended while priming the adapter")
		}
	}

	requestURL := target.URL + "/payload"
	const requests = 3
	for i := 0; i < requests; i++ {
		if _, err := fetchBodyViaSOCKS(ctx, fmt.Sprintf("127.0.0.1:%d", socksPort), target, roots, requestURL); err != nil {
			t.Fatalf("request %d through production SOCKS: %v", i, err)
		}
	}
	applicationBytes := int64(requests * trafficPayloadSize)

	// Wait until the raw total reflects the traffic (bounded).
	var rawDelta int64
	deadline := time.Now().Add(20 * time.Second)
	for {
		total, ok := readRawTotal()
		if !ok {
			t.Fatalf("raw /traffic stream ended before totals advanced")
		}
		rawDelta = total - baseline
		if rawDelta >= applicationBytes || time.Now().After(deadline) {
			break
		}
	}
	if rawDelta < applicationBytes {
		t.Fatalf("raw downTotal advanced %d bytes, want at least the %d application bytes", rawDelta, applicationBytes)
	}

	// Collect adapter samples until their sum covers the payload. The first
	// sample is the contract's metadata-only priming sample (zero deltas,
	// Interval 0); later samples must carry real deltas and a real interval.
	var adapterDown int64
	var adapterUp int64
	var collected int
	var primed bool
	collectDeadline := time.Now().Add(15 * time.Second)
	for adapterDown < applicationBytes && time.Now().Before(collectDeadline) {
		select {
		case sample, ok := <-samples:
			if !ok {
				t.Fatalf("adapter traffic stream closed early")
			}
			if !sample.HasTotals {
				t.Fatalf("emitted sample has no totals metadata: %+v", sample)
			}
			if !primed {
				primed = true
				if sample.UpBytes != 0 || sample.DownBytes != 0 || sample.Interval != 0 {
					t.Fatalf("first sample = %+v, want the zero-delta, zero-interval priming sample", sample)
				}
				continue
			}
			if sample.Interval <= 0 {
				t.Fatalf("emitted sample has non-positive interval %v", sample.Interval)
			}
			adapterDown += int64(sample.DownBytes)
			adapterUp += int64(sample.UpBytes)
			collected++
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for adapter traffic samples")
		}
	}
	if !primed {
		t.Fatalf("adapter never emitted the priming sample")
	}
	if adapterDown < applicationBytes {
		t.Fatalf("adapter DownBytes sum = %d, want at least %d application bytes", adapterDown, applicationBytes)
	}
	if adapterDown > rawDelta+trafficPayloadSize {
		t.Fatalf("adapter DownBytes sum %d exceeds raw total delta %d beyond one window", adapterDown, rawDelta)
	}
	if adapterUp <= 0 {
		t.Fatalf("adapter UpBytes sum = %d, want the request upload counted", adapterUp)
	}
	t.Logf("measured bytes: application_down=%d raw_down_delta=%d adapter_down=%d adapter_up=%d samples=%d",
		applicationBytes, rawDelta, adapterDown, adapterUp, collected)
}

// fetchBodyViaSOCKS performs one TLS HTTPS GET through the production SOCKS
// listener and returns the number of response body bytes read.
func fetchBodyViaSOCKS(ctx context.Context, proxyAddress string, target *httptest.Server, roots *x509.CertPool, rawURL string) (int64, error) {
	parsed, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	host := parsed.URL.Hostname()
	port := 443
	if parsed.URL.Port() != "" {
		port, err = strconv.Atoi(parsed.URL.Port())
		if err != nil {
			return 0, err
		}
	}
	requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, err := dialSOCKS5(requestCtx, proxyAddress, nil, host, port)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if deadline, ok := requestCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	tlsConn := tls.Client(conn, &tls.Config{ServerName: host, RootCAs: roots, MinVersion: tls.VersionTLS12})
	if err := tlsConn.HandshakeContext(requestCtx); err != nil {
		return 0, err
	}
	if _, err := fmt.Fprintf(tlsConn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", parsed.URL.RequestURI(), parsed.URL.Host); err != nil {
		return 0, err
	}
	response, err := http.ReadResponse(bufio.NewReader(tlsConn), parsed)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("status %d", response.StatusCode)
	}
	return io.Copy(io.Discard, response.Body)
}
