package parser

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/nrf24l01/kurcl/internal/node"
)

func parseClashOne(t *testing.T, document string) node.Node {
	t.Helper()
	res, err := ParseClash([]byte(document), DefaultOptions())
	if err != nil {
		t.Fatalf("ParseClash() error = %v", err)
	}
	if len(res.Nodes) != 1 {
		t.Fatalf("Nodes = %d, rejected = %+v", len(res.Nodes), res.Rejected)
	}
	return res.Nodes[0]
}

func parseURIOne(t *testing.T, raw string) node.Node {
	t.Helper()
	n, err := ParseURI(raw, DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	return n
}

func assertExtra(t *testing.T, n node.Node, key, want string) {
	t.Helper()
	if got := n.ProtocolOptions.Extra[key]; got != want {
		t.Fatalf("Extra[%q] = %q, want %q (all: %+v)", key, got, want, n.ProtocolOptions.Extra)
	}
}

func TestParseClashNewProtocols(t *testing.T) {
	cases := []struct {
		name  string
		doc   string
		check func(t *testing.T, n node.Node)
	}{
		{
			name: "anytls",
			doc: `proxies:
  - name: at
    type: anytls
    server: 192.0.2.1
    port: 443
    password: secret
    sni: at.example.net
    alpn: [h2, http/1.1]
    skip-cert-verify: true
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolAnyTLS {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Credential.Password != "secret" {
					t.Fatalf("Password = %q", n.Credential.Password)
				}
				if n.Security.Mode != node.SecurityTLS || n.Security.ServerName != "at.example.net" ||
					!n.Security.AllowInsecure {
					t.Fatalf("Security = %+v", n.Security)
				}
				if strings.Join(n.Security.ALPN, ",") != "h2,http/1.1" {
					t.Fatalf("ALPN = %+v", n.Security.ALPN)
				}
				if len(n.ProtocolOptions.Extra) != 0 {
					t.Fatalf("Extra = %+v, want none", n.ProtocolOptions.Extra)
				}
			},
		},
		{
			name: "mieru",
			doc: `proxies:
  - name: mi
    type: mieru
    server: 192.0.2.2
    port: 8964
    username: user
    password: pass
    transport: TCP
    port-range: 8964-9000
    multiplexing: MULTIPLEXING_LOW
    traffic-pattern: pattern
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolMieru {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Credential.Username != "user" || n.Credential.Password != "pass" {
					t.Fatalf("Credential = %+v", n.Credential)
				}
				if n.Transport.Type != node.TransportTCP {
					t.Fatalf("Transport = %q", n.Transport.Type)
				}
				assertExtra(t, n, "port-range", "8964-9000")
				assertExtra(t, n, "multiplexing", "MULTIPLEXING_LOW")
				assertExtra(t, n, "traffic-pattern", "pattern")
			},
		},
		{
			name: "mieru-udp",
			doc: `proxies:
  - name: mi-udp
    type: mieru
    server: 192.0.2.2
    port: 8964
    username: user
    password: pass
    transport: UDP
`,
			check: func(t *testing.T, n node.Node) {
				// The neutral model records Mieru UDP as QUIC; the adapter maps
				// it back to the backend's "UDP" transport value.
				if n.Transport.Type != node.TransportQUIC {
					t.Fatalf("Transport = %q, want %q", n.Transport.Type, node.TransportQUIC)
				}
			},
		},
		{
			name: "sudoku",
			doc: `proxies:
  - name: su
    type: sudoku
    server: 192.0.2.3
    port: 443
    key: key123
    aead-method: chacha20-poly1305
    padding-min: 1
    padding-max: 10
    table-type: prefer_ascii
    custom-table: xpxvvpvv
    custom-tables: [a, b]
    multiplex: auto
    enable-pure-downlink: false
    httpmask:
      disable: true
      mode: stream
      tls: true
      host: mask.example.net
      path-root: /x
      multiplex: "on"
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolSudoku {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Credential.Password != "key123" {
					t.Fatalf("Password = %q", n.Credential.Password)
				}
				for key, want := range map[string]string{
					"aead-method":          "chacha20-poly1305",
					"padding-min":          "1",
					"padding-max":          "10",
					"table-type":           "prefer_ascii",
					"custom-table":         "xpxvvpvv",
					"custom-tables":        "a,b",
					"multiplex":            "auto",
					"enable-pure-downlink": "false",
					"httpmask.disable":     "true",
					"httpmask.mode":        "stream",
					"httpmask.tls":         "true",
					"httpmask.host":        "mask.example.net",
					"httpmask.path-root":   "/x",
					"httpmask.multiplex":   "on",
				} {
					assertExtra(t, n, key, want)
				}
				if len(n.ProtocolOptions.Extra) != 14 {
					t.Fatalf("Extra = %+v", n.ProtocolOptions.Extra)
				}
			},
		},
		{
			name: "snell",
			doc: `proxies:
  - name: sn
    type: snell
    server: 192.0.2.4
    port: 8388
    psk: psk123
    version: 4
    obfs-opts:
      mode: http
      host: obfs.example.net
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolSnell {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Credential.Password != "psk123" {
					t.Fatalf("Password = %q", n.Credential.Password)
				}
				assertExtra(t, n, "version", "4")
				assertExtra(t, n, "obfs-opts.mode", "http")
				assertExtra(t, n, "obfs-opts.host", "obfs.example.net")
			},
		},
		{
			name: "ssr",
			doc: `proxies:
  - name: ssr
    type: ssr
    server: 192.0.2.5
    port: 8388
    cipher: aes-256-cfb
    password: pass
    obfs: http_simple
    protocol: auth_aes128_md5
    obfs-param: obfsp
    protocol-param: protop
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolShadowsocksR {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Credential.Method != "aes-256-cfb" || n.Credential.Password != "pass" {
					t.Fatalf("Credential = %+v", n.Credential)
				}
				if n.ProtocolOptions.Obfuscation != "http_simple" {
					t.Fatalf("Obfuscation = %q", n.ProtocolOptions.Obfuscation)
				}
				assertExtra(t, n, "protocol", "auth_aes128_md5")
				assertExtra(t, n, "obfs-param", "obfsp")
				assertExtra(t, n, "protocol-param", "protop")
			},
		},
		{
			name: "shadowsocksr-alias",
			doc: `proxies:
  - name: ssr2
    type: shadowsocksr
    server: 192.0.2.5
    port: 8388
    cipher: aes-256-cfb
    password: pass
    obfs: plain
    protocol: origin
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolShadowsocksR {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
			},
		},
		{
			name: "hysteria",
			doc: `proxies:
  - name: hy
    type: hysteria
    server: 192.0.2.6
    port: 443
    auth-str: authpass
    up: 100
    down: 200
    obfs: xplus
    sni: hy.example.net
    alpn: [hysteria]
    protocol: udp
    ports: 443-500
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolHysteria {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Credential.Password != "authpass" {
					t.Fatalf("Password = %q", n.Credential.Password)
				}
				if n.ProtocolOptions.UpMbps != 100 || n.ProtocolOptions.DownMbps != 200 {
					t.Fatalf("Up/Down = %d/%d", n.ProtocolOptions.UpMbps, n.ProtocolOptions.DownMbps)
				}
				if n.ProtocolOptions.Obfuscation != "xplus" {
					t.Fatalf("Obfuscation = %q", n.ProtocolOptions.Obfuscation)
				}
				if n.Security.Mode != node.SecurityTLS || n.Security.ServerName != "hy.example.net" ||
					strings.Join(n.Security.ALPN, ",") != "hysteria" {
					t.Fatalf("Security = %+v", n.Security)
				}
				assertExtra(t, n, "protocol", "udp")
				assertExtra(t, n, "ports", "443-500")
			},
		},
		{
			name: "shadowquic",
			doc: `proxies:
  - name: sq
    type: shadowquic
    server: 192.0.2.7
    port: 443
    username: user
    password: pass
    sni: sq.example.net
    alpn: [h3]
    skip-cert-verify: true
    quic-versions: [v1, v2]
    udp-over-stream: true
    zero-rtt: false
    keep-alive-interval: 30
    congestion-controller: bbr
    cwnd: 10
    bbr-profile: standard
    max-datagram-frame-size: 1200
    max-open-streams: 100
    recv-window-conn: 1
    recv-window: 2
    disable-mtu-discovery: true
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolShadowQUIC {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Credential.Username != "user" || n.Credential.Password != "pass" {
					t.Fatalf("Credential = %+v", n.Credential)
				}
				if n.Security.Mode != node.SecurityTLS || n.Security.ServerName != "sq.example.net" ||
					strings.Join(n.Security.ALPN, ",") != "h3" || !n.Security.AllowInsecure {
					t.Fatalf("Security = %+v", n.Security)
				}
				for key, want := range map[string]string{
					"quic-versions":           "v1,v2",
					"udp-over-stream":         "true",
					"zero-rtt":                "false",
					"keep-alive-interval":     "30",
					"congestion-controller":   "bbr",
					"cwnd":                    "10",
					"bbr-profile":             "standard",
					"max-datagram-frame-size": "1200",
					"max-open-streams":        "100",
					"recv-window-conn":        "1",
					"recv-window":             "2",
					"disable-mtu-discovery":   "true",
				} {
					assertExtra(t, n, key, want)
				}
			},
		},
		{
			name: "wireguard",
			doc: `proxies:
  - name: wg
    type: wireguard
    server: 192.0.2.8
    port: 51820
    private-key: priv
    public-key: pub
    preshared-key: pre
    ip: 172.16.0.2/32
    ipv6: fd00::2/128
    allowed-ips: [0.0.0.0/0, "::/0"]
    reserved: [1, 2, 3]
    mtu: 1420
    persistent-keepalive: 25
    remote-dns-resolve: true
    dns: [1.1.1.1, 8.8.8.8]
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolWireGuard {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Security.Mode != node.SecurityNone || n.Transport.Type != node.TransportTCP {
					t.Fatalf("Security/Transport = %+v/%q", n.Security, n.Transport.Type)
				}
				wg := n.WireGuard
				if wg == nil {
					t.Fatal("WireGuard is nil")
				}
				if wg.PrivateKey != "priv" || wg.PublicKey != "pub" || wg.PresharedKey != "pre" {
					t.Fatalf("keys = %+v", wg)
				}
				if wg.LocalIP != "172.16.0.2/32" || wg.LocalIPv6 != "fd00::2/128" {
					t.Fatalf("local addresses = %q/%q", wg.LocalIP, wg.LocalIPv6)
				}
				if strings.Join(wg.AllowedIPs, ",") != "0.0.0.0/0,::/0" {
					t.Fatalf("AllowedIPs = %+v", wg.AllowedIPs)
				}
				if len(wg.Reserved) != 3 || wg.Reserved[0] != 1 || wg.Reserved[2] != 3 {
					t.Fatalf("Reserved = %+v", wg.Reserved)
				}
				if wg.MTU != 1420 || wg.PersistentKeepalive != 25 || !wg.RemoteDNSResolve {
					t.Fatalf("WireGuard = %+v", wg)
				}
				if strings.Join(wg.DNS, ",") != "1.1.1.1,8.8.8.8" {
					t.Fatalf("DNS = %+v", wg.DNS)
				}
				if wg.Amnezia != nil {
					t.Fatalf("Amnezia = %+v, want nil", wg.Amnezia)
				}
			},
		},
		{
			name: "wireguard-amnezia",
			doc: `proxies:
  - name: awg
    type: wireguard
    server: 192.0.2.9
    port: 51820
    private-key: priv
    public-key: pub
    ip: 172.16.0.2
    amnezia-wg-option:
      jc: 4
      jmin: 40
      jmax: 70
      s1: 10
      s2: 20
      h1: 1
      h2: 2
      h3: 3
      h4: 4
`,
			check: func(t *testing.T, n node.Node) {
				if n.WireGuard == nil || n.WireGuard.Amnezia == nil {
					t.Fatalf("WireGuard = %+v", n.WireGuard)
				}
				a := n.WireGuard.Amnezia
				if a.JC != 4 || a.JMin != 40 || a.JMax != 70 || a.S1 != 10 || a.S2 != 20 {
					t.Fatalf("Amnezia = %+v", a)
				}
				if a.H1 != "1" || a.H2 != "2" || a.H3 != "3" || a.H4 != "4" {
					t.Fatalf("Amnezia H = %+v", a)
				}
			},
		},
		{
			name: "masque",
			doc: `proxies:
  - name: mq
    type: masque
    server: 192.0.2.10
    port: 443
    private-key: priv
    public-key: pub
    ip: 172.16.0.3
    ipv6: fd00::3
    mtu: 1280
    network: h3-l4proxy
    remote-dns-resolve: true
    dns: [1.1.1.1]
    congestion-controller: bbr
    bbr-profile: standard
    handshake-timeout: 10
    sni: mq.example.net
    alpn: [h3]
    skip-cert-verify: true
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolMASQUE {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				m := n.MASQUE
				if m == nil {
					t.Fatal("MASQUE is nil")
				}
				if m.PrivateKey != "priv" || m.PublicKey != "pub" {
					t.Fatalf("keys = %+v", m)
				}
				if m.LocalIP != "172.16.0.3" || m.LocalIPv6 != "fd00::3" || m.MTU != 1280 ||
					m.Network != "h3-l4proxy" || !m.RemoteDNSResolve ||
					strings.Join(m.DNS, ",") != "1.1.1.1" {
					t.Fatalf("MASQUE = %+v", m)
				}
				if n.Security.Mode != node.SecurityTLS || n.Security.ServerName != "mq.example.net" ||
					strings.Join(n.Security.ALPN, ",") != "h3" || !n.Security.AllowInsecure {
					t.Fatalf("Security = %+v", n.Security)
				}
				assertExtra(t, n, "congestion-controller", "bbr")
				assertExtra(t, n, "bbr-profile", "standard")
				assertExtra(t, n, "handshake-timeout", "10")
			},
		},
		{
			name: "openvpn",
			doc: `proxies:
  - name: ov
    type: openvpn
    server: 192.0.2.11
    port: 1194
    mode: udp
    ca: ca-material
    cert: cert-material
    key: key-material
    tls-auth: tls-auth-material
    username: user
    password: pass
    remote-dns-resolve: true
    dns: [1.1.1.1]
    cipher: AES-256-GCM
`,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolOpenVPN {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Security.Mode != node.SecurityNone {
					t.Fatalf("Security = %+v", n.Security)
				}
				o := n.OpenVPN
				if o == nil {
					t.Fatal("OpenVPN is nil")
				}
				if o.Mode != "udp" || o.CA != "ca-material" || o.Cert != "cert-material" ||
					o.Key != "key-material" || o.TLSAuth != "tls-auth-material" ||
					o.Username != "user" || o.Password != "pass" || !o.RemoteDNSResolve ||
					strings.Join(o.DNS, ",") != "1.1.1.1" {
					t.Fatalf("OpenVPN = %+v", o)
				}
				assertExtra(t, n, "cipher", "AES-256-GCM")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := parseClashOne(t, tc.doc)
			if err := n.Validate(); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
			tc.check(t, n)
		})
	}
}

func TestParseClashNewProtocolsRejectMissingRequired(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want string
	}{
		{"anytls-password", "type: anytls\n    server: 192.0.2.1\n    port: 443\n", "password is required"},
		{"mieru-transport", "type: mieru\n    server: 192.0.2.2\n    port: 8964\n    username: u\n    password: p\n", "transport is required"},
		{"sudoku-key", "type: sudoku\n    server: 192.0.2.3\n    port: 443\n", "key is required"},
		{"snell-psk", "type: snell\n    server: 192.0.2.4\n    port: 8388\n", "psk is required"},
		{"ssr-obfs", "type: ssr\n    server: 192.0.2.5\n    port: 8388\n    cipher: aes-256-cfb\n    password: p\n    protocol: origin\n", "obfs is required"},
		{"hysteria-up", "type: hysteria\n    server: 192.0.2.6\n    port: 443\n    auth: a\n    down: 200\n", "up is required"},
		{"shadowquic-password", "type: shadowquic\n    server: 192.0.2.7\n    port: 443\n    username: u\n", "password is required"},
		{"wireguard-ip", "type: wireguard\n    server: 192.0.2.8\n    port: 51820\n    private-key: priv\n    public-key: pub\n", "ip is required"},
		{"masque-public-key", "type: masque\n    server: 192.0.2.10\n    port: 443\n    private-key: priv\n", "public-key is required"},
		{"openvpn-ca", "type: openvpn\n    server: 192.0.2.11\n    port: 1194\n", "ca is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := "proxies:\n  - " + tc.doc
			_, err := ParseClash([]byte(doc), DefaultOptions())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseClash() error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseClashNewProtocolsRejectUnknownKeys(t *testing.T) {
	base := map[string]string{
		"anytls":     "type: anytls\n    server: 192.0.2.1\n    port: 443\n    password: p\n",
		"mieru":      "type: mieru\n    server: 192.0.2.2\n    port: 8964\n    username: u\n    password: p\n    transport: TCP\n",
		"sudoku":     "type: sudoku\n    server: 192.0.2.3\n    port: 443\n    key: k\n",
		"snell":      "type: snell\n    server: 192.0.2.4\n    port: 8388\n    psk: p\n",
		"ssr":        "type: ssr\n    server: 192.0.2.5\n    port: 8388\n    cipher: aes-256-cfb\n    password: p\n    obfs: plain\n    protocol: origin\n",
		"hysteria":   "type: hysteria\n    server: 192.0.2.6\n    port: 443\n    auth: a\n    up: 100\n    down: 200\n",
		"shadowquic": "type: shadowquic\n    server: 192.0.2.7\n    port: 443\n    username: u\n    password: p\n",
		"wireguard":  "type: wireguard\n    server: 192.0.2.8\n    port: 51820\n    private-key: priv\n    public-key: pub\n    ip: 172.16.0.2\n",
		"masque":     "type: masque\n    server: 192.0.2.10\n    port: 443\n    private-key: priv\n    public-key: pub\n",
		"openvpn":    "type: openvpn\n    server: 192.0.2.11\n    port: 1194\n    ca: ca\n",
	}
	for name, entry := range base {
		t.Run(name, func(t *testing.T) {
			doc := "proxies:\n  - " + entry + "    bogus-key: x\n"
			_, err := ParseClash([]byte(doc), DefaultOptions())
			if err == nil || !strings.Contains(err.Error(), "unsupported proxy key") {
				t.Fatalf("ParseClash() error = %v, want unknown key rejection", err)
			}
		})
	}
}

func TestParseClashNewProtocolsRejectUnknownNestedKeys(t *testing.T) {
	cases := []struct {
		name string
		doc  string
	}{
		{
			name: "amnezia",
			doc: `proxies:
  - type: wireguard
    server: 192.0.2.8
    port: 51820
    private-key: priv
    public-key: pub
    ip: 172.16.0.2
    amnezia-wg-option:
      itime: 10
`,
		},
		{
			name: "httpmask",
			doc: `proxies:
  - type: sudoku
    server: 192.0.2.3
    port: 443
    key: k
    httpmask:
      bogus: true
`,
		},
		{
			name: "obfs-opts",
			doc: `proxies:
  - type: snell
    server: 192.0.2.4
    port: 8388
    psk: p
    obfs-opts:
      password: secret
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseClash([]byte(tc.doc), DefaultOptions())
			if err == nil || !strings.Contains(err.Error(), "unsupported proxy key") {
				t.Fatalf("ParseClash() error = %v, want nested unknown key rejection", err)
			}
		})
	}
}

func TestParseNewProtocolURIs(t *testing.T) {
	ssrPassword := base64.RawURLEncoding.EncodeToString([]byte("ssrpass"))
	ssrMain := "192.0.2.5:8388:auth_aes128_md5:aes-256-cfb:http_simple:" + ssrPassword
	ssrQuery := strings.Join([]string{
		"obfsparam=" + base64.RawURLEncoding.EncodeToString([]byte("obfsp")),
		"protoparam=" + base64.RawURLEncoding.EncodeToString([]byte("protop")),
		"remarks=" + base64.RawURLEncoding.EncodeToString([]byte("SSR Node")),
		"group=" + base64.RawURLEncoding.EncodeToString([]byte("group")),
	}, "&")
	ssrLink := "ssr://" + base64.RawURLEncoding.EncodeToString([]byte(ssrMain+"/?"+ssrQuery))

	cases := []struct {
		name  string
		raw   string
		check func(t *testing.T, n node.Node)
	}{
		{
			name: "anytls",
			raw:  "anytls://secret@192.0.2.1:443?sni=at.example.net&alpn=h2,http/1.1&insecure=1#AT",
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolAnyTLS || n.Credential.Password != "secret" {
					t.Fatalf("node = %s %+v", n.Protocol, n.Credential)
				}
				if n.Security.Mode != node.SecurityTLS || n.Security.ServerName != "at.example.net" ||
					strings.Join(n.Security.ALPN, ",") != "h2,http/1.1" || !n.Security.AllowInsecure {
					t.Fatalf("Security = %+v", n.Security)
				}
			},
		},
		{
			name: "hysteria",
			raw:  "hysteria://192.0.2.6:443?auth=pass&up=100&down=200&peer=hy.example.net&alpn=hysteria&obfs=xplus&protocol=udp&ports=443-500#HY",
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolHysteria || n.Credential.Password != "pass" {
					t.Fatalf("node = %s %+v", n.Protocol, n.Credential)
				}
				if n.ProtocolOptions.UpMbps != 100 || n.ProtocolOptions.DownMbps != 200 ||
					n.ProtocolOptions.Obfuscation != "xplus" {
					t.Fatalf("ProtocolOptions = %+v", n.ProtocolOptions)
				}
				if n.Security.Mode != node.SecurityTLS || n.Security.ServerName != "hy.example.net" ||
					strings.Join(n.Security.ALPN, ",") != "hysteria" {
					t.Fatalf("Security = %+v", n.Security)
				}
				assertExtra(t, n, "protocol", "udp")
				assertExtra(t, n, "ports", "443-500")
			},
		},
		{
			name: "snell",
			raw:  "snell://psk123@192.0.2.4:8388?version=4&obfs=http&obfs-host=obfs.example.net#SN",
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolSnell || n.Credential.Password != "psk123" {
					t.Fatalf("node = %s %+v", n.Protocol, n.Credential)
				}
				assertExtra(t, n, "version", "4")
				assertExtra(t, n, "obfs-opts.mode", "http")
				assertExtra(t, n, "obfs-opts.host", "obfs.example.net")
			},
		},
		{
			name: "wireguard",
			raw:  "wireguard://priv@192.0.2.8:51820?public-key=pub&ip=172.16.0.2/32&allowed-ips=0.0.0.0/0,::/0&reserved=1,2,3&mtu=1420&persistent-keepalive=25&remote-dns-resolve=true&dns=1.1.1.1,8.8.8.8#WG",
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolWireGuard || n.WireGuard == nil {
					t.Fatalf("node = %s %+v", n.Protocol, n.WireGuard)
				}
				wg := n.WireGuard
				if wg.PrivateKey != "priv" || wg.PublicKey != "pub" || wg.LocalIP != "172.16.0.2/32" {
					t.Fatalf("WireGuard = %+v", wg)
				}
				if strings.Join(wg.AllowedIPs, ",") != "0.0.0.0/0,::/0" {
					t.Fatalf("AllowedIPs = %+v", wg.AllowedIPs)
				}
				if len(wg.Reserved) != 3 || wg.MTU != 1420 || wg.PersistentKeepalive != 25 ||
					!wg.RemoteDNSResolve || strings.Join(wg.DNS, ",") != "1.1.1.1,8.8.8.8" {
					t.Fatalf("WireGuard = %+v", wg)
				}
				if wg.Amnezia != nil {
					t.Fatalf("Amnezia = %+v, want nil", wg.Amnezia)
				}
			},
		},
		{
			name: "awg",
			raw:  "awg://priv@192.0.2.9:51820?public-key=pub&ip=172.16.0.2&jc=4&jmin=40&jmax=70&s1=10&s2=20&h1=1&h2=2#AWG",
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolWireGuard || n.WireGuard == nil || n.WireGuard.Amnezia == nil {
					t.Fatalf("node = %s %+v", n.Protocol, n.WireGuard)
				}
				a := n.WireGuard.Amnezia
				if a.JC != 4 || a.JMin != 40 || a.JMax != 70 || a.S1 != 10 || a.S2 != 20 ||
					a.H1 != "1" || a.H2 != "2" {
					t.Fatalf("Amnezia = %+v", a)
				}
			},
		},
		{
			name: "ssr",
			raw:  ssrLink,
			check: func(t *testing.T, n node.Node) {
				if n.Protocol != node.ProtocolShadowsocksR {
					t.Fatalf("Protocol = %q", n.Protocol)
				}
				if n.Name != "SSR Node" {
					t.Fatalf("Name = %q", n.Name)
				}
				if n.Credential.Method != "aes-256-cfb" || n.Credential.Password != "ssrpass" {
					t.Fatalf("Credential = %+v", n.Credential)
				}
				if n.ProtocolOptions.Obfuscation != "http_simple" {
					t.Fatalf("Obfuscation = %q", n.ProtocolOptions.Obfuscation)
				}
				assertExtra(t, n, "protocol", "auth_aes128_md5")
				assertExtra(t, n, "obfs-param", "obfsp")
				assertExtra(t, n, "protocol-param", "protop")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := parseURIOne(t, tc.raw)
			if err := n.Validate(); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
			tc.check(t, n)
		})
	}
}

func TestParseMieruURIStillUnsupported(t *testing.T) {
	_, err := ParseURI("mieru://user:pass@192.0.2.2:8964?transport=TCP", DefaultOptions())
	if !errors.Is(err, ErrUnsupportedFeature) {
		t.Fatalf("ParseURI() error = %v, want ErrUnsupportedFeature", err)
	}
}
