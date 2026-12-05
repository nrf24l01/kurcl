package selector

import (
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

func TestPublishRejectsStaleGenerationUnderLock(t *testing.T) {
	s := &Selector{
		clock:               RealClock{},
		consecutiveFailures: make(map[node.ID]int),
		cooldowns:           make(map[node.ID]cooldownState),
	}
	s.roundGen = 7
	if s.publish(6, node.ID("stale")) {
		t.Fatalf("publish() accepted a stale round generation")
	}
	if s.active != "" || s.activeGen != 0 {
		t.Fatalf("stale publish mutated active state: %q gen=%d", s.active, s.activeGen)
	}
	if s.publish(7, node.ID("current")) {
		if s.active != "current" || s.activeGen != 7 {
			t.Fatalf("current publish failed: %q gen=%d", s.active, s.activeGen)
		}
	} else {
		t.Fatalf("publish() rejected the current round generation")
	}
}
