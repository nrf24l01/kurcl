package mihomo

import (
	"context"
	"crypto/x509"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

type fakeSOCKS struct {
	listener net.Listener
	auth     *socksAuth
	wg       sync.WaitGroup
}

func startFakeSOCKS(t *testing.T, auth *socksAuth) *fakeSOCKS {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	server := &fakeSOCKS{listener: listener, auth: auth}
	server.wg.Add(1)
	go func() {
		defer server.wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			server.wg.Add(1)
			go func() {
				defer server.wg.Done()
				server.handle(conn)
			}()
		}
	}()
	t.Cleanup(server.Close)
	return server
}

func (s *fakeSOCKS) Addr() string { return s.listener.Addr().String() }

func (s *fakeSOCKS) Close() {
	_ = s.listener.Close()
	s.wg.Wait()
}

func (s *fakeSOCKS) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil || header[0] != 5 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	method := byte(0x00)
	if s.auth != nil {
		method = 0x02
	}
	offered := false
	for _, candidate := range methods {
		if candidate == method {
			offered = true
		}
	}
	if !offered {
		_, _ = conn.Write([]byte{5, 0xFF})
		return
	}
	if _, err := conn.Write([]byte{5, method}); err != nil {
		return
	}
	if method == 0x02 {
		version := make([]byte, 1)
		if _, err := io.ReadFull(conn, version); err != nil {
			return
		}
		userLen := make([]byte, 1)
		if _, err := io.ReadFull(conn, userLen); err != nil {
			return
		}
		user := make([]byte, int(userLen[0]))
		if _, err := io.ReadFull(conn, user); err != nil {
			return
		}
		passLen := make([]byte, 1)
		if _, err := io.ReadFull(conn, passLen); err != nil {
			return
		}
		pass := make([]byte, int(passLen[0]))
		if _, err := io.ReadFull(conn, pass); err != nil {
			return
		}
		if string(user) != s.auth.Username || string(pass) != s.auth.Password {
			_, _ = conn.Write([]byte{1, 1})
			return
		}
		_, _ = conn.Write([]byte{1, 0})
	}

	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil {
		return
	}
	if request[1] != 0x01 {
		_, _ = conn.Write([]byte{5, 0x07, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	host, err := readSOCKSAddress(conn, request[3])
	if err != nil {
		return
	}
	portBytes := make([]byte, 2)
	if _, err := io.ReadFull(conn, portBytes); err != nil {
		return
	}
	port := int(binary.BigEndian.Uint16(portBytes))
	target, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		_, _ = conn.Write([]byte{5, 0x05, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer target.Close()
	if _, err := conn.Write([]byte{5, 0x00, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(target, conn)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, target)
		done <- struct{}{}
	}()
	<-done
}

func readSOCKSAddress(conn net.Conn, atyp byte) (string, error) {
	switch atyp {
	case 0x01:
		raw := make([]byte, 4)
		if _, err := io.ReadFull(conn, raw); err != nil {
			return "", err
		}
		return net.IP(raw).String(), nil
	case 0x04:
		raw := make([]byte, 16)
		if _, err := io.ReadFull(conn, raw); err != nil {
			return "", err
		}
		return net.IP(raw).String(), nil
	case 0x03:
		size := make([]byte, 1)
		if _, err := io.ReadFull(conn, size); err != nil {
			return "", err
		}
		raw := make([]byte, int(size[0]))
		if _, err := io.ReadFull(conn, raw); err != nil {
			return "", err
		}
		return string(raw), nil
	default:
		return "", fmt.Errorf("unknown address type %d", atyp)
	}
}

func testTLSServer(t *testing.T) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/generate_204":
			w.WriteHeader(http.StatusNoContent)
		case "/ok":
			w.WriteHeader(http.StatusOK)
		case "/slow":
			time.Sleep(2 * time.Second)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	return server, roots
}

func TestProbeExactStatusAndMedianLatency(t *testing.T) {
	proxy := startFakeSOCKS(t, nil)
	server, roots := testTLSServer(t)
	req := core.ProbeRequest{
		NodeID: "node", Kind: core.ProbePing, URL: server.URL + "/generate_204",
		ExpectedStatus: 204, Timeout: 5 * time.Second, Samples: 3, Aggregate: core.AggregateMedian,
	}
	result := probeNode(context.Background(), req, measureOptions{proxyAddress: proxy.Addr(), rootCAs: roots})
	if result.Failure != core.ProbeFailureNone {
		t.Fatalf("Failure = %q, samples = %+v", result.Failure, result.Samples)
	}
	if !result.HasLatency || result.Latency <= 0 {
		t.Fatalf("HasLatency = %v, Latency = %s", result.HasLatency, result.Latency)
	}
	if len(result.Samples) != 3 {
		t.Fatalf("samples = %d", len(result.Samples))
	}
	for _, sample := range result.Samples {
		if !sample.OK || sample.StatusCode != 204 {
			t.Fatalf("sample = %+v", sample)
		}
	}
}

func TestProbeExactStatusMismatchIsFailure(t *testing.T) {
	proxy := startFakeSOCKS(t, nil)
	server, roots := testTLSServer(t)
	req := core.ProbeRequest{
		NodeID: "node", Kind: core.ProbeVPNConnect, URL: server.URL + "/generate_204",
		ExpectedStatus: 200, Timeout: 5 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	}
	result := probeNode(context.Background(), req, measureOptions{proxyAddress: proxy.Addr(), rootCAs: roots})
	if result.Failure != core.ProbeFailureHTTPStatus {
		t.Fatalf("Failure = %q, want http_status", result.Failure)
	}
	if result.HasLatency {
		t.Fatalf("HasLatency = true for a status mismatch")
	}
	if result.StatusCode != 204 {
		t.Fatalf("StatusCode = %d, want 204", result.StatusCode)
	}
}

func TestProbeTLSVerificationIsMandatory(t *testing.T) {
	proxy := startFakeSOCKS(t, nil)
	server, _ := testTLSServer(t)
	req := core.ProbeRequest{
		NodeID: "node", Kind: core.ProbeVPNConnect, URL: server.URL + "/generate_204",
		ExpectedStatus: 204, Timeout: 5 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	}
	result := probeNode(context.Background(), req, measureOptions{proxyAddress: proxy.Addr()})
	if result.Failure != core.ProbeFailureTLS {
		t.Fatalf("Failure = %q, want tls", result.Failure)
	}
}

func TestProbeMixedSamplesStatusReflectsSuccess(t *testing.T) {
	proxy := startFakeSOCKS(t, nil)
	var requests atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	req := core.ProbeRequest{
		NodeID: "node", Kind: core.ProbePing, URL: server.URL + "/generate_204",
		ExpectedStatus: 204, Timeout: 5 * time.Second, Samples: 3, Aggregate: core.AggregateMedian,
	}
	result := probeNode(context.Background(), req, measureOptions{proxyAddress: proxy.Addr(), rootCAs: roots})
	if result.Failure != core.ProbeFailureNone || !result.HasLatency {
		t.Fatalf("mixed-sample result = %+v, want success with latency", result)
	}
	if result.StatusCode != 204 {
		t.Fatalf("StatusCode = %d, want the successful status 204", result.StatusCode)
	}
	failures := 0
	for _, sample := range result.Samples {
		if !sample.OK {
			failures++
			if sample.Failure != core.ProbeFailureHTTPStatus {
				t.Fatalf("failed sample = %+v", sample)
			}
		}
	}
	if failures != 1 {
		t.Fatalf("failures = %d, want 1", failures)
	}
}

func TestProbeTimeoutCategory(t *testing.T) {
	proxy := startFakeSOCKS(t, nil)
	server, roots := testTLSServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	req := core.ProbeRequest{
		NodeID: "node", Kind: core.ProbePing, URL: server.URL + "/slow",
		ExpectedStatus: 204, Timeout: time.Second, Samples: 3, Aggregate: core.AggregateMedian,
	}
	result := probeNode(ctx, req, measureOptions{proxyAddress: proxy.Addr(), rootCAs: roots})
	if result.Failure != core.ProbeFailureTimeout {
		t.Fatalf("Failure = %q, want timeout (samples %+v)", result.Failure, result.Samples)
	}
	if result.HasLatency {
		t.Fatalf("HasLatency = true after timeout")
	}
}

func TestProbeNetworkFailureCategory(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	req := core.ProbeRequest{
		NodeID: "node", Kind: core.ProbeVPNConnect, URL: "https://example.com/generate_204",
		ExpectedStatus: 204, Timeout: time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	}
	result := probeNode(context.Background(), req, measureOptions{proxyAddress: address})
	if result.Failure != core.ProbeFailureNetwork {
		t.Fatalf("Failure = %q, want network", result.Failure)
	}
}

func TestDialSOCKS5Authentication(t *testing.T) {
	auth := &socksAuth{Username: "user", Password: "pass"}
	proxy := startFakeSOCKS(t, auth)
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	defer target.Close()
	port := target.Addr().(*net.TCPAddr).Port
	go func() {
		conn, err := target.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()

	if _, err := dialSOCKS5(context.Background(), proxy.Addr(), &socksAuth{Username: "user", Password: "wrong"}, "127.0.0.1", port); err == nil {
		t.Fatalf("dialSOCKS5() with wrong password error = nil")
	}
	conn, err := dialSOCKS5(context.Background(), proxy.Addr(), auth, "127.0.0.1", port)
	if err != nil {
		t.Fatalf("dialSOCKS5() error = %v", err)
	}
	_ = conn.Close()
}

func TestMedian(t *testing.T) {
	if got := median(nil); got != 0 {
		t.Fatalf("median(nil) = %s", got)
	}
	if got := median([]time.Duration{3, 1, 2}); got != 2 {
		t.Fatalf("median(3,1,2) = %s", got)
	}
	if got := median([]time.Duration{4 * time.Second, 1 * time.Second, 3 * time.Second, 2 * time.Second}); got != 2500*time.Millisecond {
		t.Fatalf("median(4,1,3,2) = %s", got)
	}
}
