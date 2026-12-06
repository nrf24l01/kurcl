package events

import (
	"errors"
	"sync"
	"testing"
	"time"
)

type testValue struct {
	ID int
}

func TestHubAssignsMonotonicSequencesAndReplays(t *testing.T) {
	hub := NewHub[testValue](8)
	hub.SetSnapshotID("snap-1")
	start := time.Unix(1000, 0)

	for i := 1; i <= 3; i++ {
		seq := hub.Publish(start.Add(time.Duration(i)*time.Second), testValue{ID: i})
		if seq != uint64(i) {
			t.Fatalf("Publish() sequence = %d, want %d", seq, i)
		}
	}
	latest, snapshot := hub.Latest()
	if latest != 3 || snapshot != "snap-1" {
		t.Fatalf("Latest() = (%d, %q), want (3, snap-1)", latest, snapshot)
	}

	sub, err := hub.Subscribe(1)
	if err != nil {
		t.Fatalf("Subscribe(1) error = %v", err)
	}
	defer sub.Close()
	got := []uint64{}
	for i := 0; i < 2; i++ {
		select {
		case rec := <-sub.C:
			got = append(got, rec.Sequence)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for replayed event %d", i)
		}
	}
	if len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("replayed sequences = %v, want [2 3]", got)
	}

	hub.Publish(start.Add(4*time.Second), testValue{ID: 4})
	select {
	case rec := <-sub.C:
		if rec.Sequence != 4 || rec.Value.ID != 4 {
			t.Fatalf("live record = %+v, want sequence 4 id 4", rec)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for live event")
	}
}

func TestHubRequiresResyncForGaps(t *testing.T) {
	hub := NewHub[testValue](3)
	start := time.Unix(2000, 0)
	for i := 1; i <= 6; i++ {
		hub.Publish(start, testValue{ID: i})
	}
	if _, err := hub.Subscribe(1); !errors.Is(err, ErrResyncRequired) {
		t.Fatalf("Subscribe(stale cursor) error = %v, want ErrResyncRequired", err)
	}
	if _, err := hub.Subscribe(99); !errors.Is(err, ErrResyncRequired) {
		t.Fatalf("Subscribe(future cursor) error = %v, want ErrResyncRequired", err)
	}
	sub, err := hub.Subscribe(4)
	if err != nil {
		t.Fatalf("Subscribe(4) error = %v", err)
	}
	defer sub.Close()
	for want := uint64(5); want <= 6; want++ {
		select {
		case rec := <-sub.C:
			if rec.Sequence != want {
				t.Fatalf("replayed sequence = %d, want %d", rec.Sequence, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for sequence %d", want)
		}
	}
}

func TestHubMaxReplayLimitRequiresResync(t *testing.T) {
	hub := NewHub[testValue](10)
	for i := 1; i <= 5; i++ {
		hub.Publish(time.Unix(3000, 0), testValue{ID: i})
	}
	if _, err := hub.SubscribeLimit(0, 0); err != nil {
		t.Fatalf("SubscribeLimit(0) error = %v", err)
	}
	if _, err := hub.SubscribeLimit(1, 2); !errors.Is(err, ErrResyncRequired) {
		t.Fatalf("SubscribeLimit(1, 2) error = %v, want ErrResyncRequired", err)
	}
	sub, err := hub.SubscribeLimit(3, 2)
	if err != nil {
		t.Fatalf("SubscribeLimit(3, 2) error = %v", err)
	}
	defer sub.Close()
	for want := uint64(4); want <= 5; want++ {
		select {
		case rec := <-sub.C:
			if rec.Sequence != want {
				t.Fatalf("sequence = %d, want %d", rec.Sequence, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for sequence %d", want)
		}
	}
}

func TestHubSlowSubscriberDoesNotBlockPublisherOrOtherSubscribers(t *testing.T) {
	hub := NewHubWithQueue[testValue](2, 2)
	slow, err := hub.Subscribe(0)
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	defer slow.Close()
	fast, err := hub.Subscribe(0)
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	defer fast.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; i <= 20; i++ {
			hub.Publish(time.Unix(4000, 0), testValue{ID: i})
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a slow subscriber")
	}

	// The slow subscriber must be disconnected rather than silently losing
	// events forever.
	deadline := time.After(time.Second)
	closed := false
	for !closed {
		select {
		case _, ok := <-slow.C:
			if !ok {
				closed = true
			}
		case <-deadline:
			t.Fatal("slow subscriber was not disconnected after overflow")
		}
	}

	// The fast subscriber keeps working.
	hub.Publish(time.Unix(5000, 0), testValue{ID: 21})
	select {
	case rec := <-fast.C:
		if rec.Sequence == 0 {
			t.Fatal("fast subscriber received an invalid sequence")
		}
	case <-time.After(time.Second):
		t.Fatal("fast subscriber did not receive a live event")
	}
}

func TestHubCloseClosesSubscribers(t *testing.T) {
	hub := NewHub[testValue](4)
	sub, err := hub.Subscribe(0)
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	hub.Close()
	select {
	case _, ok := <-sub.C:
		if ok {
			t.Fatal("subscription channel remained open after Hub.Close")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subscription close")
	}
	if _, err := hub.Subscribe(0); !errors.Is(err, ErrResyncRequired) {
		t.Fatalf("Subscribe after Close error = %v, want ErrResyncRequired", err)
	}
}

func TestHubReplayBacklogAtOrAboveQueueSizeStillReceivesLive(t *testing.T) {
	// Regression for the replay-overflow bug: a subscriber replaying at least
	// queueSize events must not be disconnected by the first live publish.
	hub := NewHubWithQueue[testValue](100, 2)
	for i := 1; i <= 10; i++ {
		hub.Publish(time.Unix(7000, 0), testValue{ID: i})
	}
	sub, err := hub.Subscribe(0)
	if err != nil {
		t.Fatalf("Subscribe(0) error = %v", err)
	}
	defer sub.Close()

	// A live publish must not disconnect the subscriber before replay drains.
	hub.Publish(time.Unix(7001, 0), testValue{ID: 11})
	if hub.SubscriberCount() != 1 {
		t.Fatalf("SubscriberCount() = %d, want 1 (replaying subscriber was disconnected)", hub.SubscriberCount())
	}
	got := []uint64{}
	for i := 0; i < 11; i++ {
		select {
		case rec := <-sub.C:
			got = append(got, rec.Sequence)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for replayed/live event %d", i)
		}
	}
	if len(got) != 11 || got[0] != 1 || got[10] != 11 {
		t.Fatalf("received sequences = %v, want 1..11", got)
	}
}

func TestHubConcurrentPublishAndSubscribe(t *testing.T) {
	hub := NewHub[testValue](64)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				hub.Publish(time.Unix(6000, 0), testValue{ID: j})
			}
		}()
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sub, err := hub.Subscribe(0)
			if err != nil {
				return
			}
			for j := 0; j < 10; j++ {
				select {
				case <-sub.C:
				case <-time.After(10 * time.Millisecond):
				}
			}
			sub.Close()
		}()
	}
	wg.Wait()
}
