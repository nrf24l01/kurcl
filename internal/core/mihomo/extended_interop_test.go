package mihomo

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/subscription/parser"
)

// extendedClashFixture exercises every newly supported proxy type through the
// real Clash parser, so the parser and the adapter are proven to agree.
const extendedClashFixture = `
proxies:
  - name: anytls
    type: anytls
    server: 198.51.100.10
    port: 443
    password: pass
    sni: example.com
    skip-cert-verify: true
  - name: mieru
    type: mieru
    server: 198.51.100.11
    port: 443
    transport: TCP
    username: user
    password: pass
  - name: sudoku
    type: sudoku
    server: 198.51.100.12
    port: 443
    key: 11111111-2222-3333-4444-555555555555
    aead-method: chacha20-poly1305
    padding-min: 2
    padding-max: 7
    table-type: prefer_ascii
  - name: snell
    type: snell
    server: 198.51.100.13
    port: 443
    psk: pskvalue
    version: 3
    obfs-opts:
      mode: http
      host: example.com
  - name: ssr
    type: ssr
    server: 198.51.100.14
    port: 443
    cipher: aes-256-cfb
    password: pass
    obfs: plain
    protocol: origin
  - name: hysteria
    type: hysteria
    server: 198.51.100.15
    port: 443
    auth-str: auth
    up: 50
    down: 100
    sni: example.com
  - name: shadowquic
    type: shadowquic
    server: 198.51.100.16
    port: 443
    username: user
    password: pass
    sni: example.com
  - name: wireguard
    type: wireguard
    server: 198.51.100.17
    port: 51820
    private-key: eCtXsJZ27+4PbhDkHnB923tkUn2Gj59wZw5wFA75MnU=
    public-key: Cr8hWlKvtDt7nrvf+f0brNQQzabAqrjfBvas9pmowjo=
    ip: 172.16.0.2
    allowed-ips: ['0.0.0.0/0']
    mtu: 1408
  - name: amneziawg
    type: wireguard
    server: 198.51.100.18
    port: 51820
    private-key: eCtXsJZ27+4PbhDkHnB923tkUn2Gj59wZw5wFA75MnU=
    public-key: Cr8hWlKvtDt7nrvf+f0brNQQzabAqrjfBvas9pmowjo=
    ip: 172.16.0.2
    amnezia-wg-option:
      jc: 5
      jmin: 500
      jmax: 501
      s1: 30
      s2: 40
      h1: 123456
      h2: 67543
      h3: 123123
      h4: 32345
  - name: masque
    type: masque
    server: 198.51.100.19
    port: 443
    private-key: MASQUE_PRIVATE_KEY
    public-key: MASQUE_PUBLIC_KEY
    ip: 172.16.0.2/32
    mtu: 1280
  - name: trojan-reality
    type: trojan
    server: 198.51.100.21
    port: 443
    password: pass
    sni: www.microsoft.com
    client-fingerprint: firefox
    reality-opts:
      public-key: TROJAN_REALITY_PBK
      short-id: f73b7e
  - name: openvpn
    type: openvpn
    server: 198.51.100.20
    port: 1194
    mode: udp
    username: ovpn-user
    password: ovpn-pass
    ca: |
      OVPN_CA
`

// TestExtendedProtocolsParseRenderAndValidate is the end-to-end contract test:
// the real Clash parser accepts each new proxy type, the adapter reports it
// supported, and the pinned binary accepts the rendered runtime configuration.
func TestExtendedProtocolsParseRenderAndValidate(t *testing.T) {
	binary := requirePinnedMihomo(t)
	body := extendedFixtureBody(t)
	result, err := parser.Parse([]byte(body), parser.Options{})
	if err != nil {
		t.Fatalf("parser.Parse() error = %v", err)
	}
	if len(result.Rejected) != 0 {
		t.Fatalf("parser rejected %d entries: %+v", len(result.Rejected), result.Rejected)
	}
	if len(result.Nodes) != 12 {
		t.Fatalf("parsed %d nodes, want 12", len(result.Nodes))
	}
	for _, n := range result.Nodes {
		if outcome := supportNode(n); !outcome.Supported {
			t.Fatalf("parsed node %q is unsupported by the adapter: %+v", n.Name, outcome)
		}
	}

	coreImpl, err := New(Config{
		BinaryPath: binary,
		RuntimeDir: testTempDir(t),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxNodes:   32,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	listeners := make(map[node.ID]probeListener, len(result.Nodes))
	for i, n := range result.Nodes {
		listeners[n.ID] = probeListener{
			Address:  fmt.Sprintf("127.0.0.1:%d", 39600+i),
			Username: "u",
			Password: "p",
		}
	}
	data, err := renderRuntime(core.RuntimeConfig{
		Nodes:    result.Nodes,
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{
		ControllerSocket: filepath.Join(coreImpl.cfg.RuntimeDir, "core.sock"),
		Secret:           "test-secret",
		ProbeListeners:   listeners,
	})
	if err != nil {
		t.Fatalf("renderRuntime() error = %v", err)
	}
	path := filepath.Join(coreImpl.cfg.RuntimeDir, "interop.yaml")
	if err := writePrivateFile(path, data); err != nil {
		t.Fatalf("writePrivateFile() error = %v", err)
	}
	if err := coreImpl.validateBinary(context.Background(), path); err != nil {
		t.Fatalf("pinned mihomo -t rejected the parsed+rendered config: %v\n%s", err, data)
	}
}

// extendedFixtureBody substitutes the generated key material so the fixture
// stays readable.
func extendedFixtureBody(t *testing.T) string {
	t.Helper()
	priv, pub, ca := extendedKeyMaterial()
	body := extendedClashFixture
	body = replaceAll(body, "MASQUE_PRIVATE_KEY", priv)
	body = replaceAll(body, "MASQUE_PUBLIC_KEY", pub)
	body = replaceAll(body, "OVPN_CA", indentBlock(ca, "      "))
	body = replaceAll(body, "TROJAN_REALITY_PBK", testRealityPublicKey)
	return body
}

func replaceAll(s, old, new string) string {
	for {
		idx := indexOf(s, old)
		if idx < 0 {
			return s
		}
		s = s[:idx] + new + s[idx+len(old):]
	}
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// indentBlock indents every line after the first, matching a YAML block scalar.
func indentBlock(text, indent string) string {
	out := make([]byte, 0, len(text)+16)
	for i, line := range splitLines(text) {
		if i > 0 {
			out = append(out, []byte("\n"+indent)...)
		}
		out = append(out, line...)
	}
	return string(out)
}

func splitLines(text string) []string {
	var lines []string
	current := make([]byte, 0, 64)
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, string(current))
			current = current[:0]
			continue
		}
		current = append(current, text[i])
	}
	if len(current) > 0 {
		lines = append(lines, string(current))
	}
	return lines
}
