package parser

import (
	"errors"
	"testing"

	"github.com/nrf24l01/kurcl/internal/node"
)

// Share links produced by Hiddify and compatible panels carry a client-side
// "hiddify" marker. It has no protocol or security meaning, so it must not make
// an otherwise valid node unimportable, and it must not leak into extras.
func TestBenignHiddifyParameterIsIgnored(t *testing.T) {
	rows := []struct {
		name string
		uri  string
		want node.Protocol
	}{
		{
			name: "vless",
			uri:  "vless://11111111-1111-4111-8111-111111111111@198.51.100.10:443?encryption=none&security=tls&type=tcp&sni=example.net&hiddify=1#Node",
			want: node.ProtocolVLESS,
		},
		{
			name: "vless reality",
			uri:  "vless://11111111-1111-4111-8111-111111111111@198.51.100.10:443?encryption=none&security=reality&type=tcp&sni=example.net&pbk=public-key&sid=ab12&hiddify=1#Node",
			want: node.ProtocolVLESS,
		},
		{
			name: "trojan",
			uri:  "trojan://secret@198.51.100.10:443?security=tls&type=tcp&sni=example.net&hiddify=1#Node",
			want: node.ProtocolTrojan,
		},
		{
			name: "shadowsocks",
			uri:  "ss://YWVzLTI1Ni1nY206cGFzcw==@198.51.100.10:8388?hiddify=1#Node",
			want: node.ProtocolShadowsocks,
		},
		{
			name: "tuic",
			uri:  "tuic://11111111-2222-3333-4444-131313131314:pass@198.51.100.10:443?sni=example.net&alpn=h3&hiddify=1#Node",
			want: node.ProtocolTUIC,
		},
		{
			name: "hysteria2",
			uri:  "hy2://secret@198.51.100.10:443?sni=example.net&hiddify=1#Node",
			want: node.ProtocolHysteria2,
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			n, err := ParseURI(row.uri, Options{})
			if err != nil {
				t.Fatalf("ParseURI() error = %v", err)
			}
			if n.Protocol != row.want {
				t.Fatalf("protocol = %q, want %q", n.Protocol, row.want)
			}
			for key := range n.ProtocolOptions.Extra {
				if key == "hiddify" {
					t.Fatalf("hiddify leaked into protocol extras: %+v", n.ProtocolOptions.Extra)
				}
			}
		})
	}
}

// The benign list is narrow: any other unknown parameter is still rejected so a
// real option is never silently dropped.
func TestUnknownQueryParameterStillRejected(t *testing.T) {
	uri := "vless://11111111-1111-4111-8111-111111111111@198.51.100.10:443?encryption=none&security=tls&type=tcp&sni=example.net&pcs=abcdef123456#Node"
	if _, err := ParseURI(uri, Options{}); err == nil {
		t.Fatal("ParseURI() accepted an unknown parameter")
	}
}

func TestBenignParameterDoesNotMaskDuplicateCheck(t *testing.T) {
	uri := "trojan://secret@198.51.100.10:443?security=tls&type=tcp&sni=example.net&hiddify=1&hiddify=1#Node"
	if _, err := ParseURI(uri, Options{}); err == nil {
		t.Fatal("duplicate benign parameter must still be rejected as a malformed link")
	}
}

// Hiddify-style share links encode a SHA-256 certificate pin as "pcs" and
// Shadowsocks UDP-over-TCP as "uot"; both are representable and must map to the
// dedicated fields instead of being rejected.
func TestPcsAndUotAreMapped(t *testing.T) {
	pin := "cdc7cc3a1b7a4c1d9e2f3a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f"
	vless, err := ParseURI("vless://11111111-1111-4111-8111-111111111111@198.51.100.10:443?encryption=none&security=tls&type=tcp&sni=example.net&pcs="+pin+"#Node", Options{})
	if err != nil {
		t.Fatalf("vless pcs error = %v", err)
	}
	if vless.Security.CertificateSHA256 != pin {
		t.Fatalf("vless pin = %q", vless.Security.CertificateSHA256)
	}
	trojan, err := ParseURI("trojan://secret@198.51.100.10:443?security=tls&type=tcp&sni=example.net&pcs="+pin+"#Node", Options{})
	if err != nil {
		t.Fatalf("trojan pcs error = %v", err)
	}
	if trojan.Security.CertificateSHA256 != pin {
		t.Fatalf("trojan pin = %q", trojan.Security.CertificateSHA256)
	}
	ss, err := ParseURI("ss://YWVzLTI1Ni1nY206cGFzcw==@198.51.100.10:8388?uot=true#Node", Options{})
	if err != nil {
		t.Fatalf("ss uot error = %v", err)
	}
	if got := ss.ProtocolOptions.Extra["udp-over-tcp"]; got != "true" {
		t.Fatalf("udp-over-tcp = %q", got)
	}
}

// An unsupported protocol is reported as an unsupported feature, not as a
// malformed payload, so a mixed subscription can still import its valid nodes.
func TestUnsupportedSchemeIsTyped(t *testing.T) {
	_, err := ParseURI("naive+https://user:pass@198.51.100.10:443#N", Options{})
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, ErrUnsupportedFeature) {
		t.Fatalf("error = %v, want ErrUnsupportedFeature", err)
	}
}
