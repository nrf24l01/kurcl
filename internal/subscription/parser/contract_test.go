package parser

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

// This test encodes docs/reports/parser-adapter-contract.md. It does not import
// the concrete adapter (architecture boundary); it asserts that parser output
// contains only options the adapter contract declares as mapped for the node's
// protocol and transport, and that TUIC/Hysteria2 use the transport the adapter
// requires.

var contractCommonExtras = map[string]bool{
	"udp": true, "tfo": true, "mptcp": true, "ip-version": true,
	"interface-name": true, "routing-mark": true, "dialer-proxy": true,
}

var contractHysteria2Extras = map[string]bool{
	"obfs-password": true, "obfs-min-packet-size": true, "obfs-max-packet-size": true,
	"cwnd": true, "bbr-profile": true, "udp-mtu": true, "handshake-timeout": true,
	"initial-stream-receive-window": true, "max-stream-receive-window": true,
	"initial-connection-receive-window": true, "max-connection-receive-window": true,
}

var contractTUICExtras = map[string]bool{
	"disable-sni": true, "reduce-rtt": true, "request-timeout": true,
	"max-udp-relay-packet-size": true, "fast-open": true, "max-open-streams": true,
	"heartbeat-interval": true, "disable-mtu-discovery": true,
	"udp-relay-mode": true, "congestion-controller": true, "bbr-profile": true,
}

var contractXHTTPExtras = map[string]bool{
	"xhttp.no-grpc-header": true, "xhttp.x-padding-bytes": true,
	"xhttp.x-padding-obfs-mode": true, "xhttp.x-padding-key": true,
	"xhttp.x-padding-header": true, "xhttp.x-padding-placement": true,
	"xhttp.x-padding-method": true, "xhttp.uplink-http-method": true,
	"xhttp.session-placement": true, "xhttp.session-key": true,
	"xhttp.session-table": true, "xhttp.session-length": true,
	"xhttp.seq-placement": true, "xhttp.seq-key": true,
	"xhttp.uplink-data-placement": true, "xhttp.uplink-data-key": true,
	"xhttp.uplink-chunk-size": true, "xhttp.sc-max-each-post-bytes": true,
	"xhttp.sc-min-posts-interval-ms": true, "xhttp.reuse-settings": true,
	"xhttp.download-settings": true,
}

func assertContractOptions(t *testing.T, n node.Node) {
	t.Helper()
	allowed := map[string]bool{}
	for key := range contractCommonExtras {
		allowed[key] = true
	}
	switch n.Protocol {
	case node.ProtocolHysteria2:
		for key := range contractHysteria2Extras {
			allowed[key] = true
		}
	case node.ProtocolTUIC:
		for key := range contractTUICExtras {
			allowed[key] = true
		}
	case node.ProtocolVLESS:
		allowed["spx"] = true
		allowed["packetEncoding"] = true
	case node.ProtocolVMess:
		allowed["packetEncoding"] = true
		allowed["alterId"] = true
	case node.ProtocolShadowsocks:
	}
	if n.Transport.Type == node.TransportXHTTP {
		for key := range contractXHTTPExtras {
			allowed[key] = true
		}
	}
	for key := range n.ProtocolOptions.Extra {
		if !allowed[key] {
			t.Fatalf("%s/%s node %q has option %q outside the parser-adapter contract",
				n.Protocol, n.Transport.Type, n.Name, key)
		}
	}
}

func TestParserAdapterContractFixtures(t *testing.T) {
	cases := []struct {
		fixture string
		check   func(t *testing.T, n node.Node)
	}{
		{"vless_xhttp_reality.txt", func(t *testing.T, n node.Node) {
			if n.Protocol != node.ProtocolVLESS || n.Transport.Type != node.TransportXHTTP {
				t.Fatalf("node = %s/%s", n.Protocol, n.Transport.Type)
			}
			if n.Security.Mode != node.SecurityReality || n.Security.Reality == nil {
				t.Fatalf("security = %+v", n.Security)
			}
			if n.Security.Reality.PublicKey != "public-key" || n.Security.Reality.ShortID != "ab12" {
				t.Fatalf("reality = %+v", n.Security.Reality)
			}
			if n.Transport.Mode != "packet-up" || n.Transport.Path != "/xhttp?ed=2048" {
				t.Fatalf("transport = %+v", n.Transport)
			}
			if n.ProtocolOptions.Extra["spx"] != "/" {
				t.Fatalf("spx = %q", n.ProtocolOptions.Extra["spx"])
			}
			if n.ProtocolOptions.Extra["xhttp.x-padding-bytes"] != "100-1000" {
				t.Fatalf("xhttp extras = %+v", n.ProtocolOptions.Extra)
			}
		}},
		{"hysteria2.txt", func(t *testing.T, n node.Node) {
			if n.Protocol != node.ProtocolHysteria2 || n.Transport.Type != node.TransportTCP {
				t.Fatalf("node = %s/%s", n.Protocol, n.Transport.Type)
			}
			if n.Credential.Password != "pa$$word" || n.Credential.Username != "" {
				t.Fatalf("credential = %+v", n.Credential)
			}
			if n.ProtocolOptions.Obfuscation != "salamander" || n.ProtocolOptions.Extra["obfs-password"] != "obfs secret" {
				t.Fatalf("obfs = %+v", n.ProtocolOptions)
			}
		}},
		{"clash.yaml", nil},
		{"uri-list.txt", nil},
		{"base64_standard.txt", nil},
		{"base64_urlsafe.txt", nil},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			res := parseFixture(t, tc.fixture)
			if len(res.Nodes) == 0 {
				t.Fatalf("no nodes")
			}
			for _, n := range res.Nodes {
				if err := n.Validate(); err != nil {
					t.Fatalf("%s Validate() error = %v", n.Name, err)
				}
				if n.Protocol == node.ProtocolTUIC && n.Transport.Type != node.TransportTCP {
					t.Fatalf("TUIC node %q transport = %q, adapter requires tcp", n.Name, n.Transport.Type)
				}
				if n.Protocol == node.ProtocolHysteria2 && n.Transport.Type != node.TransportTCP {
					t.Fatalf("Hysteria2 node %q transport = %q, adapter requires tcp", n.Name, n.Transport.Type)
				}
				assertContractOptions(t, n)
				if tc.check != nil {
					tc.check(t, n)
				}
			}
		})
	}
}

func TestContractRejectsUnmappedSecurityOptionAtParse(t *testing.T) {
	// pinSHA256 is intentionally rejected, not preserved and rejected later.
	_, err := ParseURI("hy2://pass@198.51.100.90:443?sni=example.net&pinSHA256=abc", DefaultOptions())
	if err == nil || !strings.Contains(err.Error(), "pinSHA256") {
		t.Fatalf("ParseURI() error = %v, want pinSHA256 rejection", err)
	}
}
