package parser

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

func TestParseClashRejectsHysteriaHopInterval(t *testing.T) {
	body := []byte(`proxies:
  - name: Hop
    type: hysteria2
    server: 198.51.100.96
    port: 443
    password: pass
    hop-interval: 30s
`)
	_, err := Parse(body, DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil, want hop-interval rejection")
	}
	if !strings.Contains(err.Error(), "hop-interval") {
		t.Fatalf("error = %q, want hop-interval named", err)
	}
}

func TestParseVMessRejectsInapplicableFields(t *testing.T) {
	base := `{"v":"2","ps":"VMess","add":"198.51.100.97","port":"443","id":"11111111-2222-3333-4444-eeeeeeeeeeee","aid":"0","scy":"auto"`
	tests := []struct {
		name  string
		extra string
		field string
	}{
		{"ws header type", `,"net":"ws","type":"http","host":"example.net","path":"/ws"`, "type"},
		{"grpc host", `,"net":"grpc","host":"example.net","path":"svc"`, "host"},
		{"grpc header type", `,"net":"grpc","type":"http","path":"svc"`, "type"},
		{"h2 header type", `,"net":"h2","type":"http","host":"example.net","path":"/h2"`, "type"},
		{"http header type", `,"net":"http","type":"http","host":"example.net","path":"/http"`, "type"},
		{"tcp host", `,"net":"tcp","host":"example.net"`, "host"},
		{"tcp path", `,"net":"tcp","path":"/tcp"`, "path"},
		{"kcp host", `,"net":"kcp","host":"example.net","path":"seed"`, "host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uri := "vmess://" + base64Raw([]byte(base+tt.extra+"}"))
			_, err := ParseURI(uri, DefaultOptions())
			if err == nil {
				t.Fatalf("ParseURI() error = nil, want %s rejection", tt.field)
			}
			if !strings.Contains(err.Error(), tt.field) {
				t.Fatalf("error = %q, want %s named", err, tt.field)
			}
		})
	}
}

func TestParseBase64ClashDispatch(t *testing.T) {
	res := parseFixture(t, "base64_clash.txt")
	if res.Format != FormatBase64 {
		t.Fatalf("Format = %q", res.Format)
	}
	if len(res.Nodes) != 1 {
		t.Fatalf("Nodes = %d, rejected = %+v", len(res.Nodes), res.Rejected)
	}
	if res.Nodes[0].Name != "Base64 Clash" || res.Nodes[0].Server != "198.51.100.95" {
		t.Fatalf("node = %+v", res.Nodes[0].Connection)
	}
}

func TestParseNestedBase64IsBounded(t *testing.T) {
	inner := base64Raw([]byte("vless://11111111-2222-3333-4444-ffffffffffff@198.51.100.98:443?encryption=none&security=tls&type=tcp&sni=example.net#Nested"))
	res, err := Parse([]byte(base64Raw([]byte(inner))), DefaultOptions())
	if err != nil {
		t.Fatalf("Parse(nested base64) error = %v", err)
	}
	if len(res.Nodes) != 1 || res.Nodes[0].Name != "Nested" {
		t.Fatalf("result = %+v", res)
	}

	// Deeply nested base64 must fail boundedly rather than decode forever.
	deep := []byte("vless://11111111-2222-3333-4444-ffffffffffff@198.51.100.98:443?encryption=none&security=tls&type=tcp&sni=example.net#Deep")
	for i := 0; i < 6; i++ {
		deep = []byte(base64Raw(deep))
	}
	if _, err := Parse(deep, DefaultOptions()); err == nil {
		t.Fatalf("Parse(deep nested) error = nil, want bounded rejection")
	}
}

func TestParseClashRejectsConflictingServernameAndSNI(t *testing.T) {
	body := []byte(`proxies:
  - name: Conflict
    type: vless
    server: 198.51.100.99
    port: 443
    uuid: 11111111-2222-3333-4444-121212121213
    network: tcp
    tls: true
    servername: one.example.net
    sni: two.example.net
`)
	_, err := Parse(body, DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil, want conflict rejection")
	}
	if !strings.Contains(err.Error(), "servername") || !strings.Contains(err.Error(), "sni") {
		t.Fatalf("error = %q, want both fields named", err)
	}
}

func TestParseRejectsInvalidAdvancedOptionTypes(t *testing.T) {
	tests := []struct {
		name string
		uri  string
		key  string
	}{
		{"hy2 negative cwnd", "hy2://pass@198.51.100.100:443?sni=example.net&cwnd=-1", "cwnd"},
		{"hy2 nonnumeric udp-mtu", "hy2://pass@198.51.100.100:443?sni=example.net&udp-mtu=big", "udp-mtu"},
		{"tuic negative request timeout", "tuic://11111111-2222-3333-4444-131313131314:pass@198.51.100.101:443?sni=example.net&alpn=h3&request_timeout=-1", "request_timeout"},
		{"tuic invalid bool", "tuic://11111111-2222-3333-4444-131313131314:pass@198.51.100.101:443?sni=example.net&alpn=h3&fast_open=maybe", "fast_open"},
		{"tuic congestion", "tuic://11111111-2222-3333-4444-131313131314:pass@198.51.100.101:443?sni=example.net&alpn=h3&congestion_control=fast", "congestion"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseURI(tt.uri, DefaultOptions())
			if err == nil {
				t.Fatalf("ParseURI() error = nil, want type rejection")
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tt.key)) {
				t.Fatalf("error = %q, want %s named", err, tt.key)
			}
		})
	}
}

func TestParseNeutralSecurityValidation(t *testing.T) {
	vlessBase := "vless://11111111-2222-3333-4444-141414141415@198.51.100.102:443?encryption=none&sni=example.net"
	tests := []struct {
		name string
		uri  string
		ok   bool
	}{
		{"vision with tls", vlessBase + "&security=tls&type=tcp&flow=xtls-rprx-vision", true},
		{"vision without tls", vlessBase + "&security=none&type=tcp&flow=xtls-rprx-vision", false},
		{"unknown flow", vlessBase + "&security=tls&type=tcp&flow=other-flow", false},
		{"reality without pbk", vlessBase + "&security=reality&type=tcp&sid=ab12", false},
		{"reality with h3", vlessBase + "&security=reality&type=tcp&pbk=key&sid=ab12&alpn=h3", false},
		{"xhttp without tls is neutral-valid", "vless://11111111-2222-3333-4444-141414141415@198.51.100.102:443?encryption=none&security=none&type=xhttp&path=%2F&host=example.net", true},
		{"trojan without tls", "trojan://pass@198.51.100.103:443?security=none&type=tcp", false},
		{"trojan with tls", "trojan://pass@198.51.100.103:443?security=tls&type=tcp", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseURI(tt.uri, DefaultOptions())
			if tt.ok && err != nil {
				t.Fatalf("ParseURI() error = %v, want accepted neutral node", err)
			}
			if !tt.ok && err == nil {
				t.Fatalf("ParseURI() error = nil, want rejection")
			}
		})
	}
}

func TestNeutralNodeMayBeAdapterUnsupported(t *testing.T) {
	// The parser is backend-neutral: HTTP transport is valid to normalize even
	// though the current Mihomo adapter reports it INCOMPATIBLE via Supports.
	n, err := ParseURI("vless://11111111-2222-3333-4444-151515151516@198.51.100.104:443?encryption=none&security=tls&type=http&path=%2F&host=example.net&sni=example.net", DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if n.Transport.Type != node.TransportHTTP {
		t.Fatalf("transport = %q", n.Transport.Type)
	}
}
