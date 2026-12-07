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
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// reloadAPIState is a controller stand-in for Reload tests. It models only the
// calls Reload makes: version, config reload, selector read/write, balance
// group membership and private provider update/readback.
type reloadAPIState struct {
	mu                sync.Mutex
	selector          string
	calls             []string
	providerUpdateErr error
	providerReadback  []string
	overrideReadback  bool
	selectErr         map[string]error
	selectErrOnce     map[string]error
	reloadErr         map[string]error
}

func (s *reloadAPIState) record(method, path string) {
	s.calls = append(s.calls, method+" "+path)
}

func (s *reloadAPIState) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *reloadAPIState) selected() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selector
}

func startReloadAPI(t *testing.T, dir string) (*reloadAPIState, *apiClient) {
	t.Helper()
	state := &reloadAPIState{
		selector:      BalanceGroup,
		selectErr:     make(map[string]error),
		selectErrOnce: make(map[string]error),
		reloadErr:     make(map[string]error),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "v1.19.34"})
	})
	mux.HandleFunc("/configs", func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		state.record(r.Method, r.URL.Path)
		var body struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if err := state.reloadErr[filepath.Base(body.Path)]; err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// A reload restores the fail-closed default selection.
		state.selector = RejectProxy
		w.WriteHeader(http.StatusNoContent)
	})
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
			if err, ok := state.selectErrOnce[body.Name]; ok {
				delete(state.selectErrOnce, body.Name)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			state.selector = body.Name
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/proxies/"+BalanceGroup, func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		_ = json.NewEncoder(w).Encode(groupInfo{
			Name: BalanceGroup, Type: "LoadBalance", All: latestBalanceNames(dir),
		})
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
			names := latestBalanceNames(dir)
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

// latestBalanceNames returns the proxy names of the most recently written
// generated balance provider file, mirroring the file the running candidate
// config references.
func latestBalanceNames(dir string) []string {
	matches, err := filepath.Glob(filepath.Join(dir, "balance-[0-9]*.yaml"))
	if err != nil || len(matches) == 0 {
		return nil
	}
	sort.Slice(matches, func(i, j int) bool {
		left, errLeft := os.Stat(matches[i])
		right, errRight := os.Stat(matches[j])
		if errLeft != nil || errRight != nil {
			return matches[i] > matches[j]
		}
		return left.ModTime().After(right.ModTime())
	})
	names, err := balanceProviderNamesFromFile(matches[0])
	if err != nil {
		return nil
	}
	return names
}

// startFakeSOCKS5 accepts the SOCKS5 control negotiation used by the adapter's
// readiness checks and keeps the connection open for the client to close.
func startFakeSOCKS5(t *testing.T, requireAuth bool) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen(socks) error = %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go handleFakeSOCKS(conn, requireAuth)
		}
	}()
	return listener.Addr().String()
}

func handleFakeSOCKS(conn net.Conn, requireAuth bool) {
	defer conn.Close()
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil || head[0] != 0x05 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if !requireAuth {
		_, _ = conn.Write([]byte{0x05, 0x00})
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x02}); err != nil {
		return
	}
	auth := make([]byte, 2)
	if _, err := io.ReadFull(conn, auth); err != nil {
		return
	}
	username := make([]byte, int(auth[1]))
	if _, err := io.ReadFull(conn, username); err != nil {
		return
	}
	length := make([]byte, 1)
	if _, err := io.ReadFull(conn, length); err != nil {
		return
	}
	password := make([]byte, int(length[0]))
	if _, err := io.ReadFull(conn, password); err != nil {
		return
	}
	_, _ = conn.Write([]byte{0x01, 0x00})
}

type reloadHarness struct {
	dir          string
	runtimePath  string
	prevProvider string
	prevRuntime  []byte
	socksAddr    string
	nodeA        node.Node
	nodeB        node.Node
	api          *reloadAPIState
	core         *Core
}

func newReloadHarness(t *testing.T) *reloadHarness {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp/opencode/k", "reload-routing-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	h := &reloadHarness{
		dir:          dir,
		runtimePath:  filepath.Join(dir, "runtime.yaml"),
		prevProvider: filepath.Join(dir, "prev-provider.yaml"),
		prevRuntime:  []byte("previous-runtime-config\n"),
	}
	if err := writePrivateFile(h.runtimePath, h.prevRuntime); err != nil {
		t.Fatalf("writePrivateFile(runtime) error = %v", err)
	}
	h.nodeA = baseVLESS(t, "A", "203.0.113.10", "/a")
	h.nodeB = baseVLESS(t, "B", "203.0.113.11", "/b")
	if err := writeBalanceProvider(h.prevProvider, []node.Node{h.nodeA}); err != nil {
		t.Fatalf("writeBalanceProvider(prev) error = %v", err)
	}
	h.socksAddr = startFakeSOCKS5(t, false)
	listeners := map[node.ID]probeListener{
		h.nodeA.ID: {Address: startFakeSOCKS5(t, true), Username: "ua", Password: "pa"},
		h.nodeB.ID: {Address: startFakeSOCKS5(t, true), Username: "ub", Password: "pb"},
	}
	state, api := startReloadAPI(t, dir)
	h.api = state

	stub := filepath.Join(dir, "mihomo-stub")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("WriteFile(stub) error = %v", err)
	}
	coreImpl, err := New(Config{
		BinaryPath:       stub,
		RuntimeDir:       dir,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		ControllerSecret: "secret",
		StartTimeout:     5 * time.Second,
		StopTimeout:      2 * time.Second,
		APITimeout:       2 * time.Second,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	coreImpl.mu.Lock()
	coreImpl.started = true
	coreImpl.state = core.StateReady
	coreImpl.api = api
	coreImpl.current = core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{h.nodeA, h.nodeB},
		Listener:   core.ListenerConfig{Socks5Address: h.socksAddr},
	}
	coreImpl.listeners = listeners
	coreImpl.generation = 1
	coreImpl.routingPrepared = true
	coreImpl.route = core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{h.nodeA.ID}, Generation: 1,
	}
	coreImpl.routeApplied = true
	coreImpl.balanceMembers = []node.ID{h.nodeA.ID}
	coreImpl.balanceFile = h.prevProvider
	coreImpl.version = "v1.19.34"
	coreImpl.since = time.Now()
	coreImpl.mu.Unlock()
	coreImpl.setRedactorFor([]node.Node{h.nodeA, h.nodeB})
	h.core = coreImpl
	return h
}

func (h *reloadHarness) candidate(route core.RoutePolicy) core.RuntimeConfig {
	return core.RuntimeConfig{
		Generation: 2,
		Nodes:      []node.Node{h.nodeA, h.nodeB},
		Listener:   core.ListenerConfig{Socks5Address: h.socksAddr},
		Route:      route,
	}
}

type reloadSnapshot struct {
	current      core.RuntimeConfig
	generation   uint64
	route        core.RoutePolicy
	routeApplied bool
	members      []node.ID
	balanceFile  string
	state        core.State
	selected     node.ID
}

func (h *reloadHarness) snapshot() reloadSnapshot {
	h.core.mu.Lock()
	defer h.core.mu.Unlock()
	return reloadSnapshot{
		current:      h.core.current.Clone(),
		generation:   h.core.generation,
		route:        h.core.route.Clone(),
		routeApplied: h.core.routeApplied,
		members:      append([]node.ID(nil), h.core.balanceMembers...),
		balanceFile:  h.core.balanceFile,
		state:        h.core.state,
		selected:     h.core.selected,
	}
}

func generatedBalanceFiles(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "balance-[0-9]*.yaml"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	return matches
}

func TestReloadRoutingSuccessCommitsCandidate(t *testing.T) {
	h := newReloadHarness(t)
	policy := core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{h.nodeA.ID, h.nodeB.ID}, Generation: 2,
	}
	if err := h.core.Reload(context.Background(), h.candidate(policy)); err != nil {
		t.Fatalf("Reload() error = %v", err)
	}

	data, err := os.ReadFile(h.runtimePath)
	if err != nil {
		t.Fatalf("ReadFile(runtime) error = %v", err)
	}
	if string(data) == string(h.prevRuntime) {
		t.Fatalf("runtime config was not replaced by the committed candidate")
	}
	if !strings.Contains(string(data), "proxy-providers") {
		t.Fatalf("committed runtime config lacks routing machinery:\n%s", data)
	}

	snap := h.snapshot()
	if snap.generation != 2 || !snap.routeApplied {
		t.Fatalf("committed state = %+v", snap)
	}
	if snap.route.Mode != core.RouteModeRoundRobin || snap.route.Generation != 2 ||
		!sameStringSet(stringIDs(snap.route.Members), stringIDs(policy.Members)) {
		t.Fatalf("committed route = %+v", snap.route)
	}
	if !sameStringSet(stringIDs(snap.members), stringIDs(policy.Members)) {
		t.Fatalf("committed members = %v", snap.members)
	}
	if snap.balanceFile == h.prevProvider || snap.balanceFile == "" {
		t.Fatalf("committed balance file = %q", snap.balanceFile)
	}
	if fileExists(h.prevProvider) {
		t.Fatalf("previous provider file was orphaned after a successful reload")
	}
	if got := h.api.selected(); got != BalanceGroup {
		t.Fatalf("selector = %q, want %q", got, BalanceGroup)
	}
	if got := readBalanceProviderNames(t, snap.balanceFile); !sameStringSet(got, balanceNames([]node.Node{h.nodeA, h.nodeB})) {
		t.Fatalf("committed provider names = %v", got)
	}
}

func TestReloadRoutingStaleOrConflictMakesNoControllerCalls(t *testing.T) {
	h := newReloadHarness(t)
	// Pretend a newer policy generation is already applied.
	h.core.mu.Lock()
	h.core.route = core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{h.nodeA.ID}, Generation: 5,
	}
	h.core.mu.Unlock()

	before := h.api.callCount()
	stale := h.candidate(core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{h.nodeB.ID}, Generation: 4,
	})
	if err := h.core.Reload(context.Background(), stale); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("stale Reload() error = %v, want ErrInvalidConfig", err)
	}
	conflict := h.candidate(core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{h.nodeB.ID}, Generation: 5,
	})
	if err := h.core.Reload(context.Background(), conflict); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("conflict Reload() error = %v, want ErrInvalidConfig", err)
	}
	if after := h.api.callCount(); after != before {
		t.Fatalf("rejected generations performed controller calls: %v", h.api.calls[before:])
	}
	data, err := os.ReadFile(h.runtimePath)
	if err != nil || string(data) != string(h.prevRuntime) {
		t.Fatalf("rejected generation changed runtime config: %q, %v", data, err)
	}
	snap := h.snapshot()
	if snap.route.Generation != 5 || !sameStringSet(stringIDs(snap.members), []string{string(h.nodeA.ID)}) {
		t.Fatalf("rejected generation mutated applied route: %+v", snap.route)
	}
}

func TestReloadRoutingApplyFailureRestoresPreviousState(t *testing.T) {
	tests := []struct {
		name   string
		inject func(*reloadAPIState)
	}{
		{
			name: "provider update failure",
			inject: func(s *reloadAPIState) {
				s.providerUpdateErr = errors.New("injected provider update failure")
			},
		},
		{
			name: "provider readback mismatch",
			inject: func(s *reloadAPIState) {
				s.overrideReadback = true
				s.providerReadback = []string{"kb_wrong"}
			},
		},
		{
			name: "selector failure",
			inject: func(s *reloadAPIState) {
				s.selectErrOnce = map[string]error{
					BalanceGroup: errors.New("injected selector failure"),
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newReloadHarness(t)
			tt.inject(h.api)
			policy := core.RoutePolicy{
				Mode: core.RouteModeRoundRobin, Members: []node.ID{h.nodeA.ID, h.nodeB.ID}, Generation: 2,
			}
			err := h.core.Reload(context.Background(), h.candidate(policy))
			if err == nil {
				t.Fatalf("Reload() = nil, want apply failure")
			}
			if !errors.Is(err, core.ErrUnavailable) {
				t.Fatalf("Reload() error = %v, want ErrUnavailable", err)
			}

			data, readErr := os.ReadFile(h.runtimePath)
			if readErr != nil || string(data) != string(h.prevRuntime) {
				t.Fatalf("previous runtime config was not preserved: %q, %v", data, readErr)
			}
			if got := readBalanceProviderNames(t, h.prevProvider); !sameStringSet(got, []string{balanceProxyName(h.nodeA.ID)}) {
				t.Fatalf("previous provider content = %v, want unchanged previous membership", got)
			}
			snap := h.snapshot()
			if snap.generation != 1 || snap.route.Generation != 1 ||
				snap.route.Mode != core.RouteModeRoundRobin || !snap.routeApplied ||
				!sameStringSet(stringIDs(snap.members), []string{string(h.nodeA.ID)}) ||
				snap.balanceFile != h.prevProvider || snap.state != core.StateReady {
				t.Fatalf("previous state was not restored: %+v", snap)
			}
			if got := h.api.selected(); got != BalanceGroup {
				t.Fatalf("selector = %q, want previous %q", got, BalanceGroup)
			}
			if files := generatedBalanceFiles(t, h.dir); len(files) != 0 {
				t.Fatalf("failed reload orphaned candidate provider files: %v", files)
			}
		})
	}
}

func TestReloadRoutingRollbackFailureConfirmsReject(t *testing.T) {
	h := newReloadHarness(t)
	// Candidate reload succeeds, but restoring the previous runtime config and
	// the previous balanced selection both fail.
	h.api.providerUpdateErr = errors.New("injected provider update failure")
	h.api.reloadErr["runtime.yaml"] = errors.New("injected rollback reload failure")
	policy := core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{h.nodeA.ID, h.nodeB.ID}, Generation: 2,
	}
	err := h.core.Reload(context.Background(), h.candidate(policy))
	if err == nil || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("Reload() error = %v, want rollback failure", err)
	}
	if !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("Reload() error = %v, want ErrUnavailable", err)
	}
	snap := h.snapshot()
	if snap.state != core.StateError || snap.selected != "" || snap.routeApplied || !snap.route.IsZero() || len(snap.members) != 0 {
		t.Fatalf("rollback failure left incoherent state: %+v", snap)
	}
	if got := h.api.selected(); got != RejectProxy {
		t.Fatalf("selector after rollback failure = %q, want REJECT", got)
	}
	data, readErr := os.ReadFile(h.runtimePath)
	if readErr != nil || string(data) != string(h.prevRuntime) {
		t.Fatalf("rollback failure should not rewrite the previous runtime file: %q, %v", data, readErr)
	}
	if files := generatedBalanceFiles(t, h.dir); len(files) == 0 {
		t.Fatalf("rollback failure removed the candidate provider file the process may still reference")
	}
}

func stringIDs(ids []node.ID) []string {
	values := make([]string, 0, len(ids))
	for _, id := range ids {
		values = append(values, string(id))
	}
	return values
}
