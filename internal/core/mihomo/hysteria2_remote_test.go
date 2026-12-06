package mihomo

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/subscription/parser"
)

// TestMihomoHysteria2RemotePinnedOptIn verifies a user-provided Hysteria2
// endpoint with a certificate pin through the real adapter. It is opt-in and
// reads the URI from a private file so no credential is passed on a command
// line or embedded in the repository. It never logs the URI, credentials or the
// certificate pin.
func TestMihomoHysteria2RemotePinnedOptIn(t *testing.T) {
	path := os.Getenv("KURCL_REMOTE_HY2_URI_FILE")
	if path == "" {
		t.Skip("KURCL_REMOTE_HY2_URI_FILE is not set; skipping remote Hysteria2 interop")
	}
	binary := requirePinnedMihomo(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read private Hysteria2 URI file: %v", err)
	}
	parsed, err := parser.ParseURI(strings.TrimSpace(string(raw)), parser.DefaultOptions())
	if err != nil {
		t.Fatalf("parse Hysteria2 URI: %v", err)
	}
	if parsed.Protocol != node.ProtocolHysteria2 {
		t.Fatalf("fixture protocol = %s, want hysteria2", parsed.Protocol)
	}
	if parsed.Security.CertificateSHA256 == "" {
		t.Fatalf("fixture has no certificate pin")
	}
	if result := supportNode(parsed); !result.Supported {
		t.Fatalf("adapter does not support the supplied Hysteria2 node: %s", result.Reason)
	}
	pinned, err := node.New("remote-hy2-pinned", parsed.Connection)
	if err != nil {
		t.Fatalf("node.New(pinned): %v", err)
	}
	wrongConn := parsed.Connection
	wrongConn.Security.CertificateSHA256 = wrongPin(parsed.Security.CertificateSHA256)
	wrongPinned, err := node.New("remote-hy2-wrong-pin", wrongConn)
	if err != nil {
		t.Fatalf("node.New(wrong pin): %v", err)
	}

	runtimeDir := t.TempDir()
	coreImpl, err := New(Config{
		BinaryPath:     binary,
		RuntimeDir:     runtimeDir,
		StartTimeout:   45 * time.Second,
		StopTimeout:    10 * time.Second,
		APITimeout:     8 * time.Second,
		ProbeTimeout:   10 * time.Second,
		InitialBackoff: 200 * time.Millisecond,
		MaxBackoff:     2 * time.Second,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := coreImpl.Start(ctx, core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{pinned, wrongPinned},
		Listener:   core.ListenerConfig{Socks5Address: fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))},
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer stopCancel()
		if err := coreImpl.Stop(stopCtx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}()

	if err := coreImpl.Select(ctx, pinned.ID); err != nil {
		t.Fatalf("Select(pinned): %v", err)
	}
	logs, err := coreImpl.WatchLogs(ctx)
	if err != nil {
		t.Fatalf("WatchLogs: %v", err)
	}
	pinMismatch := make(chan struct{}, 1)
	go func() {
		for entry := range logs {
			message := strings.ToLower(entry.Message)
			if strings.Contains(message, "certificate fingerprints do not match") ||
				strings.Contains(message, "no certificate matches the pinned hash") {
				select {
				case pinMismatch <- struct{}{}:
				default:
				}
			}
		}
	}()
	targets := []struct {
		alias string
		url   string
	}{
		{"primary", "https://www.gstatic.com/generate_204"},
		{"fallback", "https://cp.cloudflare.com/generate_204"},
	}
	succeeded := 0
	for _, target := range targets {
		result, err := coreImpl.Probe(ctx, core.ProbeRequest{
			NodeID: pinned.ID, Kind: core.ProbeVPNConnect, URL: target.url,
			ExpectedStatus: 204, Timeout: 10 * time.Second, Samples: 3,
			Aggregate: core.AggregateMedian, VerifyProductionPath: true,
		})
		if err != nil {
			t.Logf("remote target=%s probe_error=%v", target.alias, err)
			continue
		}
		if result.Failure == core.ProbeFailureNone && result.StatusCode == 204 {
			succeeded++
			t.Logf("remote target=%s status=204 median_latency_ms=%d samples=%d production_socks=verified",
				target.alias, result.Latency.Milliseconds(), len(result.Samples))
		} else {
			t.Logf("remote target=%s failure=%q status=%d", target.alias, result.Failure, result.StatusCode)
		}
	}
	if succeeded == 0 {
		select {
		case <-pinMismatch:
			t.Fatalf("remote endpoint presented a certificate that does not match the supplied pinSHA256; " +
				"the pin was enforced and not stripped, so interop is blocked until the provider pin or endpoint is corrected")
		default:
		}
		t.Skip("remote Hysteria2 endpoint did not complete a pinned production request; interop unverified (network or server-side)")
	}

	// A wrong pin must not route, even though the URI may set insecure=1.
	wrongResult, err := coreImpl.Probe(ctx, core.ProbeRequest{
		NodeID: wrongPinned.ID, Kind: core.ProbePing, URL: targets[0].url,
		ExpectedStatus: 204, Timeout: 10 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	})
	if err != nil {
		t.Logf("remote wrong_pin probe_error=%v", err)
	} else if wrongResult.Failure == core.ProbeFailureNone {
		t.Fatalf("wrong certificate pin unexpectedly succeeded against the remote endpoint")
	} else {
		t.Logf("remote wrong_pin failure=%q (correct pin succeeded in the same run)", wrongResult.Failure)
	}
}
