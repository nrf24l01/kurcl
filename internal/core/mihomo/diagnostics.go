package mihomo

import (
	"context"
	"fmt"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
)

var _ core.DiagnosticsProvider = (*Core)(nil)

// Diagnostics implements core.DiagnosticsProvider. It is cheap and bounded: it
// never starts the core, performs no network I/O, and runs `mihomo -v` at most
// once per adapter instance (the result is cached on Core). It always reports
// the actually detected version, even when the pinned version gate blocks
// capabilities, so the UI can distinguish an old binary from a stopped core.
func (c *Core) Diagnostics(ctx context.Context) (core.Diagnostics, error) {
	if err := ctx.Err(); err != nil {
		return core.Diagnostics{}, core.NewError(core.ErrorKindCanceled, "mihomo.Diagnostics", err, "")
	}
	c.mu.Lock()
	state := c.state
	lastError := c.lastError
	c.mu.Unlock()

	installed, detectionError := c.detectBinaryVersionCached(ctx)
	required, _ := normalizeVersion(c.cfg.RequiredVersion)
	if required == "" {
		required = defaultRequiredVersion
	}
	versionCheck := diagnosticVersionCheck(installed, required, detectionError)

	diagnostics := core.Diagnostics{
		CoreID:                BackendID,
		BinaryPath:            c.cfg.BinaryPath,
		InstalledVersion:      installed,
		VersionDetectionError: detectionError,
		RequiredVersion:       required,
		ProcessState:          state,
		VersionCheck:          versionCheck,
		LastStartError:        lastError,
	}
	diagnostics.Capabilities = diagnosticCapabilities(state, versionCheck, lastError)
	return diagnostics, nil
}

// detectBinaryVersionCached returns the detected Mihomo version, running
// `mihomo -v` at most once. A failure is not cached: a later call may succeed
// after the operator installs the binary.
func (c *Core) detectBinaryVersionCached(ctx context.Context) (string, string) {
	c.versionMu.Lock()
	defer c.versionMu.Unlock()
	c.mu.Lock()
	cached := c.binaryVersion
	c.mu.Unlock()
	if cached != "" {
		return cached, ""
	}
	timeout := c.cfg.StartTimeout
	if timeout <= 0 || timeout > 5*time.Second {
		timeout = 5 * time.Second
	}
	raw, err := probeBinaryVersion(ctx, c.cfg.BinaryPath, timeout)
	if err != nil {
		return "", err.Error()
	}
	detected, ok := normalizeVersion(raw)
	if !ok {
		return "", "could not parse a Mihomo version from `mihomo -v` output"
	}
	c.mu.Lock()
	c.binaryVersion = detected
	c.mu.Unlock()
	return detected, ""
}

func diagnosticVersionCheck(installed, required, detectionError string) core.CapabilityStatus {
	status := core.CapabilityStatus{Name: "version_check", Support: core.SupportSupported}
	switch {
	case detectionError != "":
		status.Support = core.SupportUnknown
		status.Availability = core.AvailabilityError
		status.Reason = core.Reason{Code: core.ReasonVersionDetectionFailed, Message: detectionError}
	case installed == required:
		status.Availability = core.AvailabilityReady
	default:
		status.Availability = core.AvailabilityBlocked
		status.Reason = core.Reason{
			Code:    core.ReasonVersionMismatch,
			Message: fmt.Sprintf("requires Mihomo v%s (pinned/verified); detected v%s", required, installed),
		}
	}
	return status
}

func diagnosticCapabilities(state core.State, versionCheck core.CapabilityStatus, lastError string) []core.CapabilityStatus {
	availability, reason := diagnosticAvailability(state, versionCheck, lastError)
	out := make([]core.CapabilityStatus, 0, 8+6)
	for _, name := range []string{"select", "probe", "reload", "reject", "traffic", "logs", "lifecycle"} {
		out = append(out, core.CapabilityStatus{
			Name: name, Support: core.SupportSupported, Availability: availability, Reason: reason,
		})
	}
	out = append(out, core.CapabilityStatus{
		Name: "mixed_proxy", Support: core.SupportSupported, Availability: availability, Reason: reason,
	})
	out = append(out, core.CapabilityStatus{
		Name: "udp_associate", Support: core.SupportUnsupported,
		Availability: core.AvailabilityBlocked,
		Reason:       core.Reason{Code: core.ReasonCapabilityUnsupported, Message: "UDP ASSOCIATE is not verified for this adapter"},
	})
	for _, protocol := range []node.Protocol{
		node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan,
		node.ProtocolHysteria2, node.ProtocolShadowsocks, node.ProtocolTUIC,
		node.ProtocolAnyTLS, node.ProtocolMieru, node.ProtocolSudoku,
		node.ProtocolSnell, node.ProtocolShadowsocksR, node.ProtocolHysteria,
		node.ProtocolShadowQUIC, node.ProtocolWireGuard, node.ProtocolMASQUE,
		node.ProtocolOpenVPN,
	} {
		out = append(out, core.CapabilityStatus{
			Name: "protocol:" + string(protocol), Support: core.SupportSupported,
			Availability: availability, Reason: reason,
		})
	}
	return out
}

func diagnosticAvailability(state core.State, versionCheck core.CapabilityStatus, lastError string) (core.AvailabilityState, core.Reason) {
	if versionCheck.Availability == core.AvailabilityBlocked {
		return core.AvailabilityBlocked, versionCheck.Reason
	}
	if versionCheck.Availability == core.AvailabilityError {
		return core.AvailabilityUnknown, versionCheck.Reason
	}
	switch state {
	case core.StateReady, core.StateDegraded:
		return core.AvailabilityReady, core.Reason{Code: core.ReasonNone}
	case core.StateStarting:
		return core.AvailabilityUnknown, core.Reason{Code: core.ReasonCoreStarting, Message: "core is starting"}
	case core.StateStopping:
		return core.AvailabilityStopped, core.Reason{Code: core.ReasonCoreStopped, Message: "core is stopping"}
	case core.StateError:
		return core.AvailabilityError, core.Reason{Code: core.ReasonCoreError, Message: lastError}
	default:
		return core.AvailabilityStopped, core.Reason{Code: core.ReasonCoreStopped, Message: "core process is stopped"}
	}
}
