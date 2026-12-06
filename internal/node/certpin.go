package node

import (
	"encoding/hex"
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
