package mihomo

import (
	"strings"
	"testing"

	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/subscription/parser"
)

// TestExtendedRenderFields locks the exact backend field names and types per
// protocol. `mihomo -t` ignores unknown or missing fields, so a silent drop
// would pass that check; these assertions are what actually catch it.
func TestExtendedRenderFields(t *testing.T) {
	byName := map[string]node.Node{}
	for _, n := range extendedTestNodes(t) {
		byName[n.Name] = n
	}
	render := func(name string) map[string]any {
		t.Helper()
		n, ok := byName[name]
		if !ok {
			t.Fatalf("missing fixture node %q", name)
		}
		proxy, err := buildProxy(n)
		if err != nil {
			t.Fatalf("buildProxy(%s) error = %v", name, err)
		}
		return proxy
	}

	t.Run("anytls", func(t *testing.T) {
		p := render("anytls")
		if p["password"] != "pass" || p["tls"] != true || p["sni"] != "example.com" {
			t.Fatalf("anytls proxy = %+v", p)
		}
	})
	t.Run("mieru tcp", func(t *testing.T) {
		p := render("mieru")
		if p["transport"] != "TCP" || p["username"] != "user" || p["password"] != "pass" {
			t.Fatalf("mieru proxy = %+v", p)
		}
	})
	t.Run("sudoku", func(t *testing.T) {
		p := render("sudoku")
		if p["key"] == "" || p["aead-method"] != "chacha20-poly1305" {
			t.Fatalf("sudoku proxy = %+v", p)
		}
		if p["padding-min"] != 2 || p["padding-max"] != 7 {
			t.Fatalf("sudoku padding types = %#v %#v", p["padding-min"], p["padding-max"])
		}
		httpmask, ok := p["httpmask"].(map[string]any)
		if !ok || httpmask["mode"] != "legacy" || httpmask["tls"] != true {
			t.Fatalf("sudoku httpmask = %+v", p["httpmask"])
		}
	})
	t.Run("snell", func(t *testing.T) {
		p := render("snell")
		if p["psk"] != "pskvalue" || p["version"] != 3 {
			t.Fatalf("snell proxy = %+v", p)
		}
		obfs, ok := p["obfs-opts"].(map[string]any)
		if !ok || obfs["mode"] != "http" || obfs["host"] != "example.com" {
			t.Fatalf("snell obfs-opts = %+v", p["obfs-opts"])
		}
	})
	t.Run("ssr", func(t *testing.T) {
		p := render("ssr")
		if p["cipher"] != "aes-256-cfb" || p["obfs"] != "plain" || p["protocol"] != "origin" {
			t.Fatalf("ssr proxy = %+v", p)
		}
	})
	t.Run("hysteria", func(t *testing.T) {
		p := render("hysteria")
		if p["auth-str"] != "auth" || p["up"] != "50 Mbps" || p["down"] != "100 Mbps" {
			t.Fatalf("hysteria proxy = %+v", p)
		}
	})
	t.Run("shadowquic", func(t *testing.T) {
		p := render("shadowquic")
		if p["username"] != "user" || p["password"] != "pass" || p["tls"] != true {
			t.Fatalf("shadowquic proxy = %+v", p)
		}
	})
	t.Run("wireguard", func(t *testing.T) {
		p := render("wireguard")
		if p["private-key"] == "" || p["public-key"] == "" || p["ip"] != "172.16.0.2" {
			t.Fatalf("wireguard proxy = %+v", p)
		}
		if p["mtu"] != 1408 {
			t.Fatalf("wireguard mtu = %#v", p["mtu"])
		}
		allowed, ok := p["allowed-ips"].([]string)
		if !ok || len(allowed) != 1 {
			t.Fatalf("wireguard allowed-ips = %#v", p["allowed-ips"])
		}
	})
	t.Run("amneziawg", func(t *testing.T) {
		p := render("amneziawg")
		amnezia, ok := p["amnezia-wg-option"].(map[string]any)
		if !ok {
			t.Fatalf("amnezia-wg-option missing: %+v", p)
		}
		if amnezia["jc"] != 5 || amnezia["jmin"] != 500 || amnezia["jmax"] != 501 ||
			amnezia["s1"] != 30 || amnezia["s2"] != 40 {
			t.Fatalf("amnezia numeric options = %+v", amnezia)
		}
		if amnezia["h1"] != "123456" || amnezia["h4"] != "32345" {
			t.Fatalf("amnezia header options = %+v", amnezia)
		}
	})
	t.Run("masque keeps TLS options", func(t *testing.T) {
		p := render("masque")
		if p["private-key"] == "" || p["public-key"] == "" || p["ip"] != "172.16.0.2/32" {
			t.Fatalf("masque proxy = %+v", p)
		}
		if p["sni"] != "example.com" {
			t.Fatalf("masque sni dropped: %+v", p)
		}
	})
	t.Run("openvpn", func(t *testing.T) {
		p := render("openvpn")
		if p["mode"] != "udp" || p["ca"] == "" || p["username"] != "ovpn-user" || p["password"] != "ovpn-pass" {
			t.Fatalf("openvpn proxy = %+v", p)
		}
	})
}

// TestExtendedCertificatePinRendered proves an accepted pin is emitted rather
// than silently ignored.
func TestExtendedCertificatePinRendered(t *testing.T) {
	const pin = "cdc7cc3a1b7a4c1d9e2f3a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f"
	for _, name := range []string{"anytls", "shadowquic", "masque", "hysteria"} {
		var target node.Node
		for _, n := range extendedTestNodes(t) {
			if n.Name == name {
				target = n
			}
		}
		target.Security.CertificateSHA256 = pin
		target.ID = ""
		fresh, err := node.New(target.Name, target.Connection)
		if err != nil {
			t.Fatalf("%s: node.New error = %v", name, err)
		}
		proxy, err := buildProxy(fresh)
		if err != nil {
			t.Fatalf("%s: buildProxy error = %v", name, err)
		}
		if proxy["fingerprint"] != pin {
			t.Fatalf("%s: certificate pin dropped: %+v", name, proxy)
		}
	}
}

// TestExtendedMieruUDPTransport covers the parse->render path for Mieru UDP.
func TestExtendedMieruUDPTransport(t *testing.T) {
	n, err := node.New("mieru-udp", node.Connection{
		Protocol:   node.ProtocolMieru,
		Server:     "198.51.100.11",
		Port:       443,
		Credential: node.Credential{Username: "user", Password: "pass"},
		Transport:  node.TransportOptions{Type: node.TransportQUIC},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	if outcome := supportNode(n); !outcome.Supported {
		t.Fatalf("mieru UDP unsupported: %+v", outcome)
	}
	proxy, err := buildProxy(n)
	if err != nil {
		t.Fatalf("buildProxy error = %v", err)
	}
	if proxy["transport"] != "UDP" {
		t.Fatalf("mieru UDP transport = %#v", proxy["transport"])
	}
}

// TestExtendedCommonClashKeysAccepted proves standard provider keys such as
// udp/tfo are preserved for extended protocols instead of rejecting the node,
// and that an unknown key is still refused.
func TestExtendedCommonClashKeysAccepted(t *testing.T) {
	base := func(extra map[string]string) node.Connection {
		return node.Connection{
			Protocol: node.ProtocolWireGuard, Server: "198.51.100.17", Port: 51820,
			Transport: node.TransportOptions{Type: node.TransportTCP},
			Security:  node.SecurityOptions{Mode: node.SecurityNone},
			WireGuard: &node.WireGuardOptions{
				PrivateKey: "eCtXsJZ27+4PbhDkHnB923tkUn2Gj59wZw5wFA75MnU=",
				PublicKey:  "Cr8hWlKvtDt7nrvf+f0brNQQzabAqrjfBvas9pmowjo=",
				LocalIP:    "172.16.0.2",
			},
			ProtocolOptions: node.ProtocolOptions{Extra: extra},
		}
	}

	good, err := node.New("wg-common", base(map[string]string{
		"udp": "true", "tfo": "true", "mptcp": "true",
		"ip-version": "ipv4", "interface-name": "lo", "routing-mark": "5",
	}))
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	if outcome := supportNode(good); !outcome.Supported {
		t.Fatalf("common Clash keys rejected: %+v", outcome)
	}
	proxy, err := buildProxy(good)
	if err != nil {
		t.Fatalf("buildProxy error = %v", err)
	}
	if proxy["udp"] != true || proxy["tfo"] != true || proxy["mptcp"] != true {
		t.Fatalf("common bool keys dropped: %+v", proxy)
	}
	if proxy["ip-version"] != "ipv4" || proxy["interface-name"] != "lo" {
		t.Fatalf("common string keys dropped: %+v", proxy)
	}
	if proxy["routing-mark"] != 5 {
		t.Fatalf("routing-mark = %#v, want int 5", proxy["routing-mark"])
	}

	bad, err := node.New("wg-bad", base(map[string]string{"dialer-proxy": "other"}))
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	if outcome := supportNode(bad); outcome.Supported {
		t.Fatal("dialer-proxy must stay rejected for extended protocols")
	}
}

// TestExtendedRejectsNegativeNumbers keeps silent omission impossible.
func TestExtendedRejectsNegativeNumbers(t *testing.T) {
	base := func() node.Connection {
		return node.Connection{
			Protocol: node.ProtocolWireGuard, Server: "198.51.100.17", Port: 51820,
			Transport: node.TransportOptions{Type: node.TransportTCP},
			Security:  node.SecurityOptions{Mode: node.SecurityNone},
			WireGuard: &node.WireGuardOptions{
				PrivateKey: "eCtXsJZ27+4PbhDkHnB923tkUn2Gj59wZw5wFA75MnU=",
				PublicKey:  "Cr8hWlKvtDt7nrvf+f0brNQQzabAqrjfBvas9pmowjo=",
				LocalIP:    "172.16.0.2",
			},
		}
	}
	cases := []struct {
		name   string
		mutate func(*node.Connection)
	}{
		{"mtu", func(c *node.Connection) { c.WireGuard.MTU = -1 }},
		{"keepalive", func(c *node.Connection) { c.WireGuard.PersistentKeepalive = -1 }},
		{"amnezia", func(c *node.Connection) { c.WireGuard.Amnezia = &node.AmneziaOptions{JC: -1} }},
	}
	for _, tc := range cases {
		c := base()
		tc.mutate(&c)
		n, err := node.New("wg", c)
		if err != nil {
			t.Fatalf("%s: node.New error = %v", tc.name, err)
		}
		if outcome := supportNode(n); outcome.Supported {
			t.Fatalf("%s: negative value was silently accepted", tc.name)
		}
	}
}

// TestExtendedRejectsIgnoredCredentialSlots covers credential applicability.
func TestExtendedRejectsIgnoredCredentialSlots(t *testing.T) {
	wg := func() node.Connection {
		return node.Connection{
			Protocol: node.ProtocolWireGuard, Server: "198.51.100.17", Port: 51820,
			Transport: node.TransportOptions{Type: node.TransportTCP},
			Security:  node.SecurityOptions{Mode: node.SecurityNone},
			WireGuard: &node.WireGuardOptions{
				PrivateKey: "eCtXsJZ27+4PbhDkHnB923tkUn2Gj59wZw5wFA75MnU=",
				PublicKey:  "Cr8hWlKvtDt7nrvf+f0brNQQzabAqrjfBvas9pmowjo=",
				LocalIP:    "172.16.0.2",
			},
		}
	}
	c := wg()
	c.Credential.Password = "ignored"
	n, err := node.New("wg", c)
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	if outcome := supportNode(n); outcome.Supported {
		t.Fatalf("wireguard accepted a password that the renderer ignores")
	}
}

// TestRedactorCoversExtendedSecrets proves core log text cannot leak the new
// typed secrets.
func TestRedactorCoversExtendedSecrets(t *testing.T) {
	wgSecret := "eCtXsJZ27+4PbhDkHnB923tkUn2Gj59wZw5wFA75MnU="
	ovpnSecret := "ovpn-super-secret-ca"
	wg, err := node.New("wg", node.Connection{
		Protocol: node.ProtocolWireGuard, Server: "198.51.100.17", Port: 51820,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
		WireGuard: &node.WireGuardOptions{
			PrivateKey: wgSecret, PublicKey: "pub", LocalIP: "172.16.0.2",
		},
	})
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	ovpn, err := node.New("ovpn", node.Connection{
		Protocol: node.ProtocolOpenVPN, Server: "198.51.100.20", Port: 1194,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
		OpenVPN:   &node.OpenVPNOptions{CA: ovpnSecret, Username: "u", Password: "p"},
	})
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	redact := newRedactor([]node.Node{wg, ovpn})
	for _, secret := range []string{wgSecret, ovpnSecret} {
		out := redact("core said " + secret + " here")
		if strings.Contains(out, secret) {
			t.Fatalf("redactor leaked %q: %q", secret, out)
		}
	}
}

// TestExtendedRejectsUnparseableKeys proves a malformed key is rejected per
// node. Otherwise the pinned binary would reject the entire runtime config and
// every node would fail closed.
func TestExtendedRejectsUnparseableKeys(t *testing.T) {
	wg := func(key string) node.Connection {
		return node.Connection{
			Protocol: node.ProtocolWireGuard, Server: "198.51.100.17", Port: 51820,
			Transport: node.TransportOptions{Type: node.TransportTCP},
			Security:  node.SecurityOptions{Mode: node.SecurityNone},
			WireGuard: &node.WireGuardOptions{
				PrivateKey: key, PublicKey: key, LocalIP: "172.16.0.2",
			},
		}
	}
	for _, tc := range []struct {
		name string
		key  string
	}{
		{"not base64", "PRIVKEYTESTVALUE"},
		{"wrong length", "c2hvcnQ="},
	} {
		n, err := node.New("wg", wg(tc.key))
		if err != nil {
			t.Fatalf("%s: node.New error = %v", tc.name, err)
		}
		if outcome := supportNode(n); outcome.Supported {
			t.Fatalf("%s: unparseable wireguard key accepted", tc.name)
		}
	}

	masque, err := node.New("masque", node.Connection{
		Protocol: node.ProtocolMASQUE, Server: "198.51.100.19", Port: 443,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.com"},
		MASQUE:    &node.MASQUEOptions{PrivateKey: "bm90LWEta2V5", PublicKey: "bm90LWEta2V5", LocalIP: "172.16.0.2/32"},
	})
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	if outcome := supportNode(masque); outcome.Supported {
		t.Fatal("unparseable masque key accepted")
	}
}

// TestSnellUDPVersionGuard covers B1: the guard must parse the flag the same way
// the renderer does ("1" counts as true) and must default to v1 when the version
// is absent. The pinned backend rejects UDP for v1 AND v2.
func TestSnellUDPVersionGuard(t *testing.T) {
	mk := func(extra map[string]string) node.Node {
		n, err := node.New("snell", node.Connection{
			Protocol: node.ProtocolSnell, Server: "198.51.100.13", Port: 443,
			Credential:      node.Credential{Password: "psk"},
			Transport:       node.TransportOptions{Type: node.TransportTCP},
			Security:        node.SecurityOptions{Mode: node.SecurityNone},
			ProtocolOptions: node.ProtocolOptions{Extra: extra},
		})
		if err != nil {
			t.Fatalf("node.New error = %v", err)
		}
		return n
	}
	for _, tc := range []struct {
		name  string
		extra map[string]string
		ok    bool
	}{
		{"v1 numeric udp", map[string]string{"version": "1", "udp": "1"}, false},
		{"v1 quoted udp", map[string]string{"version": "1", "udp": "true"}, false},
		{"v2 udp", map[string]string{"version": "2", "udp": "true"}, false},
		{"missing version udp", map[string]string{"udp": "true"}, false},
		{"v3 udp", map[string]string{"version": "3", "udp": "true"}, true},
		{"v2 no udp", map[string]string{"version": "2"}, true},
		{"v1 no udp", map[string]string{"version": "1"}, true},
	} {
		outcome := supportNode(mk(tc.extra))
		if outcome.Supported != tc.ok {
			t.Fatalf("%s: supported=%t want %t (%+v)", tc.name, outcome.Supported, tc.ok, outcome)
		}
	}
}

// TestExtendedClientFingerprintRendered covers B2: the Clash parser must accept
// client-fingerprint for every type the adapter renders it for.
func TestExtendedClientFingerprintRendered(t *testing.T) {
	for _, name := range []string{"anytls", "hysteria", "shadowquic", "masque"} {
		var target node.Node
		for _, n := range extendedTestNodes(t) {
			if n.Name == name {
				target = n
			}
		}
		target.Security.Fingerprint = "chrome"
		target.ID = ""
		fresh, err := node.New(target.Name, target.Connection)
		if err != nil {
			t.Fatalf("%s: node.New error = %v", name, err)
		}
		if outcome := supportNode(fresh); !outcome.Supported {
			t.Fatalf("%s: client-fingerprint unsupported: %+v", name, outcome)
		}
		proxy, err := buildProxy(fresh)
		if err != nil {
			t.Fatalf("%s: buildProxy error = %v", name, err)
		}
		if proxy["client-fingerprint"] != "chrome" {
			t.Fatalf("%s: client-fingerprint dropped: %+v", name, proxy)
		}
	}
}

// TestExtendedClashParserToRender covers the parser->render path for the keys
// that only the Clash parser produces, so an allowlist entry cannot drift from
// the renderer again.
func TestExtendedClashParserToRender(t *testing.T) {
	body := `
proxies:
  - name: snell-udp
    type: snell
    server: 198.51.100.13
    port: 443
    psk: pskvalue
    version: 3
    udp: 1
  - name: hysteria-fp
    type: hysteria
    server: 198.51.100.15
    port: 443
    auth-str: auth
    up: 50
    down: 100
    sni: example.com
    client-fingerprint: chrome
  - name: shadowquic-fp
    type: shadowquic
    server: 198.51.100.16
    port: 443
    username: user
    password: pass
    sni: example.com
    client-fingerprint: firefox
  - name: masque-fp
    type: masque
    server: 198.51.100.19
    port: 443
    private-key: MASQUE_PRIVATE_KEY
    public-key: MASQUE_PUBLIC_KEY
    ip: 172.16.0.2/32
    sni: example.com
    client-fingerprint: safari
  - name: mieru-udp
    type: mieru
    server: 198.51.100.11
    port: 443
    transport: UDP
    username: user
    password: pass
`
	priv, pub, _ := extendedKeyMaterial()
	body = replaceAll(body, "MASQUE_PRIVATE_KEY", priv)
	body = replaceAll(body, "MASQUE_PUBLIC_KEY", pub)

	result, err := parser.Parse([]byte(body), parser.Options{})
	if err != nil {
		t.Fatalf("parser.Parse error = %v", err)
	}
	if len(result.Rejected) != 0 {
		t.Fatalf("parser rejected entries: %+v", result.Rejected)
	}
	if len(result.Nodes) != 5 {
		t.Fatalf("parsed %d nodes, want 5", len(result.Nodes))
	}
	got := map[string]map[string]any{}
	for _, n := range result.Nodes {
		if outcome := supportNode(n); !outcome.Supported {
			t.Fatalf("%s unsupported after parse: %+v", n.Name, outcome)
		}
		proxy, err := buildProxy(n)
		if err != nil {
			t.Fatalf("%s buildProxy error = %v", n.Name, err)
		}
		got[n.Name] = proxy
	}
	if got["snell-udp"]["udp"] != true || got["snell-udp"]["version"] != 3 {
		t.Fatalf("snell udp/version = %+v", got["snell-udp"])
	}
	if got["hysteria-fp"]["client-fingerprint"] != "chrome" {
		t.Fatalf("hysteria client-fingerprint = %+v", got["hysteria-fp"])
	}
	if got["shadowquic-fp"]["client-fingerprint"] != "firefox" {
		t.Fatalf("shadowquic client-fingerprint = %+v", got["shadowquic-fp"])
	}
	if got["masque-fp"]["client-fingerprint"] != "safari" || got["masque-fp"]["sni"] != "example.com" {
		t.Fatalf("masque tls fields = %+v", got["masque-fp"])
	}
	if got["mieru-udp"]["transport"] != "UDP" {
		t.Fatalf("mieru UDP transport = %#v", got["mieru-udp"]["transport"])
	}
}

// TestTrojanXHTTPRendered covers the transport restriction: the pinned backend
// accepts xhttp on Trojan as well as VLESS (verified with mihomo -t), so the
// adapter must render it instead of excluding the node.
func TestTrojanXHTTPRendered(t *testing.T) {
	n, err := node.New("trojan-xhttp", node.Connection{
		Protocol:   node.ProtocolTrojan,
		Server:     "198.51.100.10",
		Port:       443,
		Credential: node.Credential{Password: "pass"},
		Transport: node.TransportOptions{
			Type: node.TransportXHTTP, Path: "/abc", Host: "example.com", Mode: "auto",
		},
		Security: node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.com"},
	})
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	if outcome := supportNode(n); !outcome.Supported {
		t.Fatalf("trojan+xhttp unsupported: %+v", outcome)
	}
	proxy, err := buildProxy(n)
	if err != nil {
		t.Fatalf("buildProxy error = %v", err)
	}
	if proxy["network"] != "xhttp" {
		t.Fatalf("network = %#v", proxy["network"])
	}
	opts, ok := proxy["xhttp-opts"].(map[string]any)
	if !ok || opts["path"] != "/abc" || opts["mode"] != "auto" {
		t.Fatalf("xhttp-opts = %+v", proxy["xhttp-opts"])
	}
	// A protocol with no xhttp transport must still be refused.
	bad, err := node.New("anytls-xhttp", node.Connection{
		Protocol:   node.ProtocolAnyTLS,
		Server:     "198.51.100.10",
		Port:       443,
		Credential: node.Credential{Password: "pass"},
		Transport:  node.TransportOptions{Type: node.TransportXHTTP, Path: "/a"},
		Security:   node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.com"},
	})
	if err != nil {
		t.Fatalf("node.New error = %v", err)
	}
	if outcome := supportNode(bad); outcome.Supported {
		t.Fatal("anytls+xhttp must stay rejected")
	}
}
