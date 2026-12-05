package mihomo

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

func credentialNode(t *testing.T, name, password string) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol:   node.ProtocolShadowsocks,
		Server:     "203.0.113.12",
		Port:       8388,
		Credential: node.Credential{Method: "aes-256-gcm", Password: password},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func TestRedactorRefreshesForRetainedRollbackCredentials(t *testing.T) {
	coreImpl, err := New(Config{BinaryPath: "mihomo", RuntimeDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	oldNode := credentialNode(t, "old", "old-secret-123")
	newNode := credentialNode(t, "new", "new-secret-456")

	coreImpl.setRedactorFor([]node.Node{oldNode})
	if got := coreImpl.redact("old-secret-123"); strings.Contains(got, "old-secret-123") {
		t.Fatalf("old secret not redacted: %q", got)
	}

	coreImpl.setRedactorFor([]node.Node{oldNode}, []node.Node{newNode})
	for _, secret := range []string{"old-secret-123", "new-secret-456"} {
		if got := coreImpl.redact(secret); strings.Contains(got, secret) {
			t.Fatalf("retained secret %q not redacted: %q", secret, got)
		}
	}

	coreImpl.setRedactorFor([]node.Node{newNode})
	if got := coreImpl.redact("new-secret-456"); strings.Contains(got, "new-secret-456") {
		t.Fatalf("new secret not redacted: %q", got)
	}
	if got := coreImpl.redact("old-secret-123"); !strings.Contains(got, "old-secret-123") {
		t.Fatalf("old secret unexpectedly retained after reload commit: %q", got)
	}
}
