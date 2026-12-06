package parser

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

const (
	fixturePin           = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	fixturePinColonUpper = "01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF"
)

func TestHysteria2URIPinAcceptedAndNormalized(t *testing.T) {
	uri := "hy2://fixture-pass@198.51.100.10:443?sni=example.net&insecure=1" +
		"&obfs=salamander&obfs-password=fixture-obfs&pinSHA256=" + fixturePinColonUpper
	n, err := ParseURI(uri, DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if n.Security.CertificateSHA256 != fixturePin {
		t.Fatalf("CertificateSHA256 = %q, want normalized %q", n.Security.CertificateSHA256, fixturePin)
	}
	if n.Security.Fingerprint != "" {
		t.Fatalf("pinSHA256 must not populate the browser fingerprint field: %q", n.Security.Fingerprint)
	}
	if !n.Security.AllowInsecure {
		t.Fatalf("insecure=1 must be preserved independently of the pin")
	}
	if _, ok := n.ProtocolOptions.Extra["pinSHA256"]; ok {
		t.Fatalf("pinSHA256 must not be stored as an opaque extra option")
	}
}

func TestHysteria2URIPinMalformedRejected(t *testing.T) {
	for _, pin := range []string{"deadbeef", strings.Repeat("z", 64), fixturePin[:63], fixturePin + "00"} {
		uri := "hy2://fixture-pass@198.51.100.10:443?sni=example.net&pinSHA256=" + pin
		if _, err := ParseURI(uri, DefaultOptions()); err == nil {
			t.Fatalf("ParseURI() accepted malformed pin %q", pin)
		} else if !strings.Contains(err.Error(), "certificate") {
			t.Fatalf("ParseURI() error = %v, want an actionable certificate-pin error", err)
		}
	}
}

func TestHysteria2URIPinNotAcceptedForOtherSchemes(t *testing.T) {
	uri := "vless://11111111-2222-3333-4444-555555555555@198.51.100.10:443?security=tls&sni=example.net&pinSHA256=" + fixturePin
	if _, err := ParseURI(uri, DefaultOptions()); err == nil {
		t.Fatalf("ParseURI(vless pinSHA256) error = nil, want unknown-option rejection")
	}
}

func TestClashCertificatePinVersusBrowserFingerprint(t *testing.T) {
	body := []byte(`
proxies:
  - name: "HY2 Pin"
    type: hysteria2
    server: 198.51.100.11
    port: 443
    password: fixture-pass
    sni: example.net
    fingerprint: ` + fixturePinColonUpper + `
  - name: "Trojan Both"
    type: trojan
    server: 198.51.100.12
    port: 443
    password: fixture-pass
    sni: example.net
    fingerprint: ` + fixturePin + `
    client-fingerprint: chrome
  - name: "TUIC Pin"
    type: tuic
    server: 198.51.100.13
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    password: fixture-pass
    sni: example.net
    fingerprint: ` + fixturePin + `
  - name: "VLESS Both"
    type: vless
    server: 198.51.100.14
    port: 443
    uuid: 11111111-2222-3333-4444-666666666666
    network: ws
    tls: true
    servername: example.net
    fingerprint: ` + fixturePin + `
    client-fingerprint: firefox
`)
	result, err := Parse(body, DefaultOptions())
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	byName := make(map[string]node.Node, len(result.Nodes))
	for _, n := range result.Nodes {
		byName[n.Name] = n
	}
	hy2 := byName["HY2 Pin"]
	if hy2.Security.CertificateSHA256 != fixturePin {
		t.Fatalf("HY2 CertificateSHA256 = %q", hy2.Security.CertificateSHA256)
	}
	if hy2.Security.Fingerprint != "" {
		t.Fatalf("HY2 fingerprint must stay empty: %q", hy2.Security.Fingerprint)
	}
	trojan := byName["Trojan Both"]
	if trojan.Security.CertificateSHA256 != fixturePin || trojan.Security.Fingerprint != "chrome" {
		t.Fatalf("Trojan pin/fingerprint = %q/%q", trojan.Security.CertificateSHA256, trojan.Security.Fingerprint)
	}
	tuic := byName["TUIC Pin"]
	if tuic.Security.CertificateSHA256 != fixturePin {
		t.Fatalf("TUIC CertificateSHA256 = %q", tuic.Security.CertificateSHA256)
	}
	vless := byName["VLESS Both"]
	if vless.Security.CertificateSHA256 != fixturePin || vless.Security.Fingerprint != "firefox" {
		t.Fatalf("VLESS pin/fingerprint = %q/%q", vless.Security.CertificateSHA256, vless.Security.Fingerprint)
	}
}

func TestClashBrowserFingerprintIsNotCertificatePin(t *testing.T) {
	body := []byte(`
proxies:
  - name: "Trojan Browser"
    type: trojan
    server: 198.51.100.15
    port: 443
    password: fixture-pass
    sni: example.net
    client-fingerprint: chrome
`)
	result, err := Parse(body, DefaultOptions())
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(result.Nodes) != 1 {
		t.Fatalf("nodes = %d", len(result.Nodes))
	}
	n := result.Nodes[0]
	if n.Security.CertificateSHA256 != "" {
		t.Fatalf("client-fingerprint populated CertificateSHA256: %q", n.Security.CertificateSHA256)
	}
	if n.Security.Fingerprint != "chrome" {
		t.Fatalf("Fingerprint = %q, want chrome", n.Security.Fingerprint)
	}
}

func TestClashMalformedCertificatePinRejected(t *testing.T) {
	body := []byte(`
proxies:
  - name: "Bad Pin"
    type: trojan
    server: 198.51.100.16
    port: 443
    password: fixture-pass
    sni: example.net
    fingerprint: chrome
`)
	if _, err := Parse(body, DefaultOptions()); err == nil {
		t.Fatalf("Parse() accepted browser name as a certificate pin")
	} else if !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("Parse() error = %v, want certificate-pin rejection", err)
	}
}
