package mihomo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// xhttpCombo describes one cross-field XHTTP case: mode, optional
// download-settings JSON, and the node security mode.
type xhttpCombo struct {
	name       string
	mode       string
	download   string // empty = no download-settings
	security   node.SecurityMode
	wantOK     bool
	wantReason string
}

func xhttpComboNode(t *testing.T, combo xhttpCombo) node.Node {
	t.Helper()
	conn := node.Connection{
		Protocol:   node.ProtocolVLESS,
		Server:     "203.0.113.90",
		Port:       443,
		Credential: node.Credential{UUID: "11111111-2222-3333-4444-909090909090"},
		Transport: node.TransportOptions{
			Type: node.TransportXHTTP,
			Path: "/x",
			Host: "example.net",
			Mode: combo.mode,
		},
		Security: node.SecurityOptions{Mode: combo.security, ServerName: "example.net", ALPN: []string{"h2"}},
	}
	if combo.security == node.SecurityNone {
		conn.Security.ServerName = ""
		conn.Security.ALPN = nil
	}
	if combo.security == node.SecurityReality {
		conn.Security.Reality = &node.RealityOptions{PublicKey: validRealityKey(t), ShortID: "ab12"}
	}
	if combo.download != "" {
		download := strings.ReplaceAll(combo.download, `"public-key":"key"`,
			`"public-key":"`+validRealityKey(t)+`"`)
		conn.ProtocolOptions.Extra = map[string]string{"xhttp.download-settings": download}
	}
	n, err := node.New(combo.name, conn)
	if err != nil {
		t.Fatalf("node.New(%s) error = %v", combo.name, err)
	}
	return n
}

func xhttpCombos() []xhttpCombo {
	var combos []xhttpCombo
	modes := []string{"auto", "packet-up", "stream-up", "stream-one"}
	securities := []struct {
		name string
		mode node.SecurityMode
	}{
		{"tls", node.SecurityTLS},
		{"reality", node.SecurityReality},
		{"notls", node.SecurityNone},
	}
	downloads := []struct {
		name string
		json string
	}{
		{"no-download", ""},
		{"download-inherit", `{"server":"down.example.net","port":8443}`},
		{"download-tls-true", `{"server":"down.example.net","port":8443,"tls":true}`},
		{"download-tls-false", `{"server":"down.example.net","port":8443,"tls":false}`},
	}
	for _, mode := range modes {
		for _, security := range securities {
			for _, download := range downloads {
				combo := xhttpCombo{
					name:     mode + "-" + security.name + "-" + download.name,
					mode:     mode,
					download: download.json,
					security: security.mode,
				}
				switch {
				case security.mode == node.SecurityNone:
					combo.wantReason = "xhttp requires TLS"
				case download.json == "":
					combo.wantOK = true
				case mode == "stream-one":
					combo.wantReason = "stream-one"
				case download.name == "download-tls-false" && security.mode == node.SecurityReality:
					combo.wantReason = "REALITY requires TLS"
				default:
					combo.wantOK = true
				}
				combos = append(combos, combo)
			}
		}
	}
	// Download-side security/ALPN overrides on a TLS node.
	combos = append(combos,
		xhttpCombo{name: "tls-download-reality-tls-false", mode: "auto", security: node.SecurityTLS,
			download:   `{"server":"down.example.net","port":8443,"tls":false,"reality-opts":{"public-key":"key"}}`,
			wantReason: "REALITY requires TLS"},
		xhttpCombo{name: "tls-download-reality-tls-true", mode: "auto", security: node.SecurityTLS,
			download: `{"server":"down.example.net","port":8443,"tls":true,"reality-opts":{"public-key":"key"}}`,
			wantOK:   true},
		xhttpCombo{name: "tls-download-h3-tls-false", mode: "auto", security: node.SecurityTLS,
			download:   `{"server":"down.example.net","port":8443,"tls":false,"alpn":["h3"]}`,
			wantReason: "HTTP/3"},
		xhttpCombo{name: "tls-download-h3-tls-true", mode: "auto", security: node.SecurityTLS,
			download: `{"server":"down.example.net","port":8443,"tls":true,"alpn":["h3"]}`,
			wantOK:   true},
		xhttpCombo{name: "tls-download-h3-reality", mode: "auto", security: node.SecurityTLS,
			download:   `{"server":"down.example.net","port":8443,"tls":true,"alpn":["h3"],"reality-opts":{"public-key":"key"}}`,
			wantReason: "HTTP/3"},
		xhttpCombo{name: "tls-download-h2-tls-false", mode: "auto", security: node.SecurityTLS,
			download: `{"server":"down.example.net","port":8443,"tls":false,"alpn":["h2"]}`,
			wantOK:   true},
	)
	return combos
}

func TestXHTTPCrossFieldSupportsAgreement(t *testing.T) {
	for _, combo := range xhttpCombos() {
		t.Run(combo.name, func(t *testing.T) {
			n := xhttpComboNode(t, combo)
			support := supportNode(n)
			if support.Supported != combo.wantOK {
				t.Fatalf("Supports = %v (%q), want %v", support.Supported, support.Reason, combo.wantOK)
			}
			proxy, err := buildProxy(n)
			if combo.wantOK {
				if err != nil {
					t.Fatalf("buildProxy() error = %v, want success", err)
				}
				if proxy == nil {
					t.Fatalf("buildProxy() returned nil")
				}
				if err := validateRuntime(core.RuntimeConfig{
					Nodes:    []node.Node{n},
					Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
				}, defaultMaxNodes); err != nil {
					t.Fatalf("Validate() error = %v, want success", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("buildProxy() succeeded for a rejected combination")
			}
			if combo.wantReason != "" && !strings.Contains(support.Reason, combo.wantReason) {
				t.Fatalf("Reason = %q, want substring %q", support.Reason, combo.wantReason)
			}
			// A rejected node must never produce a runtime config.
			if _, renderErr := renderRuntime(core.RuntimeConfig{
				Nodes:    []node.Node{n},
				Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
			}, renderOptions{
				ControllerSocket: "/tmp/core.sock",
				Secret:           "s",
				ProbeListeners: map[node.ID]probeListener{
					n.ID: {Address: "127.0.0.1:39001", Username: "u", Password: "p"},
				},
			}); renderErr == nil {
				t.Fatalf("renderRuntime() accepted a rejected combination")
			}
		})
	}
}

func TestXHTTPCrossFieldBadNodeDoesNotInvalidatePool(t *testing.T) {
	good := xhttpComboNode(t, xhttpCombo{name: "good", mode: "auto", security: node.SecurityTLS, wantOK: true})
	bad := xhttpComboNode(t, xhttpCombo{name: "bad", mode: "stream-one", download: `{"server":"down.example.net","port":8443}`, security: node.SecurityTLS})
	if supportNode(bad).Supported {
		t.Fatalf("bad node reported supported")
	}
	if err := validateRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{good},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, defaultMaxNodes); err != nil {
		t.Fatalf("validateRuntime(good only) error = %v", err)
	}
}

func TestExplicitVMessAutoAccepted(t *testing.T) {
	conn := baseVLESS(t, "A", "203.0.113.91", "/x").Connection
	conn.Protocol = node.ProtocolVMess
	conn.Credential = node.Credential{UUID: "11111111-2222-3333-4444-919191919191"}
	conn.Transport = node.TransportOptions{Type: node.TransportTCP}
	conn.ProtocolOptions = node.ProtocolOptions{Encryption: "auto"}
	n, err := node.New("A", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	if result := supportNode(n); !result.Supported {
		t.Fatalf("explicit VMess auto unsupported: %+v", result)
	}
	if proxy := mustBuild(t, n); proxy["cipher"] != "auto" {
		t.Fatalf("cipher = %v, want auto", proxy["cipher"])
	}
}

func TestResourceBoundsDeterministic(t *testing.T) {
	coreImpl, err := New(Config{BinaryPath: "mihomo", RuntimeDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Probe sample cap.
	_, err = coreImpl.Probe(context.Background(), core.ProbeRequest{
		NodeID: "n", Kind: core.ProbePing, URL: "https://example.com/generate_204",
		ExpectedStatus: 204, Timeout: time.Second, Samples: maxProbeSamples + 1, Aggregate: core.AggregateMedian,
	})
	if !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("Probe(oversized samples) error = %v, want ErrInvalidConfig", err)
	}

	// Concurrent stream cap.
	for i := 0; i < maxStreams; i++ {
		if err := coreImpl.acquireStream(); err != nil {
			t.Fatalf("acquireStream(%d) error = %v", i, err)
		}
	}
	if err := coreImpl.acquireStream(); err == nil {
		t.Fatalf("acquireStream over cap succeeded")
	}
	coreImpl.releaseStream()
	if err := coreImpl.acquireStream(); err != nil {
		t.Fatalf("acquireStream after release error = %v", err)
	}
	coreImpl.releaseStream()

	// Lifecycle watcher cap.
	coreImpl.mu.Lock()
	coreImpl.started = true
	coreImpl.mu.Unlock()
	cancels := make([]context.CancelFunc, 0, maxLifecycleWatchers)
	for i := 0; i < maxLifecycleWatchers; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancels = append(cancels, cancel)
		if _, err := coreImpl.WatchLifecycle(ctx); err != nil {
			t.Fatalf("WatchLifecycle(%d) error = %v", i, err)
		}
	}
	overflowCtx, overflowCancel := context.WithCancel(context.Background())
	if _, err := coreImpl.WatchLifecycle(overflowCtx); !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("WatchLifecycle over cap error = %v, want ErrUnavailable", err)
	}
	overflowCancel()
	for _, cancel := range cancels {
		cancel()
	}
}

func TestStopReleasesRetainedLockAfterConfirmedExit(t *testing.T) {
	dir := t.TempDir()
	if err := ensurePrivateDir(dir); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}
	coreImpl, err := New(Config{BinaryPath: "mihomo", RuntimeDir: dir, StopTimeout: time.Second})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	lockFile, err := acquireLock(coreImpl.lockPath())
	if err != nil {
		t.Fatalf("acquireLock() error = %v", err)
	}
	coreImpl.mu.Lock()
	coreImpl.lockFile = lockFile
	coreImpl.mu.Unlock()

	// Simulate an unconfirmed failed start: lock retained, no supervised child.
	if err := coreImpl.finishFailedStart(nil, nil, errors.New("stop timeout"), errors.New("readiness failed")); err == nil {
		t.Fatalf("finishFailedStart() error = nil")
	}
	if !coreImpl.lockWasRetained() {
		t.Fatalf("lock not retained after unconfirmed stop")
	}

	// Stop must still be able to release ownership once the child is confirmed
	// gone (here there is no child, so confirmation is immediate).
	if err := coreImpl.Stop(context.Background()); err != nil {
		t.Fatalf("Stop(retained) error = %v", err)
	}
	if coreImpl.lockWasRetained() {
		t.Fatalf("lock still retained after Stop")
	}
	if coreImpl.lockFile != nil {
		t.Fatalf("lockFile still set after Stop")
	}
	if _, err := acquireLock(coreImpl.lockPath()); err != nil {
		t.Fatalf("runtime lock not released: %v", err)
	}
}

// --- Pinned binary regressions -------------------------------------------

func pinnedXHTTPRawConfig(t *testing.T, dir, mode string, reality bool, download string) []byte {
	t.Helper()
	tls := "true"
	security := ""
	if reality {
		security = fmt.Sprintf("    reality-opts:\n      public-key: %s\n      short-id: ab12\n", validRealityKey(t))
	}
	downloadBlock := ""
	if download != "" {
		downloadBlock = "      download-settings:\n" + download
	}
	return []byte(fmt.Sprintf(`mode: rule
allow-lan: false
external-controller: ""
external-controller-unix: %s
dns:
  enable: false
tun:
  enable: false
proxies:
  - name: k_a
    type: vless
    server: 198.51.100.92
    port: 443
    uuid: 11111111-2222-3333-4444-929292929292
    network: xhttp
    tls: %s
    servername: example.net
    alpn: [h2]
%s    xhttp-opts:
      path: /x
      host: example.net
      mode: %s
%sproxy-groups:
  - name: KURCL
    type: select
    proxies: [REJECT, k_a]
rules:
  - MATCH,KURCL
`, filepath.Join(dir, "core.sock"), tls, security, mode, downloadBlock))
}

func TestPinnedMihomoXHTTPCrossFieldRegressions(t *testing.T) {
	binary := os.Getenv("MIHOMO_BINARY")
	if binary == "" {
		t.Skip("MIHOMO_BINARY is not set; skipping pinned XHTTP cross-field regressions")
	}
	dir := filepath.Join(t.TempDir(), "core")
	if err := ensurePrivateDir(dir); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}
	coreImpl, err := New(Config{BinaryPath: binary, RuntimeDir: dir})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// The pinned backend rejects these raw configs; the adapter must reject the
	// equivalent nodes before rendering so a bad node cannot invalidate the pool.
	// `h3-tls-false` is runtime-invalid but passes `-t`; that gap is exactly why
	// the adapter must reject it without relying on the binary.
	invalidRaw := []struct {
		name          string
		mode          string
		reality       bool
		downloadYAML  string
		downloadJSON  string
		pinnedTReject bool
		adapterReason string
	}{
		{"stream-one", "stream-one", false,
			"        server: down.example.net\n        port: 8443\n        tls: true\n",
			`{"server":"down.example.net","port":8443,"tls":true}`, true, "stream-one"},
		{"reality-tls-false", "auto", true,
			"        server: down.example.net\n        port: 8443\n        tls: false\n",
			`{"server":"down.example.net","port":8443,"tls":false}`, true, "REALITY requires TLS"},
		{"h3-tls-false", "auto", false,
			"        server: down.example.net\n        port: 8443\n        tls: false\n        alpn: [h3]\n",
			`{"server":"down.example.net","port":8443,"tls":false,"alpn":["h3"]}`, false, "HTTP/3"},
	}
	for _, tc := range invalidRaw {
		t.Run("pinned-"+tc.name, func(t *testing.T) {
			raw := pinnedXHTTPRawConfig(t, dir, tc.mode, tc.reality, tc.downloadYAML)
			path := filepath.Join(dir, "raw-"+tc.name+".yaml")
			if err := writePrivateFile(path, raw); err != nil {
				t.Fatalf("writePrivateFile() error = %v", err)
			}
			validateErr := coreImpl.validateBinary(context.Background(), path)
			if tc.pinnedTReject && validateErr == nil {
				t.Fatalf("pinned mihomo -t accepted the invalid combination %q", tc.name)
			}
			if !tc.pinnedTReject && validateErr != nil {
				t.Fatalf("expected pinned -t to accept %q (runtime-invalid only), got %v", tc.name, validateErr)
			}

			// The adapter must reject the equivalent node regardless of -t.
			security := node.SecurityTLS
			if tc.reality {
				security = node.SecurityReality
			}
			n := xhttpComboNode(t, xhttpCombo{
				name:     tc.name,
				mode:     tc.mode,
				security: security,
				download: tc.downloadJSON,
			})
			support := supportNode(n)
			if support.Supported {
				t.Fatalf("adapter reported %q supported", tc.name)
			}
			if !strings.Contains(support.Reason, tc.adapterReason) {
				t.Fatalf("%q reason = %q, want %q", tc.name, support.Reason, tc.adapterReason)
			}
		})
	}

	// Every adapter-supported combo must render and pass the pinned -t.
	for _, combo := range xhttpCombos() {
		if !combo.wantOK {
			continue
		}
		t.Run("pinned-accepts-"+combo.name, func(t *testing.T) {
			n := xhttpComboNode(t, combo)
			data, err := renderRuntime(core.RuntimeConfig{
				Nodes:    []node.Node{n},
				Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
			}, renderOptions{
				ControllerSocket: filepath.Join(dir, "core.sock"),
				Secret:           "test-secret",
				ProbeListeners: map[node.ID]probeListener{
					n.ID: {Address: "127.0.0.1:39001", Username: "u", Password: "p"},
				},
			})
			if err != nil {
				t.Fatalf("renderRuntime() error = %v", err)
			}
			path := filepath.Join(dir, "combo-"+combo.name+".yaml")
			if err := writePrivateFile(path, data); err != nil {
				t.Fatalf("writePrivateFile() error = %v", err)
			}
			if err := coreImpl.validateBinary(context.Background(), path); err != nil {
				t.Fatalf("pinned mihomo -t rejected supported combo %q: %v", combo.name, err)
			}
		})
	}
}
