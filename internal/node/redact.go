package node

import (
	"encoding/json"
	"regexp"
	"strings"
)

// redactedValue is the placeholder used for a sensitive field value.
const redactedValue = "<redacted>"

// redactedPath is the placeholder used for a transport path that may carry a
// credential.
const redactedPath = "<redacted-path>"

// tokenLikePathSegment matches a path segment that looks like an embedded
// credential: 24+ base64/url-safe characters bounded by slashes.
var tokenLikePathSegment = regexp.MustCompile(`(?:^|/)[A-Za-z0-9_-]{24,}(?:/|$)`)

// RedactTransportPath returns a display-safe transport path. Ordinary short
// paths are preserved because they are connectivity-relevant. Paths containing a
// query, fragment, a secret keyword or a token-like segment are replaced whole,
// because a WS/XHTTP path is frequently the credential carrier.
func RedactTransportPath(path string) (string, bool) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return path, false
	}
	if strings.ContainsAny(trimmed, "?#") {
		return redactedPath, true
	}
	lowered := strings.ToLower(trimmed)
	for _, marker := range []string{
		"token=", "key=", "secret", "password", "passwd", "credential", "auth=", "session=",
	} {
		if strings.Contains(lowered, marker) {
			return redactedPath, true
		}
	}
	if tokenLikePathSegment.MatchString(trimmed) {
		return redactedPath, true
	}
	return path, false
}

// sensitiveKey reports whether a header name or option key names a credential.
// Matching is case-insensitive and substring-based so variants such as
// "X-Api-Key" and "obfs-password" are covered.
func sensitiveKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	for _, token := range []string{
		"password", "passwd", "passphrase", "secret", "token", "uuid",
		"authorization", "cookie", "credential", "private-key", "private_key",
		"privatekey", "api-key", "api_key", "apikey", "obfs-password", "psk",
		"pre-shared", "session", "bearer", "auth",
	} {
		if strings.Contains(normalized, token) {
			return true
		}
	}
	return false
}

// sensitiveValue reports whether a non-sensitive-named value still looks like a
// credential, for example "Bearer …" in a custom header. Certificate-pin-shaped
// values are treated as private diagnostic data too.
func sensitiveValue(value string) bool {
	lowered := strings.ToLower(strings.TrimSpace(value))
	for _, prefix := range []string{"bearer ", "basic ", "digest ", "token ", "bot "} {
		if strings.HasPrefix(lowered, prefix) {
			return true
		}
	}
	for _, marker := range []string{
		"token=", "secret=", "password=", "passwd=", "key=", "credential=", "session=", "auth=",
	} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return IsCertificatePinShaped(value)
}

func redactHeaders(headers []Header) []Header {
	if headers == nil {
		return nil
	}
	out := make([]Header, len(headers))
	for i, header := range headers {
		out[i] = Header{Name: header.Name, Value: header.Value}
		if sensitiveKey(header.Name) || sensitiveValue(header.Value) {
			out[i].Value = redactedValue
		}
	}
	return out
}

func redactProtocolOptions(extra map[string]string) map[string]string {
	if len(extra) == 0 {
		return nil
	}
	out := make(map[string]string, len(extra))
	for key, value := range extra {
		if sensitiveKey(key) || sensitiveValue(value) {
			out[key] = redactedValue
			continue
		}
		if redacted, changed := redactOpaqueJSON(value); changed {
			out[key] = redacted
			continue
		}
		out[key] = value
	}
	return out
}

// redactOpaqueJSON redacts certificate-pin-shaped scalars and sensitive keys
// inside an opaque JSON option value while preserving useful non-secret fields
// (path, host, mode, headers, browser client-fingerprint, ...). It is generic
// and backend-neutral: it matches pin-shaped values and generic sensitive key
// names, not a backend schema. Non-JSON values are left to the caller.
func redactOpaqueJSON(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return "", false
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return "", false
	}
	redacted, changed := redactOpaqueJSONValue(decoded)
	if !changed {
		return "", false
	}
	encoded, err := json.Marshal(redacted)
	if err != nil {
		return redactedValue, true
	}
	return string(encoded), true
}

func redactOpaqueJSONValue(value any) (any, bool) {
	switch typed := value.(type) {
	case string:
		if IsCertificatePinShaped(typed) {
			return redactedValue, true
		}
		return typed, false
	case []any:
		changed := false
		for i, item := range typed {
			redacted, itemChanged := redactOpaqueJSONValue(item)
			typed[i] = redacted
			changed = changed || itemChanged
		}
		return typed, changed
	case map[string]any:
		changed := false
		for key, item := range typed {
			if isPinKey(key) || sensitiveOpaqueKey(key) {
				typed[key] = redactedValue
				changed = true
				continue
			}
			redacted, itemChanged := redactOpaqueJSONValue(item)
			typed[key] = redacted
			changed = changed || itemChanged
		}
		return typed, changed
	default:
		return value, false
	}
}

// sensitiveOpaqueKey reports whether a nested opaque JSON key names a
// credential. It is deliberately narrower than sensitiveKey: it must not treat
// every "*key" as secret, because non-secret advanced fields such as
// REALITY `public-key` or padding `x-padding-key` are useful to display.
func sensitiveOpaqueKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	for _, token := range []string{
		"password", "passwd", "passphrase", "secret", "token", "uuid",
		"authorization", "cookie", "credential", "private-key", "private_key",
		"privatekey", "api-key", "api_key", "apikey", "obfs-password", "psk",
		"pre-shared", "session", "bearer", "auth",
	} {
		if strings.Contains(normalized, token) {
			return true
		}
	}
	return false
}

// redactNode returns a display-only copy. Opaque extensions are omitted entirely
// because they cannot be selectively scrubbed safely. Credentials, sensitive
// headers, credential-bearing paths and sensitive protocol options are removed or
// replaced. Non-secret protocol/transport metadata is preserved.
func redactNode(n Node) Node {
	n = n.Clone()
	n.Credential = Credential{}
	n.Extensions = Extensions{Format: "redacted"}
	n.Transport.Headers = redactHeaders(n.Transport.Headers)
	if path, _ := RedactTransportPath(n.Transport.Path); path != n.Transport.Path {
		n.Transport.Path = path
	}
	n.ProtocolOptions.Extra = redactProtocolOptions(n.ProtocolOptions.Extra)
	if n.WireGuard != nil {
		// WireGuard keys and the local tunnel address are credentials/identity.
		n.WireGuard.PrivateKey = redactedValue
		n.WireGuard.PresharedKey = redactedValue
		n.WireGuard.PublicKey = redactedValue
		n.WireGuard.LocalIP = redactedValue
		n.WireGuard.LocalIPv6 = redactedValue
		if n.WireGuard.Amnezia != nil {
			a := *n.WireGuard.Amnezia
			if a.H1 != "" {
				a.H1 = redactedValue
			}
			if a.H2 != "" {
				a.H2 = redactedValue
			}
			if a.H3 != "" {
				a.H3 = redactedValue
			}
			if a.H4 != "" {
				a.H4 = redactedValue
			}
			// I/J headers are equally fingerprintable obfuscation material.
			for _, value := range []*string{&a.I1, &a.I2, &a.I3, &a.I4, &a.I5, &a.J1, &a.J2, &a.J3} {
				if *value != "" {
					*value = redactedValue
				}
			}
			n.WireGuard.Amnezia = &a
		}
	}
	if n.MASQUE != nil {
		n.MASQUE.PrivateKey = redactedValue
		n.MASQUE.PublicKey = redactedValue
		n.MASQUE.LocalIP = redactedValue
		n.MASQUE.LocalIPv6 = redactedValue
	}
	if n.OpenVPN != nil {
		// Inline PEM material and credentials are secrets.
		n.OpenVPN.CA = redactedValue
		n.OpenVPN.Cert = redactedValue
		n.OpenVPN.Key = redactedValue
		n.OpenVPN.TLSAuth = redactedValue
		n.OpenVPN.Username = redactedValue
		n.OpenVPN.Password = redactedValue
	}
	if n.Security.CertificateSHA256 != "" {
		// A certificate pin is not a credential, but it identifies the endpoint
		// and is treated as private diagnostic data.
		n.Security.CertificateSHA256 = redactedValue
	}
	return n
}

// ConnectionSecrets returns every credential-bearing value in a connection so a
// redactor can scrub it from logs, events and RPC error text. It is used for the
// display path in addition to Node.Redacted, which clears the typed fields.
func ConnectionSecrets(c Connection) []string {
	out := []string{
		c.Credential.UUID, c.Credential.Username, c.Credential.Password,
		c.Security.Fingerprint,
	}
	if c.WireGuard != nil {
		out = append(out,
			c.WireGuard.PrivateKey, c.WireGuard.PublicKey, c.WireGuard.PresharedKey,
			c.WireGuard.LocalIP, c.WireGuard.LocalIPv6)
		if a := c.WireGuard.Amnezia; a != nil {
			out = append(out, a.H1, a.H2, a.H3, a.H4, a.I1, a.I2, a.I3, a.I4, a.I5, a.J1, a.J2, a.J3)
		}
	}
	if c.MASQUE != nil {
		out = append(out, c.MASQUE.PrivateKey, c.MASQUE.PublicKey, c.MASQUE.LocalIP, c.MASQUE.LocalIPv6)
	}
	if c.OpenVPN != nil {
		out = append(out,
			c.OpenVPN.CA, c.OpenVPN.Cert, c.OpenVPN.Key,
			c.OpenVPN.TLSAuth, c.OpenVPN.Username, c.OpenVPN.Password)
	}
	if v := c.ProtocolOptions.Extra["protocol-param"]; v != "" {
		out = append(out, v)
	}
	if v := c.ProtocolOptions.Extra["obfs-param"]; v != "" {
		out = append(out, v)
	}
	return out
}
