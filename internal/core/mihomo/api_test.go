package mihomo

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

func startUnixController(t *testing.T, handler http.Handler) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "core.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("Listen(unix) error = %v", err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = os.Remove(socket)
	})
	return socket
}

func TestAPIClientContract(t *testing.T) {
	var selected string
	var selectedMu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "v1.19.34"})
	})
	mux.HandleFunc("/proxies/"+SelectGroup, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			selectedMu.Lock()
			selected = body.Name
			selectedMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		selectedMu.Lock()
		now := selected
		selectedMu.Unlock()
		_ = json.NewEncoder(w).Encode(groupInfo{Name: SelectGroup, Type: "select", Now: now, All: []string{RejectProxy}})
	})
	mux.HandleFunc("/configs", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("bad config"))
	})
	mux.HandleFunc("/logs", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	socket := startUnixController(t, mux)
	client := newAPIClient(socket, "secret", time.Second)
	defer client.closeIdle()
	ctx := context.Background()

	version, err := client.version(ctx)
	if err != nil || version != "v1.19.34" {
		t.Fatalf("version() = %q, %v", version, err)
	}
	if err := client.selectProxy(ctx, SelectGroup, RejectProxy); err != nil {
		t.Fatalf("selectProxy() error = %v", err)
	}
	info, err := client.group(ctx, SelectGroup)
	if err != nil || info.Now != RejectProxy {
		t.Fatalf("group() = %+v, %v", info, err)
	}
	if err := client.reloadConfig(ctx, "/tmp/next.yaml", false); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("reloadConfig() error = %v, want ErrInvalidConfig", err)
	}
	if _, err := client.stream(ctx, "/logs", nil); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("stream(/logs) error = %v, want ErrUnsupported", err)
	}
}

func TestAPIClientTimeoutAndMissingSocket(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "late"})
	})
	socket := startUnixController(t, mux)
	client := newAPIClient(socket, "secret", 50*time.Millisecond)
	defer client.closeIdle()
	if _, err := client.version(context.Background()); !core.IsTimeout(err) {
		t.Fatalf("version() error = %v, want timeout", err)
	}

	missing := newAPIClient(filepath.Join(t.TempDir(), "missing.sock"), "secret", 100*time.Millisecond)
	defer missing.closeIdle()
	if _, err := missing.version(context.Background()); !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("version(missing) error = %v, want ErrUnavailable", err)
	}
}
