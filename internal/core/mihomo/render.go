package mihomo

import (
	"fmt"
	"net"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"gopkg.in/yaml.v3"
)

type probeListener struct {
	Address  string
	Username string
	Password string
}

type renderOptions struct {
	ControllerSocket    string
	Secret              string
	ProbeListeners      map[node.ID]probeListener
	BalanceProviderPath string
	LogLevel            string
}

// renderRuntime renders a strict, fail-closed Mihomo configuration. It never
// includes provider rules, external controllers, TUN/DNS, or display names.
func renderRuntime(cfg core.RuntimeConfig, opts renderOptions) ([]byte, error) {
	if !filepath.IsAbs(opts.ControllerSocket) {
		return nil, fmt.Errorf("mihomo: controller socket must be absolute")
	}
	host, port, err := loopbackAddress(cfg.Listener.Socks5Address)
	if err != nil {
		return nil, err
	}
	if cfg.Listener.AllowUDP {
		return nil, fmt.Errorf("mihomo: UDP ASSOCIATE is not verified; refusing to advertise it")
	}
	logLevel := opts.LogLevel
	if logLevel == "" {
		logLevel = "info"
	}
	switch logLevel {
	case "debug", "info", "warning", "error":
	default:
		return nil, fmt.Errorf("mihomo: unsupported log level %q", logLevel)
	}
	routing := !cfg.Route.IsZero()
	if routing {
		if opts.BalanceProviderPath == "" || !filepath.IsAbs(opts.BalanceProviderPath) {
			return nil, fmt.Errorf("mihomo: routing requires an absolute balance provider path")
		}
		if filepath.Dir(opts.BalanceProviderPath) != filepath.Dir(opts.ControllerSocket) {
			return nil, fmt.Errorf("mihomo: balance provider must live in the private runtime directory")
		}
	}

	proxies := make([]map[string]any, 0, len(cfg.Nodes))
	members := make([]any, 0, len(cfg.Nodes)+1)
	members = append(members, RejectProxy)
	listeners := make([]map[string]any, 0, len(cfg.Nodes))
	seenIDs := make(map[node.ID]bool, len(cfg.Nodes))
	seenPorts := make(map[int]bool, len(cfg.Nodes)+1)
	seenPorts[port] = true
	sorted := append([]node.Node(nil), cfg.Nodes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, n := range sorted {
		if seenIDs[n.ID] {
			return nil, fmt.Errorf("mihomo: duplicate node id %s", n.ID)
		}
		seenIDs[n.ID] = true
		proxy, err := buildProxy(n)
		if err != nil {
			return nil, fmt.Errorf("mihomo: node %s: %w", n.ID, err)
		}
		proxies = append(proxies, proxy)
		members = append(members, proxyName(n.ID))
		probe, ok := opts.ProbeListeners[n.ID]
		if !ok {
			return nil, fmt.Errorf("mihomo: node %s has no probe listener", n.ID)
		}
		listenHost, listenPort, err := loopbackAddress(probe.Address)
		if err != nil {
			return nil, fmt.Errorf("mihomo: probe listener for %s: %w", n.ID, err)
		}
		if seenPorts[listenPort] {
			if listenPort == port {
				return nil, fmt.Errorf("mihomo: probe listener for %s collides with the production SOCKS port %d", n.ID, port)
			}
			return nil, fmt.Errorf("mihomo: duplicate probe port %d", listenPort)
		}
		seenPorts[listenPort] = true
		if probe.Username == "" || probe.Password == "" {
			return nil, fmt.Errorf("mihomo: probe listener for %s requires credentials", n.ID)
		}
		listeners = append(listeners, map[string]any{
			"name":   "probe-" + string(n.ID),
			"type":   "socks",
			"listen": listenHost,
			"port":   listenPort,
			"proxy":  proxyName(n.ID),
			"udp":    false,
			"users": []map[string]string{{
				"username": probe.Username,
				"password": probe.Password,
			}},
		})
	}

	groups := make([]map[string]any, 0, 2)
	if routing {
		// The balance group is a strict function of the adapter-owned member
		// file. It must never fall back to DIRECT or COMPATIBLE when empty, and
		// interval 0 disables autonomous group health checks.
		groups = append(groups, map[string]any{
			"name":           BalanceGroup,
			"type":           "load-balance",
			"strategy":       "round-robin",
			"use":            []string{BalanceProvider},
			"interval":       0,
			"empty-fallback": RejectProxy,
			"disable-udp":    true,
		})
		members = append([]any{RejectProxy, BalanceGroup}, members[1:]...)
	}
	groups = append(groups, map[string]any{
		"name":             SelectGroup,
		"type":             "select",
		"default-selected": RejectProxy,
		"proxies":          members,
	})

	doc := map[string]any{
		"mode":         "rule",
		"log-level":    logLevel,
		"allow-lan":    false,
		"bind-address": host,
		"port":         0,
		// A single mixed port serves both SOCKS5 and HTTP proxy so one address
		// works for every client. socks-port stays 0 to avoid a second listener.
		"socks-port":               0,
		"mixed-port":               port,
		"redir-port":               0,
		"tproxy-port":              0,
		"external-controller":      "",
		"external-controller-tls":  "",
		"external-controller-pipe": "",
		"external-controller-unix": opts.ControllerSocket,
		"external-ui":              "",
		"external-doh-server":      "",
		"secret":                   opts.Secret,
		"unified-delay":            false,
		"tcp-concurrent":           true,
		"profile": map[string]any{
			// Kurcl owns the desired selection and always re-selects
			// explicitly. Persistent core selection is disabled so a cached
			// selection from a prior run can never be restored before the
			// fail-closed REJECT default applies (pinned v1.19.34 gates both
			// SelectedMap and SetSelected on this flag).
			"store-selected": false,
			"store-fake-ip":  false,
		},
		"dns":          map[string]any{"enable": false},
		"tun":          map[string]any{"enable": false},
		"proxies":      proxies,
		"proxy-groups": groups,
		"rules":        []string{"MATCH," + SelectGroup},
		"listeners":    listeners,
	}
	if routing {
		doc["proxy-providers"] = map[string]any{
			BalanceProvider: map[string]any{
				"type": "file",
				"path": opts.BalanceProviderPath,
				"health-check": map[string]any{
					"enable": false,
				},
				"interval": 0,
			},
		}
	}
	data, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("mihomo: marshal runtime config: %w", err)
	}
	return data, nil
}

// loopbackAddress parses an address and requires a literal loopback IP with a
// usable port. Hostnames such as "localhost" are rejected to avoid bind ambiguity.
func loopbackAddress(address string) (string, int, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return "", 0, fmt.Errorf("mihomo: invalid address %q: %w", address, err)
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil || !ip.IsLoopback() {
		return "", 0, fmt.Errorf("mihomo: address %q must bind to a literal loopback IP", address)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, fmt.Errorf("mihomo: address %q has an invalid port", address)
	}
	return ip.String(), port, nil
}

// validateRuntime checks a RuntimeConfig without touching the running core.
func validateRuntime(cfg core.RuntimeConfig, maxNodes int) error {
	if maxNodes <= 0 {
		maxNodes = defaultMaxNodes
	}
	if len(cfg.Nodes) > maxNodes {
		return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Validate", nil,
			fmt.Sprintf("runtime pool has %d nodes but the mihomo adapter is configured for at most %d "+
				"(one private loopback probe listener per node); reduce the pool, disable nodes, or raise core.max_nodes "+
				"up to the hard cap %d", len(cfg.Nodes), maxNodes, hardMaxNodes))
	}
	if _, _, err := loopbackAddress(cfg.Listener.Socks5Address); err != nil {
		return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Validate", err, "invalid SOCKS listener")
	}
	if cfg.Listener.AllowUDP {
		return core.NewError(core.ErrorKindUnsupported, "mihomo.Validate", nil,
			"UDP ASSOCIATE is not verified for the mihomo adapter")
	}
	seen := make(map[node.ID]bool, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		if seen[n.ID] {
			return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Validate", nil,
				"duplicate node id "+string(n.ID))
		}
		seen[n.ID] = true
		if result := supportNode(n); !result.Supported {
			return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Validate", nil,
				"node "+string(n.ID)+": "+result.Reason)
		}
	}
	if err := cfg.Route.Validate(); err != nil {
		return err
	}
	if !cfg.Route.IsZero() {
		switch cfg.Route.Mode {
		case core.RouteModeSingle:
			if !seen[cfg.Route.PinnedID] {
				return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Validate", nil,
					"pinned node "+string(cfg.Route.PinnedID)+" is not loaded")
			}
		case core.RouteModeRoundRobin:
			for _, id := range cfg.Route.Members {
				if !seen[id] {
					return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Validate", nil,
						"round-robin member "+string(id)+" is not loaded")
				}
			}
		}
	}
	return nil
}
