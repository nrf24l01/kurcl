package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
)

func TestTypedErrorClassification(t *testing.T) {
	tests := []struct {
		name      string
		kind      ErrorKind
		sentinel  error
		retryable bool
	}{
		{"unsupported", ErrorKindUnsupported, ErrUnsupported, false},
		{"not ready", ErrorKindNotReady, ErrNotReady, true},
		{"unavailable", ErrorKindUnavailable, ErrUnavailable, true},
		{"invalid config", ErrorKindInvalidConfig, ErrInvalidConfig, false},
		{"timeout", ErrorKindTimeout, ErrTimeout, true},
		{"canceled", ErrorKindCanceled, ErrCanceled, false},
		{"rejected", ErrorKindRejected, ErrRejected, false},
		{"not found", ErrorKindNotFound, ErrNotFound, false},
		{"no selection", ErrorKindNoSelection, ErrNoSelection, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := NewError(tt.kind, "Probe", nil, "detail")
			if !errors.Is(err, tt.sentinel) {
				t.Fatalf("errors.Is(%v, %v) = false", err, tt.sentinel)
			}
			if IsKind(err, tt.kind) != true {
				t.Fatalf("IsKind() = false for %s", tt.kind)
			}
			if err.Retryable != tt.retryable {
				t.Fatalf("Retryable = %v, want %v", err.Retryable, tt.retryable)
			}
			if errors.Is(err, ErrRejected) != (tt.kind == ErrorKindRejected) {
				t.Fatalf("sentinel cross-match for %s", tt.kind)
			}
		})
	}
}

func TestErrorWrapsCauseAndOperation(t *testing.T) {
	cause := context.DeadlineExceeded
	err := NewError(ErrorKindTimeout, "Core.Probe", cause, "probe deadline")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("errors.Is() did not match wrapped cause")
	}
	if !IsTimeout(err) {
		t.Fatalf("IsTimeout() = false")
	}
	if !IsCanceled(NewError(ErrorKindCanceled, "Core.Probe", context.Canceled, "")) {
		t.Fatalf("IsCanceled() = false")
	}
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("errors.As() failed")
	}
	if typed.Op != "Core.Probe" || typed.Detail != "probe deadline" {
		t.Fatalf("typed error fields = %+v", typed)
	}
}

type testFactory struct {
	id  string
	err error
}

func (f testFactory) ID() string { return f.id }

func (f testFactory) New(ctx context.Context, cfg FactoryConfig) (Core, error) {
	if f.err != nil {
		return nil, f.err
	}
	return nil, fmt.Errorf("not implemented in test factory")
}

func TestRegistryRegistrationAndLookup(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(testFactory{id: "z"}); err != nil {
		t.Fatalf("Register(z) error = %v", err)
	}
	if err := registry.Register(testFactory{id: "a"}); err != nil {
		t.Fatalf("Register(a) error = %v", err)
	}
	if err := registry.Register(testFactory{id: "a"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("duplicate Register error = %v, want ErrInvalidConfig", err)
	}

	ids := registry.IDs()
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "z" {
		t.Fatalf("IDs() = %v, want [a z]", ids)
	}
	if factory, ok := registry.Lookup("z"); !ok || factory.ID() != "z" {
		t.Fatalf("Lookup(z) = %v, %v", factory, ok)
	}
	if _, ok := registry.Lookup("missing"); ok {
		t.Fatalf("Lookup(missing) = true")
	}
	if _, err := registry.Open(context.Background(), "missing", FactoryConfig{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Open(missing) error = %v, want ErrUnsupported", err)
	}
}

func TestRegistryRejectsEmptyFactoryID(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(testFactory{id: " "}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Register(empty) error = %v, want ErrInvalidConfig", err)
	}
}

func TestRegistryOpenUsesFactory(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(testFactory{id: "mihomo"}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	_, err := registry.Open(context.Background(), "mihomo", FactoryConfig{BinaryPath: "/bin/core", Logger: slog.Default()})
	if err == nil {
		t.Fatalf("Open() error = nil, want factory error")
	}
}

func TestRuntimeConfigCloneIsDeepCopy(t *testing.T) {
	n, err := node.New("A", node.Connection{
		Protocol:  node.ProtocolVLESS,
		Server:    "example.net",
		Port:      443,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	cfg := RuntimeConfig{
		Generation: 7,
		Nodes:      []node.Node{n},
		Listener:   ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}
	clone := cfg.Clone()
	clone.Nodes[0].Name = "mutated"
	clone.Nodes[0].Connection.Server = "mutated"
	clone.Listener.Socks5Address = "127.0.0.1:9999"
	if cfg.Nodes[0].Name != "A" || cfg.Nodes[0].Connection.Server != "example.net" {
		t.Fatalf("Clone() was shallow for nodes")
	}
	if cfg.Listener.Socks5Address != "127.0.0.1:1080" {
		t.Fatalf("Clone() was shallow for listener")
	}
}

func TestCapabilitiesExposeOptionalFeatures(t *testing.T) {
	caps := Capabilities{
		Protocols: map[node.Protocol]ProtocolCapability{
			node.ProtocolVLESS: {Supported: true},
		},
		Reload: ReloadCapability{Supported: true, Atomic: true},
		Streams: StreamCapabilities{
			Traffic: true, Logs: true, Lifecycle: true,
		},
		Probe:    ProbeCapabilities{Supported: true, ExactHTTPStatus: true, Latency: true},
		Select:   true,
		Reject:   RejectCapability{Supported: true},
		MaxNodes: 1000,
	}
	if !caps.Protocols[node.ProtocolVLESS].Supported {
		t.Fatalf("protocol capability missing")
	}
	if !caps.Reload.Supported || !caps.Reload.Atomic {
		t.Fatalf("reload capability missing")
	}
	if !caps.Streams.Traffic || !caps.Probe.ExactHTTPStatus {
		t.Fatalf("stream/probe capability missing")
	}
}

func TestProbeRequestValidation(t *testing.T) {
	valid := ProbeRequest{
		NodeID:         node.ID("abc"),
		Kind:           ProbePing,
		URL:            "https://www.gstatic.com/generate_204",
		ExpectedStatus: 204,
		Timeout:        5 * time.Second,
		Samples:        3,
		Aggregate:      AggregateMedian,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate(valid) error = %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*ProbeRequest)
	}{
		{"missing node", func(r *ProbeRequest) { r.NodeID = "" }},
		{"unknown kind", func(r *ProbeRequest) { r.Kind = "other" }},
		{"missing url", func(r *ProbeRequest) { r.URL = "" }},
		{"bad status", func(r *ProbeRequest) { r.ExpectedStatus = 0 }},
		{"bad timeout", func(r *ProbeRequest) { r.Timeout = 0 }},
		{"bad samples", func(r *ProbeRequest) { r.Samples = 0 }},
		{"bad aggregate", func(r *ProbeRequest) { r.Aggregate = "mean" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := valid
			tt.mutate(&req)
			if err := req.Validate(); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Validate() error = %v, want ErrInvalidConfig", err)
			}
		})
	}
}
