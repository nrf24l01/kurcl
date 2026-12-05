package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
)

func TestNodeRecordReportsEffectivePoolMembership(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	sub := testSubscription("sub", "Sub", "https://provider.example/sub")
	if _, err := db.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	fromSub := testNode(t, "From Sub", "198.51.100.40", "11111111-2222-3333-4444-707070707070")
	if _, err := db.ApplySubscriptionRefresh(ctx, sub.ID, []node.Node{fromSub}, now); err != nil {
		t.Fatalf("ApplySubscriptionRefresh() error = %v", err)
	}
	if _, err := db.SetSubscriptionEnabled(ctx, sub.ID, false); err != nil {
		t.Fatalf("SetSubscriptionEnabled() error = %v", err)
	}
	records, err := db.ListNodes(ctx, true)
	if err != nil {
		t.Fatalf("ListNodes() error = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("ListNodes() = %+v", records)
	}
	if records[0].InPool {
		t.Fatalf("node with disabled source reported InPool=true")
	}
	if _, err := db.SetSubscriptionEnabled(ctx, sub.ID, true); err != nil {
		t.Fatalf("SetSubscriptionEnabled(true) error = %v", err)
	}
	records, err = db.ListNodes(ctx, true)
	if err != nil {
		t.Fatalf("ListNodes() error = %v", err)
	}
	if !records[0].InPool {
		t.Fatalf("node with enabled source reported InPool=false")
	}
	if err := db.SetNodeEnabled(ctx, fromSub.ID, false); err != nil {
		t.Fatalf("SetNodeEnabled() error = %v", err)
	}
	records, err = db.ListNodes(ctx, true)
	if err != nil {
		t.Fatalf("ListNodes() error = %v", err)
	}
	if records[0].InPool {
		t.Fatalf("disabled node reported InPool=true")
	}
}
