package tui

import (
	"context"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/pages"
)

// recordingClient embeds the deterministic fixture client and captures the
// exact AddSubscription request root builds.
type recordingClient struct {
	*fixtures.Client
	got *kurclv1.AddSubscriptionRequest
}

func (r *recordingClient) AddSubscription(ctx context.Context, req *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error) {
	r.got = req
	return r.Client.AddSubscription(ctx, req)
}

func TestAddSubscriptionWiresFormInterval(t *testing.T) {
	fake := &recordingClient{Client: fixtures.NewClient(fixtures.MustLookup(fixtures.F01), testClock())}
	cmd := addSubscriptionCmd(context.Background(), fake, "form-1", pages.AddSubscription{
		URL:             "https://provider.example/sub",
		Name:            "Personal",
		Enabled:         true,
		FetchMode:       "direct",
		RefreshInterval: 7 * time.Hour,
	})
	msg := cmd()
	res, ok := msg.(mutationMsg)
	if !ok {
		t.Fatalf("addSubscriptionCmd returned %T", msg)
	}
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if fake.got == nil {
		t.Fatal("client did not receive AddSubscription")
	}
	if got := fake.got.GetUrl(); got != "https://provider.example/sub" {
		t.Fatalf("url = %q", got)
	}
	if got := fake.got.GetName(); got != "Personal" {
		t.Fatalf("name = %q", got)
	}
	if fake.got.Enabled == nil || !fake.got.GetEnabled() {
		t.Fatalf("enabled not wired")
	}
	if got := fake.got.GetFetchMode(); got != "direct" {
		t.Fatalf("fetch mode = %q", got)
	}
	if got := fake.got.GetRefreshInterval().AsDuration(); got != 7*time.Hour {
		t.Fatalf("refresh interval = %v, want 7h", got)
	}
}

func TestAddSubscriptionOmitsZeroInterval(t *testing.T) {
	fake := &recordingClient{Client: fixtures.NewClient(fixtures.MustLookup(fixtures.F01), testClock())}
	cmd := addSubscriptionCmd(context.Background(), fake, "form-2", pages.AddSubscription{
		URL: "https://provider.example/sub", Enabled: true, FetchMode: "direct",
	})
	_ = cmd()
	if fake.got == nil {
		t.Fatal("client did not receive AddSubscription")
	}
	if fake.got.GetRefreshInterval() != nil {
		t.Fatalf("root fabricated an interval: %v", fake.got.GetRefreshInterval())
	}
}
