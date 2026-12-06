package mihomo

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

const (
	hy2FixturePassword = "kurcl-hy2-fixture-password"
	hy2FixtureUser     = "kurcl"
)

// generateHysteria2ServerCert creates a deterministic self-signed certificate
// for the local Hysteria2 test inbound and returns its SHA-256 certificate pin.
func generateHysteria2ServerCert(t *testing.T, dir string) (certPath, keyPath, pin string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "kurcl-hy2-test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	certPath = filepath.Join(dir, "hy2-cert.pem")
	keyPath = filepath.Join(dir, "hy2-key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	sum := sha256.Sum256(der)
	return certPath, keyPath, hex.EncodeToString(sum[:])
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

// startHysteria2Inbound runs a second pinned Mihomo process as a local
// Hysteria2 server. It is a test fixture only; production rendering is not used.
func startHysteria2Inbound(t *testing.T, binary, dir string, port int, certPath, keyPath string) *exec.Cmd {
	t.Helper()
	configPath := filepath.Join(dir, "server.yaml")
	logPath := filepath.Join(dir, "server.log")
	config := fmt.Sprintf(`mode: rule
log-level: warning
ipv6: false
listeners:
  - name: kurcl-hy2-test
    type: hysteria2
    listen: 127.0.0.1
    port: %d
    users:
      %s: %s
    certificate: %s
    private-key: %s
    alpn: [h3]
rules:
  - MATCH,DIRECT
`, port, hy2FixtureUser, hy2FixturePassword, certPath, keyPath)
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write server config: %v", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatalf("open server log: %v", err)
	}
	cmd := exec.Command(binary, "-d", dir, "-f", configPath)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		t.Fatalf("start Hysteria2 inbound: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			done := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		}
		logFile.Close()
	})
	return cmd
}

func pinnedHysteria2Node(t *testing.T, name string, port int, pin string, insecure bool) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol:   node.ProtocolHysteria2,
		Server:     "127.0.0.1",
		Port:       uint16(port),
		Credential: node.Credential{Password: hy2FixturePassword},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security: node.SecurityOptions{
			Mode:              node.SecurityTLS,
			ServerName:        "localhost",
			ALPN:              []string{"h3"},
			CertificateSHA256: pin,
			AllowInsecure:     insecure,
		},
	})
	if err != nil {
		t.Fatalf("node.New(%s): %v", name, err)
	}
	return n
}

func wrongPin(pin string) string {
	if pin[0] == '0' {
		return "1" + pin[1:]
	}
	return "0" + pin[1:]
}

func serverLogTail(path string, limit int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > limit {
		data = data[len(data)-limit:]
	}
	return string(data)
}

// TestMihomoHysteria2CertificatePinEndToEnd proves the certificate pin is
// enforced against a real pinned-Mihomo Hysteria2 inbound, including when TLS
// chain verification is explicitly disabled (insecure=1).
func TestMihomoHysteria2CertificatePinEndToEnd(t *testing.T) {
	binary := requirePinnedMihomo(t)
	base := t.TempDir()
	serverDir := filepath.Join(base, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	certPath, keyPath, pin := generateHysteria2ServerCert(t, serverDir)
	serverPort := freeUDPPort(t)
	startHysteria2Inbound(t, binary, serverDir, serverPort, certPath, keyPath)

	target := newCountingHTTPS(t)
	runtimeDir := filepath.Join(base, "core")
	coreImpl, err := New(Config{
		BinaryPath:     binary,
		RuntimeDir:     runtimeDir,
		StartTimeout:   45 * time.Second,
		StopTimeout:    10 * time.Second,
		APITimeout:     5 * time.Second,
		ProbeTimeout:   8 * time.Second,
		ProbeRootCAs:   target.roots,
		InitialBackoff: 200 * time.Millisecond,
		MaxBackoff:     2 * time.Second,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	correct := pinnedHysteria2Node(t, "hy2 correct pin", serverPort, pin, true)
	wrong := pinnedHysteria2Node(t, "hy2 wrong pin", serverPort, wrongPin(pin), true)
	socksPort := freeTCPPort(t)
	if err := coreImpl.Start(ctx, core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{correct, wrong},
		Listener:   core.ListenerConfig{Socks5Address: fmt.Sprintf("127.0.0.1:%d", socksPort)},
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer stopCancel()
		if err := coreImpl.Stop(stopCtx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}()

	diagnostics, err := coreImpl.Diagnostics(ctx)
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if diagnostics.InstalledVersion != "1.19.34" {
		t.Fatalf("Diagnostics.InstalledVersion = %q, want 1.19.34", diagnostics.InstalledVersion)
	}
	if diagnostics.VersionCheck.Availability != core.AvailabilityReady {
		t.Fatalf("Diagnostics.VersionCheck = %+v, want READY", diagnostics.VersionCheck)
	}
	if diagnostics.ProcessState != core.StateReady && diagnostics.ProcessState != core.StateDegraded {
		t.Fatalf("Diagnostics.ProcessState = %q", diagnostics.ProcessState)
	}
	hy2Capability := capabilityByName(t, diagnostics.Capabilities, "protocol:hysteria2")
	if hy2Capability.Support != core.SupportSupported || hy2Capability.Availability != core.AvailabilityReady {
		t.Fatalf("Diagnostics hysteria2 capability = %+v, want SUPPORTED/READY", hy2Capability)
	}

	// The local inbound may need a moment before its QUIC listener accepts.
	if err := coreImpl.Select(ctx, correct.ID); err != nil {
		t.Fatalf("Select(correct): %v", err)
	}
	request := core.ProbeRequest{
		NodeID: correct.ID, Kind: core.ProbeVPNConnect, URL: target.URL("/generate_204"),
		ExpectedStatus: 204, Timeout: 8 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
		VerifyProductionPath: true,
	}
	var result core.ProbeResult
	deadline := time.Now().Add(45 * time.Second)
	for {
		result, err = coreImpl.Probe(ctx, request)
		if err != nil {
			t.Fatalf("Probe(correct, production): %v", err)
		}
		if result.Failure == core.ProbeFailureNone && result.StatusCode == 204 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("correct pin never routed: %+v; server log tail: %s", result,
				serverLogTail(filepath.Join(serverDir, "server.log"), 2048))
		}
		time.Sleep(300 * time.Millisecond)
	}
	if !result.HasLatency {
		t.Fatalf("correct pin result has no latency: %+v", result)
	}
	before := target.Count()
	if before == 0 {
		t.Fatalf("correct pin did not reach the controlled HTTPS target")
	}

	// A wrong pin must fail even though insecure=1 skips chain verification.
	if err := coreImpl.Select(ctx, wrong.ID); err != nil {
		t.Fatalf("Select(wrong): %v", err)
	}
	wrongNodeBound, err := coreImpl.Probe(ctx, core.ProbeRequest{
		NodeID: wrong.ID, Kind: core.ProbePing, URL: target.URL("/generate_204"),
		ExpectedStatus: 204, Timeout: 8 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	})
	if err != nil {
		t.Fatalf("Probe(wrong, node-bound): %v", err)
	}
	if wrongNodeBound.Failure == core.ProbeFailureNone {
		t.Fatalf("wrong pin unexpectedly succeeded on the node-bound path: %+v", wrongNodeBound)
	}
	wrongProduction, err := coreImpl.Probe(ctx, core.ProbeRequest{
		NodeID: wrong.ID, Kind: core.ProbeVPNConnect, URL: target.URL("/generate_204"),
		ExpectedStatus: 204, Timeout: 8 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
		VerifyProductionPath: true,
	})
	if err != nil {
		t.Fatalf("Probe(wrong, production): %v", err)
	}
	if wrongProduction.Failure == core.ProbeFailureNone {
		t.Fatalf("wrong pin unexpectedly routed production traffic: %+v", wrongProduction)
	}
	if got := target.Count(); got != before {
		t.Fatalf("wrong pin reached the target: count %d -> %d", before, got)
	}

	// The correct pin still works after the failed attempt.
	if err := coreImpl.Select(ctx, correct.ID); err != nil {
		t.Fatalf("Select(correct, second): %v", err)
	}
	again, err := coreImpl.Probe(ctx, request)
	if err != nil {
		t.Fatalf("Probe(correct, second): %v", err)
	}
	if again.Failure != core.ProbeFailureNone || again.StatusCode != 204 {
		t.Fatalf("correct pin stopped working: %+v", again)
	}
}
