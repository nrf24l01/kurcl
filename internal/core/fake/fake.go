// Package fake provides a controllable implementation of core.Core for tests.
// It is not a production proxy backend, never advertises Mihomo support, and
// its default capabilities are deliberately test-only claims.
package fake

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// ProbeFunc lets tests control target-level probe outcomes.
type ProbeFunc func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error)

// Config configures a fake core.
type Config struct {
	ID           string
	Version      string
	Capabilities core.Capabilities
	// Routing overrides the fake's default routing capability. A nil value keeps
	// the default (supported, live membership, all modes).
	Routing  *core.RoutingCapability
	Probe    ProbeFunc
	Supports map[node.ID]core.SupportResult
}

type watcher struct {
	traffic   chan core.TrafficSample
	logs      chan core.LogEntry
	lifecycle chan core.LifecycleEvent
	done      chan struct{}
	once      sync.Once
}

func newWatcher() *watcher {
	return &watcher{
		traffic:   make(chan core.TrafficSample, 32),
		logs:      make(chan core.LogEntry, 64),
		lifecycle: make(chan core.LifecycleEvent, 64),
		done:      make(chan struct{}),
	}
}

func newClosedWatcher() *watcher {
	w := newWatcher()
	w.close()
	return w
}

func (w *watcher) close() {
	w.once.Do(func() {
		close(w.done)
		close(w.traffic)
		close(w.logs)
		close(w.lifecycle)
	})
}

// Core is a deterministic in-memory core.Core implementation.
type Core struct {
	mu        sync.Mutex
	id        string
	version   string
	caps      core.Capabilities
	probeFunc ProbeFunc
	supports  map[node.ID]core.SupportResult

	state       core.State
	runtime     core.RuntimeConfig
	selected    node.ID
	route       core.RoutePolicy
	routeSet    bool
	since       time.Time
	lastError   string
	rejectCount int
	selectCalls []node.ID
	probeCalls  []core.ProbeRequest
	routeCalls  int

	validateErr      error
	startErr         error
	reloadErr        error
	selectErr        map[node.ID]error
	selectedOverride node.ID
	routePolicyErr   error
	routeReadErr     error

	watchers    map[uint64]*watcher
	nextWatcher uint64
	closed      bool
}

var _ core.Core = (*Core)(nil)

// New constructs a fake core. Zero Capabilities are replaced with a truthful
// test-only default inventory. Probe capabilities are reported only when a probe
// callback is configured, and never claim exact-HTTP-status guarantees.
func New(cfg Config) *Core {
	id := cfg.ID
	if id == "" {
		id = "fake"
	}
	version := cfg.Version
	if version == "" {
		version = "fake-1"
	}
	caps := cfg.Capabilities
	if caps.Protocols == nil {
		caps = defaultCapabilities(cfg.Probe != nil)
	}
	if cfg.Routing != nil {
		caps.Routing = *cfg.Routing
	}
	supports := make(map[node.ID]core.SupportResult, len(cfg.Supports))
	for id, result := range cfg.Supports {
		supports[id] = result
	}
	return &Core{
		id:        id,
		version:   version,
		caps:      caps,
		probeFunc: cfg.Probe,
		supports:  supports,
		state:     core.StateStopped,
		selectErr: make(map[node.ID]error),
		watchers:  make(map[uint64]*watcher),
	}
}

// defaultCapabilities is test-only. It does not assert exact HTTP status,
// latency measurement or UDP ASSOCIATE support.
func defaultCapabilities(probeConfigured bool) core.Capabilities {
	probe := core.ProbeCapabilities{
		Supported:       probeConfigured,
		ExactHTTPStatus: false,
		Latency:         false,
		Reason:          "fake probe callback; no exact-status or latency guarantee",
	}
	if probeConfigured {
		probe.Reason = ""
	}
	return core.Capabilities{
		Protocols: map[node.Protocol]core.ProtocolCapability{
			node.ProtocolVLESS:       {Supported: true},
			node.ProtocolVMess:       {Supported: true},
			node.ProtocolTrojan:      {Supported: true},
			node.ProtocolHysteria2:   {Supported: true},
			node.ProtocolShadowsocks: {Supported: true},
			node.ProtocolTUIC:        {Supported: true},
		},
		Reload:  core.ReloadCapability{Supported: true, Atomic: true},
		Streams: core.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
		Probe:   probe,
		Select:  true,
		Reject:  core.RejectCapability{Supported: true},
		Routing: core.RoutingCapability{
			Supported:      true,
			LiveMembership: true,
			Modes:          []core.RouteMode{core.RouteModeSticky, core.RouteModeSingle, core.RouteModeRoundRobin},
		},
		UDPAssociate: false,
		MaxNodes:     1000,
	}
}

// ID implements core.Core.
func (c *Core) ID() string { return c.id }

// Version implements core.Core.
func (c *Core) Version(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", core.NewError(core.ErrorKindCanceled, "Version", err, "")
	}
	return c.version, nil
}

// Capabilities implements core.Core.
func (c *Core) Capabilities(ctx context.Context) (core.Capabilities, error) {
	if err := ctx.Err(); err != nil {
		return core.Capabilities{}, core.NewError(core.ErrorKindCanceled, "Capabilities", err, "")
	}
	return c.caps, nil
}

// Supports implements core.Core.
func (c *Core) Supports(n node.Node) core.SupportResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.supportsLocked(n)
}

func (c *Core) supportsLocked(n node.Node) core.SupportResult {
	if result, ok := c.supports[n.ID]; ok {
		return result
	}
	if capability, ok := c.caps.Protocols[n.Protocol]; ok && !capability.Supported {
		reason := capability.Reason
		if reason == "" {
			reason = "protocol unsupported by fake core"
		}
		return core.SupportResult{Supported: false, Reason: reason, Missing: capability.Missing}
	}
	return core.SupportResult{Supported: true}
}

// Validate implements core.Core.
func (c *Core) Validate(ctx context.Context, cfg core.RuntimeConfig) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "Validate", err, "")
	}
	c.mu.Lock()
	err := c.validateErr
	c.mu.Unlock()
	return err
}

// Start implements core.Core. Starting after Stop recreates watch capability.
func (c *Core) Start(ctx context.Context, cfg core.RuntimeConfig) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "Start", err, "")
	}
	c.mu.Lock()
	if c.startErr != nil {
		err := c.startErr
		c.state = core.StateError
		c.lastError = err.Error()
		c.mu.Unlock()
		return err
	}
	c.runtime = cfg.Clone()
	c.state = core.StateStarting
	c.selected = ""
	c.route = core.RoutePolicy{}
	c.routeSet = false
	c.closed = false
	c.since = time.Now()
	c.emitLocked(core.LifecycleEvent{At: c.since, Type: core.LifecycleStarting, Generation: cfg.Generation})
	if !cfg.Route.IsZero() {
		if err := c.applyRouteLocked(cfg.Route); err != nil {
			c.state = core.StateError
			c.lastError = err.Error()
			c.mu.Unlock()
			return err
		}
	}
	c.state = core.StateReady
	c.lastError = ""
	c.emitLocked(core.LifecycleEvent{At: c.since, Type: core.LifecycleReady, Generation: cfg.Generation})
	c.mu.Unlock()
	return nil
}

// Stop implements core.Core. It is idempotent and closes all watch streams.
func (c *Core) Stop(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "Stop", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == core.StateStopped {
		c.closeWatchersLocked()
		return nil
	}
	if c.state != core.StateReady && c.state != core.StateDegraded && c.state != core.StateError {
		return core.NewError(core.ErrorKindNotReady, "Stop", nil, "core is not in a stoppable state")
	}
	c.state = core.StateStopping
	c.selected = ""
	c.route = core.RoutePolicy{}
	c.routeSet = false
	c.state = core.StateStopped
	c.emitLocked(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleStopped, Generation: c.runtime.Generation})
	c.closeWatchersLocked()
	return nil
}

// Reload implements core.Core. A failed reload preserves the previous config.
func (c *Core) Reload(ctx context.Context, cfg core.RuntimeConfig) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "Reload", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != core.StateReady && c.state != core.StateDegraded {
		return core.NewError(core.ErrorKindNotReady, "Reload", nil, "core is not ready")
	}
	if c.reloadErr != nil {
		return c.reloadErr
	}
	if !cfg.Route.IsZero() {
		// Validate against the candidate pool before committing the candidate
		// runtime so a failed apply leaves the previous runtime and policy
		// untouched, matching the real adapter's transactional reload.
		if err := c.validateRouteLocked(cfg.Route, cfg.Nodes); err != nil {
			return err
		}
	}
	c.runtime = cfg.Clone()
	if !cfg.Route.IsZero() {
		c.commitRouteLocked(cfg.Route)
	} else {
		c.route = core.RoutePolicy{}
		c.routeSet = false
	}
	c.since = time.Now()
	c.emitLocked(core.LifecycleEvent{At: c.since, Type: core.LifecycleReloaded, Generation: cfg.Generation})
	return nil
}

// Status implements core.Core.
func (c *Core) Status(ctx context.Context) (core.Status, error) {
	if err := ctx.Err(); err != nil {
		return core.Status{}, core.NewError(core.ErrorKindCanceled, "Status", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	status := core.Status{
		CoreID:    c.id,
		State:     c.state,
		Version:   c.version,
		Selected:  c.selected,
		Since:     c.since,
		LastError: c.lastError,
	}
	if c.runtime.Listener.Socks5Address != "" {
		status.Listeners = []core.ListenerStatus{{
			Name:       "socks5",
			Network:    "tcp",
			Address:    c.runtime.Listener.Socks5Address,
			Listening:  c.state.Ready(),
			VerifiedAt: c.since,
		}}
	}
	return status, nil
}

// Select implements core.Core.
func (c *Core) Select(ctx context.Context, nodeID node.ID) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "Select", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != core.StateReady && c.state != core.StateDegraded {
		return core.NewError(core.ErrorKindNotReady, "Select", nil, "core is not ready")
	}
	if c.routeSet {
		switch c.route.Mode {
		case core.RouteModeRoundRobin:
			return core.NewError(core.ErrorKindUnsupported, "Select", nil,
				"routing is balanced; use SetRoutePolicy to change the mode")
		case core.RouteModeSingle:
			if nodeID != c.route.PinnedID {
				return core.NewError(core.ErrorKindUnsupported, "Select", nil,
					"routing is pinned; use SetRoutePolicy to change the pinned node")
			}
		}
	}
	n, ok := findNode(c.runtime.Nodes, nodeID)
	if !ok {
		return core.NewError(core.ErrorKindNotFound, "Select", nil, "node is not loaded")
	}
	if support := c.supportsLocked(n); !support.Supported {
		reason := support.Reason
		if reason == "" {
			reason = "node is incompatible with fake core"
		}
		return core.NewError(core.ErrorKindUnsupported, "Select", nil, reason)
	}
	if err := c.selectErr[nodeID]; err != nil {
		return err
	}
	c.selectCalls = append(c.selectCalls, nodeID)
	c.selected = nodeID
	return nil
}

// Selected implements core.Core.
func (c *Core) Selected(ctx context.Context) (core.Selection, error) {
	if err := ctx.Err(); err != nil {
		return core.Selection{}, core.NewError(core.ErrorKindCanceled, "Selected", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.selected == "" {
		return core.Selection{}, core.NewError(core.ErrorKindNoSelection, "Selected", nil, "no production node is selected")
	}
	selected := c.selected
	if c.selectedOverride != "" {
		selected = c.selectedOverride
	}
	return core.Selection{NodeID: selected, Generation: c.runtime.Generation}, nil
}

// Reject implements core.Core by clearing the selection (the fake has no listener).
func (c *Core) Reject(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "Reject", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rejectCount++
	c.selected = ""
	return nil
}

var _ core.RoutingController = (*Core)(nil)

// SetRoutePolicy implements core.RoutingController with in-memory, immediate
// membership and selection changes. Balanced mode never reports a fake active
// node.
func (c *Core) SetRoutePolicy(ctx context.Context, policy core.RoutePolicy) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "SetRoutePolicy", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.routePolicyErr != nil {
		return c.routePolicyErr
	}
	if !c.caps.Routing.Supported {
		reason := c.caps.Routing.Reason
		if reason == "" {
			reason = "routing policy is not supported by fake core"
		}
		return core.NewError(core.ErrorKindUnsupported, "SetRoutePolicy", nil, reason)
	}
	if c.state != core.StateReady && c.state != core.StateDegraded {
		return core.NewError(core.ErrorKindNotReady, "SetRoutePolicy", nil, "core is not ready")
	}
	normalized := policy.Normalized()
	if !c.caps.Routing.ModeSupported(normalized.Mode) {
		return core.NewError(core.ErrorKindUnsupported, "SetRoutePolicy", nil,
			"routing mode "+string(normalized.Mode)+" is not supported by fake core")
	}
	if c.routeSet && normalized.Generation != 0 && c.route.Generation != 0 {
		if normalized.Generation < c.route.Generation {
			return core.NewError(core.ErrorKindInvalidConfig, "SetRoutePolicy", nil,
				fmt.Sprintf("stale routing policy generation %d is older than applied generation %d",
					normalized.Generation, c.route.Generation))
		}
		if normalized.Generation == c.route.Generation && !sameRoutePolicy(normalized, c.route) {
			return core.NewError(core.ErrorKindInvalidConfig, "SetRoutePolicy", nil,
				fmt.Sprintf("conflicting routing policy for generation %d", normalized.Generation))
		}
	}
	c.routeCalls++
	return c.applyRouteLocked(normalized)
}

// RoutePolicy implements core.RoutingController and returns the last applied
// policy as a deep copy.
func (c *Core) RoutePolicy(ctx context.Context) (core.RoutePolicy, error) {
	if err := ctx.Err(); err != nil {
		return core.RoutePolicy{}, core.NewError(core.ErrorKindCanceled, "RoutePolicy", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.routeReadErr != nil {
		return core.RoutePolicy{}, c.routeReadErr
	}
	if !c.caps.Routing.Supported {
		reason := c.caps.Routing.Reason
		if reason == "" {
			reason = "routing policy is not supported by fake core"
		}
		return core.RoutePolicy{}, core.NewError(core.ErrorKindUnsupported, "RoutePolicy", nil, reason)
	}
	if !c.routeSet {
		return core.RoutePolicy{}, nil
	}
	return c.route.Clone(), nil
}

func (c *Core) applyRouteLocked(policy core.RoutePolicy) error {
	if err := c.validateRouteLocked(policy, c.runtime.Nodes); err != nil {
		return err
	}
	c.commitRouteLocked(policy)
	return nil
}

// validateRouteLocked checks a policy against a candidate node pool without
// mutating adapter state, so Reload can reject a bad policy before committing
// the candidate runtime.
func (c *Core) validateRouteLocked(policy core.RoutePolicy, nodes []node.Node) error {
	policy = policy.Normalized()
	if err := policy.Validate(); err != nil {
		return err
	}
	switch policy.Mode {
	case core.RouteModeSticky:
		return nil
	case core.RouteModeSingle:
		n, ok := findNode(nodes, policy.PinnedID)
		if !ok {
			return core.NewError(core.ErrorKindInvalidConfig, "SetRoutePolicy", nil,
				"pinned node is not loaded")
		}
		if support := c.supportsLocked(n); !support.Supported {
			reason := support.Reason
			if reason == "" {
				reason = "pinned node is incompatible with fake core"
			}
			return core.NewError(core.ErrorKindUnsupported, "SetRoutePolicy", nil, reason)
		}
	case core.RouteModeRoundRobin:
		for _, id := range policy.Members {
			n, ok := findNode(nodes, id)
			if !ok {
				return core.NewError(core.ErrorKindInvalidConfig, "SetRoutePolicy", nil,
					"round-robin member "+string(id)+" is not loaded")
			}
			if support := c.supportsLocked(n); !support.Supported {
				reason := support.Reason
				if reason == "" {
					reason = "round-robin member " + string(id) + " is incompatible with fake core"
				}
				return core.NewError(core.ErrorKindUnsupported, "SetRoutePolicy", nil, reason)
			}
		}
	}
	return nil
}

// commitRouteLocked records a validated policy.
func (c *Core) commitRouteLocked(policy core.RoutePolicy) {
	policy = policy.Normalized()
	c.route = policy.Clone()
	c.routeSet = true
	if policy.Mode == core.RouteModeSingle {
		c.selected = policy.PinnedID
	} else {
		// A balanced or sticky route has no single active node.
		c.selected = ""
	}
}

func sameRoutePolicy(a, b core.RoutePolicy) bool {
	if a.Mode != b.Mode || a.PinnedID != b.PinnedID || len(a.Members) != len(b.Members) {
		return false
	}
	for i := range a.Members {
		if a.Members[i] != b.Members[i] {
			return false
		}
	}
	return true
}

// Probe implements core.Core using the configured callback.
func (c *Core) Probe(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
	if err := req.Validate(); err != nil {
		return core.ProbeResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return core.ProbeResult{}, core.NewError(core.ErrorKindCanceled, "Probe", err, "")
	}
	c.mu.Lock()
	if c.state != core.StateReady && c.state != core.StateDegraded {
		c.mu.Unlock()
		return core.ProbeResult{}, core.NewError(core.ErrorKindNotReady, "Probe", nil, "core is not ready")
	}
	if !containsNode(c.runtime.Nodes, req.NodeID) {
		c.mu.Unlock()
		return core.ProbeResult{}, core.NewError(core.ErrorKindNotFound, "Probe", nil, "node is not loaded")
	}
	probeFunc := c.probeFunc
	c.probeCalls = append(c.probeCalls, req)
	c.mu.Unlock()
	if probeFunc == nil {
		return core.ProbeResult{}, core.NewError(core.ErrorKindUnsupported, "Probe", nil, "no probe callback configured")
	}
	result, err := probeFunc(ctx, req)
	if err != nil {
		return result, err
	}
	if result.NodeID == "" {
		result.NodeID = req.NodeID
	}
	if result.Kind == "" {
		result.Kind = req.Kind
	}
	if result.Target == "" {
		result.Target = req.URL
	}
	return result, nil
}

// WatchTraffic implements core.Core. Each call creates an independent bounded
// stream that closes when ctx ends, the core stops, or CloseChannels is called.
func (c *Core) WatchTraffic(ctx context.Context) (<-chan core.TrafficSample, error) {
	return c.newWatcher(ctx).traffic, nil
}

// WatchLogs implements core.Core.
func (c *Core) WatchLogs(ctx context.Context) (<-chan core.LogEntry, error) {
	return c.newWatcher(ctx).logs, nil
}

// WatchLifecycle implements core.Core.
func (c *Core) WatchLifecycle(ctx context.Context) (<-chan core.LifecycleEvent, error) {
	return c.newWatcher(ctx).lifecycle, nil
}

func (c *Core) newWatcher(ctx context.Context) *watcher {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return newClosedWatcher()
	}
	id := c.nextWatcher
	c.nextWatcher++
	w := newWatcher()
	c.watchers[id] = w
	c.mu.Unlock()

	go func() {
		select {
		case <-ctx.Done():
		case <-w.done:
		}
		c.removeWatcher(id, w)
	}()
	return w
}

func (c *Core) removeWatcher(id uint64, w *watcher) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if current, ok := c.watchers[id]; ok && current == w {
		delete(c.watchers, id)
		w.close()
	}
}

// LastConfig returns a deep copy of the active config.
func (c *Core) LastConfig() core.RuntimeConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.runtime.Clone()
}

// SelectCalls returns recorded Select calls.
func (c *Core) SelectCalls() []node.ID {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]node.ID(nil), c.selectCalls...)
}

// ProbeCalls returns recorded Probe requests.
func (c *Core) ProbeCalls() []core.ProbeRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]core.ProbeRequest(nil), c.probeCalls...)
}

// RejectCount returns the number of Reject calls.
func (c *Core) RejectCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rejectCount
}

// WatcherCount returns the number of live watch subscriptions.
func (c *Core) WatcherCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.watchers)
}

// SetReloadError makes the next and subsequent reloads fail.
func (c *Core) SetReloadError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reloadErr = err
}

// SetRoutePolicyError makes the next and subsequent routing-policy applies fail.
func (c *Core) SetRoutePolicyError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.routePolicyErr = err
}

// SetRoutePolicyReadError makes routing-policy readback fail.
func (c *Core) SetRoutePolicyReadError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.routeReadErr = err
}

// RoutePolicyCalls returns the number of accepted routing-policy apply attempts.
func (c *Core) RoutePolicyCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.routeCalls
}

// SetStartError makes Start fail.
func (c *Core) SetStartError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.startErr = err
}

// SetSelectError makes Select fail for one node.
func (c *Core) SetSelectError(id node.ID, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.selectErr[id] = err
}

// ClearSelectError removes a per-node select error.
func (c *Core) ClearSelectError(id node.ID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.selectErr, id)
}

// SetSelectedOverride makes Selected report a different node. Tests use this to
// exercise confirmation-mismatch fail-closed behavior.
func (c *Core) SetSelectedOverride(id node.ID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.selectedOverride = id
}

// EmitTraffic delivers a traffic sample to every watcher without blocking.
func (c *Core) EmitTraffic(sample core.TrafficSample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	for _, w := range c.watchers {
		select {
		case w.traffic <- sample:
		default:
		}
	}
}

// EmitLog delivers a log entry to every watcher without blocking.
func (c *Core) EmitLog(entry core.LogEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	for _, w := range c.watchers {
		select {
		case w.logs <- entry:
		default:
		}
	}
}

// EmitLifecycle delivers a lifecycle event to every watcher without blocking.
func (c *Core) EmitLifecycle(event core.LifecycleEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.emitLocked(event)
}

func (c *Core) emitLocked(event core.LifecycleEvent) {
	if c.closed {
		return
	}
	for _, w := range c.watchers {
		select {
		case w.lifecycle <- event:
		default:
		}
	}
}

// CloseChannels closes all watch streams and suppresses further emissions until
// Start is called again. Tests and shutdown use this; it is not part of core.Core.
func (c *Core) CloseChannels() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeWatchersLocked()
}

func (c *Core) closeWatchersLocked() {
	c.closed = true
	for id, w := range c.watchers {
		delete(c.watchers, id)
		w.close()
	}
}

// ErrIfClosed exposes whether watch streams are closed for tests.
func (c *Core) ErrIfClosed() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("fake core watch streams closed")
	}
	return nil
}

func containsNode(nodes []node.Node, id node.ID) bool {
	_, ok := findNode(nodes, id)
	return ok
}

func findNode(nodes []node.Node, id node.ID) (node.Node, bool) {
	for _, n := range nodes {
		if n.ID == id {
			return n, true
		}
	}
	return node.Node{}, false
}
