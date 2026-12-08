package node

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"
)

// ValidationError describes an invalid node field.
type ValidationError struct {
	Field string
	Issue string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid node field %s: %s", e.Field, e.Issue)
}

// Canonical renders the effective connection settings as deterministic JSON.
// Display name, source metadata and subscription provenance are not part of
// Connection and therefore never appear here.
//
// SECURITY: the returned bytes contain credentials and opaque extension payloads.
// Never log, persist or expose them. Use ComputeID for a non-secret digest.
func Canonical(c Connection) ([]byte, error) {
	if err := ValidateConnection(c); err != nil {
		return nil, err
	}
	wire, err := newCanonicalConnection(c)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

// ComputeID derives a stable SHA-256 ID from canonical effective settings.
func ComputeID(c Connection) (ID, error) {
	canonical, err := Canonical(c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return ID(hex.EncodeToString(sum[:])), nil
}

type canonicalConnection struct {
	Version         int                    `json:"v"`
	Protocol        string                 `json:"protocol"`
	Server          string                 `json:"server"`
	Port            uint16                 `json:"port"`
	Credential      canonicalCredential    `json:"credential"`
	Transport       canonicalTransport     `json:"transport"`
	Security        canonicalSecurity      `json:"security"`
	ProtocolOptions canonicalProtocol      `json:"protocol_options"`
	WireGuard       *canonicalWireGuard    `json:"wireguard,omitempty"`
	MASQUE          *canonicalMASQUE       `json:"masque,omitempty"`
	OpenVPN         *canonicalOpenVPN      `json:"openvpn,omitempty"`
	Extensions      canonicalExtensionBlob `json:"extensions"`
}

type canonicalCredential struct {
	UUID     string `json:"uuid,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Method   string `json:"method,omitempty"`
}

type canonicalHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type canonicalTransport struct {
	Type        string            `json:"type"`
	Host        string            `json:"host,omitempty"`
	Path        string            `json:"path,omitempty"`
	ServiceName string            `json:"service_name,omitempty"`
	Mode        string            `json:"mode,omitempty"`
	Headers     []canonicalHeader `json:"headers,omitempty"`
}

type canonicalReality struct {
	PublicKey string `json:"public_key,omitempty"`
	ShortID   string `json:"short_id,omitempty"`
}

type canonicalSecurity struct {
	Mode              string            `json:"mode"`
	ServerName        string            `json:"server_name,omitempty"`
	ALPN              []string          `json:"alpn,omitempty"`
	Fingerprint       string            `json:"fingerprint,omitempty"`
	CertificateSHA256 string            `json:"certificate_sha256,omitempty"`
	Insecure          bool              `json:"allow_insecure,omitempty"`
	Reality           *canonicalReality `json:"reality,omitempty"`
}

type canonicalProtocol struct {
	Flow        string            `json:"flow,omitempty"`
	Encryption  string            `json:"encryption,omitempty"`
	Obfuscation string            `json:"obfuscation,omitempty"`
	UpMbps      int               `json:"up_mbps,omitempty"`
	DownMbps    int               `json:"down_mbps,omitempty"`
	Extra       map[string]string `json:"extra,omitempty"`
}

type canonicalWireGuard struct {
	PrivateKey          string            `json:"private_key,omitempty"`
	PublicKey           string            `json:"public_key,omitempty"`
	PresharedKey        string            `json:"preshared_key,omitempty"`
	LocalIP             string            `json:"local_ip,omitempty"`
	LocalIPv6           string            `json:"local_ipv6,omitempty"`
	AllowedIPs          []string          `json:"allowed_ips,omitempty"`
	Reserved            []int             `json:"reserved,omitempty"`
	MTU                 int               `json:"mtu,omitempty"`
	PersistentKeepalive int               `json:"persistent_keepalive,omitempty"`
	RemoteDNSResolve    bool              `json:"remote_dns_resolve,omitempty"`
	DNS                 []string          `json:"dns,omitempty"`
	Amnezia             *canonicalAmnezia `json:"amnezia,omitempty"`
}

type canonicalAmnezia struct {
	Version int    `json:"version,omitempty"`
	JC      int    `json:"jc,omitempty"`
	JMin    int    `json:"jmin,omitempty"`
	JMax    int    `json:"jmax,omitempty"`
	S1      int    `json:"s1,omitempty"`
	S2      int    `json:"s2,omitempty"`
	S3      int    `json:"s3,omitempty"`
	S4      int    `json:"s4,omitempty"`
	H1      string `json:"h1,omitempty"`
	H2      string `json:"h2,omitempty"`
	H3      string `json:"h3,omitempty"`
	H4      string `json:"h4,omitempty"`
	I1      string `json:"i1,omitempty"`
	I2      string `json:"i2,omitempty"`
	I3      string `json:"i3,omitempty"`
	I4      string `json:"i4,omitempty"`
	I5      string `json:"i5,omitempty"`
	J1      string `json:"j1,omitempty"`
	J2      string `json:"j2,omitempty"`
	J3      string `json:"j3,omitempty"`
}

type canonicalMASQUE struct {
	PrivateKey       string   `json:"private_key,omitempty"`
	PublicKey        string   `json:"public_key,omitempty"`
	LocalIP          string   `json:"local_ip,omitempty"`
	LocalIPv6        string   `json:"local_ipv6,omitempty"`
	MTU              int      `json:"mtu,omitempty"`
	Network          string   `json:"network,omitempty"`
	RemoteDNSResolve bool     `json:"remote_dns_resolve,omitempty"`
	DNS              []string `json:"dns,omitempty"`
}

type canonicalOpenVPN struct {
	Mode             string   `json:"mode,omitempty"`
	CA               string   `json:"ca,omitempty"`
	Cert             string   `json:"cert,omitempty"`
	Key              string   `json:"key,omitempty"`
	TLSAuth          string   `json:"tls_auth,omitempty"`
	Username         string   `json:"username,omitempty"`
	Password         string   `json:"password,omitempty"`
	RemoteDNSResolve bool     `json:"remote_dns_resolve,omitempty"`
	DNS              []string `json:"dns,omitempty"`
}

type canonicalExtensionBlob struct {
	Format string `json:"format,omitempty"`
	Data   []byte `json:"data,omitempty"`
}

func newCanonicalConnection(c Connection) (canonicalConnection, error) {
	server, err := canonicalHost(c.Server)
	if err != nil {
		return canonicalConnection{}, err
	}
	headers := make([]canonicalHeader, 0, len(c.Transport.Headers))
	for _, h := range c.Transport.Headers {
		headers = append(headers, canonicalHeader{
			Name:  strings.ToLower(strings.TrimSpace(h.Name)),
			Value: strings.TrimSpace(h.Value),
		})
	}
	sort.Slice(headers, func(i, j int) bool {
		if headers[i].Name != headers[j].Name {
			return headers[i].Name < headers[j].Name
		}
		return headers[i].Value < headers[j].Value
	})

	alpn := make([]string, len(c.Security.ALPN))
	for i, v := range c.Security.ALPN {
		alpn[i] = strings.TrimSpace(v)
	}
	// ALPN order expresses TLS negotiation preference and is identity-bearing.

	extra, err := canonicalExtra(c.ProtocolOptions.Extra)
	if err != nil {
		return canonicalConnection{}, err
	}

	hostHeader := ""
	if c.Transport.Host != "" {
		hostHeader, err = canonicalHost(c.Transport.Host)
		if err != nil {
			return canonicalConnection{}, err
		}
	}
	sni := ""
	if c.Security.ServerName != "" {
		sni, err = canonicalHost(c.Security.ServerName)
		if err != nil {
			return canonicalConnection{}, err
		}
	}

	var reality *canonicalReality
	if c.Security.Reality != nil {
		reality = &canonicalReality{
			PublicKey: strings.TrimSpace(c.Security.Reality.PublicKey),
			ShortID:   strings.ToLower(strings.TrimSpace(c.Security.Reality.ShortID)),
		}
	}
	certificateSHA256, err := NormalizeCertificateSHA256(c.Security.CertificateSHA256)
	if err != nil {
		return canonicalConnection{}, err
	}

	var wireguard *canonicalWireGuard
	if c.WireGuard != nil {
		wg := c.WireGuard
		wireguard = &canonicalWireGuard{
			PrivateKey:          strings.TrimSpace(wg.PrivateKey),
			PublicKey:           strings.TrimSpace(wg.PublicKey),
			PresharedKey:        strings.TrimSpace(wg.PresharedKey),
			LocalIP:             strings.TrimSpace(wg.LocalIP),
			LocalIPv6:           strings.TrimSpace(wg.LocalIPv6),
			MTU:                 wg.MTU,
			PersistentKeepalive: wg.PersistentKeepalive,
			RemoteDNSResolve:    wg.RemoteDNSResolve,
			DNS:                 append([]string(nil), wg.DNS...),
		}
		for _, cidr := range wg.AllowedIPs {
			if trimmed := strings.TrimSpace(cidr); trimmed != "" {
				wireguard.AllowedIPs = append(wireguard.AllowedIPs, trimmed)
			}
		}
		if len(wg.Reserved) > 0 {
			wireguard.Reserved = append([]int(nil), wg.Reserved...)
		}
		if a := wg.Amnezia; a != nil {
			wireguard.Amnezia = &canonicalAmnezia{
				Version: a.Version, JC: a.JC, JMin: a.JMin, JMax: a.JMax,
				S1: a.S1, S2: a.S2, S3: a.S3, S4: a.S4,
				H1: strings.TrimSpace(a.H1), H2: strings.TrimSpace(a.H2),
				H3: strings.TrimSpace(a.H3), H4: strings.TrimSpace(a.H4),
				I1: a.I1, I2: a.I2, I3: a.I3, I4: a.I4, I5: a.I5,
				J1: a.J1, J2: a.J2, J3: a.J3,
			}
		}
	}
	var masque *canonicalMASQUE
	if c.MASQUE != nil {
		m := c.MASQUE
		masque = &canonicalMASQUE{
			PrivateKey:       strings.TrimSpace(m.PrivateKey),
			PublicKey:        strings.TrimSpace(m.PublicKey),
			LocalIP:          strings.TrimSpace(m.LocalIP),
			LocalIPv6:        strings.TrimSpace(m.LocalIPv6),
			MTU:              m.MTU,
			Network:          strings.ToLower(strings.TrimSpace(m.Network)),
			RemoteDNSResolve: m.RemoteDNSResolve,
			DNS:              append([]string(nil), m.DNS...),
		}
	}
	var openvpn *canonicalOpenVPN
	if c.OpenVPN != nil {
		o := c.OpenVPN
		openvpn = &canonicalOpenVPN{
			Mode:             strings.ToLower(strings.TrimSpace(o.Mode)),
			CA:               o.CA,
			Cert:             o.Cert,
			Key:              o.Key,
			TLSAuth:          o.TLSAuth,
			Username:         strings.TrimSpace(o.Username),
			Password:         o.Password,
			RemoteDNSResolve: o.RemoteDNSResolve,
			DNS:              append([]string(nil), o.DNS...),
		}
	}

	return canonicalConnection{
		Version:  1,
		Protocol: strings.ToLower(strings.TrimSpace(string(c.Protocol))),
		Server:   server,
		Port:     c.Port,
		Credential: canonicalCredential{
			UUID:     strings.ToLower(strings.TrimSpace(c.Credential.UUID)),
			Username: c.Credential.Username,
			Password: c.Credential.Password,
			Method:   strings.ToLower(strings.TrimSpace(c.Credential.Method)),
		},
		Transport: canonicalTransport{
			Type:        strings.ToLower(strings.TrimSpace(string(c.Transport.Type))),
			Host:        hostHeader,
			Path:        c.Transport.Path,
			ServiceName: c.Transport.ServiceName,
			Mode:        strings.ToLower(strings.TrimSpace(c.Transport.Mode)),
			Headers:     headers,
		},
		Security: canonicalSecurity{
			Mode:              strings.ToLower(strings.TrimSpace(string(c.Security.Mode))),
			ServerName:        sni,
			ALPN:              alpn,
			Fingerprint:       strings.ToLower(strings.TrimSpace(c.Security.Fingerprint)),
			CertificateSHA256: certificateSHA256,
			Insecure:          c.Security.AllowInsecure,
			Reality:           reality,
		},
		ProtocolOptions: canonicalProtocol{
			Flow:        strings.TrimSpace(c.ProtocolOptions.Flow),
			Encryption:  strings.TrimSpace(c.ProtocolOptions.Encryption),
			Obfuscation: strings.TrimSpace(c.ProtocolOptions.Obfuscation),
			UpMbps:      c.ProtocolOptions.UpMbps,
			DownMbps:    c.ProtocolOptions.DownMbps,
			Extra:       extra,
		},
		WireGuard: wireguard,
		MASQUE:    masque,
		OpenVPN:   openvpn,
		Extensions: canonicalExtensionBlob{
			Format: strings.ToLower(strings.TrimSpace(c.Extensions.Format)),
			Data:   append([]byte(nil), c.Extensions.Data...),
		},
	}, nil
}

func canonicalHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "", nil
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), nil
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return "", &ValidationError{Field: "host", Issue: "must not be empty"}
	}
	return host, nil
}

func canonicalExtra(extra map[string]string) (map[string]string, error) {
	if len(extra) == 0 {
		return nil, nil
	}
	canonical := make(map[string]string, len(extra))
	for key, value := range extra {
		// Backend option keys may be case-sensitive. Preserve case; trim only
		// surrounding whitespace. Reject keys that collide after trimming rather
		// than silently collapsing distinct options.
		normalized := strings.TrimSpace(key)
		if normalized == "" {
			return nil, &ValidationError{Field: "protocol_options.extra", Issue: "key must not be empty"}
		}
		if _, ok := canonical[normalized]; ok {
			return nil, &ValidationError{
				Field: "protocol_options.extra",
				Issue: fmt.Sprintf("keys collide after trimming: %q", normalized),
			}
		}
		canonical[normalized] = value
	}
	return canonical, nil
}
