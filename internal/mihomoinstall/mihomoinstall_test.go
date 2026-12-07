package mihomoinstall

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const fakeScript = "#!/bin/sh\necho \"Mihomo Meta v1.19.34 linux amd64\"\n"

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(data); err != nil {
		t.Fatalf("write gzip: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buffer.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func archiveServer(t *testing.T, body []byte, status int, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server
}

func fixedVersion(output string) func(context.Context, string) (string, error) {
	return func(context.Context, string) (string, error) { return output, nil }
}

func TestAssetForPinnedReleases(t *testing.T) {
	tests := []struct {
		goarch string
		name   string
		sha256 string
	}{
		{
			goarch: "amd64",
			name:   "mihomo-linux-amd64-v1.19.34.gz",
			sha256: "223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc",
		},
		{
			goarch: "arm64",
			name:   "mihomo-linux-arm64-v1.19.34.gz",
			sha256: "daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f",
		},
	}
	for _, test := range tests {
		t.Run(test.goarch, func(t *testing.T) {
			archive, err := assetFor("linux", test.goarch)
			if err != nil {
				t.Fatalf("assetFor() error = %v", err)
			}
			if archive.name != test.name || archive.sha256 != test.sha256 {
				t.Fatalf("asset = %+v, want name %s sha256 %s", archive, test.name, test.sha256)
			}
		})
	}
	if _, err := assetFor("darwin", "amd64"); err == nil {
		t.Fatal("assetFor(darwin/amd64) error = nil, want unsupported platform")
	}
}

func TestInstallSuccess(t *testing.T) {
	payload := []byte(fakeScript)
	archive := gzipBytes(t, payload)
	server := archiveServer(t, archive, http.StatusOK, nil)
	dir := t.TempDir()

	result, err := Install(context.Background(), Options{
		Dir:          dir,
		HTTPClient:   server.Client(),
		GOOS:         "linux",
		GOARCH:       "amd64",
		BaseURL:      server.URL,
		VersionCheck: fixedVersion("Mihomo Meta v1.19.34 linux amd64"),
		checksum:     sha256Hex(archive),
	})
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	wantPath := filepath.Join(dir, "mihomo")
	if result.Path != wantPath || result.Version != Version {
		t.Fatalf("result = %+v, want path %s version %s", result, wantPath, Version)
	}
	if result.AlreadyInstalled || result.Replaced {
		t.Fatalf("result = %+v, want a fresh install", result)
	}
	info, err := os.Stat(wantPath)
	if err != nil {
		t.Fatalf("stat installed binary: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o755 {
		t.Fatalf("mode = %o, want 0755", perm)
	}
	got, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read installed binary: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("installed content = %q, want %q", got, payload)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read install dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "mihomo" {
		t.Fatalf("install dir entries = %v, want only mihomo", entries)
	}
}

func TestInstallChecksumMismatchLeavesNothing(t *testing.T) {
	archive := gzipBytes(t, []byte(fakeScript))
	server := archiveServer(t, archive, http.StatusOK, nil)
	dir := t.TempDir()

	_, err := Install(context.Background(), Options{
		Dir:          dir,
		HTTPClient:   server.Client(),
		GOOS:         "linux",
		GOARCH:       "amd64",
		BaseURL:      server.URL,
		VersionCheck: fixedVersion("Mihomo Meta v1.19.34"),
	})
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("Install() error = %v, want sha256 mismatch", err)
	}
	assertEmptyDir(t, dir)
}

func TestInstallExistingPinnedVersionShortCircuits(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "mihomo")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatalf("write existing binary: %v", err)
	}
	var hits atomic.Int32
	server := archiveServer(t, []byte("unused"), http.StatusOK, &hits)

	result, err := Install(context.Background(), Options{
		Dir:          dir,
		HTTPClient:   server.Client(),
		GOOS:         "linux",
		GOARCH:       "amd64",
		BaseURL:      server.URL,
		VersionCheck: fixedVersion("Mihomo Meta v1.19.34 linux amd64"),
	})
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if !result.AlreadyInstalled || result.Replaced {
		t.Fatalf("result = %+v, want already installed", result)
	}
	if hits.Load() != 0 {
		t.Fatalf("server was hit %d times for an already-installed binary", hits.Load())
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read existing binary: %v", err)
	}
	if string(content) != "old" {
		t.Fatalf("existing binary was modified: %q", content)
	}
}

func TestInstallExistingDifferentVersionRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "mihomo")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatalf("write existing binary: %v", err)
	}
	var hits atomic.Int32
	server := archiveServer(t, []byte("unused"), http.StatusOK, &hits)

	_, err := Install(context.Background(), Options{
		Dir:          dir,
		HTTPClient:   server.Client(),
		GOOS:         "linux",
		GOARCH:       "amd64",
		BaseURL:      server.URL,
		VersionCheck: fixedVersion("Mihomo Meta v0.0.1"),
	})
	if err == nil || !strings.Contains(err.Error(), "different or unknown version") {
		t.Fatalf("Install() error = %v, want refusal for a different version", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("server was hit %d times despite refusing to replace", hits.Load())
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read existing binary: %v", err)
	}
	if string(content) != "old" {
		t.Fatalf("existing binary was modified: %q", content)
	}
}

func TestInstallForceReplacesDifferentVersion(t *testing.T) {
	payload := []byte(fakeScript)
	archive := gzipBytes(t, payload)
	server := archiveServer(t, archive, http.StatusOK, nil)
	dir := t.TempDir()
	target := filepath.Join(dir, "mihomo")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatalf("write existing binary: %v", err)
	}

	result, err := Install(context.Background(), Options{
		Dir:        dir,
		Force:      true,
		HTTPClient: server.Client(),
		GOOS:       "linux",
		GOARCH:     "amd64",
		BaseURL:    server.URL,
		VersionCheck: func(_ context.Context, path string) (string, error) {
			if path == target {
				return "Mihomo Meta v0.0.1", nil
			}
			return "Mihomo Meta v1.19.34", nil
		},
		checksum: sha256Hex(archive),
	})
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if !result.Replaced || result.AlreadyInstalled {
		t.Fatalf("result = %+v, want replaced", result)
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read replaced binary: %v", err)
	}
	if !bytes.Equal(content, payload) {
		t.Fatalf("replaced content = %q, want %q", content, payload)
	}
}

func TestInstallUnsupportedPlatform(t *testing.T) {
	var hits atomic.Int32
	server := archiveServer(t, []byte("unused"), http.StatusOK, &hits)
	dir := t.TempDir()

	_, err := Install(context.Background(), Options{
		Dir:        dir,
		HTTPClient: server.Client(),
		GOOS:       "linux",
		GOARCH:     "riscv64",
		BaseURL:    server.URL,
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported platform linux/riscv64") {
		t.Fatalf("Install() error = %v, want unsupported platform", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("server was hit %d times for an unsupported platform", hits.Load())
	}
	assertEmptyDir(t, dir)
}

func TestInstallHTTPErrorLeavesNothing(t *testing.T) {
	server := archiveServer(t, nil, http.StatusNotFound, nil)
	dir := t.TempDir()

	_, err := Install(context.Background(), Options{
		Dir:          dir,
		HTTPClient:   server.Client(),
		GOOS:         "linux",
		GOARCH:       "amd64",
		BaseURL:      server.URL,
		VersionCheck: fixedVersion("Mihomo Meta v1.19.34"),
	})
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("Install() error = %v, want HTTP 404 failure", err)
	}
	assertEmptyDir(t, dir)
}

func TestInstallRejectsUnexpectedDownloadedVersion(t *testing.T) {
	archive := gzipBytes(t, []byte(fakeScript))
	server := archiveServer(t, archive, http.StatusOK, nil)
	dir := t.TempDir()

	_, err := Install(context.Background(), Options{
		Dir:          dir,
		HTTPClient:   server.Client(),
		GOOS:         "linux",
		GOARCH:       "amd64",
		BaseURL:      server.URL,
		VersionCheck: fixedVersion("Mihomo Meta v0.0.1"),
		checksum:     sha256Hex(archive),
	})
	if err == nil || !strings.Contains(err.Error(), "did not report "+Version) {
		t.Fatalf("Install() error = %v, want version verification failure", err)
	}
	assertEmptyDir(t, dir)
}

func TestInstallRejectsOversizedDecompressedArchive(t *testing.T) {
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := io.CopyN(writer, zeroReader{}, maxDecodedSize+1); err != nil {
		t.Fatalf("write oversized gzip: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close oversized gzip: %v", err)
	}
	server := archiveServer(t, compressed.Bytes(), http.StatusOK, nil)
	dir := t.TempDir()

	_, err := Install(context.Background(), Options{
		Dir:          dir,
		HTTPClient:   server.Client(),
		GOOS:         "linux",
		GOARCH:       "amd64",
		BaseURL:      server.URL,
		VersionCheck: fixedVersion("Mihomo Meta v1.19.34"),
		checksum:     sha256Hex(compressed.Bytes()),
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds 128 MiB") {
		t.Fatalf("Install() error = %v, want decompressed-size cap", err)
	}
	assertEmptyDir(t, dir)
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("dir entries = %v, want no target or temp files", entries)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
