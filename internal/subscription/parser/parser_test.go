package parser

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", name, err)
	}
	return data
}

func parseFixture(t *testing.T, name string) Result {
	t.Helper()
	res, err := Parse(fixture(t, name), DefaultOptions())
	if err != nil {
		t.Fatalf("Parse(%s) error = %v", name, err)
	}
	return res
}

func TestParseVLESSXHTTPRealityPreservesEffectiveOptions(t *testing.T) {
	res := parseFixture(t, "vless_xhttp_reality.txt")
	if res.Format != FormatURIList {
		t.Fatalf("Format = %q, want %q", res.Format, FormatURIList)
	}
	if len(res.Nodes) != 1 {
		t.Fatalf("Nodes = %d, want 1 (rejected: %+v)", len(res.Nodes), res.Rejected)
	}
	n := res.Nodes[0]
	if err := n.Validate(); err != nil {
		t.Fatalf("node.Validate() error = %v", err)
	}
	if n.Name != "Tokyo + Edge" {
		t.Fatalf("Name = %q", n.Name)
	}
	if n.Protocol != node.ProtocolVLESS {
		t.Fatalf("Protocol = %q", n.Protocol)
	}
	if n.Server != "2001:db8::1" || n.Port != 443 {
		t.Fatalf("server = %s:%d", n.Server, n.Port)
	}
	if n.Credential.UUID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("UUID = %q", n.Credential.UUID)
	}
	if n.Transport.Type != node.TransportXHTTP {
		t.Fatalf("Transport = %q", n.Transport.Type)
	}
	if n.Transport.Host != "cdn.example.net" {
		t.Fatalf("Transport.Host = %q", n.Transport.Host)
	}
	if n.Transport.Path != "/xhttp?ed=2048" {
		t.Fatalf("Transport.Path = %q", n.Transport.Path)
	}
	if n.Transport.Mode != "packet-up" {
		t.Fatalf("Transport.Mode = %q", n.Transport.Mode)
	}
	if n.Security.Mode != node.SecurityReality {
		t.Fatalf("Security.Mode = %q", n.Security.Mode)
	}
	if n.Security.ServerName != "cdn.example.net" {
		t.Fatalf("ServerName = %q", n.Security.ServerName)
	}
	if n.Security.Fingerprint != "chrome" {
		t.Fatalf("Fingerprint = %q", n.Security.Fingerprint)
	}
	if got := strings.Join(n.Security.ALPN, ","); got != "h2,http/1.1" {
		t.Fatalf("ALPN = %q", got)
	}
	if n.Security.Reality == nil || n.Security.Reality.PublicKey != "public-key" || n.Security.Reality.ShortID != "ab12" {
		t.Fatalf("Reality = %+v", n.Security.Reality)
	}
	if n.ProtocolOptions.Extra["spx"] != "/" {
		t.Fatalf("spx = %q", n.ProtocolOptions.Extra["spx"])
	}
	if n.ProtocolOptions.Extra["xhttp.x-padding-bytes"] != "100-1000" {
		t.Fatalf("xhttp.x-padding-bytes = %q", n.ProtocolOptions.Extra["xhttp.x-padding-bytes"])
	}
	if n.ProtocolOptions.Extra["xhttp.sc-max-each-post-bytes"] != "1000000" {
		t.Fatalf("xhttp.sc-max-each-post-bytes = %q", n.ProtocolOptions.Extra["xhttp.sc-max-each-post-bytes"])
	}
	if len(n.Extensions.Data) != 0 || n.Extensions.Format != "" {
		t.Fatalf("Extensions must only carry effective settings and parser must leave it empty: %+v", n.Extensions)
	}
	if len(n.Metadata.SubscriptionIDs) != 0 || n.Metadata.ImportedFrom != "" {
		t.Fatalf("parser must not invent source metadata: %+v", n.Metadata)
	}
}

func TestParseHysteria2EscapedCredentialsAndOptions(t *testing.T) {
	res := parseFixture(t, "hysteria2.txt")
	if len(res.Nodes) != 1 {
		t.Fatalf("Nodes = %d, rejected = %+v", len(res.Nodes), res.Rejected)
	}
	n := res.Nodes[0]
	if n.Name != "HY2 Node" {
		t.Fatalf("Name = %q", n.Name)
	}
	if n.Protocol != node.ProtocolHysteria2 {
		t.Fatalf("Protocol = %q", n.Protocol)
	}
	if n.Server != "2001:db8::2" || n.Port != 8443 {
		t.Fatalf("server = %s:%d", n.Server, n.Port)
	}
	if n.Credential.Password != "pa$$word" {
		t.Fatalf("Password = %q", n.Credential.Password)
	}
	if n.Security.Mode != node.SecurityTLS || n.Security.ServerName != "edge.example.net" {
		t.Fatalf("Security = %+v", n.Security)
	}
	if !n.Security.AllowInsecure {
		t.Fatalf("AllowInsecure = false, want explicit insecure provider setting")
	}
	if got := strings.Join(n.Security.ALPN, ","); got != "h3,h2" {
		t.Fatalf("ALPN = %q", got)
	}
	if n.ProtocolOptions.Obfuscation != "salamander" {
		t.Fatalf("Obfuscation = %q", n.ProtocolOptions.Obfuscation)
	}
	if n.ProtocolOptions.Extra["obfs-password"] != "obfs secret" {
		t.Fatalf("obfs-password = %q", n.ProtocolOptions.Extra["obfs-password"])
	}
	if n.ProtocolOptions.UpMbps != 100 || n.ProtocolOptions.DownMbps != 200 {
		t.Fatalf("bandwidth = %d/%d", n.ProtocolOptions.UpMbps, n.ProtocolOptions.DownMbps)
	}
	if n.ProtocolOptions.Extra["pinSHA256"] != "deadbeef" {
		t.Fatalf("pinSHA256 = %q", n.ProtocolOptions.Extra["pinSHA256"])
	}
	if !hasWarning(n.SecurityWarnings(), "verification") {
		t.Fatalf("SecurityWarnings() = %v, want insecure warning", n.SecurityWarnings())
	}
}

func TestParseBase64Variants(t *testing.T) {
	for _, name := range []string{"base64_standard.txt", "base64_urlsafe.txt"} {
		t.Run(name, func(t *testing.T) {
			res := parseFixture(t, name)
			if res.Format != FormatBase64 {
				t.Fatalf("Format = %q, want base64", res.Format)
			}
			if len(res.Nodes) != 2 {
				t.Fatalf("Nodes = %d, rejected = %+v", len(res.Nodes), res.Rejected)
			}
			if res.Nodes[0].Name != "A" || res.Nodes[1].Name != "B" {
				t.Fatalf("names = %q, %q", res.Nodes[0].Name, res.Nodes[1].Name)
			}
		})
	}
}

func TestParseClashYAMLNormalizesAllowlistedMappings(t *testing.T) {
	res := parseFixture(t, "clash.yaml")
	if res.Format != FormatClash {
		t.Fatalf("Format = %q", res.Format)
	}
	if len(res.Rejected) != 0 {
		t.Fatalf("Rejected = %+v", res.Rejected)
	}
	if len(res.Nodes) != 5 {
		t.Fatalf("Nodes = %d, want 5", len(res.Nodes))
	}
	byName := map[string]node.Node{}
	for _, n := range res.Nodes {
		if err := n.Validate(); err != nil {
			t.Fatalf("%s Validate() error = %v", n.Name, err)
		}
		byName[n.Name] = n
	}

	vless := byName["VLESS XHTTP Reality"]
	if vless.Server != "2001:db8::10" || vless.Transport.Type != node.TransportXHTTP {
		t.Fatalf("vless = %+v", vless.Connection)
	}
	if vless.Security.Mode != node.SecurityReality || vless.Security.Reality == nil || vless.Security.Reality.PublicKey != "public-key" {
		t.Fatalf("vless security = %+v", vless.Security)
	}
	if vless.ProtocolOptions.Extra["xhttp.x-padding-bytes"] != "100-1000" {
		t.Fatalf("xhttp extra = %+v", vless.ProtocolOptions.Extra)
	}
	if len(vless.Transport.Headers) != 1 || vless.Transport.Headers[0].Name != "X-Test" || vless.Transport.Headers[0].Value != "one" {
		t.Fatalf("headers = %+v", vless.Transport.Headers)
	}

	hy2 := byName["HY2 Node"]
	if hy2.Credential.Password != "pa$$word" || !hy2.Security.AllowInsecure {
		t.Fatalf("hy2 = %+v", hy2.Connection)
	}
	if hy2.ProtocolOptions.Extra["obfs-password"] != "obfs secret" {
		t.Fatalf("hy2 extra = %+v", hy2.ProtocolOptions.Extra)
	}

	ss := byName["SS Node"]
	if ss.Protocol != node.ProtocolShadowsocks || ss.Credential.Method != "aes-256-gcm" || ss.Credential.Password != "ss-password" {
		t.Fatalf("ss = %+v", ss.Connection)
	}

	trojan := byName["Trojan Node"]
	if trojan.Protocol != node.ProtocolTrojan || trojan.Transport.Type != node.TransportWebSocket || trojan.Transport.Path != "/trojan" {
		t.Fatalf("trojan = %+v", trojan.Connection)
	}

	tuic := byName["TUIC Node"]
	if tuic.Protocol != node.ProtocolTUIC || tuic.Credential.UUID == "" || tuic.Credential.Password != "tuic-password" {
		t.Fatalf("tuic = %+v", tuic.Connection)
	}
	if tuic.ProtocolOptions.Extra["congestion-controller"] != "bbr" || tuic.ProtocolOptions.Extra["udp-relay-mode"] != "native" {
		t.Fatalf("tuic extra = %+v", tuic.ProtocolOptions.Extra)
	}
}

func TestParseRejectsUnknownSecurityAffectingOptions(t *testing.T) {
	_, err := Parse(fixture(t, "unknown-param.txt"), DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil, want rejection")
	}
	if !strings.Contains(err.Error(), "magic") {
		t.Fatalf("error = %q, want unknown key named", err)
	}
	if strings.Contains(err.Error(), "vless://") {
		t.Fatalf("error leaked raw URI: %q", err)
	}
}

func TestParseRejectsMissingRealitySNI(t *testing.T) {
	_, err := Parse(fixture(t, "missing-reality-sni.txt"), DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil, want rejection")
	}
}

func TestParseMalformedAndEmptyPayloads(t *testing.T) {
	if _, err := Parse(nil, DefaultOptions()); !errors.Is(err, ErrEmptyPayload) {
		t.Fatalf("Parse(nil) error = %v, want ErrEmptyPayload", err)
	}
	if _, err := Parse([]byte("   \n\t"), DefaultOptions()); !errors.Is(err, ErrEmptyPayload) {
		t.Fatalf("Parse(whitespace) error = %v, want ErrEmptyPayload", err)
	}
	if _, err := Parse(fixture(t, "malformed.yaml"), DefaultOptions()); err == nil {
		t.Fatalf("Parse(malformed.yaml) error = nil")
	}
	if _, err := Parse([]byte("not a subscription"), DefaultOptions()); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("Parse(garbage) error = %v, want ErrUnsupportedFormat", err)
	}
}

func TestParsePartialFailureReturnsValidNodesAndRejections(t *testing.T) {
	body := strings.Join([]string{
		"vless://11111111-2222-3333-4444-888888888888@198.51.100.20:443?encryption=none&security=tls&type=tcp&sni=example.net#Good",
		"vless://11111111-2222-3333-4444-999999999999@198.51.100.21:443?encryption=none&security=tls&type=tcp&bogus=1#Bad",
	}, "\n")
	res, err := Parse([]byte(body), DefaultOptions())
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(res.Nodes) != 1 || res.Nodes[0].Name != "Good" {
		t.Fatalf("Nodes = %+v", res.Nodes)
	}
	if len(res.Rejected) != 1 || !strings.Contains(res.Rejected[0].Reason, "bogus") {
		t.Fatalf("Rejected = %+v", res.Rejected)
	}
}

func TestParseDeduplicatesCanonicalIDs(t *testing.T) {
	body := strings.Join([]string{
		"vless://11111111-2222-3333-4444-aaaaaaaaaaaa@198.51.100.30:443?encryption=none&security=tls&type=tcp&sni=example.net#First",
		"vless://11111111-2222-3333-4444-aaaaaaaaaaaa@198.51.100.30:443?encryption=none&security=tls&type=tcp&sni=example.net#Second",
	}, "\n")
	res, err := Parse([]byte(body), DefaultOptions())
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(res.Nodes) != 1 {
		t.Fatalf("Nodes = %d, want deduplicated 1", len(res.Nodes))
	}
	if res.Nodes[0].Name != "First" {
		t.Fatalf("Name = %q, want first display name", res.Nodes[0].Name)
	}
	if len(res.Warnings) == 0 {
		t.Fatalf("Warnings = nil, want duplicate warning")
	}
}

func TestParseEnforcesResourceLimits(t *testing.T) {
	body := fixture(t, "uri-list.txt")
	opts := DefaultOptions()
	opts.MaxBytes = 32
	if _, err := Parse(body, opts); err == nil {
		t.Fatalf("Parse() error = nil, want size limit error")
	}

	opts = DefaultOptions()
	opts.MaxNodes = 1
	if _, err := Parse(body, opts); err == nil {
		t.Fatalf("Parse() error = nil, want node limit error")
	}

	opts = DefaultOptions()
	opts.MaxLineBytes = 16
	if _, err := Parse(body, opts); err == nil {
		t.Fatalf("Parse() error = nil, want line limit error")
	}
}

func TestParseRejectsHeaderInjection(t *testing.T) {
	body := "vless://11111111-2222-3333-4444-bbbbbbbbbbbb@198.51.100.31:443?encryption=none&security=tls&type=xhttp&path=%2F&host=example.net%0D%0AX-Evil%3A%201#Bad"
	_, err := Parse([]byte(body), DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil, want header injection rejection")
	}
}

func TestParseClashRejectsUnknownProxyKey(t *testing.T) {
	body := []byte(`proxies:
  - name: Bad
    type: vless
    server: 198.51.100.40
    port: 443
    uuid: 11111111-2222-3333-4444-cccccccccccc
    network: tcp
    tls: true
    security-mode: reality
`)
	_, err := Parse(body, DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil, want unknown key rejection")
	}
	if !strings.Contains(err.Error(), "security-mode") {
		t.Fatalf("error = %q, want unknown key named", err)
	}
}

func TestParseClashRejectsUnknownXHTTPOption(t *testing.T) {
	body := []byte(`proxies:
  - name: Bad XHTTP
    type: vless
    server: 198.51.100.42
    port: 443
    uuid: 11111111-2222-3333-4444-eeeeeeeeeeee
    network: xhttp
    tls: true
    servername: example.net
    xhttp-opts:
      path: /x
      silently-dropped-option: true
`)
	_, err := Parse(body, DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil, want unknown XHTTP option rejection")
	}
	if !strings.Contains(err.Error(), "silently-dropped-option") {
		t.Fatalf("error = %q", err)
	}
}

func TestParseClashRejectsPortHopping(t *testing.T) {
	body := []byte(`proxies:
  - name: Hop
    type: hysteria2
    server: 198.51.100.43
    port: 443
    password: pass
    ports: 443-8443
`)
	_, err := Parse(body, DefaultOptions())
	if err == nil {
		t.Fatalf("Parse() error = nil, want port-hopping rejection")
	}
}

func TestParseClashRejectsDuplicateKeys(t *testing.T) {
	body := []byte(`proxies:
  - name: Dup
    type: vless
    type: trojan
    server: 198.51.100.41
    port: 443
    uuid: 11111111-2222-3333-4444-dddddddddddd
    network: tcp
    tls: true
`)
	if _, err := Parse(body, DefaultOptions()); err == nil {
		t.Fatalf("Parse() error = nil, want duplicate key rejection")
	}
}

func TestParseClashWithLeadingUnrelatedKeys(t *testing.T) {
	body := []byte(`mixed-port: 7890
allow-lan: false
proxies:
  - name: Legacy SS
    type: ss
    server: 198.51.100.60
    port: 8388
    cipher: aes-256-gcm
    password: legacy-pass
`)
	res, err := Parse(body, DefaultOptions())
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if res.Format != FormatClash || len(res.Nodes) != 1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestParseLegacyShadowsocksBase64URI(t *testing.T) {
	raw := base64Raw([]byte("aes-256-gcm:legacy-pass@198.51.100.61:8388"))
	n, err := ParseURI("ss://"+raw+"#Legacy", DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if n.Protocol != node.ProtocolShadowsocks || n.Server != "198.51.100.61" || n.Port != 8388 {
		t.Fatalf("node = %+v", n.Connection)
	}
	if n.Credential.Method != "aes-256-gcm" || n.Credential.Password != "legacy-pass" {
		t.Fatalf("credentials = %+v", n.Credential)
	}
	if n.Name != "Legacy" {
		t.Fatalf("name = %q", n.Name)
	}
}

func TestParseVMessTrojanShadowsocksTUIC(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"VMess","add":"198.51.100.50","port":"443","id":"11111111-2222-3333-4444-eeeeeeeeeeee","aid":"0","scy":"auto","net":"ws","type":"none","host":"example.net","path":"/vmess","tls":"tls","sni":"example.net"}`
	vmessURI := "vmess://" + base64Raw([]byte(vmessJSON))
	trojanURI := "trojan://trojan-pass@198.51.100.51:443?security=tls&type=grpc&serviceName=svc&sni=example.net#Trojan"
	ssURI := "ss://" + base64Raw([]byte("aes-256-gcm:ss-pass")) + "@198.51.100.52:8388#SS"
	tuicURI := "tuic://11111111-2222-3333-4444-ffffffffffff:tuic-pass@198.51.100.53:443?sni=example.net&alpn=h3&congestion_control=bbr&udp_relay_mode=native#TUIC"

	for _, tc := range []struct {
		name string
		uri  string
		want node.Protocol
	}{
		{"vmess", vmessURI, node.ProtocolVMess},
		{"trojan", trojanURI, node.ProtocolTrojan},
		{"shadowsocks", ssURI, node.ProtocolShadowsocks},
		{"tuic", tuicURI, node.ProtocolTUIC},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, err := ParseURI(tc.uri, DefaultOptions())
			if err != nil {
				t.Fatalf("ParseURI() error = %v", err)
			}
			if n.Protocol != tc.want {
				t.Fatalf("Protocol = %q, want %q", n.Protocol, tc.want)
			}
			if err := n.Validate(); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestParseURIIPv6AndEscaping(t *testing.T) {
	uri := "trojan://p%40ss%3Aword@[2001:db8::99]:443?security=tls&sni=example.net&type=tcp&alpn=h2%2Chttp%2F1.1#Name%20%26%20More"
	n, err := ParseURI(uri, DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI() error = %v", err)
	}
	if n.Server != "2001:db8::99" || n.Port != 443 {
		t.Fatalf("server = %s:%d", n.Server, n.Port)
	}
	if n.Credential.Password != "p@ss:word" {
		t.Fatalf("password = %q", n.Credential.Password)
	}
	if n.Name != "Name & More" {
		t.Fatalf("name = %q", n.Name)
	}
	if got := strings.Join(n.Security.ALPN, ","); got != "h2,http/1.1" {
		t.Fatalf("ALPN = %q", got)
	}
}

func base64Raw(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func hasWarning(warnings []string, substr string) bool {
	for _, w := range warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}
