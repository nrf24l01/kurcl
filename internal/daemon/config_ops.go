package daemon

import (
	"context"
	"errors"
)

// ConfigController is the optional neutral hook the composition root supplies for
// configuration view and safe reload. The daemon itself does not own YAML file
// I/O or adapter reconstruction; it forwards these operations so the RPC layer
// can reach them through one dependency object.
type ConfigController interface {
	// View returns the redacted effective configuration.
	View(ctx context.Context) (ConfigView, error)
	// Reload validates and applies a replacement (empty reloads from disk).
	// Invalid input must leave the working runtime intact. confirm authorises a
	// change that breaks live connections; without it such a change is only
	// described, never applied.
	Reload(ctx context.Context, yaml string, confirm bool) (ReloadResult, error)
	// Update validates and persists edited settings. It never changes the
	// running runtime; differences are reported as restart-required.
	Update(ctx context.Context, expectedRevision uint64, updates []ConfigUpdate) (ConfigUpdateResult, error)
}

// SetConfigController installs the configuration controller after construction.
// It must be called before Start. Passing nil disables config operations.
func (s *Service) SetConfigController(controller ConfigController) {
	s.mu.Lock()
	s.configCtl = controller
	s.mu.Unlock()
}

// GetConfig returns the redacted effective configuration.
func (s *Service) GetConfig(ctx context.Context) (ConfigView, error) {
	s.mu.Lock()
	controller := s.configCtl
	s.mu.Unlock()
	if controller == nil {
		return ConfigView{}, errors.New("daemon: configuration controller is not configured")
	}
	return controller.View(ctx)
}

// ReloadConfig validates and applies a configuration reload through the injected
// controller. When yaml is empty the on-disk file is reloaded.
//
// The daemon does not assume a reload changed the node pool: a reload that only
// changes logging or that is rejected must never trigger a membership
// reconciliation. The controller reports MembershipChanged explicitly, and only
// then does the daemon reconcile. The controller is also responsible for setting
// Applied truthfully (never true unless runtime settings were actually applied)
// and for reporting RestartRequired for changes that cannot be applied live.
func (s *Service) ReloadConfig(ctx context.Context, yaml string, confirm bool) (ReloadResult, error) {
	s.mu.Lock()
	controller := s.configCtl
	s.mu.Unlock()
	if controller == nil {
		return ReloadResult{}, errors.New("daemon: configuration controller is not configured")
	}
	result, err := controller.Reload(ctx, yaml, confirm)
	if err != nil {
		return ReloadResult{}, err
	}
	if result.Applied && result.MembershipChanged {
		s.signal(signal{kind: signalMembershipChanged})
	}
	return result, nil
}

// UpdateConfig validates and persists edited settings through the injected
// controller. A saved edit is a file change, not a live reconfiguration, so it
// never triggers membership reconciliation.
func (s *Service) UpdateConfig(ctx context.Context, expectedRevision uint64, updates []ConfigUpdate) (ConfigUpdateResult, error) {
	s.mu.Lock()
	controller := s.configCtl
	s.mu.Unlock()
	if controller == nil {
		return ConfigUpdateResult{}, errors.New("daemon: configuration controller is not configured")
	}
	return controller.Update(ctx, expectedRevision, updates)
}
