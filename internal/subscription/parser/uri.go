package parser

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/nrf24l01/kurcl/internal/node"
)

var xhttpDirectKeys = []string{
	"x_padding_bytes", "xPaddingBytes", "scMaxEachPostBytes", "scMinPostsIntervalMs",
	"noGRPCHeader", "downloadSettings", "reuseSettings",
}

func parseVLESS(parsed *url.URL) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	allowed := append([]string{
		"encryption", "flow", "security", "sni", "serverName", "fp", "alpn",
		"allowInsecure", "insecure", "pbk", "sid", "spx", "type", "network",
		"path", "host", "serviceName", "mode", "headerType", "extra", "udp",
		"packetEncoding", "quicSecurity", "key", "seed", "pcs",
	}, xhttpDirectKeys...)
	if err := rejectUnknown(query, allowed...); err != nil {
		return node.Connection{}, err
	}
	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	if parsed.User == nil {
		return node.Connection{}, fmt.Errorf("uuid is required")
	}
	uuid := strings.TrimSpace(parsed.User.Username())
	if uuid == "" {
		return node.Connection{}, fmt.Errorf("uuid is required")
	}
	if _, hasPassword := parsed.User.Password(); hasPassword {
		return node.Connection{}, fmt.Errorf("vless URI must not contain a password")
	}
	conn := node.Connection{
		Protocol:   node.ProtocolVLESS,
		Server:     host,
		Port:       port,
		Credential: node.Credential{UUID: uuid},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
		ProtocolOptions: node.ProtocolOptions{
			Encryption: "none",
		},
	}
	if encryption, ok := query["encryption"]; ok {
		if encryption != "none" {
			return node.Connection{}, fmt.Errorf("unsupported VLESS encryption %q", encryption)
		}
	}
	if flow := strings.TrimSpace(query["flow"]); flow != "" {
		if flow != "xtls-rprx-vision" {
			return node.Connection{}, fmt.Errorf("unsupported VLESS flow %q", flow)
		}
		conn.ProtocolOptions.Flow = flow
	}
	if err := applyTransport(query, &conn); err != nil {
		return node.Connection{}, err
	}
	if err := applySecurity(query, &conn, "none"); err != nil {
		return node.Connection{}, err
	}
	if conn.ProtocolOptions.Flow == "xtls-rprx-vision" &&
		conn.Security.Mode != node.SecurityTLS && conn.Security.Mode != node.SecurityReality {
		return node.Connection{}, fmt.Errorf("xtls-rprx-vision requires TLS or REALITY")
	}
	if hasALPNValue(conn.Security.ALPN, "h3") && conn.Security.Mode == node.SecurityReality {
		return node.Connection{}, fmt.Errorf("h3 ALPN is incompatible with REALITY")
	}
	if udp, ok := query["udp"]; ok {
		value, err := parseBool("udp", udp)
		if err != nil {
			return node.Connection{}, err
		}
		setExtra(&conn, "udp", strconv.FormatBool(value))
	}
	if packetEncoding := strings.TrimSpace(query["packetEncoding"]); packetEncoding != "" {
		setExtra(&conn, "packetEncoding", packetEncoding)
	}
	for _, key := range xhttpDirectKeys {
		if value, ok := query[key]; ok {
			setExtra(&conn, "xhttp."+canonicalXHTTPKey(key), value)
		}
	}
	return conn, nil
}

func parseHysteria2(parsed *url.URL) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	allowed := []string{
		"sni", "insecure", "allow_insecure", "obfs", "obfs-password", "alpn",
		"up", "down", "pinSHA256", "bbr-profile", "mport", "ports", "hop-interval", "ech",
		"obfs-min-packet-size", "obfs-max-packet-size", "cwnd", "udp-mtu",
		"handshake-timeout", "initial-stream-receive-window", "max-stream-receive-window",
		"initial-connection-receive-window", "max-connection-receive-window",
	}
	if err := rejectUnknown(query, allowed...); err != nil {
		return node.Connection{}, err
	}
	for _, unsupported := range []string{"mport", "ports", "hop-interval", "ech"} {
		if _, ok := query[unsupported]; ok {
			return node.Connection{}, fmt.Errorf("%s is not representable by this node model; port hopping/ECH must not be silently dropped", unsupported)
		}
	}
	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	if parsed.User == nil {
		return node.Connection{}, fmt.Errorf("password is required")
	}
	credential := node.Credential{}
	username := parsed.User.Username()
	if _, hasPassword := parsed.User.Password(); hasPassword {
		return node.Connection{}, fmt.Errorf("Hysteria2 userinfo must be a single password; user:pass authentication is not representable")
	}
	credential.Password = username
	if credential.Password == "" {
		return node.Connection{}, fmt.Errorf("password is required")
	}
	conn := node.Connection{
		Protocol:        node.ProtocolHysteria2,
		Server:          host,
		Port:            port,
		Credential:      credential,
		Transport:       node.TransportOptions{Type: node.TransportTCP},
		Security:        node.SecurityOptions{Mode: node.SecurityTLS},
		ProtocolOptions: node.ProtocolOptions{},
	}
	if sni := strings.TrimSpace(query["sni"]); sni != "" {
		conn.Security.ServerName = sni
	}
	if alpn, ok := query["alpn"]; ok {
		values, err := splitALPN(alpn)
		if err != nil {
			return node.Connection{}, err
		}
		conn.Security.ALPN = values
	}
	insecure, err := parseOptionalBool(query, "insecure", "allow_insecure")
	if err != nil {
		return node.Connection{}, err
	}
	conn.Security.AllowInsecure = insecure

	obfs := strings.TrimSpace(query["obfs"])
	obfsPassword := query["obfs-password"]
	if obfs != "" {
		switch strings.ToLower(obfs) {
		case "salamander", "gecko":
		default:
			return node.Connection{}, fmt.Errorf("unsupported Hysteria2 obfuscation %q", obfs)
		}
		if obfsPassword == "" {
			return node.Connection{}, fmt.Errorf("obfs requires obfs-password")
		}
		conn.ProtocolOptions.Obfuscation = strings.ToLower(obfs)
		setExtra(&conn, "obfs-password", obfsPassword)
	} else if obfsPassword != "" {
		return node.Connection{}, fmt.Errorf("obfs-password requires obfs")
	}
	if up := strings.TrimSpace(query["up"]); up != "" {
		value, err := parseMbps("up", up)
		if err != nil {
			return node.Connection{}, err
		}
		conn.ProtocolOptions.UpMbps = value
	}
	if down := strings.TrimSpace(query["down"]); down != "" {
		value, err := parseMbps("down", down)
		if err != nil {
			return node.Connection{}, err
		}
		conn.ProtocolOptions.DownMbps = value
	}
	if rawPin, ok := query["pinSHA256"]; ok {
		if strings.TrimSpace(rawPin) == "" {
			return node.Connection{}, fmt.Errorf("pinSHA256 is present but empty; a certificate pin must be a SHA-256 fingerprint")
		}
		pin, err := parseCertificateSHA256("pinSHA256", rawPin)
		if err != nil {
			return node.Connection{}, err
		}
		conn.Security.CertificateSHA256 = pin
	}
	for _, key := range []string{
		"obfs-min-packet-size", "obfs-max-packet-size", "cwnd", "udp-mtu",
		"handshake-timeout", "initial-stream-receive-window",
		"max-stream-receive-window", "initial-connection-receive-window",
		"max-connection-receive-window",
	} {
		if value, ok := query[key]; ok {
			if err := validateNonNegativeInt(key, value); err != nil {
				return node.Connection{}, err
			}
			setExtra(&conn, key, value)
		}
	}
	if value := strings.TrimSpace(query["bbr-profile"]); value != "" {
		setExtra(&conn, "bbr-profile", value)
	}
	return conn, nil
}

func parseTrojan(parsed *url.URL) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	allowed := append([]string{
		"security", "sni", "serverName", "fp", "alpn", "allowInsecure", "insecure",
		"type", "network", "path", "host", "serviceName", "mode", "headerType",
		"extra", "udp", "pcs", "pbk", "sid", "spx",
	}, xhttpDirectKeys...)
	if err := rejectUnknown(query, allowed...); err != nil {
		return node.Connection{}, err
	}
	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	if parsed.User == nil {
		return node.Connection{}, fmt.Errorf("password is required")
	}
	password := parsed.User.Username()
	if password == "" {
		return node.Connection{}, fmt.Errorf("password is required")
	}
	if _, hasPassword := parsed.User.Password(); hasPassword {
		return node.Connection{}, fmt.Errorf("unexpected password component in userinfo")
	}
	conn := node.Connection{
		Protocol:   node.ProtocolTrojan,
		Server:     host,
		Port:       port,
		Credential: node.Credential{Password: password},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityTLS},
	}
	if err := applyTransport(query, &conn); err != nil {
		return node.Connection{}, err
	}
	if err := applySecurity(query, &conn, "tls"); err != nil {
		return node.Connection{}, err
	}
	if conn.Security.Mode != node.SecurityTLS && conn.Security.Mode != node.SecurityReality {
		return node.Connection{}, fmt.Errorf("trojan requires TLS or REALITY security")
	}
	if udp, ok := query["udp"]; ok {
		value, err := parseBool("udp", udp)
		if err != nil {
			return node.Connection{}, err
		}
		setExtra(&conn, "udp", strconv.FormatBool(value))
	}
	return conn, nil
}

func parseShadowsocks(parsed *url.URL) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	if err := rejectUnknown(query, "plugin", "udp", "tfo", "uot"); err != nil {
		return node.Connection{}, err
	}
	if plugin := strings.TrimSpace(query["plugin"]); plugin != "" {
		return node.Connection{}, fmt.Errorf("Shadowsocks plugins are not supported; refusing to drop plugin options")
	}

	// Legacy SIP002 form: ss://base64(method:password@host:port).
	if parsed.User == nil && parsed.Host != "" && parsed.Port() == "" {
		decoded, err := decodeBase64Any(parsed.Host)
		if err != nil {
			return node.Connection{}, fmt.Errorf("legacy Shadowsocks URI must contain base64(method:password@host:port)")
		}
		text := string(decoded)
		at := strings.LastIndex(text, "@")
		if at < 0 {
			return node.Connection{}, fmt.Errorf("decoded Shadowsocks URI must contain method:password@host:port")
		}
		userinfo, server := text[:at], text[at+1:]
		method, password, ok := strings.Cut(userinfo, ":")
		if !ok || method == "" || password == "" {
			return node.Connection{}, fmt.Errorf("decoded Shadowsocks URI must contain method:password")
		}
		host, portText, err := net.SplitHostPort(server)
		if err != nil {
			return node.Connection{}, fmt.Errorf("decoded Shadowsocks URI has an invalid host:port")
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return node.Connection{}, fmt.Errorf("decoded Shadowsocks URI has an invalid port")
		}
		conn := node.Connection{
			Protocol:   node.ProtocolShadowsocks,
			Server:     host,
			Port:       uint16(port),
			Credential: node.Credential{Method: method, Password: password},
			Transport:  node.TransportOptions{Type: node.TransportTCP},
			Security:   node.SecurityOptions{Mode: node.SecurityNone},
		}
		if err := applyShadowsocksExtras(query, &conn); err != nil {
			return node.Connection{}, err
		}
		return conn, nil
	}

	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	if parsed.User == nil {
		return node.Connection{}, fmt.Errorf("method and password are required")
	}
	var method, password string
	if plainPassword, hasPassword := parsed.User.Password(); hasPassword {
		method = parsed.User.Username()
		password = plainPassword
	} else {
		decoded, err := decodeBase64Any(parsed.User.Username())
		if err != nil {
			return node.Connection{}, fmt.Errorf("userinfo must be method:password or base64(method:password)")
		}
		var ok bool
		method, password, ok = strings.Cut(string(decoded), ":")
		if !ok {
			return node.Connection{}, fmt.Errorf("decoded userinfo must contain method:password")
		}
	}
	if method == "" || password == "" {
		return node.Connection{}, fmt.Errorf("method and password are required")
	}
	conn := node.Connection{
		Protocol:   node.ProtocolShadowsocks,
		Server:     host,
		Port:       port,
		Credential: node.Credential{Method: method, Password: password},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
	}
	if err := applyShadowsocksExtras(query, &conn); err != nil {
		return node.Connection{}, err
	}
	return conn, nil
}

func applyShadowsocksExtras(query map[string]string, conn *node.Connection) error {
	if udp, ok := query["udp"]; ok {
		value, err := parseBool("udp", udp)
		if err != nil {
			return err
		}
		setExtra(conn, "udp", strconv.FormatBool(value))
	}
	if tfo, ok := query["tfo"]; ok {
		value, err := parseBool("tfo", tfo)
		if err != nil {
			return err
		}
		setExtra(conn, "tfo", strconv.FormatBool(value))
	}
	if uot, ok := query["uot"]; ok {
		value, err := parseBool("uot", uot)
		if err != nil {
			return err
		}
		setExtra(conn, "udp-over-tcp", strconv.FormatBool(value))
	}
	return nil
}

func parseTUIC(parsed *url.URL) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	allowed := []string{
		"sni", "alpn", "insecure", "allow_insecure", "congestion_control",
		"congestion-controller", "udp_relay_mode", "udp-relay-mode", "disable_sni",
		"reduce_rtt", "request_timeout", "max_udp_relay_packet_size", "fast_open",
		"max_open_streams", "heartbeat_interval", "disable_mtu_discovery", "bbr-profile",
	}
	if err := rejectUnknown(query, allowed...); err != nil {
		return node.Connection{}, err
	}
	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	if parsed.User == nil {
		return node.Connection{}, fmt.Errorf("uuid and password are required")
	}
	uuid := parsed.User.Username()
	password, hasPassword := parsed.User.Password()
	if uuid == "" || !hasPassword || password == "" {
		return node.Connection{}, fmt.Errorf("uuid and password are required")
	}
	conn := node.Connection{
		Protocol:   node.ProtocolTUIC,
		Server:     host,
		Port:       port,
		Credential: node.Credential{UUID: uuid, Password: password},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityTLS},
	}
	if sni := strings.TrimSpace(query["sni"]); sni != "" {
		conn.Security.ServerName = sni
	}
	if alpn, ok := query["alpn"]; ok {
		values, err := splitALPN(alpn)
		if err != nil {
			return node.Connection{}, err
		}
		conn.Security.ALPN = values
	}
	insecure, err := parseOptionalBool(query, "insecure", "allow_insecure")
	if err != nil {
		return node.Connection{}, err
	}
	conn.Security.AllowInsecure = insecure
	if value, _, err := alias(query, "congestion_control", "congestion-controller"); err != nil {
		return node.Connection{}, err
	} else if value != "" {
		switch value {
		case "bbr", "cubic", "new_reno":
		default:
			return node.Connection{}, fmt.Errorf("unsupported congestion controller %q", value)
		}
		setExtra(&conn, "congestion-controller", value)
	}
	if value, _, err := alias(query, "udp_relay_mode", "udp-relay-mode"); err != nil {
		return node.Connection{}, err
	} else if value != "" {
		switch value {
		case "native", "quic":
		default:
			return node.Connection{}, fmt.Errorf("unsupported UDP relay mode %q", value)
		}
		setExtra(&conn, "udp-relay-mode", value)
	}
	for _, key := range []string{
		"disable_sni", "reduce_rtt", "fast_open", "disable_mtu_discovery",
	} {
		if value, ok := query[key]; ok {
			if _, err := parseBool(key, value); err != nil {
				return node.Connection{}, err
			}
			setExtra(&conn, strings.ReplaceAll(key, "_", "-"), value)
		}
	}
	for _, key := range []string{
		"request_timeout", "max_udp_relay_packet_size", "max_open_streams", "heartbeat_interval",
	} {
		if value, ok := query[key]; ok {
			if err := validateNonNegativeInt(key, value); err != nil {
				return node.Connection{}, err
			}
			setExtra(&conn, strings.ReplaceAll(key, "_", "-"), value)
		}
	}
	if value := strings.TrimSpace(query["bbr-profile"]); value != "" {
		setExtra(&conn, "bbr-profile", value)
	}
	return conn, nil
}

func parseVMess(raw string, _ Options) (node.Node, error) {
	payload := raw
	if len(raw) >= len("vmess://") && strings.EqualFold(raw[:len("vmess://")], "vmess://") {
		payload = raw[len("vmess://"):]
	}
	if index := strings.IndexByte(payload, '#'); index >= 0 {
		payload = payload[:index]
	}
	decoded, err := decodeBase64Any(payload)
	if err != nil {
		return node.Node{}, fmt.Errorf("vmess URI: invalid base64 JSON")
	}
	decoder := json.NewDecoder(strings.NewReader(string(decoded)))
	decoder.UseNumber()
	var fields map[string]json.RawMessage
	if err := decoder.Decode(&fields); err != nil {
		return node.Node{}, fmt.Errorf("vmess URI: invalid JSON")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return node.Node{}, fmt.Errorf("vmess URI: trailing JSON data")
	}
	allowed := map[string]bool{
		"v": true, "ps": true, "add": true, "port": true, "id": true, "aid": true,
		"scy": true, "net": true, "type": true, "host": true, "path": true,
		"tls": true, "sni": true, "alpn": true, "fp": true,
	}
	for key := range fields {
		if !allowed[key] {
			return node.Node{}, fmt.Errorf("vmess URI: unsupported JSON field %q", key)
		}
	}
	get := func(key string) string {
		rawValue, ok := fields[key]
		if !ok {
			return ""
		}
		var value any
		if err := json.Unmarshal(rawValue, &value); err != nil {
			return ""
		}
		switch typed := value.(type) {
		case string:
			return typed
		case json.Number:
			return typed.String()
		case float64:
			return strconv.FormatFloat(typed, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(typed)
		default:
			return ""
		}
	}
	add := strings.TrimSpace(get("add"))
	id := strings.TrimSpace(get("id"))
	portText := strings.TrimSpace(get("port"))
	if add == "" || id == "" || portText == "" {
		return node.Node{}, fmt.Errorf("vmess URI: add, port and id are required")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return node.Node{}, fmt.Errorf("vmess URI: invalid port")
	}
	conn := node.Connection{
		Protocol:   node.ProtocolVMess,
		Server:     add,
		Port:       uint16(port),
		Credential: node.Credential{UUID: id},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
	}
	if scy := strings.TrimSpace(get("scy")); scy != "" && scy != "auto" {
		conn.ProtocolOptions.Encryption = scy
	}
	if aid := strings.TrimSpace(get("aid")); aid != "" && aid != "0" {
		setExtra(&conn, "alterId", aid)
	}
	network := strings.ToLower(strings.TrimSpace(get("net")))
	host := strings.TrimSpace(get("host"))
	path := strings.TrimSpace(get("path"))
	switch network {
	case "", "tcp":
		conn.Transport.Type = node.TransportTCP
		if header := strings.TrimSpace(get("type")); header != "" && header != "none" {
			return node.Node{}, fmt.Errorf("vmess URI: unsupported tcp header type %q", header)
		}
		if host != "" || path != "" {
			return node.Node{}, fmt.Errorf("vmess URI: host/path are not applicable to tcp transport")
		}
	case "ws":
		conn.Transport.Type = node.TransportWebSocket
		conn.Transport.Host = host
		conn.Transport.Path = path
		if header := strings.TrimSpace(get("type")); header != "" && header != "none" {
			return node.Node{}, fmt.Errorf("vmess URI: header type %q is not applicable to ws transport", header)
		}
	case "grpc":
		conn.Transport.Type = node.TransportGRPC
		conn.Transport.ServiceName = path
		if host != "" {
			return node.Node{}, fmt.Errorf("vmess URI: host is not applicable to grpc transport")
		}
		if header := strings.TrimSpace(get("type")); header != "" && header != "none" {
			return node.Node{}, fmt.Errorf("vmess URI: header type %q is not applicable to grpc transport", header)
		}
	case "h2":
		conn.Transport.Type = node.TransportH2
		conn.Transport.Host = host
		conn.Transport.Path = path
		if header := strings.TrimSpace(get("type")); header != "" && header != "none" {
			return node.Node{}, fmt.Errorf("vmess URI: header type %q is not applicable to h2 transport", header)
		}
	case "http":
		conn.Transport.Type = node.TransportHTTP
		conn.Transport.Host = host
		conn.Transport.Path = path
		if header := strings.TrimSpace(get("type")); header != "" && header != "none" {
			return node.Node{}, fmt.Errorf("vmess URI: header type %q is not applicable to http transport", header)
		}
	case "quic":
		conn.Transport.Type = node.TransportQUIC
		setExtra(&conn, "quic.security", strings.TrimSpace(get("host")))
		setExtra(&conn, "quic.key", path)
		setExtra(&conn, "quic.header", strings.TrimSpace(get("type")))
	case "kcp":
		conn.Transport.Type = node.TransportKCP
		if host != "" {
			return node.Node{}, fmt.Errorf("vmess URI: host is not applicable to kcp transport")
		}
		setExtra(&conn, "kcp.seed", path)
		setExtra(&conn, "kcp.header", strings.TrimSpace(get("type")))
	default:
		return node.Node{}, fmt.Errorf("vmess URI: unsupported network %q", network)
	}
	switch strings.ToLower(strings.TrimSpace(get("tls"))) {
	case "", "none":
		conn.Security.Mode = node.SecurityNone
	case "tls":
		conn.Security.Mode = node.SecurityTLS
	case "reality":
		return node.Node{}, fmt.Errorf("vmess URI: REALITY is not supported")
	default:
		return node.Node{}, fmt.Errorf("vmess URI: unsupported TLS mode")
	}
	if conn.Security.Mode == node.SecurityTLS {
		conn.Security.ServerName = strings.TrimSpace(get("sni"))
		conn.Security.Fingerprint = strings.TrimSpace(get("fp"))
		if alpn := strings.TrimSpace(get("alpn")); alpn != "" {
			values, err := splitALPN(alpn)
			if err != nil {
				return node.Node{}, err
			}
			conn.Security.ALPN = values
		}
	} else if get("sni") != "" || get("alpn") != "" || get("fp") != "" {
		return node.Node{}, fmt.Errorf("vmess URI: TLS fields require tls")
	}
	name := strings.TrimSpace(get("ps"))
	if name == "" {
		name = fmt.Sprintf("%s:%d", add, port)
	}
	n, err := node.New(name, conn)
	if err != nil {
		return node.Node{}, fmt.Errorf("vmess URI: %w", err)
	}
	return n, nil
}

// transportOptionKeys are the URI parameters whose applicability depends on the
// selected transport. They must be rejected, never silently ignored.
var transportOptionKeys = []string{
	"path", "host", "serviceName", "mode", "extra", "headerType",
	"quicSecurity", "key", "seed",
}

func applyTransport(query map[string]string, conn *node.Connection) error {
	if host, ok := query["host"]; ok {
		if err := validateHeaderValue(host); err != nil {
			return fmt.Errorf("host header: %w", err)
		}
		if strings.ContainsAny(host, " \t") {
			return fmt.Errorf("host header must not contain whitespace")
		}
	}
	if path, ok := query["path"]; ok {
		if err := validateTransportText("path", path); err != nil {
			return err
		}
	}
	if service, ok := query["serviceName"]; ok {
		if err := validateTransportText("serviceName", service); err != nil {
			return err
		}
	}
	rawType, _, err := alias(query, "type", "network")
	if err != nil {
		return err
	}
	transport := strings.ToLower(strings.TrimSpace(rawType))
	if transport == "" {
		transport = "tcp"
	}
	allowed, ok := transportAllowedOptions[transport]
	if !ok {
		return fmt.Errorf("unsupported transport type %q", transport)
	}
	for _, key := range transportOptionKeys {
		if _, present := query[key]; present && !allowed[key] {
			return fmt.Errorf("%s is not supported for transport %q", key, transport)
		}
	}
	if !allowed["xhttp"] {
		for _, key := range xhttpDirectKeys {
			if _, present := query[key]; present {
				return fmt.Errorf("%s is only supported for xhttp transport", key)
			}
		}
	}

	switch transport {
	case "tcp":
		conn.Transport.Type = node.TransportTCP
		if header := strings.ToLower(strings.TrimSpace(query["headerType"])); header != "" && header != "none" {
			return fmt.Errorf("unsupported tcp headerType %q", header)
		}
	case "ws", "websocket":
		conn.Transport.Type = node.TransportWebSocket
		conn.Transport.Path = query["path"]
		conn.Transport.Host = query["host"]
	case "grpc":
		conn.Transport.Type = node.TransportGRPC
		conn.Transport.ServiceName = query["serviceName"]
	case "http":
		conn.Transport.Type = node.TransportHTTP
		conn.Transport.Path = query["path"]
		conn.Transport.Host = query["host"]
	case "h2":
		conn.Transport.Type = node.TransportH2
		conn.Transport.Path = query["path"]
		conn.Transport.Host = query["host"]
	case "xhttp", "splithttp":
		conn.Transport.Type = node.TransportXHTTP
		conn.Transport.Path = query["path"]
		conn.Transport.Host = query["host"]
		mode := strings.ToLower(strings.TrimSpace(query["mode"]))
		if mode != "" {
			switch mode {
			case "auto", "packet-up", "stream-up", "stream-one":
			default:
				return fmt.Errorf("unsupported XHTTP mode %q", mode)
			}
			conn.Transport.Mode = mode
		}
		if rawExtra := strings.TrimSpace(query["extra"]); rawExtra != "" {
			if err := extraFromJSON(conn, "xhttp.", rawExtra); err != nil {
				return err
			}
		}
		for _, key := range xhttpDirectKeys {
			if value, ok := query[key]; ok {
				setExtra(conn, "xhttp."+canonicalXHTTPKey(key), value)
			}
		}
	case "quic":
		conn.Transport.Type = node.TransportQUIC
		setExtra(conn, "quic.security", query["quicSecurity"])
		setExtra(conn, "quic.key", query["key"])
		setExtra(conn, "quic.header", query["headerType"])
	case "kcp":
		conn.Transport.Type = node.TransportKCP
		setExtra(conn, "kcp.seed", query["seed"])
		setExtra(conn, "kcp.header", query["headerType"])
	default:
		return fmt.Errorf("unsupported transport type %q", transport)
	}
	return nil
}

var transportAllowedOptions = map[string]map[string]bool{
	"tcp": {
		"headerType": true,
	},
	"ws": {
		"path": true, "host": true,
	},
	"websocket": {
		"path": true, "host": true,
	},
	"grpc": {
		"serviceName": true,
	},
	"http": {
		"path": true, "host": true,
	},
	"h2": {
		"path": true, "host": true,
	},
	"xhttp": {
		"path": true, "host": true, "mode": true, "extra": true, "xhttp": true,
	},
	"splithttp": {
		"path": true, "host": true, "mode": true, "extra": true, "xhttp": true,
	},
	"quic": {
		"quicSecurity": true, "key": true, "headerType": true,
	},
	"kcp": {
		"seed": true, "headerType": true,
	},
}

func validateNonNegativeInt(field, value string) error {
	number, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || number < 0 {
		return fmt.Errorf("%s must be a non-negative integer", field)
	}
	return nil
}

// parseCertificateSHA256 normalizes a certificate pin from an import source.
// The field name is preserved in the error so the offending source key is
// actionable.
func parseCertificateSHA256(field, value string) (string, error) {
	normalized, err := node.NormalizeCertificateSHA256(value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", field, err)
	}
	return normalized, nil
}

func validateTransportText(field, value string) error {
	if containsControl(value) {
		return fmt.Errorf("%s must not contain control characters", field)
	}
	if len(value) > 8192 {
		return fmt.Errorf("%s is too long", field)
	}
	return nil
}

func applySecurity(query map[string]string, conn *node.Connection, defaultMode string) error {
	modeRaw, found, err := alias(query, "security")
	if err != nil {
		return err
	}
	if !found {
		modeRaw = defaultMode
	}
	mode := strings.ToLower(strings.TrimSpace(modeRaw))
	tlsFields := hasAny(query, "sni", "serverName", "fp", "alpn", "allowInsecure", "insecure", "pcs")
	realityFields := hasAny(query, "pbk", "sid", "spx")
	switch mode {
	case "", "none":
		if tlsFields || realityFields {
			return fmt.Errorf("TLS/REALITY parameters require security=tls or security=reality")
		}
		conn.Security.Mode = node.SecurityNone
	case "tls":
		if realityFields {
			return fmt.Errorf("REALITY parameters require security=reality")
		}
		conn.Security.Mode = node.SecurityTLS
	case "reality":
		if !hasAny(query, "pbk") {
			return fmt.Errorf("REALITY requires a public key (pbk)")
		}
		conn.Security.Mode = node.SecurityReality
	default:
		return fmt.Errorf("unsupported security mode %q", mode)
	}
	if conn.Security.Mode == node.SecurityTLS || conn.Security.Mode == node.SecurityReality {
		sni, _, err := alias(query, "sni", "serverName")
		if err != nil {
			return err
		}
		conn.Security.ServerName = strings.TrimSpace(sni)
		if alpn, ok := query["alpn"]; ok {
			values, err := splitALPN(alpn)
			if err != nil {
				return err
			}
			conn.Security.ALPN = values
		}
		conn.Security.Fingerprint = strings.TrimSpace(query["fp"])
		insecure, err := parseOptionalBool(query, "allowInsecure", "insecure")
		if err != nil {
			return err
		}
		conn.Security.AllowInsecure = insecure
		// pcs is the Hiddify-style SHA-256 certificate pin; kurcl stores it in
		// the dedicated pin field, which the adapter enforces independently of
		// insecure/chain verification.
		if pin := strings.TrimSpace(query["pcs"]); pin != "" {
			conn.Security.CertificateSHA256 = pin
		}
	}
	if conn.Security.Mode == node.SecurityReality {
		publicKey := strings.TrimSpace(query["pbk"])
		if publicKey == "" {
			return fmt.Errorf("REALITY requires a public key (pbk)")
		}
		if conn.Security.ServerName == "" {
			return fmt.Errorf("REALITY requires a server name (sni)")
		}
		conn.Security.Reality = &node.RealityOptions{
			PublicKey: publicKey,
			ShortID:   strings.ToLower(strings.TrimSpace(query["sid"])),
		}
		if spx := strings.TrimSpace(query["spx"]); spx != "" {
			setExtra(conn, "spx", spx)
		}
	}
	return nil
}

func hasALPNValue(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(value, want) {
			return true
		}
	}
	return false
}

func hasAny(query map[string]string, keys ...string) bool {
	for _, key := range keys {
		if _, ok := query[key]; ok {
			return true
		}
	}
	return false
}

func parseAnyTLS(parsed *url.URL) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	allowed := []string{"security", "sni", "serverName", "fp", "alpn", "allowInsecure", "insecure"}
	if err := rejectUnknown(query, allowed...); err != nil {
		return node.Connection{}, err
	}
	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	if parsed.User == nil {
		return node.Connection{}, fmt.Errorf("password is required")
	}
	password := parsed.User.Username()
	if password == "" {
		return node.Connection{}, fmt.Errorf("password is required")
	}
	if _, hasPassword := parsed.User.Password(); hasPassword {
		return node.Connection{}, fmt.Errorf("anytls userinfo must be a single password")
	}
	conn := node.Connection{
		Protocol:   node.ProtocolAnyTLS,
		Server:     host,
		Port:       port,
		Credential: node.Credential{Password: password},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityTLS},
	}
	if err := applySecurity(query, &conn, "tls"); err != nil {
		return node.Connection{}, err
	}
	if conn.Security.Mode != node.SecurityTLS {
		return node.Connection{}, fmt.Errorf("anytls requires TLS security")
	}
	return conn, nil
}

func parseHysteria(parsed *url.URL) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	allowed := []string{
		"protocol", "auth", "auth-str", "peer", "sni", "insecure", "allowInsecure",
		"allow_insecure", "skip-cert-verify", "up", "upmbps", "up-speed",
		"down", "downmbps", "down-speed", "alpn", "obfs", "obfs-protocol", "ports",
	}
	if err := rejectUnknown(query, allowed...); err != nil {
		return node.Connection{}, err
	}
	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	password, hasPassword, err := alias(query, "auth-str", "auth")
	if err != nil {
		return node.Connection{}, err
	}
	if parsed.User != nil {
		username := parsed.User.Username()
		if _, hasPasswordComponent := parsed.User.Password(); hasPasswordComponent {
			return node.Connection{}, fmt.Errorf("hysteria userinfo must be a single password")
		}
		if username != "" {
			if hasPassword && password != username {
				return node.Connection{}, fmt.Errorf("conflicting auth in userinfo and query")
			}
			password = username
			hasPassword = true
		}
	}
	if !hasPassword || password == "" {
		return node.Connection{}, fmt.Errorf("auth or auth-str is required")
	}
	conn := node.Connection{
		Protocol:   node.ProtocolHysteria,
		Server:     host,
		Port:       port,
		Credential: node.Credential{Password: password},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityTLS},
	}
	for _, field := range []struct {
		name string
		keys []string
		dst  *int
	}{
		{"up", []string{"up", "upmbps", "up-speed"}, &conn.ProtocolOptions.UpMbps},
		{"down", []string{"down", "downmbps", "down-speed"}, &conn.ProtocolOptions.DownMbps},
	} {
		value, found, err := alias(query, field.keys...)
		if err != nil {
			return node.Connection{}, err
		}
		if !found {
			return node.Connection{}, fmt.Errorf("%s is required", field.name)
		}
		mbps, err := parseMbps(field.name, value)
		if err != nil {
			return node.Connection{}, err
		}
		*field.dst = mbps
	}
	if obfs, ok, err := alias(query, "obfs", "obfs-protocol"); err != nil {
		return node.Connection{}, err
	} else if ok {
		conn.ProtocolOptions.Obfuscation = strings.TrimSpace(obfs)
	}
	if sni, ok, err := alias(query, "peer", "sni"); err != nil {
		return node.Connection{}, err
	} else if ok {
		conn.Security.ServerName = strings.TrimSpace(sni)
	}
	if alpn, ok := query["alpn"]; ok {
		values, err := splitALPN(alpn)
		if err != nil {
			return node.Connection{}, err
		}
		conn.Security.ALPN = values
	}
	insecure, err := parseOptionalBool(query, "insecure", "allowInsecure", "allow_insecure", "skip-cert-verify")
	if err != nil {
		return node.Connection{}, err
	}
	conn.Security.AllowInsecure = insecure
	if value := strings.TrimSpace(query["protocol"]); value != "" {
		setExtra(&conn, "protocol", value)
	}
	if value := strings.TrimSpace(query["ports"]); value != "" {
		setExtra(&conn, "ports", value)
	}
	return conn, nil
}

func parseSnell(parsed *url.URL) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	allowed := []string{"psk", "version", "obfs", "obfs-host", "obfs-opts.mode", "obfs-opts.host"}
	if err := rejectUnknown(query, allowed...); err != nil {
		return node.Connection{}, err
	}
	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	psk := ""
	if parsed.User != nil {
		psk = parsed.User.Username()
		if _, hasPassword := parsed.User.Password(); hasPassword {
			return node.Connection{}, fmt.Errorf("snell userinfo must be a single psk")
		}
	}
	if queryPSK, ok := query["psk"]; ok {
		if psk != "" && psk != queryPSK {
			return node.Connection{}, fmt.Errorf("conflicting psk in userinfo and query")
		}
		psk = queryPSK
	}
	if psk == "" {
		return node.Connection{}, fmt.Errorf("psk is required")
	}
	conn := node.Connection{
		Protocol:   node.ProtocolSnell,
		Server:     host,
		Port:       port,
		Credential: node.Credential{Password: psk},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
	}
	if value, ok := query["version"]; ok {
		version, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || version < 0 {
			return node.Connection{}, fmt.Errorf("version must be a non-negative integer")
		}
		setExtra(&conn, "version", strconv.Itoa(version))
	}
	if value, ok, err := alias(query, "obfs", "obfs-opts.mode"); err != nil {
		return node.Connection{}, err
	} else if ok {
		setExtra(&conn, "obfs-opts.mode", value)
	}
	if value, ok, err := alias(query, "obfs-host", "obfs-opts.host"); err != nil {
		return node.Connection{}, err
	} else if ok {
		setExtra(&conn, "obfs-opts.host", value)
	}
	return conn, nil
}

func parseWireGuardURI(parsed *url.URL, amnezia bool) (node.Connection, error) {
	query, err := parseQuery(parsed.RawQuery)
	if err != nil {
		return node.Connection{}, err
	}
	allowed := []string{
		"private-key", "public-key", "preshared-key", "pre-shared-key", "ip", "address",
		"ipv6", "allowed-ips", "reserved", "mtu", "persistent-keepalive",
		"remote-dns-resolve", "dns",
	}
	if amnezia {
		allowed = append(allowed,
			"version", "jc", "jmin", "jmax", "s1", "s2", "s3", "s4",
			"h1", "h2", "h3", "h4", "i1", "i2", "i3", "i4", "i5", "j1", "j2", "j3")
	}
	if err := rejectUnknown(query, allowed...); err != nil {
		return node.Connection{}, err
	}
	host, port, err := hostPort(parsed)
	if err != nil {
		return node.Connection{}, err
	}
	privateKey := strings.TrimSpace(query["private-key"])
	if parsed.User != nil {
		username := parsed.User.Username()
		if _, hasPassword := parsed.User.Password(); hasPassword {
			return node.Connection{}, fmt.Errorf("wireguard userinfo must be a single private key")
		}
		if username != "" {
			if privateKey != "" && privateKey != username {
				return node.Connection{}, fmt.Errorf("conflicting private key in userinfo and query")
			}
			privateKey = username
		}
	}
	if privateKey == "" {
		return node.Connection{}, fmt.Errorf("private-key is required")
	}
	publicKey := strings.TrimSpace(query["public-key"])
	if publicKey == "" {
		return node.Connection{}, fmt.Errorf("public-key is required")
	}
	localIP, _, err := alias(query, "ip", "address")
	if err != nil {
		return node.Connection{}, err
	}
	if localIP == "" {
		return node.Connection{}, fmt.Errorf("ip is required")
	}
	wg := &node.WireGuardOptions{PrivateKey: privateKey, PublicKey: publicKey, LocalIP: localIP}
	if value, ok, err := alias(query, "preshared-key", "pre-shared-key"); err != nil {
		return node.Connection{}, err
	} else if ok {
		wg.PresharedKey = value
	}
	wg.LocalIPv6 = strings.TrimSpace(query["ipv6"])
	if value, ok := query["allowed-ips"]; ok {
		values, err := splitALPN(value)
		if err != nil {
			return node.Connection{}, fmt.Errorf("allowed-ips: %w", err)
		}
		wg.AllowedIPs = values
	}
	if value, ok := query["reserved"]; ok {
		values, err := parseReservedList(value)
		if err != nil {
			return node.Connection{}, err
		}
		wg.Reserved = values
	}
	for _, field := range []struct {
		key string
		dst *int
	}{
		{"mtu", &wg.MTU},
		{"persistent-keepalive", &wg.PersistentKeepalive},
	} {
		if value, ok := query[field.key]; ok {
			number, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || number < 0 {
				return node.Connection{}, fmt.Errorf("%s must be a non-negative integer", field.key)
			}
			*field.dst = number
		}
	}
	if value, ok := query["remote-dns-resolve"]; ok {
		parsedBool, err := parseBool("remote-dns-resolve", value)
		if err != nil {
			return node.Connection{}, err
		}
		wg.RemoteDNSResolve = parsedBool
	}
	if value, ok := query["dns"]; ok {
		values, err := splitALPN(value)
		if err != nil {
			return node.Connection{}, fmt.Errorf("dns: %w", err)
		}
		wg.DNS = values
	}
	if amnezia {
		options, err := parseAmneziaQuery(query)
		if err != nil {
			return node.Connection{}, err
		}
		wg.Amnezia = options
	}
	return node.Connection{
		Protocol:  node.ProtocolWireGuard,
		Server:    host,
		Port:      port,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
		WireGuard: wg,
	}, nil
}

func parseAmneziaQuery(query map[string]string) (*node.AmneziaOptions, error) {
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
		if value, ok := query[field.key]; ok {
			number, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || number < 0 {
				return nil, fmt.Errorf("%s must be a non-negative integer", field.key)
			}
			*field.dst = number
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
		if value, ok := query[field.key]; ok {
			*field.dst = value
		}
	}
	return amnezia, nil
}

func parseReservedList(raw string) ([]int, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	})
	values := make([]int, 0, len(fields))
	for _, field := range fields {
		value, err := strconv.Atoi(field)
		if err != nil || value < 0 || value > 255 {
			return nil, fmt.Errorf("reserved values must be integers between 0 and 255")
		}
		values = append(values, value)
	}
	return values, nil
}

// parseSSR implements the standard ShadowsocksR share-link format:
// ssr://base64(host:port:protocol:method:obfs:base64url(password)/?obfsparam=base64url&protoparam=base64url&remarks=base64url&group=base64url).
func parseSSR(raw string) (node.Node, error) {
	payload := raw
	if index := strings.Index(payload, "://"); index >= 0 {
		payload = payload[index+3:]
	}
	if index := strings.IndexByte(payload, '#'); index >= 0 {
		payload = payload[:index]
	}
	decoded, err := decodeBase64Any(payload)
	if err != nil {
		return node.Node{}, fmt.Errorf("ssr URI: invalid base64 payload")
	}
	text := strings.TrimSpace(string(decoded))
	main, queryRaw, _ := strings.Cut(text, "/?")

	host, portText, protocol, method, obfs, encodedPassword, err := splitSSRMain(main)
	if err != nil {
		return node.Node{}, fmt.Errorf("ssr URI: %w", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return node.Node{}, fmt.Errorf("ssr URI: invalid port")
	}
	if protocol == "" {
		return node.Node{}, fmt.Errorf("ssr URI: protocol is required")
	}
	if method == "" {
		return node.Node{}, fmt.Errorf("ssr URI: cipher is required")
	}
	if obfs == "" {
		return node.Node{}, fmt.Errorf("ssr URI: obfs is required")
	}
	password, err := decodeBase64Any(encodedPassword)
	if err != nil || len(password) == 0 {
		return node.Node{}, fmt.Errorf("ssr URI: invalid password encoding")
	}

	name := ""
	conn := node.Connection{
		Protocol:        node.ProtocolShadowsocksR,
		Server:          host,
		Port:            uint16(port),
		Credential:      node.Credential{Method: method, Password: string(password)},
		Transport:       node.TransportOptions{Type: node.TransportTCP},
		Security:        node.SecurityOptions{Mode: node.SecurityNone},
		ProtocolOptions: node.ProtocolOptions{Obfuscation: obfs},
	}
	setExtra(&conn, "protocol", protocol)
	if queryRaw != "" {
		params, err := url.ParseQuery(queryRaw)
		if err != nil {
			return node.Node{}, fmt.Errorf("ssr URI: invalid query encoding")
		}
		for key, values := range params {
			if len(values) > 1 {
				return node.Node{}, fmt.Errorf("ssr URI: duplicate query parameter %q", key)
			}
		}
		allowed := []string{"obfsparam", "protoparam", "remarks", "group"}
		if err := rejectUnknown(paramsToStringMap(params), allowed...); err != nil {
			return node.Node{}, err
		}
		decode := func(key string) (string, error) {
			rawValue, ok := params[key]
			if !ok || len(rawValue) == 0 || rawValue[0] == "" {
				return "", nil
			}
			decoded, err := decodeBase64Any(rawValue[0])
			if err != nil {
				return "", fmt.Errorf("ssr URI: invalid %s encoding", key)
			}
			return string(decoded), nil
		}
		if value, err := decode("obfsparam"); err != nil {
			return node.Node{}, err
		} else {
			setExtra(&conn, "obfs-param", value)
		}
		if value, err := decode("protoparam"); err != nil {
			return node.Node{}, err
		} else {
			setExtra(&conn, "protocol-param", value)
		}
		if value, err := decode("remarks"); err != nil {
			return node.Node{}, err
		} else {
			name = value
		}
		if _, err := decode("group"); err != nil {
			return node.Node{}, err
		}
	}
	if name == "" {
		name = fmt.Sprintf("%s:%d", host, port)
	}
	return node.New(name, conn)
}

func splitSSRMain(main string) (host, port, protocol, method, obfs, password string, err error) {
	if strings.HasPrefix(main, "[") {
		end := strings.IndexByte(main, ']')
		if end < 0 {
			return "", "", "", "", "", "", fmt.Errorf("invalid IPv6 host")
		}
		host = main[1:end]
		rest := main[end+1:]
		if !strings.HasPrefix(rest, ":") {
			return "", "", "", "", "", "", fmt.Errorf("invalid host:port")
		}
		parts := strings.SplitN(rest[1:], ":", 5)
		if len(parts) != 5 {
			return "", "", "", "", "", "", fmt.Errorf("invalid ssr payload")
		}
		return host, parts[0], parts[1], parts[2], parts[3], parts[4], nil
	}
	parts := strings.SplitN(main, ":", 6)
	if len(parts) != 6 {
		return "", "", "", "", "", "", fmt.Errorf("invalid ssr payload")
	}
	return parts[0], parts[1], parts[2], parts[3], parts[4], parts[5], nil
}

func paramsToStringMap(params url.Values) map[string]string {
	out := make(map[string]string, len(params))
	for key, values := range params {
		if len(values) > 0 {
			out[key] = values[0]
		}
	}
	return out
}
