package mihomo

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
)

// newMixedPortCore starts a real core with a local Shadowsocks node and returns
// the single application address. Both SOCKS5 and HTTP proxy are expected on it.
func newMixedPortCore(t *testing.T) (string, *countingHTTPS) {
	t.Helper()
	binary := requirePinnedMihomo(t)
	password := "mixed-port-password"
	ss := startShadowsocksTestServer(t, password)
	nodeA := realShadowsocksNode(t, "mixed-a", ss.Addr(), password)
	target := newCountingHTTPS(t)

	coreImpl, err := New(Config{
		BinaryPath:   binary,
		RuntimeDir:   testTempDir(t),
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout: 40 * time.Second,
		StopTimeout:  8 * time.Second,
		APITimeout:   4 * time.Second,
		ProbeTimeout: 6 * time.Second,
		ProbeRootCAs: target.roots,
		MaxNodes:     8,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	address := fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.Cleanup(cancel)
	cfg := core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{nodeA},
		Listener:   core.ListenerConfig{Socks5Address: address},
	}
	if err := coreImpl.Start(ctx, cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer stopCancel()
		_ = coreImpl.Stop(stopCtx)
	})
	if err := coreImpl.Select(ctx, nodeA.ID); err != nil {
		t.Fatalf("Select() error = %v", err)
	}
	return address, target
}

func mixedTransport(t *testing.T, scheme, address string, roots *x509.CertPool) *http.Transport {
	t.Helper()
	proxyURL, err := url.Parse(scheme + "://" + address)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	return &http.Transport{
		Proxy:           http.ProxyURL(proxyURL),
		TLSClientConfig: &tls.Config{RootCAs: roots},
	}
}

// TestMixedPortServesSOCKS5AndHTTPProxy proves one port serves both protocols
// for the same target through a real Shadowsocks node.
func TestMixedPortServesSOCKS5AndHTTPProxy(t *testing.T) {
	address, target := newMixedPortCore(t)
	targetURL := target.URL("/ok")

	for _, scheme := range []string{"socks5", "http"} {
		client := &http.Client{Transport: mixedTransport(t, scheme, address, target.roots), Timeout: 20 * time.Second}
		resp, err := client.Get(targetURL)
		if err != nil {
			t.Fatalf("%s proxy GET error = %v", scheme, err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "") {
			t.Fatalf("%s proxy response = %d", scheme, resp.StatusCode)
		}
	}
	if got := target.Count(); got < 2 {
		t.Fatalf("target saw %d requests, want at least 2 (one per protocol)", got)
	}
}

// TestMixedPortAcceptsHTTPAbsoluteURI checks the plain-request proxy form that
// curl and browsers use for http:// URLs on the same port. It needs a plain
// HTTP target: an absolute-URI request carries no TLS tunnel.
func TestMixedPortAcceptsHTTPAbsoluteURI(t *testing.T) {
	address, _ := newMixedPortCore(t)
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(plain.Close)
	conn, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		t.Fatalf("dial mixed port: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: close\r\n\r\n",
		plain.URL+"/ok", strings.TrimPrefix(plain.URL, "http://"))
	statusLine, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("read status line: %v", err)
	}
	if !strings.HasPrefix(statusLine, "HTTP/1.1 200") {
		t.Fatalf("absolute-URI status = %q", strings.TrimSpace(statusLine))
	}
}
