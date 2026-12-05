package mihomo

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

type socksAuth struct {
	Username string
	Password string
}

// dialSOCKS5 establishes a SOCKS5 CONNECT tunnel to targetHost:targetPort.
// Hostnames are sent to the proxy (socks5h semantics) so DNS never leaks
// locally. The caller owns the returned connection.
func dialSOCKS5(ctx context.Context, proxyAddress string, auth *socksAuth, targetHost string, targetPort int) (net.Conn, error) {
	if targetPort <= 0 || targetPort > 65535 {
		return nil, fmt.Errorf("socks5: invalid target port %d", targetPort)
	}
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", proxyAddress)
	if err != nil {
		return nil, fmt.Errorf("socks5: dial proxy: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	success := false
	defer func() {
		if !success {
			stop()
			_ = conn.Close()
		}
	}()

	methods := []byte{0x00}
	if auth != nil {
		methods = []byte{0x00, 0x02}
	}
	greeting := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(greeting); err != nil {
		return nil, fmt.Errorf("socks5: greeting: %w", err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return nil, fmt.Errorf("socks5: greeting reply: %w", err)
	}
	if reply[0] != 0x05 {
		return nil, fmt.Errorf("socks5: unsupported version %d", reply[0])
	}
	switch reply[1] {
	case 0x00:
	case 0x02:
		if auth == nil {
			return nil, errors.New("socks5: proxy requires authentication")
		}
		if err := socksAuthenticate(conn, auth); err != nil {
			return nil, err
		}
	case 0xFF:
		return nil, errors.New("socks5: no acceptable authentication method")
	default:
		return nil, fmt.Errorf("socks5: unsupported auth method %d", reply[1])
	}

	request, err := socksConnectRequest(targetHost, targetPort)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(request); err != nil {
		return nil, fmt.Errorf("socks5: connect request: %w", err)
	}
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, fmt.Errorf("socks5: connect reply: %w", err)
	}
	if header[0] != 0x05 {
		return nil, fmt.Errorf("socks5: unexpected version %d", header[0])
	}
	if header[1] != 0x00 {
		return nil, &socksReplyError{code: header[1]}
	}
	if err := discardSocksAddress(conn, header[3]); err != nil {
		return nil, err
	}
	stop()
	_ = conn.SetDeadline(time.Time{})
	success = true
	return conn, nil
}

func socksAuthenticate(conn net.Conn, auth *socksAuth) error {
	if len(auth.Username) > 255 || len(auth.Password) > 255 {
		return errors.New("socks5: credentials too long")
	}
	payload := make([]byte, 0, 3+len(auth.Username)+len(auth.Password))
	payload = append(payload, 0x01, byte(len(auth.Username)))
	payload = append(payload, auth.Username...)
	payload = append(payload, byte(len(auth.Password)))
	payload = append(payload, auth.Password...)
	if _, err := conn.Write(payload); err != nil {
		return fmt.Errorf("socks5: auth request: %w", err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return fmt.Errorf("socks5: auth reply: %w", err)
	}
	if reply[1] != 0x00 {
		return errors.New("socks5: authentication rejected")
	}
	return nil
}

func socksConnectRequest(host string, port int) ([]byte, error) {
	request := []byte{0x05, 0x01, 0x00}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	switch {
	case ip == nil:
		if len(host) == 0 || len(host) > 255 {
			return nil, errors.New("socks5: invalid target host")
		}
		request = append(request, 0x03, byte(len(host)))
		request = append(request, host...)
	case ip.To4() != nil:
		request = append(request, 0x01)
		request = append(request, ip.To4()...)
	default:
		request = append(request, 0x04)
		request = append(request, ip.To16()...)
	}
	portBytes := make([]byte, 2)
	binary.BigEndian.PutUint16(portBytes, uint16(port))
	request = append(request, portBytes...)
	return request, nil
}

func discardSocksAddress(conn net.Conn, atyp byte) error {
	var length int
	switch atyp {
	case 0x01:
		length = 4
	case 0x04:
		length = 16
	case 0x03:
		size := make([]byte, 1)
		if _, err := io.ReadFull(conn, size); err != nil {
			return fmt.Errorf("socks5: read address: %w", err)
		}
		length = int(size[0])
	default:
		return fmt.Errorf("socks5: unsupported address type %d", atyp)
	}
	buf := make([]byte, length+2)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return fmt.Errorf("socks5: read address: %w", err)
	}
	return nil
}

type socksReplyError struct {
	code byte
}

func (e *socksReplyError) Error() string {
	reasons := map[byte]string{
		0x01: "general failure",
		0x02: "connection not allowed",
		0x03: "network unreachable",
		0x04: "host unreachable",
		0x05: "connection refused",
		0x06: "TTL expired",
		0x07: "command not supported",
		0x08: "address type not supported",
	}
	if reason, ok := reasons[e.code]; ok {
		return "socks5: " + reason
	}
	return "socks5: reply code " + strconv.Itoa(int(e.code))
}
