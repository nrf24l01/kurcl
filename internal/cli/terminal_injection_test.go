package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
)

// Terminal-injection payloads seeded into untrusted daemon/subscription fields.
// Each must be neutralized in human output while the visible text survives.
var injectionPayloads = []struct {
	name  string
	value string
}{
	{"csi-color", "evil\x1b[31mRED\x1b[0m"},
	{"csi-cursor", "move\x1b[2J\x1b[Hhome"},
	{"osc8-hyperlink", "link\x1b]8;;https://evil.example\x07text\x1b]8;;\x07"},
	{"osc52-clipboard", "clip\x1b]52;c;c2VjcmV0\x07end"},
	{"dcs", "dcs\x1bP1;2|payload\x1b\\tail"},
	{"bel", "bell\x07after"},
	{"del", "del\x7fafter"},
	{"c1-csi", "c1\u009b31mRED"},
	{"c1-osc", "c1\u009d0;title\u009c"},
	{"nul", "nul\x00after"},
	{"crlf", "line1\r\nline2"},
	{"invalid-utf8", "bad\xff\xfebytes"},
	{"bidi-override", "bidi\u202eevil\u202c"},
	{"bidi-isolate", "iso\u2066evil\u2069"},
	{"zero-width", "zw\u200bsp"},
}

// rawTerminalEscape reports whether s contains a raw control introducer that a
// terminal would interpret (ESC, C0 other than newline/tab, C1, DEL), invalid
// UTF-8, or a bidirectional/format override. Newline and tab are the CLI's own
// trusted layout characters and are allowed.
func rawTerminalEscape(s string) (rune, bool) {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return r, true
		}
		if r == '\n' || r == '\t' {
			i += size
			continue
		}
		if r == 0x1b || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return r, true
		}
		switch r {
		case '\u061c', '\u200b', '\u200c', '\u200d', '\u200e', '\u200f',
			'\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
			'\u2060', '\u2066', '\u2067', '\u2068', '\u2069', '\ufeff':
			return r, true
		}
		i += size
	}
	return 0, false
}

func assertNoRawTerminalEscapes(t *testing.T, context, output string) {
	t.Helper()
	if r, found := rawTerminalEscape(output); found {
		t.Fatalf("%s: output contains raw terminal control %U: %q", context, r, output)
	}
}

func seededNodeSummary(payload string) *kurclv1.NodeSummary {
	return &kurclv1.NodeSummary{
		Id:           "node-1",
		Name:         "name-" + payload,
		Server:       "server-" + payload + ".example",
		Protocol:     kurclv1.Protocol_PROTOCOL_VLESS,
		Transport:    kurclv1.Transport_TRANSPORT_XHTTP,
		Security:     kurclv1.SecurityMode_SECURITY_MODE_TLS,
		Port:         443,
		Health:       kurclv1.HealthState_HEALTH_STATE_HEALTHY,
		HealthReason: "reason-" + payload,
		Warnings:     []string{"warn-" + payload},
		Active:       true,
		Enabled:      true,
	}
}

func TestHumanOutputNeutralizesTerminalInjection(t *testing.T) {
	for _, payload := range injectionPayloads {
		payload := payload
		t.Run(payload.name, func(t *testing.T) {
			fake := &fakeAPI{
				nodes: []*kurclv1.NodeSummary{seededNodeSummary(payload.value)},
				nodeDetail: &kurclv1.NodeDetail{
					Summary: seededNodeSummary(payload.value),
					Connection: &kurclv1.NodeConnection{
						ServerName:       "sni-" + payload.value + ".example",
						Alpn:             []string{"h2", "alpn-" + payload.value},
						Fingerprint:      "fp-" + payload.value,
						TransportHost:    "host-" + payload.value,
						TransportPath:    "path-" + payload.value,
						TransportMode:    "mode-" + payload.value,
						RealityPublicKey: "pk-" + payload.value,
						RealityShortId:   "sid-" + payload.value,
						ProtocolOptions:  []*kurclv1.KeyValue{{Key: "opt-" + payload.value, Value: "val-" + payload.value}},
					},
					Checks: []*kurclv1.HealthCheckResult{{
						NodeId:        "node-1",
						Check:         kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
						State:         kurclv1.HealthState_HEALTH_STATE_HEALTHY,
						Target:        "target-" + payload.value,
						FailureReason: "failure-" + payload.value,
					}},
				},
				snapshot: &kurclv1.GetSnapshotResponse{
					Status: &kurclv1.DaemonStatus{
						State:         kurclv1.DaemonState_DAEMON_STATE_CONNECTED,
						Socks5Address: "127.0.0.1:1080",
						ConfigPath:    "/tmp/" + payload.value + "/config.yaml",
						Core: &kurclv1.CoreStatus{
							Id:        "core-" + payload.value,
							Version:   "v-" + payload.value,
							LastError: "core-err-" + payload.value,
						},
						Selection: &kurclv1.Selection{NodeId: "node-1"},
						LastError: "daemon-err-" + payload.value,
					},
					Nodes: []*kurclv1.NodeSummary{seededNodeSummary(payload.value)},
				},
				coreStatus: &kurclv1.GetCoreStatusResponse{
					Status: &kurclv1.CoreStatus{
						Id:        "core-" + payload.value,
						Version:   "v-" + payload.value,
						LastError: "core-err-" + payload.value,
						Listeners: []*kurclv1.ListenerStatus{{
							Name:    "ln-" + payload.value,
							Network: "tcp-" + payload.value,
							Address: "addr-" + payload.value,
						}},
					},
				},
				subscriptions: []*kurclv1.Subscription{{
					Id:          "sub-1",
					Name:        "sub-name-" + payload.value,
					RedactedUrl: "https://" + payload.value + ".example",
					LastError:   "sub-err-" + payload.value,
					Enabled:     true,
				}},
				logEvents: []*kurclv1.LogEntry{{
					Level:    kurclv1.LogLevel_LOG_LEVEL_INFO,
					Source:   "src-" + payload.value,
					Message:  "msg-" + payload.value,
					Fields:   map[string]string{"k-" + payload.value: "v-" + payload.value},
					Sequence: 1,
				}},
				config: &kurclv1.GetConfigResponse{
					Yaml:     "daemon:\n  auto_connect: true\n# " + payload.value + "\n",
					Path:     "/tmp/" + payload.value + "/config.yaml",
					Warnings: []string{"cfg-warn-" + payload.value},
				},
			}

			cases := []struct {
				name string
				args []string
			}{
				{"nodes-list", []string{"nodes", "list"}},
				{"nodes-show", []string{"nodes", "show", "node-1"}},
				{"status", []string{"status"}},
				{"sub-list", []string{"sub", "list"}},
				{"logs", []string{"logs"}},
				{"config-show", []string{"config", "show"}},
				{"core-status", []string{"core", "status"}},
			}
			for _, c := range cases {
				out, errOut, code := runCommand(t, fake, c.args...)
				if code != 0 {
					t.Fatalf("%s exit=%d stderr=%q", c.name, code, errOut)
				}
				assertNoRawTerminalEscapes(t, c.name+" stdout", out)
				assertNoRawTerminalEscapes(t, c.name+" stderr", errOut)
				// Desired visible text is preserved (payload minus controls), not
				// dropped wholesale: e.g. "RED" from the CSI payload remains.
				if payload.name == "csi-color" && !strings.Contains(out, "RED") {
					t.Fatalf("%s: expected visible text RED preserved: %q", c.name, out)
				}
			}

			// Errors surfaced by the CLI (stderr) must also be sanitized.
			fake.nodeErr = &client.RPCError{
				Code:     kurclv1.ErrorCode_ERROR_CODE_INTERNAL,
				Message:  "boom " + payload.value,
				GRPCCode: 13,
			}
			_, errOut, code := runCommand(t, fake, "nodes", "show", "node-1")
			if code == 0 {
				t.Fatalf("expected non-zero exit for error payload")
			}
			assertNoRawTerminalEscapes(t, "error stderr", errOut)
		})
	}
}

// TestJSONOutputIsValidAndUnmutated proves --json remains valid, natively
// escaped JSON and does not mutate the effective values (sanitization is
// display-only for human output).
func TestJSONOutputIsValidAndUnmutated(t *testing.T) {
	payload := injectionPayloads[0].value // csi-color
	fake := &fakeAPI{
		nodes: []*kurclv1.NodeSummary{seededNodeSummary(payload)},
		snapshot: &kurclv1.GetSnapshotResponse{
			Status: &kurclv1.DaemonStatus{State: kurclv1.DaemonState_DAEMON_STATE_CONNECTED},
			Nodes:  []*kurclv1.NodeSummary{seededNodeSummary(payload)},
		},
	}

	out, errOut, code := runCommand(t, fake, "nodes", "list", "--json")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, errOut)
	}
	assertNoRawTerminalEscapes(t, "json raw bytes", out)
	if strings.ContainsRune(out, 0x1b) {
		t.Fatalf("json output contains a raw ESC byte: %q", out)
	}

	var decoded struct {
		Nodes []struct {
			Name   string `json:"name"`
			Server string `json:"server"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("json output is not valid JSON: %v\n%s", err, out)
	}
	if len(decoded.Nodes) != 1 {
		t.Fatalf("decoded nodes = %d, want 1", len(decoded.Nodes))
	}
	// The JSON must carry the ACTUAL data, unmutated, so a programmatic consumer
	// sees exactly what the daemon reported (escaped on the wire, not stripped).
	if decoded.Nodes[0].Name != "name-"+payload {
		t.Fatalf("json name mutated: got %q want %q", decoded.Nodes[0].Name, "name-"+payload)
	}
	if decoded.Nodes[0].Server != "server-"+payload+".example" {
		t.Fatalf("json server mutated: got %q", decoded.Nodes[0].Server)
	}
}

// TestSanitizeHelpers is a focused unit check of the CLI sanitizer policy.
func TestSanitizeHelpers(t *testing.T) {
	// sanitizeLine is exercised through output; here we assert the key
	// properties via a representative payload embedded in a table row.
	fake := &fakeAPI{nodes: []*kurclv1.NodeSummary{seededNodeSummary("a\x1b[31mb\x1b]8;;x\x07c")}}
	out, _, code := runCommand(t, fake, "nodes", "list")
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	assertNoRawTerminalEscapes(t, "line", out)
	// The printable characters survive as inert text (the ESC introducers are
	// dropped, leaving the payload visible but harmless).
	for _, want := range []string{"a", "b", "c"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected printable %q preserved: %q", want, out)
		}
	}
}
