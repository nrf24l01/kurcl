// Package mihomoinstall downloads a pinned Mihomo release and installs only
// the binary. It performs no service management and writes no configuration.
package mihomoinstall

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Version is the pinned Mihomo release installed by this package.
const Version = "v1.19.34"

const (
	binaryName             = "mihomo"
	defaultBaseURL         = "https://github.com/MetaCubeX/mihomo/releases/download/" + Version
	maxCompressedSize      = 64 << 20
	maxDecodedSize         = 128 << 20
	defaultHTTPClientLimit = 2 * time.Minute
)

// Result describes a completed install.
type Result struct {
	Path             string `json:"path"`
	Version          string `json:"version"`
	AlreadyInstalled bool   `json:"already_installed"`
	Replaced         bool   `json:"replaced"`
}

// Options configures Install. Zero values select production defaults.
type Options struct {
	Dir          string
	Force        bool
	HTTPClient   *http.Client
	GOOS         string
	GOARCH       string
	BaseURL      string
	VersionCheck func(ctx context.Context, path string) (string, error)

	// checksum overrides the pinned archive checksum. Tests use it to serve
	// synthetic archives; production callers leave it empty.
	checksum string
}

// Install downloads, verifies and atomically installs the pinned Mihomo
// binary as <Dir>/mihomo. An existing binary at the pinned version is reused
// without network access unless Force is set.
func Install(ctx context.Context, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	opts, err := opts.withDefaults()
	if err != nil {
		return Result{}, err
	}
	archive, err := assetFor(opts.GOOS, opts.GOARCH)
	if err != nil {
		return Result{}, err
	}

	target := filepath.Join(opts.Dir, binaryName)
	exists, err := fileExists(target)
	if err != nil {
		return Result{}, err
	}
	if exists {
		output, checkErr := opts.VersionCheck(ctx, target)
		current := checkErr == nil && strings.Contains(output, Version)
		switch {
		case current && !opts.Force:
			return Result{Path: target, Version: Version, AlreadyInstalled: true}, nil
		case !current && !opts.Force:
			return Result{}, fmt.Errorf("%s exists at %s with a different or unknown version; rerun with --force to replace it", binaryName, target)
		}
	}

	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return Result{}, fmt.Errorf("create install directory %s: %w", opts.Dir, err)
	}
	compressed, err := downloadArchive(ctx, opts.HTTPClient, opts.BaseURL, archive, opts.checksum)
	if err != nil {
		return Result{}, err
	}
	tmpPath, err := writeTempBinary(opts.Dir, compressed)
	if err != nil {
		return Result{}, err
	}
	installed := false
	defer func() {
		if !installed {
			_ = os.Remove(tmpPath)
		}
	}()

	// The temp file is private but must be executable for the version probe.
	if err := os.Chmod(tmpPath, 0o700); err != nil {
		return Result{}, fmt.Errorf("prepare temporary binary: %w", err)
	}
	output, err := opts.VersionCheck(ctx, tmpPath)
	if err != nil {
		return Result{}, fmt.Errorf("verify downloaded %s: %w", binaryName, err)
	}
	if !strings.Contains(output, Version) {
		return Result{}, fmt.Errorf("downloaded %s did not report %s (got %q)", binaryName, Version, firstLine(output))
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return Result{}, fmt.Errorf("set binary permissions: %w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return Result{}, fmt.Errorf("install %s at %s: %w", binaryName, target, err)
	}
	installed = true

	return Result{Path: target, Version: Version, Replaced: exists}, nil
}

func (o Options) withDefaults() (Options, error) {
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	if o.GOARCH == "" {
		o.GOARCH = runtime.GOARCH
	}
	if o.Dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Options{}, fmt.Errorf("resolve home directory: %w", err)
		}
		o.Dir = filepath.Join(home, ".local", "bin")
	}
	if o.BaseURL == "" {
		o.BaseURL = defaultBaseURL
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: defaultHTTPClientLimit}
	}
	if o.VersionCheck == nil {
		o.VersionCheck = defaultVersionCheck
	}
	return o, nil
}

type asset struct {
	name   string
	sha256 string
}

func assetFor(goos, goarch string) (asset, error) {
	if goos != "linux" {
		return asset{}, fmt.Errorf("unsupported platform %s/%s: Mihomo install supports linux/amd64 and linux/arm64", goos, goarch)
	}
	switch goarch {
	case "amd64":
		return asset{
			name:   "mihomo-linux-amd64-" + Version + ".gz",
			sha256: "223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc",
		}, nil
	case "arm64":
		return asset{
			name:   "mihomo-linux-arm64-" + Version + ".gz",
			sha256: "daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f",
		}, nil
	default:
		return asset{}, fmt.Errorf("unsupported platform %s/%s: Mihomo install supports linux/amd64 and linux/arm64", goos, goarch)
	}
}

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("inspect %s: %w", path, err)
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		text = text[:index]
	}
	if len(text) > 200 {
		text = text[:200] + "..."
	}
	return text
}
