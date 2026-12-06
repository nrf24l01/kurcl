package parser

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/Technik12345/kurcl/internal/node"
)

func parseURL(raw string) (*url.URL, error) {
	return url.Parse(raw)
}

func parseQuery(raw string) (map[string]string, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid query encoding")
	}
	out := make(map[string]string, len(values))
	for key, list := range values {
		if len(list) > 1 {
			return nil, fmt.Errorf("duplicate query parameter %q", key)
		}
		out[key] = list[0]
	}
	return out, nil
}

func rejectUnknown(query map[string]string, allowed ...string) error {
	set := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		set[key] = struct{}{}
	}
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, ok := set[key]; !ok {
			return fmt.Errorf("unsupported query parameter %q", key)
		}
	}
	return nil
}

func alias(query map[string]string, keys ...string) (string, bool, error) {
	value := ""
	found := false
	for _, key := range keys {
		current, ok := query[key]
		if !ok {
			continue
		}
		if found && current != value {
			return "", false, fmt.Errorf("conflicting query parameters %q", strings.Join(keys, "/"))
		}
		value = current
		found = true
	}
	return value, found, nil
}

func hostPort(parsed *url.URL) (string, uint16, error) {
	host := parsed.Hostname()
	if host == "" {
		return "", 0, fmt.Errorf("server host is required")
	}
	portText := parsed.Port()
	if portText == "" {
		return "", 0, fmt.Errorf("server port is required")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("server port must be between 1 and 65535")
	}
	return host, uint16(port), nil
}

func parseBool(field, raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be a boolean", field)
	}
}

func parseOptionalBool(query map[string]string, keys ...string) (bool, error) {
	value, found, err := alias(query, keys...)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	return parseBool(keys[0], value)
}

func splitALPN(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("alpn must not be empty")
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("alpn contains an empty value")
		}
		out = append(out, part)
	}
	return out, nil
}

func parseMbps(field, raw string) (int, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return 0, fmt.Errorf("%s must not be empty", field)
	}
	for _, suffix := range []string{"mbps", "mb"} {
		value = strings.TrimSpace(strings.TrimSuffix(value, suffix))
	}
	number, err := strconv.Atoi(value)
	if err != nil || number < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer Mbps value", field)
	}
	return number, nil
}

func setExtra(conn *node.Connection, key, value string) {
	if value == "" {
		return
	}
	if conn.ProtocolOptions.Extra == nil {
		conn.ProtocolOptions.Extra = make(map[string]string)
	}
	conn.ProtocolOptions.Extra[key] = value
}

func extraFromJSON(conn *node.Connection, prefix, raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%s must not be empty", prefix)
	}
	decoded, err := decodeStrictJSON(raw)
	if err != nil {
		return fmt.Errorf("%s must be a JSON object: %v", prefix, err)
	}
	object, ok := decoded.(map[string]any)
	if !ok || object == nil {
		return fmt.Errorf("%s must be a JSON object", prefix)
	}
	for key, value := range object {
		if !allowedXHTTPOption(key) {
			return fmt.Errorf("unsupported XHTTP option %q", key)
		}
		canonical := canonicalXHTTPKey(key)
		switch canonical {
		case "path", "host", "mode":
			text, ok := value.(string)
			if !ok {
				return fmt.Errorf("XHTTP option %q must be a string", key)
			}
			if canonical == "mode" {
				mode := strings.ToLower(strings.TrimSpace(text))
				switch mode {
				case "auto", "packet-up", "stream-up", "stream-one":
				default:
					return fmt.Errorf("unsupported XHTTP mode %q", mode)
				}
				text = mode
			}
			if err := setTransportField(conn, canonical, text); err != nil {
				return err
			}
		case "headers":
			headers, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("XHTTP headers must be an object")
			}
			for name, rawValue := range headers {
				text, ok := rawValue.(string)
				if !ok {
					return fmt.Errorf("XHTTP header %q must be a string", name)
				}
				if err := validateHeaderName(name); err != nil {
					return err
				}
				if err := validateHeaderValue(text); err != nil {
					return fmt.Errorf("XHTTP header %q: %w", name, err)
				}
				if strings.EqualFold(name, "Host") {
					if err := setTransportField(conn, "host", text); err != nil {
						return err
					}
					continue
				}
				conn.Transport.Headers = append(conn.Transport.Headers, node.Header{Name: name, Value: text})
			}
		default:
			encoded, err := scalarString(value)
			if err != nil {
				return fmt.Errorf("XHTTP option %q: %w", key, err)
			}
			setExtra(conn, prefix+canonical, encoded)
		}
	}
	return nil
}

// decodeStrictJSON decodes one JSON value and rejects duplicate object keys at
// any depth. encoding/json silently keeps the last duplicate, which would let an
// ambiguous pin (for example two different nested `fingerprint` keys) collapse
// into one without warning.
func decodeStrictJSON(raw string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	value, err := decodeStrictJSONValue(decoder)
	if err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("must contain one JSON value")
	}
	return value, nil
}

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

func canonicalXHTTPKey(key string) string {
	switch key {
	case "xPaddingBytes":
		return "x-padding-bytes"
	case "scMaxEachPostBytes":
		return "sc-max-each-post-bytes"
	case "scMinPostsIntervalMs":
		return "sc-min-posts-interval-ms"
	case "noGRPCHeader":
		return "no-grpc-header"
	case "downloadSettings":
		return "download-settings"
	case "reuseSettings":
		return "reuse-settings"
	default:
		return key
	}
}

func setTransportField(conn *node.Connection, field, value string) error {
	switch field {
	case "path":
		if conn.Transport.Path != "" && conn.Transport.Path != value {
			return fmt.Errorf("conflicting XHTTP path")
		}
		conn.Transport.Path = value
	case "host":
		if conn.Transport.Host != "" && conn.Transport.Host != value {
			return fmt.Errorf("conflicting XHTTP host")
		}
		conn.Transport.Host = value
	case "mode":
		if conn.Transport.Mode != "" && conn.Transport.Mode != value {
			return fmt.Errorf("conflicting XHTTP mode")
		}
		conn.Transport.Mode = value
	default:
		return fmt.Errorf("unknown transport field %q", field)
	}
	return nil
}

func scalarString(value any) (string, error) {
	switch typed := value.(type) {
	case string:
		return typed, nil
	case bool:
		return strconv.FormatBool(typed), nil
	case json.Number:
		return typed.String(), nil
	case nil:
		return "", fmt.Errorf("value must not be null")
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return "", fmt.Errorf("value is not representable")
		}
		return string(encoded), nil
	}
}

func allowedXHTTPOption(key string) bool {
	switch key {
	case "path", "host", "mode", "headers", "no-grpc-header", "x-padding-bytes",
		"x-padding-obfs-mode", "x-padding-key", "x-padding-header", "x-padding-placement",
		"x-padding-method", "uplink-http-method", "session-placement", "session-key",
		"session-table", "session-length", "seq-placement", "seq-key",
		"uplink-data-placement", "uplink-data-key", "uplink-chunk-size",
		"sc-max-each-post-bytes", "sc-min-posts-interval-ms", "reuse-settings",
		"download-settings", "xPaddingBytes", "scMaxEachPostBytes", "scMinPostsIntervalMs",
		"noGRPCHeader", "downloadSettings", "reuseSettings":
		return true
	default:
		return false
	}
}

func decodeBase64Any(raw string) ([]byte, error) {
	compact := strings.TrimSpace(raw)
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, encoding := range encodings {
		decoded, err := encoding.DecodeString(compact)
		if err == nil {
			return decoded, nil
		}
	}
	return nil, fmt.Errorf("invalid base64 payload")
}

func validateHeaderName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("header name must not be empty")
	}
	if containsControl(name) || strings.ContainsAny(name, ": \t") {
		return fmt.Errorf("header name contains invalid characters")
	}
	if len(name) > 256 {
		return fmt.Errorf("header name is too long")
	}
	return nil
}

func validateHeaderValue(value string) error {
	if containsControl(value) {
		return fmt.Errorf("header value contains control characters")
	}
	if len(value) > 8192 {
		return fmt.Errorf("header value is too long")
	}
	return nil
}
