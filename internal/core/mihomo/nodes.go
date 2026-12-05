package mihomo

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// proxyName maps a stable node ID to a Mihomo-safe proxy name. Node IDs are
// lowercase hex, so the result is deterministic and free of display names.
func proxyName(id node.ID) string {
	return "k_" + string(id)
}

// backendProxyType maps normalized protocols to the exact Mihomo proxy type.
// Shadowsocks is the only current protocol whose backend spelling differs.
func backendProxyType(protocol node.Protocol) string {
	switch protocol {
	case node.ProtocolShadowsocks:
		return "ss"
	default:
		return string(protocol)
	}
}

func validProxyName(name string) bool {
	if name == "" || len(name) > 80 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

// supportNode reports whether the adapter can faithfully represent a node.
// Unsupported connectivity or security options are rejected with an actionable
// reason instead of being silently dropped.
func supportNode(n node.Node) core.SupportResult {
	plan, err := planNode(n)
	if err != nil {
		result := core.SupportResult{Supported: false, Reason: err.Error()}
		if unsupported, ok := err.(*unsupportedError); ok {
			result.Missing = append(result.Missing, unsupported.fields...)
		}
		return result
	}
	return core.SupportResult{Supported: true, Warnings: plan.warnings}
}

type unsupportedError struct {
	message string
	fields  []string
}

func (e *unsupportedError) Error() string { return e.message }

func unsupported(format string, args ...any) error {
	return &unsupportedError{message: fmt.Sprintf(format, args...)}
}

func unsupportedFields(fields []string, format string, args ...any) error {
	return &unsupportedError{message: fmt.Sprintf(format, args...), fields: fields}
}

type proxyPlan struct {
	name        string
	kind        string
	server      string
	port        uint16
	uuid        string
	password    string
	method      string
	network     string
	tls         bool
	sni         string
	alpn        []string
	fingerprint string
	insecure    bool
	reality     *node.RealityOptions
	flow        string
	mode        string
	obfs        string
	obfsPass    string
	upMbps      int
	downMbps    int
	path        string
	host        string
	service     string
	headers     []node.Header
	extra       map[string]string
	warnings    []string
}

var allowedFingerprints = map[string]bool{
	"chrome": true, "firefox": true, "safari": true, "ios": true,
	"android": true, "edge": true, "360": true, "qq": true,
	"random": true, "randomized": true,
}

var allowedSSCiphers = map[string]bool{
	"aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"chacha20-ietf-poly1305": true, "xchacha20-ietf-poly1305": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true,
	"2022-blake3-chacha20-poly1305": true,
}

var allowedXHTTPModes = map[string]bool{
	"auto": true, "packet-up": true, "stream-up": true, "stream-one": true,
}

func planNode(n node.Node) (proxyPlan, error) {
	if err := n.Validate(); err != nil {
		return proxyPlan{}, unsupported("invalid node: %v", err)
	}
	if !validProxyName(proxyName(n.ID)) {
		return proxyPlan{}, unsupported("node id is not safe as a proxy name")
	}
	if len(n.Extensions.Data) != 0 || strings.TrimSpace(n.Extensions.Format) != "" {
		return proxyPlan{}, unsupportedFields([]string{"extensions"},
			"opaque extension payload is not supported; the subscription parser must map every option to a typed field")
	}
	if err := validateHeaders(n.Transport.Headers); err != nil {
		return proxyPlan{}, err
	}
	if err := validateNodeTextFields(n); err != nil {
		return proxyPlan{}, err
	}
	if err := validateSecurityFields(n); err != nil {
		return proxyPlan{}, err
	}
	if err := validateCredentials(n); err != nil {
		return proxyPlan{}, err
	}
	if err := validateCredentialApplicability(n); err != nil {
		return proxyPlan{}, err
	}
	if err := validateTransport(n); err != nil {
		return proxyPlan{}, err
	}
	if err := validateProtocolExtras(n); err != nil {
		return proxyPlan{}, err
	}

	plan := proxyPlan{
		name:        proxyName(n.ID),
		kind:        backendProxyType(n.Protocol),
		server:      n.Server,
		port:        n.Port,
		uuid:        n.Credential.UUID,
		password:    n.Credential.Password,
		method:      n.Credential.Method,
		network:     string(n.Transport.Type),
		sni:         n.Security.ServerName,
		alpn:        append([]string(nil), n.Security.ALPN...),
		fingerprint: n.Security.Fingerprint,
		insecure:    n.Security.AllowInsecure,
		reality:     cloneReality(n.Security.Reality),
		flow:        n.ProtocolOptions.Flow,
		mode:        n.Transport.Mode,
		obfs:        n.ProtocolOptions.Obfuscation,
		upMbps:      n.ProtocolOptions.UpMbps,
		downMbps:    n.ProtocolOptions.DownMbps,
		path:        n.Transport.Path,
		host:        n.Transport.Host,
		service:     n.Transport.ServiceName,
		headers:     append([]node.Header(nil), n.Transport.Headers...),
		extra:       cloneMap(n.ProtocolOptions.Extra),
		warnings:    n.SecurityWarnings(),
	}
	plan.tls = n.Security.Mode == node.SecurityTLS || n.Security.Mode == node.SecurityReality
	return plan, nil
}

func cloneReality(r *node.RealityOptions) *node.RealityOptions {
	if r == nil {
		return nil
	}
	clone := *r
	return &clone
}

func cloneMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	clone := make(map[string]string, len(m))
	for k, v := range m {
		clone[k] = v
	}
	return clone
}

const (
	maxHeaderCount   = 32
	maxHeaderName    = 256
	maxHeaderValue   = 4096
	maxPathLength    = 4096
	maxHostLength    = 253
	maxCredentialLen = 4096
	maxExtraKey      = 128
	maxExtraValue    = 4096
	maxALPNCount     = 8
	maxALPNLength    = 32
	maxServiceName   = 256
)

func validateHeaders(headers []node.Header) error {
	if len(headers) > maxHeaderCount {
		return unsupported("too many transport headers (%d, max %d)", len(headers), maxHeaderCount)
	}
	seen := make(map[string]bool, len(headers))
	seenLower := make(map[string]bool, len(headers))
	totalBytes := 0
	for i, header := range headers {
		name := strings.TrimSpace(header.Name)
		if name == "" {
			return unsupported("transport header %d has an empty name", i)
		}
		if len(name) > maxHeaderName {
			return unsupported("transport header %q name is too long", name)
		}
		if seen[name] || seenLower[strings.ToLower(name)] {
			return unsupported("duplicate transport header %q", name)
		}
		seen[name] = true
		seenLower[strings.ToLower(name)] = true
		for _, r := range name {
			if !isHeaderTokenRune(r) {
				return unsupported("transport header %q contains an invalid character", name)
			}
		}
		if hasControl(header.Value) {
			return unsupported("transport header %q contains a control character", name)
		}
		if len(header.Value) > maxHeaderValue {
			return unsupported("transport header %q value is too long", name)
		}
		totalBytes += len(name) + len(header.Value)
	}
	if totalBytes > 32*1024 {
		return unsupported("transport headers exceed the total size bound")
	}
	return nil
}

func hasControl(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validateText(field, value string, max int, allowEmpty bool) error {
	if value == "" {
		if allowEmpty {
			return nil
		}
		return unsupportedFields([]string{field}, "%s must not be empty", field)
	}
	if len(value) > max {
		return unsupportedFields([]string{field}, "%s exceeds %d bytes", field, max)
	}
	if hasControl(value) {
		return unsupportedFields([]string{field}, "%s contains a control character", field)
	}
	return nil
}

func validateHostLike(field, value string) error {
	if value == "" {
		return nil
	}
	if err := validateText(field, value, maxHostLength, true); err != nil {
		return err
	}
	trimmed := strings.Trim(value, "[]")
	if net.ParseIP(trimmed) != nil {
		return nil
	}
	if strings.ContainsAny(trimmed, " \t/\\:?#@[]") {
		return unsupportedFields([]string{field}, "%s is not a valid host", field)
	}
	trimmed = strings.TrimSuffix(trimmed, ".")
	if trimmed == "" {
		return unsupportedFields([]string{field}, "%s is not a valid host", field)
	}
	for _, label := range strings.Split(trimmed, ".") {
		if label == "" || len(label) > 63 {
			return unsupportedFields([]string{field}, "%s has an invalid label", field)
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return unsupportedFields([]string{field}, "%s has an invalid label", field)
		}
		for _, r := range label {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
				continue
			}
			return unsupportedFields([]string{field}, "%s has an invalid character", field)
		}
	}
	return nil
}

func validateNodeTextFields(n node.Node) error {
	if err := validateHostLike("server", n.Server); err != nil {
		return err
	}
	if err := validateHostLike("transport.host", n.Transport.Host); err != nil {
		return err
	}
	if err := validateHostLike("security.server_name", n.Security.ServerName); err != nil {
		return err
	}
	if err := validateText("transport.path", n.Transport.Path, maxPathLength, true); err != nil {
		return err
	}
	if n.Transport.Path != "" {
		switch n.Transport.Type {
		case node.TransportWebSocket, node.TransportXHTTP, node.TransportHTTP, node.TransportH2:
			if !strings.HasPrefix(n.Transport.Path, "/") {
				return unsupportedFields([]string{"transport.path"}, "transport path must start with /")
			}
		}
	}
	if err := validateText("transport.service_name", n.Transport.ServiceName, maxServiceName, true); err != nil {
		return err
	}
	if err := validateText("transport.mode", n.Transport.Mode, 32, true); err != nil {
		return err
	}
	if err := validateText("credential.uuid", n.Credential.UUID, 128, true); err != nil {
		return err
	}
	if err := validateText("credential.password", n.Credential.Password, maxCredentialLen, true); err != nil {
		return err
	}
	if err := validateText("credential.method", n.Credential.Method, 64, true); err != nil {
		return err
	}
	if err := validateText("protocol_options.flow", n.ProtocolOptions.Flow, 64, true); err != nil {
		return err
	}
	if err := validateText("protocol_options.encryption", n.ProtocolOptions.Encryption, 64, true); err != nil {
		return err
	}
	if err := validateText("protocol_options.obfuscation", n.ProtocolOptions.Obfuscation, 64, true); err != nil {
		return err
	}
	if n.Security.Reality != nil {
		if err := validateText("security.reality.public_key", n.Security.Reality.PublicKey, 256, true); err != nil {
			return err
		}
		if err := validateText("security.reality.short_id", n.Security.Reality.ShortID, 64, true); err != nil {
			return err
		}
	}
	for key, value := range n.ProtocolOptions.Extra {
		if err := validateText("protocol_options.extra.key", key, maxExtraKey, false); err != nil {
			return err
		}
		if err := validateText("protocol_options.extra."+key, value, maxExtraValue, true); err != nil {
			return err
		}
	}
	return nil
}

func isHeaderTokenRune(r rune) bool {
	if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
		return true
	}
	switch r {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}

func validateSecurityFields(n node.Node) error {
	security := n.Security
	if security.Mode == node.SecurityNone {
		if security.ServerName != "" || len(security.ALPN) > 0 || security.Fingerprint != "" ||
			security.Reality != nil || security.AllowInsecure {
			return unsupportedFields([]string{"security"},
				"security mode none cannot carry TLS/REALITY settings; refusing to drop them silently")
		}
	}
	if security.Fingerprint != "" && !allowedFingerprints[strings.ToLower(security.Fingerprint)] {
		return unsupportedFields([]string{"security.fingerprint"},
			"unsupported client fingerprint %q", security.Fingerprint)
	}
	if len(security.ALPN) > maxALPNCount {
		return unsupportedFields([]string{"security.alpn"},
			"too many ALPN values (%d, max %d)", len(security.ALPN), maxALPNCount)
	}
	for _, alpn := range security.ALPN {
		if hasControl(alpn) || len(alpn) > maxALPNLength {
			return unsupportedFields([]string{"security.alpn"}, "invalid ALPN value")
		}
	}
	if security.Mode == node.SecurityReality {
		if n.Protocol != node.ProtocolVLESS {
			return unsupportedFields([]string{"security.reality"},
				"REALITY is only mapped for VLESS nodes")
		}
		if security.Reality == nil || strings.TrimSpace(security.Reality.PublicKey) == "" {
			return unsupportedFields([]string{"security.reality.public_key"},
				"REALITY requires a public key")
		}
		if security.AllowInsecure {
			return unsupportedFields([]string{"security.allow_insecure"},
				"REALITY cannot be combined with disabled certificate verification")
		}
	}
	if security.Mode != node.SecurityReality && security.Reality != nil {
		return unsupportedFields([]string{"security.reality"},
			"REALITY options are present but the security mode is not reality")
	}
	return nil
}

func validateCredentials(n node.Node) error {
	switch n.Protocol {
	case node.ProtocolVLESS, node.ProtocolVMess:
		if strings.TrimSpace(n.Credential.UUID) == "" {
			return unsupportedFields([]string{"credential.uuid"}, "%s requires a UUID", n.Protocol)
		}
	case node.ProtocolTrojan:
		if n.Credential.Password == "" {
			return unsupportedFields([]string{"credential.password"}, "trojan requires a password")
		}
		if n.Security.Mode != node.SecurityTLS {
			return unsupportedFields([]string{"security.mode"}, "trojan requires TLS")
		}
	case node.ProtocolHysteria2:
		if n.Credential.Password == "" {
			return unsupportedFields([]string{"credential.password"}, "hysteria2 requires a password")
		}
	case node.ProtocolShadowsocks:
		if n.Security.Mode != node.SecurityNone {
			return unsupportedFields([]string{"security.mode"}, "shadowsocks requires security mode none")
		}
		if !allowedSSCiphers[strings.ToLower(n.Credential.Method)] {
			return unsupportedFields([]string{"credential.method"},
				"unsupported shadowsocks cipher %q", n.Credential.Method)
		}
		if n.Credential.Password == "" {
			return unsupportedFields([]string{"credential.password"}, "shadowsocks requires a password")
		}
	case node.ProtocolTUIC:
		if strings.TrimSpace(n.Credential.UUID) == "" || n.Credential.Password == "" {
			return unsupportedFields([]string{"credential"}, "tuic requires a UUID and password")
		}
		if n.Security.Mode != node.SecurityTLS {
			return unsupportedFields([]string{"security.mode"}, "tuic requires TLS")
		}
	default:
		return unsupportedFields([]string{"protocol"}, "protocol %q is not supported by the mihomo adapter", n.Protocol)
	}
	return nil
}

func validateCredentialApplicability(n node.Node) error {
	if n.Credential.Username != "" {
		return unsupportedFields([]string{"credential.username"},
			"username is not mapped for %s", n.Protocol)
	}
	switch n.Protocol {
	case node.ProtocolVLESS, node.ProtocolVMess:
		if n.Credential.Password != "" || n.Credential.Method != "" {
			return unsupportedFields([]string{"credential"},
				"%s only uses a UUID credential", n.Protocol)
		}
	case node.ProtocolTrojan, node.ProtocolHysteria2:
		if n.Credential.UUID != "" || n.Credential.Method != "" {
			return unsupportedFields([]string{"credential"},
				"%s only uses a password credential", n.Protocol)
		}
	case node.ProtocolShadowsocks:
		if n.Credential.UUID != "" {
			return unsupportedFields([]string{"credential.uuid"},
				"shadowsocks does not use a UUID")
		}
	case node.ProtocolTUIC:
		if n.Credential.Method != "" {
			return unsupportedFields([]string{"credential.method"},
				"tuic does not use a cipher method")
		}
	}
	return nil
}

func validateTransport(n node.Node) error {
	transport := n.Transport
	kind := transport.Type
	if n.Protocol == node.ProtocolShadowsocks || n.Protocol == node.ProtocolHysteria2 || n.Protocol == node.ProtocolTUIC {
		if kind != node.TransportTCP {
			return unsupportedFields([]string{"transport.type"},
				"%s only supports tcp transport, got %q", n.Protocol, kind)
		}
		if len(transport.Headers) > 0 || transport.Host != "" || transport.Path != "" || transport.ServiceName != "" || transport.Mode != "" {
			return unsupportedFields([]string{"transport"},
				"%s cannot carry transport options", n.Protocol)
		}
		if n.Protocol == node.ProtocolHysteria2 {
			return validateHysteria2(n)
		}
		if n.ProtocolOptions.Flow != "" || n.ProtocolOptions.Encryption != "" ||
			n.ProtocolOptions.Obfuscation != "" || n.ProtocolOptions.UpMbps != 0 || n.ProtocolOptions.DownMbps != 0 {
			return unsupportedFields([]string{"protocol_options"},
				"%s does not support flow/encryption/obfuscation/bandwidth options", n.Protocol)
		}
		return nil
	}

	switch kind {
	case node.TransportTCP:
		if transport.Host != "" || transport.Path != "" || transport.ServiceName != "" || len(transport.Headers) > 0 || transport.Mode != "" {
			return unsupportedFields([]string{"transport"}, "tcp transport cannot carry host/path/service/mode/headers")
		}
		if n.ProtocolOptions.Flow != "" {
			if n.Protocol != node.ProtocolVLESS || n.ProtocolOptions.Flow != "xtls-rprx-vision" {
				return unsupportedFields([]string{"protocol_options.flow"},
					"unsupported flow %q", n.ProtocolOptions.Flow)
			}
			if n.Security.Mode != node.SecurityTLS && n.Security.Mode != node.SecurityReality {
				return unsupportedFields([]string{"protocol_options.flow"},
					"xtls-rprx-vision requires TLS or REALITY")
			}
		}
	case node.TransportWebSocket:
		if transport.ServiceName != "" {
			return unsupportedFields([]string{"transport.service_name"}, "websocket transport cannot carry a gRPC service name")
		}
		if transport.Mode != "" {
			return unsupportedFields([]string{"transport.mode"}, "websocket transport cannot carry a mode")
		}
	case node.TransportGRPC:
		if transport.ServiceName == "" {
			return unsupportedFields([]string{"transport.service_name"}, "grpc transport requires a service name")
		}
		if transport.Host != "" || transport.Path != "" || len(transport.Headers) > 0 || transport.Mode != "" {
			return unsupportedFields([]string{"transport"}, "grpc transport cannot carry host/path/headers/mode")
		}
	case node.TransportHTTP, node.TransportH2:
		return unsupportedFields([]string{"transport.type"},
			"transport %q is not verified for this adapter", kind)
	case node.TransportXHTTP:
		if n.Protocol != node.ProtocolVLESS {
			return unsupportedFields([]string{"transport.type"}, "xhttp transport is only mapped for VLESS")
		}
		if transport.Mode != "" && !allowedXHTTPModes[transport.Mode] {
			return unsupportedFields([]string{"transport.mode"}, "unsupported xhttp mode %q", transport.Mode)
		}
		if transport.ServiceName != "" {
			return unsupportedFields([]string{"transport.service_name"}, "xhttp transport cannot carry a gRPC service name")
		}
		if n.Security.Mode == node.SecurityNone {
			return unsupportedFields([]string{"security"}, "xhttp requires TLS or REALITY")
		}
		if hasALPN(n.Security.ALPN, "h3") && n.Security.Mode == node.SecurityReality {
			return unsupportedFields([]string{"security.alpn"}, "h3 ALPN is incompatible with REALITY")
		}
		if transport.Mode == "stream-one" && hasALPN(n.Security.ALPN, "h3") {
			return unsupportedFields([]string{"transport.mode"}, "stream-one is incompatible with h3 ALPN")
		}
	default:
		return unsupportedFields([]string{"transport.type"},
			"unsupported transport %q for %s", kind, n.Protocol)
	}

	if n.ProtocolOptions.Flow != "" && kind != node.TransportTCP {
		return unsupportedFields([]string{"protocol_options.flow"},
			"flow is only supported with tcp transport")
	}
	if hasALPN(n.Security.ALPN, "h3") && kind != node.TransportXHTTP {
		return unsupportedFields([]string{"security.alpn"},
			"h3 ALPN is only supported with xhttp transport")
	}
	if n.ProtocolOptions.Encryption != "" && n.ProtocolOptions.Encryption != "none" {
		return unsupportedFields([]string{"protocol_options.encryption"},
			"unsupported encryption %q", n.ProtocolOptions.Encryption)
	}
	if n.ProtocolOptions.Obfuscation != "" && n.Protocol != node.ProtocolHysteria2 {
		return unsupportedFields([]string{"protocol_options.obfuscation"},
			"obfuscation is only mapped for hysteria2")
	}
	if n.ProtocolOptions.UpMbps < 0 || n.ProtocolOptions.DownMbps < 0 {
		return unsupportedFields([]string{"protocol_options"}, "bandwidth values must not be negative")
	}
	if n.Protocol != node.ProtocolHysteria2 && (n.ProtocolOptions.UpMbps != 0 || n.ProtocolOptions.DownMbps != 0) {
		return unsupportedFields([]string{"protocol_options"},
			"bandwidth values are only mapped for hysteria2")
	}
	if n.Protocol != node.ProtocolVMess && n.ProtocolOptions.Encryption != "" && n.ProtocolOptions.Encryption != "none" {
		return unsupportedFields([]string{"protocol_options.encryption"},
			"encryption is not mapped for %s", n.Protocol)
	}
	return nil
}

func validateHysteria2(n node.Node) error {
	if n.Security.Mode != node.SecurityTLS {
		return unsupportedFields([]string{"security.mode"}, "hysteria2 requires TLS")
	}
	if n.ProtocolOptions.Flow != "" || n.ProtocolOptions.Encryption != "" {
		return unsupportedFields([]string{"protocol_options"},
			"hysteria2 does not support flow or encryption options")
	}
	obfs := strings.ToLower(n.ProtocolOptions.Obfuscation)
	if obfs != "" {
		if obfs != "salamander" && obfs != "gecko" {
			return unsupportedFields([]string{"protocol_options.obfuscation"},
				"unsupported hysteria2 obfuscation %q", n.ProtocolOptions.Obfuscation)
		}
		if extraValue(n.ProtocolOptions.Extra, "obfs-password") == "" {
			return unsupportedFields([]string{"protocol_options.extra.obfs-password"},
				"hysteria2 obfuscation requires obfs-password")
		}
	}
	return nil
}

func validateProtocolExtras(n node.Node) error {
	allowed := map[string]bool{}
	switch n.Protocol {
	case node.ProtocolHysteria2:
		allowed["obfs-password"] = true
	case node.ProtocolShadowsocks:
		allowed["udp"] = true
	case node.ProtocolTUIC:
		allowed["congestion-controller"] = true
		allowed["udp-relay-mode"] = true
	}
	for key, value := range n.ProtocolOptions.Extra {
		normalized := strings.ToLower(strings.TrimSpace(key))
		if !allowed[normalized] {
			return unsupportedFields([]string{"protocol_options.extra." + normalized},
				"unsupported option %q for %s; refusing to drop it silently", key, n.Protocol)
		}
		if hasControl(value) {
			return unsupportedFields([]string{"protocol_options.extra." + normalized},
				"option %q contains a control character", key)
		}
	}
	if n.Protocol == node.ProtocolShadowsocks {
		if _, ok := lookupExtra(n.ProtocolOptions.Extra, "udp"); ok {
			parsed, err := strconv.ParseBool(extraValue(n.ProtocolOptions.Extra, "udp"))
			if err != nil {
				return unsupportedFields([]string{"protocol_options.extra.udp"},
					"udp must be exactly true or false")
			}
			if parsed {
				return unsupportedFields([]string{"protocol_options.extra.udp"},
					"UDP ASSOCIATE is not verified for this adapter; remove udp=true")
			}
		}
	}
	if n.Protocol == node.ProtocolHysteria2 {
		if n.ProtocolOptions.Obfuscation == "" && extraValue(n.ProtocolOptions.Extra, "obfs-password") != "" {
			return unsupportedFields([]string{"protocol_options.extra.obfs-password"},
				"obfs-password is set without obfuscation")
		}
	}
	if n.Protocol == node.ProtocolTUIC {
		if value := extraValue(n.ProtocolOptions.Extra, "congestion-controller"); value != "" {
			switch value {
			case "bbr", "cubic", "new_reno":
			default:
				return unsupportedFields([]string{"protocol_options.extra.congestion-controller"},
					"unsupported congestion controller %q", value)
			}
		}
		if value := extraValue(n.ProtocolOptions.Extra, "udp-relay-mode"); value != "" {
			switch value {
			case "native", "quic":
			default:
				return unsupportedFields([]string{"protocol_options.extra.udp-relay-mode"},
					"unsupported UDP relay mode %q", value)
			}
		}
	}
	return nil
}

func extraValue(extra map[string]string, key string) string {
	value, _ := lookupExtra(extra, key)
	return value
}

func lookupExtra(extra map[string]string, key string) (string, bool) {
	for candidate, value := range extra {
		if strings.EqualFold(strings.TrimSpace(candidate), key) {
			return value, true
		}
	}
	return "", false
}

func hasALPN(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(value, want) {
			return true
		}
	}
	return false
}

// buildProxy maps a validated plan to Mihomo proxy YAML fields.
func buildProxy(n node.Node) (map[string]any, error) {
	plan, err := planNode(n)
	if err != nil {
		return nil, err
	}
	proxy := map[string]any{
		"name":   plan.name,
		"type":   plan.kind,
		"server": plan.server,
		"port":   int(plan.port),
		"udp":    false,
	}
	switch n.Protocol {
	case node.ProtocolVLESS:
		proxy["uuid"] = plan.uuid
		applyTLS(proxy, plan, true)
		if plan.flow != "" {
			proxy["flow"] = plan.flow
		}
	case node.ProtocolVMess:
		proxy["uuid"] = plan.uuid
		proxy["alterId"] = 0
		proxy["cipher"] = "auto"
		applyTLS(proxy, plan, true)
	case node.ProtocolTrojan:
		proxy["password"] = plan.password
		applyTLS(proxy, plan, false)
	case node.ProtocolHysteria2:
		proxy["password"] = plan.password
		applyTLS(proxy, plan, false)
		if plan.obfs != "" {
			proxy["obfs"] = strings.ToLower(plan.obfs)
			proxy["obfs-password"] = extraValue(plan.extra, "obfs-password")
		}
		if plan.upMbps > 0 {
			proxy["up"] = fmt.Sprintf("%d Mbps", plan.upMbps)
		}
		if plan.downMbps > 0 {
			proxy["down"] = fmt.Sprintf("%d Mbps", plan.downMbps)
		}
	case node.ProtocolShadowsocks:
		proxy["cipher"] = strings.ToLower(plan.method)
		proxy["password"] = plan.password
		if extraValue(plan.extra, "udp") == "true" {
			return nil, unsupportedFields([]string{"protocol_options.extra.udp"},
				"UDP ASSOCIATE is not verified for this adapter; remove udp=true")
		}
	case node.ProtocolTUIC:
		proxy["uuid"] = plan.uuid
		proxy["password"] = plan.password
		applyTLS(proxy, plan, false)
		if value := extraValue(plan.extra, "congestion-controller"); value != "" {
			proxy["congestion-controller"] = value
		}
		if value := extraValue(plan.extra, "udp-relay-mode"); value != "" {
			proxy["udp-relay-mode"] = value
		}
	}
	if err := applyTransport(proxy, plan); err != nil {
		return nil, err
	}
	return proxy, nil
}

func applyTLS(proxy map[string]any, plan proxyPlan, explicit bool) {
	if explicit && plan.tls {
		proxy["tls"] = true
	}
	if plan.sni != "" {
		if plan.kind == string(node.ProtocolTrojan) || plan.kind == string(node.ProtocolHysteria2) || plan.kind == string(node.ProtocolTUIC) {
			proxy["sni"] = plan.sni
		} else {
			proxy["servername"] = plan.sni
		}
	}
	if len(plan.alpn) > 0 {
		proxy["alpn"] = append([]string(nil), plan.alpn...)
	}
	if plan.fingerprint != "" {
		if plan.kind == string(node.ProtocolVLESS) || plan.kind == string(node.ProtocolVMess) {
			proxy["client-fingerprint"] = strings.ToLower(plan.fingerprint)
		} else {
			proxy["fingerprint"] = strings.ToLower(plan.fingerprint)
		}
	}
	if plan.insecure {
		proxy["skip-cert-verify"] = true
	}
	if plan.reality != nil {
		reality := map[string]any{"public-key": plan.reality.PublicKey}
		if plan.reality.ShortID != "" {
			reality["short-id"] = plan.reality.ShortID
		}
		proxy["reality-opts"] = reality
	}
}

func applyTransport(proxy map[string]any, plan proxyPlan) error {
	if plan.network == "" {
		return nil
	}
	proxy["network"] = plan.network
	switch node.Transport(plan.network) {
	case node.TransportTCP:
		return nil
	case node.TransportWebSocket:
		options := map[string]any{}
		if plan.path != "" {
			options["path"] = plan.path
		}
		headers := headersToMap(plan.headers)
		if plan.host != "" {
			if headers == nil {
				headers = map[string]string{}
			}
			headers["Host"] = plan.host
		}
		if len(headers) > 0 {
			options["headers"] = headers
		}
		proxy["ws-opts"] = options
	case node.TransportGRPC:
		proxy["grpc-opts"] = map[string]any{"grpc-service-name": plan.service}
	case node.TransportXHTTP:
		options := map[string]any{}
		if plan.path != "" {
			options["path"] = plan.path
		}
		if plan.host != "" {
			options["host"] = plan.host
		}
		options["mode"] = plan.modeOrDefault()
		if headers := headersToMap(plan.headers); len(headers) > 0 {
			options["headers"] = headers
		}
		proxy["xhttp-opts"] = options
	default:
		return unsupportedFields([]string{"transport.type"}, "unsupported transport %q", plan.network)
	}
	return nil
}

func (p proxyPlan) modeOrDefault() string {
	if p.mode != "" {
		return p.mode
	}
	return "auto"
}

func headersToMap(headers []node.Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	result := make(map[string]string, len(headers))
	for _, header := range headers {
		result[strings.TrimSpace(header.Name)] = header.Value
	}
	return result
}
