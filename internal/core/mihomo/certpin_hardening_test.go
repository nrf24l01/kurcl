package mihomo

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

const (
	renderPinLower = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	renderPinColon = "01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF"
	renderPinOther = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

func vlessWithXHTTPExtra(t *testing.T, extra map[string]string) node.Node {
	t.Helper()
	n, err := node.New("xhttp", node.Connection{
		Protocol:   node.ProtocolVLESS,
		Server:     "203.0.113.90",
		Port:       443,
		Credential: node.Credential{UUID: "11111111-2222-3333-4444-919191919191"},
		Transport:  node.TransportOptions{Type: node.TransportXHTTP, Path: "/x", Host: "example.net", Mode: "stream-up"},
		Security:   node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.net"},
		ProtocolOptions: node.ProtocolOptions{
			Extra: extra,
		},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func TestXHTTPDownloadSettingsEmptyPinRejected(t *testing.T) {
	for _, fingerprint := range []string{`""`, `"   "`, `"\t"`} {
		n := vlessWithXHTTPExtra(t, map[string]string{
			"xhttp.download-settings": `{"path":"/dl","fingerprint":` + fingerprint + `}`,
		})
		result := supportNode(n)
		if result.Supported {
			t.Fatalf("download-settings.fingerprint=%s was accepted as no pin", fingerprint)
		}
		if !strings.Contains(result.Reason, "fingerprint") {
			t.Fatalf("download-settings empty pin reason is not actionable: %q", result.Reason)
		}
	}
}

func TestXHTTPDownloadSettingsDuplicatePinRejected(t *testing.T) {
	n := vlessWithXHTTPExtra(t, map[string]string{
		"xhttp.download-settings": `{"fingerprint":"` + renderPinLower + `","fingerprint":"` + renderPinOther + `"}`,
	})
	result := supportNode(n)
	if result.Supported {
		t.Fatalf("duplicate download-settings.fingerprint keys were accepted")
	}
	if !strings.Contains(strings.ToLower(result.Reason), "duplicate") {
		t.Fatalf("duplicate pin reason is not actionable: %q", result.Reason)
	}
}

func TestCertificatePinRenderedNormalized(t *testing.T) {
	conn := node.Connection{
		Protocol:   node.ProtocolHysteria2,
		Server:     "203.0.113.91",
		Port:       443,
		Credential: node.Credential{Password: "pw"},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security: node.SecurityOptions{
			Mode:              node.SecurityTLS,
			ServerName:        "example.net",
			CertificateSHA256: renderPinColon,
		},
	}
	n, err := node.New("colon pin", conn)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	proxy := mustBuild(t, n)
	if proxy["fingerprint"] != renderPinLower {
		t.Fatalf("fingerprint = %v, want the normalized lowercase pin", proxy["fingerprint"])
	}
}

func TestRedactorScrubsCertificatePins(t *testing.T) {
	typed := certPinNode(t, node.ProtocolHysteria2)
	conn := typed.Connection
	conn.Security.CertificateSHA256 = renderPinLower
	nested := vlessWithXHTTPExtra(t, map[string]string{
		"xhttp.download-settings": `{"path":"/dl","fingerprint":"` + renderPinColon + `"}`,
	})
	nestedNode, err := node.New("nested", nested.Connection)
	if err != nil {
		t.Fatalf("node.New(nested) error = %v", err)
	}
	redact := newRedactor([]node.Node{typed, nestedNode})
	// The nested pin is stored colon-separated/uppercase but rendered as the
	// canonical lowercase form; both representations must be scrubbed.
	for _, pin := range []string{renderPinLower, renderPinColon} {
		if got := redact("line " + pin + " end"); strings.Contains(strings.ToLower(got), strings.ToLower(pin)) {
			t.Fatalf("redactor did not scrub pin %q: %q", pin, got)
		}
	}
	if got := redact("unrelated text"); got != "unrelated text" {
		t.Fatalf("redactor altered unrelated text: %q", got)
	}
}
