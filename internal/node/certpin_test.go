package node

import (
	"strings"
	"testing"
)

const (
	pinA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	pinB = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
)

func TestNormalizeCertificateSHA256(t *testing.T) {
	colonUpper := "01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF"
	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"empty", "", "", false},
		{"lower hex", pinA, pinA, false},
		{"upper hex", strings.ToUpper(pinA), pinA, false},
		{"colon separated upper", colonUpper, pinA, false},
		{"surrounding space", "  " + pinA + "\n", pinA, false},
		{"too short", pinA[:63], "", true},
		{"too long", pinA + "0", "", true},
		{"non hex", pinA[:63] + "g", "", true},
		{"internal space", pinA[:32] + " " + pinA[32:], "", true},
		{"dash separator", pinA[:2] + "-" + pinA[2:], "", true},
		{"browser name", "chrome", "", true},
		{"sha256 prefix", "sha256:" + pinA, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeCertificateSHA256(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeCertificateSHA256(%q) error = nil, want rejection", tc.input)
				}
				var validation *ValidationError
				if !asValidationError(err, &validation) || validation.Field != "security.certificate_sha256" {
					t.Fatalf("error = %v, want security.certificate_sha256 validation error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeCertificateSHA256(%q) error = %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeCertificateSHA256(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func asValidationError(err error, target **ValidationError) bool {
	validation, ok := err.(*ValidationError)
	if ok {
		*target = validation
	}
	return ok
}

func TestUnpinnedNodeIDsAreUnchanged(t *testing.T) {
	// Literal vectors captured from the pre-pin canonical format. An empty
	// CertificateSHA256 must not change existing stable IDs.
	vectors := map[string]struct {
		conn Connection
		id   ID
	}{
		"trojan": {
			conn: Connection{
				Protocol:   ProtocolTrojan,
				Server:     "trojan.example.net",
				Port:       443,
				Credential: Credential{Password: "fixture-password"},
				Transport:  TransportOptions{Type: TransportTCP},
				Security:   SecurityOptions{Mode: SecurityTLS, ServerName: "trojan.example.net"},
			},
			id: "cbf214045d098480bd3b1cbc3f35894846df745edd837166c5fa28c672f52194",
		},
		"hysteria2": {
			conn: Connection{
				Protocol:   ProtocolHysteria2,
				Server:     "hy2.example.net",
				Port:       443,
				Credential: Credential{Password: "fixture-password"},
				Transport:  TransportOptions{Type: TransportTCP},
				Security:   SecurityOptions{Mode: SecurityTLS, ServerName: "hy2.example.net", ALPN: []string{"h3"}},
				ProtocolOptions: ProtocolOptions{
					Obfuscation: "salamander",
					Extra:       map[string]string{"obfs-password": "fixture-obfs"},
				},
			},
			id: "43116997913819550e3fa5ba6bed4f82c5481423c5fd0603ce46d22192de699b",
		},
		"vless": {
			conn: Connection{
				Protocol:   ProtocolVLESS,
				Server:     "vless.example.net",
				Port:       443,
				Credential: Credential{UUID: "11111111-2222-3333-4444-555555555555"},
				Transport:  TransportOptions{Type: TransportXHTTP, Path: "/x", Host: "vless.example.net", Mode: "stream-one"},
				Security:   SecurityOptions{Mode: SecurityTLS, ServerName: "vless.example.net", Fingerprint: "chrome", ALPN: []string{"h2"}},
			},
			id: "72f9fa07e843fa909af44a210da5ed48fb94f992f51a9782a52cbc57248c040f",
		},
	}
	for name, vector := range vectors {
		got, err := ComputeID(vector.conn)
		if err != nil {
			t.Fatalf("%s: ComputeID() error = %v", name, err)
		}
		if got != vector.id {
			t.Fatalf("%s: ComputeID() = %s, want unchanged %s", name, got, vector.id)
		}
	}
}

func TestCertificatePinIdentity(t *testing.T) {
	base := Connection{
		Protocol:   ProtocolHysteria2,
		Server:     "hy2.example.net",
		Port:       443,
		Credential: Credential{Password: "fixture-password"},
		Transport:  TransportOptions{Type: TransportTCP},
		Security:   SecurityOptions{Mode: SecurityTLS, ServerName: "hy2.example.net", ALPN: []string{"h3"}},
	}
	unpinned, err := ComputeID(base)
	if err != nil {
		t.Fatalf("unpinned ComputeID() error = %v", err)
	}

	withA := base.Clone()
	withA.Security.CertificateSHA256 = pinA
	idA, err := ComputeID(withA)
	if err != nil {
		t.Fatalf("pinned ComputeID() error = %v", err)
	}
	if idA == unpinned {
		t.Fatalf("non-empty pin must change the node ID")
	}

	colonVariant := base.Clone()
	colonVariant.Security.CertificateSHA256 = "01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF"
	idColon, err := ComputeID(colonVariant)
	if err != nil {
		t.Fatalf("colon variant ComputeID() error = %v", err)
	}
	if idColon != idA {
		t.Fatalf("colon/case variant changed the ID: %s != %s", idColon, idA)
	}

	withB := base.Clone()
	withB.Security.CertificateSHA256 = pinB
	idB, err := ComputeID(withB)
	if err != nil {
		t.Fatalf("pin B ComputeID() error = %v", err)
	}
	if idB == idA {
		t.Fatalf("different pins must produce different IDs")
	}

	raw, err := Canonical(withA)
	if err != nil {
		t.Fatalf("Canonical() error = %v", err)
	}
	if !strings.Contains(string(raw), `"certificate_sha256":"`+pinA+`"`) {
		t.Fatalf("canonical JSON does not carry the normalized pin: %s", raw)
	}
	rawUnpinned, err := Canonical(base)
	if err != nil {
		t.Fatalf("Canonical(unpinned) error = %v", err)
	}
	if strings.Contains(string(rawUnpinned), "certificate_sha256") {
		t.Fatalf("empty pin must be omitted from canonical JSON: %s", rawUnpinned)
	}
}

func TestCertificatePinValidationRejectsMalformed(t *testing.T) {
	conn := Connection{
		Protocol:   ProtocolHysteria2,
		Server:     "hy2.example.net",
		Port:       443,
		Credential: Credential{Password: "fixture-password"},
		Transport:  TransportOptions{Type: TransportTCP},
		Security:   SecurityOptions{Mode: SecurityTLS, ServerName: "hy2.example.net", CertificateSHA256: "deadbeef"},
	}
	if _, err := New("bad pin", conn); err == nil {
		t.Fatalf("New() accepted a malformed certificate pin")
	} else if !strings.Contains(err.Error(), "security.certificate_sha256") {
		t.Fatalf("error = %v, want security.certificate_sha256", err)
	}
}

func TestCertificatePinCloneAndRedaction(t *testing.T) {
	conn := Connection{
		Protocol:   ProtocolHysteria2,
		Server:     "hy2.example.net",
		Port:       443,
		Credential: Credential{Password: "fixture-password"},
		Transport:  TransportOptions{Type: TransportTCP},
		Security: SecurityOptions{
			Mode:              SecurityTLS,
			ServerName:        "hy2.example.net",
			Fingerprint:       "chrome",
			CertificateSHA256: pinA,
		},
	}
	n, err := New("hy2", conn)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	clone := n.Clone()
	clone.Security.CertificateSHA256 = pinB
	if n.Security.CertificateSHA256 != pinA {
		t.Fatalf("Clone() shared the pin value: %q", n.Security.CertificateSHA256)
	}

	redacted := n.Redacted()
	if redacted.Security.CertificateSHA256 != redactedValue {
		t.Fatalf("Redacted pin = %q, want %q", redacted.Security.CertificateSHA256, redactedValue)
	}
	if redacted.Security.Fingerprint != "chrome" {
		t.Fatalf("Redacted browser fingerprint = %q, want preserved", redacted.Security.Fingerprint)
	}
	if n.Security.CertificateSHA256 != pinA {
		t.Fatalf("Redacted() mutated the original pin")
	}
}

func TestSecurityNoneWarnsAboutCertificatePin(t *testing.T) {
	conn := Connection{
		Protocol:   ProtocolHysteria2,
		Server:     "hy2.example.net",
		Port:       443,
		Credential: Credential{Password: "fixture-password"},
		Transport:  TransportOptions{Type: TransportTCP},
		Security:   SecurityOptions{Mode: SecurityNone, CertificateSHA256: pinA},
	}
	n, err := New("none pin", conn)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	warnings := n.SecurityWarnings()
	if len(warnings) == 0 {
		t.Fatalf("SecurityWarnings() = empty, want a warning for a pin under security mode none")
	}
}
