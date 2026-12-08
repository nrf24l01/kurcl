package mihomo

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
)

// extendedTestNodes builds one valid node per extended protocol. The values are
// structurally valid for the pinned backend (keys are dummy but well-formed).
func extendedTestNodes(t *testing.T) []node.Node {
	t.Helper()
	const (
		uuid   = "11111111-2222-3333-4444-555555555555"
		wgPriv = "eCtXsJZ27+4PbhDkHnB923tkUn2Gj59wZw5wFA75MnU="
		wgPub  = "Cr8hWlKvtDt7nrvf+f0brNQQzabAqrjfBvas9pmowjo="
	)
	masquePriv, masquePub := testMASQUEPrivateKey, testMASQUEPublicKey
	mk := func(name string, c node.Connection) node.Node {
		n, err := node.New(name, c)
		if err != nil {
			t.Fatalf("node.New(%s) error = %v", name, err)
		}
		return n
	}
	tcp := node.TransportOptions{Type: node.TransportTCP}
	none := node.SecurityOptions{Mode: node.SecurityNone}
	tls := node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "example.com"}

	return []node.Node{
		mk("anytls", node.Connection{
			Protocol: node.ProtocolAnyTLS, Server: "198.51.100.10", Port: 443,
			Credential: node.Credential{Password: "pass"}, Transport: tcp, Security: tls,
		}),
		mk("mieru", node.Connection{
			Protocol: node.ProtocolMieru, Server: "198.51.100.11", Port: 443,
			Credential: node.Credential{Username: "user", Password: "pass"},
			Transport:  tcp, Security: none,
		}),
		mk("sudoku", node.Connection{
			Protocol: node.ProtocolSudoku, Server: "198.51.100.12", Port: 443,
			Credential: node.Credential{Password: uuid}, Transport: tcp, Security: none,
			ProtocolOptions: node.ProtocolOptions{Extra: map[string]string{
				"aead-method": "chacha20-poly1305", "padding-min": "2", "padding-max": "7",
				"table-type": "prefer_ascii", "httpmask.mode": "legacy", "httpmask.tls": "true",
			}},
		}),
		mk("snell", node.Connection{
			Protocol: node.ProtocolSnell, Server: "198.51.100.13", Port: 443,
			Credential: node.Credential{Password: "pskvalue"}, Transport: tcp, Security: none,
			ProtocolOptions: node.ProtocolOptions{Extra: map[string]string{
				"version": "3", "obfs-opts.mode": "http", "obfs-opts.host": "example.com",
			}},
		}),
		mk("ssr", node.Connection{
			Protocol: node.ProtocolShadowsocksR, Server: "198.51.100.14", Port: 443,
			Credential: node.Credential{Method: "aes-256-cfb", Password: "pass"},
			Transport:  tcp, Security: none,
			ProtocolOptions: node.ProtocolOptions{
				Obfuscation: "plain",
				Extra:       map[string]string{"protocol": "origin"},
			},
		}),
		mk("hysteria", node.Connection{
			Protocol: node.ProtocolHysteria, Server: "198.51.100.15", Port: 443,
			Credential: node.Credential{Password: "auth"}, Transport: tcp, Security: tls,
			ProtocolOptions: node.ProtocolOptions{UpMbps: 50, DownMbps: 100},
		}),
		mk("shadowquic", node.Connection{
			Protocol: node.ProtocolShadowQUIC, Server: "198.51.100.16", Port: 443,
			Credential: node.Credential{Username: "user", Password: "pass"},
			Transport:  tcp, Security: tls,
		}),
		mk("wireguard", node.Connection{
			Protocol: node.ProtocolWireGuard, Server: "198.51.100.17", Port: 51820,
			Transport: tcp, Security: none,
			WireGuard: &node.WireGuardOptions{
				PrivateKey: wgPriv, PublicKey: wgPub, LocalIP: "172.16.0.2",
				AllowedIPs: []string{"0.0.0.0/0"}, MTU: 1408,
			},
		}),
		mk("amneziawg", node.Connection{
			Protocol: node.ProtocolWireGuard, Server: "198.51.100.18", Port: 51820,
			Transport: tcp, Security: none,
			WireGuard: &node.WireGuardOptions{
				PrivateKey: wgPriv, PublicKey: wgPub, LocalIP: "172.16.0.2",
				Amnezia: &node.AmneziaOptions{
					JC: 5, JMin: 500, JMax: 501, S1: 30, S2: 40,
					H1: "123456", H2: "67543", H3: "123123", H4: "32345",
				},
			},
		}),
		mk("masque", node.Connection{
			Protocol: node.ProtocolMASQUE, Server: "198.51.100.19", Port: 443,
			Transport: tcp, Security: tls,
			MASQUE: &node.MASQUEOptions{
				PrivateKey: masquePriv, PublicKey: masquePub,
				LocalIP: "172.16.0.2/32", MTU: 1280,
			},
		}),
		mk("openvpn", node.Connection{
			Protocol: node.ProtocolOpenVPN, Server: "198.51.100.20", Port: 1194,
			Transport: tcp, Security: none,
			OpenVPN: &node.OpenVPNOptions{
				Mode:     "udp",
				Username: "ovpn-user",
				Password: "ovpn-pass",
				// A real self-signed certificate: the backend parses inline PEM.
				CA: `-----BEGIN CERTIFICATE-----
MIIC5DCCAcygAwIBAgIUBv8jk2gU3UlWq9s1789PEn5UnaIwDQYJKoZIhvcNAQEL
BQAwEjEQMA4GA1UEAwwHVGVzdCBDQTAeFw0yNjEyMDgxNDAzNTJaFw0zNjEyMDUx
NDAzNTJaMBIxEDAOBgNVBAMMB1Rlc3QgQ0EwggEiMA0GCSqGSIb3DQEBAQUAA4IB
DwAwggEKAoIBAQDLVQDlwk7Oxzzi0kdvg9UfsCf7mKH2MnTXy0eqYnQ6+0pR2PXr
MWV72xMwe70PHhuv1Yj9rjekSqbFZ1GfeEO7PQcWE36r4zQ/j0/gU2ijGD68+0Lb
eou7SYUhKPIV33mzEfUDPsXBTUpNlwAtBXrXnJZHDLsVLYlzeQwWqmy2kZiIozM/
puwC9A2z2WkIv7XZP+1q01lF0euT8PeAwRJ/6SvBhESHPG58Oe23GwQAFqKd0vY8
WhQhkUrUIBT4MaIFo9n7oei8qqlNFxJ4y6oVJ+w3rrSz/kh0bY5f/NWB58imyr3O
YTTQ+MW9h2X17CdB9q5/BC2lMUNoa3XJNuETAgMBAAGjMjAwMB0GA1UdDgQWBBS2
6sDwtUWEjicAmVV9pRwoYG7feDAPBgNVHRMBAf8EBTADAQH/MA0GCSqGSIb3DQEB
CwUAA4IBAQBjdML8jCNbTO9Da1wKJjgbDu2/XM1kfQRL797Y/0f02597a1FfFZGj
4uH3JEGvxwiI9PB76YzqdERwiCX20RqhVPhcfdh53nB+JXjKn8ormlEgbIJgHzux
nwDIimLyHWyLmn5g+OplnzR8DhokO2KERSnTrJycz4H6NdpOYWRk434JZ/zxSjOn
Sk1M57BNXZ1RXrmpMyve8s5QS6BqjOL198sawhTz8QtMXoo/nIX5CMZ8lC2iRXiV
xegRfUe8XBhy4CCPnlImeGl34vQPEqhfzEBHrjM7UIm/vyW+Jslw6u1sqXgGvtsr
9MSBAAY0PUAaXvAlTpKG6G9Uz+V3NCyd
-----END CERTIFICATE-----
`,
			},
		}),
	}
}

// TestExtendedProtocolsRenderAcceptedConfig proves every newly supported proxy
// type is rendered into a configuration the pinned binary accepts. Without this
// the adapter could report a node as supported and then fail the whole runtime
// config at Start.
func TestExtendedProtocolsRenderAcceptedConfig(t *testing.T) {
	binary := requirePinnedMihomo(t)
	coreImpl, err := New(Config{
		BinaryPath: binary,
		RuntimeDir: testTempDir(t),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxNodes:   32,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	nodes := extendedTestNodes(t)
	for _, n := range nodes {
		if result := supportNode(n); !result.Supported {
			t.Fatalf("node %q unsupported: %+v", n.Name, result)
		}
	}
	listeners := make(map[node.ID]probeListener, len(nodes))
	for i, n := range nodes {
		listeners[n.ID] = probeListener{
			Address:  fmt.Sprintf("127.0.0.1:%d", 39500+i),
			Username: "u",
			Password: "p",
		}
	}
	data, err := renderRuntime(core.RuntimeConfig{
		Nodes:    nodes,
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{
		ControllerSocket: filepath.Join(coreImpl.cfg.RuntimeDir, "core.sock"),
		Secret:           "test-secret",
		ProbeListeners:   listeners,
	})
	if err != nil {
		t.Fatalf("renderRuntime() error = %v", err)
	}
	path := filepath.Join(coreImpl.cfg.RuntimeDir, "extended.yaml")
	if err := writePrivateFile(path, data); err != nil {
		t.Fatalf("writePrivateFile() error = %v", err)
	}
	if err := coreImpl.validateBinary(context.Background(), path); err != nil {
		t.Fatalf("pinned mihomo -t rejected the extended protocol config: %v\n--- config ---\n%s", err, data)
	}
}

// TestExtendedProtocolsRejectUnknownExtra keeps the allowlist honest: an
// unmodeled option must be refused, never dropped.
func TestExtendedProtocolsRejectUnknownExtra(t *testing.T) {
	for _, n := range extendedTestNodes(t) {
		n := n
		n.ProtocolOptions.Extra = map[string]string{"not-a-real-option": "x"}
		if result := supportNode(n); result.Supported {
			t.Fatalf("%s accepted an unknown extra option", n.Protocol)
		}
	}
}

// Test key material shared with the interop fixture. MASQUE parses a real
// P-256 key and OpenVPN parses inline PEM, so structurally valid values are
// required rather than placeholders.
const (
	testMASQUEPrivateKey = "MHcCAQEEIEIIt+JlLlbyZJbAMvPWdSfJslrsGH815KR0bALKdzkToAoGCCqGSM49AwEHoUQDQgAEc87jwk9vHs6O1C2mvIlIF4EyUWa5QYAgsscGlTlAm73XLNpDLgWFItNysgawVDgc3Tm+DVh9eMf+Kf36uk2dIQ=="
	testMASQUEPublicKey  = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEc87jwk9vHs6O1C2mvIlIF4EyUWa5QYAgsscGlTlAm73XLNpDLgWFItNysgawVDgc3Tm+DVh9eMf+Kf36uk2dIQ=="
)

const testOpenVPNCA = `-----BEGIN CERTIFICATE-----
MIIC5DCCAcygAwIBAgIUBv8jk2gU3UlWq9s1789PEn5UnaIwDQYJKoZIhvcNAQEL
BQAwEjEQMA4GA1UEAwwHVGVzdCBDQTAeFw0yNjEyMDgxNDAzNTJaFw0zNjEyMDUx
NDAzNTJaMBIxEDAOBgNVBAMMB1Rlc3QgQ0EwggEiMA0GCSqGSIb3DQEBAQUAA4IB
DwAwggEKAoIBAQDLVQDlwk7Oxzzi0kdvg9UfsCf7mKH2MnTXy0eqYnQ6+0pR2PXr
MWV72xMwe70PHhuv1Yj9rjekSqbFZ1GfeEO7PQcWE36r4zQ/j0/gU2ijGD68+0Lb
eou7SYUhKPIV33mzEfUDPsXBTUpNlwAtBXrXnJZHDLsVLYlzeQwWqmy2kZiIozM/
puwC9A2z2WkIv7XZP+1q01lF0euT8PeAwRJ/6SvBhESHPG58Oe23GwQAFqKd0vY8
WhQhkUrUIBT4MaIFo9n7oei8qqlNFxJ4y6oVJ+w3rrSz/kh0bY5f/NWB58imyr3O
YTTQ+MW9h2X17CdB9q5/BC2lMUNoa3XJNuETAgMBAAGjMjAwMB0GA1UdDgQWBBS2
6sDwtUWEjicAmVV9pRwoYG7feDAPBgNVHRMBAf8EBTADAQH/MA0GCSqGSIb3DQEB
CwUAA4IBAQBjdML8jCNbTO9Da1wKJjgbDu2/XM1kfQRL797Y/0f02597a1FfFZGj
4uH3JEGvxwiI9PB76YzqdERwiCX20RqhVPhcfdh53nB+JXjKn8ormlEgbIJgHzux
nwDIimLyHWyLmn5g+OplnzR8DhokO2KERSnTrJycz4H6NdpOYWRk434JZ/zxSjOn
Sk1M57BNXZ1RXrmpMyve8s5QS6BqjOL198sawhTz8QtMXoo/nIX5CMZ8lC2iRXiV
xegRfUe8XBhy4CCPnlImeGl34vQPEqhfzEBHrjM7UIm/vyW+Jslw6u1sqXgGvtsr
9MSBAAY0PUAaXvAlTpKG6G9Uz+V3NCyd
-----END CERTIFICATE-----`

// extendedKeyMaterial returns the shared test key material.
func extendedKeyMaterial() (priv, pub, ca string) {
	return testMASQUEPrivateKey, testMASQUEPublicKey, testOpenVPNCA
}

// testRealityPublicKey is a real x25519 public key: the backend rejects a
// malformed REALITY key at config construction.
const testRealityPublicKey = "jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0"
