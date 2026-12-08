package mihomo

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"sort"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
)

// allocateProbeListeners assigns one private loopback listener per node. Ports
// and credentials are reused across reloads for nodes that remain present.
func (c *Core) allocateProbeListeners(nodes []node.Node, reservedPorts ...int) (map[node.ID]probeListener, error) {
	c.mu.Lock()
	existing := cloneListeners(c.listeners)
	c.mu.Unlock()

	result := make(map[node.ID]probeListener, len(nodes))
	usedPorts := make(map[int]bool, len(nodes)+len(reservedPorts))
	for _, port := range reservedPorts {
		if port > 0 {
			usedPorts[port] = true
		}
	}
	sorted := append([]node.Node(nil), nodes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, n := range sorted {
		if listener, ok := existing[n.ID]; ok {
			if _, port, err := loopbackAddress(listener.Address); err == nil && !usedPorts[port] {
				usedPorts[port] = true
				result[n.ID] = listener
				continue
			}
		}
		port, err := freeLoopbackPort(usedPorts)
		if err != nil {
			return nil, core.NewError(core.ErrorKindUnavailable, "mihomo.probeListeners", err, "allocate loopback port")
		}
		usedPorts[port] = true
		result[n.ID] = probeListener{
			Address:  fmt.Sprintf("127.0.0.1:%d", port),
			Username: "u_" + randomSecret()[:16],
			Password: randomSecret(),
		}
	}
	return result, nil
}

func freeLoopbackPort(used map[int]bool) (int, error) {
	for attempt := 0; attempt < 20; attempt++ {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		port := listener.Addr().(*net.TCPAddr).Port
		_ = listener.Close()
		if !used[port] {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free loopback port after 20 attempts")
}

// verifySOCKSListener proves the listener speaks SOCKS5 and accepts a CONNECT
// command. It intentionally ignores the CONNECT result: at startup the
// production route is REJECT, so a refusal is the expected fail-closed reply.
func verifySOCKSListenerHandshake(ctx context.Context, address string) error {
	conn, err := openSOCKSControl(ctx, address, nil)
	if err != nil {
		return err
	}
	return conn.Close()
}

func verifySOCKSListener(ctx context.Context, address string) error {
	conn, err := openSOCKSControl(ctx, address, nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	request, err := socksConnectRequest("127.0.0.1", 9)
	if err != nil {
		return err
	}
	if _, err := conn.Write(request); err != nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", err, "SOCKS CONNECT failed")
	}
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", err, "SOCKS CONNECT reply failed")
	}
	if header[0] != 0x05 {
		return core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", nil, "SOCKS reply has an invalid version")
	}
	if err := discardSocksAddress(conn, header[3]); err != nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", err, "SOCKS reply address invalid")
	}
	return nil
}

// openSOCKSControl performs SOCKS5 version negotiation and optional username/
// password authentication. It does not send a CONNECT command.
func openSOCKSControl(ctx context.Context, address string, auth *socksAuth) (net.Conn, error) {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", err, "SOCKS listener is not accepting connections")
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	methods := []byte{0x00}
	if auth != nil {
		methods = []byte{0x00, 0x02}
	}
	greeting := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(greeting); err != nil {
		_ = conn.Close()
		return nil, core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", err, "SOCKS greeting failed")
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		_ = conn.Close()
		return nil, core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", err, "SOCKS greeting reply failed")
	}
	if reply[0] != 0x05 || reply[1] == 0xFF {
		_ = conn.Close()
		return nil, core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", nil,
			fmt.Sprintf("unexpected SOCKS negotiation reply %v", reply))
	}
	if auth != nil && reply[1] != 0x02 {
		_ = conn.Close()
		return nil, core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", nil,
			"probe listener did not require authentication")
	}
	if reply[1] == 0x02 {
		if auth == nil {
			_ = conn.Close()
			return nil, core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", nil, "SOCKS listener requires authentication")
		}
		if err := socksAuthenticate(conn, auth); err != nil {
			_ = conn.Close()
			return nil, core.NewError(core.ErrorKindNotReady, "mihomo.verifySOCKS", err, "SOCKS authentication failed")
		}
	}
	return conn, nil
}

func verifyProbeListeners(ctx context.Context, listeners map[node.ID]probeListener) error {
	for id, listener := range listeners {
		conn, err := openSOCKSControl(ctx, listener.Address, &socksAuth{
			Username: listener.Username,
			Password: listener.Password,
		})
		if err != nil {
			return core.NewError(core.ErrorKindNotReady, "mihomo.verifyProbeListeners", err,
				"probe listener for node "+string(id)+" is not ready")
		}
		_ = conn.Close()
	}
	return nil
}

// secureRuntimeFiles verifies the private directory and tightens the controller
// socket and cache file. Mihomo chmods its Unix socket to 0666; the 0700 parent
// is the real boundary, and 0600 is defense in depth.
func secureRuntimeFiles(socketPath, runtimeDir string) error {
	if err := ensurePrivateDir(runtimeDir); err != nil {
		return err
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		return fmt.Errorf("chmod controller socket: %w", err)
	}
	info, err := os.Stat(socketPath)
	if err != nil {
		return fmt.Errorf("stat controller socket: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("controller path is not a socket")
	}
	cachePath := runtimeDir + "/cache.db"
	if fileExists(cachePath) {
		if err := os.Chmod(cachePath, 0o600); err != nil {
			return fmt.Errorf("chmod cache file: %w", err)
		}
	}
	return nil
}

// verifyHTTPProxyListener proves the same mixed port also speaks the HTTP proxy
// protocol. Mihomo's mixed listener multiplexes by the first byte, so this is a
// distinct claim from SOCKS5 and must be verified rather than assumed. A CONNECT
// is used because it is valid for any destination and needs no DNS.
func verifyHTTPProxyListener(ctx context.Context, address string) error {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.verifyHTTPProxy", err, "HTTP proxy listener is not accepting connections")
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	request := "CONNECT 127.0.0.1:9 HTTP/1.1\r\nHost: 127.0.0.1:9\r\nProxy-Connection: keep-alive\r\n\r\n"
	if _, err := conn.Write([]byte(request)); err != nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.verifyHTTPProxy", err, "HTTP CONNECT write failed")
	}
	// The proxy must answer with an HTTP status line. The status itself is not
	// asserted: the production route is REJECT at startup, so a 4xx/5xx refusal
	// is the expected fail-closed reply.
	buffered := make([]byte, 12)
	if _, err := io.ReadFull(conn, buffered); err != nil {
		return core.NewError(core.ErrorKindNotReady, "mihomo.verifyHTTPProxy", err, "HTTP proxy reply failed")
	}
	if !bytes.HasPrefix(buffered, []byte("HTTP/1.")) {
		return core.NewError(core.ErrorKindNotReady, "mihomo.verifyHTTPProxy", nil, "HTTP proxy reply has an invalid status line")
	}
	return nil
}
