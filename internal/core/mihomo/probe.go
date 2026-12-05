package mihomo

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

const maxProbeHeaderBytes = 64 * 1024

type measureOptions struct {
	proxyAddress string
	auth         *socksAuth
	rootCAs      *x509.CertPool
	userAgent    string
}

// probeNode runs req.Samples cold requests through the supplied SOCKS endpoint.
// Each sample uses a fresh connection, so connection setup and TLS handshake
// are always included in the measured latency.
func probeNode(ctx context.Context, req core.ProbeRequest, opts measureOptions) core.ProbeResult {
	started := time.Now()
	result := core.ProbeResult{
		NodeID:    req.NodeID,
		Kind:      req.Kind,
		Target:    req.URL,
		StartedAt: started,
	}
	samples := req.Samples
	if samples <= 0 {
		samples = 1
	}
	var successes []time.Duration
	lastStatus := 0
	successStatus := 0
	lastFailure := core.ProbeFailureNone
	for i := 0; i < samples; i++ {
		if err := ctx.Err(); err != nil {
			if lastFailure == core.ProbeFailureNone {
				lastFailure = categorizeError(err)
			}
			break
		}
		sample := measureOnce(ctx, opts, req.URL, req.ExpectedStatus)
		result.Samples = append(result.Samples, sample)
		if sample.StatusCode != 0 {
			lastStatus = sample.StatusCode
		}
		if sample.OK {
			successes = append(successes, sample.Latency)
			successStatus = sample.StatusCode
			lastFailure = core.ProbeFailureNone
			continue
		}
		if sample.Failure != core.ProbeFailureNone {
			lastFailure = sample.Failure
		}
	}
	result.FinishedAt = time.Now()
	if successStatus != 0 {
		result.StatusCode = successStatus
	} else {
		result.StatusCode = lastStatus
	}
	if len(successes) > 0 {
		result.Latency = median(successes)
		result.HasLatency = true
		result.Failure = core.ProbeFailureNone
		return result
	}
	result.Failure = lastFailure
	if result.Failure == core.ProbeFailureNone {
		result.Failure = core.ProbeFailureNetwork
	}
	return result
}

func measureOnce(ctx context.Context, opts measureOptions, rawURL string, expected int) core.ProbeSample {
	started := time.Now()
	sample := core.ProbeSample{}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		sample.Failure = core.ProbeFailureNetwork
		return sample
	}
	host := parsed.Hostname()
	port := 443
	if parsed.Scheme == "http" {
		port = 80
	}
	if parsed.Port() != "" {
		port, err = strconv.Atoi(parsed.Port())
		if err != nil {
			sample.Failure = core.ProbeFailureNetwork
			return sample
		}
	}
	conn, err := dialSOCKS5(ctx, opts.proxyAddress, opts.auth, host, port)
	if err != nil {
		sample.Failure = categorizeWithContext(ctx, err)
		return sample
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	stream := io.ReadWriter(conn)
	if parsed.Scheme == "https" {
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName: host,
			RootCAs:    opts.rootCAs,
			MinVersion: tls.VersionTLS12,
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			sample.Failure = categorizeWithContext(ctx, err)
			return sample
		}
		stream = tlsConn
	}

	requestURI := parsed.RequestURI()
	if requestURI == "" {
		requestURI = "/"
	}
	if strings.ContainsAny(requestURI, "\r\n") || strings.ContainsAny(parsed.Host, "\r\n") {
		sample.Failure = core.ProbeFailureNetwork
		return sample
	}
	userAgent := opts.userAgent
	if userAgent == "" {
		userAgent = "Kurcl-Probe/1"
	}
	request := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: %s\r\nAccept: */*\r\nConnection: close\r\n\r\n",
		requestURI, parsed.Host, userAgent)
	if _, err := io.WriteString(stream, request); err != nil {
		sample.Failure = categorizeWithContext(ctx, err)
		return sample
	}
	response, err := http.ReadResponse(bufio.NewReader(io.LimitReader(stream, maxProbeHeaderBytes)), &http.Request{Method: http.MethodGet})
	if err != nil {
		sample.Failure = categorizeWithContext(ctx, err)
		return sample
	}
	sample.Latency = time.Since(started)
	sample.StatusCode = response.StatusCode
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	_ = response.Body.Close()
	if response.StatusCode != expected {
		sample.Failure = core.ProbeFailureHTTPStatus
		return sample
	}
	sample.OK = true
	return sample
}

func categorizeWithContext(ctx context.Context, err error) core.ProbeFailureCategory {
	if ctx != nil && ctx.Err() != nil {
		return categorizeError(ctx.Err())
	}
	return categorizeError(err)
}

func categorizeError(err error) core.ProbeFailureCategory {
	if err == nil {
		return core.ProbeFailureNone
	}
	if errors.Is(err, context.Canceled) {
		return core.ProbeFailureCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return core.ProbeFailureTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return core.ProbeFailureTimeout
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return core.ProbeFailureDNS
	}
	var unknownAuthority x509.UnknownAuthorityError
	if errors.As(err, &unknownAuthority) {
		return core.ProbeFailureTLS
	}
	var hostnameErr x509.HostnameError
	if errors.As(err, &hostnameErr) {
		return core.ProbeFailureTLS
	}
	var invalidCert x509.CertificateInvalidError
	if errors.As(err, &invalidCert) {
		return core.ProbeFailureTLS
	}
	var certVerify *tls.CertificateVerificationError
	if errors.As(err, &certVerify) {
		return core.ProbeFailureTLS
	}
	if strings.Contains(err.Error(), "tls:") || strings.Contains(err.Error(), "x509:") {
		return core.ProbeFailureTLS
	}
	return core.ProbeFailureNetwork
}

func median(values []time.Duration) time.Duration {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}
