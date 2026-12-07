package endpointdiag

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
)

// productionPorts are the website ports checked by every diagnostic.
const (
	productionHTTPSPort = 443
	productionHTTPPort  = 80
)

// Resolver resolves the endpoint hostname to bounded IP addresses. Production
// uses the system resolver; tests may inject a deterministic resolver.
type Resolver interface {
	LookupIP(ctx context.Context, host string) ([]netip.Addr, error)
}

type runnerConfig struct {
	curlPath  string
	resolver  Resolver
	httpsPort uint16
	httpPort  uint16
	caFile    string
	limits    Limits
}

// Option configures a Runner. Options are trusted construction-time settings,
// never provider fields or user-supplied command strings.
type Option func(*runnerConfig)

// WithCurlExecutable overrides the trusted curl executable (test-only).
func WithCurlExecutable(path string) Option { return func(c *runnerConfig) { c.curlPath = path } }

// WithResolver overrides endpoint address resolution (test-only).
func WithResolver(r Resolver) Option { return func(c *runnerConfig) { c.resolver = r } }

// WithPorts overrides the website ports (test-only; production uses 443/80).
func WithPorts(httpsPort, httpPort uint16) Option {
	return func(c *runnerConfig) {
		c.httpsPort = httpsPort
		c.httpPort = httpPort
	}
}

// WithCAFile adds an explicit CA bundle for website TLS verification
// (test-only; production uses the system CA store and never AllowInsecure).
func WithCAFile(path string) Option { return func(c *runnerConfig) { c.caFile = path } }

// WithLimits overrides the production bounds (test-only).
func WithLimits(l Limits) Option { return func(c *runnerConfig) { c.limits = l } }

// Runner executes endpoint diagnostics. It is safe for concurrent use: Run
// holds no mutable state outside the local invocation.
type Runner struct {
	cfg runnerConfig
}

// New creates a Runner with production defaults unless options override them.
func New(opts ...Option) *Runner {
	cfg := runnerConfig{limits: DefaultLimits(), httpsPort: productionHTTPSPort, httpPort: productionHTTPPort}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	cfg.limits = cfg.limits.normalized()
	if cfg.httpsPort == 0 {
		cfg.httpsPort = productionHTTPSPort
	}
	if cfg.httpPort == 0 {
		cfg.httpPort = productionHTTPPort
	}
	if cfg.curlPath == "" {
		cfg.curlPath = discoverCurl()
	}
	if cfg.resolver == nil {
		cfg.resolver = systemResolver{}
	}
	return &Runner{cfg: cfg}
}

// Run executes bounded direct HTTPS 443 and HTTP 80 diagnostics for the
// website named by the node's SNI/transport Host/endpoint, pinned to the
// resolved endpoint address. It reports actual curl output and typed stage
// outcomes. A direct response never changes node health or routing state.
//
// Expected diagnostic outcomes (unavailable curl, unusable names, resolution
// failure, failed attempts, timeouts) are reported through Result without an
// error. Cancellation and emit failure return their respective errors after
// the owned curl process group is reaped.
func (r *Runner) Run(ctx context.Context, n node.Node, emit func(Event) error) (result Result, err error) {
	started := time.Now()
	defer func() { result.Elapsed = time.Since(started) }()
	result.NodeID = n.ID
	if ctx == nil {
		ctx = context.Background()
	}
	if emit == nil {
		emit = func(Event) error { return nil }
	}

	name, nameErr := selectWebsiteName(n)
	if nameErr != nil {
		result.Unavailable = true
		result.UnavailableReason = nameErr.Error()
		return result, nil
	}
	result.Name = name

	endpoint, endpointErr := endpointHost(n.Server)
	if endpointErr != nil {
		result.Unavailable = true
		result.UnavailableReason = "invalid endpoint address: " + endpointErr.Error()
		return result, nil
	}

	if !isExecutableFile(r.cfg.curlPath) {
		result.Unavailable = true
		result.UnavailableReason = "curl executable not found; checked /usr/bin/curl and /bin/curl"
		return result, nil
	}

	runCtx, cancelRun := context.WithTimeout(ctx, r.cfg.limits.RunTimeout)
	defer cancelRun()

	addresses, literal, resolveErr := r.resolveEndpoint(runCtx, endpoint)
	if resolveErr != nil {
		result.ResolveErr = sanitizeLine(resolveErr.Error())
		if cbErr := emitEvent(emit, Event{
			NodeID: n.ID, Stage: StageResolve, Text: "resolve " + endpoint + ": " + result.ResolveErr,
			Elapsed: time.Since(started),
		}); cbErr != nil {
			return result, cbErr
		}
		if ctx.Err() != nil {
			result.Canceled = true
			return result, ctx.Err()
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			result.TimedOut = true
		}
		return result, nil
	}
	result.Addresses = append([]string(nil), addresses...)
	for _, address := range addresses {
		text := fmt.Sprintf("resolved endpoint %s to %s", endpoint, address)
		if literal {
			text = "using endpoint address " + address
		}
		if cbErr := emitEvent(emit, Event{
			NodeID: n.ID, Stage: StageResolve, Address: address, Text: text,
			Elapsed: time.Since(started),
		}); cbErr != nil {
			return result, cbErr
		}
	}

	budget := newTranscriptBudget(r.cfg.limits.MaxTranscriptBytes)
	for _, address := range addresses {
		for _, scheme := range []Scheme{SchemeHTTPS, SchemeHTTP} {
			if ctx.Err() != nil {
				result.Canceled = true
				return result, ctx.Err()
			}
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				result.TimedOut = true
				result.Truncated = result.Truncated || budget.truncated
				return result, nil
			}
			port := int(r.cfg.httpsPort)
			if scheme == SchemeHTTP {
				port = int(r.cfg.httpPort)
			}
			attempt, cbErr, startErr := r.runAttempt(runCtx, n.ID, name, address, scheme, port, budget, emit)
			if startErr != nil {
				if ctx.Err() != nil {
					result.Canceled = true
					return result, ctx.Err()
				}
				if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
					result.TimedOut = true
					return result, nil
				}
				result.Unavailable = true
				result.UnavailableReason = "cannot start curl: " + sanitizeLine(startErr.Error())
				return result, nil
			}
			result.Attempts = append(result.Attempts, attempt)
			if attempt.Truncated {
				result.Truncated = true
			}
			if cbErr != nil {
				return result, cbErr
			}
			if ctx.Err() != nil {
				result.Canceled = true
				return result, ctx.Err()
			}
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				result.TimedOut = true
				result.Truncated = result.Truncated || budget.truncated
				return result, nil
			}
		}
	}
	result.Truncated = result.Truncated || budget.truncated
	return result, nil
}

func selectWebsiteName(n node.Node) (string, error) {
	for _, candidate := range []string{
		strings.TrimSpace(n.Security.ServerName),
		strings.TrimSpace(n.Transport.Host),
		strings.TrimSpace(n.Server),
	} {
		if candidate == "" {
			continue
		}
		if err := validateHost(candidate); err != nil {
			return "", fmt.Errorf("invalid website name %q: %w", candidate, err)
		}
		return normalizeHost(candidate), nil
	}
	return "", errors.New("no usable endpoint hostname or SNI/Host name")
}

func endpointHost(server string) (string, error) {
	host := strings.TrimSpace(server)
	if host == "" {
		return "", errors.New("endpoint address is empty")
	}
	if err := validateHost(host); err != nil {
		return "", err
	}
	return normalizeHost(host), nil
}

// validateHost accepts a strict DNS hostname or an IP literal. Arithmetic and
// shell metacharacters, credentials, paths, queries, fragments, whitespace,
// control bytes, leading hyphens and underscore labels are rejected so a
// name can never be interpreted as a curl option or URL component.
func validateHost(host string) error {
	if host == "" {
		return errors.New("host is empty")
	}
	if len(host) > 253 {
		return errors.New("host exceeds 253 bytes")
	}
	if strings.HasPrefix(host, "[") || strings.HasSuffix(host, "]") {
		if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
			return errors.New("unbalanced IPv6 brackets")
		}
		if _, err := netip.ParseAddr(host[1 : len(host)-1]); err != nil {
			return errors.New("invalid bracketed IP address")
		}
		return nil
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" {
			return errors.New("empty DNS label")
		}
		if len(label) > 63 {
			return errors.New("DNS label exceeds 63 bytes")
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("DNS label starts or ends with a hyphen")
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' {
				continue
			}
			return fmt.Errorf("DNS label contains invalid character %q", c)
		}
	}
	return nil
}

func normalizeHost(host string) string {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host[1 : len(host)-1]
	}
	return host
}

func (r *Runner) resolveEndpoint(ctx context.Context, host string) ([]string, bool, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return []string{addr.Unmap().String()}, true, nil
	}
	resolved, err := r.cfg.resolver.LookupIP(ctx, host)
	if err != nil {
		return nil, false, err
	}
	seen := make(map[string]struct{}, len(resolved))
	addresses := make([]string, 0, len(resolved))
	for _, addr := range resolved {
		if !addr.IsValid() {
			continue
		}
		value := addr.Unmap().String()
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		addresses = append(addresses, value)
		if len(addresses) >= r.cfg.limits.MaxAddresses {
			break
		}
	}
	if len(addresses) == 0 {
		return nil, false, errors.New("resolver returned no usable addresses")
	}
	return addresses, false, nil
}

func isExecutableFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func emitEvent(emit func(Event) error, event Event) error {
	if emit == nil {
		return nil
	}
	return emit(event)
}

// Bounded readable transcript. The reserve keeps the explicit truncation
// notice inside the run-wide sanitized-text cap.
type transcriptBudget struct {
	max        int
	rawLimit   int
	used       int
	truncated  bool
	noticeSent bool
}

func newTranscriptBudget(max int) *transcriptBudget {
	if max <= 0 {
		max = DefaultLimits().MaxTranscriptBytes
	}
	reserve := max / 4
	if reserve > 256 {
		reserve = 256
	}
	if reserve < 1 {
		reserve = 1
	}
	return &transcriptBudget{max: max, rawLimit: max - reserve}
}

func (b *transcriptBudget) consume(text string) (string, bool) {
	if b.used >= b.rawLimit {
		b.truncated = true
		return "", false
	}
	remaining := b.rawLimit - b.used
	if len(text) > remaining {
		text = truncateUTF8(text, remaining)
		b.used = b.rawLimit
		b.truncated = true
		return text, text != ""
	}
	b.used += len(text)
	return text, text != ""
}

func truncateUTF8(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8Start(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
