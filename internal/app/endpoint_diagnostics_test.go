package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/cli"
	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/daemon"
	"github.com/Technik12345/kurcl/internal/endpointdiag"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/pkg/client"
)

type endpointFactory struct{ backend core.Core }

func (f endpointFactory) ID() string { return "fake" }

func (f endpointFactory) New(context.Context, core.FactoryConfig) (core.Core, error) {
	return f.backend, nil
}

type endpointResolver struct{ addr netip.Addr }

func (r endpointResolver) LookupIP(context.Context, string) ([]netip.Addr, error) {
	return []netip.Addr{r.addr}, nil
}

type endpointFixture struct {
	port   uint16
	caFile string
}

func startEndpointTLSFixture(t *testing.T, name string, status int) *endpointFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	caPEM, certificate := issueEndpointCertificate(t, name)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatalf("WriteFile(ca) error = %v", err)
	}
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{certificate},
		NextProtos:   []string{"http/1.1"},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	})
	server := &http.Server{Handler: handler, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = server.Serve(tls.NewListener(listener, tlsConfig)) }()
	t.Cleanup(func() { _ = server.Close() })
	return &endpointFixture{port: uint16(listener.Addr().(*net.TCPAddr).Port), caFile: caFile}
}

func startEndpointHTTPFixture(t *testing.T, status int) *endpointFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	})
	server := &http.Server{Handler: handler, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return &endpointFixture{port: uint16(listener.Addr().(*net.TCPAddr).Port)}
}

func issueEndpointCertificate(t *testing.T, name string) ([]byte, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey(ca) error = %v", err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(11),
		Subject:               pkix.Name{CommonName: "kurcl E3D test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("CreateCertificate(ca) error = %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("ParseCertificate(ca) error = %v", err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey(leaf) error = %v", err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(12),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("CreateCertificate(leaf) error = %v", err)
	}
	certificate := tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	return caPEM, certificate
}

func requireCurl(t *testing.T) {
	t.Helper()
	for _, path := range []string{"/usr/bin/curl", "/bin/curl"} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return
		}
	}
	t.Skip("system curl is not installed")
}

func TestEndpointDiagnosticEventConversionCopiesSlices(t *testing.T) {
	status := 200
	event := daemon.EndpointDiagnosticEvent{
		NodeID: "node-a",
		Final: &daemon.EndpointDiagnosticResult{
			NodeID: "node-a", Addresses: []string{"127.0.0.1"},
			Attempts: []daemon.EndpointDiagnosticAttempt{{Scheme: daemon.EndpointSchemeHTTP, Status: &status}},
		},
	}
	converted := endpointDiagnosticEventFromDaemon(event)
	if converted.Final == nil || len(converted.Final.Addresses) != 1 || len(converted.Final.Attempts) != 1 {
		t.Fatalf("converted = %+v", converted)
	}
	event.Final.Addresses[0] = "10.0.0.1"
	*event.Final.Attempts[0].Status = 500
	if converted.Final.Addresses[0] != "127.0.0.1" || *converted.Final.Attempts[0].Status != 200 {
		t.Fatalf("conversion aliased daemon-owned data: %+v", converted.Final)
	}
}

func TestNodesDiagnoseEndToEndThroughStoppedCore(t *testing.T) {
	requireCurl(t)
	httpsFixture := startEndpointTLSFixture(t, "site.test", http.StatusForbidden)
	httpFixture := startEndpointHTTPFixture(t, http.StatusOK)
	runner := endpointdiag.New(
		endpointdiag.WithResolver(endpointResolver{addr: netip.MustParseAddr("127.0.0.1")}),
		endpointdiag.WithPorts(httpsFixture.port, httpFixture.port),
		endpointdiag.WithCAFile(httpsFixture.caFile),
	)

	dir, err := os.MkdirTemp("", "kurcl-e3d-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	paths := config.Paths{
		ConfigFile:   filepath.Join(dir, "config.yaml"),
		DataDir:      filepath.Join(dir, "data"),
		DatabaseFile: filepath.Join(dir, "data", "state.db"),
		StateDir:     filepath.Join(dir, "state"),
		RuntimeDir:   filepath.Join(dir, "run"),
		DaemonSocket: filepath.Join(dir, "run", "daemon.sock"),
		CoreSocket:   filepath.Join(dir, "run", "core.sock"),
	}
	cfg := config.Default()
	cfg.Core.Type = "fake"
	cfg.Daemon.AutoConnect = false
	registry := core.NewRegistry()
	if err := registry.Register(endpointFactory{backend: fake.New(fake.Config{ID: "fake", Version: "fake-1"})}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	runtime, err := New(ctx, Options{
		Config:                   cfg,
		Paths:                    paths,
		Version:                  "test",
		Logger:                   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Registry:                 registry,
		EndpointDiagnosticRunner: runner,
	})
	if err != nil {
		t.Fatalf("app.New() error = %v", err)
	}
	n, err := node.New("endpoint fixture", node.Connection{
		Protocol:   node.ProtocolVLESS,
		Server:     "endpoint.test",
		Port:       443,
		Credential: node.Credential{UUID: "secret-uuid"},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "site.test"},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	if _, err := runtime.store.AddManualNode(ctx, n); err != nil {
		t.Fatalf("AddManualNode() error = %v", err)
	}
	if err := runtime.Start(ctx); err != nil {
		t.Fatalf("runtime.Start() error = %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		_ = runtime.Stop(stopCtx)
	})
	cl, err := client.New(ctx, client.Config{SocketPath: paths.DaemonSocket, DialTimeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("client.New() error = %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	coreStatus, err := runtime.Core().Status(ctx)
	if err != nil {
		t.Fatalf("core Status() error = %v", err)
	}
	if coreStatus.State != core.StateStopped {
		t.Fatalf("core state = %s, want stopped before direct diagnostic", coreStatus.State)
	}

	root := cli.New(cli.Options{Client: cl, Version: "test"})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"nodes", "diagnose", string(n.ID)})
	if code := cli.Execute(ctx, root); code != 0 {
		t.Fatalf("diagnose exit = %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"DIRECT", "does not determine proxy health", "Not tested",
		"HTTPS", "status=403", "HTTP", "status=200", "127.0.0.1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("diagnose output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret-uuid") {
		t.Fatalf("diagnose output leaked node credentials:\n%s", out)
	}
	coreStatus, err = runtime.Core().Status(ctx)
	if err != nil {
		t.Fatalf("core Status() after diagnostic error = %v", err)
	}
	if coreStatus.State != core.StateStopped {
		t.Fatalf("core state = %s after diagnostic, want stopped", coreStatus.State)
	}
}
