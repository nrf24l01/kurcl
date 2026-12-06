package node

import (
	"encoding/hex"
	"encoding/json"
	"strings"
)

// CertificateSHA256HexLength is the canonical length of a SHA-256 certificate
// fingerprint in lowercase hexadecimal form.
const CertificateSHA256HexLength = 64

// NormalizeCertificateSHA256 canonicalizes a SHA-256 certificate pin to 64
// lowercase hexadecimal characters. Surrounding whitespace and ':' separators
// are accepted; any other malformed input is rejected. Empty input means "no
// pin" and returns ("", nil).
//
// The value is a certificate pin (SHA-256 of the DER-encoded server
// certificate), not a browser TLS fingerprint. Browser fingerprints belong in
// SecurityOptions.Fingerprint.
func NormalizeCertificateSHA256(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	value = strings.ToLower(strings.ReplaceAll(value, ":", ""))
	if len(value) != CertificateSHA256HexLength {
		return "", &ValidationError{
			Field: "security.certificate_sha256",
			Issue: "must be a SHA-256 certificate fingerprint (64 hex characters, colons optional)",
		}
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", &ValidationError{
			Field: "security.certificate_sha256",
			Issue: "must be hexadecimal (64 hex characters, colons optional)",
		}
	}
	return value, nil
}

// IsCertificatePinShaped reports whether a string has the shape of a SHA-256
// certificate fingerprint: 64 hex characters with optional ':' separators and
// any hex case. It does not normalize or validate a security setting; it is a
// backend-neutral heuristic used to keep pin-shaped values out of display and
// log output.
func IsCertificatePinShaped(raw string) bool {
	_, err := NormalizeCertificateSHA256(raw)
	return err == nil && strings.TrimSpace(raw) != ""
}

// CertificatePinTokens returns every certificate-pin-shaped value carried by a
// connection: the typed Security.CertificateSHA256 pin and any pin-shaped
// scalars inside opaque ProtocolOptions.Extra values (including nested JSON).
// It is used by log redactors and never mutates or validates the connection.
// Values are returned as found so a redactor can scrub the exact input.
func CertificatePinTokens(c Connection) []string {
	var tokens []string
	seen := make(map[string]bool)
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		tokens = append(tokens, value)
	}
	if c.Security.CertificateSHA256 != "" {
		add(c.Security.CertificateSHA256)
		if normalized, err := NormalizeCertificateSHA256(c.Security.CertificateSHA256); err == nil && normalized != "" {
			add(normalized)
		}
	}
	for _, value := range c.ProtocolOptions.Extra {
		collectPinTokens(value, add)
	}
	return tokens
}

// collectPinTokens adds a flat pin-shaped value or recurses into JSON data.
func collectPinTokens(value string, add func(string)) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err == nil {
		walkPinTokens(decoded, add)
		return
	}
	addPinVariants(add, trimmed)
}

func walkPinTokens(value any, add func(string)) {
	switch typed := value.(type) {
	case string:
		addPinVariants(add, typed)
	case []any:
		for _, item := range typed {
			walkPinTokens(item, add)
		}
	case map[string]any:
		for key, item := range typed {
			if isPinKey(key) {
				if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
					addPinVariants(add, text)
				}
			}
			walkPinTokens(item, add)
		}
	}
}

// addPinVariants registers both the raw and canonical forms of a pin-shaped
// value so a log redactor catches the value regardless of case or colons.
func addPinVariants(add func(string), value string) {
	if !IsCertificatePinShaped(value) {
		return
	}
	add(value)
	if normalized, err := NormalizeCertificateSHA256(value); err == nil && normalized != "" {
		add(normalized)
	}
}

// isPinKey reports whether an opaque option/JSON key names a certificate pin.
// The list is intentionally backend-neutral and generic.
func isPinKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	normalized = strings.ReplaceAll(normalized, "_", "-")
	switch normalized {
	case "pin", "pinsha256", "pin-sha256", "certificate-pin", "cert-pin",
		"certificate-sha256", "cert-sha256", "certsha256", "fingerprint":
		return true
	default:
		return false
	}
}
