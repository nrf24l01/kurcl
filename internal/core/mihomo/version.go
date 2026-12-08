package mihomo

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
)

const defaultRequiredVersion = "1.19.34"

var versionPattern = regexp.MustCompile(`(?i)v?([0-9]+\.[0-9]+\.[0-9]+)`)

func normalizeVersion(raw string) (string, bool) {
	match := versionPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if len(match) != 2 {
		return "", false
	}
	return match[1], true
}

// ensureVersion verifies the configured binary is the pinned Mihomo version
// before any supported configuration is rendered or started. Unknown/older
// versions are rejected because mihomo -t is not a strict schema check.
func (c *Core) ensureVersion(ctx context.Context) error {
	c.versionMu.Lock()
	defer c.versionMu.Unlock()
	c.mu.Lock()
	checked := c.versionChecked
	versionErr := c.versionErr
	c.mu.Unlock()
	if checked {
		if versionErr != "" {
			return core.NewError(core.ErrorKindUnsupported, "mihomo.VersionCheck", nil, versionErr)
		}
		return nil
	}

	raw, err := probeBinaryVersion(ctx, c.cfg.BinaryPath, c.cfg.StartTimeout)
	if err != nil {
		return err
	}
	detected, ok := normalizeVersion(raw)
	if !ok {
		return core.NewError(core.ErrorKindUnsupported, "mihomo.VersionCheck", nil,
			fmt.Sprintf("could not parse Mihomo version from %q", raw))
	}
	required, _ := normalizeVersion(c.cfg.RequiredVersion)
	if detected != required {
		message := fmt.Sprintf("requires Mihomo v%s (pinned/verified); detected v%s", required, detected)
		c.mu.Lock()
		c.versionChecked = true
		c.binaryVersion = detected
		c.versionErr = message
		c.mu.Unlock()
		return core.NewError(core.ErrorKindUnsupported, "mihomo.VersionCheck", nil, message)
	}
	c.mu.Lock()
	c.versionChecked = true
	c.binaryVersion = detected
	c.versionErr = ""
	c.mu.Unlock()
	return nil
}

func (c *Core) verifyVersion(raw string) error {
	detected, ok := normalizeVersion(raw)
	if !ok {
		return core.NewError(core.ErrorKindUnsupported, "mihomo.VersionCheck", nil,
			fmt.Sprintf("could not parse Mihomo version from %q", raw))
	}
	required, _ := normalizeVersion(c.cfg.RequiredVersion)
	if detected != required {
		return core.NewError(core.ErrorKindUnsupported, "mihomo.VersionCheck", nil,
			fmt.Sprintf("requires Mihomo v%s (pinned/verified); detected v%s", required, detected))
	}
	return nil
}

func probeBinaryVersion(ctx context.Context, binary string, timeout time.Duration) (string, error) {
	if timeout <= 0 || timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(probeCtx, binary, "-v")
	output, err := command.CombinedOutput()
	if probeCtx.Err() != nil {
		return "", core.NewError(core.ErrorKindTimeout, "mihomo.VersionCheck", probeCtx.Err(), "mihomo -v timed out")
	}
	if err != nil {
		return "", core.NewError(core.ErrorKindUnavailable, "mihomo.VersionCheck", err, "mihomo -v failed")
	}
	return strings.TrimSpace(string(output)), nil
}

func (c *Core) versionStatus() (checked bool, errMessage string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.versionChecked, c.versionErr
}

func supportedCapabilities(maxNodes int) core.Capabilities {
	protocols := map[node.Protocol]core.ProtocolCapability{}
	for _, protocol := range []node.Protocol{
		node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan,
		node.ProtocolHysteria2, node.ProtocolShadowsocks, node.ProtocolTUIC,
		node.ProtocolAnyTLS, node.ProtocolMieru, node.ProtocolSudoku,
		node.ProtocolSnell, node.ProtocolShadowsocksR, node.ProtocolHysteria,
		node.ProtocolShadowQUIC, node.ProtocolWireGuard, node.ProtocolMASQUE,
		node.ProtocolOpenVPN,
	} {
		protocols[protocol] = core.ProtocolCapability{Supported: true}
	}
	return core.Capabilities{
		Protocols: protocols,
		Reload: core.ReloadCapability{
			Supported:        true,
			Atomic:           false,
			DisruptsSessions: true,
			Reason:           "Mihomo ApplyConfig is not transactional; Kurcl validates, verifies and rolls back best-effort",
		},
		Streams: core.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
		Probe:   core.ProbeCapabilities{Supported: true, ExactHTTPStatus: true, Latency: true},
		Select:  true,
		Reject:  core.RejectCapability{Supported: true, StopsListener: false},
		Routing: core.RoutingCapability{
			Supported:      true,
			LiveMembership: true,
			Modes:          []core.RouteMode{core.RouteModeSticky, core.RouteModeSingle, core.RouteModeRoundRobin},
		},
		UDPAssociate: false,
		MixedProxy:   true,
		MaxNodes:     maxNodes,
	}
}

func unsupportedCapabilities(maxNodes int, reason string) core.Capabilities {
	protocols := map[node.Protocol]core.ProtocolCapability{}
	for _, protocol := range []node.Protocol{
		node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan,
		node.ProtocolHysteria2, node.ProtocolShadowsocks, node.ProtocolTUIC,
		node.ProtocolAnyTLS, node.ProtocolMieru, node.ProtocolSudoku,
		node.ProtocolSnell, node.ProtocolShadowsocksR, node.ProtocolHysteria,
		node.ProtocolShadowQUIC, node.ProtocolWireGuard, node.ProtocolMASQUE,
		node.ProtocolOpenVPN,
	} {
		protocols[protocol] = core.ProtocolCapability{Supported: false, Reason: reason}
	}
	return core.Capabilities{
		Protocols:    protocols,
		Reload:       core.ReloadCapability{Supported: false, Reason: reason},
		Streams:      core.StreamCapabilities{},
		Probe:        core.ProbeCapabilities{Supported: false, Reason: reason},
		Select:       false,
		Reject:       core.RejectCapability{Supported: false, Reason: reason},
		Routing:      core.RoutingCapability{Supported: false, Reason: reason},
		UDPAssociate: false,
		MixedProxy:   false,
		MaxNodes:     maxNodes,
	}
}
