// Package fake provides a controllable implementation of core.Core for tests.
// It is not a production proxy backend and never advertises Mihomo support.
package fake

import (
	"context"
	"errors"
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
	Probe        ProbeFunc
	Supports     map[node.ID]core.SupportResult
}

// Core is a deterministic in-memory core.Core implementation.
type Core struct {
	mu        sync.RWMutex
	id        string
	version   string
	caps      core.Capabilities
	probeFunc ProbeFunc
	supports  map[node.ID]core.SupportResult

	state       core.State
	runtime     core.RuntimeConfig
	selected    node.ID
	since       time.Time
	lastError   string
	rejectCount int
	selectCalls []node.ID
	probeCalls  []core.ProbeRequest

	validateErr      error
	startErr         error
	reloadErr        error
	selectErr        map[node.ID]error
	selectedOverride node.ID

	traffic   chan core.TrafficSample
	logs      chan core.LogEntry
	lifecycle chan core.LifecycleEvent
	closed    bool
}

var _ core.Core = (*Core)(nil)

// New constructs a fake core. Zero Capabilities are replaced with a truthful
// default inventory for the fake.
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
		caps = defaultCapabilities()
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
		traffic:   make(chan core.TrafficSample, 32),
		logs:      make(chan core.LogEntry, 64),
		lifecycle: make(chan core.LifecycleEvent, 64),
	}
}

func defaultCapabilities() core.Capabilities {
	return core.Capabilities{
		Protocols: map[node.Protocol]core.ProtocolCapability{
			node.ProtocolVLESS:       {Supported: true},
			node.ProtocolVMess:       {Supported: true},
			node.ProtocolTrojan:      {Supported: true},
			node.ProtocolHysteria2:   {Supported: true},
			node.ProtocolShadowsocks: {Supported: true},
			node.ProtocolTUIC:        {Supported: true},
		},
		Reload:       core.ReloadCapability{Supported: true, Atomic: true},
		Streams:      core.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
		Probe:        core.ProbeCapabilities{Supported: true, ExactHTTPStatus: true, Latency: true},
		Select:       true,
		Reject:       core.RejectCapability{Supported: true},
		UDPAssociate: true,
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
	c.mu.RLock()
	defer c.mu.RUnlock()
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
	c.mu.RLock()
	err := c.validateErr
	c.mu.RUnlock()
	return err
}

// Start implements core.Core.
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
	c.since = time.Now()
	c.emitLocked(core.LifecycleEvent{At: c.since, Type: core.LifecycleStarting, Generation: cfg.Generation})
	c.state = core.StateReady
	c.lastError = ""
	c.emitLocked(core.LifecycleEvent{At: c.since, Type: core.LifecycleReady, Generation: cfg.Generation})
	c.mu.Unlock()
	return nil
}

// Stop implements core.Core. It is idempotent.
func (c *Core) Stop(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "Stop", err, "")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == core.StateStopped {
		return nil
	}
	if c.state != core.StateReady && c.state != core.StateDegraded && c.state != core.StateError {
		return core.NewError(core.ErrorKindNotReady, "Stop", nil, "core is not in a stoppable state")
	}
	c.state = core.StateStopping
	c.selected = ""
	c.state = core.StateStopped
	c.emitLocked(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleStopped, Generation: c.runtime.Generation})
	c.closeChannelsLocked()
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
	c.runtime = cfg.Clone()
	c.since = time.Now()
	c.emitLocked(core.LifecycleEvent{At: c.since, Type: core.LifecycleReloaded, Generation: cfg.Generation})
	return nil
}

// Status implements core.Core.
func (c *Core) Status(ctx context.Context) (core.Status, error) {
	if err := ctx.Err(); err != nil {
		return core.Status{}, core.NewError(core.ErrorKindCanceled, "Status", err, "")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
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
	if !containsNode(c.runtime.Nodes, nodeID) {
		return core.NewError(core.ErrorKindNotFound, "Select", nil, "node is not loaded")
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
	c.mu.RLock()
	defer c.mu.RUnlock()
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

// WatchTraffic implements core.Core.
func (c *Core) WatchTraffic(ctx context.Context) (<-chan core.TrafficSample, error) {
	return c.traffic, nil
}

// WatchLogs implements core.Core.
func (c *Core) WatchLogs(ctx context.Context) (<-chan core.LogEntry, error) {
	return c.logs, nil
}

// WatchLifecycle implements core.Core.
func (c *Core) WatchLifecycle(ctx context.Context) (<-chan core.LifecycleEvent, error) {
	return c.lifecycle, nil
}

// LastConfig returns a deep copy of the active config.
func (c *Core) LastConfig() core.RuntimeConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.runtime.Clone()
}

// SelectCalls returns recorded Select calls.
func (c *Core) SelectCalls() []node.ID {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]node.ID(nil), c.selectCalls...)
}

// ProbeCalls returns recorded Probe requests.
func (c *Core) ProbeCalls() []core.ProbeRequest {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]core.ProbeRequest(nil), c.probeCalls...)
}

// RejectCount returns the number of Reject calls.
func (c *Core) RejectCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.rejectCount
}

// SetReloadError makes the next and subsequent reloads fail.
func (c *Core) SetReloadError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reloadErr = err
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

// EmitTraffic delivers a traffic sample without blocking.
func (c *Core) EmitTraffic(sample core.TrafficSample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.traffic <- sample:
	default:
	}
}

// EmitLog delivers a log entry without blocking.
func (c *Core) EmitLog(entry core.LogEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.logs <- entry:
	default:
	}
}

// EmitLifecycle delivers a lifecycle event without blocking.
func (c *Core) EmitLifecycle(event core.LifecycleEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.emitLocked(event)
}

func (c *Core) emitLocked(event core.LifecycleEvent) {
	if c.closed {
		return
	}
	select {
	case c.lifecycle <- event:
	default:
	}
}

// CloseChannels closes observable channels. Tests and shutdown use this; it is
// not part of core.Core.
func (c *Core) CloseChannels() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeChannelsLocked()
}

func (c *Core) closeChannelsLocked() {
	if c.closed {
		return
	}
	c.closed = true
	close(c.traffic)
	close(c.logs)
	close(c.lifecycle)
}

// ErrIfClosed exposes whether channels are closed for tests.
func (c *Core) ErrIfClosed() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return errors.New("fake core channels closed")
	}
	return nil
}

func containsNode(nodes []node.Node, id node.ID) bool {
	for _, n := range nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}
