package sqlite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/storage"
)

func TestSubscriptionEditRetainsSecretUnlessExplicitlyReplaced(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	original := testSubscription("s1", "Provider", "https://provider.example/sub?token=top-secret")
	original.FetchMode = "direct"
	created, err := db.CreateSubscription(ctx, original)
	if err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	if created.Revision != 1 || created.FetchMode != "direct" {
		t.Fatalf("created = %+v", created)
	}

	name := "Renamed"
	interval := 2 * time.Hour
	enabled := false
	mode := "proxy"
	updated, err := db.UpdateSubscription(ctx, "s1", storage.SubscriptionPatch{
		ExpectedRevision: created.Revision,
		Name:             &name,
		RefreshInterval:  &interval,
		Enabled:          &enabled,
		FetchMode:        &mode,
		// No ReplaceURL: existing server-side secret must be retained.
	})
	if err != nil {
		t.Fatalf("UpdateSubscription() error = %v", err)
	}
	if updated.Name != "Renamed" || updated.RefreshInterval != interval || updated.Enabled {
		t.Fatalf("updated metadata = %+v", updated)
	}
	if updated.FetchMode != "proxy" {
		t.Fatalf("fetch mode = %q", updated.FetchMode)
	}
	if updated.URL != original.URL {
		t.Fatalf("URL changed without replace_url: %q", updated.URL)
	}
	if updated.Revision != created.Revision+1 {
		t.Fatalf("revision = %d, want %d", updated.Revision, created.Revision+1)
	}
	if strings.Contains(updated.RedactedURL(), "top-secret") {
		t.Fatalf("redacted URL leaked secret: %q", updated.RedactedURL())
	}

	if _, err := db.UpdateSubscription(ctx, "s1", storage.SubscriptionPatch{
		ExpectedRevision: created.Revision, // stale
		Name:             &name,
	}); !errors.Is(err, storage.ErrRevisionConflict) {
		t.Fatalf("stale edit error = %v, want ErrRevisionConflict", err)
	}

	replacement := "https://replacement.example/new?token=other-secret"
	replaced, err := db.UpdateSubscription(ctx, "s1", storage.SubscriptionPatch{
		ExpectedRevision: updated.Revision,
		URL:              &replacement,
		ReplaceURL:       true,
	})
	if err != nil {
		t.Fatalf("replacement edit error = %v", err)
	}
	if replaced.URL != replacement {
		t.Fatalf("replacement URL = %q", replaced.URL)
	}
	if replaced.Revision != updated.Revision+1 {
		t.Fatalf("replacement revision = %d", replaced.Revision)
	}
}

func TestSubscriptionRefreshTracksAttemptSeparatelyFromSuccess(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	created, err := db.CreateSubscription(ctx, testSubscription("s1", "Provider", "https://provider.example/sub"))
	if err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	successAt := time.Now().Add(-time.Minute).UTC()
	if _, err := db.ApplySubscriptionRefresh(ctx, "s1", nil, successAt); err != nil {
		t.Fatalf("ApplySubscriptionRefresh() error = %v", err)
	}
	afterSuccess, err := db.GetSubscription(ctx, "s1")
	if err != nil {
		t.Fatalf("GetSubscription() error = %v", err)
	}
	if afterSuccess.LastSuccess.IsZero() || afterSuccess.LastAttempt.IsZero() {
		t.Fatalf("success/attempt not recorded: %+v", afterSuccess)
	}
	if afterSuccess.Revision != created.Revision {
		t.Fatalf("refresh bumped revision: %d -> %d", created.Revision, afterSuccess.Revision)
	}

	if err := db.RecordSubscriptionRefresh(ctx, "s1", time.Time{}, "refresh failed"); err != nil {
		t.Fatalf("RecordSubscriptionRefresh() error = %v", err)
	}
	afterFailure, err := db.GetSubscription(ctx, "s1")
	if err != nil {
		t.Fatalf("GetSubscription() error = %v", err)
	}
	if afterFailure.LastSuccess != afterSuccess.LastSuccess {
		t.Fatalf("failed attempt overwrote last success: %v -> %v", afterSuccess.LastSuccess, afterFailure.LastSuccess)
	}
	if afterFailure.LastAttempt.Before(afterSuccess.LastAttempt) {
		t.Fatalf("last attempt went backwards: %v -> %v", afterSuccess.LastAttempt, afterFailure.LastAttempt)
	}
	if afterFailure.LastError != "refresh failed" {
		t.Fatalf("last error = %q", afterFailure.LastError)
	}
	if afterFailure.LastSuccess.Add(afterFailure.RefreshInterval).IsZero() {
		t.Fatal("derived next refresh is zero")
	}
}
