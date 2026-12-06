package parser

import (
	"net/url"
	"strings"
	"testing"
)

const emptyPinFixture = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestHysteria2URIPinPresentButEmptyRejected(t *testing.T) {
	cases := []string{
		"hy2://fixture-pass@198.51.100.10:443?sni=example.net&pinSHA256=",
		"hy2://fixture-pass@198.51.100.10:443?sni=example.net&pinSHA256=%20",
		"hy2://fixture-pass@198.51.100.10:443?sni=example.net&insecure=1&pinSHA256=%20%20",
	}
	for _, uri := range cases {
		if _, err := ParseURI(uri, DefaultOptions()); err == nil {
			t.Fatalf("ParseURI(%q) accepted a present but empty pin", uri)
		} else if !strings.Contains(err.Error(), "pinSHA256") {
			t.Fatalf("ParseURI(%q) error = %v, want an actionable pinSHA256 error", uri, err)
		}
	}
}

func TestHysteria2URIPinAbsentStillAllowed(t *testing.T) {
	n, err := ParseURI("hy2://fixture-pass@198.51.100.10:443?sni=example.net", DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if n.Security.CertificateSHA256 != "" {
		t.Fatalf("absent pin produced %q", n.Security.CertificateSHA256)
	}
}

func TestHysteria2URIPinDuplicateRejected(t *testing.T) {
	uri := "hy2://fixture-pass@198.51.100.10:443?sni=example.net" +
		"&pinSHA256=" + emptyPinFixture + "&pinSHA256=" + emptyPinFixture
	if _, err := ParseURI(uri, DefaultOptions()); err == nil {
		t.Fatalf("ParseURI() accepted duplicate pinSHA256 parameters")
	}
}

func TestClashCertificatePinPresentButEmptyRejected(t *testing.T) {
	bodies := []string{
		`
proxies:
  - name: "Empty Pin"
    type: trojan
    server: 198.51.100.16
    port: 443
    password: fixture-pass
    sni: example.net
    fingerprint: ""
`,
		`
proxies:
  - name: "Whitespace Pin"
    type: hysteria2
    server: 198.51.100.17
    port: 443
    password: fixture-pass
    sni: example.net
    fingerprint: "   "
`,
	}
	for _, body := range bodies {
		if _, err := Parse([]byte(body), DefaultOptions()); err == nil {
			t.Fatalf("Parse() accepted a present but empty Clash fingerprint")
		} else if !strings.Contains(err.Error(), "fingerprint") {
			t.Fatalf("Parse() error = %v, want an actionable fingerprint error", err)
		}
	}
}

func TestClashFingerprintBrowserNameSuggestsClientFingerprint(t *testing.T) {
	body := []byte(`
proxies:
  - name: "Browser Pin Confusion"
    type: trojan
    server: 198.51.100.18
    port: 443
    password: fixture-pass
    sni: example.net
    fingerprint: chrome
`)
	_, err := Parse(body, DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() accepted a browser name as a certificate pin")
	}
	if !strings.Contains(err.Error(), "client-fingerprint") {
		t.Fatalf("Parse() error = %v, want a client-fingerprint hint", err)
	}
}

func TestClashDuplicateFingerprintKeyRejected(t *testing.T) {
	body := []byte(`
proxies:
  - name: "Duplicate Pin"
    type: trojan
    server: 198.51.100.20
    port: 443
    password: fixture-pass
    sni: example.net
    fingerprint: "` + emptyPinFixture + `"
    fingerprint: "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
`)
	if _, err := Parse(body, DefaultOptions()); err == nil {
		t.Fatalf("Parse() accepted duplicate Clash fingerprint keys")
	}
}

func TestVLESSURIExtraDuplicatePinRejected(t *testing.T) {
	extra := `{"downloadSettings":{"fingerprint":"` + emptyPinFixture + `","fingerprint":"` +
		"fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210" + `"}}`
	uri := "vless://11111111-2222-3333-4444-555555555555@198.51.100.19:443" +
		"?security=tls&sni=example.net&type=xhttp&mode=stream-up&extra=" + url.QueryEscape(extra)
	_, err := ParseURI(uri, DefaultOptions())
	if err == nil {
		t.Fatalf("ParseURI() accepted duplicate nested fingerprint keys")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "duplicate") {
		t.Fatalf("ParseURI() error = %v, want a duplicate-key rejection", err)
	}
}
