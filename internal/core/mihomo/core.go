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

	opMu      sync.Mutex
	mu        sync.Mutex
	versionMu sync.Mutex

	started         bool
	state           core.State
	generation      uint64
	current         core.RuntimeConfig
	listeners       map[node.ID]probeListener
	selected        node.ID
	routingPrepared bool
	route           core.RoutePolicy
	routeApplied    bool
	balanceMembers  []node.ID
	balanceFile     string
	balanceSeq      uint64
	version         string
	binaryVersion   string
	versionChecked  bool
	versionErr      string
	since           time.Time
	watchFrom       time.Time
	lastError       string
	socksVerifiedAt time.Time

	redactor func(string) string
	sup      *supervisor.Supervisor
	api      *apiClient
	lockFile *os.File
	// lockRetained is set when a failed Start could not confirm child exit; the
	// runtime lock and socket are then kept to prevent a second core.
	lockRetained bool
	watchCtx     context.Context
	watchCancel  context.CancelFunc
	watchers     map[chan core.LifecycleEvent]struct{}
	streams      int
}

var _ core.Core = (*Core)(nil)

const (
	maxProbeSamples      = 32
	maxLifecycleWatchers = 32
	maxStreams           = 32
)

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
	if started && api != nil {
		value, err := api.version(ctx)
		if err != nil {
			return "", err
		}
		if err := c.verifyVersion(value); err != nil {
			return "", err
		}
		c.mu.Lock()
		c.version = value
		c.mu.Unlock()
		return value, nil
	}
	if err := c.ensureVersion(ctx); err != nil {
		return "", err
	}
	c.mu.Lock()
	version = c.binaryVersion
	c.mu.Unlock()
	return "v" + version, nil
}

// Capabilities implements core.Core with a truthful, version-gated inventory.
func (c *Core) Capabilities(ctx context.Context) (core.Capabilities, error) {
	if err := ctx.Err(); err != nil {
		return core.Capabilities{}, core.NewError(core.ErrorKindCanceled, "mihomo.Capabilities", err, "")
	}
	if err := c.ensureVersion(ctx); err != nil {
		if core.IsKind(err, core.ErrorKindUnsupported) {
			return unsupportedCapabilities(c.cfg.MaxNodes, err.Error()), nil
		}
		return core.Capabilities{}, err
	}
	caps := supportedCapabilities(c.cfg.MaxNodes)
	caps.Routing = c.routingCapability()
	return caps, nil
}

// Supports implements core.Core. Capability claims are version-gated: before
// the pinned binary version has been verified, the adapter does not claim a
// node is supported. Callers should Start or query Capabilities first.
func (c *Core) Supports(n node.Node) core.SupportResult {
	checked, versionErr := c.versionStatus()
	if !checked {
		return core.SupportResult{
			Supported: false,
			Reason:    "Mihomo binary version has not been verified; start the core or query capabilities first",
		}
	}
	if versionErr != "" {
		return core.SupportResult{Supported: false, Reason: versionErr}
	}
	return supportNode(n)
}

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
	routeApplied := c.routeApplied
	routeMode := c.route.Mode
	pinned := c.route.PinnedID
	c.mu.Unlock()
	if !ready || api == nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.Select", nil, "core is not ready")
	}
	if !known {
		return core.NewError(core.ErrorKindNotFound, "mihomo.Select", nil, "node is not loaded")
	}
	if routeApplied {
		switch routeMode {
		case core.RouteModeRoundRobin:
			return core.NewError(core.ErrorKindUnsupported, "mihomo.Select", nil,
				"production routing is balanced; use SetRoutePolicy to change the mode")
		case core.RouteModeSingle:
			if id != pinned {
				return core.NewError(core.ErrorKindUnsupported, "mihomo.Select", nil,
					"production routing is pinned; use SetRoutePolicy to change the pinned node")
			}
		}
	}
	name := proxyName(id)
	if err := api.selectProxy(ctx, SelectGroup, name); err != nil {
		return err
	}
	info, err := api.group(ctx, SelectGroup)
	if err != nil {
		if rejectErr := confirmReject(ctx, api); rejectErr != nil {
			stopErr := c.failClosedAndStop("selection confirmation read failed and reject failed")
			return core.NewError(core.ErrorKindUnavailable, "mihomo.Select",
				errors.Join(err, rejectErr, stopErr),
				"selection confirmation failed; fail-closed reject failed and the core was stopped")
		}
		return err
	}
	if info.Now != name {
		mismatch := core.NewError(core.ErrorKindUnavailable, "mihomo.Select", nil,
			fmt.Sprintf("selection confirmation mismatch: got %q, want %q", info.Now, name))
		if rejectErr := confirmReject(ctx, api); rejectErr != nil {
			stopErr := c.failClosedAndStop("selection confirmation mismatch and reject failed")
			return core.NewError(core.ErrorKindUnavailable, "mihomo.Select",
				errors.Join(mismatch, rejectErr, stopErr),
				"selection confirmation mismatch; fail-closed reject failed and the core was stopped")
		}
		return mismatch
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
	if info.Now == BalanceGroup {
		return core.Selection{}, core.NewError(core.ErrorKindNoSelection, "mihomo.Selected", nil,
			"production route is balanced; no single active node")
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
	err := c.rejectLocked(ctx)
	if err == nil {
		return nil
	}
	c.mu.Lock()
	api := c.api
	c.mu.Unlock()
	if api == nil {
		return err
	}
	stopErr := c.failClosedAndStop("production reject failed")
	return core.NewError(core.ErrorKindUnavailable, "mihomo.Reject",
		errors.Join(err, stopErr),
		"production reject failed; core stopped to guarantee fail-closed behavior")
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
	if req.Samples > maxProbeSamples {
		return core.ProbeResult{}, core.NewError(core.ErrorKindInvalidConfig, "mihomo.Probe", nil,
			fmt.Sprintf("sample count %d exceeds adapter limit %d", req.Samples, maxProbeSamples))
	}
	if req.VerifyProductionPath {
		// Serialize the selection check, measurement and re-confirmation with
		// Select/Reload/Reject so the result cannot describe a different node.
		c.opMu.Lock()
		defer c.opMu.Unlock()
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
	// A production-path probe holds opMu (to keep check/measure/re-confirm
	// atomic), so the timeout is capped by the adapter to bound how long a hung
	// target can block Reject/Stop/Select/Reload.
	timeout := boundedProbeTimeout(req.Timeout, c.cfg.ProbeTimeout)
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result := probeNode(probeCtx, req, opts)
	if req.VerifyProductionPath {
		after, err := api.group(ctx, SelectGroup)
		if err != nil {
			return core.ProbeResult{}, err
		}
		if after.Now == "" || after.Now == RejectProxy || after.Now != proxyName(req.NodeID) {
			return rejectedProbe(req, "production selection changed during probe"), nil
		}
	}
	return result, nil
}

func boundedProbeTimeout(requested, fallback time.Duration) time.Duration {
	if requested <= 0 {
		requested = fallback
	}
	if fallback > 0 && requested > fallback {
		requested = fallback
	}
	return requested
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
