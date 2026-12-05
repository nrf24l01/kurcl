package supervisor

import (
	"strings"
	"testing"
	"time"
)

func TestBackoffIsBoundedAndMonotonic(t *testing.T) {
	sup := &Supervisor{cfg: Config{
		InitialBackoff: 10 * time.Millisecond,
		MaxBackoff:     80 * time.Millisecond,
		BackoffFactor:  2,
	}}
	previous := time.Duration(0)
	for attempt := 1; attempt <= 8; attempt++ {
		delay := sup.backoff(attempt)
		if delay < previous {
			t.Fatalf("backoff(%d) = %s is less than previous %s", attempt, delay, previous)
		}
		if delay > sup.cfg.MaxBackoff {
			t.Fatalf("backoff(%d) = %s exceeds max %s", attempt, delay, sup.cfg.MaxBackoff)
		}
		previous = delay
	}
	if got := sup.backoff(1); got != 10*time.Millisecond {
		t.Fatalf("backoff(1) = %s", got)
	}
	if got := sup.backoff(10); got != 80*time.Millisecond {
		t.Fatalf("backoff(10) = %s, want cap", got)
	}
}

func TestTruncateUTF8DoesNotSplitRunes(t *testing.T) {
	input := strings.Repeat("é", 10)
	got := truncateUTF8(input, 5)
	if len(got) > 5 {
		t.Fatalf("truncateUTF8() length = %d", len(got))
	}
	if !strings.HasPrefix(input, got) {
		t.Fatalf("truncateUTF8() produced an invalid prefix")
	}
	if got := truncateUTF8("short", 10); got != "short" {
		t.Fatalf("truncateUTF8(short) = %q", got)
	}
}
