package node

import (
	"errors"
	"strings"
	"testing"
)

func baseConnection() Connection {
	return Connection{
		Protocol: ProtocolVLESS,
		Server:   "edge.example.net",
		Port:     443,
		Credential: Credential{
			UUID:     "11111111-2222-3333-4444-555555555555",
			Username: "user-a",
			Password: "super-secret",
			Method:   "aes-128-gcm",
		},
		Transport: TransportOptions{
			Type:        TransportXHTTP,
			Host:        "cdn.example.net",
			Path:        "/xhttp",
			ServiceName: "svc",
			Mode:        "packet-up",
			Headers: []Header{
				{Name: "X-Custom", Value: "one"},
				{Name: "X-Other", Value: "two"},
			},
		},
		Security: SecurityOptions{
			Mode:        SecurityTLS,
			ServerName:  "edge.example.net",
			ALPN:        []string{"h2", "http/1.1"},
			Fingerprint: "chrome",
			Reality: &RealityOptions{
				PublicKey: "public-key",
				ShortID:   "abcd",
			},
		},
		ProtocolOptions: ProtocolOptions{
			Flow:        "xtls-rprx-vision",
			Encryption:  "none",
			Obfuscation: "none",
			UpMbps:      100,
			DownMbps:    200,
			Extra: map[string]string{
				"packet-encoding": "xudp",
				"spx":             "value",
			},
		},
		Extensions: Extensions{
			Format: "mihomo-yaml/v1",
			Data:   []byte(`{"udp":true}`),
		},
	}
}

func mustNew(t *testing.T, name string, c Connection) Node {
	t.Helper()
	n, err := New(name, c)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return n
}

func TestComputeIDIgnoresDisplayName(t *testing.T) {
	c := baseConnection()
	first, err := ComputeID(c)
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}
	second, err := ComputeID(c)
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}
	if first != second {
		t.Fatalf("ComputeID() not deterministic: %q != %q", first, second)
	}
	if len(first) != 64 {
		t.Fatalf("ComputeID() length = %d, want 64 hex chars", len(first))
	}

	a := mustNew(t, "Provider A — Tokyo", c)
	b := mustNew(t, "Renamed by user", c)
	if a.ID != b.ID {
		t.Fatalf("display name changed ID: %q != %q", a.ID, b.ID)
	}
}

func TestComputeIDStableAcrossEquivalentOrdering(t *testing.T) {
	first, err := ComputeID(baseConnection())
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}

	c := baseConnection()
	c.Transport.Headers = []Header{
		{Name: "x-other", Value: "two"},
		{Name: "X-CUSTOM", Value: "one"},
	}
	c.ProtocolOptions.Extra = map[string]string{
		"spx":             "value",
		"packet-encoding": "xudp",
	}
	second, err := ComputeID(c)
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}
	if first != second {
		t.Fatalf("equivalent ordering changed ID: %q != %q", first, second)
	}
}

func TestComputeIDPreservesALPNOrder(t *testing.T) {
	first, err := ComputeID(baseConnection())
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}
	c := baseConnection()
	c.Security.ALPN = []string{"http/1.1", "h2"}
	second, err := ComputeID(c)
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}
	if first == second {
		t.Fatalf("ALPN preference order did not change ID")
	}
}

func TestComputeIDPreservesProtocolExtraKeyCase(t *testing.T) {
	first := baseConnection()
	first.ProtocolOptions.Extra = map[string]string{"Packet-Encoding": "xudp"}
	second := baseConnection()
	second.ProtocolOptions.Extra = map[string]string{"packet-encoding": "xudp"}

	firstID, err := ComputeID(first)
	if err != nil {
		t.Fatalf("ComputeID(first) error = %v", err)
	}
	secondID, err := ComputeID(second)
	if err != nil {
		t.Fatalf("ComputeID(second) error = %v", err)
	}
	if firstID == secondID {
		t.Fatalf("case-sensitive option keys were merged into one identity")
	}
}

func TestComputeIDRejectsTrimmedExtraKeyCollision(t *testing.T) {
	c := baseConnection()
	c.ProtocolOptions.Extra = map[string]string{"spx": "value", " spx ": "value"}
	if _, err := ComputeID(c); err == nil {
		t.Fatalf("ComputeID() error = nil, want trimmed-key collision")
	}
}

func TestSourceMetadataIsNotIdentityBearing(t *testing.T) {
	c := baseConnection()
	a := mustNew(t, "Provider A", c)
	b := mustNew(t, "Provider B", c)
	b.Metadata = SourceMetadata{
		SubscriptionIDs: []string{"sub-1", "sub-2"},
		ImportedFrom:    "subscription",
	}
	if a.ID != b.ID {
		t.Fatalf("source metadata changed ID: %q != %q", a.ID, b.ID)
	}
}

func TestExtensionsValidation(t *testing.T) {
	c := baseConnection()
	c.Extensions = Extensions{Data: []byte("x")}
	if _, err := New("A", c); err == nil {
		t.Fatalf("New() error = nil, want missing extension format")
	}

	c = baseConnection()
	c.Extensions = Extensions{Format: "mihomo-yaml/v1", Data: make([]byte, MaxExtensionBytes+1)}
	if _, err := New("A", c); err == nil {
		t.Fatalf("New() error = nil, want oversized extension rejection")
	}
}

func TestRedactedIsDisplayOnly(t *testing.T) {
	n := mustNew(t, "Tokyo", baseConnection())
	if err := n.Redacted().Validate(); err == nil {
		t.Fatalf("Redacted().Validate() error = nil; redacted nodes must not be round-tripped as effective settings")
	}
}

func TestComputeIDCanonicalizesHosts(t *testing.T) {
	plain := baseConnection()
	plain.Transport.Host = ""
	plain.Security.ServerName = ""

	reference, err := ComputeID(plain)
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}

	upper := plain
	upper.Server = "EDGE.EXAMPLE.NET."
	if got, err := ComputeID(upper); err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	} else if got != reference {
		t.Fatalf("case/trailing dot changed ID: %q != %q", got, reference)
	}

	bracketed := plain
	bracketed.Server = "[2001:0db8:0000:0000:0000:0000:0000:0001]"
	expanded, err := ComputeID(bracketed)
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}
	compressed := plain
	compressed.Server = "2001:db8::1"
	if got, err := ComputeID(compressed); err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	} else if got != expanded {
		t.Fatalf("IPv6 spelling changed ID: %q != %q", got, expanded)
	}
}

func TestComputeIDChangesWithEffectiveSettings(t *testing.T) {
	reference, err := ComputeID(baseConnection())
	if err != nil {
		t.Fatalf("ComputeID() error = %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*Connection)
	}{
		{"server", func(c *Connection) { c.Server = "other.example.net" }},
		{"port", func(c *Connection) { c.Port = 8443 }},
		{"uuid", func(c *Connection) { c.Credential.UUID = "99999999-2222-3333-4444-555555555555" }},
		{"password", func(c *Connection) { c.Credential.Password = "other-secret" }},
		{"method", func(c *Connection) { c.Credential.Method = "chacha20-poly1305" }},
		{"transport", func(c *Connection) { c.Transport.Type = TransportTCP }},
		{"path", func(c *Connection) { c.Transport.Path = "/other" }},
		{"host header", func(c *Connection) { c.Transport.Host = "other-cdn.example.net" }},
		{"service name", func(c *Connection) { c.Transport.ServiceName = "other" }},
		{"xhttp mode", func(c *Connection) { c.Transport.Mode = "stream-up" }},
		{"header", func(c *Connection) { c.Transport.Headers[0].Value = "changed" }},
		{"security mode", func(c *Connection) { c.Security.Mode = SecurityReality }},
		{"sni", func(c *Connection) { c.Security.ServerName = "other-sni.example.net" }},
		{"alpn", func(c *Connection) { c.Security.ALPN = []string{"h2"} }},
		{"fingerprint", func(c *Connection) { c.Security.Fingerprint = "firefox" }},
		{"certificate pin", func(c *Connection) {
			c.Security.CertificateSHA256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		}},
		{"insecure", func(c *Connection) { c.Security.AllowInsecure = true }},
		{"reality public key", func(c *Connection) { c.Security.Reality.PublicKey = "other-key" }},
		{"reality short id", func(c *Connection) { c.Security.Reality.ShortID = "ffff" }},
		{"flow", func(c *Connection) { c.ProtocolOptions.Flow = "" }},
		{"protocol extra", func(c *Connection) { c.ProtocolOptions.Extra["spx"] = "other" }},
		{"extension format", func(c *Connection) { c.Extensions.Format = "mihomo-yaml/v2" }},
		{"extension payload", func(c *Connection) { c.Extensions.Data = []byte(`{"udp":false}`) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseConnection()
			tt.mutate(&c)
			got, err := ComputeID(c)
			if err != nil {
				t.Fatalf("ComputeID() error = %v", err)
			}
			if got == reference {
				t.Fatalf("%s change did not change ID", tt.name)
			}
		})
	}
}

func TestNewPreservesSecurityAndCredentials(t *testing.T) {
	c := baseConnection()
	n := mustNew(t, "Tokyo", c)

	if n.Name != "Tokyo" {
		t.Fatalf("Name = %q", n.Name)
	}
	if n.Credential.UUID != c.Credential.UUID || n.Credential.Password != c.Credential.Password {
		t.Fatalf("credentials not preserved: %+v", n.Credential)
	}
	if n.Security.ServerName != c.Security.ServerName {
		t.Fatalf("SNI not preserved: %q", n.Security.ServerName)
	}
	if got := strings.Join(n.Security.ALPN, ","); got != "h2,http/1.1" {
		t.Fatalf("ALPN not preserved: %q", got)
	}
	if n.Security.Reality == nil || n.Security.Reality.PublicKey != "public-key" {
		t.Fatalf("Reality options not preserved: %+v", n.Security.Reality)
	}
	if n.ProtocolOptions.Flow != "xtls-rprx-vision" {
		t.Fatalf("flow not preserved: %q", n.ProtocolOptions.Flow)
	}
	if string(n.Extensions.Data) != `{"udp":true}` {
		t.Fatalf("opaque extension not preserved: %q", n.Extensions.Data)
	}
}

func TestCloneIsDeepCopy(t *testing.T) {
	n := mustNew(t, "Tokyo", baseConnection())
	n.Metadata = SourceMetadata{SubscriptionIDs: []string{"sub-1"}, ImportedFrom: "subscription"}
	clone := n.Clone()

	clone.Name = "mutated"
	clone.Credential.Password = "changed"
	clone.Transport.Headers[0].Value = "changed"
	clone.Security.ALPN[0] = "changed"
	clone.Security.Reality.PublicKey = "changed"
	clone.ProtocolOptions.Extra["spx"] = "changed"
	clone.Extensions.Data[0] = 'X'
	clone.Metadata.SubscriptionIDs[0] = "changed"

	if n.Name != "Tokyo" {
		t.Fatalf("clone mutation changed original name")
	}
	if n.Credential.Password != "super-secret" {
		t.Fatalf("clone mutation changed original credentials")
	}
	if n.Transport.Headers[0].Value != "one" {
		t.Fatalf("clone mutation changed original headers")
	}
	if n.Security.ALPN[0] != "h2" {
		t.Fatalf("clone mutation changed original ALPN")
	}
	if n.Security.Reality.PublicKey != "public-key" {
		t.Fatalf("clone mutation changed original Reality options")
	}
	if n.ProtocolOptions.Extra["spx"] != "value" {
		t.Fatalf("clone mutation changed original protocol options")
	}
	if n.Extensions.Data[0] != '{' {
		t.Fatalf("clone mutation changed original extension payload")
	}
	if n.Metadata.SubscriptionIDs[0] != "sub-1" {
		t.Fatalf("clone mutation changed original source metadata")
	}
}

func TestRedactedRemovesSecretsButKeepsSecurityMetadata(t *testing.T) {
	n := mustNew(t, "Tokyo", baseConnection())
	r := n.Redacted()

	if r.Credential.UUID != "" || r.Credential.Password != "" || r.Credential.Username != "" {
		t.Fatalf("Redacted() leaked credentials: %+v", r.Credential)
	}
	if len(r.Extensions.Data) != 0 || r.Extensions.Format != "redacted" {
		t.Fatalf("Redacted() did not clear opaque payload: %+v", r.Extensions)
	}
	if len(r.ProtocolOptions.Extra) != 0 {
		for key, value := range r.ProtocolOptions.Extra {
			if sensitiveKey(key) && value != "<redacted>" {
				t.Fatalf("Redacted() did not redact sensitive option %q", key)
			}
		}
	}
	if r.Security.ServerName != "edge.example.net" || len(r.Security.ALPN) != 2 {
		t.Fatalf("Redacted() removed non-secret security metadata: %+v", r.Security)
	}
	if r.ID != n.ID || r.Name != n.Name {
		t.Fatalf("Redacted() changed identity/display fields")
	}
}

func TestValidateRejectsInvalidConnections(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Connection)
		field  string
	}{
		{"missing protocol", func(c *Connection) { c.Protocol = "" }, "protocol"},
		{"missing server", func(c *Connection) { c.Server = " " }, "server"},
		{"zero port", func(c *Connection) { c.Port = 0 }, "port"},
		{"missing transport", func(c *Connection) { c.Transport.Type = "" }, "transport.type"},
		{"unknown security", func(c *Connection) { c.Security.Mode = "unknown" }, "security.mode"},
		{"empty header name", func(c *Connection) { c.Transport.Headers = []Header{{Value: "x"}} }, "transport.headers[0].name"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseConnection()
			tt.mutate(&c)
			_, err := New("Tokyo", c)
			if err == nil {
				t.Fatalf("New() error = nil, want validation error")
			}
			var validation *ValidationError
			if !errors.As(err, &validation) {
				t.Fatalf("error type = %T, want *ValidationError", err)
			}
			if validation.Field != tt.field {
				t.Fatalf("Field = %q, want %q", validation.Field, tt.field)
			}
		})
	}
}

func TestValidateAcceptsValidNode(t *testing.T) {
	n := mustNew(t, "Tokyo", baseConnection())
	if err := n.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestSecurityWarningsSurfaceInsecureSettings(t *testing.T) {
	c := baseConnection()
	c.Security.AllowInsecure = true
	n := mustNew(t, "Tokyo", c)

	warnings := n.SecurityWarnings()
	if len(warnings) != 1 {
		t.Fatalf("SecurityWarnings() = %v, want one warning", warnings)
	}
	if !strings.Contains(warnings[0], "verification disabled") {
		t.Fatalf("warning = %q", warnings[0])
	}

	c = baseConnection()
	c.Security.Mode = SecurityNone
	n = mustNew(t, "Tokyo", c)
	if warnings := n.SecurityWarnings(); len(warnings) == 0 {
		t.Fatalf("SecurityWarnings() = nil, want warning for TLS fields with security=none")
	}
}

func TestDedupAcrossSourcesIgnoresNamesAndMetadata(t *testing.T) {
	connection := baseConnection()

	first := mustNew(t, "Provider A — Tokyo", connection)
	first.Metadata = SourceMetadata{
		SubscriptionIDs: []string{"sub-provider-a"},
		ImportedFrom:    "subscription",
	}
	second := mustNew(t, "Provider B — Tokyo", connection)
	second.Metadata = SourceMetadata{
		SubscriptionIDs: []string{"sub-provider-b", "sub-extra"},
		ImportedFrom:    "subscription",
	}

	if first.Name == second.Name {
		t.Fatalf("test requires different display names")
	}
	if first.ID != second.ID {
		t.Fatalf("same effective connection deduplicated to different IDs: %q != %q", first.ID, second.ID)
	}
	canonical, err := Canonical(connection)
	if err != nil {
		t.Fatalf("Canonical() error = %v", err)
	}
	for _, forbidden := range []string{"Provider A", "Provider B", "sub-provider", "subscription"} {
		if strings.Contains(string(canonical), forbidden) {
			t.Fatalf("canonical identity contains source metadata %q: %s", forbidden, canonical)
		}
	}
}
