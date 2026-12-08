package mihomo

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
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
	case node.ProtocolShadowsocksR:
		return "ssr"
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
	if _, err := buildProxyFromPlan(n, plan); err != nil {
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
	name              string
	kind              string
	server            string
	port              uint16
	uuid              string
	password          string
	method            string
	network           string
	tls               bool
	sni               string
	alpn              []string
	clientFingerprint string
	certPin           string
	insecure          bool
	reality           *node.RealityOptions
	flow              string
	mode              string
	obfs              string
	obfsPass          string
	upMbps            int
	downMbps          int
	path              string
	host              string
	service           string
	headers           []node.Header
	extra             map[string]string
	extraProxy        map[string]any
	warnings          []string
}

var allowedFingerprints = map[string]bool{
	"chrome": true, "firefox": true, "safari": true, "ios": true,
	"android": true, "edge": true, "360": true, "qq": true,
	"random": true, "randomized": true,
}

// clientFingerprintProtocols lists proxy types whose pinned Mihomo v1.19.34
// option struct has a `client-fingerprint` field. A browser TLS identity is not
// a certificate pin; Hysteria2/TUIC have no such field, so a browser fingerprint
// there must be rejected instead of emitted as `fingerprint` (which the backend
// would treat as a certificate pin and reject).
var clientFingerprintProtocols = map[node.Protocol]bool{
	node.ProtocolVLESS:      true,
	node.ProtocolVMess:      true,
	node.ProtocolTrojan:     true,
	node.ProtocolAnyTLS:     true,
	node.ProtocolHysteria:   true,
	node.ProtocolShadowQUIC: true,
	node.ProtocolMASQUE:     true,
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

// allowedVMessCiphers mirrors the pinned sing-vmess security-type set.
var allowedVMessCiphers = map[string]bool{
	"auto": true, "none": true, "zero": true, "aes-128-cfb": true,
	"aes-128-gcm": true, "chacha20-poly1305": true,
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
	var extraProxy map[string]any
	var extraWarnings []string
	var err error
	if isExtendedProtocol(n.Protocol) {
		extraProxy, extraWarnings, err = buildExtendedExtras(n)
		if err != nil {
			return proxyPlan{}, err
		}
	} else {
		extraProxy, extraWarnings, err = buildExtraProxy(n)
		if err != nil {
			return proxyPlan{}, err
		}
		// Cross-field XHTTP constraints that the pinned backend enforces at
		// config construction (not at `-t`), so a violation would otherwise be
		// reported supported and then invalidate the entire runtime config at
		// Start/Reload. Extended protocols have no XHTTP transport.
		if err := validateXHTTPCrossFields(n, extraProxy); err != nil {
			return proxyPlan{}, err
		}
	}

	certPin, err := node.NormalizeCertificateSHA256(n.Security.CertificateSHA256)
	if err != nil {
		return proxyPlan{}, unsupportedFields([]string{"security.certificate_sha256"},
			"invalid certificate pin: %v", err)
	}
	plan := proxyPlan{
		name:              proxyName(n.ID),
		kind:              backendProxyType(n.Protocol),
		server:            n.Server,
		port:              n.Port,
		uuid:              n.Credential.UUID,
		password:          n.Credential.Password,
		method:            n.Credential.Method,
		network:           string(n.Transport.Type),
		sni:               n.Security.ServerName,
		alpn:              append([]string(nil), n.Security.ALPN...),
		clientFingerprint: n.Security.Fingerprint,
		certPin:           certPin,
		insecure:          n.Security.AllowInsecure,
		reality:           cloneReality(n.Security.Reality),
		flow:              n.ProtocolOptions.Flow,
		mode:              n.Transport.Mode,
		obfs:              n.ProtocolOptions.Obfuscation,
		upMbps:            n.ProtocolOptions.UpMbps,
		downMbps:          n.ProtocolOptions.DownMbps,
		path:              n.Transport.Path,
		host:              n.Transport.Host,
		service:           n.Transport.ServiceName,
		headers:           append([]node.Header(nil), n.Transport.Headers...),
		extra:             cloneMap(n.ProtocolOptions.Extra),
		extraProxy:        extraProxy,
		warnings:          append(n.SecurityWarnings(), extraWarnings...),
	}
	plan.tls = n.Security.Mode == node.SecurityTLS || n.Security.Mode == node.SecurityReality
	return plan, nil
}

// validateXHTTPCrossFields mirrors the pinned Mihomo v1.19.34 xhttp config
// construction checks that `mihomo -t` does NOT catch:
//   - `mode: stream-one` is rejected when download-settings is present
//     (`xhttp mode "stream-one" cannot be used with download-settings`).
//   - The download transport inherits the node TLS/REALITY settings unless
//     download-settings overrides them; a REALITY security mode with TLS
//     disabled is rejected (`xhttp download-settings: REALITY requires TLS`).
//   - The download transport uses HTTP/3 when its effective ALPN is exactly
//     `["h3"]`; that requires TLS and is incompatible with REALITY
//     (`xhttp HTTP/3 requires TLS` / `does not support REALITY`).
//
// Without these checks a single such node would make the whole rendered runtime
// config fail at Start/Reload after Supports reported it usable.
func validateXHTTPCrossFields(n node.Node, extraProxy map[string]any) error {
	options, ok := extraProxy["xhttp-opts"].(map[string]any)
	if !ok {
		return nil
	}
	rawDownload, ok := options["download-settings"]
	if !ok {
		return nil
	}
	download, ok := rawDownload.(map[string]any)
	if !ok {
		return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings"},
			"download-settings must be an object")
	}

	if n.Transport.Mode == "stream-one" {
		return unsupportedFields([]string{"transport.mode"},
			"xhttp mode \"stream-one\" cannot be used with download-settings; use auto, packet-up or stream-up")
	}

	nodeTLS := n.Security.Mode == node.SecurityTLS || n.Security.Mode == node.SecurityReality
	downloadTLS := nodeTLS
	if value, ok := download["tls"].(bool); ok {
		downloadTLS = value
	}

	securityMode := ""
	if n.Security.Mode == node.SecurityReality {
		securityMode = "REALITY"
	}
	if _, ok := download["reality-opts"]; ok {
		securityMode = "REALITY"
	}
	if securityMode != "" && !downloadTLS {
		return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.tls"},
			"xhttp download-settings: %s requires TLS; set download-settings.tls: true or remove the REALITY options",
			securityMode)
	}

	alpn := n.Security.ALPN
	if values, ok := download["alpn"].([]string); ok {
		alpn = values
	}
	if isHTTP3ALPN(alpn) {
		if !downloadTLS {
			return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.alpn"},
				"xhttp download-settings ALPN [\"h3\"] selects HTTP/3, which requires TLS")
		}
		if securityMode != "" {
			return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.alpn"},
				"xhttp download-settings ALPN [\"h3\"] selects HTTP/3, which does not support %s", securityMode)
		}
	}
	return nil
}

// isHTTP3ALPN matches the pinned backend's exact HTTP/3 selector: one ALPN
// value equal to "h3" (case-sensitive).
func isHTTP3ALPN(alpn []string) bool {
	return len(alpn) == 1 && alpn[0] == "h3"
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
		switch {
		case r < 0x20, r == 0x7f: // C0 controls and DEL
			return true
		case r >= 0x80 && r <= 0x9f: // C1 controls
			return true
		case r == 0x2028, r == 0x2029: // Unicode line/paragraph separators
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
			security.CertificateSHA256 != "" || security.Reality != nil || security.AllowInsecure {
			return unsupportedFields([]string{"security"},
				"security mode none cannot carry TLS/REALITY settings; refusing to drop them silently")
		}
	}
	if security.Fingerprint != "" {
		if !allowedFingerprints[strings.ToLower(security.Fingerprint)] {
			return unsupportedFields([]string{"security.fingerprint"},
				"unsupported client fingerprint %q", security.Fingerprint)
		}
		if !clientFingerprintProtocols[n.Protocol] {
			return unsupportedFields([]string{"security.fingerprint"},
				"browser client fingerprint is not applicable to %s; use security.certificate_sha256 for certificate pinning", n.Protocol)
		}
	}
	if security.CertificateSHA256 != "" {
		if _, err := node.NormalizeCertificateSHA256(security.CertificateSHA256); err != nil {
			return unsupportedFields([]string{"security.certificate_sha256"},
				"invalid certificate pin: %v", err)
		}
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
		// The pinned backend supports REALITY for VLESS and Trojan. AnyTLS
		// explicitly does not (mihomo docs), and the remaining types have no
		// REALITY field, so they are rejected rather than silently downgraded.
		if n.Protocol != node.ProtocolVLESS && n.Protocol != node.ProtocolTrojan {
			return unsupportedFields([]string{"security.reality"},
				"REALITY is only supported for VLESS and Trojan nodes")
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
		if n.Security.Mode != node.SecurityTLS && n.Security.Mode != node.SecurityReality {
			return unsupportedFields([]string{"security.mode"}, "trojan requires TLS or REALITY")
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
		if isExtendedProtocol(n.Protocol) {
			return validateExtendedCredentials(n)
		}
		return unsupportedFields([]string{"protocol"}, "protocol %q is not supported by the mihomo adapter", n.Protocol)
	}
	return nil
}

// extendedUsernameProtocols carry a username credential in the backend. OpenVPN
// is deliberately absent: its credentials live in OpenVPNOptions, so a
// Connection.Credential username there would be silently ignored.
var extendedUsernameProtocols = map[node.Protocol]bool{
	node.ProtocolMieru:      true,
	node.ProtocolShadowQUIC: true,
}

func validateCredentialApplicability(n node.Node) error {
	if isExtendedProtocol(n.Protocol) {
		// Only the extended types whose backend struct has a username field may
		// carry one; every other credential slot must be empty.
		if n.Credential.Username != "" && !extendedUsernameProtocols[n.Protocol] {
			return unsupportedFields([]string{"credential.username"},
				"username is not mapped for %s", n.Protocol)
		}
		switch n.Protocol {
		case node.ProtocolMieru, node.ProtocolShadowQUIC:
			// username + password only
			if n.Credential.UUID != "" || n.Credential.Method != "" {
				return unsupportedFields([]string{"credential"},
					"%s only uses a username and password", n.Protocol)
			}
		case node.ProtocolOpenVPN:
			if n.Credential.UUID != "" || n.Credential.Method != "" ||
				n.Credential.Username != "" || n.Credential.Password != "" {
				return unsupportedFields([]string{"credential"},
					"openvpn credentials live in openvpn.username/openvpn.password, not in the generic credential")
			}
		case node.ProtocolShadowsocksR:
			if n.Credential.UUID != "" {
				return unsupportedFields([]string{"credential.uuid"},
					"shadowsocksr does not use a UUID")
			}
		case node.ProtocolWireGuard, node.ProtocolMASQUE:
			// These authenticate with keys, not a password; a stray password
			// would be accepted and then ignored.
			if n.Credential.UUID != "" || n.Credential.Method != "" ||
				n.Credential.Username != "" || n.Credential.Password != "" {
				return unsupportedFields([]string{"credential"},
					"%s authenticates with keys, not a credential", n.Protocol)
			}
		default:
			if n.Credential.UUID != "" || n.Credential.Method != "" {
				return unsupportedFields([]string{"credential"},
					"%s only uses a password credential", n.Protocol)
			}
		}
		return nil
	}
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
	if isExtendedProtocol(n.Protocol) {
		// Extended types have no `network` field of their own. TCP is the neutral
		// default; mieru additionally records its UDP mode as QUIC.
		switch kind {
		case node.TransportTCP:
		case node.TransportQUIC:
			if n.Protocol != node.ProtocolMieru {
				return unsupportedFields([]string{"transport.type"},
					"%s does not support transport %q", n.Protocol, kind)
			}
		default:
			return unsupportedFields([]string{"transport.type"},
				"%s does not support transport %q", n.Protocol, kind)
		}
		if len(transport.Headers) > 0 || transport.Host != "" || transport.Path != "" ||
			transport.ServiceName != "" || transport.Mode != "" {
			return unsupportedFields([]string{"transport"},
				"%s cannot carry transport options", n.Protocol)
		}
		return nil
	}
	if n.Protocol == node.ProtocolShadowsocks || n.Protocol == node.ProtocolHysteria2 || n.Protocol == node.ProtocolTUIC {
		// TUIC is QUIC-based and the neutral parser records it as such; the
		// pinned Mihomo TUIC proxy has no `network` field, so both the neutral
		// QUIC marker and plain TCP are accepted and rendered without one.
		allowedTransport := kind == node.TransportTCP
		if n.Protocol == node.ProtocolTUIC && kind == node.TransportQUIC {
			allowedTransport = true
		}
		if !allowedTransport {
			return unsupportedFields([]string{"transport.type"},
				"%s does not support transport %q", n.Protocol, kind)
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
		// The pinned backend accepts xhttp on both VLESS and Trojan (verified
		// with mihomo -t); other protocols have no xhttp transport.
		if n.Protocol != node.ProtocolVLESS && n.Protocol != node.ProtocolTrojan {
			return unsupportedFields([]string{"transport.type"},
				"xhttp transport is only supported for VLESS and Trojan")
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
	if n.ProtocolOptions.Encryption != "" {
		switch n.Protocol {
		case node.ProtocolVMess:
			if !allowedVMessCiphers[strings.ToLower(n.ProtocolOptions.Encryption)] {
				return unsupportedFields([]string{"protocol_options.encryption"},
					"unsupported VMess cipher %q; expected auto, none, zero, aes-128-cfb, aes-128-gcm or chacha20-poly1305",
					n.ProtocolOptions.Encryption)
			}
		case node.ProtocolVLESS:
			if n.ProtocolOptions.Encryption != "none" {
				return unsupportedFields([]string{"protocol_options.encryption"},
					"unsupported VLESS encryption %q; only none is representable", n.ProtocolOptions.Encryption)
			}
		default:
			return unsupportedFields([]string{"protocol_options.encryption"},
				"encryption is not mapped for %s", n.Protocol)
		}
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

func buildExtraProxy(n node.Node) (map[string]any, []string, error) {
	out := make(map[string]any)
	var warnings []string
	extra := n.ProtocolOptions.Extra
	keys := make([]string, 0, len(extra))
	for key := range extra {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := extra[key]
		normalized := strings.ToLower(strings.TrimSpace(key))
		if hasControl(value) {
			return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
				"option %q contains a control character", key)
		}
		switch normalized {
		case "udp":
			parsed, err := parseExtraBool(value)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.udp"},
					"udp must be exactly true or false")
			}
			switch n.Protocol {
			case node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan, node.ProtocolShadowsocks:
				if parsed {
					out["udp"] = true
				}
			case node.ProtocolHysteria2, node.ProtocolTUIC:
				if !parsed {
					return nil, nil, unsupportedFields([]string{"protocol_options.extra.udp"},
						"%s always uses UDP; udp=false cannot be honored by the pinned backend", n.Protocol)
				}
			default:
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.udp"},
					"udp is not applicable to %s", n.Protocol)
			}
		case "tfo":
			parsed, err := parseExtraBool(value)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.tfo"},
					"tfo must be a boolean")
			}
			if parsed {
				out["tfo"] = true
			}
		case "udp-over-tcp":
			// Shadowsocks UDP-over-TCP. Only meaningful for SS, and only when
			// explicitly requested; other protocols must not silently accept it.
			parsed, err := parseExtraBool(value)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.udp-over-tcp"},
					"udp-over-tcp must be exactly true or false")
			}
			if n.Protocol != node.ProtocolShadowsocks {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.udp-over-tcp"},
					"udp-over-tcp is only applicable to shadowsocks, not %s", n.Protocol)
			}
			if parsed {
				out["udp-over-tcp"] = true
			}
		case "mptcp":
			parsed, err := parseExtraBool(value)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.mptcp"},
					"mptcp must be a boolean")
			}
			if parsed {
				out["mptcp"] = true
			}
		case "ip-version":
			normalizedValue := strings.ToLower(strings.TrimSpace(value))
			switch normalizedValue {
			case "dual", "ipv4", "ipv6", "ipv4-prefer", "ipv6-prefer":
				out["ip-version"] = normalizedValue
			default:
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.ip-version"},
					"unsupported ip-version %q", value)
			}
		case "interface-name":
			if strings.TrimSpace(value) == "" {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.interface-name"},
					"interface-name must not be empty")
			}
			out["interface-name"] = value
			warnings = append(warnings,
				"interface-name requires privileged SO_BINDTODEVICE; it is preserved but may fail when Kurcl runs unprivileged")
		case "routing-mark":
			number, err := parseExtraInt(value)
			if err != nil || number < 0 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.routing-mark"},
					"routing-mark must be a non-negative integer")
			}
			out["routing-mark"] = int(number)
			warnings = append(warnings,
				"routing-mark requires privileged SO_MARK; it is preserved but may fail when Kurcl runs unprivileged")
		case "dialer-proxy":
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.dialer-proxy"},
				"dialer-proxy references a provider proxy name that Kurcl never renders (generated names are k_<node-id> only); "+
					"a dangling reference would make the pinned backend reject the whole runtime config")
		case "name-cert-verify":
			switch n.Protocol {
			case node.ProtocolVLESS, node.ProtocolVMess, node.ProtocolTrojan, node.ProtocolHysteria2, node.ProtocolTUIC:
				if n.Security.Mode != node.SecurityTLS && n.Security.Mode != node.SecurityReality {
					return nil, nil, unsupportedFields([]string{"protocol_options.extra.name-cert-verify"},
						"name-cert-verify requires TLS or REALITY")
				}
				out["name-cert-verify"] = value
			default:
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.name-cert-verify"},
					"name-cert-verify is not applicable to %s", n.Protocol)
			}
		case "packetencoding":
			if n.Protocol != node.ProtocolVLESS && n.Protocol != node.ProtocolVMess {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.packetEncoding"},
					"packetEncoding is only applicable to VLESS and VMess")
			}
			switch strings.ToLower(strings.TrimSpace(value)) {
			case "xudp", "packetaddr", "packet":
				out["packet-encoding"] = strings.ToLower(strings.TrimSpace(value))
			default:
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.packetEncoding"},
					"unsupported packetEncoding %q; expected xudp, packetaddr or packet", value)
			}
		case "alterid":
			if n.Protocol != node.ProtocolVMess {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.alterId"},
					"alterId is only applicable to VMess")
			}
			number, err := parseExtraInt(value)
			if err != nil || number < 0 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.alterId"},
					"alterId must be a non-negative integer")
			}
			out["alterId"] = int(number)
		case "spx":
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.spx"},
				"spx (REALITY spider-x) is not supported by pinned Mihomo v%s; refusing to drop a connectivity/security option",
				defaultRequiredVersion)
		case "ws.max-early-data":
			if n.Transport.Type != node.TransportWebSocket {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.ws.max-early-data"},
					"ws.max-early-data is only applicable to websocket transport")
			}
			number, err := parseExtraInt(value)
			if err != nil || number < 0 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.ws.max-early-data"},
					"ws.max-early-data must be a non-negative integer")
			}
			merged, ok := out["ws-opts"].(map[string]any)
			if !ok {
				merged = make(map[string]any)
				out["ws-opts"] = merged
			}
			merged["max-early-data"] = int(number)
		case "ws.early-data-header-name":
			if n.Transport.Type != node.TransportWebSocket {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.ws.early-data-header-name"},
					"ws.early-data-header-name is only applicable to websocket transport")
			}
			if strings.TrimSpace(value) == "" {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.ws.early-data-header-name"},
					"ws.early-data-header-name must not be empty")
			}
			merged, ok := out["ws-opts"].(map[string]any)
			if !ok {
				merged = make(map[string]any)
				out["ws-opts"] = merged
			}
			merged["early-data-header-name"] = value
		case "obfs-password":
			if n.Protocol != node.ProtocolHysteria2 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.obfs-password"},
					"obfs-password is only applicable to Hysteria2")
			}
			out["obfs-password"] = value
		case "pinsha256":
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.pinSHA256"},
				"raw pinSHA256 option is not supported; map it to the typed security.certificate_sha256 field")
		case "obfs-min-packet-size", "obfs-max-packet-size", "cwnd", "udp-mtu", "handshake-timeout",
			"initial-stream-receive-window", "max-stream-receive-window",
			"initial-connection-receive-window", "max-connection-receive-window":
			if n.Protocol != node.ProtocolHysteria2 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
					"%s is only applicable to Hysteria2", key)
			}
			number, err := parseExtraInt(value)
			if err != nil || number < 0 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
					"%s must be a non-negative integer", key)
			}
			out[normalized] = int(number)
		case "bbr-profile":
			if n.Protocol != node.ProtocolHysteria2 && n.Protocol != node.ProtocolTUIC {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.bbr-profile"},
					"bbr-profile is only applicable to Hysteria2 and TUIC")
			}
			switch strings.ToLower(strings.TrimSpace(value)) {
			case "conservative", "standard", "aggressive":
				out["bbr-profile"] = strings.ToLower(strings.TrimSpace(value))
			default:
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.bbr-profile"},
					"unsupported bbr-profile %q; expected conservative, standard or aggressive", value)
			}
		case "disable-sni", "reduce-rtt", "fast-open", "disable-mtu-discovery":
			if n.Protocol != node.ProtocolTUIC {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
					"%s is only applicable to TUIC", key)
			}
			parsed, err := parseExtraBool(value)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
					"%s must be a boolean", key)
			}
			if parsed {
				out[normalized] = true
			}
		case "request-timeout", "max-udp-relay-packet-size", "max-open-streams", "heartbeat-interval":
			if n.Protocol != node.ProtocolTUIC {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
					"%s is only applicable to TUIC", key)
			}
			number, err := parseExtraInt(value)
			if err != nil || number < 0 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
					"%s must be a non-negative integer", key)
			}
			out[normalized] = int(number)
		case "udp-relay-mode":
			if n.Protocol != node.ProtocolTUIC {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.udp-relay-mode"},
					"udp-relay-mode is only applicable to TUIC")
			}
			switch value {
			case "native", "quic":
				out["udp-relay-mode"] = value
			default:
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.udp-relay-mode"},
					"unsupported UDP relay mode %q", value)
			}
		case "congestion-controller":
			if n.Protocol != node.ProtocolTUIC {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.congestion-controller"},
					"congestion-controller is only applicable to TUIC")
			}
			switch value {
			case "bbr", "cubic", "new_reno":
				out["congestion-controller"] = value
			default:
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.congestion-controller"},
					"unsupported congestion controller %q", value)
			}
		default:
			if strings.HasPrefix(normalized, "xhttp.") {
				if n.Protocol != node.ProtocolVLESS || n.Transport.Type != node.TransportXHTTP {
					return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
						"%s is only applicable to VLESS XHTTP", key)
				}
				options, optionWarnings, err := buildXHTTPExtra(normalized[len("xhttp."):], value)
				if err != nil {
					return nil, nil, err
				}
				warnings = append(warnings, optionWarnings...)
				merged, ok := out["xhttp-opts"].(map[string]any)
				if !ok {
					merged = make(map[string]any)
					out["xhttp-opts"] = merged
				}
				for optionKey, optionValue := range options {
					merged[optionKey] = optionValue
				}
				continue
			}
			return nil, nil, unsupportedFields([]string{"protocol_options.extra." + normalized},
				"unsupported option %q for %s; refusing to drop it silently", key, n.Protocol)
		}
	}
	if n.Protocol == node.ProtocolHysteria2 {
		if n.ProtocolOptions.Obfuscation == "" && extraValue(n.ProtocolOptions.Extra, "obfs-password") != "" {
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.obfs-password"},
				"obfs-password is set without obfuscation")
		}
	}
	return out, warnings, nil
}

func parseExtraBool(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	default:
		return false, fmt.Errorf("not a boolean")
	}
}

func parseExtraInt(value string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(value), 10, 64)
}

func buildXHTTPExtra(key, value string) (map[string]any, []string, error) {
	out := make(map[string]any)
	var warnings []string
	switch key {
	case "no-grpc-header", "x-padding-obfs-mode":
		parsed, err := parseExtraBool(value)
		if err != nil {
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp." + key},
				"xhttp.%s must be a boolean", key)
		}
		out[key] = parsed
	case "x-padding-bytes", "x-padding-key", "x-padding-header", "x-padding-placement",
		"x-padding-method", "uplink-http-method", "session-placement", "session-key",
		"session-table", "session-length", "seq-placement", "seq-key",
		"uplink-data-placement", "uplink-data-key", "uplink-chunk-size",
		"sc-max-each-post-bytes", "sc-min-posts-interval-ms":
		if err := validateDecodedText("protocol_options.extra.xhttp."+key, "xhttp."+key, value, maxExtraValue); err != nil {
			return nil, nil, err
		}
		out[key] = value
	case "reuse-settings":
		object, err := decodeExtraObject(value)
		if err != nil {
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.reuse-settings"},
				"xhttp.reuse-settings must be a single JSON object: %v", err)
		}
		reuse, err := buildXHTTPReuseSettings(object)
		if err != nil {
			return nil, nil, err
		}
		out["reuse-settings"] = reuse
	case "download-settings":
		object, err := decodeExtraObject(value)
		if err != nil {
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings"},
				"xhttp.download-settings must be a single JSON object: %v", err)
		}
		download, downloadWarnings, err := buildXHTTPDownloadSettings(object)
		if err != nil {
			return nil, nil, err
		}
		out["download-settings"] = download
		warnings = append(warnings, downloadWarnings...)
	default:
		return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp." + key},
			"unsupported xhttp option %q; refusing to drop it silently", key)
	}
	return out, warnings, nil
}

func decodeExtraObject(value string) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	decoded, err := decodeStrictJSONValue(decoder)
	if err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("trailing JSON data")
	}
	object, ok := decoded.(map[string]any)
	if !ok || object == nil {
		return nil, fmt.Errorf("not an object")
	}
	return object, nil
}

// decodeStrictJSONValue decodes one JSON value and rejects duplicate object
// keys at any depth. encoding/json silently keeps the last duplicate, which
// would let an ambiguous pin (for example two different `fingerprint` keys)
// collapse into one without warning.
func decodeStrictJSONValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	switch delim {
	case '{':
		object := make(map[string]any)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, fmt.Errorf("object key is not a string")
			}
			if _, exists := object[key]; exists {
				return nil, fmt.Errorf("duplicate JSON key %q", key)
			}
			item, err := decodeStrictJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			object[key] = item
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return object, nil
	case '[':
		var items []any
		for decoder.More() {
			item, err := decodeStrictJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return items, nil
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
}

func validateDecodedText(field, label, value string, max int) error {
	if strings.TrimSpace(value) == "" {
		return unsupportedFields([]string{field}, "%s must not be empty", label)
	}
	if len(value) > max {
		return unsupportedFields([]string{field}, "%s exceeds %d bytes", label, max)
	}
	if hasControl(value) {
		return unsupportedFields([]string{field}, "%s contains a control character", label)
	}
	return nil
}

func buildXHTTPReuseSettings(object map[string]any) (map[string]any, error) {
	out := make(map[string]any)
	for key, raw := range object {
		switch key {
		case "max-concurrency", "max-connections", "c-max-reuse-times",
			"h-max-request-times", "h-max-reusable-secs":
			text, err := extraScalarText(raw)
			if err != nil {
				return nil, unsupportedFields([]string{"protocol_options.extra.xhttp.reuse-settings." + key},
					"reuse-settings.%s must be a scalar", key)
			}
			if err := validateDecodedText("protocol_options.extra.xhttp.reuse-settings."+key,
				"reuse-settings."+key, text, maxExtraValue); err != nil {
				return nil, err
			}
			out[key] = text
		case "h-keep-alive-period":
			number, err := extraScalarInt(raw)
			if err != nil || number < 0 {
				return nil, unsupportedFields([]string{"protocol_options.extra.xhttp.reuse-settings." + key},
					"reuse-settings.h-keep-alive-period must be a non-negative integer")
			}
			out[key] = int(number)
		default:
			return nil, unsupportedFields([]string{"protocol_options.extra.xhttp.reuse-settings." + key},
				"unsupported reuse-settings option %q", key)
		}
	}
	return out, nil
}

func buildXHTTPDownloadSettings(object map[string]any) (map[string]any, []string, error) {
	out := make(map[string]any)
	var warnings []string
	for key, raw := range object {
		switch key {
		case "path":
			text, err := extraScalarText(raw)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.path"},
					"download-settings.path must be a scalar")
			}
			if err := validateDecodedText("protocol_options.extra.xhttp.download-settings.path",
				"download-settings.path", text, maxPathLength); err != nil {
				return nil, nil, err
			}
			if !strings.HasPrefix(text, "/") {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.path"},
					"download-settings.path must start with /")
			}
			out[key] = text
		case "host", "server", "servername", "name-cert-verify":
			text, err := extraScalarText(raw)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings." + key},
					"download-settings.%s must be a scalar", key)
			}
			if err := validateHostLike("protocol_options.extra.xhttp.download-settings."+key, text); err != nil {
				return nil, nil, err
			}
			out[key] = text
		case "client-fingerprint":
			text, err := extraScalarText(raw)
			if err != nil || !allowedFingerprints[strings.ToLower(strings.TrimSpace(text))] {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings." + key},
					"unsupported download-settings.%s %q", key, text)
			}
			out[key] = strings.ToLower(strings.TrimSpace(text))
		case "fingerprint":
			text, err := extraScalarText(raw)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.fingerprint"},
					"download-settings.fingerprint must be a scalar")
			}
			if strings.TrimSpace(text) == "" {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.fingerprint"},
					"download-settings.fingerprint is present but empty; a certificate pin must be a SHA-256 fingerprint")
			}
			pin, err := node.NormalizeCertificateSHA256(text)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.fingerprint"},
					"download-settings.fingerprint must be a SHA-256 certificate fingerprint (64 hex characters, colons optional)")
			}
			out[key] = pin
		case "port":
			number, err := extraScalarInt(raw)
			if err != nil || number <= 0 || number > 65535 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.port"},
					"download-settings.port must be 1-65535")
			}
			out[key] = int(number)
		case "tls", "skip-cert-verify":
			parsed, err := extraScalarBool(raw)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings." + key},
					"download-settings.%s must be a boolean", key)
			}
			out[key] = parsed
			if key == "skip-cert-verify" && parsed {
				warnings = append(warnings,
					"download-settings.skip-cert-verify disables TLS verification for the XHTTP download transport")
			}
		case "alpn":
			values, err := extraScalarStringList(raw)
			if err != nil || len(values) == 0 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.alpn"},
					"download-settings.alpn must be a non-empty string list")
			}
			if len(values) > maxALPNCount {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.alpn"},
					"download-settings.alpn has too many values")
			}
			for _, value := range values {
				if err := validateDecodedText("protocol_options.extra.xhttp.download-settings.alpn",
					"download-settings.alpn value", value, maxALPNLength); err != nil {
					return nil, nil, err
				}
			}
			out[key] = values
		case "headers":
			headers, err := extraScalarStringMap(raw)
			if err != nil {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.headers"},
					"download-settings.headers must be a string map")
			}
			if len(headers) > maxHeaderCount {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.headers"},
					"download-settings.headers has too many entries")
			}
			total := 0
			for name, value := range headers {
				if err := validateDecodedHeader(name, value); err != nil {
					return nil, nil, err
				}
				total += len(name) + len(value)
			}
			if total > 32*1024 {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.headers"},
					"download-settings.headers exceed the total size bound")
			}
			out[key] = headers
		case "reuse-settings":
			reuse, ok := raw.(map[string]any)
			if !ok {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.reuse-settings"},
					"download-settings.reuse-settings must be an object")
			}
			built, err := buildXHTTPReuseSettings(reuse)
			if err != nil {
				return nil, nil, err
			}
			out[key] = built
		case "reality-opts":
			reality, ok := raw.(map[string]any)
			if !ok {
				return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.reality-opts"},
					"download-settings.reality-opts must be an object")
			}
			built, err := buildDownloadRealityOptions(reality)
			if err != nil {
				return nil, nil, err
			}
			out[key] = built
		case "ech-opts", "shadow-tls-opts", "restls-opts", "jls-opts", "certificate", "private-key":
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings." + key},
				"download-settings.%s is not supported by this adapter", key)
		default:
			return nil, nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings." + key},
				"unsupported download-settings option %q", key)
		}
	}
	return out, warnings, nil
}

func validateDecodedHeader(name, value string) error {
	if strings.TrimSpace(name) == "" {
		return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.headers"},
			"download-settings header name must not be empty")
	}
	if len(name) > maxHeaderName {
		return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.headers"},
			"download-settings header name is too long")
	}
	for _, r := range name {
		if !isHeaderTokenRune(r) {
			return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.headers"},
				"download-settings header %q contains an invalid character", name)
		}
	}
	if hasControl(value) {
		return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.headers"},
			"download-settings header %q contains a control character", name)
	}
	if len(value) > maxHeaderValue {
		return unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.headers"},
			"download-settings header %q value is too long", name)
	}
	return nil
}

func buildDownloadRealityOptions(object map[string]any) (map[string]any, error) {
	out := make(map[string]any)
	for key, raw := range object {
		switch key {
		case "public-key", "short-id":
			text, err := extraScalarText(raw)
			if err != nil {
				return nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.reality-opts." + key},
					"download-settings.reality-opts.%s must be a scalar", key)
			}
			if err := validateDecodedText("protocol_options.extra.xhttp.download-settings.reality-opts."+key,
				"download-settings.reality-opts."+key, text, 256); err != nil {
				return nil, err
			}
			out[key] = text
		default:
			return nil, unsupportedFields([]string{"protocol_options.extra.xhttp.download-settings.reality-opts." + key},
				"unsupported download-settings.reality-opts option %q", key)
		}
	}
	return out, nil
}

func extraScalarText(raw any) (string, error) {
	switch typed := raw.(type) {
	case string:
		return typed, nil
	case json.Number:
		return typed.String(), nil
	case bool:
		return strconv.FormatBool(typed), nil
	default:
		return "", fmt.Errorf("not a scalar")
	}
}

func extraScalarInt(raw any) (int64, error) {
	switch typed := raw.(type) {
	case json.Number:
		return typed.Int64()
	case string:
		return strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
	default:
		return 0, fmt.Errorf("not an integer")
	}
}

func extraScalarBool(raw any) (bool, error) {
	switch typed := raw.(type) {
	case bool:
		return typed, nil
	case string:
		return parseExtraBool(typed)
	default:
		return false, fmt.Errorf("not a boolean")
	}
}

func extraScalarStringList(raw any) ([]string, error) {
	switch typed := raw.(type) {
	case []any:
		values := make([]string, 0, len(typed))
		for _, item := range typed {
			text, err := extraScalarText(item)
			if err != nil {
				return nil, err
			}
			values = append(values, text)
		}
		return values, nil
	case []string:
		return append([]string(nil), typed...), nil
	default:
		return nil, fmt.Errorf("not a string list")
	}
}

func extraScalarStringMap(raw any) (map[string]string, error) {
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("not an object")
	}
	out := make(map[string]string, len(object))
	for key, value := range object {
		text, err := extraScalarText(value)
		if err != nil {
			return nil, err
		}
		out[key] = text
	}
	return out, nil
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
	return buildProxyFromPlan(n, plan)
}

func buildProxyFromPlan(n node.Node, plan proxyPlan) (map[string]any, error) {
	proxy := map[string]any{
		"name":   plan.name,
		"type":   plan.kind,
		"server": plan.server,
		"port":   int(plan.port),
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
		cipher := "auto"
		if n.ProtocolOptions.Encryption != "" {
			cipher = strings.ToLower(n.ProtocolOptions.Encryption)
		}
		proxy["cipher"] = cipher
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
	case node.ProtocolTUIC:
		proxy["uuid"] = plan.uuid
		proxy["password"] = plan.password
		applyTLS(proxy, plan, false)
	default:
		if err := renderExtended(proxy, n, plan); err != nil {
			return nil, err
		}
	}
	if err := applyTransport(proxy, plan); err != nil {
		return nil, err
	}
	for key, value := range plan.extraProxy {
		switch key {
		case "xhttp-opts":
			extraOptions, ok := value.(map[string]any)
			if !ok {
				return nil, unsupportedFields([]string{"protocol_options.extra.xhttp-opts"},
					"xhttp options must be an object")
			}
			existing, _ := proxy["xhttp-opts"].(map[string]any)
			if existing == nil {
				existing = make(map[string]any)
			}
			for optionKey, optionValue := range extraOptions {
				existing[optionKey] = optionValue
			}
			proxy["xhttp-opts"] = existing
		case "ws-opts":
			extraOptions, ok := value.(map[string]any)
			if !ok {
				return nil, unsupportedFields([]string{"protocol_options.extra.ws-opts"},
					"websocket options must be an object")
			}
			existing, _ := proxy["ws-opts"].(map[string]any)
			if existing == nil {
				existing = make(map[string]any)
			}
			for optionKey, optionValue := range extraOptions {
				existing[optionKey] = optionValue
			}
			proxy["ws-opts"] = existing
		default:
			proxy[key] = value
		}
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
	if plan.clientFingerprint != "" {
		// Browser TLS identity only. Never a certificate pin.
		proxy["client-fingerprint"] = strings.ToLower(plan.clientFingerprint)
	}
	if plan.certPin != "" {
		// SHA-256 certificate pin. Pinned Mihomo calls this `fingerprint`.
		proxy["fingerprint"] = plan.certPin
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
	switch plan.kind {
	case "ss", "hysteria2", "tuic", "anytls", "mieru", "sudoku", "snell", "ssr",
		"hysteria", "shadowquic", "wireguard", "masque", "openvpn":
		// These Mihomo proxy types have no network field.
		return nil
	}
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
