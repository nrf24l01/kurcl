package mihomoinstall

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

const versionCheckTimeout = 10 * time.Second

func downloadArchive(ctx context.Context, client *http.Client, baseURL string, archive asset, checksumOverride string) ([]byte, error) {
	url := strings.TrimRight(baseURL, "/") + "/" + archive.name
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build request for %s: %w", archive.name, err)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", archive.name, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: unexpected HTTP status %s", archive.name, response.Status)
	}

	compressed, err := io.ReadAll(io.LimitReader(response.Body, maxCompressedSize+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", archive.name, err)
	}
	if int64(len(compressed)) > maxCompressedSize {
		return nil, fmt.Errorf("download %s: archive exceeds %d MiB", archive.name, maxCompressedSize>>20)
	}

	want := archive.sha256
	if checksumOverride != "" {
		want = checksumOverride
	}
	sum := sha256.Sum256(compressed)
	got := hex.EncodeToString(sum[:])
	if !strings.EqualFold(got, want) {
		return nil, fmt.Errorf("download %s: sha256 mismatch (got %s)", archive.name, got)
	}
	return compressed, nil
}

// writeTempBinary decompresses compressed into a private temp file in dir. The
// caller owns the returned path and must remove it unless it renames it.
func writeTempBinary(dir string, compressed []byte) (string, error) {
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return "", fmt.Errorf("open gzip archive: %w", err)
	}
	defer reader.Close()

	file, err := os.CreateTemp(dir, ".mihomo-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temporary file: %w", err)
	}
	path := file.Name()
	keep := false
	defer func() {
		_ = file.Close()
		if !keep {
			_ = os.Remove(path)
		}
	}()

	written, err := io.Copy(file, io.LimitReader(reader, maxDecodedSize+1))
	if err != nil {
		return "", fmt.Errorf("decompress archive: %w", err)
	}
	if written > maxDecodedSize {
		return "", fmt.Errorf("decompressed %s exceeds %d MiB", binaryName, maxDecodedSize>>20)
	}
	if err := file.Sync(); err != nil {
		return "", fmt.Errorf("flush temporary file: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("close temporary file: %w", err)
	}
	keep = true
	return path, nil
}

// defaultVersionCheck runs `<path> -v` directly, without a shell.
func defaultVersionCheck(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionCheckTimeout)
	defer cancel()

	output, err := exec.CommandContext(ctx, path, "-v").CombinedOutput()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return string(output), fmt.Errorf("run %s -v: %w", path, ctxErr)
		}
		return string(output), fmt.Errorf("run %s -v: %w", path, err)
	}
	return string(output), nil
}
