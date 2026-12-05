package mihomo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/supervisor"
)

// Core is the Mihomo adapter. All mutating operations are serialized.
type Core struct {
	cfg Config
	log *slog.Logger

	opMu sync.Mutex
	mu   sync.Mutex

	started         bool
	state           core.State
	generation      uint64
	current         core.RuntimeConfig
	listeners       map[node.ID]probeListener
	selected        node.ID
	version         string
	since           time.Time
	watchFrom       time.Time
	lastError       string
	socksVerifiedAt time.Time

	redactor    func(string) string
	sup         *supervisor.Supervisor
	api         *apiClient
	lockFile    *os.File
	watchCtx    context.Context
	watchCancel context.CancelFunc
	watchers    map[chan core.LifecycleEvent]struct{}
}

var _ core.Core = (*Core)(nil)

// ID implements core.Core.
func (c *Core) ID() string { return BackendID }

// Version implements core.Core.
func (c *Core) Version(ctx context.Context) (string, error) {
	c.mu.Lock()
	version := c.version
	started := c.started
	api := c.api
	c.mu.Unlock()
	if version != "" {
		return version, nil
	}
	if !started || api == nil {
		return "", core.NewError(core.ErrorKindNotReady, "mihomo.Version", nil, "core is not running")
	}
	value, err := api.version(ctx)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.version = value
	c.mu.Unlock()
	return value, nil
}

// Capabilities implements core.Core with a truthful inventory.
func (c *Core) Capabilities(ctx context.Context) (core.Capabilities, error) {
	if err := ctx.Err(); err != nil {
		return core.Capabilities{}, core.NewError(core.ErrorKindCanceled, "mihomo.Capabilities", err, "")
	}
	protocols := map[node.Protocol]core.ProtocolCapability{}
	for _, protocol := range []node.Protocol{
		node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan,
		node.ProtocolHysteria2, node.ProtocolShadowsocks, node.ProtocolTUIC,
	} {
		protocols[protocol] = core.ProtocolCapability{Supported: true}
	}
	return core.Capabilities{
		Protocols: protocols,
		Reload: core.ReloadCapability{
			Supported:        true,
			Atomic:           false,
			DisruptsSessions: true,
			Reason:           "Mihomo ApplyConfig is not transactional; Kurcl validates, verifies and rolls back best-effort",
		},
		Streams:      core.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
		Probe:        core.ProbeCapabilities{Supported: true, ExactHTTPStatus: true, Latency: true},
		Select:       true,
		Reject:       core.RejectCapability{Supported: true, StopsListener: false},
		UDPAssociate: false,
		MaxNodes:     c.cfg.MaxNodes,
	}, nil
}

// Supports implements core.Core.
func (c *Core) Supports(n node.Node) core.SupportResult { return supportNode(n) }

// Validate implements core.Core. It is side-effect free.
func (c *Core) Validate(ctx context.Context, cfg core.RuntimeConfig) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "mihomo.Validate", err, "")
	}
	return validateRuntime(cfg, c.cfg.MaxNodes)
}

// Status implements core.Core without network I/O.
func (c *Core) Status(ctx context.Context) (core.Status, error) {
	if err := ctx.Err(); err != nil {
		return core.Status{}, core.NewError(core.ErrorKindCanceled, "mihomo.Status", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	status := core.Status{
		CoreID:    BackendID,
		State:     c.state,
		Version:   c.version,
		Selected:  c.selected,
		Since:     c.since,
		LastError: c.lastError,
	}
	if c.sup != nil {
		status.PID = c.sup.PID()
	}
	address := c.current.Listener.Socks5Address
	if address != "" {
		status.Listeners = append(status.Listeners, core.ListenerStatus{
			Name:       "socks5",
			Network:    "tcp",
			Address:    address,
			Listening:  c.state.Ready(),
			VerifiedAt: c.socksVerifiedAt,
		})
	}
	return status, nil
}

// Select implements core.Core. A failed confirmation leaves production rejected.
func (c *Core) Select(ctx context.Context, id node.ID) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "mihomo.Select", err, "")
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()

	c.mu.Lock()
	ready := c.started && c.state.Ready()
	api := c.api
	known := containsNode(c.current.Nodes, id)
	c.mu.Unlock()
	if !ready || api == nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.Select", nil, "core is not ready")
	}
	if !known {
		return core.NewError(core.ErrorKindNotFound, "mihomo.Select", nil, "node is not loaded")
	}
	name := proxyName(id)
	if err := api.selectProxy(ctx, SelectGroup, name); err != nil {
		return err
	}
	info, err := api.group(ctx, SelectGroup)
	if err != nil {
		return err
	}
	if info.Now != name {
		_ = api.selectProxy(ctx, SelectGroup, RejectProxy)
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Select", nil,
			fmt.Sprintf("selection confirmation mismatch: got %q, want %q", info.Now, name))
	}
	c.mu.Lock()
	c.selected = id
	c.mu.Unlock()
	return nil
}

// Selected implements core.Core.
func (c *Core) Selected(ctx context.Context) (core.Selection, error) {
	if err := ctx.Err(); err != nil {
		return core.Selection{}, core.NewError(core.ErrorKindCanceled, "mihomo.Selected", err, "")
	}
	c.mu.Lock()
	ready := c.started && c.state.Ready()
	api := c.api
	generation := c.generation
	c.mu.Unlock()
	if !ready || api == nil {
		return core.Selection{}, core.NewError(core.ErrorKindNotReady, "mihomo.Selected", nil, "core is not ready")
	}
	info, err := api.group(ctx, SelectGroup)
	if err != nil {
		return core.Selection{}, err
	}
	if info.Now == "" || info.Now == RejectProxy {
		return core.Selection{}, core.NewError(core.ErrorKindNoSelection, "mihomo.Selected", nil, "production route is rejected")
	}
	var selected node.ID
	c.mu.Lock()
	for _, n := range c.current.Nodes {
		if proxyName(n.ID) == info.Now {
			selected = n.ID
			break
		}
	}
	c.mu.Unlock()
	if selected == "" {
		return core.Selection{}, core.NewError(core.ErrorKindNoSelection, "mihomo.Selected", nil,
			"production route points to an unknown proxy")
	}
	return core.Selection{NodeID: selected, Generation: generation}, nil
}

// Reject implements core.Core by selecting Mihomo's built-in REJECT proxy.
func (c *Core) Reject(ctx context.Context) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	return c.rejectLocked(ctx)
}

func (c *Core) rejectLocked(ctx context.Context) error {
	c.mu.Lock()
	api := c.api
	c.mu.Unlock()
	if api == nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.Reject", nil, "core is not running")
	}
	if err := api.selectProxy(ctx, SelectGroup, RejectProxy); err != nil {
		return err
	}
	info, err := api.group(ctx, SelectGroup)
	if err != nil {
		return err
	}
	if info.Now != RejectProxy {
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Reject", nil,
			fmt.Sprintf("reject confirmation mismatch: got %q", info.Now))
	}
	c.mu.Lock()
	c.selected = ""
	c.mu.Unlock()
	return nil
}

// Probe implements core.Core. Standby probes use node-bound loopback listeners
// and never mutate the production selector.
func (c *Core) Probe(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
	if err := req.Validate(); err != nil {
		return core.ProbeResult{}, err
	}
	c.mu.Lock()
	ready := c.started && c.state.Ready()
	api := c.api
	listener, ok := c.listeners[req.NodeID]
	socksAddress := c.current.Listener.Socks5Address
	rootCAs := c.cfg.ProbeRootCAs
	c.mu.Unlock()
	if !ready || api == nil {
		return core.ProbeResult{}, core.NewError(core.ErrorKindNotReady, "mihomo.Probe", nil, "core is not ready")
	}

	opts := measureOptions{rootCAs: rootCAs}
	if req.VerifyProductionPath {
		info, err := api.group(ctx, SelectGroup)
		if err != nil {
			return core.ProbeResult{}, err
		}
		if info.Now == "" || info.Now == RejectProxy {
			return rejectedProbe(req, "production route is rejected"), nil
		}
		if req.NodeID != "" && info.Now != proxyName(req.NodeID) {
			return rejectedProbe(req, "production route is not the requested node"), nil
		}
		opts.proxyAddress = socksAddress
	} else {
		if !ok {
			return core.ProbeResult{}, core.NewError(core.ErrorKindNotFound, "mihomo.Probe", nil,
				"node has no probe listener")
		}
		opts.proxyAddress = listener.Address
		opts.auth = &socksAuth{Username: listener.Username, Password: listener.Password}
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = c.cfg.ProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return probeNode(probeCtx, req, opts), nil
}

func rejectedProbe(req core.ProbeRequest, reason string) core.ProbeResult {
	now := time.Now()
	return core.ProbeResult{
		NodeID: req.NodeID, Kind: req.Kind, Target: req.URL,
		StartedAt: now, FinishedAt: now, Failure: core.ProbeFailureRejected,
		Samples: []core.ProbeSample{{Failure: core.ProbeFailureRejected}},
	}
}

func containsNode(nodes []node.Node, id node.ID) bool {
	for _, n := range nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}

func containsProxyName(nodes []node.Node, name string) bool {
	for _, n := range nodes {
		if proxyName(n.ID) == name {
			return true
		}
	}
	return false
}

func asCoreError(op string, err error) error {
	if err == nil {
		return nil
	}
	var typed *core.Error
	if errors.As(err, &typed) {
		return err
	}
	return core.NewError(core.ErrorKindUnavailable, op, err, "")
}
