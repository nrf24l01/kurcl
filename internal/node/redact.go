package node

import (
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
// credential, for example "Bearer …" in a custom header.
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
	return false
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
		out[key] = value
	}
	return out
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
	if n.Security.CertificateSHA256 != "" {
		// A certificate pin is not a credential, but it identifies the endpoint
		// and is treated as private diagnostic data.
		n.Security.CertificateSHA256 = redactedValue
	}
	return n
}
