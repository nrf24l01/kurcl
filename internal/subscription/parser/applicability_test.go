package parser

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

func vlessURIWith(query string) string {
	return "vless://11111111-2222-3333-4444-616161616161@198.51.100.70:443?" + query
}

func TestApplyTransportRejectsInapplicableParameters(t *testing.T) {
	tests := []struct {
		name  string
		query string
		field string
	}{
		{"tcp quicSecurity", "encryption=none&security=tls&type=tcp&quicSecurity=aes-128-gcm", "quicSecurity"},
		{"tcp key", "encryption=none&security=tls&type=tcp&key=secret", "key"},
		{"tcp seed", "encryption=none&security=tls&type=tcp&seed=seed-value", "seed"},
		{"ws headerType", "encryption=none&security=tls&type=ws&path=%2F&host=example.net&headerType=http", "headerType"},
		{"ws quicSecurity", "encryption=none&security=tls&type=ws&path=%2F&host=example.net&quicSecurity=x", "quicSecurity"},
		{"grpc quicSecurity", "encryption=none&security=tls&type=grpc&serviceName=svc&quicSecurity=x", "quicSecurity"},
		{"grpc seed", "encryption=none&security=tls&type=grpc&serviceName=svc&seed=x", "seed"},
		{"http headerType", "encryption=none&security=tls&type=http&path=%2F&host=example.net&headerType=http", "headerType"},
		{"h2 key", "encryption=none&security=tls&type=h2&path=%2F&host=example.net&key=secret", "key"},
		{"xhttp quicSecurity", "encryption=none&security=tls&type=xhttp&path=%2F&host=example.net&quicSecurity=x", "quicSecurity"},
		{"xhttp seed", "encryption=none&security=tls&type=xhttp&path=%2F&host=example.net&seed=x", "seed"},
		{"xhttp headerType", "encryption=none&security=tls&type=xhttp&path=%2F&host=example.net&headerType=http", "headerType"},
		{"quic seed", "encryption=none&security=tls&type=quic&quicSecurity=aes-128-gcm&key=secret&seed=x", "seed"},
		{"kcp quicSecurity", "encryption=none&security=tls&type=kcp&seed=x&quicSecurity=y", "quicSecurity"},
		{"kcp key", "encryption=none&security=tls&type=kcp&seed=x&key=y", "key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseURI(vlessURIWith(tt.query), DefaultOptions())
			if err == nil {
				t.Fatalf("ParseURI() error = nil, want %s rejection", tt.field)
			}
			if !strings.Contains(err.Error(), tt.field) {
				t.Fatalf("error = %q, want %s named", err, tt.field)
			}
		})
	}
}

func TestApplyTransportAcceptsApplicableParameters(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"tcp header none", "encryption=none&security=tls&type=tcp&headerType=none"},
		{"ws", "encryption=none&security=tls&type=ws&path=%2F&host=example.net"},
		{"grpc", "encryption=none&security=tls&type=grpc&serviceName=svc"},
		{"http", "encryption=none&security=tls&type=http&path=%2F&host=example.net"},
		{"h2", "encryption=none&security=tls&type=h2&path=%2F&host=example.net"},
		{"xhttp", "encryption=none&security=tls&type=xhttp&path=%2F&host=example.net&mode=auto"},
		{"quic", "encryption=none&security=tls&type=quic&quicSecurity=aes-128-gcm&key=secret&headerType=none"},
		{"kcp", "encryption=none&security=tls&type=kcp&seed=seed-value&headerType=none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseURI(vlessURIWith(tt.query), DefaultOptions()); err != nil {
				t.Fatalf("ParseURI() error = %v", err)
			}
		})
	}
}

func TestParseHysteria2RejectsUserPassUserinfo(t *testing.T) {
	_, err := ParseURI("hy2://user:pass@198.51.100.71:443?sni=example.net", DefaultOptions())
	if err == nil {
		t.Fatalf("ParseURI(user:pass) error = nil, want rejection")
	}
	if !strings.Contains(err.Error(), "password") {
		t.Fatalf("error = %q", err)
	}
}

func TestParseHysteria2RejectsMalformedPinSHA256(t *testing.T) {
	_, err := ParseURI("hy2://pass@198.51.100.72:443?sni=example.net&pinSHA256=deadbeef", DefaultOptions())
	if err == nil {
		t.Fatalf("ParseURI(pinSHA256) error = nil, want actionable rejection of a malformed pin")
	}
	if !strings.Contains(err.Error(), "pinSHA256") {
		t.Fatalf("error = %q, want pinSHA256 named", err)
	}
}

func TestParseHysteria2PreservesMappedAdvancedOptions(t *testing.T) {
	uri := "hy2://pass@198.51.100.72:443?sni=example.net" +
		"&obfs-min-packet-size=1&obfs-max-packet-size=2&cwnd=10&bbr-profile=bbr" +
		"&udp-mtu=1200&handshake-timeout=5&initial-stream-receive-window=3" +
		"&max-stream-receive-window=4&initial-connection-receive-window=5" +
		"&max-connection-receive-window=6"
	n, err := ParseURI(uri, DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	for _, key := range []string{
		"obfs-min-packet-size", "obfs-max-packet-size", "cwnd", "bbr-profile",
		"udp-mtu", "handshake-timeout", "initial-stream-receive-window",
		"max-stream-receive-window", "initial-connection-receive-window",
		"max-connection-receive-window",
	} {
		if n.ProtocolOptions.Extra[key] == "" {
			t.Fatalf("option %q not preserved: %+v", key, n.ProtocolOptions.Extra)
		}
	}
}

func TestParseTUICPreservesMappedOptionsAndUsesTCP(t *testing.T) {
	uri := "tuic://11111111-2222-3333-4444-626262626262:pass@198.51.100.73:443" +
		"?sni=example.net&alpn=h3&disable_sni=true&reduce_rtt=true&request_timeout=5" +
		"&max_udp_relay_packet_size=1200&fast_open=true&max_open_streams=10" +
		"&heartbeat_interval=5&disable_mtu_discovery=true&congestion_control=bbr" +
		"&udp_relay_mode=native&bbr-profile=bbr"
	n, err := ParseURI(uri, DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if n.Transport.Type != node.TransportTCP {
		t.Fatalf("TUIC transport = %q, want tcp (adapter requirement)", n.Transport.Type)
	}
	for _, key := range []string{
		"disable-sni", "reduce-rtt", "request-timeout", "max-udp-relay-packet-size",
		"fast-open", "max-open-streams", "heartbeat-interval", "disable-mtu-discovery",
		"congestion-controller", "udp-relay-mode", "bbr-profile",
	} {
		if n.ProtocolOptions.Extra[key] == "" {
			t.Fatalf("option %q not preserved: %+v", key, n.ProtocolOptions.Extra)
		}
	}
}

func TestParseClashPreservesMappedCommonOptions(t *testing.T) {
	body := []byte(`proxies:
  - name: Node
    type: vless
    server: 198.51.100.74
    port: 443
    uuid: 11111111-2222-3333-4444-636363636363
    network: tcp
    tls: true
    servername: example.net
    udp: true
    tfo: true
    mptcp: true
    ip-version: dual
    interface-name: eth0
    routing-mark: 1
    dialer-proxy: other
`)
	res, err := Parse(body, DefaultOptions())
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(res.Nodes) != 1 {
		t.Fatalf("Nodes = %+v", res.Nodes)
	}
	extra := res.Nodes[0].ProtocolOptions.Extra
	for _, key := range []string{
		"udp", "tfo", "mptcp", "ip-version", "interface-name", "routing-mark", "dialer-proxy",
	} {
		if extra[key] == "" {
			t.Fatalf("common option %q not preserved: %+v", key, extra)
		}
	}
}

func TestParseVMessUppercaseScheme(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"Upper","add":"198.51.100.75","port":"443","id":"11111111-2222-3333-4444-646464646464","aid":"0","net":"tcp","tls":"tls","sni":"example.net"}`
	uri := "VMESS://" + base64Raw([]byte(vmessJSON))
	n, err := ParseURI(uri, DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if n.Name != "Upper" {
		t.Fatalf("Name = %q", n.Name)
	}
}

func TestParseClashWithUTF8BOM(t *testing.T) {
	body := append([]byte{0xef, 0xbb, 0xbf}, []byte(`proxies:
  - name: BOM
    type: vless
    server: 198.51.100.76
    port: 443
    uuid: 11111111-2222-3333-4444-656565656565
    network: tcp
    tls: true
    servername: example.net
`)...)
	res, err := Parse(body, DefaultOptions())
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if res.Format != FormatClash || len(res.Nodes) != 1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestParseClashRejectsControlCharactersInTransportText(t *testing.T) {
	body := []byte(`proxies:
  - name: Bad
    type: vless
    server: 198.51.100.77
    port: 443
    uuid: 11111111-2222-3333-4444-666666666666
    network: ws
    tls: true
    servername: example.net
    ws-opts:
      path: "/a\u0000b"
`)
	if _, err := Parse(body, DefaultOptions()); err == nil {
		t.Fatalf("Parse() error = nil, want control-character rejection")
	}
}
