package mihomo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

const maxAPIResponseBytes = 1 << 20

type apiClient struct {
	socket  string
	secret  string
	timeout time.Duration
	http    *http.Client
}

func newAPIClient(socket, secret string, timeout time.Duration) *apiClient {
	if timeout <= 0 {
		timeout = defaultAPITimeout
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			dialer := net.Dialer{}
			return dialer.DialContext(ctx, "unix", socket)
		},
		DisableCompression:  true,
		MaxIdleConns:        4,
		IdleConnTimeout:     30 * time.Second,
		MaxIdleConnsPerHost: 2,
	}
	return &apiClient{
		socket:  socket,
		secret:  secret,
		timeout: timeout,
		http:    &http.Client{Transport: transport},
	}
}

func (a *apiClient) closeIdle() {
	if a == nil || a.http == nil {
		return
	}
	a.http.CloseIdleConnections()
}

func (a *apiClient) do(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()

	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, core.NewError(core.ErrorKindInternal, "mihomo.api", err, "encode request")
		}
		payload = bytes.NewReader(data)
	}
	address := "http://mihomo" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, address, payload)
	if err != nil {
		return nil, core.NewError(core.ErrorKindInternal, "mihomo.api", err, "build request")
	}
	req.Header.Set("Authorization", "Bearer "+a.secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, apiTransportError(ctx, err)
	}
	return resp, nil
}

func apiTransportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		if core.IsTimeout(ctx.Err()) {
			return core.NewError(core.ErrorKindTimeout, "mihomo.api", ctx.Err(), "")
		}
		return core.NewError(core.ErrorKindCanceled, "mihomo.api", ctx.Err(), "")
	}
	return core.NewError(core.ErrorKindUnavailable, "mihomo.api", err, "controller request failed")
}

func (a *apiClient) version(ctx context.Context) (string, error) {
	resp, err := a.do(ctx, http.MethodGet, "/version", nil, nil)
	if err != nil {
		return "", err
	}
	defer drainClose(resp)
	if resp.StatusCode != http.StatusOK {
		return "", apiStatusError("version", resp)
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := decodeLimited(resp.Body, &body); err != nil {
		return "", core.NewError(core.ErrorKindUnavailable, "mihomo.version", err, "decode response")
	}
	if body.Version == "" {
		return "", core.NewError(core.ErrorKindUnavailable, "mihomo.version", nil, "empty version")
	}
	return body.Version, nil
}

type groupInfo struct {
	Name string   `json:"name"`
	Type string   `json:"type"`
	Now  string   `json:"now"`
	All  []string `json:"all"`
}

type providerInfo struct {
	Name        string `json:"name"`
	VehicleType string `json:"vehicleType"`
	Proxies     []struct {
		Name string `json:"name"`
	} `json:"proxies"`
}

func (a *apiClient) provider(ctx context.Context, name string) (providerInfo, error) {
	resp, err := a.do(ctx, http.MethodGet, "/providers/proxies/"+url.PathEscape(name), nil, nil)
	if err != nil {
		return providerInfo{}, err
	}
	defer drainClose(resp)
	if resp.StatusCode == http.StatusNotFound {
		return providerInfo{}, core.NewError(core.ErrorKindNotFound, "mihomo.provider", nil, "proxy provider not found")
	}
	if resp.StatusCode != http.StatusOK {
		return providerInfo{}, apiStatusError("provider", resp)
	}
	var info providerInfo
	if err := decodeLimited(resp.Body, &info); err != nil {
		return providerInfo{}, core.NewError(core.ErrorKindUnavailable, "mihomo.provider", err, "decode response")
	}
	return info, nil
}

func (a *apiClient) updateProvider(ctx context.Context, name string) error {
	resp, err := a.do(ctx, http.MethodPut, "/providers/proxies/"+url.PathEscape(name), nil, nil)
	if err != nil {
		return err
	}
	defer drainClose(resp)
	if resp.StatusCode != http.StatusNoContent {
		return apiStatusError("provider-update", resp)
	}
	return nil
}

func (a *apiClient) group(ctx context.Context, name string) (groupInfo, error) {
	resp, err := a.do(ctx, http.MethodGet, "/proxies/"+url.PathEscape(name), nil, nil)
	if err != nil {
		return groupInfo{}, err
	}
	defer drainClose(resp)
	if resp.StatusCode == http.StatusNotFound {
		return groupInfo{}, core.NewError(core.ErrorKindNotFound, "mihomo.group", nil, "selector group not found")
	}
	if resp.StatusCode != http.StatusOK {
		return groupInfo{}, apiStatusError("group", resp)
	}
	var info groupInfo
	if err := decodeLimited(resp.Body, &info); err != nil {
		return groupInfo{}, core.NewError(core.ErrorKindUnavailable, "mihomo.group", err, "decode response")
	}
	return info, nil
}

func (a *apiClient) selectProxy(ctx context.Context, group, name string) error {
	resp, err := a.do(ctx, http.MethodPut, "/proxies/"+url.PathEscape(group), nil, map[string]string{"name": name})
	if err != nil {
		return err
	}
	defer drainClose(resp)
	if resp.StatusCode != http.StatusNoContent {
		return apiStatusError("select", resp)
	}
	return nil
}

func (a *apiClient) reloadConfig(ctx context.Context, path string, force bool) error {
	query := url.Values{}
	query.Set("force", fmt.Sprintf("%t", force))
	resp, err := a.do(ctx, http.MethodPut, "/configs", query, map[string]string{"path": path})
	if err != nil {
		return err
	}
	defer drainClose(resp)
	if resp.StatusCode != http.StatusNoContent {
		return apiStatusError("reload", resp)
	}
	return nil
}

func (a *apiClient) stream(ctx context.Context, path string, query url.Values) (io.ReadCloser, error) {
	// Streaming requests must not inherit the short control timeout.
	reqCtx, cancel := context.WithCancel(ctx)
	address := "http://mihomo" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, address, nil)
	if err != nil {
		cancel()
		return nil, core.NewError(core.ErrorKindInternal, "mihomo.stream", err, "build request")
	}
	req.Header.Set("Authorization", "Bearer "+a.secret)
	resp, err := a.http.Do(req)
	if err != nil {
		cancel()
		return nil, apiTransportError(reqCtx, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		drainClose(resp)
		cancel()
		return nil, core.NewError(core.ErrorKindUnsupported, "mihomo.stream", nil, "stream endpoint unavailable")
	}
	if resp.StatusCode != http.StatusOK {
		err := apiStatusError("stream", resp)
		drainClose(resp)
		cancel()
		return nil, err
	}
	return &cancelReadCloser{ReadCloser: resp.Body, cancel: cancel}, nil
}

type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

func apiStatusError(op string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	message := strings.TrimSpace(string(body))
	if len(message) > 512 {
		message = message[:512]
	}
	kind := core.ErrorKindUnavailable
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		kind = core.ErrorKindInvalidConfig
	case http.StatusNotFound:
		kind = core.ErrorKindNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		kind = core.ErrorKindUnavailable
	}
	return core.NewError(kind, "mihomo."+op, nil,
		fmt.Sprintf("controller status %d: %s", resp.StatusCode, message))
}

func decodeLimited(r io.Reader, target any) error {
	data, err := io.ReadAll(io.LimitReader(r, maxAPIResponseBytes))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func drainClose(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
}
