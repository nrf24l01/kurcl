package mihomo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"gopkg.in/yaml.v3"
)

func TestRenderRuntimeRoutingMachinery(t *testing.T) {
	a := baseVLESS(t, "Same display name", "203.0.113.10", "/a")
	b := baseVLESS(t, "Same display name", "203.0.113.11", "/b")
	dir := "/tmp/opencode/k/render-routing"
	socket := filepath.Join(dir, "core.sock")
	provider := filepath.Join(dir, "balance-provider.yaml")
	data, err := renderRuntime(core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{a, b},
		Listener:   core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
		Route: core.RoutePolicy{
			Mode:       core.RouteModeRoundRobin,
			Members:    []node.ID{a.ID, b.ID},
			Generation: 2,
		},
	}, renderOptions{
		ControllerSocket:    socket,
		Secret:              "secret",
		BalanceProviderPath: provider,
		ProbeListeners: map[node.ID]probeListener{
			a.ID: {Address: "127.0.0.1:39001", Username: "u1", Password: "p1"},
			b.ID: {Address: "127.0.0.1:39002", Username: "u2", Password: "p2"},
		},
	})
	if err != nil {
		t.Fatalf("renderRuntime() error = %v", err)
	}
	raw := string(data)
	if strings.Contains(raw, "DIRECT") || strings.Contains(raw, "COMPATIBLE") {
		t.Fatalf("routing config contains a non-rejecting fallback:\n%s", raw)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}

	providers := doc["proxy-providers"].(map[string]any)
	providerDoc := providers[BalanceProvider].(map[string]any)
	if providerDoc["type"] != "file" || providerDoc["path"] != provider {
		t.Fatalf("provider = %+v", providerDoc)
	}
	health := providerDoc["health-check"].(map[string]any)
	if health["enable"] != false {
		t.Fatalf("provider health-check = %v, want disabled", health)
	}
	if providerDoc["interval"] != 0 {
		t.Fatalf("provider interval = %v, want 0", providerDoc["interval"])
	}

	groups := doc["proxy-groups"].([]any)
	if len(groups) != 2 {
		t.Fatalf("proxy-groups = %v, want balance and selector", groups)
	}
	balance := groups[0].(map[string]any)
	if balance["name"] != BalanceGroup || balance["type"] != "load-balance" ||
		balance["strategy"] != "round-robin" || balance["interval"] != 0 ||
		balance["empty-fallback"] != RejectProxy {
		t.Fatalf("balance group = %+v", balance)
	}
	use := balance["use"].([]any)
	if len(use) != 1 || use[0] != BalanceProvider {
		t.Fatalf("balance use = %v", use)
	}
	selector := groups[1].(map[string]any)
	if selector["name"] != SelectGroup || selector["default-selected"] != RejectProxy {
		t.Fatalf("selector = %+v", selector)
	}
	members := selector["proxies"].([]any)
	if len(members) != 4 || members[0] != RejectProxy || members[1] != BalanceGroup {
		t.Fatalf("selector members = %v", members)
	}
	var nodeMembers []string
	for _, member := range members[2:] {
		nodeMembers = append(nodeMembers, member.(string))
	}
	if !sameStringSet(nodeMembers, []string{proxyName(a.ID), proxyName(b.ID)}) {
		t.Fatalf("selector node members = %v", nodeMembers)
	}
}

func TestRenderRuntimeZeroRouteStaysBackwardsCompatible(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	data, err := renderRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{a},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{
		ControllerSocket: "/run/user/1000/kurcl/core.sock",
		Secret:           "secret",
		ProbeListeners: map[node.ID]probeListener{
			a.ID: {Address: "127.0.0.1:39001", Username: "u1", Password: "p1"},
		},
	})
	if err != nil {
		t.Fatalf("renderRuntime() error = %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	if _, ok := doc["proxy-providers"]; ok {
		t.Fatalf("zero routing policy rendered a provider")
	}
	groups := doc["proxy-groups"].([]any)
	if len(groups) != 1 {
		t.Fatalf("zero routing policy rendered %d groups", len(groups))
	}
	members := groups[0].(map[string]any)["proxies"].([]any)
	if len(members) != 2 || members[0] != RejectProxy || members[1] != proxyName(a.ID) {
		t.Fatalf("selector members = %v", members)
	}
}

func TestWriteBalanceProviderUsesPrivateNamesAndModes(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	b := baseVLESS(t, "B", "203.0.113.11", "/b")
	dir := filepath.Join(t.TempDir(), "core")
	path := filepath.Join(dir, "balance.yaml")
	if err := writeBalanceProvider(path, []node.Node{b, a}); err != nil {
		t.Fatalf("writeBalanceProvider() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("provider mode = %o, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("runtime dir mode = %o, want 0700", dirInfo.Mode().Perm())
	}
	names := readBalanceProviderNames(t, path)
	if len(names) != 2 || !sameStringSet(names, []string{balanceProxyName(a.ID), balanceProxyName(b.ID)}) {
		t.Fatalf("provider names = %v, want private names", names)
	}
	if err := writeBalanceProvider(path, nil); err != nil {
		t.Fatalf("writeBalanceProvider(empty) error = %v", err)
	}
	if names := readBalanceProviderNames(t, path); len(names) != 0 {
		t.Fatalf("empty provider names = %v", names)
	}
}

func readBalanceProviderNames(t *testing.T, path string) []string {
	t.Helper()
	names, err := balanceProviderNamesFromFile(path)
	if err != nil {
		t.Fatalf("read balance provider: %v", err)
	}
	return names
}

func balanceProviderNamesFromFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Proxies []struct {
			Name string `yaml:"name"`
		} `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(doc.Proxies))
	for _, proxy := range doc.Proxies {
		names = append(names, proxy.Name)
	}
	return names, nil
}

type routingAPIState struct {
	mu                 sync.Mutex
	selector           string
	calls              []string
	providerUpdateErr  error
	providerReadback   []string
	overrideReadback   bool
	selectorMismatch   bool
	selectorMismatchOn bool
	selectErr          map[string]error
}

func (s *routingAPIState) record(method, path string) {
	s.calls = append(s.calls, method+" "+path)
}

func (s *routingAPIState) callCount(prefix string) int {
	count := 0
	for _, call := range s.calls {
		if strings.HasPrefix(call, prefix) {
			count++
		}
	}
	return count
}

func startRoutingAPI(t *testing.T, dir, providerPath string) (*routingAPIState, *apiClient) {
	t.Helper()
	state := &routingAPIState{selector: RejectProxy}
	mux := http.NewServeMux()
	mux.HandleFunc("/proxies/"+SelectGroup, func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(groupInfo{Name: SelectGroup, Type: "Selector", Now: state.selector})
		case http.MethodPut:
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			state.record(r.Method, r.URL.Path)
			if err := state.selectErr[body.Name]; err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			state.selector = body.Name
			if state.selectorMismatchOn && body.Name == BalanceGroup {
				state.selector = "DIRECT"
				state.selectorMismatchOn = false
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/proxies/"+BalanceGroup, func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		names, _ := balanceProviderNamesFromFile(providerPath)
		_ = json.NewEncoder(w).Encode(groupInfo{Name: BalanceGroup, Type: "LoadBalance", All: names})
	})
	mux.HandleFunc("/providers/proxies/"+BalanceProvider, func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			state.record(r.Method, r.URL.Path)
			if state.providerUpdateErr != nil {
				http.Error(w, state.providerUpdateErr.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			state.record(r.Method, r.URL.Path)
			names, _ := balanceProviderNamesFromFile(providerPath)
			if state.overrideReadback {
				names = append([]string(nil), state.providerReadback...)
			}
			info := providerInfo{Name: BalanceProvider, VehicleType: "File"}
			for _, name := range names {
				info.Proxies = append(info.Proxies, struct {
					Name string `json:"name"`
				}{Name: name})
			}
			_ = json.NewEncoder(w).Encode(info)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	socket := filepath.Join(dir, "core.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("Listen(unix) error = %v", err)
	}
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = listener.Close()
	})
	return state, newAPIClient(socket, "secret", 2*time.Second)
}

func routingTestCore(t *testing.T, dir, providerPath string, api *apiClient, prepared bool, nodes []node.Node) *Core {
	t.Helper()
	return &Core{
		cfg:             Config{RuntimeDir: dir, ControllerSecret: "secret"},
		log:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		state:           core.StateReady,
		started:         true,
		routingPrepared: prepared,
		current:         core.RuntimeConfig{Nodes: nodes},
		api:             api,
		balanceFile:     providerPath,
	}
}

func TestSetRoutePolicyLiveRoundRobinAndEmptyRejection(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	b := baseVLESS(t, "B", "203.0.113.11", "/b")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	providerPath := filepath.Join(dir, "balance.yaml")
	if err := writeBalanceProvider(providerPath, nil); err != nil {
		t.Fatalf("writeBalanceProvider() error = %v", err)
	}
	state, api := startRoutingAPI(t, dir, providerPath)
	coreImpl := routingTestCore(t, dir, providerPath, api, true, []node.Node{a, b})
	ctx := context.Background()

	policy := core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID, b.ID}, Generation: 2}
	if err := coreImpl.SetRoutePolicy(ctx, policy); err != nil {
		t.Fatalf("SetRoutePolicy() error = %v", err)
	}
	state.mu.Lock()
	if state.selector != BalanceGroup {
		t.Fatalf("selector = %q, want %q", state.selector, BalanceGroup)
	}
	if state.callCount("PUT /providers/proxies/") != 1 {
		t.Fatalf("provider updates = %d, want 1", state.callCount("PUT /providers/proxies/"))
	}
	state.mu.Unlock()
	names := readBalanceProviderNames(t, providerPath)
	if len(names) != 2 || !sameStringSet(names, []string{balanceProxyName(a.ID), balanceProxyName(b.ID)}) {
		t.Fatalf("provider names = %v", names)
	}
	got, err := coreImpl.RoutePolicy(ctx)
	if err != nil || got.Generation != 2 || len(got.Members) != 2 {
		t.Fatalf("RoutePolicy() = %+v, %v", got, err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() while balanced error = %v, want ErrNoSelection", err)
	}
	if err := coreImpl.Select(ctx, a.ID); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("Select() while balanced error = %v, want ErrUnsupported", err)
	}

	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID}, Generation: 3,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(remove B) error = %v", err)
	}
	if names := readBalanceProviderNames(t, providerPath); len(names) != 1 || names[0] != balanceProxyName(a.ID) {
		t.Fatalf("provider after removal = %v", names)
	}

	state.mu.Lock()
	updatesBeforeEmpty := state.callCount("PUT /providers/proxies/")
	state.mu.Unlock()
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Generation: 4,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(empty) error = %v", err)
	}
	state.mu.Lock()
	if state.selector != RejectProxy {
		t.Fatalf("selector after empty = %q, want REJECT", state.selector)
	}
	if got := state.callCount("PUT /providers/proxies/"); got != updatesBeforeEmpty {
		t.Fatalf("empty policy attempted an unsupported provider update: %d -> %d", updatesBeforeEmpty, got)
	}
	state.mu.Unlock()
	if names := readBalanceProviderNames(t, providerPath); len(names) != 0 {
		t.Fatalf("empty provider file = %v", names)
	}
	got, err = coreImpl.RoutePolicy(ctx)
	if err != nil || len(got.Members) != 0 || got.Mode != core.RouteModeRoundRobin {
		t.Fatalf("RoutePolicy(empty) = %+v, %v", got, err)
	}
}

func TestSetRoutePolicySingleAndSticky(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	providerPath := filepath.Join(dir, "balance.yaml")
	if err := writeBalanceProvider(providerPath, nil); err != nil {
		t.Fatalf("writeBalanceProvider() error = %v", err)
	}
	state, api := startRoutingAPI(t, dir, providerPath)
	coreImpl := routingTestCore(t, dir, providerPath, api, true, []node.Node{a})
	ctx := context.Background()

	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeSingle, PinnedID: a.ID, Generation: 1,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(single) error = %v", err)
	}
	state.mu.Lock()
	if state.selector != proxyName(a.ID) {
		t.Fatalf("selector = %q, want %q", state.selector, proxyName(a.ID))
	}
	state.mu.Unlock()
	selection, err := coreImpl.Selected(ctx)
	if err != nil || selection.NodeID != a.ID {
		t.Fatalf("Selected() = %+v, %v", selection, err)
	}
	if err := coreImpl.Select(ctx, a.ID); err != nil {
		t.Fatalf("Select(pinned) error = %v", err)
	}

	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeSticky, Generation: 2,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(sticky) error = %v", err)
	}
	state.mu.Lock()
	if state.selector != RejectProxy {
		t.Fatalf("selector after sticky = %q, want REJECT", state.selector)
	}
	state.mu.Unlock()
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after sticky error = %v, want ErrNoSelection", err)
	}
}

func TestSetRoutePolicyStaleGenerationDoesNotMutate(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	providerPath := filepath.Join(dir, "balance.yaml")
	if err := writeBalanceProvider(providerPath, nil); err != nil {
		t.Fatalf("writeBalanceProvider() error = %v", err)
	}
	state, api := startRoutingAPI(t, dir, providerPath)
	coreImpl := routingTestCore(t, dir, providerPath, api, true, []node.Node{a})
	ctx := context.Background()
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeSingle, PinnedID: a.ID, Generation: 5}); err != nil {
		t.Fatalf("SetRoutePolicy() error = %v", err)
	}
	state.mu.Lock()
	callsBefore := len(state.calls)
	state.mu.Unlock()
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeSticky, Generation: 4}); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("stale SetRoutePolicy() error = %v, want ErrInvalidConfig", err)
	}
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeSticky, Generation: 5}); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("conflicting SetRoutePolicy() error = %v, want ErrInvalidConfig", err)
	}
	state.mu.Lock()
	if len(state.calls) != callsBefore {
		t.Fatalf("rejected generation performed controller calls: %v", state.calls[callsBefore:])
	}
	state.mu.Unlock()
	if got, err := coreImpl.RoutePolicy(ctx); err != nil || got.Mode != core.RouteModeSingle || got.PinnedID != a.ID {
		t.Fatalf("RoutePolicy() = %+v, %v", got, err)
	}
}

func TestSetRoutePolicyReadbackMismatchRollsBack(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	providerPath := filepath.Join(dir, "balance.yaml")
	if err := writeBalanceProvider(providerPath, nil); err != nil {
		t.Fatalf("writeBalanceProvider() error = %v", err)
	}
	state, api := startRoutingAPI(t, dir, providerPath)
	coreImpl := routingTestCore(t, dir, providerPath, api, true, []node.Node{a})
	state.overrideReadback = true
	state.providerReadback = []string{"kb_wrong"}
	ctx := context.Background()
	err = coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID}})
	if err == nil {
		t.Fatalf("SetRoutePolicy() = nil, want readback mismatch error")
	}
	state.mu.Lock()
	if state.selector != RejectProxy {
		t.Fatalf("selector after rollback = %q, want REJECT", state.selector)
	}
	state.mu.Unlock()
	if names := readBalanceProviderNames(t, providerPath); len(names) != 0 {
		t.Fatalf("provider file after rollback = %v, want empty", names)
	}
	if _, err := coreImpl.RoutePolicy(ctx); err != nil {
		t.Fatalf("RoutePolicy() after rollback error = %v", err)
	}
}

func TestSetRoutePolicySelectorMismatchRollsBack(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	providerPath := filepath.Join(dir, "balance.yaml")
	if err := writeBalanceProvider(providerPath, nil); err != nil {
		t.Fatalf("writeBalanceProvider() error = %v", err)
	}
	state, api := startRoutingAPI(t, dir, providerPath)
	coreImpl := routingTestCore(t, dir, providerPath, api, true, []node.Node{a})
	state.selectorMismatchOn = true
	ctx := context.Background()
	err = coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID}})
	if err == nil {
		t.Fatalf("SetRoutePolicy() = nil, want selector mismatch error")
	}
	state.mu.Lock()
	if state.selector != RejectProxy {
		t.Fatalf("selector after rollback = %q, want REJECT", state.selector)
	}
	state.mu.Unlock()
}

func TestSetRoutePolicyRollbackFailureLeavesProductionRejected(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	providerPath := filepath.Join(dir, "balance.yaml")
	if err := writeBalanceProvider(providerPath, nil); err != nil {
		t.Fatalf("writeBalanceProvider() error = %v", err)
	}
	state, api := startRoutingAPI(t, dir, providerPath)
	coreImpl := routingTestCore(t, dir, providerPath, api, true, []node.Node{a})
	ctx := context.Background()
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeSingle, PinnedID: a.ID, Generation: 1,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(single) error = %v", err)
	}

	// Force a readback mismatch, then fail restoration of the previous
	// single-node route. The adapter must fall back to a confirmed REJECT
	// instead of leaving the broken new policy active.
	state.mu.Lock()
	state.overrideReadback = true
	state.providerReadback = []string{"kb_wrong"}
	state.selectErr = map[string]error{proxyName(a.ID): errors.New("injected restore failure")}
	state.mu.Unlock()
	err = coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID}, Generation: 2,
	})
	if err == nil {
		t.Fatalf("SetRoutePolicy() = nil, want rollback failure")
	}
	if !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("SetRoutePolicy() error = %v, want rollback failure", err)
	}
	if coreImpl.state != core.StateError {
		t.Fatalf("state = %v, want error after rollback failure", coreImpl.state)
	}
	if coreImpl.routeApplied {
		t.Fatalf("rollback failure left a route applied")
	}
	if coreImpl.selected != "" {
		t.Fatalf("rollback failure left node %q selected", coreImpl.selected)
	}
	got, readErr := coreImpl.RoutePolicy(ctx)
	if readErr != nil || !got.IsZero() {
		t.Fatalf("RoutePolicy() after rollback failure = %+v, %v, want zero", got, readErr)
	}
	state.mu.Lock()
	if state.selector != RejectProxy {
		t.Fatalf("selector after rollback failure = %q, want REJECT", state.selector)
	}
	state.mu.Unlock()
	if names := readBalanceProviderNames(t, providerPath); len(names) != 0 {
		t.Fatalf("provider file after rollback failure = %v, want empty", names)
	}
}

func TestSetRoutePolicyProviderUpdateFailureRollsBack(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	providerPath := filepath.Join(dir, "balance.yaml")
	if err := writeBalanceProvider(providerPath, nil); err != nil {
		t.Fatalf("writeBalanceProvider() error = %v", err)
	}
	state, api := startRoutingAPI(t, dir, providerPath)
	state.providerUpdateErr = errors.New("injected update failure")
	coreImpl := routingTestCore(t, dir, providerPath, api, true, []node.Node{a})
	ctx := context.Background()
	err = coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID}})
	if err == nil {
		t.Fatalf("SetRoutePolicy() = nil, want provider update error")
	}
	state.mu.Lock()
	if state.selector != RejectProxy {
		t.Fatalf("selector after rollback = %q, want REJECT", state.selector)
	}
	state.mu.Unlock()
	if names := readBalanceProviderNames(t, providerPath); len(names) != 0 {
		t.Fatalf("provider file after rollback = %v, want empty", names)
	}
}

func TestSetRoutePolicyWriteFailureLeavesProductionRejected(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	notDir := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	providerPath := filepath.Join(notDir, "balance.yaml")
	state, api := startRoutingAPI(t, dir, filepath.Join(dir, "unused.yaml"))
	coreImpl := routingTestCore(t, dir, providerPath, api, true, []node.Node{a})
	ctx := context.Background()
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID}}); err == nil {
		t.Fatalf("SetRoutePolicy() = nil, want write failure")
	}
	state.mu.Lock()
	if state.selector != RejectProxy {
		t.Fatalf("selector after write failure = %q, want REJECT", state.selector)
	}
	state.mu.Unlock()
	if coreImpl.routeApplied {
		t.Fatalf("failed write left a route applied")
	}
}

func TestSetRoutePolicyWithoutPredeclaredMachineryIsExplicit(t *testing.T) {
	a := baseVLESS(t, "A", "203.0.113.10", "/a")
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	state, api := startRoutingAPI(t, dir, filepath.Join(dir, "unused.yaml"))
	coreImpl := routingTestCore(t, dir, filepath.Join(dir, "unused.yaml"), api, false, []node.Node{a})
	ctx := context.Background()
	err = coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeSingle, PinnedID: a.ID})
	if !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("SetRoutePolicy() error = %v, want ErrUnsupported", err)
	}
	if !strings.Contains(err.Error(), "reload") {
		t.Fatalf("error lacks explicit reload requirement: %v", err)
	}
	state.mu.Lock()
	if len(state.calls) != 0 {
		t.Fatalf("unsupported policy performed controller calls: %v", state.calls)
	}
	state.mu.Unlock()
}

func TestRoutingCapabilityReportsProcessLimitation(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-unit-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	coreImpl := routingTestCore(t, dir, filepath.Join(dir, "unused.yaml"), nil, false, nil)
	caps := coreImpl.routingCapability()
	if !caps.Supported || caps.LiveMembership {
		t.Fatalf("routingCapability() = %+v, want supported without live membership", caps)
	}
	if !strings.Contains(caps.Reason, "reload") {
		t.Fatalf("routing capability reason = %q", caps.Reason)
	}
}
