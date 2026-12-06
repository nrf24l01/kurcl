package node

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	redactPinA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	redactPinB = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

func TestRedactedHidesNestedOpaqueCertificatePin(t *testing.T) {
	downloadSettings := `{"path":"/dl","host":"dl.example.net","mode":"stream-up",` +
		`"fingerprint":"` + redactPinA + `","client-fingerprint":"chrome",` +
		`"reality-opts":{"public-key":"PUBLIC-KEY-VALUE","short-id":"abcd"},` +
		`"headers":{"X-Test":"ok","Authorization":"Bearer nested-secret"}}`
	c := baseConnection()
	c.ProtocolOptions.Extra = map[string]string{
		"xhttp.download-settings": downloadSettings,
		"udp":                     "true",
	}
	n := mustNew(t, "Tokyo", c)
	original := n.ProtocolOptions.Extra["xhttp.download-settings"]

	redacted := n.Redacted()
	encoded, err := json.Marshal(redacted)
	if err != nil {
		t.Fatalf("json.Marshal(redacted) error = %v", err)
	}
	document := string(encoded)
	if strings.Contains(document, redactPinA) {
		t.Fatalf("redacted JSON leaked the nested certificate pin: %s", document)
	}
	if n.ProtocolOptions.Extra["xhttp.download-settings"] != original {
		t.Fatalf("Redacted() mutated the original nested options")
	}

	// Useful non-secret nested fields must survive.
	value := redacted.ProtocolOptions.Extra["xhttp.download-settings"]
	for _, want := range []string{`"path":"/dl"`, `"host":"dl.example.net"`, `"mode":"stream-up"`, `"X-Test":"ok"`, `"client-fingerprint":"chrome"`, `"public-key":"PUBLIC-KEY-VALUE"`} {
		if !strings.Contains(value, want) {
			t.Fatalf("redacted nested options dropped %s: %s", want, value)
		}
	}
	if strings.Contains(value, "nested-secret") {
		t.Fatalf("redacted nested options leaked an authorization header: %s", value)
	}
}

func TestRedactedHidesFlatPinShapedOption(t *testing.T) {
	c := baseConnection()
	c.ProtocolOptions.Extra = map[string]string{
		"some-hash": redactPinA,
		"udp":       "true",
	}
	redacted := mustNew(t, "Tokyo", c).Redacted()
	if got := redacted.ProtocolOptions.Extra["some-hash"]; got != redactedValue {
		t.Fatalf("pin-shaped option = %q, want %q", got, redactedValue)
	}
	if redacted.ProtocolOptions.Extra["udp"] != "true" {
		t.Fatalf("non-secret option dropped: %+v", redacted.ProtocolOptions.Extra)
	}
}

func TestRedactedHidesColonSeparatedPinValue(t *testing.T) {
	c := baseConnection()
	c.ProtocolOptions.Extra = map[string]string{
		"nested": `{"pin":"01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF"}`,
	}
	redacted := mustNew(t, "Tokyo", c).Redacted()
	if strings.Contains(strings.ToUpper(redacted.ProtocolOptions.Extra["nested"]), "01:23:45") {
		t.Fatalf("colon-separated pin leaked: %q", redacted.ProtocolOptions.Extra["nested"])
	}
}

func TestCertificatePinTokens(t *testing.T) {
	c := baseConnection()
	c.Security.CertificateSHA256 = redactPinA
	c.ProtocolOptions.Extra = map[string]string{
		"xhttp.download-settings": `{"fingerprint":"` + redactPinB + `","path":"/dl"}`,
		"udp":                     "true",
	}
	tokens := CertificatePinTokens(c)
	joined := strings.Join(tokens, ",")
	if !strings.Contains(joined, redactPinA) {
		t.Fatalf("typed pin missing from tokens: %v", tokens)
	}
	if !strings.Contains(joined, redactPinB) {
		t.Fatalf("nested pin missing from tokens: %v", tokens)
	}
	for _, token := range tokens {
		if token == "true" || token == "/dl" {
			t.Fatalf("non-pin token returned: %v", tokens)
		}
	}
}

func TestCertificatePinTokensIgnoresNonPins(t *testing.T) {
	c := baseConnection()
	c.Security.CertificateSHA256 = ""
	c.ProtocolOptions.Extra = map[string]string{
		"udp":     "true",
		"headers": `{"X-Test":"ok"}`,
	}
	if tokens := CertificatePinTokens(c); len(tokens) != 0 {
		t.Fatalf("CertificatePinTokens() = %v, want none", tokens)
	}
}
