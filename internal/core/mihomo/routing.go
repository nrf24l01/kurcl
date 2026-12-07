package mihomo

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"gopkg.in/yaml.v3"
)

const balanceProxyPrefix = "kb_"

var _ core.RoutingController = (*Core)(nil)

// balanceProxyName maps a node ID to the private provider proxy name. It is
// deliberately distinct from the inline probe proxy name so the balance group
// cannot be confused with a directly selected node.
func balanceProxyName(id node.ID) string {
	return balanceProxyPrefix + string(id)
}

// routeMemberNodes returns the loaded nodes named by a round-robin policy in a
// deterministic order. Non-round-robin policies have no live provider members.
func routeMemberNodes(policy core.RoutePolicy, pool []node.Node) ([]node.Node, error) {
	if policy.Normalized().Mode != core.RouteModeRoundRobin {
		return nil, nil
	}
	byID := make(map[node.ID]node.Node, len(pool))
	for _, n := range pool {
		byID[n.ID] = n
	}
	members := make([]node.Node, 0, len(policy.Members))
	for _, id := range policy.Members {
		n, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("mihomo: round-robin member %s is not loaded", id)
		}
		members = append(members, n)
	}
	sort.Slice(members, func(i, j int) bool { return members[i].ID < members[j].ID })
	return members, nil
}

func balanceProviderDoc(members []node.Node) ([]byte, error) {
	sorted := append([]node.Node(nil), members...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	proxies := make([]map[string]any, 0, len(sorted))
	for _, n := range sorted {
		proxy, err := buildProxy(n)
		if err != nil {
			return nil, fmt.Errorf("mihomo: balance provider node %s: %w", n.ID, err)
		}
		proxy["name"] = balanceProxyName(n.ID)
		proxies = append(proxies, proxy)
	}
	data, err := yaml.Marshal(map[string]any{"proxies": proxies})
	if err != nil {
		return nil, fmt.Errorf("mihomo: marshal balance provider: %w", err)
	}
	return data, nil
}

// writeBalanceProvider atomically writes the private, application-generated
// provider file. It never consumes downloaded provider content.
func writeBalanceProvider(path string, members []node.Node) error {
	data, err := balanceProviderDoc(members)
	if err != nil {
		return err
	}
	if err := writePrivateFile(path, data); err != nil {
		return fmt.Errorf("mihomo: write balance provider: %w", err)
	}
	return nil
}

func balanceNames(members []node.Node) []string {
	names := make([]string, 0, len(members))
	for _, n := range members {
		names = append(names, balanceProxyName(n.ID))
	}
	return names
}

func providerNames(info providerInfo) []string {
	names := make([]string, 0, len(info.Proxies))
	for _, proxy := range info.Proxies {
		names = append(names, proxy.Name)
	}
	return names
}

func sameStringSet(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	counts := make(map[string]int, len(got))
	for _, value := range got {
		counts[value]++
	}
	for _, value := range want {
		counts[value]--
		if counts[value] < 0 {
			return false
		}
	}
	for _, count := range counts {
		if count != 0 {
			return false
		}
	}
	return true
}

func (c *Core) balanceProviderPath() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.balanceFile
}

func (c *Core) nextBalanceProviderPath(generation uint64) string {
	c.mu.Lock()
	c.balanceSeq++
	seq := c.balanceSeq
	c.mu.Unlock()
	return filepath.Join(c.cfg.RuntimeDir, fmt.Sprintf("balance-%d-%d.yaml", generation, seq))
}

// routingCapability reports the adapter capability. A process started without
// predeclared routing machinery cannot apply a policy live; it must report that
// limitation instead of reloading.
func (c *Core) routingCapability() core.RoutingCapability {
	modes := []core.RouteMode{core.RouteModeSticky, core.RouteModeSingle, core.RouteModeRoundRobin}
	c.mu.Lock()
	started := c.started
	prepared := c.routingPrepared
	c.mu.Unlock()
	if started && !prepared {
		return core.RoutingCapability{
			Supported:      true,
			LiveMembership: false,
			Modes:          modes,
			Reason: "the current core process was started without predeclared routing policy machinery; " +
				"an explicit reload is required and no automatic reload was performed",
		}
	}
	return core.RoutingCapability{Supported: true, LiveMembership: true, Modes: modes}
}

// SetRoutePolicy implements core.RoutingController using only live controller
// calls: private provider membership updates and selector changes. It never
// reloads the core.
func (c *Core) SetRoutePolicy(ctx context.Context, policy core.RoutePolicy) error {
	if err := ctx.Err(); err != nil {
		return core.NewError(core.ErrorKindCanceled, "mihomo.SetRoutePolicy", err, "")
	}
	policy = policy.Normalized()
	if err := policy.Validate(); err != nil {
		return err
	}

	c.opMu.Lock()
	defer c.opMu.Unlock()

	c.mu.Lock()
	ready := c.started && c.state.Ready()
	api := c.api
	prepared := c.routingPrepared
	applied := c.routeApplied
	current := c.route.Clone()
	nodes := append([]node.Node(nil), c.current.Nodes...)
	c.mu.Unlock()
	if !ready || api == nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.SetRoutePolicy", nil, "core is not ready")
	}
	if !prepared {
		return core.NewError(core.ErrorKindUnsupported, "mihomo.SetRoutePolicy", nil,
			"routing policy machinery is not predeclared in the current core process; "+
				"an explicit reload is required and no automatic reload was performed")
	}
	if err := validateRouteMembers(policy, nodes); err != nil {
		return err
	}
	if applied && policy.Generation != 0 && current.Generation != 0 {
		if policy.Generation < current.Generation {
			return core.NewError(core.ErrorKindInvalidConfig, "mihomo.SetRoutePolicy", nil,
				fmt.Sprintf("stale routing policy generation %d is older than applied generation %d",
					policy.Generation, current.Generation))
		}
		if policy.Generation == current.Generation && !sameRoutePolicy(policy, current) {
			return core.NewError(core.ErrorKindInvalidConfig, "mihomo.SetRoutePolicy", nil,
				fmt.Sprintf("conflicting routing policy for generation %d", policy.Generation))
		}
	}
	return c.applyRoutePolicyLocked(ctx, api, policy)
}

// RoutePolicy implements core.RoutingController and returns the last verified
// applied policy as a deep copy.
func (c *Core) RoutePolicy(ctx context.Context) (core.RoutePolicy, error) {
	if err := ctx.Err(); err != nil {
		return core.RoutePolicy{}, core.NewError(core.ErrorKindCanceled, "mihomo.RoutePolicy", err, "")
	}
	c.mu.Lock()
	prepared := c.routingPrepared
	applied := c.routeApplied
	route := c.route.Clone()
	c.mu.Unlock()
	if !prepared {
		return core.RoutePolicy{}, core.NewError(core.ErrorKindUnsupported, "mihomo.RoutePolicy", nil,
			"routing policy machinery is not predeclared in the current core process; "+
				"an explicit reload is required and no automatic reload was performed")
	}
	if !applied {
		return core.RoutePolicy{}, nil
	}
	return route, nil
}

func validateRouteMembers(policy core.RoutePolicy, nodes []node.Node) error {
	loaded := make(map[node.ID]bool, len(nodes))
	for _, n := range nodes {
		loaded[n.ID] = true
	}
	switch policy.Mode {
	case core.RouteModeSingle:
		if !loaded[policy.PinnedID] {
			return core.NewError(core.ErrorKindInvalidConfig, "mihomo.SetRoutePolicy", nil,
				"pinned node "+string(policy.PinnedID)+" is not loaded")
		}
	case core.RouteModeRoundRobin:
		for _, id := range policy.Members {
			if !loaded[id] {
				return core.NewError(core.ErrorKindInvalidConfig, "mihomo.SetRoutePolicy", nil,
					"round-robin member "+string(id)+" is not loaded")
			}
		}
	}
	return nil
}

// rejectForApply confirms the selector is REJECT before any membership or
// selection change so a partial apply can never route production through an
// unintended member set. It stops the core when REJECT cannot be confirmed.
func (c *Core) rejectForApply(ctx context.Context, api *apiClient, operation string) error {
	if err := api.selectProxy(ctx, SelectGroup, RejectProxy); err != nil {
		return asCoreError(operation, err)
	}
	rejected, err := api.group(ctx, SelectGroup)
	if err != nil || rejected.Now != RejectProxy {
		if err == nil {
			err = fmt.Errorf("pre-apply reject confirmation mismatch: got %q", rejected.Now)
		}
		stopErr := c.failClosedAndStop("routing policy pre-apply reject confirmation failed")
		return core.NewError(core.ErrorKindUnavailable, operation,
			errors.Join(err, stopErr),
			"pre-apply reject could not be confirmed; core stopped to guarantee fail-closed behavior")
	}
	return nil
}

// applyPolicyLive performs the live provider and selector changes for a policy
// without mutating committed adapter state. Callers commit only after every
// step is verified, so a failure can restore the exact previous state.
func (c *Core) applyPolicyLive(ctx context.Context, api *apiClient, policy core.RoutePolicy, nodes []node.Node, providerFile string) error {
	switch policy.Mode {
	case core.RouteModeRoundRobin:
		return c.applyRoundRobinLive(ctx, api, policy, nodes, providerFile)
	case core.RouteModeSingle:
		name := proxyName(policy.PinnedID)
		if err := api.selectProxy(ctx, SelectGroup, name); err != nil {
			return err
		}
		info, err := api.group(ctx, SelectGroup)
		if err != nil {
			return err
		}
		if info.Now != name {
			return fmt.Errorf("single routing confirmation mismatch: got %q, want %q", info.Now, name)
		}
		return nil
	case core.RouteModeSticky:
		info, err := api.group(ctx, SelectGroup)
		if err != nil {
			return err
		}
		if info.Now != RejectProxy {
			return fmt.Errorf("sticky routing confirmation mismatch: got %q", info.Now)
		}
		return nil
	default:
		return core.NewError(core.ErrorKindInvalidConfig, "mihomo.SetRoutePolicy", nil,
			"unknown routing mode "+string(policy.Mode))
	}
}

func (c *Core) applyRoundRobinLive(ctx context.Context, api *apiClient, policy core.RoutePolicy, nodes []node.Node, providerFile string) error {
	members, err := routeMemberNodes(policy, nodes)
	if err != nil {
		return err
	}
	if providerFile == "" {
		return core.NewError(core.ErrorKindUnsupported, "mihomo.SetRoutePolicy", nil,
			"routing machinery is not predeclared in the current core process; "+
				"an explicit reload is required and no automatic reload was performed")
	}
	if err := writeBalanceProvider(providerFile, members); err != nil {
		return err
	}

	if len(members) == 0 {
		// Pinned Mihomo rejects a live provider update with no proxies. Keep
		// the empty on-disk provider (safe on restart) and explicitly reject so
		// no stale membership can receive traffic.
		info, err := api.group(ctx, SelectGroup)
		if err != nil {
			return err
		}
		if info.Now != RejectProxy {
			return fmt.Errorf("empty round-robin confirmation mismatch: got %q", info.Now)
		}
		return nil
	}

	if err := api.updateProvider(ctx, BalanceProvider); err != nil {
		return err
	}
	gotProvider, err := api.provider(ctx, BalanceProvider)
	if err != nil {
		return err
	}
	want := balanceNames(members)
	if !sameStringSet(providerNames(gotProvider), want) {
		return fmt.Errorf("balance provider readback mismatch: got %v, want %v", providerNames(gotProvider), want)
	}
	group, err := api.group(ctx, BalanceGroup)
	if err != nil {
		return err
	}
	if !sameStringSet(group.All, want) {
		return fmt.Errorf("balance group membership mismatch: got %v, want %v", group.All, want)
	}
	if err := api.selectProxy(ctx, SelectGroup, BalanceGroup); err != nil {
		return err
	}
	confirmed, err := api.group(ctx, SelectGroup)
	if err != nil {
		return err
	}
	if confirmed.Now != BalanceGroup {
		return fmt.Errorf("balanced routing confirmation mismatch: got %q", confirmed.Now)
	}
	return nil
}

// applyRoutePolicyLocked applies a verified policy while opMu is held. Every
// failure path restores the previously verified route, or leaves production
// rejected if restoration is impossible.
func (c *Core) applyRoutePolicyLocked(ctx context.Context, api *apiClient, policy core.RoutePolicy) error {
	c.mu.Lock()
	nodes := append([]node.Node(nil), c.current.Nodes...)
	providerFile := c.balanceFile
	prevRoute := c.route.Clone()
	prevApplied := c.routeApplied
	prevMembers := append([]node.ID(nil), c.balanceMembers...)
	c.mu.Unlock()

	before, err := api.group(ctx, SelectGroup)
	if err != nil {
		return asCoreError("mihomo.SetRoutePolicy", err)
	}

	// Reject before changing membership or selection so a partial apply can
	// never route production through an unintended member set.
	if err := c.rejectForApply(ctx, api, "mihomo.SetRoutePolicy"); err != nil {
		return err
	}

	if err := c.applyPolicyLive(ctx, api, policy, nodes, providerFile); err != nil {
		return c.abortRouteChange(api, before.Now, prevApplied, prevRoute, prevMembers, nodes, providerFile, err)
	}
	c.commitRouteState(policy)
	return nil
}

// commitRouteState records a fully verified policy. It must only be called
// after every live controller step succeeded.
func (c *Core) commitRouteState(policy core.RoutePolicy) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.route = policy.Clone()
	c.routeApplied = true
	if policy.Mode == core.RouteModeRoundRobin {
		c.balanceMembers = append([]node.ID(nil), policy.Members...)
	} else {
		c.balanceMembers = nil
	}
	if policy.Mode == core.RouteModeSingle {
		c.selected = policy.PinnedID
	} else {
		c.selected = ""
	}
}

// abortRouteChange restores the previous verified route, or leaves production
// rejected when restoration fails. It uses a bounded cleanup context so a
// canceled caller cannot prevent fail-closed recovery.
func (c *Core) abortRouteChange(
	api *apiClient,
	beforeTarget string,
	prevApplied bool,
	prevRoute core.RoutePolicy,
	prevMembers []node.ID,
	nodes []node.Node,
	providerFile string,
	cause error,
) error {
	restoreCtx, cancel := context.WithTimeout(context.Background(), c.cleanupTimeout())
	defer cancel()
	restoreErr := c.restoreRoute(restoreCtx, api, beforeTarget, prevApplied, prevRoute, prevMembers, nodes, providerFile)
	if restoreErr == nil {
		c.mu.Lock()
		c.route = prevRoute.Clone()
		c.routeApplied = prevApplied
		c.balanceMembers = append([]node.ID(nil), prevMembers...)
		c.selected = selectedNodeForTarget(beforeTarget, nodes)
		c.state = core.StateReady
		c.lastError = c.redactLocked("routing policy apply failed and was rolled back: " + cause.Error())
		c.since = time.Now()
		c.mu.Unlock()
		c.emit(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleDegraded, Message: "routing policy apply rolled back"})
		return core.NewError(core.ErrorKindUnavailable, "mihomo.SetRoutePolicy", cause,
			"routing policy apply failed; previous verified route restored")
	}

	rejectErr := confirmReject(restoreCtx, api)
	var stopErr error
	if rejectErr != nil {
		stopErr = c.failClosedAndStop("routing policy apply failed and reject failed")
	}
	c.mu.Lock()
	c.selected = ""
	c.route = core.RoutePolicy{}
	c.routeApplied = false
	c.balanceMembers = nil
	c.state = core.StateError
	c.lastError = c.redactLocked("routing policy apply failed and rollback failed: " + cause.Error())
	c.since = time.Now()
	c.mu.Unlock()
	c.emit(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleError, Message: "routing policy apply and rollback failed"})
	return core.NewError(core.ErrorKindUnavailable, "mihomo.SetRoutePolicy",
		errors.Join(cause, restoreErr, rejectErr, stopErr),
		"routing policy apply failed and rollback failed; production rejected")
}

func (c *Core) restoreRoute(
	ctx context.Context,
	api *apiClient,
	beforeTarget string,
	prevApplied bool,
	prevRoute core.RoutePolicy,
	prevMembers []node.ID,
	nodes []node.Node,
	providerFile string,
) error {
	if providerFile != "" {
		members, err := routeMemberNodes(core.RoutePolicy{
			Mode: core.RouteModeRoundRobin, Members: append([]node.ID(nil), prevMembers...),
		}, nodes)
		if err != nil {
			return err
		}
		if err := writeBalanceProvider(providerFile, members); err != nil {
			return err
		}
		if prevApplied && prevRoute.Mode == core.RouteModeRoundRobin && len(prevMembers) > 0 {
			if err := api.updateProvider(ctx, BalanceProvider); err != nil {
				return err
			}
			got, err := api.provider(ctx, BalanceProvider)
			if err != nil {
				return err
			}
			if want := balanceNames(members); !sameStringSet(providerNames(got), want) {
				return fmt.Errorf("restored balance provider readback mismatch: got %v, want %v",
					providerNames(got), want)
			}
		}
	}
	target := beforeTarget
	if target == "" {
		target = RejectProxy
	}
	if target == BalanceGroup && len(prevMembers) == 0 {
		target = RejectProxy
	}
	if err := api.selectProxy(ctx, SelectGroup, target); err != nil {
		return err
	}
	info, err := api.group(ctx, SelectGroup)
	if err != nil {
		return err
	}
	if info.Now != target {
		return fmt.Errorf("restored route confirmation mismatch: got %q, want %q", info.Now, target)
	}
	return nil
}

// cleanupTimeout bounds fail-closed recovery even when the caller's context is
// already canceled. It falls back to the package default for adapters built
// directly without New's defaults.
func (c *Core) cleanupTimeout() time.Duration {
	if c.cfg.StartTimeout > 0 {
		return c.cfg.StartTimeout
	}
	return defaultStartTimeout
}

func selectedNodeForTarget(target string, nodes []node.Node) node.ID {
	for _, n := range nodes {
		if proxyName(n.ID) == target {
			return n.ID
		}
	}
	return ""
}

// restorePreviousRoute reselects the route that was verified before a failed
// reload. It reports whether the previous effective route was restored.
func restorePreviousRoute(ctx context.Context, api *apiClient, prevSelected node.ID, prevRoute core.RoutePolicy, prevApplied bool, prevMembers []node.ID) bool {
	if !prevApplied {
		if prevSelected != "" {
			return selectAndConfirm(ctx, api, proxyName(prevSelected))
		}
		return confirmReject(ctx, api) == nil
	}
	switch prevRoute.Mode {
	case core.RouteModeRoundRobin:
		if len(prevMembers) > 0 {
			return selectAndConfirm(ctx, api, BalanceGroup)
		}
		return confirmReject(ctx, api) == nil
	case core.RouteModeSingle:
		return selectAndConfirm(ctx, api, proxyName(prevRoute.PinnedID))
	default:
		return confirmReject(ctx, api) == nil
	}
}

func selectAndConfirm(ctx context.Context, api *apiClient, name string) bool {
	if err := api.selectProxy(ctx, SelectGroup, name); err != nil {
		return false
	}
	info, err := api.group(ctx, SelectGroup)
	return err == nil && info.Now == name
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
