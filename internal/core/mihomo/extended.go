package mihomo

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/nrf24l01/kurcl/internal/node"
)

// Extended protocol support.
//
// The pinned Mihomo v1.19.34 binary implements these outbound types in addition
// to the original six. Each one is mapped faithfully: every option the parser
// accepts is either rendered with its exact backend field name or rejected, so
// nothing is silently dropped.
//
// Protocols deliberately NOT implemented: tailscale, zerotier, easytier,
// trusttunnel and ssh (explicitly out of scope for this build).

// extendedProtocols lists the proxy types handled by this file.
var extendedProtocols = map[node.Protocol]bool{
	node.ProtocolAnyTLS:       true,
	node.ProtocolMieru:        true,
	node.ProtocolSudoku:       true,
	node.ProtocolSnell:        true,
	node.ProtocolShadowsocksR: true,
	node.ProtocolHysteria:     true,
	node.ProtocolShadowQUIC:   true,
	node.ProtocolWireGuard:    true,
	node.ProtocolMASQUE:       true,
	node.ProtocolOpenVPN:      true,
}

func isExtendedProtocol(p node.Protocol) bool { return extendedProtocols[p] }

// extraKind is how an Extra value is rendered into the backend config.
type extraKind int

const (
	extraString extraKind = iota
	extraBool
	extraInt
	extraCSV  // comma-joined list rendered as a YAML list
	extraEnum // validated string from a fixed set
)

// extendedCommonExtraKeys are the generic Clash dialer options every extended
// proxy accepts. They mirror buildExtraProxy's semantics so an extended node
// behaves like the original six instead of rejecting standard provider keys.
// dialer-proxy is deliberately absent: it references a generated proxy name a
// user cannot address, and buildExtraProxy rejects it for the same reason.
var extendedCommonExtraKeys = map[string]extraKind{
	"udp":            extraBool,
	"tfo":            extraBool,
	"mptcp":          extraBool,
	"ip-version":     extraEnum,
	"interface-name": extraString,
	"routing-mark":   extraInt,
}

var extendedIPVersions = map[string]bool{
	"dual": true, "ipv4": true, "ipv6": true, "ipv4-prefer": true, "ipv6-prefer": true,
}

// extendedExtraKeys is the exact, per-protocol allowlist of Extra keys together
// with their backend value type. Any Extra key outside this table is rejected so
// an option can never be dropped silently.
var extendedExtraKeys = map[node.Protocol]map[string]extraKind{
	node.ProtocolMieru: {
		"port-range":      extraString,
		"multiplexing":    extraString,
		"traffic-pattern": extraString,
	},
	node.ProtocolSudoku: {
		"aead-method":          extraString,
		"padding-min":          extraInt,
		"padding-max":          extraInt,
		"table-type":           extraString,
		"custom-table":         extraString,
		"custom-tables":        extraCSV,
		"multiplex":            extraString,
		"enable-pure-downlink": extraBool,
		"httpmask.disable":     extraBool,
		"httpmask.mode":        extraString,
		"httpmask.tls":         extraBool,
		"httpmask.host":        extraString,
		"httpmask.path-root":   extraString,
		"httpmask.multiplex":   extraString,
	},
	node.ProtocolSnell: {
		"version":        extraInt,
		"obfs-opts.mode": extraString,
		"obfs-opts.host": extraString,
	},
	node.ProtocolShadowsocksR: {
		"protocol":       extraString,
		"obfs-param":     extraString,
		"protocol-param": extraString,
	},
	node.ProtocolHysteria: {
		"protocol": extraString,
		"ports":    extraString,
	},
	node.ProtocolShadowQUIC: {
		"quic-versions":           extraCSV,
		"udp-over-stream":         extraBool,
		"zero-rtt":                extraBool,
		"keep-alive-interval":     extraInt,
		"congestion-controller":   extraString,
		"cwnd":                    extraInt,
		"bbr-profile":             extraString,
		"max-datagram-frame-size": extraInt,
		"max-open-streams":        extraInt,
		"recv-window-conn":        extraInt,
		"recv-window":             extraInt,
		"disable-mtu-discovery":   extraBool,
	},
	node.ProtocolMASQUE: {
		"congestion-controller": extraString,
		"bbr-profile":           extraString,
		"handshake-timeout":     extraInt,
	},
	node.ProtocolOpenVPN: {
		"cipher": extraString,
	},
}

// extendedNestedKeys maps a dotted Extra key onto the nested YAML object the
// backend expects, e.g. "httpmask.mode" -> {"httpmask": {"mode": ...}}.
var extendedNestedKeys = map[string][2]string{
	"httpmask.disable":   {"httpmask", "disable"},
	"httpmask.mode":      {"httpmask", "mode"},
	"httpmask.tls":       {"httpmask", "tls"},
	"httpmask.host":      {"httpmask", "host"},
	"httpmask.path-root": {"httpmask", "path-root"},
	"httpmask.multiplex": {"httpmask", "multiplex"},
	"obfs-opts.mode":     {"obfs-opts", "mode"},
	"obfs-opts.host":     {"obfs-opts", "host"},
}

// buildExtendedExtras validates and converts the Extra map for an extended
// protocol into backend-ready YAML values.
func buildExtendedExtras(n node.Node) (map[string]any, []string, error) {
	if len(n.ProtocolOptions.Extra) == 0 {
		return nil, nil, nil
	}
	allowed := extendedExtraKeys[n.Protocol]
	keys := make([]string, 0, len(n.ProtocolOptions.Extra))
	for key := range n.ProtocolOptions.Extra {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var warnings []string
	out := make(map[string]any, len(keys))
	for _, key := range keys {
		value := n.ProtocolOptions.Extra[key]
		kind, known := allowed[key]
		if !known {
			var common bool
			kind, common = extendedCommonExtraKeys[key]
			if !common {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra." + key},
					"unsupported option %q for %s", key, n.Protocol)
			}
		}
		if kind == extraEnum {
			if !extendedIPVersions[strings.ToLower(strings.TrimSpace(value))] {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra." + key},
					"unsupported %s %q", key, value)
			}
		}
		if key == "interface-name" && strings.TrimSpace(value) != "" {
			warnings = append(warnings,
				"interface-name requires privileged SO_BINDTODEVICE; it is preserved but may fail when Kurcl runs unprivileged")
		}
		if key == "routing-mark" {
			warnings = append(warnings,
				"routing-mark requires privileged SO_MARK; it is preserved but may fail when Kurcl runs unprivileged")
		}
		if hasControl(value) {
			return nil, nil, unsupportedFields([]string{"protocol_options.extra." + key},
				"option %q contains a control character", key)
		}
		converted, err := convertExtraValue(n.Protocol, key, kind, value)
		if err != nil {
			return nil, nil, err
		}
		if parent, ok := extendedNestedKeys[key]; ok {
			nested, _ := out[parent[0]].(map[string]any)
			if nested == nil {
				nested = make(map[string]any)
				out[parent[0]] = nested
			}
			nested[parent[1]] = converted
			continue
		}
		out[key] = converted
	}
	return out, warnings, nil
}

func convertExtraValue(protocol node.Protocol, key string, kind extraKind, value string) (any, error) {
	trimmed := strings.TrimSpace(value)
	field := "protocol_options.extra." + key
	switch kind {
	case extraBool:
		if trimmed == "" {
			// An empty value means "not set"; omit rather than guess.
			return nil, nil
		}
		parsed, err := parseExtraBool(trimmed)
		if err != nil {
			return nil, unsupportedFields([]string{field}, "%s must be true or false", key)
		}
		return parsed, nil
	case extraInt:
		if trimmed == "" {
			return nil, nil
		}
		number, err := parseExtraInt(trimmed)
		if err != nil {
			return nil, unsupportedFields([]string{field}, "%s must be an integer", key)
		}
		return int(number), nil
	case extraCSV:
		if trimmed == "" {
			return nil, nil
		}
		parts := strings.Split(trimmed, ",")
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			if item := strings.TrimSpace(part); item != "" {
				out = append(out, item)
			}
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	default:
		if trimmed == "" {
			return nil, nil
		}
		return trimmed, nil
	}
}

// validateExtendedCredentials checks the required fields for an extended
// protocol. It is called from validateCredentials.
func validateExtendedCredentials(n node.Node) error {
	if err := validateNonNegative(n); err != nil {
		return err
	}
	if err := validateKeyMaterial(n); err != nil {
		return err
	}
	switch n.Protocol {
	case node.ProtocolAnyTLS:
		if n.Credential.Password == "" {
			return unsupportedFields([]string{"credential.password"}, "anytls requires a password")
		}
		if n.Security.Mode != node.SecurityTLS {
			return unsupportedFields([]string{"security.mode"}, "anytls requires TLS")
		}
		if n.Security.Mode == node.SecurityReality {
			return unsupportedFields([]string{"security.reality"},
				"Mihomo does not support AnyTLS combined with REALITY")
		}
	case node.ProtocolMieru:
		if n.Credential.Username == "" || n.Credential.Password == "" {
			return unsupportedFields([]string{"credential"}, "mieru requires a username and password")
		}
		switch n.Transport.Type {
		case node.TransportTCP, node.TransportQUIC:
		default:
			return unsupportedFields([]string{"transport.type"},
				"mieru transport must be TCP or UDP")
		}
		if n.Security.Mode != node.SecurityNone {
			return unsupportedFields([]string{"security.mode"}, "mieru does not use TLS settings")
		}
	case node.ProtocolSudoku:
		if n.Credential.Password == "" {
			return unsupportedFields([]string{"credential.password"}, "sudoku requires a key")
		}
		if n.Security.Mode != node.SecurityNone {
			return unsupportedFields([]string{"security.mode"}, "sudoku does not use TLS settings")
		}
	case node.ProtocolSnell:
		if n.Credential.Password == "" {
			return unsupportedFields([]string{"credential.password"}, "snell requires a psk")
		}
		if n.Security.Mode != node.SecurityNone {
			return unsupportedFields([]string{"security.mode"}, "snell does not use TLS settings")
		}
	case node.ProtocolShadowsocksR:
		if n.Credential.Method == "" || n.Credential.Password == "" ||
			n.ProtocolOptions.Obfuscation == "" {
			return unsupportedFields([]string{"credential"},
				"shadowsocksr requires a cipher, password and obfs")
		}
		if _, ok := n.ProtocolOptions.Extra["protocol"]; !ok {
			return unsupportedFields([]string{"protocol_options.extra.protocol"},
				"shadowsocksr requires a protocol")
		}
		if n.Security.Mode != node.SecurityNone {
			return unsupportedFields([]string{"security.mode"}, "shadowsocksr does not use TLS settings")
		}
	case node.ProtocolHysteria:
		if n.ProtocolOptions.UpMbps <= 0 || n.ProtocolOptions.DownMbps <= 0 {
			return unsupportedFields([]string{"protocol_options"},
				"hysteria requires positive up and down bandwidth")
		}
		if n.Security.Mode != node.SecurityTLS {
			return unsupportedFields([]string{"security.mode"}, "hysteria requires TLS")
		}
	case node.ProtocolShadowQUIC:
		if n.Credential.Username == "" || n.Credential.Password == "" {
			return unsupportedFields([]string{"credential"},
				"shadowquic requires a username and password")
		}
		if n.Security.Mode != node.SecurityTLS {
			return unsupportedFields([]string{"security.mode"}, "shadowquic requires TLS")
		}
	case node.ProtocolWireGuard:
		wg := n.WireGuard
		if wg == nil {
			return unsupportedFields([]string{"wireguard"}, "wireguard requires tunnel options")
		}
		if strings.TrimSpace(wg.PrivateKey) == "" {
			return unsupportedFields([]string{"wireguard.private_key"}, "wireguard requires a private key")
		}
		if strings.TrimSpace(wg.PublicKey) == "" {
			return unsupportedFields([]string{"wireguard.public_key"}, "wireguard requires a server public key")
		}
		if strings.TrimSpace(wg.LocalIP) == "" {
			return unsupportedFields([]string{"wireguard.local_ip"}, "wireguard requires a local IP")
		}
		if n.Security.Mode != node.SecurityNone {
			return unsupportedFields([]string{"security.mode"}, "wireguard does not use TLS settings")
		}
	case node.ProtocolMASQUE:
		m := n.MASQUE
		if m == nil {
			return unsupportedFields([]string{"masque"}, "masque requires tunnel options")
		}
		if strings.TrimSpace(m.PrivateKey) == "" || strings.TrimSpace(m.PublicKey) == "" {
			return unsupportedFields([]string{"masque"},
				"masque requires a private key and server public key")
		}
		if n.Security.Mode != node.SecurityTLS {
			return unsupportedFields([]string{"security.mode"}, "masque requires TLS")
		}
	case node.ProtocolOpenVPN:
		o := n.OpenVPN
		if o == nil || strings.TrimSpace(o.CA) == "" {
			return unsupportedFields([]string{"openvpn.ca"}, "openvpn requires a CA certificate")
		}
		if n.Security.Mode != node.SecurityNone {
			return unsupportedFields([]string{"security.mode"}, "openvpn manages its own transport security")
		}
	}
	return nil
}

// renderExtended writes the backend fields for an extended protocol.
func renderExtended(proxy map[string]any, n node.Node, plan proxyPlan) error {
	switch n.Protocol {
	case node.ProtocolAnyTLS:
		proxy["password"] = plan.password
		applyExtendedTLS(proxy, plan)
	case node.ProtocolMieru:
		proxy["username"] = n.Credential.Username
		proxy["password"] = plan.password
		transport := "TCP"
		if n.Transport.Type == node.TransportQUIC {
			transport = "UDP"
		}
		proxy["transport"] = transport
	case node.ProtocolSudoku:
		proxy["key"] = plan.password
	case node.ProtocolSnell:
		proxy["psk"] = plan.password
		if version := extraValue(plan.extra, "version"); version != "" {
			number, err := strconv.Atoi(version)
			if err != nil {
				return unsupportedFields([]string{"protocol_options.extra.version"},
					"snell version must be an integer")
			}
			proxy["version"] = number
		}
	case node.ProtocolShadowsocksR:
		proxy["cipher"] = strings.ToLower(plan.method)
		proxy["password"] = plan.password
		proxy["obfs"] = strings.ToLower(plan.obfs)
		proxy["protocol"] = extraValue(plan.extra, "protocol")
	case node.ProtocolHysteria:
		if plan.password != "" {
			proxy["auth-str"] = plan.password
		}
		proxy["up"] = fmt.Sprintf("%d Mbps", plan.upMbps)
		proxy["down"] = fmt.Sprintf("%d Mbps", plan.downMbps)
		if plan.obfs != "" {
			proxy["obfs"] = plan.obfs
		}
		applyExtendedTLS(proxy, plan)
	case node.ProtocolShadowQUIC:
		proxy["username"] = n.Credential.Username
		proxy["password"] = plan.password
		applyExtendedTLS(proxy, plan)
	case node.ProtocolWireGuard:
		renderWireGuard(proxy, n.WireGuard)
	case node.ProtocolMASQUE:
		renderMASQUE(proxy, n.MASQUE)
		// MASQUE is TLS-only and accepts sni/alpn/skip-cert-verify like the
		// other TLS types; dropping them would silently weaken the connection.
		applyExtendedTLS(proxy, plan)
	case node.ProtocolOpenVPN:
		renderOpenVPN(proxy, n.OpenVPN)
	}
	return nil
}

// applyExtendedTLS renders the shared TLS fields for the extended types. All of
// them use `sni` rather than `servername`.
func applyExtendedTLS(proxy map[string]any, plan proxyPlan) {
	proxy["tls"] = true
	if plan.sni != "" {
		proxy["sni"] = plan.sni
	}
	if len(plan.alpn) > 0 {
		proxy["alpn"] = append([]string(nil), plan.alpn...)
	}
	if plan.clientFingerprint != "" {
		proxy["client-fingerprint"] = strings.ToLower(plan.clientFingerprint)
	}
	if plan.insecure {
		proxy["skip-cert-verify"] = true
	}
	if plan.certPin != "" {
		// SHA-256 certificate pin; the pinned backend calls this `fingerprint`.
		proxy["fingerprint"] = plan.certPin
	}
}

// validateKeyMaterial rejects key material the backend cannot parse. Without
// this, one malformed node would make the pinned binary reject the ENTIRE
// runtime config, failing every node closed instead of just that one.
func validateKeyMaterial(n node.Node) error {
	if wg := n.WireGuard; wg != nil {
		for name, value := range map[string]string{
			"private_key": wg.PrivateKey, "public_key": wg.PublicKey, "preshared_key": wg.PresharedKey,
		} {
			if value == "" {
				continue
			}
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
			if err != nil || len(decoded) != 32 {
				return unsupportedFields([]string{"wireguard." + name},
					"wireguard %s must be base64 of exactly 32 bytes (an x25519 key)", name)
			}
		}
	}
	if m := n.MASQUE; m != nil {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.PrivateKey))
		if err != nil {
			return unsupportedFields([]string{"masque.private_key"},
				"masque private key must be base64 DER")
		}
		if _, err := x509.ParseECPrivateKey(raw); err != nil {
			return unsupportedFields([]string{"masque.private_key"},
				"masque private key must be a DER-encoded EC private key")
		}
		pubRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.PublicKey))
		if err != nil {
			return unsupportedFields([]string{"masque.public_key"},
				"masque public key must be base64 DER")
		}
		if _, err := x509.ParsePKIXPublicKey(pubRaw); err != nil {
			return unsupportedFields([]string{"masque.public_key"},
				"masque public key must be a DER-encoded PKIX public key")
		}
	}
	if o := n.OpenVPN; o != nil && strings.TrimSpace(o.CA) != "" {
		block, _ := pem.Decode([]byte(o.CA))
		if block == nil || block.Type != "CERTIFICATE" {
			return unsupportedFields([]string{"openvpn.ca"},
				"openvpn ca must contain a PEM CERTIFICATE block")
		}
	}
	return nil
}

// validateNonNegative rejects negative tunnel integers instead of silently
// omitting them (the renderers only emit values > 0).
func validateNonNegative(n node.Node) error {
	if wg := n.WireGuard; wg != nil {
		if wg.MTU < 0 {
			return unsupportedFields([]string{"wireguard.mtu"}, "wireguard mtu must not be negative")
		}
		if wg.PersistentKeepalive < 0 {
			return unsupportedFields([]string{"wireguard.persistent_keepalive"},
				"wireguard persistent-keepalive must not be negative")
		}
		if a := wg.Amnezia; a != nil {
			for name, value := range map[string]int{
				"version": a.Version, "jc": a.JC, "jmin": a.JMin, "jmax": a.JMax,
				"s1": a.S1, "s2": a.S2, "s3": a.S3, "s4": a.S4,
			} {
				if value < 0 {
					return unsupportedFields([]string{"wireguard.amnezia." + name},
						"amnezia-wg-option %s must not be negative", name)
				}
			}
		}
	}
	if m := n.MASQUE; m != nil && m.MTU < 0 {
		return unsupportedFields([]string{"masque.mtu"}, "masque mtu must not be negative")
	}
	if n.Protocol == node.ProtocolSnell {
		// The pinned backend defaults to v1 and rejects UDP for both v1 and v2
		// ("snell version N not support UDP"), which would invalidate the whole
		// runtime config. Parse the flag exactly as the renderer does, because
		// the parser also accepts "1"/"0" forms.
		version := 1
		if v := extraValue(n.ProtocolOptions.Extra, "version"); v != "" {
			number, err := strconv.Atoi(v)
			if err != nil || number < 1 {
				return unsupportedFields([]string{"protocol_options.extra.version"},
					"snell version must be a positive integer")
			}
			version = number
		}
		udp := false
		if raw := extraValue(n.ProtocolOptions.Extra, "udp"); raw != "" {
			parsed, err := parseExtraBool(raw)
			if err != nil {
				return unsupportedFields([]string{"protocol_options.extra.udp"},
					"udp must be exactly true or false")
			}
			udp = parsed
		}
		if udp && version < 3 {
			return unsupportedFields([]string{"protocol_options.extra.udp"},
				"snell version %d does not support UDP; the pinned backend requires version 3", version)
		}
	}
	return nil
}

func renderWireGuard(proxy map[string]any, wg *node.WireGuardOptions) {
	if wg == nil {
		return
	}
	proxy["private-key"] = wg.PrivateKey
	proxy["public-key"] = wg.PublicKey
	if wg.PresharedKey != "" {
		proxy["pre-shared-key"] = wg.PresharedKey
	}
	if wg.LocalIP != "" {
		proxy["ip"] = wg.LocalIP
	}
	if wg.LocalIPv6 != "" {
		proxy["ipv6"] = wg.LocalIPv6
	}
	if len(wg.AllowedIPs) > 0 {
		proxy["allowed-ips"] = append([]string(nil), wg.AllowedIPs...)
	}
	if len(wg.Reserved) > 0 {
		proxy["reserved"] = append([]int(nil), wg.Reserved...)
	}
	if wg.MTU > 0 {
		proxy["mtu"] = wg.MTU
	}
	if wg.PersistentKeepalive > 0 {
		proxy["persistent-keepalive"] = wg.PersistentKeepalive
	}
	if wg.RemoteDNSResolve {
		proxy["remote-dns-resolve"] = true
		if len(wg.DNS) > 0 {
			proxy["dns"] = append([]string(nil), wg.DNS...)
		}
	}
	if a := wg.Amnezia; a != nil {
		proxy["amnezia-wg-option"] = renderAmnezia(a)
	}
}

func renderAmnezia(a *node.AmneziaOptions) map[string]any {
	out := map[string]any{}
	if a.Version > 0 {
		out["version"] = a.Version
	}
	for key, value := range map[string]int{
		"jc": a.JC, "jmin": a.JMin, "jmax": a.JMax,
		"s1": a.S1, "s2": a.S2, "s3": a.S3, "s4": a.S4,
	} {
		if value > 0 {
			out[key] = value
		}
	}
	for key, value := range map[string]string{
		"h1": a.H1, "h2": a.H2, "h3": a.H3, "h4": a.H4,
		"i1": a.I1, "i2": a.I2, "i3": a.I3, "i4": a.I4, "i5": a.I5,
		"j1": a.J1, "j2": a.J2, "j3": a.J3,
	} {
		if strings.TrimSpace(value) != "" {
			out[key] = value
		}
	}
	return out
}

func renderMASQUE(proxy map[string]any, m *node.MASQUEOptions) {
	if m == nil {
		return
	}
	proxy["private-key"] = m.PrivateKey
	proxy["public-key"] = m.PublicKey
	if m.LocalIP != "" {
		proxy["ip"] = m.LocalIP
	}
	if m.LocalIPv6 != "" {
		proxy["ipv6"] = m.LocalIPv6
	}
	if m.MTU > 0 {
		proxy["mtu"] = m.MTU
	}
	if m.Network != "" {
		proxy["network"] = m.Network
	}
	if m.RemoteDNSResolve {
		proxy["remote-dns-resolve"] = true
		if len(m.DNS) > 0 {
			proxy["dns"] = append([]string(nil), m.DNS...)
		}
	}
}

func renderOpenVPN(proxy map[string]any, o *node.OpenVPNOptions) {
	if o == nil {
		return
	}
	if o.Mode != "" {
		proxy["mode"] = strings.ToLower(o.Mode)
	}
	proxy["ca"] = o.CA
	if o.Cert != "" {
		proxy["cert"] = o.Cert
	}
	if o.Key != "" {
		proxy["key"] = o.Key
	}
	if o.TLSAuth != "" {
		proxy["tls-auth"] = o.TLSAuth
	}
	if o.Username != "" {
		proxy["username"] = o.Username
	}
	if o.Password != "" {
		proxy["password"] = o.Password
	}
	if o.RemoteDNSResolve {
		proxy["remote-dns-resolve"] = true
		if len(o.DNS) > 0 {
			proxy["dns"] = append([]string(nil), o.DNS...)
		}
	}
}
