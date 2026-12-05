package subscription

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// HTTPOptions configures the default HTTP(S) fetcher.
type HTTPOptions struct {
	Timeout      time.Duration
	MaxBytes     int
	MaxAttempts  int
	RetryBackoff time.Duration
	ProxyURL     string
	UserAgent    string
	Transport    http.RoundTripper
}

// errRedirectPolicy marks a redirect rejected by policy. It is never retried.
var errRedirectPolicy = errors.New("redirect rejected")

// HTTPFetcher is a bounded, context-aware subscription fetcher. It never logs
// or embeds the raw source URL in errors.
type HTTPFetcher struct {
	client    *http.Client
	opts      HTTPOptions
	configErr error
}

// NewHTTPFetcher constructs a fetcher with safe TLS verification, bounded
// redirects and optional SOCKS5 proxying. An invalid proxy configuration makes
// every Fetch fail closed; it never falls back to a direct fetch. Callers that
// can surface configuration errors should use NewHTTPFetcherChecked.
func NewHTTPFetcher(opts HTTPOptions) *HTTPFetcher {
	fetcher, err := NewHTTPFetcherChecked(opts)
	if err != nil {
		return &HTTPFetcher{opts: opts, configErr: err}
	}
	return fetcher
}

// NewHTTPFetcherChecked is NewHTTPFetcher with an explicit configuration error.
func NewHTTPFetcherChecked(opts HTTPOptions) (*HTTPFetcher, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = 8 << 20
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 3
	}
	if opts.RetryBackoff <= 0 {
		opts.RetryBackoff = 500 * time.Millisecond
	}
	if opts.UserAgent == "" {
		opts.UserAgent = "kurcl/subscription"
	}
	transport := opts.Transport
	if transport == nil {
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.Proxy = nil // direct by default; never silently use environment proxies
		if opts.ProxyURL != "" {
			parsed, err := validateProxyURL(opts.ProxyURL)
			if err != nil {
				return nil, err
			}
			base.Proxy = http.ProxyURL(parsed)
		}
		transport = base
	} else if opts.ProxyURL != "" {
		// A caller-supplied transport still must not carry an invalid proxy
		// configuration silently. Validate it even though the transport owns it.
		if _, err := validateProxyURL(opts.ProxyURL); err != nil {
			return nil, err
		}
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   opts.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("%w: too many redirects", errRedirectPolicy)
			}
			switch req.URL.Scheme {
			case "http", "https":
			default:
				return fmt.Errorf("%w: unsupported redirect scheme", errRedirectPolicy)
			}
			if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return fmt.Errorf("%w: refusing HTTPS to HTTP downgrade", errRedirectPolicy)
			}
			return nil
		},
	}
	return &HTTPFetcher{client: client, opts: opts}, nil
}

func validateProxyURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("invalid subscription fetch proxy configuration")
	}
	switch parsed.Scheme {
	case "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("invalid subscription fetch proxy configuration: unsupported scheme")
	}
	if parsed.Port() == "" {
		return nil, fmt.Errorf("invalid subscription fetch proxy configuration: missing port")
	}
	return parsed, nil
}

// Fetch retrieves rawURL with bounded retries. Client errors are not retried.
func (f *HTTPFetcher) Fetch(ctx context.Context, rawURL string, overrides FetchOptions) (FetchResult, error) {
	if f.configErr != nil {
		return FetchResult{}, f.configErr
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return FetchResult{}, fmt.Errorf("invalid subscription URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return FetchResult{}, fmt.Errorf("subscription URL must use http or https")
	}
	timeout := f.opts.Timeout
	if overrides.Timeout > 0 {
		timeout = overrides.Timeout
	}
	maxBytes := f.opts.MaxBytes
	if overrides.MaxBytes > 0 {
		maxBytes = overrides.MaxBytes
	}
	maxAttempts := f.opts.MaxAttempts
	if overrides.MaxAttempts > 0 {
		maxAttempts = overrides.MaxAttempts
	}
	backoff := f.opts.RetryBackoff
	if overrides.RetryBackoff > 0 {
		backoff = overrides.RetryBackoff
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return FetchResult{}, sanitizeFetchError(err)
		}
		requestCtx, cancel := context.WithTimeout(ctx, timeout)
		body, status, retryable, err := f.attempt(requestCtx, rawURL, maxBytes)
		cancel()
		if err == nil {
			return FetchResult{Body: body, StatusCode: status, FetchedAt: time.Now().UTC()}, nil
		}
		lastErr = err
		if !retryable || attempt == maxAttempts {
			break
		}
		if err := sleepContext(ctx, backoff*time.Duration(attempt)); err != nil {
			return FetchResult{}, sanitizeFetchError(err)
		}
	}
	return FetchResult{}, sanitizeFetchError(lastErr)
}

func (f *HTTPFetcher) attempt(ctx context.Context, rawURL string, maxBytes int) ([]byte, int, bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, false, fmt.Errorf("build subscription request")
	}
	request.Header.Set("User-Agent", f.opts.UserAgent)
	request.Header.Set("Accept", "text/plain, application/yaml, */*")
	response, err := f.client.Do(request)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, false, err
		}
		if errors.Is(err, errRedirectPolicy) {
			return nil, 0, false, fmt.Errorf("subscription fetch redirect rejected")
		}
		return nil, 0, true, fmt.Errorf("subscription fetch failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		retryable := response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests
		return nil, response.StatusCode, retryable, fmt.Errorf("subscription fetch returned HTTP %d", response.StatusCode)
	}
	limited := io.LimitReader(response.Body, int64(maxBytes)+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, response.StatusCode, false, err
		}
		return nil, response.StatusCode, true, fmt.Errorf("read subscription body")
	}
	if len(body) > maxBytes {
		return nil, response.StatusCode, false, fmt.Errorf("subscription body exceeds %d bytes", maxBytes)
	}
	return body, response.StatusCode, false, nil
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func sanitizeFetchError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("subscription fetch timed out")
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("subscription fetch canceled")
	}
	// Never propagate a URL-bearing transport error.
	return fmt.Errorf("%s", err.Error())
}
