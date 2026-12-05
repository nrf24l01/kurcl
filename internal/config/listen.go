package config

import (
	"fmt"
	"net"
	"strings"
)

// parseListenIP accepts a bare IPv4/IPv6 literal or exactly one matched pair of
// brackets around an IPv6 literal. Malformed or nested brackets are rejected;
// Address normalizes the accepted form.
func parseListenIP(raw string) (net.IP, error) {
	listen := strings.TrimSpace(raw)
	if listen == "" {
		return nil, fmt.Errorf("socks5.listen must not be empty")
	}
	host := listen
	if strings.ContainsAny(listen, "[]") {
		if len(listen) < 2 || listen[0] != '[' || listen[len(listen)-1] != ']' {
			return nil, fmt.Errorf("socks5.listen has malformed IPv6 brackets")
		}
		host = listen[1 : len(listen)-1]
		if host == "" || strings.ContainsAny(host, "[]") {
			return nil, fmt.Errorf("socks5.listen has malformed IPv6 brackets")
		}
		if !strings.Contains(host, ":") {
			return nil, fmt.Errorf("socks5.listen brackets are only valid around an IPv6 literal")
		}
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil, fmt.Errorf("socks5.listen must be a literal loopback IP address")
	}
	return ip, nil
}

func normalizeListenHost(raw string) (string, error) {
	ip, err := parseListenIP(raw)
	if err != nil {
		return "", err
	}
	return ip.String(), nil
}
