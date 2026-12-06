package rpc

import (
	"encoding/json"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

// Synthetic, non-user diagnostic pins. They must never appear in the serialized
// NodeDetail response, including inside nested opaque JSON options.
const (
	protoJSONTypedPin  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	protoJSONNestedPin = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

// TestNodeDetailProtoJSONRedactsNestedPins verifies the real NodeDetail
// converter (and its centralized node.Redacted policy) does not expose a
// certificate pin in the proto JSON response, while preserving non-secret
// nested transport fields. It intentionally uses synthetic pins only.
func TestNodeDetailProtoJSONRedactsNestedPins(t *testing.T) {
	downloadSettings := `{"path":"/dl","host":"dl.example.net","mode":"stream-up",` +
		`"fingerprint":"` + protoJSONNestedPin + `","client-fingerprint":"chrome",` +
		`"reality-opts":{"public-key":"PUBLIC-KEY-VALUE","short-id":"abcd"},` +
		`"headers":{"X-Test":"ok","Authorization":"Bearer nested-secret"}}`
	n, err := node.New("Tokyo", node.Connection{
		Protocol: node.ProtocolVLESS,
		Server:   "tokyo.example.net",
		Port:     443,
		Credential: node.Credential{
			UUID: "synthetic-uuid-not-a-secret-for-projection-test",
		},
		Transport: node.TransportOptions{
			Type: node.TransportXHTTP,
			Host: "cdn.example.net",
			Path: "/x",
			Mode: "auto",
		},
		Security: node.SecurityOptions{
			Mode:              node.SecurityTLS,
			ServerName:        "tokyo.example.net",
			Fingerprint:       "chrome",
			CertificateSHA256: protoJSONTypedPin,
		},
		ProtocolOptions: node.ProtocolOptions{
			Flow: "xtls-rprx-vision",
			Extra: map[string]string{
				"xhttp.download-settings": downloadSettings,
				"udp":                     "true",
			},
		},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	// The original node must remain intact for identity/use; redaction happens
	// on the response copy only.
	original := n.ProtocolOptions.Extra["xhttp.download-settings"]

	detail := nodeDetailToProto(contract.Node{Node: n})
	encoded, err := protojson.Marshal(detail)
	if err != nil {
		t.Fatalf("protojson.Marshal(NodeDetail) error = %v", err)
	}
	document := string(encoded)

	for _, secret := range []string{protoJSONTypedPin, protoJSONNestedPin, "nested-secret"} {
		if strings.Contains(document, secret) {
			t.Fatalf("NodeDetail proto JSON leaked %q: %s", secret, document)
		}
	}
	if n.ProtocolOptions.Extra["xhttp.download-settings"] != original {
		t.Fatal("converter mutated the original node's nested options")
	}

	// Non-secret transport metadata must survive the redaction. The opaque
	// option value is JSON, so inspect it semantically instead of by substring.
	var optionValue string
	for _, option := range detail.GetConnection().GetProtocolOptions() {
		if option.GetKey() == "xhttp.download-settings" {
			optionValue = option.GetValue()
		}
	}
	if optionValue == "" {
		t.Fatal("NodeDetail proto dropped xhttp.download-settings")
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(optionValue), &decoded); err != nil {
		t.Fatalf("decode redacted xhttp.download-settings: %v", err)
	}
	wantFields := map[string]string{
		"path":               "/dl",
		"host":               "dl.example.net",
		"mode":               "stream-up",
		"client-fingerprint": "chrome",
		"fingerprint":        "<redacted>",
	}
	for key, want := range wantFields {
		if got, _ := decoded[key].(string); got != want {
			t.Fatalf("redacted download-settings[%q] = %q, want %q (%s)", key, got, want, optionValue)
		}
	}
	headers, _ := decoded["headers"].(map[string]any)
	if got, _ := headers["X-Test"].(string); got != "ok" {
		t.Fatalf("non-secret header dropped: %s", optionValue)
	}
	if got, _ := headers["Authorization"].(string); got != "<redacted>" {
		t.Fatalf("authorization header not redacted: %s", optionValue)
	}
	reality, _ := decoded["reality-opts"].(map[string]any)
	if got, _ := reality["public-key"].(string); got != "PUBLIC-KEY-VALUE" {
		t.Fatalf("REALITY public key (non-secret) dropped: %s", optionValue)
	}
	if len(detail.GetConnection().GetProtocolOptions()) == 0 {
		t.Fatal("NodeDetail proto has no protocol options")
	}
}
