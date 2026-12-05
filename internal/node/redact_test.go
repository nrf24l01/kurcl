package node

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	seedUUID       = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	seedPassword   = "SEED-PASSWORD-0123456789"
	seedAuth       = "Bearer SEED-AUTHORIZATION-TOKEN-0123456789"
	seedProxyAuth  = "Basic SEED-PROXY-AUTH-0123456789"
	seedCookie     = "session=SEED-COOKIE-0123456789"
	seedCustom     = "Bearer SEED-CUSTOM-HEADER-0123456789"
	seedPathToken  = "SEED-PATH-TOKEN-0123456789abcdef"
	seedObfs       = "SEED-OBFS-PASSWORD-0123456789"
	seedPrivateKey = "SEED-PRIVATE-KEY-0123456789"
	seedExtension  = "SEED-EXTENSION-PAYLOAD-0123456789"
)

func secretConnection() Connection {
	c := baseConnection()
	c.Credential = Credential{
		UUID:     seedUUID,
		Username: "user-" + seedPassword,
		Password: seedPassword,
		Method:   "aes-128-gcm",
	}
	c.Transport.Type = TransportWebSocket
	c.Transport.Path = "/ws?token=" + seedPathToken
	c.Transport.Headers = []Header{
		{Name: "Authorization", Value: seedAuth},
		{Name: "aUtHoRiZaTiOn", Value: "second " + seedAuth},
		{Name: "Proxy-Authorization", Value: seedProxyAuth},
		{Name: "Cookie", Value: seedCookie},
		{Name: "X-Custom", Value: seedCustom},
		{Name: "X-Trace", Value: "trace-123"},
	}
	c.ProtocolOptions.Extra = map[string]string{
		"obfs-password":   seedObfs,
		"private-key":     seedPrivateKey,
		"udp":             "true",
		"packet-encoding": "xudp",
	}
	c.Extensions = Extensions{Format: "mihomo-yaml/v1", Data: []byte(`{"secret":"` + seedExtension + `"}`)}
	return c
}

func TestRedactedJSONContainsNoSeededSecrets(t *testing.T) {
	n := mustNew(t, "Tokyo", secretConnection())
	originalID := n.ID
	originalPath := n.Transport.Path
	originalHeaders := append([]Header(nil), n.Transport.Headers...)

	redacted := n.Redacted()
	encoded, err := json.Marshal(redacted)
	if err != nil {
		t.Fatalf("json.Marshal(redacted) error = %v", err)
	}
	document := string(encoded)

	for _, secret := range []string{
		seedUUID, seedPassword, seedAuth, seedProxyAuth, seedCookie, seedCustom,
		seedPathToken, seedObfs, seedPrivateKey, seedExtension,
	} {
		if strings.Contains(document, secret) {
			t.Fatalf("redacted JSON leaked %q: %s", secret, document)
		}
	}
	if strings.Contains(document, "Bearer") || strings.Contains(document, "Basic ") {
		t.Fatalf("redacted JSON retained an auth scheme prefix: %s", document)
	}

	// The original node and its identity must be untouched.
	if n.ID != originalID {
		t.Fatalf("original ID changed: %q -> %q", originalID, n.ID)
	}
	if err := n.Validate(); err != nil {
		t.Fatalf("original node no longer validates: %v", err)
	}
	if n.Credential.Password != seedPassword || n.Transport.Path != originalPath {
		t.Fatalf("original credentials/path mutated")
	}
	if len(n.Transport.Headers) != len(originalHeaders) || n.Transport.Headers[0].Value != seedAuth {
		t.Fatalf("original headers mutated")
	}
	if string(n.Extensions.Data) != `{"secret":"`+seedExtension+`"}` {
		t.Fatalf("original extensions mutated")
	}
	if redacted.ID != originalID {
		t.Fatalf("redacted ID = %q, want original %q", redacted.ID, originalID)
	}
	if err := redacted.Validate(); err == nil {
		t.Fatalf("redacted display view unexpectedly validates as effective settings")
	}
}

func TestRedactedPreservesUsefulNonSecretFields(t *testing.T) {
	c := secretConnection()
	c.Transport.Path = "/api/v1/stream"
	c.Transport.Host = "cdn.example.net"
	c.Transport.Mode = "stream-up"
	c.Transport.ServiceName = "grpc-svc"
	c.ProtocolOptions.Flow = "xtls-rprx-vision"
	c.ProtocolOptions.Extra = map[string]string{
		"udp":             "true",
		"packet-encoding": "xudp",
	}
	redacted := mustNew(t, "Tokyo", c).Redacted()

	if redacted.Server != c.Server || redacted.Port != c.Port {
		t.Fatalf("server/port not preserved: %+v", redacted.Connection)
	}
	if redacted.Protocol != c.Protocol || redacted.Transport.Type != c.Transport.Type {
		t.Fatalf("protocol/transport not preserved: %+v", redacted.Connection)
	}
	if redacted.Transport.Host != "cdn.example.net" || redacted.Transport.Mode != "stream-up" ||
		redacted.Transport.ServiceName != "grpc-svc" {
		t.Fatalf("non-secret transport metadata not preserved: %+v", redacted.Transport)
	}
	if redacted.Transport.Path != "/api/v1/stream" {
		t.Fatalf("non-secret path not preserved: %q", redacted.Transport.Path)
	}
	if redacted.Security.ServerName != c.Security.ServerName || len(redacted.Security.ALPN) != len(c.Security.ALPN) {
		t.Fatalf("non-secret security metadata not preserved: %+v", redacted.Security)
	}
	if redacted.ProtocolOptions.Flow != "xtls-rprx-vision" {
		t.Fatalf("flow not preserved: %q", redacted.ProtocolOptions.Flow)
	}
	if redacted.ProtocolOptions.Extra["udp"] != "true" ||
		redacted.ProtocolOptions.Extra["packet-encoding"] != "xudp" {
		t.Fatalf("non-secret protocol options not preserved: %+v", redacted.ProtocolOptions.Extra)
	}
	if redacted.Transport.Headers[5].Name != "X-Trace" || redacted.Transport.Headers[5].Value != "trace-123" {
		t.Fatalf("non-secret header not preserved: %+v", redacted.Transport.Headers[5])
	}
}

func TestRedactedSensitiveHeadersUseFullValueRedaction(t *testing.T) {
	n := mustNew(t, "Tokyo", secretConnection())
	redacted := n.Redacted()

	seen := 0
	for _, header := range redacted.Transport.Headers {
		switch strings.ToLower(header.Name) {
		case "authorization", "proxy-authorization", "cookie":
			seen++
			if header.Value != "<redacted>" {
				t.Fatalf("%s value = %q, want full-value <redacted>", header.Name, header.Value)
			}
		case "x-custom":
			if header.Value != "<redacted>" {
				t.Fatalf("embedded bearer value = %q, want <redacted>", header.Value)
			}
		}
	}
	if seen != 4 {
		t.Fatalf("sensitive header count = %d, want 4", seen)
	}
}

func TestRedactTransportPathPolicy(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		want    string
		changed bool
	}{
		{"empty", "", "", false},
		{"simple", "/api/v1", "/api/v1", false},
		{"query always redacted", "/api?x=1", "<redacted-path>", true},
		{"fragment redacted", "/api#frag", "<redacted-path>", true},
		{"token marker", "/ws/token=abc", "<redacted-path>", true},
		{"secret marker", "/ws/secret", "<redacted-path>", true},
		{"long token segment", "/ws/0123456789abcdefghijklmnop", "<redacted-path>", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed := RedactTransportPath(tt.path)
			if got != tt.want || changed != tt.changed {
				t.Fatalf("RedactTransportPath(%q) = (%q,%v), want (%q,%v)", tt.path, got, changed, tt.want, tt.changed)
			}
		})
	}
}

func TestRedactedOmitsOpaqueExtensions(t *testing.T) {
	redacted := mustNew(t, "Tokyo", secretConnection()).Redacted()
	if len(redacted.Extensions.Data) != 0 {
		t.Fatalf("opaque extensions retained in redacted view")
	}
	if redacted.Extensions.Format != "redacted" {
		t.Fatalf("extension format = %q, want redacted", redacted.Extensions.Format)
	}
}

func TestRedactedDoesNotMutateOriginalExtensionsOrOptions(t *testing.T) {
	n := mustNew(t, "Tokyo", secretConnection())
	redacted := n.Redacted()
	if len(redacted.ProtocolOptions.Extra) > 0 {
		redacted.ProtocolOptions.Extra["udp"] = "false"
	}
	redacted.Transport.Headers[0].Name = "mutated"
	if n.ProtocolOptions.Extra["udp"] != "true" {
		t.Fatalf("mutating redacted options changed the original")
	}
	if n.Transport.Headers[0].Name != "Authorization" {
		t.Fatalf("mutating redacted headers changed the original")
	}
}
