package rpc_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/events"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/rpc/rpctest"
	"github.com/Technik12345/kurcl/internal/subscription"
	"github.com/Technik12345/kurcl/pkg/client"
)

func TestSubscriptionEditRPCUsesRevisionAndNeverEchoesURL(t *testing.T) {
	fake := rpctest.New()
	fake.SubscriptionsValue = []subscription.SubscriptionView{{
		ID: "sub-1", Name: "Provider", RedactedURL: "https://provider.example",
		Enabled: true, Revision: 3, FetchMode: "direct", RefreshInterval: 6 * 60 * 60 * 1e9,
	}}
	cl, _ := setup(t, fake)
	ctx := context.Background()

	name := "Renamed"
	response, err := cl.EditSubscription(ctx, &kurclv1.EditSubscriptionRequest{
		SubscriptionId:   "sub-1",
		ExpectedRevision: 3,
		Name:             &name,
		// URL left empty: retain the server-side secret.
	})
	if err != nil {
		t.Fatalf("EditSubscription() error = %v", err)
	}
	got := response.GetSubscription()
	if got.GetName() != "Renamed" || got.GetRevision() != 4 {
		t.Fatalf("edited subscription = %+v", got)
	}
	if got.GetRedactedUrl() != "https://provider.example" {
		t.Fatalf("redacted URL = %q", got.GetRedactedUrl())
	}

	_, err = cl.EditSubscription(ctx, &kurclv1.EditSubscriptionRequest{
		SubscriptionId:   "sub-1",
		ExpectedRevision: 3, // stale
		Name:             &name,
	})
	if err == nil {
		t.Fatal("stale edit succeeded")
	}
	var rpcErr *client.RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("stale edit error = %T %v, want *client.RPCError", err, err)
	}
	if rpcErr.Code != kurclv1.ErrorCode_ERROR_CODE_REVISION_CONFLICT {
		t.Fatalf("error code = %v, want REVISION_CONFLICT", rpcErr.Code)
	}
	if rpcErr.GRPCCode != codes.Aborted {
		t.Fatalf("grpc code = %v, want Aborted", rpcErr.GRPCCode)
	}
}

func TestCoreDiagnosticsRPCReturnsActualVersion(t *testing.T) {
	fake := rpctest.New()
	fake.CoreStatusValue.CoreID = "mihomo"
	fake.CoreStatusValue.Version = "1.19.3"
	cl, _ := setup(t, fake)
	response, err := cl.CoreDiagnostics(context.Background())
	if err != nil {
		t.Fatalf("CoreDiagnostics() error = %v", err)
	}
	diag := response.GetDiagnostics()
	if diag.GetCoreId() != "mihomo" || diag.GetInstalledVersion() != "1.19.3" {
		t.Fatalf("diagnostics = %+v", diag)
	}
}

func TestResyncRequiredIsTypedOnClient(t *testing.T) {
	fake := rpctest.New()
	fake.WatchEventsFunc = func(context.Context, contract.EventCursor, uint32) (<-chan contract.Event, error) {
		return nil, events.ErrResyncRequired
	}
	cl, _ := setup(t, fake)
	stream, err := cl.WatchEvents(context.Background(), &kurclv1.WatchEventsRequest{})
	if err != nil {
		if !client.IsResyncRequired(err) {
			t.Fatalf("WatchEvents() error = %v, want typed ErrResyncRequired", err)
		}
		return
	}
	_, err = stream.Recv()
	if !client.IsResyncRequired(err) {
		t.Fatalf("WatchEvents.Recv() error = %v, want typed ErrResyncRequired", err)
	}
	if !errors.Is(err, client.ErrResyncRequired) {
		t.Fatalf("errors.Is(err, ErrResyncRequired) = false for %v", err)
	}
}
