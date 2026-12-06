package mihomo

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/subscription/parser"
)

// These tests import the neutral subscription parser from an adapter test. That
// is allowed by the import boundary: parser does not import the adapter, so
// there is no cycle, and the test proves the real parser -> adapter contract.

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "subscription", "parser", "testdata", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", name, err)
	}
	return data
}

func parseFixture(t *testing.T, name string) parser.Result {
	t.Helper()
	result, err := parser.Parse(readFixture(t, name), parser.DefaultOptions())
	if err != nil {
		t.Fatalf("parser.Parse(%s) error = %v", name, err)
	}
	if len(result.Nodes) == 0 {
		t.Fatalf("parser.Parse(%s) produced no nodes (rejected %+v)", name, result.Rejected)
	}
	return result
}

func nodeByName(t *testing.T, nodes []node.Node, name string) node.Node {
	t.Helper()
	for _, n := range nodes {
		if n.Name == name {
			return n
		}
	}
	t.Fatalf("node %q not found in %v", name, nodeNames(nodes))
	return node.Node{}
}

func nodeNames(nodes []node.Node) []string {
	names := make([]string, 0, len(nodes))
	for _, n := range nodes {
		names = append(names, n.Name)
	}
	return names
}

func mustBuild(t *testing.T, n node.Node) map[string]any {
	t.Helper()
	proxy, err := buildProxy(n)
	if err != nil {
		t.Fatalf("buildProxy(%s) error = %v", n.Name, err)
	}
	return proxy
}

// TestParserFixturesAdapterAgreement is the cross-package contract test: every
// parsed fixture node must either render successfully or be rejected with a
// non-empty actionable reason, and Supports must imply renderability.
func TestParserFixturesAdapterAgreement(t *testing.T) {
	fixtures := []string{
		"uri-list.txt", "base64_standard.txt", "base64_urlsafe.txt",
		"vless_xhttp_reality.txt", "clash.yaml",
	}
	for _, fixture := range fixtures {
		t.Run(fixture, func(t *testing.T) {
			result := parseFixture(t, fixture)
			for _, n := range result.Nodes {
				support := supportNode(n)
				proxy, renderErr := buildProxy(n)
				if support.Supported {
					if renderErr != nil {
						t.Fatalf("%s: Supports=true but buildProxy failed: %v", n.Name, renderErr)
					}
					if proxy == nil {
						t.Fatalf("%s: Supports=true but buildProxy returned nil", n.Name)
					}
					single := core.RuntimeConfig{
						Nodes:    []node.Node{n},
						Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
					}
					if err := validateRuntime(single, defaultMaxNodes); err != nil {
						t.Fatalf("%s: Supports=true but Validate failed: %v", n.Name, err)
					}
					continue
				}
				if renderErr == nil {
					t.Fatalf("%s: Supports=false but buildProxy succeeded", n.Name)
				}
				if strings.TrimSpace(support.Reason) == "" {
					t.Fatalf("%s: unsupported without an actionable reason", n.Name)
				}
			}
		})
	}
}

func TestVLESSXHTTPRealityFixtureMaps(t *testing.T) {
	result := parseFixture(t, "vless_xhttp_reality.txt")
	n := result.Nodes[0]

	// The fixture carries spx (REALITY spider-x). The pinned backend cannot
	// apply it, so the node is truthfully reported unsupported rather than
	// silently dropping a connectivity/security option.
	support := supportNode(n)
	if support.Supported {
		t.Fatalf("fixture with spx must be unsupported, got %+v", support)
	}
	if !strings.Contains(strings.ToLower(support.Reason), "spx") {
		t.Fatalf("spx rejection is not actionable: %q", support.Reason)
	}
	if _, err := buildProxy(n); err == nil {
		t.Fatalf("buildProxy(fixture with spx) error = nil, want rejection")
	}

	// Without spx, the remaining XHTTP/REALITY fields map exactly.
	conn := n.Connection
	delete(conn.ProtocolOptions.Extra, "spx")
	withoutSPX, err := node.New(n.Name, conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	support = supportNode(withoutSPX)
	if !support.Supported {
		t.Fatalf("supportNode(without spx) = %+v, want supported", support)
	}
	proxy := mustBuild(t, withoutSPX)
	if proxy["type"] != "vless" || proxy["network"] != "xhttp" {
		t.Fatalf("proxy = %v", proxy)
	}
	if proxy["tls"] != true {
		t.Fatalf("reality node must render tls: true, proxy = %v", proxy)
	}
	reality, ok := proxy["reality-opts"].(map[string]any)
	if !ok || reality["public-key"] != "public-key" {
		t.Fatalf("reality-opts = %v", proxy["reality-opts"])
	}
	options, ok := proxy["xhttp-opts"].(map[string]any)
	if !ok {
		t.Fatalf("xhttp-opts missing: %v", proxy)
	}
	if options["path"] != "/xhttp?ed=2048" || options["mode"] != "packet-up" {
		t.Fatalf("xhttp-opts = %v", options)
	}
	if options["x-padding-bytes"] != "100-1000" {
		t.Fatalf("x-padding-bytes = %v", options["x-padding-bytes"])
	}
	if options["sc-max-each-post-bytes"] != "1000000" {
		t.Fatalf("sc-max-each-post-bytes = %v", options["sc-max-each-post-bytes"])
	}
}

func TestTUICFixtureUsesTCPAndMapsOptions(t *testing.T) {
	result := parseFixture(t, "clash.yaml")
	n := nodeByName(t, result.Nodes, "TUIC Node")
	if n.Transport.Type != node.TransportTCP {
		t.Fatalf("parser TUIC transport = %q, want tcp", n.Transport.Type)
	}
	support := supportNode(n)
	if !support.Supported {
		t.Fatalf("supportNode(TUIC) = %+v, want supported", support)
	}
	proxy := mustBuild(t, n)
	if _, exists := proxy["network"]; exists {
		t.Fatalf("TUIC proxy must not render a network field: %v", proxy)
	}
	if proxy["type"] != "tuic" {
		t.Fatalf("type = %v", proxy["type"])
	}
	if proxy["congestion-controller"] != "bbr" || proxy["udp-relay-mode"] != "native" {
		t.Fatalf("TUIC options not mapped: %v", proxy)
	}

	// The adapter also accepts the neutral QUIC marker some sources used
	// before the parser normalized TUIC to TCP.
	conn := n.Connection
	conn.Transport.Type = node.TransportQUIC
	quicNode, err := node.New(n.Name, conn)
	if err != nil {
		t.Fatalf("node.New(quic tuic) error = %v", err)
	}
	if result := supportNode(quicNode); !result.Supported {
		t.Fatalf("supportNode(TUIC quic) = %+v, want supported", result)
	}
	quicProxy := mustBuild(t, quicNode)
	if _, exists := quicProxy["network"]; exists {
		t.Fatalf("TUIC quic proxy must not render a network field: %v", quicProxy)
	}
}

func TestShadowsocksUDPTrueRenders(t *testing.T) {
	ss := shadowsocksNode(t, "SS", "203.0.113.12")
	conn := ss.Connection
	conn.ProtocolOptions.Extra = map[string]string{"udp": "true", "tfo": "1"}
	ss, err := node.New("SS", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	if result := supportNode(ss); !result.Supported {
		t.Fatalf("supportNode(udp=true) = %+v", result)
	}
	proxy := mustBuild(t, ss)
	if proxy["udp"] != true {
		t.Fatalf("udp = %v, want true", proxy["udp"])
	}
	if proxy["tfo"] != true {
		t.Fatalf("tfo = %v, want true", proxy["tfo"])
	}

	conn.ProtocolOptions.Extra = map[string]string{"udp": "false"}
	ss, err = node.New("SS", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	proxy = mustBuild(t, ss)
	if _, exists := proxy["udp"]; exists {
		t.Fatalf("udp=false must not enable UDP: %v", proxy)
	}
}

func TestHysteria2FixturePinAcceptedAtParseAndAdapter(t *testing.T) {
	// pinSHA256 is a certificate pin and must be preserved as such.
	const pin = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	n, err := parser.ParseURI("hy2://pass@198.51.100.72:443?sni=example.net&pinSHA256="+pin, parser.DefaultOptions())
	if err != nil {
		t.Fatalf("parser.ParseURI(pinSHA256) error = %v", err)
	}
	if n.Security.CertificateSHA256 != pin {
		t.Fatalf("CertificateSHA256 = %q", n.Security.CertificateSHA256)
	}
	if result := supportNode(n); !result.Supported {
		t.Fatalf("supportNode(pinned hy2) = %+v", result)
	}
	proxy := mustBuild(t, n)
	if proxy["fingerprint"] != pin {
		t.Fatalf("pinned hy2 fingerprint = %v, want the certificate pin", proxy["fingerprint"])
	}

	// Defense in depth: a raw pinSHA256 key in the opaque extra map is not a
	// typed field and is still rejected rather than silently dropped.
	base := hysteria2Node(t, "HY2 Pin", "203.0.113.40")
	conn := base.Connection
	conn.ProtocolOptions.Extra = map[string]string{"pinSHA256": pin, "obfs-password": "obfs-password"}
	raw, err := node.New(base.Name, conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	support := supportNode(raw)
	if support.Supported {
		t.Fatalf("raw pinSHA256 extra must be flagged as unsupported")
	}
	if !strings.Contains(support.Reason, "certificate_sha256") {
		t.Fatalf("raw pinSHA256 rejection is not actionable: %q", support.Reason)
	}
}

func TestHysteria2AdvancedOptionsMap(t *testing.T) {
	uri := "hy2://pass@198.51.100.72:443?sni=example.net&obfs=salamander&obfs-password=obfs" +
		"&alpn=h3%2Ch2&up=100&down=200&obfs-min-packet-size=1&obfs-max-packet-size=2&cwnd=10" +
		"&bbr-profile=standard&udp-mtu=1200&handshake-timeout=5&initial-stream-receive-window=3" +
		"&max-stream-receive-window=4&initial-connection-receive-window=5" +
		"&max-connection-receive-window=6"
	n, err := parser.ParseURI(uri, parser.DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if result := supportNode(n); !result.Supported {
		t.Fatalf("supportNode(hy2 advanced) = %+v", result)
	}
	proxy := mustBuild(t, n)
	if proxy["obfs"] != "salamander" || proxy["obfs-password"] != "obfs" {
		t.Fatalf("obfs not mapped: %v", proxy)
	}
	if proxy["up"] != "100 Mbps" || proxy["down"] != "200 Mbps" {
		t.Fatalf("bandwidth not mapped: %v", proxy)
	}
	for key, want := range map[string]any{
		"obfs-min-packet-size": 1, "obfs-max-packet-size": 2, "cwnd": 10,
		"bbr-profile": "standard", "udp-mtu": 1200, "handshake-timeout": 5,
		"initial-stream-receive-window": 3, "max-stream-receive-window": 4,
		"initial-connection-receive-window": 5, "max-connection-receive-window": 6,
	} {
		if proxy[key] != want {
			t.Fatalf("%s = %v, want %v", key, proxy[key], want)
		}
	}
}

func TestClashCommonFlagsAndSSUDP(t *testing.T) {
	body := []byte(`proxies:
  - name: "SS UDP"
    type: ss
    server: 198.51.100.20
    port: 8388
    cipher: aes-256-gcm
    password: ss-password
    udp: true
    tfo: true
    mptcp: false
    ip-version: ipv4-prefer
  - name: "VLESS UDP"
    type: vless
    server: 198.51.100.21
    port: 443
    uuid: 11111111-2222-3333-4444-777777777777
    network: ws
    tls: true
    servername: example.net
    ws-opts:
      path: /ws
    udp: true
    packet-encoding: xudp
    interface-name: eth0
    routing-mark: 42
`)
	result, err := parser.Parse(body, parser.DefaultOptions())
	if err != nil {
		t.Fatalf("parser.Parse() error = %v", err)
	}
	ss := nodeByName(t, result.Nodes, "SS UDP")
	proxy := mustBuild(t, ss)
	if proxy["udp"] != true || proxy["tfo"] != true || proxy["ip-version"] != "ipv4-prefer" {
		t.Fatalf("SS common flags = %v", proxy)
	}
	if _, exists := proxy["mptcp"]; exists {
		t.Fatalf("mptcp=false must not render: %v", proxy)
	}
	vless := nodeByName(t, result.Nodes, "VLESS UDP")
	support := supportNode(vless)
	if !support.Supported {
		t.Fatalf("supportNode(VLESS common flags) = %+v", support)
	}
	if len(support.Warnings) == 0 {
		t.Fatalf("privileged dialer/interface/routing options should warn")
	}
	proxy = mustBuild(t, vless)
	if proxy["udp"] != true || proxy["packet-encoding"] != "xudp" {
		t.Fatalf("VLESS UDP/packet-encoding = %v", proxy)
	}
	if proxy["interface-name"] != "eth0" || proxy["routing-mark"] != 42 {
		t.Fatalf("privileged options not mapped: %v", proxy)
	}
}

func TestXHTTPReuseAndDownloadSettingsMap(t *testing.T) {
	body := []byte(`proxies:
  - name: "XHTTP Advanced"
    type: vless
    server: 198.51.100.30
    port: 443
    uuid: 11111111-2222-3333-4444-888888888888
    network: xhttp
    tls: true
    servername: example.net
    alpn: [h2]
    xhttp-opts:
      path: /x
      mode: auto
      no-grpc-header: true
      sc-max-each-post-bytes: 1000000
      reuse-settings:
        max-concurrency: "16"
        h-keep-alive-period: 30
      download-settings:
        path: /down
        server: down.example.net
        port: 8443
        tls: true
        alpn: [h2]
`)
	result, err := parser.Parse(body, parser.DefaultOptions())
	if err != nil {
		t.Fatalf("parser.Parse() error = %v", err)
	}
	n := result.Nodes[0]
	if result := supportNode(n); !result.Supported {
		t.Fatalf("supportNode() = %+v", result)
	}
	proxy := mustBuild(t, n)
	options := proxy["xhttp-opts"].(map[string]any)
	if options["no-grpc-header"] != true || options["sc-max-each-post-bytes"] != "1000000" {
		t.Fatalf("xhttp options = %v", options)
	}
	reuse, ok := options["reuse-settings"].(map[string]any)
	if !ok || reuse["max-concurrency"] != "16" || reuse["h-keep-alive-period"] != 30 {
		t.Fatalf("reuse-settings = %v", options["reuse-settings"])
	}
	download, ok := options["download-settings"].(map[string]any)
	if !ok || download["server"] != "down.example.net" || download["port"] != 8443 || download["tls"] != true {
		t.Fatalf("download-settings = %v", options["download-settings"])
	}
}

func TestClashWebSocketEarlyDataAndNameCertVerifyMap(t *testing.T) {
	body := []byte(`proxies:
  - name: "WS Early"
    type: vless
    server: 198.51.100.31
    port: 443
    uuid: 11111111-2222-3333-4444-999999999999
    network: ws
    tls: true
    servername: example.net
    name-cert-verify: pinned.example.net
    ws-opts:
      path: /ws
      headers:
        Host: example.net
      max-early-data: 2048
      early-data-header-name: Sec-WebSocket-Protocol
`)
	result, err := parser.Parse(body, parser.DefaultOptions())
	if err != nil {
		t.Fatalf("parser.Parse() error = %v", err)
	}
	n := result.Nodes[0]
	if result := supportNode(n); !result.Supported {
		t.Fatalf("supportNode() = %+v", result)
	}
	proxy := mustBuild(t, n)
	options, ok := proxy["ws-opts"].(map[string]any)
	if !ok {
		t.Fatalf("ws-opts missing: %v", proxy)
	}
	if options["max-early-data"] != 2048 || options["early-data-header-name"] != "Sec-WebSocket-Protocol" {
		t.Fatalf("ws early data not mapped: %v", options)
	}
	if proxy["name-cert-verify"] != "pinned.example.net" {
		t.Fatalf("name-cert-verify not mapped: %v", proxy)
	}
}

func TestFactoryPassesMaxNodesToAdapter(t *testing.T) {
	binary := writeVersionScript(t, "Mihomo Meta v1.19.34 linux amd64")
	coreImpl, err := (Factory{}).New(context.Background(), core.FactoryConfig{
		BinaryPath: binary,
		MaxNodes:   64,
	})
	if err != nil {
		t.Fatalf("Factory.New() error = %v", err)
	}
	caps, err := coreImpl.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities() error = %v", err)
	}
	if caps.MaxNodes != 64 {
		t.Fatalf("Capabilities.MaxNodes = %d, want 64 from FactoryConfig", caps.MaxNodes)
	}
}

func TestTUICAdvancedOptionsMap(t *testing.T) {
	uri := "tuic://11111111-2222-3333-4444-626262626262:pass@198.51.100.73:443" +
		"?sni=example.net&alpn=h3&disable_sni=true&reduce_rtt=true&request_timeout=5" +
		"&max_udp_relay_packet_size=1200&fast_open=true&max_open_streams=10" +
		"&heartbeat_interval=5&disable_mtu_discovery=true&congestion_control=bbr" +
		"&udp_relay_mode=native&bbr-profile=standard"
	n, err := parser.ParseURI(uri, parser.DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if result := supportNode(n); !result.Supported {
		t.Fatalf("supportNode(TUIC advanced) = %+v", result)
	}
	proxy := mustBuild(t, n)
	for key, want := range map[string]any{
		"disable-sni": true, "reduce-rtt": true, "request-timeout": 5,
		"max-udp-relay-packet-size": 1200, "fast-open": true, "max-open-streams": 10,
		"heartbeat-interval": 5, "disable-mtu-discovery": true,
		"udp-relay-mode": "native", "congestion-controller": "bbr", "bbr-profile": "standard",
	} {
		if proxy[key] != want {
			t.Fatalf("%s = %v, want %v", key, proxy[key], want)
		}
	}
	if _, exists := proxy["network"]; exists {
		t.Fatalf("TUIC proxy must not render network: %v", proxy)
	}
}

func TestRuntimeCapacityIsReportedAndActionable(t *testing.T) {
	binary := writeVersionScript(t, "Mihomo Meta v1.19.34 linux amd64")
	coreImpl, err := New(Config{BinaryPath: binary, RuntimeDir: t.TempDir(), MaxNodes: 2})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	caps, err := coreImpl.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities() error = %v", err)
	}
	if caps.MaxNodes != 2 {
		t.Fatalf("Capabilities.MaxNodes = %d, want 2", caps.MaxNodes)
	}

	nodes := []node.Node{
		baseVLESS(t, "A", "203.0.113.10", "/a"),
		baseVLESS(t, "B", "203.0.113.11", "/b"),
		baseVLESS(t, "C", "203.0.113.12", "/c"),
	}
	err = validateRuntime(core.RuntimeConfig{
		Nodes:    nodes,
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, 2)
	if !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("validateRuntime(over capacity) error = %v, want ErrInvalidConfig", err)
	}
	message := err.Error()
	if !strings.Contains(message, "3 nodes") || !strings.Contains(message, "at most 2") ||
		!strings.Contains(message, "core.max_nodes") {
		t.Fatalf("capacity error is not actionable: %q", message)
	}

	if _, err := New(Config{BinaryPath: binary, RuntimeDir: t.TempDir(), MaxNodes: hardMaxNodes + 1}); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("New(MaxNodes>hard cap) error = %v, want ErrInvalidConfig", err)
	}
	if atCap, err := New(Config{BinaryPath: binary, RuntimeDir: t.TempDir(), MaxNodes: hardMaxNodes}); err != nil {
		t.Fatalf("New(MaxNodes=hard cap) error = %v", err)
	} else if caps, err := atCap.Capabilities(context.Background()); err != nil || caps.MaxNodes != hardMaxNodes {
		t.Fatalf("Capabilities at hard cap = %+v, %v", caps, err)
	}
	if _, err := (Factory{}).New(context.Background(), core.FactoryConfig{
		BinaryPath: binary,
		MaxNodes:   hardMaxNodes + 1,
	}); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("Factory.New(MaxNodes>hard cap) error = %v, want ErrInvalidConfig", err)
	}
}

func validRealityKey(t *testing.T) string {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand.Read() error = %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(key)
}

func withValidRealityKey(t *testing.T, n node.Node) node.Node {
	t.Helper()
	if n.Security.Reality == nil {
		return n
	}
	conn := n.Connection.Clone()
	conn.Security.Reality = &node.RealityOptions{PublicKey: validRealityKey(t), ShortID: "ab12"}
	updated, err := node.New(n.Name, conn)
	if err != nil {
		t.Fatalf("node.New(reality) error = %v", err)
	}
	return updated
}

// TestPinnedMihomoAcceptsParserFixtureConfig validates the exact rendered
// config with the real pinned binary. It is opt-in via MIHOMO_BINARY.
func TestPinnedMihomoAcceptsParserFixtureConfig(t *testing.T) {
	binary := os.Getenv("MIHOMO_BINARY")
	if binary == "" {
		t.Skip("MIHOMO_BINARY is not set; skipping pinned mihomo -t parser fixture check")
	}
	coreImpl, err := New(Config{BinaryPath: binary, RuntimeDir: filepath.Join(t.TempDir(), "core")})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := ensurePrivateDir(coreImpl.cfg.RuntimeDir); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}

	var nodes []node.Node
	for _, fixture := range []string{"clash.yaml", "vless_xhttp_reality.txt", "uri-list.txt"} {
		result := parseFixture(t, fixture)
		for _, n := range result.Nodes {
			if !supportNode(n).Supported {
				continue
			}
			nodes = append(nodes, withValidRealityKey(t, n))
		}
	}
	// Add nodes exercising the remaining contract option families so the real
	// pinned binary validates the actual rendered schema for them.
	extraBody := []byte(`proxies:
  - name: "TUIC Advanced"
    type: tuic
    server: 198.51.100.40
    port: 443
    uuid: 11111111-2222-3333-4444-626262626262
    password: tuic-password
    sni: example.net
    alpn: [h3]
    disable-sni: true
    reduce-rtt: true
    request-timeout: 5
    max-udp-relay-packet-size: 1200
    fast-open: true
    max-open-streams: 10
    heartbeat-interval: 5
    disable-mtu-discovery: true
    congestion-controller: bbr
    udp-relay-mode: native
    bbr-profile: standard
  - name: "WS Early Data"
    type: vless
    server: 198.51.100.41
    port: 443
    uuid: 11111111-2222-3333-4444-313131313131
    network: ws
    tls: true
    servername: example.net
    name-cert-verify: example.net
    udp: true
    tfo: true
    ip-version: ipv4-prefer
    ws-opts:
      path: /ws
      max-early-data: 2048
      early-data-header-name: Sec-WebSocket-Protocol
  - name: "Trojan Fingerprint"
    type: trojan
    server: 198.51.100.43
    port: 443
    password: trojan-password
    sni: example.net
    client-fingerprint: chrome
  - name: "HY2 Advanced"
    type: hysteria2
    server: 198.51.100.42
    port: 8443
    password: hy2-password
    sni: example.net
    obfs: gecko
    obfs-password: obfs
    obfs-min-packet-size: 1
    obfs-max-packet-size: 2
    cwnd: 10
    bbr-profile: standard
    udp-mtu: 1200
    handshake-timeout: 5
    initial-stream-receive-window: 3
    max-stream-receive-window: 4
    initial-connection-receive-window: 5
    max-connection-receive-window: 6
`)
	extraResult, err := parser.Parse(extraBody, parser.DefaultOptions())
	if err != nil {
		t.Fatalf("parser.Parse(extra) error = %v", err)
	}
	for _, n := range extraResult.Nodes {
		if result := supportNode(n); !result.Supported {
			t.Fatalf("extra node %q unsupported: %+v", n.Name, result)
		}
		nodes = append(nodes, n)
	}
	if len(nodes) == 0 {
		t.Fatalf("no supported fixture nodes to validate")
	}

	listeners := make(map[node.ID]probeListener, len(nodes))
	for i, n := range nodes {
		listeners[n.ID] = probeListener{
			Address:  fmt.Sprintf("127.0.0.1:%d", 39000+i),
			Username: "u",
			Password: "p",
		}
	}
	data, err := renderRuntime(core.RuntimeConfig{
		Nodes:    nodes,
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{
		ControllerSocket: filepath.Join(coreImpl.cfg.RuntimeDir, "core.sock"),
		Secret:           "test-secret",
		ProbeListeners:   listeners,
	})
	if err != nil {
		t.Fatalf("renderRuntime() error = %v", err)
	}
	path := filepath.Join(coreImpl.cfg.RuntimeDir, "fixtures.yaml")
	if err := writePrivateFile(path, data); err != nil {
		t.Fatalf("writePrivateFile() error = %v", err)
	}
	if err := coreImpl.validateBinary(context.Background(), path); err != nil {
		t.Fatalf("pinned mihomo -t rejected parser fixture config: %v", err)
	}
}
