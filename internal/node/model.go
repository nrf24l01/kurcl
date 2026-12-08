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

// MaxExtensionBytes bounds an opaque extension payload. Imported content is
// untrusted; oversized payloads are rejected rather than stored.
const MaxExtensionBytes = 64 * 1024

// Protocol identifies a normalized proxy protocol.
type Protocol string

const (
	ProtocolVLESS        Protocol = "vless"
	ProtocolVMess        Protocol = "vmess"
	ProtocolTrojan       Protocol = "trojan"
	ProtocolHysteria2    Protocol = "hysteria2"
	ProtocolShadowsocks  Protocol = "shadowsocks"
	ProtocolTUIC         Protocol = "tuic"
	ProtocolAnyTLS       Protocol = "anytls"
	ProtocolMieru        Protocol = "mieru"
	ProtocolSudoku       Protocol = "sudoku"
	ProtocolSnell        Protocol = "snell"
	ProtocolShadowsocksR Protocol = "shadowsocksr"
	ProtocolHysteria     Protocol = "hysteria"
	ProtocolShadowQUIC   Protocol = "shadowquic"
	ProtocolWireGuard    Protocol = "wireguard"
	ProtocolMASQUE       Protocol = "masque"
	ProtocolOpenVPN      Protocol = "openvpn"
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
//
// Fingerprint is a browser TLS/ClientHello identity (Mihomo client-fingerprint).
// CertificateSHA256 is a certificate pin (Mihomo fingerprint) and is unrelated:
// it is the SHA-256 of the DER-encoded server certificate, normalized to 64
// lowercase hex characters. Empty CertificateSHA256 means no pin.
type SecurityOptions struct {
	Mode              SecurityMode
	ServerName        string
	ALPN              []string
	Fingerprint       string
	CertificateSHA256 string
	AllowInsecure     bool
	Reality           *RealityOptions
}

// WireGuardOptions carries WireGuard/AmneziaWG tunnel parameters. It is
// identity-bearing and contains secrets (private and pre-shared keys).
type WireGuardOptions struct {
	PrivateKey          string
	PublicKey           string
	PresharedKey        string
	LocalIP             string   // IPv4 address inside the tunnel
	LocalIPv6           string   // optional IPv6 address inside the tunnel
	AllowedIPs          []string // forwarded ranges; empty means the backend default
	Reserved            []int    // WARP reserved header bytes
	MTU                 int
	PersistentKeepalive int
	RemoteDNSResolve    bool
	DNS                 []string
	Amnezia             *AmneziaOptions
}

// AmneziaOptions carries AmneziaWG obfuscation parameters. Only the fields the
// pinned backend documents are modeled; zero/empty means "not set".
type AmneziaOptions struct {
	Version int
	JC      int
	JMin    int
	JMax    int
	S1      int
	S2      int
	S3      int
	S4      int
	H1      string
	H2      string
	H3      string
	H4      string
	I1      string
	I2      string
	I3      string
	I4      string
	I5      string
	J1      string
	J2      string
	J3      string
}

// MASQUEOptions carries MASQUE tunnel parameters. PrivateKey/PublicKey are
// base64 ECDSA keys and are secrets.
type MASQUEOptions struct {
	PrivateKey       string
	PublicKey        string
	LocalIP          string
	LocalIPv6        string
	MTU              int
	Network          string // quic (default), h2, h3-l4proxy
	RemoteDNSResolve bool
	DNS              []string
}

// OpenVPNOptions carries OpenVPN parameters. CA/Cert/Key/TLSAuth hold inline
// PEM material and are secrets.
type OpenVPNOptions struct {
	Mode             string // tcp or udp
	CA               string
	Cert             string
	Key              string
	TLSAuth          string
	Username         string
	Password         string
	RemoteDNSResolve bool
	DNS              []string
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

// Extensions is an explicitly opaque payload for source-specific *connection
// options* that are not yet mapped to typed fields. It must never contain
// display names, subscription metadata or other source bookkeeping: put those
// in Node.Metadata. Extensions are preserved byte-for-byte and included in
// identity because they may carry connectivity-affecting options.
type Extensions struct {
	Format string
	Data   []byte
}

// SourceMetadata is non-identity-bearing provenance. It is deliberately kept
// out of Connection and therefore out of stable node identity.
type SourceMetadata struct {
	SubscriptionIDs []string
	ImportedFrom    string // "subscription", "manual" or empty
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
	WireGuard       *WireGuardOptions
	MASQUE          *MASQUEOptions
	OpenVPN         *OpenVPNOptions
	Extensions      Extensions
}

// Node is a displayable node with a stable identity.
type Node struct {
	ID       ID
	Name     string
	Enabled  bool
	Metadata SourceMetadata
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
	if len(c.Extensions.Data) > 0 {
		if strings.TrimSpace(c.Extensions.Format) == "" {
			return &ValidationError{Field: "extensions.format", Issue: "must not be empty when extension data is present"}
		}
		if len(c.Extensions.Data) > MaxExtensionBytes {
			return &ValidationError{Field: "extensions.data", Issue: fmt.Sprintf("must not exceed %d bytes", MaxExtensionBytes)}
		}
	}
	switch c.Security.Mode {
	case SecurityNone, SecurityTLS, SecurityReality:
	case "":
		return &ValidationError{Field: "security.mode", Issue: "must not be empty"}
	default:
		return &ValidationError{Field: "security.mode", Issue: fmt.Sprintf("unsupported mode %q", c.Security.Mode)}
	}
	if _, err := NormalizeCertificateSHA256(c.Security.CertificateSHA256); err != nil {
		return err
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
	n.Metadata.SubscriptionIDs = append([]string(nil), n.Metadata.SubscriptionIDs...)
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
	if c.WireGuard != nil {
		wg := *c.WireGuard
		wg.AllowedIPs = append([]string(nil), c.WireGuard.AllowedIPs...)
		wg.Reserved = append([]int(nil), c.WireGuard.Reserved...)
		wg.DNS = append([]string(nil), c.WireGuard.DNS...)
		if c.WireGuard.Amnezia != nil {
			amnezia := *c.WireGuard.Amnezia
			wg.Amnezia = &amnezia
		}
		c.WireGuard = &wg
	}
	if c.MASQUE != nil {
		masque := *c.MASQUE
		masque.DNS = append([]string(nil), c.MASQUE.DNS...)
		c.MASQUE = &masque
	}
	if c.OpenVPN != nil {
		ovpn := *c.OpenVPN
		ovpn.DNS = append([]string(nil), c.OpenVPN.DNS...)
		c.OpenVPN = &ovpn
	}
	c.Extensions.Data = append([]byte(nil), c.Extensions.Data...)
	return c
}

// Redacted returns a copy safe for logs, CLI output and default RPC responses.
// Credentials are cleared, opaque extensions are omitted entirely, sensitive
// header values are fully replaced, credential-bearing transport paths are
// replaced and sensitive protocol options are redacted. Non-secret protocol,
// transport and security metadata is preserved.
//
// The result is display-only and intentionally no longer satisfies Validate,
// because its credentials and extensions no longer reproduce the stable ID. The
// original node is never mutated and its identity is unchanged.
func (n Node) Redacted() Node {
	return redactNode(n)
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
			security.CertificateSHA256 != "" || security.Reality != nil || security.AllowInsecure {
			warnings = append(warnings, "TLS settings present but security mode is none; settings are preserved but will not be applied")
		}
	}
	if security.Mode == SecurityReality && (security.Reality == nil || security.Reality.PublicKey == "") {
		warnings = append(warnings, "REALITY mode selected without a public key")
	}
	return warnings
}
