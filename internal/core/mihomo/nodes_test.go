package mihomo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"gopkg.in/yaml.v3"
)

func baseVLESS(t *testing.T, name, server, path string) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol: node.ProtocolVLESS,
		Server:   server,
		Port:     443,
		Credential: node.Credential{
			UUID: "11111111-2222-3333-4444-555555555555",
		},
		Transport: node.TransportOptions{
			Type:    node.TransportXHTTP,
			Host:    "cdn.example.net",
			Path:    path,
			Mode:    "auto",
			Headers: []node.Header{{Name: "X-Test", Value: "one"}},
		},
		Security: node.SecurityOptions{
			Mode:        node.SecurityTLS,
			ServerName:  "cdn.example.net",
			ALPN:        []string{"h2"},
			Fingerprint: "chrome",
		},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func hysteria2Node(t *testing.T, name, server string) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol:   node.ProtocolHysteria2,
		Server:     server,
		Port:       443,
		Credential: node.Credential{Password: "hysteria-password"},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security: node.SecurityOptions{
			Mode:       node.SecurityTLS,
			ServerName: server,
			ALPN:       []string{"h3"},
		},
		ProtocolOptions: node.ProtocolOptions{
			Obfuscation: "salamander",
			Extra:       map[string]string{"obfs-password": "obfs-password"},
		},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func shadowsocksNode(t *testing.T, name, server string) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol:   node.ProtocolShadowsocks,
		Server:     server,
		Port:       8388,
		Credential: node.Credential{Method: "aes-256-gcm", Password: "ss-password"},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func TestValidateAndSupportsCommonProtocols(t *testing.T) {
	cases := []struct {
		name string
		node node.Node
	}{
		{"vless xhttp tls", baseVLESS(t, "A", "203.0.113.10", "/xhttp")},
		{"hysteria2", hysteria2Node(t, "B", "203.0.113.11")},
		{"shadowsocks", shadowsocksNode(t, "C", "203.0.113.12")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := supportNode(tc.node)
			if !result.Supported {
				t.Fatalf("supportNode() = %+v, want supported", result)
			}
			if _, err := buildProxy(tc.node); err != nil {
				t.Fatalf("buildProxy() error = %v", err)
			}
		})
	}
}

func TestSupportsRejectsUnsupportedOrDangerousOptions(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*node.Connection)
		re     string
	}{
		{"http transport", func(c *node.Connection) { c.Transport.Type = node.TransportHTTP }, "transport"},
		{"extensions payload", func(c *node.Connection) { c.Extensions = node.Extensions{Format: "raw", Data: []byte("x")} }, "extension"},
		{"unknown extra", func(c *node.Connection) { c.ProtocolOptions.Extra = map[string]string{"gecko": "x"} }, "unsupported option"},
		{"reality without key", func(c *node.Connection) {
			c.Security.Mode = node.SecurityReality
			c.Security.Reality = &node.RealityOptions{ShortID: "abcd"}
		}, "public key"},
		{"h3 with reality", func(c *node.Connection) {
			c.Security.Mode = node.SecurityReality
			c.Security.ALPN = []string{"h3"}
			c.Security.Reality = &node.RealityOptions{PublicKey: "key"}
		}, "h3"},
		{"header injection", func(c *node.Connection) {
			c.Transport.Headers = []node.Header{{Name: "X-Test", Value: "a\nb"}}
		}, "header"},
		{"tls fields with security none", func(c *node.Connection) {
			c.Security.Mode = node.SecurityNone
			c.Security.ServerName = "sni.example"
		}, "security mode none"},
		{"unknown xhttp mode", func(c *node.Connection) { c.Transport.Mode = "magic" }, "mode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := baseVLESS(t, "A", "203.0.113.10", "/xhttp").Connection
			tt.mutate(&conn)
			n, err := node.New("A", conn)
			if err != nil {
				t.Fatalf("node.New() error = %v", err)
			}
			result := supportNode(n)
			if result.Supported {
				t.Fatalf("supportNode() = supported, want rejection")
			}
			if !strings.Contains(strings.ToLower(result.Reason), tt.re) {
				t.Fatalf("Reason = %q, want substring %q", result.Reason, tt.re)
			}
		})
	}
}

func TestSupportsSurfacesInsecureWarning(t *testing.T) {
	conn := baseVLESS(t, "A", "203.0.113.10", "/xhttp").Connection
	conn.Security.AllowInsecure = true
	n, err := node.New("A", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	result := supportNode(n)
	if !result.Supported {
		t.Fatalf("supportNode() = %+v", result)
	}
	if len(result.Warnings) == 0 || !strings.Contains(strings.Join(result.Warnings, " "), "verification") {
		t.Fatalf("Warnings = %v", result.Warnings)
	}
}

func TestValidateRuntimeRejectsUnsafeListenerAndDuplicates(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/xhttp")
	base := core.RuntimeConfig{
		Nodes:    []node.Node{a},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}
	if err := validateRuntime(base, 10); err != nil {
		t.Fatalf("validateRuntime(valid) error = %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*core.RuntimeConfig)
	}{
		{"non-loopback", func(c *core.RuntimeConfig) { c.Listener.Socks5Address = "0.0.0.0:1080" }},
		{"hostname", func(c *core.RuntimeConfig) { c.Listener.Socks5Address = "localhost:1080" }},
		{"missing port", func(c *core.RuntimeConfig) { c.Listener.Socks5Address = "127.0.0.1" }},
		{"zero port", func(c *core.RuntimeConfig) { c.Listener.Socks5Address = "127.0.0.1:0" }},
		{"udp unsupported", func(c *core.RuntimeConfig) { c.Listener.AllowUDP = true }},
		{"duplicate id", func(c *core.RuntimeConfig) { c.Nodes = append(c.Nodes, c.Nodes[0]) }},
		{"too many", func(c *core.RuntimeConfig) { c.Nodes = append(c.Nodes, baseVLESS(t, "B", "203.0.113.11", "/x")) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base.Clone()
			tt.mutate(&cfg)
			if err := validateRuntime(cfg, 1); err == nil {
				t.Fatalf("validateRuntime() error = nil")
			}
		})
	}
}

func TestRenderRuntimeFailClosedAndStable(t *testing.T) {
	a := baseVLESS(t, "Same display name", "203.0.113.10", "/a")
	b := baseVLESS(t, "Same display name", "203.0.113.11", "/b")
	socket := "/run/user/1000/kurcl/core/core.sock"
	data, err := renderRuntime(core.RuntimeConfig{
		Generation: 7,
		Nodes:      []node.Node{a, b},
		Listener:   core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{
		ControllerSocket: socket,
		Secret:           "controller-secret",
		ProbeListeners: map[node.ID]probeListener{
			a.ID: {Address: "127.0.0.1:39001", Username: "u1", Password: "p1"},
			b.ID: {Address: "127.0.0.1:39002", Username: "u2", Password: "p2"},
		},
	})
	if err != nil {
		t.Fatalf("renderRuntime() error = %v", err)
	}

	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	if got := doc["external-controller"]; got != "" {
		t.Fatalf("external-controller = %v, want empty", got)
	}
	if got := doc["external-controller-tls"]; got != "" {
		t.Fatalf("external-controller-tls = %v, want empty", got)
	}
	if got := doc["external-controller-pipe"]; got != "" {
		t.Fatalf("external-controller-pipe = %v, want empty", got)
	}
	if got := doc["external-controller-unix"]; got != socket {
		t.Fatalf("external-controller-unix = %v", got)
	}
	if got := doc["bind-address"]; got != "127.0.0.1" {
		t.Fatalf("bind-address = %v", got)
	}
	if got := doc["allow-lan"]; got != false {
		t.Fatalf("allow-lan = %v", got)
	}
	if got := doc["mode"]; got != "rule" {
		t.Fatalf("mode = %v", got)
	}
	if got := doc["unified-delay"]; got != false {
		t.Fatalf("unified-delay = %v", got)
	}
	// One mixed listener serves SOCKS5 and HTTP proxy; a second SOCKS-only
	// listener would duplicate the port and is explicitly disabled.
	if got := doc["mixed-port"]; got != 1080 {
		t.Fatalf("mixed-port = %v", got)
	}
	if got := doc["socks-port"]; got != 0 {
		t.Fatalf("socks-port = %v, want 0 (mixed port owns the listener)", got)
	}
	if got := doc["port"]; got != 0 {
		t.Fatalf("port = %v", got)
	}

	groups, ok := doc["proxy-groups"].([]any)
	if !ok || len(groups) != 1 {
		t.Fatalf("proxy-groups = %v", doc["proxy-groups"])
	}
	group := groups[0].(map[string]any)
	if group["name"] != SelectGroup || group["type"] != "select" || group["default-selected"] != RejectProxy {
		t.Fatalf("group = %v", group)
	}
	members := group["proxies"].([]any)
	if len(members) != 3 || members[0] != RejectProxy {
		t.Fatalf("group members = %v", members)
	}
	for _, member := range members {
		if member == "DIRECT" {
			t.Fatalf("production group contains DIRECT")
		}
	}

	proxies := doc["proxies"].([]any)
	if len(proxies) != 2 {
		t.Fatalf("proxies = %v", proxies)
	}
	names := map[string]bool{}
	for _, raw := range proxies {
		proxy := raw.(map[string]any)
		names[proxy["name"].(string)] = true
	}
	if !names[proxyName(a.ID)] || !names[proxyName(b.ID)] {
		t.Fatalf("stable proxy names missing: %v", names)
	}
	if proxyName(a.ID) == proxyName(b.ID) {
		t.Fatalf("different nodes share a proxy name")
	}
	if strings.Contains(string(data), "Same display name") {
		t.Fatalf("rendered config contains display name")
	}

	rules := doc["rules"].([]any)
	if len(rules) != 1 || rules[0] != "MATCH,"+SelectGroup {
		t.Fatalf("rules = %v", rules)
	}

	listeners := doc["listeners"].([]any)
	if len(listeners) != 2 {
		t.Fatalf("listeners = %v", listeners)
	}
	for _, raw := range listeners {
		listener := raw.(map[string]any)
		if listener["listen"] != "127.0.0.1" || listener["type"] != "socks" || listener["udp"] != false {
			t.Fatalf("listener = %v", listener)
		}
		users := listener["users"].([]any)
		if len(users) != 1 {
			t.Fatalf("listener users = %v", users)
		}
	}
}

func TestShadowsocksRendersTypeSS(t *testing.T) {
	ss := shadowsocksNode(t, "SS", "203.0.113.12")
	proxy, err := buildProxy(ss)
	if err != nil {
		t.Fatalf("buildProxy() error = %v", err)
	}
	if proxy["type"] != "ss" {
		t.Fatalf("proxy type = %v, want ss", proxy["type"])
	}
	data, err := renderRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{ss},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{
		ControllerSocket: "/tmp/core.sock",
		Secret:           "s",
		ProbeListeners: map[node.ID]probeListener{
			ss.ID: {Address: "127.0.0.1:39001", Username: "u", Password: "p"},
		},
	})
	if err != nil {
		t.Fatalf("renderRuntime() error = %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	proxyDoc := doc["proxies"].([]any)[0].(map[string]any)
	if proxyDoc["type"] != "ss" {
		t.Fatalf("rendered proxy type = %v, want ss", proxyDoc["type"])
	}
}

func TestRenderRejectsProbeProductionPortCollision(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	_, err := renderRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{a},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:39001"},
	}, renderOptions{
		ControllerSocket: "/tmp/core.sock",
		Secret:           "s",
		ProbeListeners: map[node.ID]probeListener{
			a.ID: {Address: "127.0.0.1:39001", Username: "u", Password: "p"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "production SOCKS port") {
		t.Fatalf("renderRuntime() error = %v, want production port collision", err)
	}
}

func TestStrictApplicabilityAndBounds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*node.Connection)
		re     string
	}{
		{"vless password", func(c *node.Connection) { c.Credential.Password = "unexpected" }, "only uses a UUID"},
		{"vless method", func(c *node.Connection) { c.Credential.Method = "aes-128-gcm" }, "only uses a UUID"},
		{"vless username", func(c *node.Connection) { c.Credential.Username = "user" }, "username is not mapped"},
		{"vless bandwidth", func(c *node.Connection) { c.ProtocolOptions.UpMbps = 10 }, "bandwidth"},
		{"ss udp invalid", func(c *node.Connection) {
			c.Protocol = node.ProtocolShadowsocks
			c.Credential = node.Credential{Method: "aes-256-gcm", Password: "pw"}
			c.Transport = node.TransportOptions{Type: node.TransportTCP}
			c.Security = node.SecurityOptions{Mode: node.SecurityNone}
			c.ProtocolOptions.Extra = map[string]string{"udp": "yes"}
		}, "udp must be exactly"},
		{"hysteria2 pin", func(c *node.Connection) {
			c.Protocol = node.ProtocolHysteria2
			c.Credential = node.Credential{Password: "pw"}
			c.Transport = node.TransportOptions{Type: node.TransportTCP}
			c.Security = node.SecurityOptions{Mode: node.SecurityTLS}
			c.ProtocolOptions.Extra = map[string]string{"pinSHA256": "deadbeef"}
		}, "pinSHA256"},
		{"hysteria2 udp false", func(c *node.Connection) {
			c.Protocol = node.ProtocolHysteria2
			c.Credential = node.Credential{Password: "pw"}
			c.Transport = node.TransportOptions{Type: node.TransportTCP}
			c.Security = node.SecurityOptions{Mode: node.SecurityTLS}
			c.ProtocolOptions.Extra = map[string]string{"udp": "false"}
		}, "always uses UDP"},
		{"dialer-proxy provider ref", func(c *node.Connection) {
			c.ProtocolOptions.Extra = map[string]string{"dialer-proxy": "provider-node"}
		}, "dialer-proxy references a provider proxy"},
		{"spx reality", func(c *node.Connection) {
			c.Security.Mode = node.SecurityReality
			c.Security.Reality = &node.RealityOptions{PublicKey: "public-key"}
			c.ProtocolOptions.Extra = map[string]string{"spx": "/"}
		}, "spx (REALITY spider-x) is not supported"},
		{"packetEncoding bogus", func(c *node.Connection) {
			c.ProtocolOptions.Extra = map[string]string{"packetEncoding": "bogus"}
		}, "unsupported packetEncoding"},
		{"bbr-profile bogus", func(c *node.Connection) {
			c.Protocol = node.ProtocolHysteria2
			c.Credential = node.Credential{Password: "pw"}
			c.Transport = node.TransportOptions{Type: node.TransportTCP}
			c.Security = node.SecurityOptions{Mode: node.SecurityTLS}
			c.ProtocolOptions.Extra = map[string]string{"bbr-profile": "bbr"}
		}, "unsupported bbr-profile"},
		{"xhttp download control", func(c *node.Connection) {
			c.ProtocolOptions.Extra = map[string]string{
				"xhttp.download-settings": `{"headers":{"X-Test":"a\nb"}}`,
			}
		}, "control character"},
		{"xhttp download trailing json", func(c *node.Connection) {
			c.ProtocolOptions.Extra = map[string]string{
				"xhttp.download-settings": `{"port":443}{"port":8443}`,
			}
		}, "single JSON object"},
		{"interface-name empty", func(c *node.Connection) {
			c.ProtocolOptions.Extra = map[string]string{"interface-name": " "}
		}, "interface-name must not be empty"},
		{"routing-mark invalid", func(c *node.Connection) {
			c.ProtocolOptions.Extra = map[string]string{"routing-mark": "-1"}
		}, "routing-mark must be a non-negative integer"},
		{"xhttp option on tcp", func(c *node.Connection) {
			c.Transport = node.TransportOptions{Type: node.TransportTCP}
			c.ProtocolOptions.Extra = map[string]string{"xhttp.x-padding-bytes": "100"}
		}, "only applicable to VLESS XHTTP"},
		{"header other control", func(c *node.Connection) {
			c.Transport.Headers = []node.Header{{Name: "X-Test", Value: "a\tb"}}
		}, "control character"},
		{"path control", func(c *node.Connection) { c.Transport.Path = "/ok\r" }, "control character"},
		{"path relative", func(c *node.Connection) { c.Transport.Path = "relative" }, "must start with /"},
		{"host space", func(c *node.Connection) { c.Transport.Host = "bad host" }, "valid host"},
		{"server control", func(c *node.Connection) { c.Server = "bad\x01host" }, "control character"},
		{"too many headers", func(c *node.Connection) {
			headers := make([]node.Header, maxHeaderCount+1)
			for i := range headers {
				headers[i] = node.Header{Name: fmt.Sprintf("X-%d", i), Value: "v"}
			}
			c.Transport.Headers = headers
		}, "too many transport headers"},
		{"path too long", func(c *node.Connection) { c.Transport.Path = "/" + strings.Repeat("x", maxPathLength) }, "exceeds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := baseVLESS(t, "A", "203.0.113.10", "/xhttp").Connection
			tt.mutate(&conn)
			n, err := node.New("A", conn)
			if err != nil {
				t.Fatalf("node.New() error = %v", err)
			}
			result := supportNode(n)
			if result.Supported {
				t.Fatalf("supportNode() = supported, want rejection")
			}
			if !strings.Contains(strings.ToLower(result.Reason), strings.ToLower(tt.re)) {
				t.Fatalf("Reason = %q, want substring %q", result.Reason, tt.re)
			}
		})
	}
}

func TestShadowsocksUDPFalseIsAccepted(t *testing.T) {
	ss := shadowsocksNode(t, "SS", "203.0.113.12")
	conn := ss.Connection
	conn.ProtocolOptions.Extra = map[string]string{"udp": "false"}
	ss, err := node.New("SS", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	if result := supportNode(ss); !result.Supported {
		t.Fatalf("supportNode(udp=false) = %+v", result)
	}
}

func TestRenderRuntimeRejectsMissingProbeListener(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	_, err := renderRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{a},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{ControllerSocket: "/tmp/core.sock", Secret: "s"})
	if err == nil {
		t.Fatalf("renderRuntime() error = nil, want missing probe listener error")
	}
}

func TestRenderRuntimeEmptyNodesIsFailClosed(t *testing.T) {
	data, err := renderRuntime(core.RuntimeConfig{
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{ControllerSocket: "/tmp/core.sock", Secret: "s"})
	if err != nil {
		t.Fatalf("renderRuntime(empty) error = %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	groups := doc["proxy-groups"].([]any)
	group := groups[0].(map[string]any)
	if group["default-selected"] != RejectProxy {
		t.Fatalf("default-selected = %v", group["default-selected"])
	}
	members := group["proxies"].([]any)
	if len(members) != 1 || members[0] != RejectProxy {
		t.Fatalf("members = %v, want only REJECT", members)
	}
	if listeners, ok := doc["listeners"]; ok {
		if list, ok := listeners.([]any); !ok || len(list) != 0 {
			t.Fatalf("empty node set rendered listeners: %v", listeners)
		}
	}
	if err := validateRuntime(core.RuntimeConfig{
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, 10); err != nil {
		t.Fatalf("validateRuntime(empty) error = %v", err)
	}
}

func TestSupportsRejectsUnmappedOptions(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*node.Connection)
		re     string
	}{
		{"packet-encoding", func(c *node.Connection) {
			c.ProtocolOptions.Extra = map[string]string{"packet-encoding": "xudp"}
		}, "unsupported option"},
		{"h3 on ws", func(c *node.Connection) {
			c.Transport = node.TransportOptions{Type: node.TransportWebSocket, Path: "/ws"}
			c.Security.ALPN = []string{"h3"}
		}, "h3"},
		{"hysteria2 flow", func(c *node.Connection) {
			c.Protocol = node.ProtocolHysteria2
			c.Transport = node.TransportOptions{Type: node.TransportTCP}
			c.Credential = node.Credential{Password: "pw"}
			c.Security.Fingerprint = ""
			c.ProtocolOptions = node.ProtocolOptions{Flow: "xtls-rprx-vision"}
		}, "flow"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := baseVLESS(t, "A", "203.0.113.10", "/xhttp").Connection
			tt.mutate(&conn)
			n, err := node.New("A", conn)
			if err != nil {
				t.Fatalf("node.New() error = %v", err)
			}
			result := supportNode(n)
			if result.Supported {
				t.Fatalf("supportNode() = supported, want rejection")
			}
			if !strings.Contains(strings.ToLower(result.Reason), tt.re) {
				t.Fatalf("Reason = %q, want substring %q", result.Reason, tt.re)
			}
		})
	}
}

func TestWritePrivateFileAndDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "deep", "core")
	if err := ensurePrivateDir(root); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o700 {
		t.Fatalf("dir mode = %o, want 0700", mode)
	}
	path := filepath.Join(root, "runtime.yaml")
	if err := writePrivateFile(path, []byte("hello")); err != nil {
		t.Fatalf("writePrivateFile() error = %v", err)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %o, want 0600", mode)
	}
	if err := ensurePrivateDir(""); err == nil {
		t.Fatalf("ensurePrivateDir(empty) error = nil")
	}
}

func TestFactoryIDAndConfigValidation(t *testing.T) {
	if (Factory{}).ID() != BackendID {
		t.Fatalf("Factory.ID() = %q", (Factory{}).ID())
	}
	if _, err := New(Config{}); err == nil {
		t.Fatalf("New(empty) error = nil")
	}
	if _, err := New(Config{BinaryPath: "mihomo", RuntimeDir: "relative"}); err == nil {
		t.Fatalf("New(relative runtime dir) error = nil")
	}
	if _, err := New(Config{BinaryPath: "mihomo", RuntimeDir: t.TempDir()}); err != nil {
		t.Fatalf("New(valid) error = %v", err)
	}
}

func TestValidateWrapsUnsupportedError(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	conn := a.Connection
	conn.Extensions = node.Extensions{Format: "raw", Data: []byte("x")}
	n, err := node.New("A", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	err = validateRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{n},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, 10)
	if err == nil || !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("validateRuntime() error = %v, want ErrInvalidConfig", err)
	}
}
