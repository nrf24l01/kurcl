package parser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/nrf24l01/kurcl/internal/node"
	"gopkg.in/yaml.v3"
)

// ParseClash parses an allowlisted Clash/Mihomo proxies list. Other top-level
// sections (rules, providers, groups) are ignored because Kurcl never trusts
// downloaded routing configuration.
func ParseClash(body []byte, opts Options) (Result, error) {
	opts = opts.withDefaults()
	body = bytes.TrimPrefix(bytes.TrimSpace(body), []byte{0xef, 0xbb, 0xbf})
	if len(body) == 0 {
		return Result{}, ErrEmptyPayload
	}
	if len(body) > opts.MaxBytes {
		return Result{}, fmt.Errorf("%w: payload exceeds %d bytes", ErrLimitExceeded, opts.MaxBytes)
	}
	var document struct {
		Proxies []any `yaml:"proxies"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&document); err != nil {
		return Result{}, fmt.Errorf("invalid Clash YAML: %s", safeYAMLError(err))
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Result{}, fmt.Errorf("invalid Clash YAML: multiple documents are not allowed")
	}
	if document.Proxies == nil {
		return Result{}, fmt.Errorf("invalid Clash YAML: proxies list is required")
	}
	if len(document.Proxies) > opts.MaxNodes {
		return Result{}, fmt.Errorf("%w: more than %d proxies", ErrLimitExceeded, opts.MaxNodes)
	}
	result := Result{Format: FormatClash}
	seen := make(map[node.ID]struct{})
	for index, raw := range document.Proxies {
		object, ok := raw.(map[string]any)
		if !ok {
			result.Rejected = append(result.Rejected, EntryError{Index: index + 1, Reason: "proxy entry must be a mapping"})
			continue
		}
		n, err := parseClashProxy(object)
		if err != nil {
			result.Rejected = append(result.Rejected, EntryError{
				Index:  index + 1,
				Scheme: clashType(object),
				Reason: sanitizeReason(err),
			})
			continue
		}
		if _, exists := seen[n.ID]; exists {
			result.Warnings = append(result.Warnings, fmt.Sprintf("entry %d duplicates node %s; ignored", index+1, n.ID))
			continue
		}
		seen[n.ID] = struct{}{}
		result.Nodes = append(result.Nodes, n)
	}
	if len(result.Nodes) == 0 {
		if len(result.Rejected) > 0 {
			return Result{}, fmt.Errorf("no valid proxies: %s", result.Rejected[0].Error())
		}
		return Result{}, ErrEmptyPayload
	}
	return result, nil
}

func parseClashProxy(object map[string]any) (node.Node, error) {
	proxyType, ok, err := clashString(object, "type")
	if err != nil {
		return node.Node{}, err
	}
	if !ok || proxyType == "" {
		return node.Node{}, fmt.Errorf("type is required")
	}
	server, ok, err := clashString(object, "server")
	if err != nil {
		return node.Node{}, err
	}
	if !ok || server == "" {
		return node.Node{}, fmt.Errorf("server is required")
	}
	port, ok, err := clashInt(object, "port")
	if err != nil {
		return node.Node{}, err
	}
	if !ok || port < 1 || port > 65535 {
		return node.Node{}, fmt.Errorf("port must be between 1 and 65535")
	}
	name, _, err := clashString(object, "name")
	if err != nil {
		return node.Node{}, err
	}
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("%s:%d", server, port)
	}

	conn := node.Connection{
		Server:    server,
		Port:      uint16(port),
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
	}
	common := []string{"name", "type", "server", "port", "udp", "tfo", "mptcp", "ip-version", "interface-name", "routing-mark", "dialer-proxy"}

	switch strings.ToLower(proxyType) {
	case "vless":
		conn.Protocol = node.ProtocolVLESS
		conn.ProtocolOptions.Encryption = "none"
		if err := rejectUnknownKeys(object, append(common,
			"uuid", "flow", "network", "tls", "servername", "sni", "client-fingerprint", "fingerprint",
			"skip-cert-verify", "name-cert-verify", "alpn", "reality-opts", "xhttp-opts",
			"ws-opts", "grpc-opts", "http-opts", "h2-opts", "packet-encoding", "encryption")...); err != nil {
			return node.Node{}, err
		}
		uuid, ok, err := clashString(object, "uuid")
		if err != nil || !ok || uuid == "" {
			return node.Node{}, fmt.Errorf("uuid is required")
		}
		conn.Credential.UUID = uuid
		if flow, ok, err := clashString(object, "flow"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.ProtocolOptions.Flow = flow
		}
		if encryption, ok, err := clashString(object, "encryption"); err != nil {
			return node.Node{}, err
		} else if ok && encryption != "none" {
			return node.Node{}, fmt.Errorf("unsupported VLESS encryption %q", encryption)
		}
		if err := applyClashTransport(object, &conn); err != nil {
			return node.Node{}, err
		}
		if err := applyClashRealityOptions(object, &conn); err != nil {
			return node.Node{}, err
		}
		if conn.ProtocolOptions.Flow != "" {
			if conn.ProtocolOptions.Flow != "xtls-rprx-vision" {
				return node.Node{}, fmt.Errorf("unsupported VLESS flow %q", conn.ProtocolOptions.Flow)
			}
			if conn.Security.Mode != node.SecurityTLS && conn.Security.Mode != node.SecurityReality {
				return node.Node{}, fmt.Errorf("xtls-rprx-vision requires TLS or REALITY")
			}
		}
		if hasALPNValue(conn.Security.ALPN, "h3") && conn.Security.Mode == node.SecurityReality {
			return node.Node{}, fmt.Errorf("h3 ALPN is incompatible with REALITY")
		}
		if packetEncoding, ok, err := clashString(object, "packet-encoding"); err != nil {
			return node.Node{}, err
		} else if ok {
			setExtra(&conn, "packetEncoding", packetEncoding)
		}
	case "vmess":
		conn.Protocol = node.ProtocolVMess
		if err := rejectUnknownKeys(object, append(common,
			"uuid", "alterId", "cipher", "network", "tls", "servername", "sni", "skip-cert-verify",
			"alpn", "client-fingerprint", "fingerprint", "ws-opts", "grpc-opts",
			"http-opts", "h2-opts", "packet-encoding", "type")...); err != nil {
			return node.Node{}, err
		}
		uuid, ok, err := clashString(object, "uuid")
		if err != nil || !ok || uuid == "" {
			return node.Node{}, fmt.Errorf("uuid is required")
		}
		conn.Credential.UUID = uuid
		if alterID, ok, err := clashInt(object, "alterId"); err != nil {
			return node.Node{}, err
		} else if ok && alterID != 0 {
			setExtra(&conn, "alterId", strconv.Itoa(alterID))
		}
		if cipher, ok, err := clashString(object, "cipher"); err != nil {
			return node.Node{}, err
		} else if ok && cipher != "" && cipher != "auto" {
			conn.ProtocolOptions.Encryption = cipher
		}
		if err := applyClashTransport(object, &conn); err != nil {
			return node.Node{}, err
		}
		if err := applyClashTLS(object, &conn, false); err != nil {
			return node.Node{}, err
		}
		if packetEncoding, ok, err := clashString(object, "packet-encoding"); err != nil {
			return node.Node{}, err
		} else if ok {
			setExtra(&conn, "packetEncoding", packetEncoding)
		}
	case "trojan":
		conn.Protocol = node.ProtocolTrojan
		if err := rejectUnknownKeys(object, append(common,
			"password", "sni", "network", "skip-cert-verify", "alpn", "client-fingerprint",
			"fingerprint", "reality-opts", "ws-opts", "grpc-opts", "http-opts", "h2-opts")...); err != nil {
			return node.Node{}, err
		}
		password, ok, err := clashString(object, "password")
		if err != nil || !ok || password == "" {
			return node.Node{}, fmt.Errorf("password is required")
		}
		conn.Credential.Password = password
		conn.Security.Mode = node.SecurityTLS
		if err := applyClashTransport(object, &conn); err != nil {
			return node.Node{}, err
		}
		// Trojan supports REALITY in the pinned backend; when reality-opts is
		// present it selects REALITY, otherwise TLS stays the default.
		if _, hasReality, err := clashMap(object, "reality-opts"); err != nil {
			return node.Node{}, err
		} else if hasReality {
			if err := applyClashRealityOptions(object, &conn); err != nil {
				return node.Node{}, err
			}
		} else if err := applyClashTLSSecurityFields(object, &conn); err != nil {
			return node.Node{}, err
		}
	case "ss", "shadowsocks":
		conn.Protocol = node.ProtocolShadowsocks
		if err := rejectUnknownKeys(object, append(common, "cipher", "password", "plugin", "plugin-opts")...); err != nil {
			return node.Node{}, err
		}
		if plugin, ok, err := clashString(object, "plugin"); err != nil {
			return node.Node{}, err
		} else if ok && plugin != "" {
			return node.Node{}, fmt.Errorf("Shadowsocks plugins are not supported; refusing to drop plugin options")
		}
		if _, exists := object["plugin-opts"]; exists {
			return node.Node{}, fmt.Errorf("Shadowsocks plugin-opts is not supported; refusing to drop plugin options")
		}
		cipher, ok, err := clashString(object, "cipher")
		if err != nil || !ok || cipher == "" {
			return node.Node{}, fmt.Errorf("cipher is required")
		}
		password, ok, err := clashString(object, "password")
		if err != nil || !ok || password == "" {
			return node.Node{}, fmt.Errorf("password is required")
		}
		conn.Credential.Method = cipher
		conn.Credential.Password = password
	case "hysteria2", "hy2":
		conn.Protocol = node.ProtocolHysteria2
		if err := rejectUnknownKeys(object, append(common,
			"password", "obfs", "obfs-password", "sni", "skip-cert-verify", "alpn", "up", "down",
			"fingerprint", "ports", "hop-interval", "obfs-min-packet-size", "obfs-max-packet-size",
			"cwnd", "bbr-profile", "udp-mtu", "handshake-timeout",
			"initial-stream-receive-window", "max-stream-receive-window",
			"initial-connection-receive-window", "max-connection-receive-window")...); err != nil {
			return node.Node{}, err
		}
		if _, ok := object["ports"]; ok {
			return node.Node{}, fmt.Errorf("ports (port hopping) is not representable by this node model")
		}
		if _, ok := object["hop-interval"]; ok {
			return node.Node{}, fmt.Errorf("hop-interval is only meaningful with ports; port hopping is not representable by this node model")
		}
		password, ok, err := clashString(object, "password")
		if err != nil || !ok || password == "" {
			return node.Node{}, fmt.Errorf("password is required")
		}
		conn.Credential.Password = password
		conn.Security.Mode = node.SecurityTLS
		if err := applyClashTLSSecurityFields(object, &conn); err != nil {
			return node.Node{}, err
		}
		if err := applyClashHysteriaOptions(object, &conn); err != nil {
			return node.Node{}, err
		}
	case "tuic":
		conn.Protocol = node.ProtocolTUIC
		conn.Transport.Type = node.TransportTCP
		conn.Security.Mode = node.SecurityTLS
		if err := rejectUnknownKeys(object, append(common,
			"uuid", "password", "sni", "alpn", "skip-cert-verify", "disable-sni",
			"reduce-rtt", "request-timeout", "udp-relay-mode", "congestion-controller",
			"max-udp-relay-packet-size", "fast-open", "max-open-streams", "heartbeat-interval",
			"disable-mtu-discovery", "bbr-profile", "fingerprint")...); err != nil {
			return node.Node{}, err
		}
		uuid, ok, err := clashString(object, "uuid")
		if err != nil || !ok || uuid == "" {
			return node.Node{}, fmt.Errorf("uuid is required")
		}
		password, ok, err := clashString(object, "password")
		if err != nil || !ok || password == "" {
			return node.Node{}, fmt.Errorf("password is required")
		}
		conn.Credential.UUID = uuid
		conn.Credential.Password = password
		if err := applyClashTLSSecurityFields(object, &conn); err != nil {
			return node.Node{}, err
		}
		for _, key := range []string{
			"disable-sni", "reduce-rtt", "request-timeout", "udp-relay-mode",
			"congestion-controller", "max-udp-relay-packet-size", "fast-open",
			"max-open-streams", "heartbeat-interval", "disable-mtu-discovery", "bbr-profile",
		} {
			if value, ok, err := clashScalar(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				setExtra(&conn, key, value)
			}
		}
	case "anytls":
		conn.Protocol = node.ProtocolAnyTLS
		conn.Security.Mode = node.SecurityTLS
		if err := rejectUnknownKeys(object, append(common,
			"password", "sni", "alpn", "skip-cert-verify", "client-fingerprint")...); err != nil {
			return node.Node{}, err
		}
		password, ok, err := clashString(object, "password")
		if err != nil || !ok || password == "" {
			return node.Node{}, fmt.Errorf("password is required")
		}
		conn.Credential.Password = password
		if err := applyClashTLSSecurityFields(object, &conn); err != nil {
			return node.Node{}, err
		}
	case "mieru":
		conn.Protocol = node.ProtocolMieru
		if err := rejectUnknownKeys(object, append(common,
			"username", "password", "transport", "port-range", "multiplexing", "traffic-pattern")...); err != nil {
			return node.Node{}, err
		}
		username, ok, err := clashString(object, "username")
		if err != nil || !ok || username == "" {
			return node.Node{}, fmt.Errorf("username is required")
		}
		password, ok, err := clashString(object, "password")
		if err != nil || !ok || password == "" {
			return node.Node{}, fmt.Errorf("password is required")
		}
		transport, ok, err := clashString(object, "transport")
		if err != nil || !ok || transport == "" {
			return node.Node{}, fmt.Errorf("transport is required")
		}
		switch strings.ToLower(transport) {
		case "tcp":
			conn.Transport.Type = node.TransportTCP
		case "udp":
			// The neutral model records Mieru's UDP mode as QUIC; the adapter
			// maps it back to the backend's "UDP" transport value.
			conn.Transport.Type = node.TransportQUIC
		default:
			return node.Node{}, fmt.Errorf("unsupported mieru transport %q", transport)
		}
		conn.Credential.Username = username
		conn.Credential.Password = password
		for _, key := range []string{"port-range", "multiplexing", "traffic-pattern"} {
			if value, ok, err := clashScalar(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				setExtra(&conn, key, value)
			}
		}
	case "sudoku":
		conn.Protocol = node.ProtocolSudoku
		if err := rejectUnknownKeys(object, append(common,
			"key", "aead-method", "padding-min", "padding-max", "table-type", "custom-table",
			"custom-tables", "multiplex", "enable-pure-downlink", "httpmask")...); err != nil {
			return node.Node{}, err
		}
		key, ok, err := clashString(object, "key")
		if err != nil || !ok || key == "" {
			return node.Node{}, fmt.Errorf("key is required")
		}
		conn.Credential.Password = key
		for _, key := range []string{"aead-method", "table-type", "custom-table", "multiplex"} {
			if value, ok, err := clashScalar(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				setExtra(&conn, key, value)
			}
		}
		for _, key := range []string{"padding-min", "padding-max"} {
			if value, ok, err := clashInt(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				if value < 0 {
					return node.Node{}, fmt.Errorf("%s must be a non-negative integer", key)
				}
				setExtra(&conn, key, strconv.Itoa(value))
			}
		}
		if value, ok, err := clashBool(object, "enable-pure-downlink"); err != nil {
			return node.Node{}, err
		} else if ok {
			setExtra(&conn, "enable-pure-downlink", strconv.FormatBool(value))
		}
		if values, ok, err := clashStringListValue(object, "custom-tables"); err != nil {
			return node.Node{}, fmt.Errorf("custom-tables: %w", err)
		} else if ok {
			setExtra(&conn, "custom-tables", strings.Join(values, ","))
		}
		if httpmask, ok, err := clashMap(object, "httpmask"); err != nil {
			return node.Node{}, err
		} else if ok {
			if err := applyClashSudokuHTTPMask(httpmask, &conn); err != nil {
				return node.Node{}, err
			}
		}
	case "snell":
		conn.Protocol = node.ProtocolSnell
		if err := rejectUnknownKeys(object, append(common, "psk", "version", "obfs-opts")...); err != nil {
			return node.Node{}, err
		}
		psk, ok, err := clashString(object, "psk")
		if err != nil || !ok || psk == "" {
			return node.Node{}, fmt.Errorf("psk is required")
		}
		conn.Credential.Password = psk
		if value, ok, err := clashInt(object, "version"); err != nil {
			return node.Node{}, err
		} else if ok {
			setExtra(&conn, "version", strconv.Itoa(value))
		}
		if obfs, ok, err := clashMap(object, "obfs-opts"); err != nil {
			return node.Node{}, err
		} else if ok {
			if err := rejectUnknownKeys(obfs, "mode", "host"); err != nil {
				return node.Node{}, err
			}
			for _, key := range []string{"mode", "host"} {
				if value, ok, err := clashString(obfs, key); err != nil {
					return node.Node{}, fmt.Errorf("obfs-opts.%s: %w", key, err)
				} else if ok {
					setExtra(&conn, "obfs-opts."+key, value)
				}
			}
		}
	case "ssr", "shadowsocksr":
		conn.Protocol = node.ProtocolShadowsocksR
		if err := rejectUnknownKeys(object, append(common,
			"cipher", "password", "obfs", "protocol", "obfs-param", "protocol-param")...); err != nil {
			return node.Node{}, err
		}
		cipher, ok, err := clashString(object, "cipher")
		if err != nil || !ok || cipher == "" {
			return node.Node{}, fmt.Errorf("cipher is required")
		}
		password, ok, err := clashString(object, "password")
		if err != nil || !ok || password == "" {
			return node.Node{}, fmt.Errorf("password is required")
		}
		obfs, ok, err := clashString(object, "obfs")
		if err != nil || !ok || obfs == "" {
			return node.Node{}, fmt.Errorf("obfs is required")
		}
		protocol, ok, err := clashString(object, "protocol")
		if err != nil || !ok || protocol == "" {
			return node.Node{}, fmt.Errorf("protocol is required")
		}
		conn.Credential.Method = cipher
		conn.Credential.Password = password
		conn.ProtocolOptions.Obfuscation = obfs
		setExtra(&conn, "protocol", protocol)
		for _, key := range []string{"obfs-param", "protocol-param"} {
			if value, ok, err := clashScalar(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				setExtra(&conn, key, value)
			}
		}
	case "hysteria":
		conn.Protocol = node.ProtocolHysteria
		conn.Security.Mode = node.SecurityTLS
		if err := rejectUnknownKeys(object, append(common,
			"up", "down", "auth", "auth-str", "obfs", "obfs-protocol", "sni", "peer",
			"alpn", "skip-cert-verify", "client-fingerprint", "protocol", "ports")...); err != nil {
			return node.Node{}, err
		}
		password, hasPassword, err := clashAliasString(object, "auth-str", "auth")
		if err != nil {
			return node.Node{}, err
		}
		if !hasPassword || password == "" {
			return node.Node{}, fmt.Errorf("auth-str or auth is required")
		}
		conn.Credential.Password = password
		for _, key := range []string{"up", "down"} {
			value, ok, err := clashScalar(object, key)
			if err != nil {
				return node.Node{}, err
			}
			if !ok {
				return node.Node{}, fmt.Errorf("%s is required", key)
			}
			mbps, err := parseMbps(key, value)
			if err != nil {
				return node.Node{}, err
			}
			if key == "up" {
				conn.ProtocolOptions.UpMbps = mbps
			} else {
				conn.ProtocolOptions.DownMbps = mbps
			}
		}
		if obfs, ok, err := clashAliasString(object, "obfs", "obfs-protocol"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.ProtocolOptions.Obfuscation = strings.TrimSpace(obfs)
		}
		if sni, ok, err := clashAliasString(object, "sni", "peer"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.ServerName = sni
		}
		if alpn, ok, err := clashStringListValue(object, "alpn"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.ALPN = alpn
		}
		if skip, ok, err := clashBool(object, "skip-cert-verify"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.AllowInsecure = skip
		}
		if err := applyClashClientFingerprint(object, &conn); err != nil {
			return node.Node{}, err
		}
		for _, key := range []string{"protocol", "ports"} {
			if value, ok, err := clashScalar(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				setExtra(&conn, key, value)
			}
		}
	case "shadowquic":
		conn.Protocol = node.ProtocolShadowQUIC
		conn.Security.Mode = node.SecurityTLS
		if err := rejectUnknownKeys(object, append(common,
			"username", "password", "sni", "alpn", "skip-cert-verify", "client-fingerprint",
			"quic-versions", "udp-over-stream", "zero-rtt", "keep-alive-interval",
			"congestion-controller", "cwnd", "bbr-profile", "max-datagram-frame-size",
			"max-open-streams", "recv-window-conn", "recv-window", "disable-mtu-discovery")...); err != nil {
			return node.Node{}, err
		}
		username, ok, err := clashString(object, "username")
		if err != nil || !ok || username == "" {
			return node.Node{}, fmt.Errorf("username is required")
		}
		password, ok, err := clashString(object, "password")
		if err != nil || !ok || password == "" {
			return node.Node{}, fmt.Errorf("password is required")
		}
		conn.Credential.Username = username
		conn.Credential.Password = password
		if sni, ok, err := clashString(object, "sni"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.ServerName = sni
		}
		if alpn, ok, err := clashStringListValue(object, "alpn"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.ALPN = alpn
		}
		if skip, ok, err := clashBool(object, "skip-cert-verify"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.AllowInsecure = skip
		}
		if err := applyClashClientFingerprint(object, &conn); err != nil {
			return node.Node{}, err
		}
		if values, ok, err := clashStringListValue(object, "quic-versions"); err != nil {
			return node.Node{}, fmt.Errorf("quic-versions: %w", err)
		} else if ok {
			setExtra(&conn, "quic-versions", strings.Join(values, ","))
		}
		for _, key := range []string{"udp-over-stream", "zero-rtt", "disable-mtu-discovery"} {
			if value, ok, err := clashBool(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				setExtra(&conn, key, strconv.FormatBool(value))
			}
		}
		for _, key := range []string{
			"keep-alive-interval", "cwnd", "max-datagram-frame-size", "max-open-streams",
			"recv-window-conn", "recv-window",
		} {
			if value, ok, err := clashInt(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				if value < 0 {
					return node.Node{}, fmt.Errorf("%s must be a non-negative integer", key)
				}
				setExtra(&conn, key, strconv.Itoa(value))
			}
		}
		for _, key := range []string{"congestion-controller", "bbr-profile"} {
			if value, ok, err := clashString(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				setExtra(&conn, key, value)
			}
		}
	case "wireguard":
		conn.Protocol = node.ProtocolWireGuard
		conn.Security.Mode = node.SecurityNone
		conn.Transport.Type = node.TransportTCP
		if err := rejectUnknownKeys(object, append(common,
			"private-key", "public-key", "preshared-key", "pre-shared-key", "ip", "ipv6",
			"allowed-ips", "reserved", "mtu", "persistent-keepalive", "remote-dns-resolve",
			"dns", "amnezia-wg-option")...); err != nil {
			return node.Node{}, err
		}
		privateKey, ok, err := clashString(object, "private-key")
		if err != nil || !ok || privateKey == "" {
			return node.Node{}, fmt.Errorf("private-key is required")
		}
		publicKey, ok, err := clashString(object, "public-key")
		if err != nil || !ok || publicKey == "" {
			return node.Node{}, fmt.Errorf("public-key is required")
		}
		localIP, ok, err := clashString(object, "ip")
		if err != nil || !ok || localIP == "" {
			return node.Node{}, fmt.Errorf("ip is required")
		}
		wg := &node.WireGuardOptions{PrivateKey: privateKey, PublicKey: publicKey, LocalIP: localIP}
		if preshared, ok, err := clashAliasString(object, "preshared-key", "pre-shared-key"); err != nil {
			return node.Node{}, err
		} else if ok {
			wg.PresharedKey = preshared
		}
		if ipv6, ok, err := clashString(object, "ipv6"); err != nil {
			return node.Node{}, err
		} else if ok {
			wg.LocalIPv6 = ipv6
		}
		if values, ok, err := clashStringListValue(object, "allowed-ips"); err != nil {
			return node.Node{}, fmt.Errorf("allowed-ips: %w", err)
		} else if ok {
			wg.AllowedIPs = values
		}
		if values, ok, err := clashIntListValue(object, "reserved"); err != nil {
			return node.Node{}, fmt.Errorf("reserved: %w", err)
		} else if ok {
			for _, value := range values {
				if value < 0 || value > 255 {
					return node.Node{}, fmt.Errorf("reserved values must be between 0 and 255")
				}
			}
			wg.Reserved = values
		}
		if value, ok, err := clashInt(object, "mtu"); err != nil {
			return node.Node{}, err
		} else if ok {
			wg.MTU = value
		}
		if value, ok, err := clashInt(object, "persistent-keepalive"); err != nil {
			return node.Node{}, err
		} else if ok {
			wg.PersistentKeepalive = value
		}
		if value, ok, err := clashBool(object, "remote-dns-resolve"); err != nil {
			return node.Node{}, err
		} else if ok {
			wg.RemoteDNSResolve = value
		}
		if values, ok, err := clashStringListValue(object, "dns"); err != nil {
			return node.Node{}, fmt.Errorf("dns: %w", err)
		} else if ok {
			wg.DNS = values
		}
		if amnezia, ok, err := clashMap(object, "amnezia-wg-option"); err != nil {
			return node.Node{}, err
		} else if ok {
			options, err := parseClashAmnezia(amnezia)
			if err != nil {
				return node.Node{}, err
			}
			wg.Amnezia = options
		}
		conn.WireGuard = wg
	case "masque":
		conn.Protocol = node.ProtocolMASQUE
		conn.Security.Mode = node.SecurityTLS
		if err := rejectUnknownKeys(object, append(common,
			"private-key", "public-key", "ip", "ipv6", "mtu", "network", "remote-dns-resolve",
			"dns", "congestion-controller", "bbr-profile", "handshake-timeout",
			"sni", "alpn", "skip-cert-verify", "client-fingerprint")...); err != nil {
			return node.Node{}, err
		}
		privateKey, ok, err := clashString(object, "private-key")
		if err != nil || !ok || privateKey == "" {
			return node.Node{}, fmt.Errorf("private-key is required")
		}
		publicKey, ok, err := clashString(object, "public-key")
		if err != nil || !ok || publicKey == "" {
			return node.Node{}, fmt.Errorf("public-key is required")
		}
		masque := &node.MASQUEOptions{PrivateKey: privateKey, PublicKey: publicKey}
		for _, field := range []struct {
			key string
			set func(string)
		}{
			{"ip", func(v string) { masque.LocalIP = v }},
			{"ipv6", func(v string) { masque.LocalIPv6 = v }},
			{"network", func(v string) { masque.Network = v }},
		} {
			if value, ok, err := clashString(object, field.key); err != nil {
				return node.Node{}, err
			} else if ok {
				field.set(value)
			}
		}
		if value, ok, err := clashInt(object, "mtu"); err != nil {
			return node.Node{}, err
		} else if ok {
			masque.MTU = value
		}
		if value, ok, err := clashBool(object, "remote-dns-resolve"); err != nil {
			return node.Node{}, err
		} else if ok {
			masque.RemoteDNSResolve = value
		}
		if values, ok, err := clashStringListValue(object, "dns"); err != nil {
			return node.Node{}, fmt.Errorf("dns: %w", err)
		} else if ok {
			masque.DNS = values
		}
		conn.MASQUE = masque
		if sni, ok, err := clashString(object, "sni"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.ServerName = sni
		}
		if alpn, ok, err := clashStringListValue(object, "alpn"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.ALPN = alpn
		}
		if skip, ok, err := clashBool(object, "skip-cert-verify"); err != nil {
			return node.Node{}, err
		} else if ok {
			conn.Security.AllowInsecure = skip
		}
		if err := applyClashClientFingerprint(object, &conn); err != nil {
			return node.Node{}, err
		}
		for _, key := range []string{"congestion-controller", "bbr-profile"} {
			if value, ok, err := clashString(object, key); err != nil {
				return node.Node{}, err
			} else if ok {
				setExtra(&conn, key, value)
			}
		}
		if value, ok, err := clashInt(object, "handshake-timeout"); err != nil {
			return node.Node{}, err
		} else if ok {
			if value < 0 {
				return node.Node{}, fmt.Errorf("handshake-timeout must be a non-negative integer")
			}
			setExtra(&conn, "handshake-timeout", strconv.Itoa(value))
		}
	case "openvpn":
		conn.Protocol = node.ProtocolOpenVPN
		conn.Security.Mode = node.SecurityNone
		conn.Transport.Type = node.TransportTCP
		if err := rejectUnknownKeys(object, append(common,
			"mode", "proto", "ca", "cert", "key", "tls-auth", "username", "password",
			"remote-dns-resolve", "dns", "cipher")...); err != nil {
			return node.Node{}, err
		}
		ca, ok, err := clashString(object, "ca")
		if err != nil || !ok || ca == "" {
			return node.Node{}, fmt.Errorf("ca is required")
		}
		openvpn := &node.OpenVPNOptions{CA: ca}
		if mode, ok, err := clashAliasString(object, "mode", "proto"); err != nil {
			return node.Node{}, err
		} else if ok {
			mode = strings.ToLower(strings.TrimSpace(mode))
			switch mode {
			case "", "tcp", "udp":
				openvpn.Mode = mode
			default:
				return node.Node{}, fmt.Errorf("unsupported OpenVPN mode %q", mode)
			}
		}
		for _, field := range []struct {
			key string
			set func(string)
		}{
			{"cert", func(v string) { openvpn.Cert = v }},
			{"key", func(v string) { openvpn.Key = v }},
			{"tls-auth", func(v string) { openvpn.TLSAuth = v }},
			{"username", func(v string) { openvpn.Username = v }},
			{"password", func(v string) { openvpn.Password = v }},
		} {
			if value, ok, err := clashString(object, field.key); err != nil {
				return node.Node{}, err
			} else if ok {
				field.set(value)
			}
		}
		if value, ok, err := clashBool(object, "remote-dns-resolve"); err != nil {
			return node.Node{}, err
		} else if ok {
			openvpn.RemoteDNSResolve = value
		}
		if values, ok, err := clashStringListValue(object, "dns"); err != nil {
			return node.Node{}, fmt.Errorf("dns: %w", err)
		} else if ok {
			openvpn.DNS = values
		}
		conn.OpenVPN = openvpn
		if value, ok, err := clashString(object, "cipher"); err != nil {
			return node.Node{}, err
		} else if ok {
			setExtra(&conn, "cipher", value)
		}
	default:
		return node.Node{}, fmt.Errorf("unsupported proxy type %q", proxyType)
	}

	if err := applyClashCommonExtras(object, &conn); err != nil {
		return node.Node{}, err
	}
	return node.New(name, conn)
}

func applyClashTransport(object map[string]any, conn *node.Connection) error {
	network, ok, err := clashString(object, "network")
	if err != nil {
		return err
	}
	if !ok || network == "" {
		network = "tcp"
	}
	network = strings.ToLower(network)
	used := ""
	switch network {
	case "tcp":
		conn.Transport.Type = node.TransportTCP
	case "ws":
		conn.Transport.Type = node.TransportWebSocket
		used = "ws-opts"
		options, ok, err := clashMap(object, "ws-opts")
		if err != nil {
			return err
		}
		if ok {
			if err := rejectUnknownKeys(options, "path", "headers", "max-early-data", "early-data-header-name"); err != nil {
				return err
			}
			if path, ok, err := clashString(options, "path"); err != nil {
				return err
			} else if ok {
				conn.Transport.Path = path
			}
			headers, err := clashHeaders(options)
			if err != nil {
				return err
			}
			for _, header := range headers {
				if strings.EqualFold(header.Name, "Host") {
					conn.Transport.Host = header.Value
					continue
				}
				conn.Transport.Headers = append(conn.Transport.Headers, header)
			}
			if value, ok, err := clashScalar(options, "max-early-data"); err != nil {
				return err
			} else if ok {
				setExtra(conn, "ws.max-early-data", value)
			}
			if value, ok, err := clashScalar(options, "early-data-header-name"); err != nil {
				return err
			} else if ok {
				setExtra(conn, "ws.early-data-header-name", value)
			}
		}
	case "grpc":
		conn.Transport.Type = node.TransportGRPC
		used = "grpc-opts"
		options, ok, err := clashMap(object, "grpc-opts")
		if err != nil {
			return err
		}
		if ok {
			if err := rejectUnknownKeys(options, "grpc-service-name"); err != nil {
				return err
			}
			if service, ok, err := clashString(options, "grpc-service-name"); err != nil {
				return err
			} else if ok {
				conn.Transport.ServiceName = service
			}
		}
	case "http":
		conn.Transport.Type = node.TransportHTTP
		used = "http-opts"
		options, ok, err := clashMap(object, "http-opts")
		if err != nil {
			return err
		}
		if ok {
			if err := applyClashHTTPOptions(options, conn); err != nil {
				return err
			}
		}
	case "h2":
		conn.Transport.Type = node.TransportH2
		used = "h2-opts"
		options, ok, err := clashMap(object, "h2-opts")
		if err != nil {
			return err
		}
		if ok {
			if err := applyClashHTTPOptions(options, conn); err != nil {
				return err
			}
		}
	case "xhttp":
		conn.Transport.Type = node.TransportXHTTP
		used = "xhttp-opts"
		options, ok, err := clashMap(object, "xhttp-opts")
		if err != nil {
			return err
		}
		if ok {
			if err := applyClashXHTTPOptions(options, conn); err != nil {
				return err
			}
		}
	case "quic":
		conn.Transport.Type = node.TransportQUIC
	case "kcp":
		conn.Transport.Type = node.TransportKCP
	default:
		return fmt.Errorf("unsupported network %q", network)
	}
	for _, optionKey := range []string{"ws-opts", "grpc-opts", "http-opts", "h2-opts", "xhttp-opts"} {
		if optionKey == used {
			continue
		}
		if _, exists := object[optionKey]; exists {
			return fmt.Errorf("%s is not valid for network %q", optionKey, network)
		}
	}
	return validateClashTransportText(conn)
}

func validateClashTransportText(conn *node.Connection) error {
	for field, value := range map[string]string{
		"path":        conn.Transport.Path,
		"host":        conn.Transport.Host,
		"serviceName": conn.Transport.ServiceName,
	} {
		if containsControl(value) {
			return fmt.Errorf("%s must not contain control characters", field)
		}
		if len(value) > 8192 {
			return fmt.Errorf("%s is too long", field)
		}
	}
	return nil
}

func applyClashHTTPOptions(options map[string]any, conn *node.Connection) error {
	if err := rejectUnknownKeys(options, "path", "host", "headers"); err != nil {
		return err
	}
	if paths, ok, err := clashStringListValue(options, "path"); err != nil {
		return fmt.Errorf("path: %w", err)
	} else if ok {
		if len(paths) != 1 {
			return fmt.Errorf("multiple HTTP paths are not representable")
		}
		conn.Transport.Path = paths[0]
	}
	if hosts, ok, err := clashStringListValue(options, "host"); err != nil {
		return fmt.Errorf("host: %w", err)
	} else if ok {
		if len(hosts) != 1 {
			return fmt.Errorf("multiple HTTP hosts are not representable")
		}
		conn.Transport.Host = hosts[0]
	}
	headers, err := clashHeaders(options)
	if err != nil {
		return err
	}
	conn.Transport.Headers = append(conn.Transport.Headers, headers...)
	return nil
}

func applyClashXHTTPOptions(options map[string]any, conn *node.Connection) error {
	for key := range options {
		if !allowedClashXHTTPOption(key) {
			return fmt.Errorf("unsupported xhttp-opts key %q", key)
		}
	}
	if path, ok, err := clashString(options, "path"); err != nil {
		return err
	} else if ok {
		conn.Transport.Path = path
	}
	if host, ok, err := clashString(options, "host"); err != nil {
		return err
	} else if ok {
		conn.Transport.Host = host
	}
	if mode, ok, err := clashString(options, "mode"); err != nil {
		return err
	} else if ok {
		mode = strings.ToLower(mode)
		switch mode {
		case "auto", "packet-up", "stream-up", "stream-one":
			conn.Transport.Mode = mode
		default:
			return fmt.Errorf("unsupported XHTTP mode %q", mode)
		}
	}
	headers, err := clashHeaders(options)
	if err != nil {
		return err
	}
	for _, header := range headers {
		if strings.EqualFold(header.Name, "Host") {
			if conn.Transport.Host != "" && conn.Transport.Host != header.Value {
				return fmt.Errorf("conflicting XHTTP host header")
			}
			conn.Transport.Host = header.Value
			continue
		}
		conn.Transport.Headers = append(conn.Transport.Headers, header)
	}
	for key, value := range options {
		switch key {
		case "path", "host", "mode", "headers":
			continue
		}
		encoded, err := clashValueString(value)
		if err != nil {
			return fmt.Errorf("xhttp-opts.%s: %w", key, err)
		}
		setExtra(conn, "xhttp."+key, encoded)
	}
	return nil
}

func allowedClashXHTTPOption(key string) bool {
	switch key {
	case "path", "host", "mode", "headers", "no-grpc-header", "x-padding-bytes",
		"x-padding-obfs-mode", "x-padding-key", "x-padding-header", "x-padding-placement",
		"x-padding-method", "uplink-http-method", "session-placement", "session-key",
		"session-table", "session-length", "seq-placement", "seq-key",
		"uplink-data-placement", "uplink-data-key", "uplink-chunk-size",
		"sc-max-each-post-bytes", "sc-min-posts-interval-ms", "reuse-settings",
		"download-settings":
		return true
	default:
		return false
	}
}

func applyClashRealityOptions(object map[string]any, conn *node.Connection) error {
	realityRaw, hasReality, err := clashMap(object, "reality-opts")
	if err != nil {
		return err
	}
	if hasReality {
		if err := rejectUnknownKeys(realityRaw, "public-key", "short-id", "spx"); err != nil {
			return err
		}
		publicKey, _, err := clashString(realityRaw, "public-key")
		if err != nil || publicKey == "" {
			return fmt.Errorf("reality-opts.public-key is required")
		}
		shortID, _, err := clashString(realityRaw, "short-id")
		if err != nil {
			return err
		}
		conn.Security.Mode = node.SecurityReality
		conn.Security.Reality = &node.RealityOptions{PublicKey: publicKey, ShortID: shortID}
		if spx, ok, err := clashString(realityRaw, "spx"); err != nil {
			return err
		} else if ok && strings.TrimSpace(spx) != "" {
			setExtra(conn, "spx", strings.TrimSpace(spx))
		}
	} else {
		tlsEnabled, ok, err := clashBool(object, "tls")
		if err != nil {
			return err
		}
		if ok && tlsEnabled {
			conn.Security.Mode = node.SecurityTLS
		} else {
			conn.Security.Mode = node.SecurityNone
		}
	}
	if err := applyClashTLSSecurityFields(object, conn); err != nil {
		return err
	}
	if conn.Security.Mode == node.SecurityReality && conn.Security.ServerName == "" {
		return fmt.Errorf("REALITY requires servername")
	}
	return nil
}

func applyClashTLS(object map[string]any, conn *node.Connection, defaultTLS bool) error {
	tlsEnabled, ok, err := clashBool(object, "tls")
	if err != nil {
		return err
	}
	if !ok {
		tlsEnabled = defaultTLS
	}
	if tlsEnabled {
		conn.Security.Mode = node.SecurityTLS
	} else {
		conn.Security.Mode = node.SecurityNone
	}
	return applyClashTLSSecurityFields(object, conn)
}

func applyClashTLSSecurityFields(object map[string]any, conn *node.Connection) error {
	servername, hasServerName, err := clashString(object, "servername")
	if err != nil {
		return err
	}
	sni, hasSNI, err := clashString(object, "sni")
	if err != nil {
		return err
	}
	if hasServerName && hasSNI && servername != sni {
		return fmt.Errorf("servername and sni conflict; refusing to silently prefer one")
	}
	if !hasServerName && hasSNI {
		servername = sni
		hasServerName = true
	}
	if hasServerName {
		if conn.Security.Mode == node.SecurityNone {
			return fmt.Errorf("servername/sni requires TLS or REALITY")
		}
		conn.Security.ServerName = servername
	}
	alpnRaw, hasALPN, err := clashStringListValue(object, "alpn")
	if err != nil {
		return err
	}
	if hasALPN {
		if conn.Security.Mode == node.SecurityNone {
			return fmt.Errorf("alpn requires TLS or REALITY")
		}
		conn.Security.ALPN = alpnRaw
	}
	clientFingerprint, hasClientFingerprint, err := clashString(object, "client-fingerprint")
	if err != nil {
		return err
	}
	if hasClientFingerprint {
		if conn.Security.Mode == node.SecurityNone {
			return fmt.Errorf("client-fingerprint requires TLS or REALITY")
		}
		value := strings.ToLower(strings.TrimSpace(clientFingerprint))
		if value == "" {
			return fmt.Errorf("client-fingerprint must not be empty")
		}
		conn.Security.Fingerprint = value
	}
	certificatePin, hasCertificatePin, err := clashString(object, "fingerprint")
	if err != nil {
		return err
	}
	if hasCertificatePin {
		if conn.Security.Mode == node.SecurityNone {
			return fmt.Errorf("fingerprint requires TLS or REALITY")
		}
		if strings.TrimSpace(certificatePin) == "" {
			return fmt.Errorf("fingerprint is present but empty; a certificate pin must be a SHA-256 fingerprint")
		}
		pin, err := parseCertificateSHA256("fingerprint", certificatePin)
		if err != nil {
			return fmt.Errorf("fingerprint is a SHA-256 certificate pin; for a browser TLS fingerprint use client-fingerprint: %w", err)
		}
		conn.Security.CertificateSHA256 = pin
	}
	skip, hasSkip, err := clashBool(object, "skip-cert-verify")
	if err != nil {
		return err
	}
	if hasSkip {
		if conn.Security.Mode == node.SecurityNone {
			return fmt.Errorf("skip-cert-verify requires TLS or REALITY")
		}
		conn.Security.AllowInsecure = skip
	}
	if value, ok, err := clashScalar(object, "name-cert-verify"); err != nil {
		return err
	} else if ok {
		if conn.Security.Mode == node.SecurityNone {
			return fmt.Errorf("name-cert-verify requires TLS or REALITY")
		}
		setExtra(conn, "name-cert-verify", value)
	}
	if _, exists := object["certificate"]; exists {
		return fmt.Errorf("inline client certificates are not supported")
	}
	if _, exists := object["private-key"]; exists {
		return fmt.Errorf("inline private keys are not supported")
	}
	if _, exists := object["ech-opts"]; exists {
		return fmt.Errorf("ECH options are not supported")
	}
	return nil
}

// applyClashClientFingerprint reads the browser TLS identity for the extended
// TLS protocols. It is separate from applyClashTLSSecurityFields because those
// types use `sni` rather than `servername` and have their own allowlists.
func applyClashClientFingerprint(object map[string]any, conn *node.Connection) error {
	value, ok, err := clashString(object, "client-fingerprint")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if trimmed == "" {
		return fmt.Errorf("client-fingerprint must not be empty")
	}
	conn.Security.Fingerprint = trimmed
	return nil
}

func applyClashHysteriaOptions(object map[string]any, conn *node.Connection) error {
	obfs, ok, err := clashString(object, "obfs")
	if err != nil {
		return err
	}
	obfsPassword, hasPassword, err := clashString(object, "obfs-password")
	if err != nil {
		return err
	}
	if ok && obfs != "" {
		switch strings.ToLower(obfs) {
		case "salamander", "gecko":
		default:
			return fmt.Errorf("unsupported Hysteria2 obfuscation %q", obfs)
		}
		if !hasPassword || obfsPassword == "" {
			return fmt.Errorf("obfs requires obfs-password")
		}
		conn.ProtocolOptions.Obfuscation = strings.ToLower(obfs)
		setExtra(conn, "obfs-password", obfsPassword)
	} else if hasPassword && obfsPassword != "" {
		return fmt.Errorf("obfs-password requires obfs")
	}
	for _, key := range []string{"up", "down"} {
		if value, ok, err := clashScalar(object, key); err != nil {
			return err
		} else if ok {
			mbps, err := parseMbps(key, value)
			if err != nil {
				return err
			}
			if key == "up" {
				conn.ProtocolOptions.UpMbps = mbps
			} else {
				conn.ProtocolOptions.DownMbps = mbps
			}
		}
	}
	for _, key := range []string{
		"obfs-min-packet-size", "obfs-max-packet-size", "cwnd", "udp-mtu",
		"handshake-timeout", "initial-stream-receive-window", "max-stream-receive-window",
		"initial-connection-receive-window", "max-connection-receive-window",
	} {
		if value, ok, err := clashScalar(object, key); err != nil {
			return err
		} else if ok {
			if err := validateNonNegativeInt(key, value); err != nil {
				return err
			}
			setExtra(conn, key, value)
		}
	}
	if value, ok, err := clashScalar(object, "bbr-profile"); err != nil {
		return err
	} else if ok {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("bbr-profile must not be empty")
		}
		setExtra(conn, "bbr-profile", value)
	}
	return nil
}

func applyClashCommonExtras(object map[string]any, conn *node.Connection) error {
	for _, key := range []string{"udp", "tfo", "mptcp"} {
		if value, ok, err := clashScalar(object, key); err != nil {
			return err
		} else if ok {
			if _, err := parseBool(key, value); err != nil {
				return err
			}
			setExtra(conn, key, value)
		}
	}
	if value, ok, err := clashScalar(object, "ip-version"); err != nil {
		return err
	} else if ok {
		switch value {
		case "dual", "ipv4", "ipv6", "ipv4-prefer", "ipv6-prefer":
		default:
			return fmt.Errorf("unsupported ip-version %q", value)
		}
		setExtra(conn, "ip-version", value)
	}
	if value, ok, err := clashScalar(object, "routing-mark"); err != nil {
		return err
	} else if ok {
		if err := validateNonNegativeInt("routing-mark", value); err != nil {
			return err
		}
		setExtra(conn, "routing-mark", value)
	}
	for _, key := range []string{"interface-name", "dialer-proxy"} {
		if value, ok, err := clashScalar(object, key); err != nil {
			return err
		} else if ok {
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("%s must not be empty", key)
			}
			setExtra(conn, key, value)
		}
	}
	return nil
}

func clashType(object map[string]any) string {
	value, _ := object["type"].(string)
	return strings.ToLower(strings.TrimSpace(value))
}

func rejectUnknownKeys(object map[string]any, allowed ...string) error {
	set := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		set[key] = struct{}{}
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, ok := set[key]; !ok {
			return fmt.Errorf("unsupported proxy key %q", key)
		}
	}
	return nil
}

func clashString(object map[string]any, key string) (string, bool, error) {
	raw, ok := object[key]
	if !ok {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", true, fmt.Errorf("%s must be a string", key)
	}
	return value, true, nil
}

func clashInt(object map[string]any, key string) (int, bool, error) {
	raw, ok := object[key]
	if !ok {
		return 0, false, nil
	}
	value, err := clashIntFromValue(key, raw)
	return value, true, err
}

func clashIntFromValue(field string, raw any) (int, error) {
	switch typed := raw.(type) {
	case int:
		return typed, nil
	case int64:
		return int(typed), nil
	case uint64:
		return int(typed), nil
	case float64:
		if typed != float64(int(typed)) {
			return 0, fmt.Errorf("%s must be an integer", field)
		}
		return int(typed), nil
	case string:
		parsed, err := strconv.Atoi(typed)
		if err != nil {
			return 0, fmt.Errorf("%s must be an integer", field)
		}
		return parsed, nil
	default:
		return 0, fmt.Errorf("%s must be an integer", field)
	}
}

func clashIntListValue(object map[string]any, key string) ([]int, bool, error) {
	raw, ok := object[key]
	if !ok {
		return nil, false, nil
	}
	switch typed := raw.(type) {
	case []any:
		values := make([]int, 0, len(typed))
		for _, item := range typed {
			value, err := clashIntFromValue(key, item)
			if err != nil {
				return nil, true, err
			}
			values = append(values, value)
		}
		return values, true, nil
	case []int:
		return append([]int(nil), typed...), true, nil
	case string:
		fields := strings.FieldsFunc(typed, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		})
		values := make([]int, 0, len(fields))
		for _, field := range fields {
			value, err := strconv.Atoi(field)
			if err != nil {
				return nil, true, fmt.Errorf("%s must be a list of integers", key)
			}
			values = append(values, value)
		}
		return values, true, nil
	default:
		return nil, true, fmt.Errorf("%s must be a list of integers", key)
	}
}

func clashAliasString(object map[string]any, keys ...string) (string, bool, error) {
	value := ""
	found := false
	for _, key := range keys {
		current, ok, err := clashString(object, key)
		if err != nil {
			return "", false, err
		}
		if !ok {
			continue
		}
		if found && current != value {
			return "", false, fmt.Errorf("conflicting keys %q", strings.Join(keys, "/"))
		}
		value = current
		found = true
	}
	return value, found, nil
}

func clashBool(object map[string]any, key string) (bool, bool, error) {
	raw, ok := object[key]
	if !ok {
		return false, false, nil
	}
	switch typed := raw.(type) {
	case bool:
		return typed, true, nil
	case string:
		value, err := parseBool(key, typed)
		return value, true, err
	default:
		return false, true, fmt.Errorf("%s must be a boolean", key)
	}
}

func clashMap(object map[string]any, key string) (map[string]any, bool, error) {
	raw, ok := object[key]
	if !ok {
		return nil, false, nil
	}
	value, ok := raw.(map[string]any)
	if !ok {
		return nil, true, fmt.Errorf("%s must be a mapping", key)
	}
	return value, true, nil
}

func clashScalar(object map[string]any, key string) (string, bool, error) {
	raw, ok := object[key]
	if !ok {
		return "", false, nil
	}
	value, err := clashValueString(raw)
	return value, true, err
}

func clashValueString(raw any) (string, error) {
	switch typed := raw.(type) {
	case string:
		return typed, nil
	case bool:
		return strconv.FormatBool(typed), nil
	case int:
		return strconv.Itoa(typed), nil
	case int64:
		return strconv.FormatInt(typed, 10), nil
	case uint64:
		return strconv.FormatUint(typed, 10), nil
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), nil
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return "", fmt.Errorf("value is not representable")
		}
		return string(encoded), nil
	}
}

func clashStringListValue(object map[string]any, key string) ([]string, bool, error) {
	raw, ok := object[key]
	if !ok {
		return nil, false, nil
	}
	values, err := clashStringList(raw)
	return values, true, err
}

func clashStringList(raw any) ([]string, error) {
	switch typed := raw.(type) {
	case string:
		parts := strings.Split(typed, ",")
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				return nil, fmt.Errorf("list contains an empty value")
			}
			out = append(out, part)
		}
		return out, nil
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			value, ok := item.(string)
			if !ok || strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("list values must be non-empty strings")
			}
			out = append(out, value)
		}
		return out, nil
	case []string:
		return typed, nil
	default:
		return nil, fmt.Errorf("value must be a string list")
	}
}

func clashHeaders(options map[string]any) ([]node.Header, error) {
	raw, ok := options["headers"]
	if !ok {
		return nil, nil
	}
	headers, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("headers must be a mapping")
	}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]node.Header, 0, len(keys))
	for _, key := range keys {
		if err := validateHeaderName(key); err != nil {
			return nil, err
		}
		value, ok := headers[key].(string)
		if !ok {
			return nil, fmt.Errorf("header %q value must be a string", key)
		}
		if err := validateHeaderValue(value); err != nil {
			return nil, fmt.Errorf("header %q: %w", key, err)
		}
		out = append(out, node.Header{Name: key, Value: value})
	}
	return out, nil
}

func applyClashSudokuHTTPMask(options map[string]any, conn *node.Connection) error {
	if err := rejectUnknownKeys(options, "disable", "mode", "tls", "host", "path-root", "multiplex"); err != nil {
		return fmt.Errorf("httpmask: %w", err)
	}
	for _, key := range []string{"disable", "tls"} {
		if value, ok, err := clashBool(options, key); err != nil {
			return fmt.Errorf("httpmask.%s: %w", key, err)
		} else if ok {
			setExtra(conn, "httpmask."+key, strconv.FormatBool(value))
		}
	}
	for _, key := range []string{"mode", "host", "path-root", "multiplex"} {
		if value, ok, err := clashString(options, key); err != nil {
			return fmt.Errorf("httpmask.%s: %w", key, err)
		} else if ok {
			setExtra(conn, "httpmask."+key, value)
		}
	}
	return nil
}

func parseClashAmnezia(options map[string]any) (*node.AmneziaOptions, error) {
	if err := rejectUnknownKeys(options,
		"version", "jc", "jmin", "jmax", "s1", "s2", "s3", "s4",
		"h1", "h2", "h3", "h4", "i1", "i2", "i3", "i4", "i5", "j1", "j2", "j3"); err != nil {
		return nil, fmt.Errorf("amnezia-wg-option: %w", err)
	}
	amnezia := &node.AmneziaOptions{}
	intFields := []struct {
		key string
		dst *int
	}{
		{"version", &amnezia.Version}, {"jc", &amnezia.JC}, {"jmin", &amnezia.JMin},
		{"jmax", &amnezia.JMax}, {"s1", &amnezia.S1}, {"s2", &amnezia.S2},
		{"s3", &amnezia.S3}, {"s4", &amnezia.S4},
	}
	for _, field := range intFields {
		if value, ok, err := clashInt(options, field.key); err != nil {
			return nil, fmt.Errorf("amnezia-wg-option.%s: %w", field.key, err)
		} else if ok {
			*field.dst = value
		}
	}
	stringFields := []struct {
		key string
		dst *string
	}{
		{"h1", &amnezia.H1}, {"h2", &amnezia.H2}, {"h3", &amnezia.H3}, {"h4", &amnezia.H4},
		{"i1", &amnezia.I1}, {"i2", &amnezia.I2}, {"i3", &amnezia.I3}, {"i4", &amnezia.I4},
		{"i5", &amnezia.I5}, {"j1", &amnezia.J1}, {"j2", &amnezia.J2}, {"j3", &amnezia.J3},
	}
	for _, field := range stringFields {
		if value, ok, err := clashScalar(options, field.key); err != nil {
			return nil, fmt.Errorf("amnezia-wg-option.%s: %w", field.key, err)
		} else if ok {
			*field.dst = value
		}
	}
	return amnezia, nil
}
