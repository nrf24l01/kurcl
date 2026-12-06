package mihomo

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

const (
	fixtureCertPin  = "dc5598cb3d0fc46ea340862a3b1d41903c14dab98078c2bcb81efc09b606f918"
	fixtureCertPinB = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
)

func certPinNode(t *testing.T, protocol node.Protocol) node.Node {
	t.Helper()
	conn := node.Connection{
		Protocol:   protocol,
		Server:     "203.0.113.80",
		Port:       443,
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.net", CertificateSHA256: fixtureCertPin},
		Credential: node.Credential{},
	}
	switch protocol {
	case node.ProtocolVLESS, node.ProtocolVMess:
		conn.Credential.UUID = "11111111-2222-3333-4444-818181818181"
	case node.ProtocolTrojan:
		conn.Credential.Password = "pw"
	case node.ProtocolTUIC:
		conn.Credential.UUID = "11111111-2222-3333-4444-828282828282"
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

func TestCertificatePinRendersAsBackendFingerprint(t *testing.T) {
	for _, protocol := range []node.Protocol{
		node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan,
		node.ProtocolHysteria2, node.ProtocolTUIC,
	} {
		t.Run(string(protocol), func(t *testing.T) {
			n := certPinNode(t, protocol)
			if result := supportNode(n); !result.Supported {
				t.Fatalf("supportNode(%s) = %+v", protocol, result)
			}
			proxy := mustBuild(t, n)
			if proxy["fingerprint"] != fixtureCertPin {
				t.Fatalf("%s fingerprint = %v, want the certificate pin", protocol, proxy["fingerprint"])
			}
			if _, exists := proxy["client-fingerprint"]; exists {
				t.Fatalf("%s must not emit client-fingerprint for a certificate pin: %v", protocol, proxy["client-fingerprint"])
			}
			if _, exists := proxy["skip-cert-verify"]; exists {
				t.Fatalf("%s must not skip certificate verification for a pin", protocol)
			}
		})
	}
}

func TestBrowserFingerprintRendersAsClientFingerprintOnly(t *testing.T) {
	for _, protocol := range []node.Protocol{node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan} {
		t.Run(string(protocol), func(t *testing.T) {
			conn := node.Connection{
				Protocol:   protocol,
				Server:     "203.0.113.81",
				Port:       443,
				Transport:  node.TransportOptions{Type: node.TransportTCP},
				Security:   node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.net", Fingerprint: "chrome"},
				Credential: node.Credential{},
			}
			switch protocol {
			case node.ProtocolVLESS, node.ProtocolVMess:
				conn.Credential.UUID = "11111111-2222-3333-4444-838383838383"
			case node.ProtocolTrojan:
				conn.Credential.Password = "pw"
			}
			n, err := node.New(string(protocol), conn)
			if err != nil {
				t.Fatalf("node.New() error = %v", err)
			}
			proxy := mustBuild(t, n)
			if proxy["client-fingerprint"] != "chrome" {
				t.Fatalf("%s client-fingerprint = %v", protocol, proxy["client-fingerprint"])
			}
			if _, exists := proxy["fingerprint"]; exists {
				t.Fatalf("%s browser fingerprint leaked into the certificate pin: %v", protocol, proxy["fingerprint"])
			}
		})
	}
}

func TestBrowserFingerprintRejectedForPinnedOnlyProtocols(t *testing.T) {
	for _, protocol := range []node.Protocol{node.ProtocolHysteria2, node.ProtocolTUIC} {
		t.Run(string(protocol), func(t *testing.T) {
			conn := node.Connection{
				Protocol:   protocol,
				Server:     "203.0.113.82",
				Port:       443,
				Transport:  node.TransportOptions{Type: node.TransportTCP},
				Security:   node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.net", Fingerprint: "chrome"},
				Credential: node.Credential{UUID: "11111111-2222-3333-4444-848484848484", Password: "pw"},
			}
			n, err := node.New(string(protocol), conn)
			if err != nil {
				t.Fatalf("node.New() error = %v", err)
			}
			result := supportNode(n)
			if result.Supported {
				t.Fatalf("%s accepted a browser fingerprint; the pinned backend would treat it as a certificate pin", protocol)
			}
			if !strings.Contains(result.Reason, "client fingerprint") && !strings.Contains(result.Reason, "browser") {
				t.Fatalf("%s rejection is not actionable: %q", protocol, result.Reason)
			}
		})
	}
}

func TestCertificatePinAndBrowserFingerprintCoexist(t *testing.T) {
	conn := node.Connection{
		Protocol:  node.ProtocolVLESS,
		Server:    "203.0.113.83",
		Port:      443,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security: node.SecurityOptions{
			Mode:              node.SecurityTLS,
			ServerName:        "example.net",
			Fingerprint:       "firefox",
			CertificateSHA256: fixtureCertPin,
		},
		Credential: node.Credential{UUID: "11111111-2222-3333-4444-858585858585"},
	}
	n, err := node.New("vless both", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	proxy := mustBuild(t, n)
	if proxy["fingerprint"] != fixtureCertPin {
		t.Fatalf("fingerprint = %v", proxy["fingerprint"])
	}
	if proxy["client-fingerprint"] != "firefox" {
		t.Fatalf("client-fingerprint = %v", proxy["client-fingerprint"])
	}
}

func TestCertificatePinIsIdentityBearingInAdapter(t *testing.T) {
	first := certPinNode(t, node.ProtocolHysteria2)
	conn := first.Connection
	conn.Security.CertificateSHA256 = fixtureCertPinB
	second, err := node.New("second", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	if first.ID == second.ID {
		t.Fatalf("different pins produced the same node ID")
	}
	if mustBuild(t, first)["fingerprint"] == mustBuild(t, second)["fingerprint"] {
		t.Fatalf("different pins rendered the same backend fingerprint")
	}
}
