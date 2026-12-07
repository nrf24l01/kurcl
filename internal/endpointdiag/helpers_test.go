package endpointdiag

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
)

const (
	testSecret     = "credential-secret-marker"
	testBodySecret = "response-body-secret-marker"
)

type recordingFixture struct {
	port   uint16
	caFile string

	mu    sync.Mutex
	hosts []string
	snis  []string
}

func (f *recordingFixture) recordHost(host string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hosts = append(f.hosts, host)
}

func (f *recordingFixture) recordSNI(sni string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snis = append(f.snis, sni)
}

func (f *recordingFixture) lastHost() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.hosts) == 0 {
		return ""
	}
	return f.hosts[len(f.hosts)-1]
}

func (f *recordingFixture) lastSNI() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.snis) == 0 {
		return ""
	}
	return f.snis[len(f.snis)-1]
}

func startHTTPFixture(t *testing.T, status int, body string, largeHeaders bool) *recordingFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	fixture := &recordingFixture{port: uint16(listener.Addr().(*net.TCPAddr).Port)}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.recordHost(r.Host)
		if largeHeaders {
			for i := 0; i < 24; i++ {
				w.Header().Add(fmt.Sprintf("X-Filler-%02d", i), strings.Repeat("A", 2048))
			}
		}
		w.WriteHeader(status)
		if body != "" {
			_, _ = io.WriteString(w, body)
		}
	})
	server := &http.Server{Handler: handler, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return fixture
}

func startRedirectFixture(t *testing.T, status int, location string) *recordingFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	fixture := &recordingFixture{port: uint16(listener.Addr().(*net.TCPAddr).Port)}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.recordHost(r.Host)
		w.Header().Set("Location", location)
		w.WriteHeader(status)
	})
	server := &http.Server{Handler: handler, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return fixture
}

func startTLSFixture(t *testing.T, name string, status int, body string) *recordingFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	fixture := &recordingFixture{port: uint16(listener.Addr().(*net.TCPAddr).Port)}

	caPEM, certificate := issueTestCertificate(t, name)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatalf("WriteFile(ca) error = %v", err)
	}
	fixture.caFile = caFile

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{certificate},
		NextProtos:   []string{"http/1.1"},
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			fixture.recordSNI(hello.ServerName)
			return nil, nil
		},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.recordHost(r.Host)
		w.WriteHeader(status)
		if body != "" {
			_, _ = io.WriteString(w, body)
		}
	})
	server := &http.Server{Handler: handler, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = server.Serve(tls.NewListener(listener, tlsConfig)) }()
	t.Cleanup(func() { _ = server.Close() })
	return fixture
}

func issueTestCertificate(t *testing.T, name string) ([]byte, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey(ca) error = %v", err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "kurcl endpointdiag test CA"},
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
		SerialNumber: big.NewInt(2),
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

type stallFixture struct {
	port     uint16
	accepted chan net.Conn
	closed   chan struct{}
	once     sync.Once
}

func startStallFixture(t *testing.T) *stallFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	fixture := &stallFixture{
		port:     uint16(listener.Addr().(*net.TCPAddr).Port),
		accepted: make(chan net.Conn, 4),
		closed:   make(chan struct{}),
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			select {
			case fixture.accepted <- conn:
			default:
			}
			go func(conn net.Conn) {
				buffer := make([]byte, 256)
				for {
					if _, err := conn.Read(buffer); err != nil {
						break
					}
				}
				_ = conn.Close()
				fixture.once.Do(func() { close(fixture.closed) })
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	return fixture
}

type staticResolver struct {
	mu     sync.Mutex
	addrs  map[string][]netip.Addr
	err    error
	called []string
}

func (r *staticResolver) LookupIP(_ context.Context, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.called = append(r.called, host)
	if r.err != nil {
		return nil, r.err
	}
	addrs, ok := r.addrs[host]
	if !ok {
		return nil, fmt.Errorf("no synthetic mapping for %q", host)
	}
	return append([]netip.Addr(nil), addrs...), nil
}

func (r *staticResolver) calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.called...)
}

func makeTestNode(t *testing.T, server, sni, transportHost string) node.Node {
	t.Helper()
	connection := node.Connection{
		Protocol:   node.ProtocolVLESS,
		Server:     server,
		Port:       443,
		Credential: node.Credential{UUID: testSecret, Password: testSecret},
		Transport:  node.TransportOptions{Type: node.TransportTCP, Host: transportHost},
		Security: node.SecurityOptions{
			Mode:          node.SecurityTLS,
			ServerName:    sni,
			AllowInsecure: true,
		},
	}
	n, err := node.New("diagnostic fixture", connection)
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func requireCurl(t *testing.T) string {
	t.Helper()
	path := discoverCurl()
	if path == "" {
		t.Skip("system curl is not installed")
	}
	return path
}

func closedPort(t *testing.T) uint16 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	port := uint16(listener.Addr().(*net.TCPAddr).Port)
	_ = listener.Close()
	return port
}

func attemptFor(result Result, scheme Scheme) (Attempt, bool) {
	for _, attempt := range result.Attempts {
		if attempt.Scheme == scheme {
			return attempt, true
		}
	}
	return Attempt{}, false
}

func runCollect(ctx context.Context, runner *Runner, n node.Node) (Result, []Event, error) {
	var events []Event
	result, err := runner.Run(ctx, n, func(event Event) error {
		events = append(events, event)
		return nil
	})
	return result, events, err
}

func eventText(events []Event) string {
	var builder strings.Builder
	for _, event := range events {
		builder.WriteString(event.Text)
		builder.WriteByte('\n')
	}
	return builder.String()
}
