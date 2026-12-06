package mihomo

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const ssTestKeySize = 32

// startShadowsocksTestServer runs a minimal Shadowsocks AEAD TCP server using
// aes-256-gcm. It exists only to provide a deterministic local upstream for the
// real-Mihomo integration test. It does not implement UDP, plugins or 2022
// ciphers.
func startShadowsocksTestServer(t *testing.T, password string) *shadowsocksTestServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("shadowsocks Listen() error = %v", err)
	}
	server := &shadowsocksTestServer{listener: listener, password: password}
	server.wg.Add(1)
	go func() {
		defer server.wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			server.conns.Add(1)
			server.wg.Add(1)
			go func() {
				defer server.wg.Done()
				server.handle(conn)
			}()
		}
	}()
	t.Cleanup(server.Close)
	return server
}

type shadowsocksTestServer struct {
	listener net.Listener
	password string
	wg       sync.WaitGroup
	conns    atomic.Int64
}

func (s *shadowsocksTestServer) Addr() string { return s.listener.Addr().String() }

// Connections reports how many TCP connections the SS node accepted. Any
// production traffic routed through the node reaches this counter, so it can be
// used to prove nothing is routed before an explicit Select.
func (s *shadowsocksTestServer) Connections() int64 { return s.conns.Load() }

func (s *shadowsocksTestServer) Close() {
	_ = s.listener.Close()
	s.wg.Wait()
}

func (s *shadowsocksTestServer) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	clientSalt := make([]byte, ssTestKeySize)
	if _, err := io.ReadFull(conn, clientSalt); err != nil {
		return
	}
	clientAEAD, err := newSSAEAD(s.password, clientSalt)
	if err != nil {
		return
	}
	var clientCounter uint64
	first, err := readSSChunk(conn, clientAEAD, &clientCounter)
	if err != nil {
		return
	}
	target, initial, err := parseSSTarget(first)
	if err != nil {
		return
	}
	upstream, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		return
	}
	defer upstream.Close()
	if len(initial) > 0 {
		if _, err := upstream.Write(initial); err != nil {
			return
		}
	}

	serverSalt := make([]byte, ssTestKeySize)
	if _, err := rand.Read(serverSalt); err != nil {
		return
	}
	if _, err := conn.Write(serverSalt); err != nil {
		return
	}
	serverAEAD, err := newSSAEAD(s.password, serverSalt)
	if err != nil {
		return
	}
	var serverCounter uint64
	var writeMu sync.Mutex

	go func() {
		for {
			chunk, err := readSSChunk(conn, clientAEAD, &clientCounter)
			if err != nil {
				if tcp, ok := upstream.(*net.TCPConn); ok {
					_ = tcp.CloseWrite()
				}
				return
			}
			if _, err := upstream.Write(chunk); err != nil {
				return
			}
		}
	}()

	buffer := make([]byte, 0x3FFF)
	for {
		n, readErr := upstream.Read(buffer)
		if n > 0 {
			writeMu.Lock()
			err := writeSSChunk(conn, serverAEAD, &serverCounter, buffer[:n])
			writeMu.Unlock()
			if err != nil {
				return
			}
		}
		if readErr != nil {
			return
		}
	}
}

func newSSAEAD(password string, salt []byte) (cipher.AEAD, error) {
	master := evpBytesToKey([]byte(password), ssTestKeySize)
	subkey := hkdfSHA1(master, salt, []byte("ss-subkey"), ssTestKeySize)
	block, err := aes.NewCipher(subkey)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func evpBytesToKey(password []byte, keyLen int) []byte {
	var material []byte
	var previous []byte
	for len(material) < keyLen {
		hash := md5.New()
		hash.Write(previous)
		hash.Write(password)
		previous = hash.Sum(nil)
		material = append(material, previous...)
	}
	return material[:keyLen]
}

func hkdfSHA1(secret, salt, info []byte, length int) []byte {
	extract := hmac.New(sha1.New, salt)
	extract.Write(secret)
	prk := extract.Sum(nil)
	var output []byte
	var block []byte
	for counter := byte(1); len(output) < length; counter++ {
		expand := hmac.New(sha1.New, prk)
		expand.Write(block)
		expand.Write(info)
		expand.Write([]byte{counter})
		block = expand.Sum(nil)
		output = append(output, block...)
	}
	return output[:length]
}

func ssNonce(counter uint64) []byte {
	nonce := make([]byte, 12)
	binary.LittleEndian.PutUint64(nonce, counter)
	return nonce
}

func readSSChunk(reader io.Reader, aead cipher.AEAD, counter *uint64) ([]byte, error) {
	encryptedLength := make([]byte, 2+aead.Overhead())
	if _, err := io.ReadFull(reader, encryptedLength); err != nil {
		return nil, err
	}
	lengthBytes, err := aead.Open(nil, ssNonce(*counter), encryptedLength, nil)
	if err != nil {
		return nil, err
	}
	*counter = *counter + 1
	if len(lengthBytes) != 2 {
		return nil, fmt.Errorf("invalid shadowsocks length")
	}
	length := int(binary.BigEndian.Uint16(lengthBytes))
	if length <= 0 || length > 0x3FFF {
		return nil, fmt.Errorf("invalid shadowsocks payload length %d", length)
	}
	encryptedPayload := make([]byte, length+aead.Overhead())
	if _, err := io.ReadFull(reader, encryptedPayload); err != nil {
		return nil, err
	}
	payload, err := aead.Open(nil, ssNonce(*counter), encryptedPayload, nil)
	if err != nil {
		return nil, err
	}
	*counter = *counter + 1
	return payload, nil
}

func writeSSChunk(writer io.Writer, aead cipher.AEAD, counter *uint64, payload []byte) error {
	for len(payload) > 0 {
		length := len(payload)
		if length > 0x3FFF {
			length = 0x3FFF
		}
		lengthBytes := []byte{byte(length >> 8), byte(length)}
		encryptedLength := aead.Seal(nil, ssNonce(*counter), lengthBytes, nil)
		*counter = *counter + 1
		encryptedPayload := aead.Seal(nil, ssNonce(*counter), payload[:length], nil)
		*counter = *counter + 1
		if _, err := writer.Write(encryptedLength); err != nil {
			return err
		}
		if _, err := writer.Write(encryptedPayload); err != nil {
			return err
		}
		payload = payload[length:]
	}
	return nil
}

func parseSSTarget(payload []byte) (string, []byte, error) {
	if len(payload) < 1 {
		return "", nil, fmt.Errorf("empty shadowsocks address")
	}
	atyp := payload[0]
	offset := 1
	var host string
	switch atyp {
	case 0x01:
		if len(payload) < offset+4+2 {
			return "", nil, fmt.Errorf("short IPv4 address")
		}
		host = net.IP(payload[offset : offset+4]).String()
		offset += 4
	case 0x04:
		if len(payload) < offset+16+2 {
			return "", nil, fmt.Errorf("short IPv6 address")
		}
		host = net.IP(payload[offset : offset+16]).String()
		offset += 16
	case 0x03:
		if len(payload) < offset+1 {
			return "", nil, fmt.Errorf("short domain length")
		}
		hostLen := int(payload[offset])
		offset++
		if len(payload) < offset+hostLen+2 {
			return "", nil, fmt.Errorf("short domain address")
		}
		host = string(payload[offset : offset+hostLen])
		offset += hostLen
	default:
		return "", nil, fmt.Errorf("unsupported shadowsocks address type %d", atyp)
	}
	port := int(binary.BigEndian.Uint16(payload[offset : offset+2]))
	offset += 2
	return net.JoinHostPort(host, strconv.Itoa(port)), payload[offset:], nil
}

func TestShadowsocksTestServerRoundTrip(t *testing.T) {
	server := startShadowsocksTestServer(t, "test-password")
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	defer upstream.Close()
	go func() {
		conn, err := upstream.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n"))
	}()

	conn, err := net.Dial("tcp", server.Addr())
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	defer conn.Close()
	salt := make([]byte, ssTestKeySize)
	_, _ = rand.Read(salt)
	if _, err := conn.Write(salt); err != nil {
		t.Fatalf("write salt error = %v", err)
	}
	clientAEAD, err := newSSAEAD("test-password", salt)
	if err != nil {
		t.Fatalf("newSSAEAD() error = %v", err)
	}
	var counter uint64
	host, portText, _ := net.SplitHostPort(upstream.Addr().String())
	port, _ := strconv.Atoi(portText)
	header := []byte{0x01}
	header = append(header, net.ParseIP(host).To4()...)
	header = append(header, byte(port>>8), byte(port))
	request := append(header, []byte("GET / HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n")...)
	if err := writeSSChunk(conn, clientAEAD, &counter, request); err != nil {
		t.Fatalf("writeSSChunk() error = %v", err)
	}
	responseSalt := make([]byte, ssTestKeySize)
	if _, err := io.ReadFull(conn, responseSalt); err != nil {
		t.Fatalf("read response salt error = %v", err)
	}
	responseAEAD, err := newSSAEAD("test-password", responseSalt)
	if err != nil {
		t.Fatalf("newSSAEAD(response) error = %v", err)
	}
	var responseCounter uint64
	response, err := readSSChunk(conn, responseAEAD, &responseCounter)
	if err != nil {
		t.Fatalf("readSSChunk() error = %v", err)
	}
	if !strings.Contains(string(response), "204") {
		t.Fatalf("unexpected response %q", response)
	}
}
