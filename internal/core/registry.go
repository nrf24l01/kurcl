package core

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"sync"
)

// FactoryConfig carries generic construction options. Backend-specific paths
// are supplied as configuration, not interpreted by higher-level services.
// MaxNodes is the configured runtime pool cap; adapters that own per-node
// resources may clamp it and advertise the effective value in
// Capabilities.MaxNodes. Zero means "use the adapter default".
type FactoryConfig struct {
	BinaryPath string
	Logger     *slog.Logger
	MaxNodes   int
}

// Factory creates one core instance. Factories are registered by stable ID at
// the composition root; no global registry exists.
type Factory interface {
	ID() string
	New(ctx context.Context, cfg FactoryConfig) (Core, error)
}

// Registry is a concurrency-safe backend factory registry.
type Registry struct {
	mu        sync.RWMutex
	factories map[string]Factory
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{factories: make(map[string]Factory)}
}

// Register adds a factory. Duplicate or empty IDs are invalid configuration.
func (r *Registry) Register(factory Factory) error {
	if factory == nil {
		return invalidConfig("Registry.Register", "factory must not be nil")
	}
	id := strings.TrimSpace(factory.ID())
	if id == "" {
		return invalidConfig("Registry.Register", "factory id must not be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.factories[id]; exists {
		return invalidConfig("Registry.Register", "factory already registered: "+id)
	}
	r.factories[id] = factory
	return nil
}

// Lookup returns a registered factory.
func (r *Registry) Lookup(id string) (Factory, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	factory, ok := r.factories[id]
	return factory, ok
}

// IDs returns registered IDs in deterministic order.
func (r *Registry) IDs() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]string, 0, len(r.factories))
	for id := range r.factories {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Open constructs a core by backend ID.
func (r *Registry) Open(ctx context.Context, id string, cfg FactoryConfig) (Core, error) {
	factory, ok := r.Lookup(id)
	if !ok {
		return nil, NewError(ErrorKindUnsupported, "Registry.Open", nil, "unknown backend "+id)
	}
	core, err := factory.New(ctx, cfg)
	if err != nil {
		return nil, NewError(ErrorKindUnavailable, "Registry.Open", err, "backend "+id)
	}
	if core == nil {
		return nil, NewError(ErrorKindInternal, "Registry.Open", nil, "backend "+id+" returned nil core")
	}
	return core, nil
}
