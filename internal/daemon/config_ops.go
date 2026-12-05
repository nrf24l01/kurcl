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
	// Invalid input must leave the working runtime intact.
	Reload(ctx context.Context, yaml string) (ReloadResult, error)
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

// ReloadConfig validates and applies a configuration reload. When yaml is empty
// the on-disk file is reloaded. A successful reload also reconciles the pool so
// changed core/selector settings take effect without a latency-only reselection.
func (s *Service) ReloadConfig(ctx context.Context, yaml string) (ReloadResult, error) {
	s.mu.Lock()
	controller := s.configCtl
	s.mu.Unlock()
	if controller == nil {
		return ReloadResult{}, errors.New("daemon: configuration controller is not configured")
	}
	result, err := controller.Reload(ctx, yaml)
	if err != nil {
		return ReloadResult{}, err
	}
	if result.Applied {
		s.signal(signal{kind: signalMembershipChanged})
	}
	return result, nil
}
