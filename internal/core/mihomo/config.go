package mihomo

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

const (
	defaultMaxNodes = 128
	// hardMaxNodes bounds the private loopback probe listeners (one port and
	// several file descriptors per node) so a misconfigured pool cannot exhaust
	// local resources.
	hardMaxNodes          = 512
	defaultStartTimeout   = 30 * time.Second
	defaultStopTimeout    = 10 * time.Second
	defaultAPITimeout     = 5 * time.Second
	defaultProbeTimeout   = 10 * time.Second
	defaultInitialBackoff = 500 * time.Millisecond
	defaultMaxBackoff     = 30 * time.Second
	defaultResetAfter     = 60 * time.Second
)

// Config configures the Mihomo adapter. BinaryPath is the operator-supplied
// executable; RuntimeDir must be a private, dedicated directory.
type Config struct {
	BinaryPath string
	RuntimeDir string
	Logger     *slog.Logger
	LogLevel   string

	ControllerSecret string
	MaxNodes         int
	RequiredVersion  string

	StartTimeout   time.Duration
	StopTimeout    time.Duration
	APITimeout     time.Duration
	ProbeTimeout   time.Duration
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	BackoffFactor  float64
	ResetAfter     time.Duration

	// ProbeRootCAs overrides target TLS roots for tests. Nil uses the system
	// roots; this is never affected by per-node skip-cert-verify.
	ProbeRootCAs *x509.CertPool
}

func (c Config) withDefaults() Config {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.MaxNodes <= 0 {
		c.MaxNodes = defaultMaxNodes
	}
	if c.StartTimeout <= 0 {
		c.StartTimeout = defaultStartTimeout
	}
	if c.StopTimeout <= 0 {
		c.StopTimeout = defaultStopTimeout
	}
	if c.APITimeout <= 0 {
		c.APITimeout = defaultAPITimeout
	}
	if c.ProbeTimeout <= 0 {
		c.ProbeTimeout = defaultProbeTimeout
	}
	if c.InitialBackoff <= 0 {
		c.InitialBackoff = defaultInitialBackoff
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = defaultMaxBackoff
	}
	if c.BackoffFactor < 1 {
		c.BackoffFactor = 2
	}
	if c.ResetAfter <= 0 {
		c.ResetAfter = defaultResetAfter
	}
	if c.ControllerSecret == "" {
		c.ControllerSecret = randomSecret()
	}
	if c.RequiredVersion == "" {
		c.RequiredVersion = defaultRequiredVersion
	}
	return c
}

// New constructs the adapter. It performs no filesystem or process side
// effects; Start does.
func New(cfg Config) (*Core, error) {
	if strings.TrimSpace(cfg.BinaryPath) == "" {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "mihomo.New", nil, "binary path is required")
	}
	if !filepath.IsAbs(cfg.RuntimeDir) {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "mihomo.New", nil, "runtime directory must be absolute")
	}
	cfg = cfg.withDefaults()
	if cfg.MaxNodes > hardMaxNodes {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "mihomo.New", nil,
			fmt.Sprintf("core.max_nodes %d exceeds the mihomo adapter hard cap %d (one private loopback probe listener per node)",
				cfg.MaxNodes, hardMaxNodes))
	}
	if _, ok := normalizeVersion(cfg.RequiredVersion); !ok {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "mihomo.New", nil,
			"required version must be a semantic version")
	}
	return &Core{
		cfg:      cfg,
		log:      cfg.Logger,
		state:    core.StateStopped,
		watchers: make(map[chan core.LifecycleEvent]struct{}),
	}, nil
}

// Factory registers the Mihomo backend. Runtime files are placed under
// $XDG_RUNTIME_DIR/kurcl/core (or a private per-user temporary directory).
type Factory struct{}

var _ core.Factory = Factory{}

// ID implements core.Factory.
func (Factory) ID() string { return BackendID }

// New implements core.Factory.
func (Factory) New(ctx context.Context, cfg core.FactoryConfig) (core.Core, error) {
	if err := ctx.Err(); err != nil {
		return nil, core.NewError(core.ErrorKindCanceled, "mihomo.Factory.New", err, "")
	}
	return New(Config{
		BinaryPath: cfg.BinaryPath,
		RuntimeDir: DefaultRuntimeDir(),
		Logger:     cfg.Logger,
		MaxNodes:   cfg.MaxNodes,
	})
}

// DefaultRuntimeDir returns a per-user private runtime directory.
func DefaultRuntimeDir() string {
	if runtime := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(runtime) {
		return filepath.Join(runtime, "kurcl", "core")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("kurcl-%d", os.Getuid()), "core")
}

func randomSecret() string {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failure is unrecoverable for security-sensitive paths.
		panic("mihomo: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(buf)
}
