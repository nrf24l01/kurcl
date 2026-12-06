package integration

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/pkg/client"
)

func recvTraffic(t *testing.T, stream client.Stream[*kurclv1.TrafficSample], timeout time.Duration) *kurclv1.TrafficSample {
	t.Helper()
	type result struct {
		sample *kurclv1.TrafficSample
		err    error
	}
	done := make(chan result, 1)
	go func() {
		sample, err := stream.Recv()
		done <- result{sample: sample, err: err}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("Recv() error = %v", res.err)
		}
		return res.sample
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for a traffic sample")
		return nil
	}
}

// TestTrafficMonitorPreservesDeltasEndToEnd proves the real daemon monitor
// adapter (app -> daemon -> core -> gRPC -> client) forwards per-sample byte
// deltas unchanged. Two emitted samples of 100/200 then 50/120 must arrive as
// exactly those deltas, not cumulative 100/200 then 150/320, so the TUI can
// derive a meaningful rate. No mock values are used in the production path; the
// test-only fake core is the backend.
func TestTrafficMonitorPreservesDeltasEndToEnd(t *testing.T) {
	backend := fake.New(fake.Config{ID: "fake", Version: "fake-1"})
	cfg := config.Default()
	cfg.Core.Type = "fake"
	paths := tempPaths(t)
	_, cl := startAt(t, cfg, paths, backend, staticFetcher{})

	capabilities, err := cl.CoreCapabilities(context.Background())
	if err != nil {
		t.Fatalf("CoreCapabilities() error = %v", err)
	}
	if !capabilities.GetCapabilities().GetStreams().GetTraffic() {
		t.Fatalf("core does not advertise traffic streams")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := cl.WatchTraffic(ctx, &kurclv1.WatchTrafficRequest{Interval: durationpb.New(100 * time.Millisecond)})
	if err != nil {
		t.Fatalf("WatchTraffic() error = %v", err)
	}
	defer stream.Close()

	// Give the server handler time to subscribe to the core stream before
	// emitting, so the first sample is not dropped by an unregistered watcher.
	time.Sleep(150 * time.Millisecond)

	base := time.Now()
	backend.EmitTraffic(core.TrafficSample{At: base, UpBytes: 100, DownBytes: 200, ActiveConnections: 2})
	first := recvTraffic(t, stream, 3*time.Second)
	if first.GetUpBytes() != 100 || first.GetDownBytes() != 200 || first.GetActiveConnections() != 2 {
		t.Fatalf("first sample = up=%d down=%d active=%d, want deltas 100/200/2",
			first.GetUpBytes(), first.GetDownBytes(), first.GetActiveConnections())
	}

	backend.EmitTraffic(core.TrafficSample{At: base.Add(time.Second), UpBytes: 50, DownBytes: 120, ActiveConnections: 3})
	second := recvTraffic(t, stream, 3*time.Second)
	if second.GetUpBytes() != 50 || second.GetDownBytes() != 120 || second.GetActiveConnections() != 3 {
		t.Fatalf("second sample = up=%d down=%d active=%d, want deltas 50/120/3 (cumulative would be 150/320)",
			second.GetUpBytes(), second.GetDownBytes(), second.GetActiveConnections())
	}
}
