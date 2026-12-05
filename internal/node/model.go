// Package node defines Kurcl's core-neutral node domain model.
//
// Nodes carry only connection-relevant, normalized data. Backend-specific or
// source-specific data that cannot yet be mapped to a typed field belongs in
// Extensions and must be preserved verbatim. Display names and subscription
// metadata are deliberately excluded from stable node identity.
package node

import (
	"fmt"
	"strings"
)

// ID is a deterministic stable node identifier derived from effective
// connection settings. It is safe to use as a core proxy name.
type ID string

// Protocol identifies a normalized proxy protocol.
type Protocol string

const (
	ProtocolVLESS       Protocol = "vless"
	ProtocolVMess       Protocol = "vmess"
	ProtocolTrojan      Protocol = "trojan"
	ProtocolHysteria2   Protocol = "hysteria2"
	ProtocolShadowsocks Protocol = "shadowsocks"
	ProtocolTUIC        Protocol = "tuic"
)

// Transport identifies the proxy transport layer.
type Transport string

const (
	TransportTCP       Transport = "tcp"
	TransportWebSocket Transport = "ws"
	TransportGRPC      Transport = "grpc"
	TransportHTTP      Transport = "http"
	TransportH2        Transport = "h2"
	TransportXHTTP     Transport = "xhttp"
	TransportQUIC      Transport = "quic"
	TransportKCP       Transport = "kcp"
)

// SecurityMode identifies the transport security layer.
type SecurityMode string

const (
	SecurityNone    SecurityMode = "none"
	SecurityTLS     SecurityMode = "tls"
	SecurityReality SecurityMode = "reality"
)

// Credential holds protocol credentials. Fields are protocol-dependent; a
// field is empty when it does not apply. Values are never exposed by Redacted.
type Credential struct {
	UUID     string
	Username string
	Password string
	Method   string // e.g. Shadowsocks cipher
}

// Header is an ordered transport/HTTP header. Order is not identity-bearing.
type Header struct {
	Name  string
	Value string
}

// RealityOptions carries REALITY security parameters.
type RealityOptions struct {
	PublicKey string
	ShortID   string
}

// TransportOptions carries normalized transport settings.
type TransportOptions struct {
	Type        Transport
	Host        string
	Path        string
	ServiceName string
	Mode        string // e.g. XHTTP/GRPC mode
	Headers     []Header
}

// SecurityOptions carries normalized security settings. Insecure is an explicit
// provider choice and is surfaced as a warning, never silently enabled.
type SecurityOptions struct {
	Mode          SecurityMode
	ServerName    string
	ALPN          []string
	Fingerprint   string
	AllowInsecure bool
	Reality       *RealityOptions
}

// ProtocolOptions carries typed, protocol-specific settings that affect
// connectivity. Extra is for additional normalized key/value options and is
// preserved in identity.
type ProtocolOptions struct {
	Flow        string
	Encryption  string
	Obfuscation string
	UpMbps      int
	DownMbps    int
	Extra       map[string]string
}

// Extensions is an explicitly opaque payload for source-specific fields that
// are not yet mapped. It is preserved byte-for-byte and included in identity
// because it may carry connectivity-affecting options.
type Extensions struct {
	Format string
	Data   []byte
}

// Connection is the effective, core-neutral connection definition. It is the
// sole input to stable node identity.
type Connection struct {
	Protocol        Protocol
	Server          string
	Port            uint16
	Credential      Credential
	Transport       TransportOptions
	Security        SecurityOptions
	ProtocolOptions ProtocolOptions
	Extensions      Extensions
}

// Node is a displayable node with a stable identity.
type Node struct {
	ID      ID
	Name    string
	Enabled bool
	Connection
}

// New validates a connection and creates a node with its canonical stable ID.
func New(name string, c Connection) (Node, error) {
	if err := ValidateConnection(c); err != nil {
		return Node{}, err
	}
	id, err := ComputeID(c)
	if err != nil {
		return Node{}, err
	}
	return Node{ID: id, Name: name, Enabled: true, Connection: c.Clone()}, nil
}

// Validate verifies the node and that its ID matches the effective settings.
func (n Node) Validate() error {
	if err := ValidateConnection(n.Connection); err != nil {
		return err
	}
	if n.ID == "" {
		return &ValidationError{Field: "id", Issue: "must not be empty"}
	}
	want, err := ComputeID(n.Connection)
	if err != nil {
		return err
	}
	if n.ID != want {
		return &ValidationError{Field: "id", Issue: "does not match canonical connection settings"}
	}
	return nil
}

// ValidateConnection checks required structural fields. Protocol-specific
// credential completeness is validated by parsers and adapters.
func ValidateConnection(c Connection) error {
	if strings.TrimSpace(string(c.Protocol)) == "" {
		return &ValidationError{Field: "protocol", Issue: "must not be empty"}
	}
	if strings.TrimSpace(c.Server) == "" {
		return &ValidationError{Field: "server", Issue: "must not be empty"}
	}
	if c.Port == 0 {
		return &ValidationError{Field: "port", Issue: "must be between 1 and 65535"}
	}
	if strings.TrimSpace(string(c.Transport.Type)) == "" {
		return &ValidationError{Field: "transport.type", Issue: "must not be empty"}
	}
	switch c.Security.Mode {
	case SecurityNone, SecurityTLS, SecurityReality:
	case "":
		return &ValidationError{Field: "security.mode", Issue: "must not be empty"}
	default:
		return &ValidationError{Field: "security.mode", Issue: fmt.Sprintf("unsupported mode %q", c.Security.Mode)}
	}
	for i, h := range c.Transport.Headers {
		if strings.TrimSpace(h.Name) == "" {
			return &ValidationError{Field: fmt.Sprintf("transport.headers[%d].name", i), Issue: "must not be empty"}
		}
	}
	return nil
}

// Clone returns a deep copy safe for mutation by the caller.
func (n Node) Clone() Node {
	n.Connection = n.Connection.Clone()
	return n
}

// Clone returns a deep copy of a connection.
func (c Connection) Clone() Connection {
	c.Transport.Headers = append([]Header(nil), c.Transport.Headers...)
	c.Security.ALPN = append([]string(nil), c.Security.ALPN...)
	if c.Security.Reality != nil {
		reality := *c.Security.Reality
		c.Security.Reality = &reality
	}
	if c.ProtocolOptions.Extra != nil {
		extra := make(map[string]string, len(c.ProtocolOptions.Extra))
		for k, v := range c.ProtocolOptions.Extra {
			extra[k] = v
		}
		c.ProtocolOptions.Extra = extra
	}
	c.Extensions.Data = append([]byte(nil), c.Extensions.Data...)
	return c
}

// Redacted returns a copy safe for logs, CLI output and default RPC responses.
// Security metadata is retained; credentials and opaque payloads are removed.
func (n Node) Redacted() Node {
	n = n.Clone()
	n.Credential = Credential{}
	n.Extensions = Extensions{Format: "redacted"}
	n.ProtocolOptions.Extra = nil
	return n
}

// SecurityWarnings reports explicit insecure or ignored security settings.
// Empty means no warning; it does not prove the configuration is secure.
func (n Node) SecurityWarnings() []string {
	var warnings []string
	security := n.Security
	if security.AllowInsecure {
		warnings = append(warnings, "TLS certificate verification disabled (allow_insecure)")
	}
	if security.Mode == SecurityNone {
		if security.ServerName != "" || len(security.ALPN) > 0 || security.Fingerprint != "" ||
			security.Reality != nil || security.AllowInsecure {
			warnings = append(warnings, "TLS settings present but security mode is none; settings are preserved but will not be applied")
		}
	}
	if security.Mode == SecurityReality && (security.Reality == nil || security.Reality.PublicKey == "") {
		warnings = append(warnings, "REALITY mode selected without a public key")
	}
	return warnings
}
