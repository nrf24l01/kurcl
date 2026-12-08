// Package parser normalizes subscription payloads into Kurcl's core-neutral
// node model. It accepts plain URI lists, base64-encoded URI lists and
// allowlisted Clash/Mihomo proxy YAML.
//
// Unknown or unsupported connectivity/security options are rejected with an
// explicit reason. Imported content is untrusted: payload size, line size,
// node count and YAML structure are bounded.
package parser

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/nrf24l01/kurcl/internal/node"
)

// Format identifies the detected subscription payload format.
type Format string

const (
	FormatURIList Format = "uri-list"
	FormatBase64  Format = "base64"
	FormatClash   Format = "clash-yaml"
)

var (
	ErrEmptyPayload      = errors.New("subscription payload is empty")
	ErrUnsupportedFormat = errors.New("unsupported subscription format")
	ErrLimitExceeded     = errors.New("subscription resource limit exceeded")
)

// Options bounds parser work.
type Options struct {
	MaxBytes     int
	MaxNodes     int
	MaxLineBytes int
}

// DefaultOptions returns conservative defaults suitable for untrusted input.
func DefaultOptions() Options {
	return Options{
		MaxBytes:     8 << 20,
		MaxNodes:     5000,
		MaxLineBytes: 64 << 10,
	}
}

func (o Options) withDefaults() Options {
	defaults := DefaultOptions()
	if o.MaxBytes <= 0 {
		o.MaxBytes = defaults.MaxBytes
	}
	if o.MaxNodes <= 0 {
		o.MaxNodes = defaults.MaxNodes
	}
	if o.MaxLineBytes <= 0 {
		o.MaxLineBytes = defaults.MaxLineBytes
	}
	return o
}

// EntryError is a sanitized per-entry rejection. It never contains the raw URI.
type EntryError struct {
	Index  int
	Scheme string
	Reason string
	// Unsupported is true when the entry was rejected because this build does
	// not implement its protocol or an option, not because it is malformed.
	Unsupported bool
}

func (e EntryError) Error() string {
	if e.Scheme != "" {
		return fmt.Sprintf("entry %d (%s): %s", e.Index, e.Scheme, e.Reason)
	}
	return fmt.Sprintf("entry %d: %s", e.Index, e.Reason)
}

// Result is a normalized, deduplicated node set plus non-fatal rejections.
type Result struct {
	Format   Format
	Nodes    []node.Node
	Rejected []EntryError
	Warnings []string
}

// Parse auto-detects and parses a subscription payload.
func Parse(body []byte, opts Options) (Result, error) {
	opts = opts.withDefaults()
	if len(body) == 0 {
		return Result{}, ErrEmptyPayload
	}
	if len(body) > opts.MaxBytes {
		return Result{}, fmt.Errorf("%w: payload exceeds %d bytes", ErrLimitExceeded, opts.MaxBytes)
	}
	trimmed := bytes.TrimSpace(body)
	trimmed = bytes.TrimPrefix(trimmed, []byte{0xef, 0xbb, 0xbf})
	if len(trimmed) == 0 {
		return Result{}, ErrEmptyPayload
	}
	if isClashDocument(trimmed) {
		return ParseClash(trimmed, opts)
	}
	if looksLikeURIList(trimmed) {
		return parseURIList(trimmed, opts, FormatURIList)
	}
	if decoded, ok := decodeBase64Payload(trimmed); ok {
		return parseEncodedPayload(decoded, opts, 1)
	}
	// A nested base64 wrapper decodes to another base64 string, which the
	// content-gated detector above rejects. Try a bounded raw decode chain.
	if result, err := parseEncodedPayload(trimmed, opts, 0); err == nil {
		return result, nil
	}
	return Result{}, fmt.Errorf("%w: expected URI list, base64 URI list or Clash proxies YAML", ErrUnsupportedFormat)
}

// maxBase64DecodeDepth bounds nested base64 wrappers. A payload is decoded at
// most twice; there is no unbounded decode loop.
const maxBase64DecodeDepth = 2

// parseEncodedPayload routes a decoded payload to the Clash or URI parser. The
// outer format is reported as base64 because that is how the source encoded it.
func parseEncodedPayload(body []byte, opts Options, depth int) (Result, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf}))
	if len(trimmed) == 0 {
		return Result{}, ErrEmptyPayload
	}
	if isClashDocument(trimmed) {
		result, err := ParseClash(trimmed, opts)
		result.Format = FormatBase64
		return result, err
	}
	if looksLikeURIList(trimmed) {
		return parseURIList(trimmed, opts, FormatBase64)
	}
	if depth >= maxBase64DecodeDepth {
		return Result{}, fmt.Errorf("%w: base64 payload does not contain a URI list or Clash proxies document", ErrUnsupportedFormat)
	}
	decoded, ok := decodeBase64Raw(trimmed)
	if !ok {
		return Result{}, fmt.Errorf("%w: base64 payload does not contain a URI list or Clash proxies document", ErrUnsupportedFormat)
	}
	return parseEncodedPayload(decoded, opts, depth+1)
}

// ParseURI parses one proxy URI into a validated node.
func ParseURI(raw string, opts Options) (node.Node, error) {
	opts = opts.withDefaults()
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if raw == "" {
		return node.Node{}, ErrEmptyPayload
	}
	if len(raw) > opts.MaxLineBytes {
		return node.Node{}, fmt.Errorf("%w: URI line exceeds %d bytes", ErrLimitExceeded, opts.MaxLineBytes)
	}
	if containsControl(raw) {
		return node.Node{}, fmt.Errorf("invalid URI: contains control characters")
	}
	parsed, err := parseURL(raw)
	if err != nil {
		return node.Node{}, fmt.Errorf("invalid URI syntax")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme == "vmess" {
		return parseVMess(raw, opts)
	}
	if scheme == "ssr" {
		return parseSSR(raw)
	}
	name := strings.TrimSpace(parsed.Fragment)
	if name == "" {
		name = parsed.Host
	}
	if name == "" {
		name = scheme
	}

	var conn node.Connection
	switch scheme {
	case "vless":
		conn, err = parseVLESS(parsed)
	case "hysteria2", "hy2":
		conn, err = parseHysteria2(parsed)
	case "trojan":
		conn, err = parseTrojan(parsed)
	case "ss":
		conn, err = parseShadowsocks(parsed)
	case "tuic":
		conn, err = parseTUIC(parsed)
	case "anytls":
		conn, err = parseAnyTLS(parsed)
	case "hysteria":
		conn, err = parseHysteria(parsed)
	case "snell":
		conn, err = parseSnell(parsed)
	case "wireguard":
		conn, err = parseWireGuardURI(parsed, false)
	case "awg":
		conn, err = parseWireGuardURI(parsed, true)
	default:
		return node.Node{}, fmt.Errorf("%w: unsupported URI scheme %q", ErrUnsupportedFeature, scheme)
	}
	if err != nil {
		return node.Node{}, fmt.Errorf("%s URI: %w", scheme, err)
	}
	n, err := node.New(name, conn)
	if err != nil {
		return node.Node{}, fmt.Errorf("%s URI: %w", scheme, err)
	}
	return n, nil
}

func parseURIList(body []byte, opts Options, format Format) (Result, error) {
	body = bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	lines := bytes.Split(body, []byte("\n"))
	result := Result{Format: format}
	seen := make(map[node.ID]struct{})
	entryCount := 0
	for i, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if len(line) > opts.MaxLineBytes {
			return Result{}, fmt.Errorf("%w: line %d exceeds %d bytes", ErrLimitExceeded, i+1, opts.MaxLineBytes)
		}
		if line[0] == '#' && !bytes.Contains(line, []byte("://")) {
			continue
		}
		entryCount++
		if entryCount > opts.MaxNodes {
			return Result{}, fmt.Errorf("%w: more than %d entries", ErrLimitExceeded, opts.MaxNodes)
		}
		n, err := ParseURI(string(line), opts)
		if err != nil {
			result.Rejected = append(result.Rejected, EntryError{
				Index:       i + 1,
				Scheme:      schemeOf(string(line)),
				Reason:      sanitizeReason(err),
				Unsupported: errors.Is(err, ErrUnsupportedFeature),
			})
			continue
		}
		if _, exists := seen[n.ID]; exists {
			result.Warnings = append(result.Warnings, fmt.Sprintf("entry %d duplicates node %s; ignored", i+1, n.ID))
			continue
		}
		seen[n.ID] = struct{}{}
		result.Nodes = append(result.Nodes, n)
	}
	if len(result.Nodes) == 0 {
		if len(result.Rejected) > 0 {
			return Result{}, fmt.Errorf("no valid nodes: %s", result.Rejected[0].Error())
		}
		return Result{}, ErrEmptyPayload
	}
	return result, nil
}

func isClashDocument(body []byte) bool {
	// Clash configs may start with unrelated top-level keys (mixed-port,
	// allow-lan, ...) before proxies. Any top-level proxies key identifies the
	// document; indented occurrences are ignored.
	for _, line := range bytes.Split(body, []byte("\n")) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] == '#' {
			continue
		}
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t' || line[0] == '-') {
			continue
		}
		text := string(trimmed)
		if strings.HasPrefix(text, "proxies:") ||
			strings.HasPrefix(text, "proxy:") ||
			strings.HasPrefix(text, "proxy-providers:") {
			return true
		}
	}
	return false
}

func looksLikeURIList(body []byte) bool {
	for _, line := range bytes.Split(body, []byte("\n")) {
		text := strings.TrimSpace(string(line))
		if strings.Contains(text, "://") {
			return true
		}
	}
	return false
}

func decodeBase64Payload(body []byte) ([]byte, bool) {
	decoded, ok := decodeBase64Raw(body)
	if !ok {
		return nil, false
	}
	trimmed := bytes.TrimSpace(decoded)
	if bytes.Contains(trimmed, []byte("://")) || isClashDocument(trimmed) {
		return trimmed, true
	}
	return nil, false
}

// decodeBase64Raw decodes base64 (standard/URL-safe, padded/raw) after removing
// ASCII whitespace. It does not inspect the content.
func decodeBase64Raw(body []byte) ([]byte, bool) {
	compact := make([]byte, 0, len(body))
	for _, b := range body {
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			compact = append(compact, b)
		}
	}
	if len(compact) == 0 {
		return nil, false
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, encoding := range encodings {
		decoded, err := encoding.DecodeString(string(compact))
		if err != nil || !utf8.Valid(decoded) {
			continue
		}
		return decoded, true
	}
	return nil, false
}

func schemeOf(raw string) string {
	raw = strings.TrimSpace(raw)
	index := strings.Index(raw, "://")
	if index <= 0 {
		return ""
	}
	return strings.ToLower(raw[:index])
}

var (
	yamlLinePattern      = regexp.MustCompile(`(?i)line\s+(\d+)`)
	backtickValuePattern = regexp.MustCompile("`[^`]*`")
)

// safeYAMLError converts a yaml.v3 error into a category and optional line
// number. It deliberately never includes the raw decoder text because YAML type
// errors echo the offending scalar, which may be a token or credential.
func safeYAMLError(err error) string {
	if err == nil {
		return ""
	}
	category := "syntax error"
	if strings.Contains(err.Error(), "cannot unmarshal") {
		category = "type error"
	}
	if match := yamlLinePattern.FindStringSubmatch(err.Error()); match != nil {
		return fmt.Sprintf("%s at line %s", category, match[1])
	}
	return category
}

func sanitizeReason(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if strings.Contains(message, "cannot unmarshal") {
		return "invalid payload value"
	}
	// yaml.v3 quotes offending scalars with backticks.
	message = backtickValuePattern.ReplaceAllString(message, "`<redacted>`")
	// Defensive: callers must never include raw URIs, but strip a leading URI
	// scheme payload if a future error accidentally embeds one.
	if index := strings.Index(message, "://"); index >= 0 {
		if start := strings.LastIndexAny(message[:index], " \t"); start >= 0 {
			message = message[:start+1] + "<redacted>"
		} else {
			message = "<redacted>"
		}
	}
	return message
}

func containsControl(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
