package subscription

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPFetcherRejectsHTTPSDowngradeRedirect(t *testing.T) {
	var plainRequests atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plainRequests.Add(1)
		_, _ = w.Write([]byte("secret-payload"))
	}))
	defer plain.Close()

	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusFound)
	}))
	defer tlsServer.Close()

	fetcher := NewHTTPFetcher(HTTPOptions{
		Timeout:      time.Second,
		MaxAttempts:  1,
		RetryBackoff: time.Millisecond,
		Transport:    tlsServer.Client().Transport,
	})
	_, err := fetcher.Fetch(context.Background(), tlsServer.URL, FetchOptions{})
	if err == nil {
		t.Fatalf("Fetch() error = nil, want HTTPS-to-HTTP redirect rejection")
	}
	if plainRequests.Load() != 0 {
		t.Fatalf("plain HTTP redirect target was contacted %d times", plainRequests.Load())
	}
	if strings.Contains(err.Error(), plain.URL) || strings.Contains(err.Error(), tlsServer.URL) {
		t.Fatalf("error leaked redirect URLs: %q", err)
	}
}

func TestHTTPFetcherRejectsInvalidProxyConfiguration(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("payload"))
	}))
	defer server.Close()

	for _, proxyURL := range []string{
		"://not-a-url",
		"http://127.0.0.1:1",
		"socks5://",
		"socks5://127.0.0.1:not-a-port",
	} {
		t.Run(proxyURL, func(t *testing.T) {
			fetcher := NewHTTPFetcher(HTTPOptions{
				Timeout:     time.Second,
				ProxyURL:    proxyURL,
				MaxAttempts: 1,
			})
			_, err := fetcher.Fetch(context.Background(), server.URL, FetchOptions{})
			if err == nil {
				t.Fatalf("Fetch() error = nil, want invalid proxy configuration error")
			}
			if !strings.Contains(strings.ToLower(err.Error()), "proxy") {
				t.Fatalf("error = %q, want proxy configuration error", err)
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("direct fallback contacted the subscription server %d times", requests.Load())
	}
}

func TestHTTPFetcherRejectsUnsupportedRedirectScheme(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "file:///etc/passwd")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()

	fetcher := NewHTTPFetcher(HTTPOptions{Timeout: time.Second, MaxAttempts: 1})
	_, err := fetcher.Fetch(context.Background(), server.URL, FetchOptions{})
	if err == nil {
		t.Fatalf("Fetch() error = nil, want unsupported redirect scheme rejection")
	}
	if strings.Contains(err.Error(), "/etc/passwd") {
		t.Fatalf("error leaked redirect target: %q", err)
	}
}
