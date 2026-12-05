package parser

import (
	"strings"
	"testing"
)

func TestParseClashDoesNotEchoSecretScalars(t *testing.T) {
	payloads := [][]byte{
		[]byte("proxies: super-secret-token-abc123\n"),
		[]byte("proxies:\n  - name: Node\n    type: [super-secret-token-abc123]\n"),
		[]byte("proxies:\n  - name: Node\n    type: vless\n    server: [super-secret-token-abc123]\n"),
	}
	for i, payload := range payloads {
		t.Run(string(rune('a'+i)), func(t *testing.T) {
			_, err := Parse(payload, DefaultOptions())
			if err == nil {
				t.Fatalf("Parse() error = nil, want YAML/validation error")
			}
			if strings.Contains(err.Error(), "super-secret-token-abc123") {
				t.Fatalf("error echoed secret scalar: %q", err)
			}
			if strings.TrimSpace(err.Error()) == "" {
				t.Fatalf("error is empty, want a sanitized reason")
			}
		})
	}
}

func TestParseClashYAMLTypeErrorHasSafeCategory(t *testing.T) {
	_, err := Parse([]byte("proxies: 12345\n"), DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil")
	}
	if strings.Contains(err.Error(), "12345") {
		t.Fatalf("error echoed scalar: %q", err)
	}
	if !strings.Contains(err.Error(), "line") && !strings.Contains(err.Error(), "type error") {
		t.Fatalf("error = %q, want safe category/line", err)
	}
}

func TestParseClashDoesNotEchoSecretInSyntaxError(t *testing.T) {
	// A malformed mapping value causes a yaml syntax error that yaml.v3 may
	// describe with the surrounding text.
	payload := []byte("proxies:\n  - name: Node\n    type: vless\n    server: 198.51.100.80\n    port: [super-secret-token-abc123\n")
	_, err := Parse(payload, DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil")
	}
	if strings.Contains(err.Error(), "super-secret-token-abc123") {
		t.Fatalf("error echoed secret scalar: %q", err)
	}
}
