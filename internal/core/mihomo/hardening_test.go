package mihomo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/subscription/parser"
)

func parseClashOne(t *testing.T, body string) node.Node {
	t.Helper()
	result, err := parser.Parse([]byte(body), parser.DefaultOptions())
	if err != nil {
		t.Fatalf("parser.Parse() error = %v", err)
	}
	if len(result.Nodes) != 1 {
		t.Fatalf("parser.Parse() nodes = %d, want 1", len(result.Nodes))
	}
	return result.Nodes[0]
}

func TestDialerProxyRejectedPerNode(t *testing.T) {
	bad := parseClashOne(t, `proxies:
  - name: "Depends On Provider"
    type: vless
    server: 198.51.100.50
    port: 443
    uuid: 11111111-2222-3333-4444-505050505050
    network: ws
    tls: true
    servername: example.net
    ws-opts:
      path: /ws
    dialer-proxy: provider-node-not-rendered
`)
	support := supportNode(bad)
	if support.Supported {
		t.Fatalf("dialer-proxy node reported supported")
	}
	if !strings.Contains(support.Reason, "dialer-proxy") {
		t.Fatalf("dialer-proxy reason is not actionable: %q", support.Reason)
	}
	if _, err := buildProxy(bad); err == nil {
		t.Fatalf("buildProxy(dialer-proxy) error = nil, want rejection")
	}
	if err := validateRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{bad},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, defaultMaxNodes); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("validateRuntime(dialer-proxy) error = %v, want ErrInvalidConfig", err)
	}

	// A bad node must not invalidate unrelated supported nodes: filtering by
	// Supports yields a runtime that validates.
	good := parseClashOne(t, `proxies:
  - name: "Independent"
    type: vless
    server: 198.51.100.51
    port: 443
    uuid: 11111111-2222-3333-4444-515151515151
    network: tcp
    tls: true
    servername: example.net
`)
	if !supportNode(good).Supported {
		t.Fatalf("independent node unexpectedly unsupported: %+v", supportNode(good))
	}
	if err := validateRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{good},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, defaultMaxNodes); err != nil {
		t.Fatalf("validateRuntime(good only) error = %v", err)
	}
}

func TestDialerProxyValuesAllRejected(t *testing.T) {
	for _, value := range []string{"DIRECT", "REJECT", SelectGroup, "k_someid"} {
		conn := baseVLESS(t, "A", "203.0.113.60", "/xhttp").Connection
		conn.ProtocolOptions.Extra = map[string]string{"dialer-proxy": value}
		n, err := node.New("A", conn)
		if err != nil {
			t.Fatalf("node.New() error = %v", err)
		}
		if result := supportNode(n); result.Supported {
			t.Fatalf("dialer-proxy %q reported supported", value)
		}
	}
}

func TestVMessCipherMapping(t *testing.T) {
	cases := map[string]string{
		"none":              "none",
		"zero":              "zero",
		"aes-128-gcm":       "aes-128-gcm",
		"chacha20-poly1305": "chacha20-poly1305",
		"aes-128-cfb":       "aes-128-cfb",
	}
	for cipher, want := range cases {
		body := `proxies:
  - name: "VMess ` + cipher + `"
    type: vmess
    server: 198.51.100.52
    port: 443
    uuid: 11111111-2222-3333-4444-525252525252
    alterId: 0
    cipher: ` + cipher + `
    network: tcp
    tls: true
    servername: example.net
`
		n := parseClashOne(t, body)
		if result := supportNode(n); !result.Supported {
			t.Fatalf("cipher %q unsupported: %+v", cipher, result)
		}
		proxy := mustBuild(t, n)
		if proxy["cipher"] != want {
			t.Fatalf("cipher %q rendered as %v, want %q", cipher, proxy["cipher"], want)
		}
	}

	// Auto (no explicit cipher) stays auto.
	auto := parseClashOne(t, `proxies:
  - name: "VMess auto"
    type: vmess
    server: 198.51.100.53
    port: 443
    uuid: 11111111-2222-3333-4444-535353535353
    alterId: 0
    cipher: auto
    network: tcp
    tls: true
    servername: example.net
`)
	if proxy := mustBuild(t, auto); proxy["cipher"] != "auto" {
		t.Fatalf("auto cipher = %v", proxy["cipher"])
	}

	// An unsupported cipher is rejected explicitly.
	conn := baseVLESS(t, "A", "203.0.113.61", "/x").Connection
	conn.Protocol = node.ProtocolVMess
	conn.Credential = node.Credential{UUID: "11111111-2222-3333-4444-616161616161"}
	conn.Transport = node.TransportOptions{Type: node.TransportTCP}
	conn.ProtocolOptions = node.ProtocolOptions{Encryption: "bogus-cipher"}
	bad, err := node.New("A", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	support := supportNode(bad)
	if support.Supported || !strings.Contains(support.Reason, "unsupported VMess cipher") {
		t.Fatalf("bogus VMess cipher support = %+v", support)
	}
}

func TestFingerprintKeyPerProtocol(t *testing.T) {
	fingerprintNode := func(protocol node.Protocol) node.Node {
		conn := node.Connection{
			Protocol:   protocol,
			Server:     "203.0.113.70",
			Port:       443,
			Transport:  node.TransportOptions{Type: node.TransportTCP},
			Security:   node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.net", Fingerprint: "chrome"},
			Credential: node.Credential{},
		}
		switch protocol {
		case node.ProtocolVLESS, node.ProtocolVMess:
			conn.Credential.UUID = "11111111-2222-3333-4444-717171717171"
		case node.ProtocolTrojan:
			conn.Credential.Password = "pw"
		case node.ProtocolTUIC:
			conn.Credential.UUID = "11111111-2222-3333-4444-727272727272"
			conn.Credential.Password = "pw"
		case node.ProtocolHysteria2:
			conn.Credential.Password = "pw"
		}
		n, err := node.New(string(protocol), conn)
		if err != nil {
			t.Fatalf("node.New(%s) error = %v", protocol, err)
		}
		return n
	}

	// A browser fingerprint is a client TLS identity, never a certificate pin.
	for _, protocol := range []node.Protocol{node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan} {
		proxy := mustBuild(t, fingerprintNode(protocol))
		if proxy["client-fingerprint"] != "chrome" {
			t.Fatalf("%s client-fingerprint = %v", protocol, proxy["client-fingerprint"])
		}
		if _, exists := proxy["fingerprint"]; exists {
			t.Fatalf("%s browser fingerprint must not be rendered as a certificate pin: %v", protocol, proxy["fingerprint"])
		}
	}
	// Hysteria2 and TUIC have no client-fingerprint field in the pinned backend;
	// emitting a browser name as `fingerprint` would be rejected at config load.
	for _, protocol := range []node.Protocol{node.ProtocolTUIC, node.ProtocolHysteria2} {
		if result := supportNode(fingerprintNode(protocol)); result.Supported {
			t.Fatalf("%s must reject a browser fingerprint", protocol)
		}
	}
}

func TestBoundedProbeTimeout(t *testing.T) {
	if got := boundedProbeTimeout(0, 10*time.Second); got != 10*time.Second {
		t.Fatalf("boundedProbeTimeout(0) = %s", got)
	}
	if got := boundedProbeTimeout(time.Hour, 10*time.Second); got != 10*time.Second {
		t.Fatalf("boundedProbeTimeout(1h) = %s, want adapter cap", got)
	}
	if got := boundedProbeTimeout(2*time.Second, 10*time.Second); got != 2*time.Second {
		t.Fatalf("boundedProbeTimeout(2s) = %s", got)
	}
}

func TestFailedStartRetainsLockWhenStopUnconfirmed(t *testing.T) {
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
	t.Cleanup(func() {
		if coreImpl.lockFile != nil {
			releaseLock(coreImpl.lockFile)
		}
	})

	stopErr := errors.New("stop timeout")
	cause := errors.New("readiness failed")
	err = coreImpl.finishFailedStart(nil, nil, stopErr, cause)
	if !errors.Is(err, core.ErrUnavailable) || !errors.Is(err, cause) || !errors.Is(err, stopErr) {
		t.Fatalf("finishFailedStart() error = %v", err)
	}
	if !coreImpl.lockWasRetained() {
		t.Fatalf("lockRetained = false after unconfirmed stop")
	}
	if coreImpl.lockFile == nil {
		t.Fatalf("lockFile cleared after unconfirmed stop")
	}
	if _, err := acquireLock(coreImpl.lockPath()); err == nil {
		t.Fatalf("runtime lock was released despite unconfirmed child exit")
	}

	// Confirmed stop clears retention and releases ownership.
	other, err := New(Config{BinaryPath: "mihomo", RuntimeDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := other.finishFailedStart(nil, nil, nil, nil); err != nil {
		t.Fatalf("finishFailedStart(confirmed) error = %v", err)
	}
	if other.lockWasRetained() {
		t.Fatalf("lockRetained = true after confirmed stop")
	}
}

func TestJSONControlCharactersRejectedInXHTTP(t *testing.T) {
	cases := []struct {
		name  string
		extra string
	}{
		{"header newline", `{"headers":{"X-Test":"a\nb"}}`},
		{"server newline", `{"server":"down.example.net\nHost: evil"}`},
		{"path newline", `{"path":"/x\n/y"}`},
		{"host c1", "{\"host\":\"a\u0085b\"}"},
		{"reality control", `{"reality-opts":{"public-key":"key\nvalue"}}`},
		{"trailing json", `{"port":443}{"port":8443}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := baseVLESS(t, "A", "203.0.113.62", "/xhttp").Connection
			conn.ProtocolOptions.Extra = map[string]string{"xhttp.download-settings": tc.extra}
			n, err := node.New("A", conn)
			if err != nil {
				t.Fatalf("node.New() error = %v", err)
			}
			if result := supportNode(n); result.Supported {
				t.Fatalf("xhttp download-settings %q reported supported", tc.extra)
			}
		})
	}
}

func TestDownloadSettingsSkipCertVerifyWarns(t *testing.T) {
	conn := baseVLESS(t, "A", "203.0.113.63", "/xhttp").Connection
	conn.ProtocolOptions.Extra = map[string]string{
		"xhttp.download-settings": `{"server":"down.example.net","port":8443,"tls":true,"skip-cert-verify":true}`,
	}
	n, err := node.New("A", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	support := supportNode(n)
	if !support.Supported {
		t.Fatalf("supportNode() = %+v", support)
	}
	joined := strings.Join(support.Warnings, " ")
	if !strings.Contains(joined, "skip-cert-verify") {
		t.Fatalf("missing skip-cert-verify warning: %v", support.Warnings)
	}
}

// TestPinnedMihomoRejectsRawDialerProxy documents why the adapter refuses any
// provider dialer-proxy: the pinned binary rejects a dangling reference and
// would invalidate the whole runtime config.
func TestPinnedMihomoRejectsRawDialerProxy(t *testing.T) {
	binary := os.Getenv("MIHOMO_BINARY")
	if binary == "" {
		t.Skip("MIHOMO_BINARY is not set; skipping pinned dialer-proxy regression")
	}
	dir := filepath.Join(t.TempDir(), "core")
	if err := ensurePrivateDir(dir); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}
	coreImpl, err := New(Config{BinaryPath: binary, RuntimeDir: dir})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	raw := []byte(`mode: rule
allow-lan: false
external-controller: ""
external-controller-unix: ` + filepath.Join(dir, "core.sock") + `
dns:
  enable: false
tun:
  enable: false
proxies:
  - name: k_a
    type: ss
    server: 198.51.100.80
    port: 8388
    cipher: aes-256-gcm
    password: ss-password
    dialer-proxy: provider-node-not-rendered
proxy-groups:
  - name: KURCL
    type: select
    proxies: [REJECT, k_a]
rules:
  - MATCH,KURCL
`)
	path := filepath.Join(dir, "raw-dialer.yaml")
	if err := writePrivateFile(path, raw); err != nil {
		t.Fatalf("writePrivateFile() error = %v", err)
	}
	if err := coreImpl.validateBinary(context.Background(), path); err == nil {
		t.Fatalf("pinned mihomo -t accepted a dangling dialer-proxy; adapter rejection assumption is wrong")
	}
}

func TestVersionScriptPathIsPrivate(t *testing.T) {
	// Guard the test helper's script permissions so the fixture cannot leak.
	binary := writeVersionScript(t, "Mihomo Meta v1.19.34 linux amd64")
	info, err := os.Stat(binary)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("version script mode = %o", info.Mode().Perm())
	}
	if filepath.Dir(binary) == "." {
		t.Fatalf("version script path is not absolute")
	}
}
