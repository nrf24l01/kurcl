package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

const maxTrackedOperations = 32

func (s *Service) beginOperation(kind OperationKind, entityIDs []string, requestedID string) Operation {
	now := s.clock.Now()
	op := Operation{
		ID:         requestedID,
		Kind:       kind,
		State:      OperationAccepted,
		EntityIDs:  append([]string(nil), entityIDs...),
		AcceptedAt: now,
	}
	s.mu.Lock()
	if op.ID == "" || s.operations[op.ID].ID != "" {
		// Never overwrite an existing operation. A colliding client-supplied ID
		// gets a fresh stable ID that is reported in every event.
		op.ID = newOperationID(kind)
	}
	s.operations[op.ID] = op
	s.operationOrder = append(s.operationOrder, op.ID)
	s.evictOperationsLocked()
	s.mu.Unlock()
	return op
}

func (s *Service) updateOperation(id string, state OperationState, progress Progress, reason core.Reason) Operation {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	op, exists := s.operations[id]
	if !exists {
		// An evicted operation may still complete. Re-register it so the entry is
		// visible and evictable instead of leaking invisibly.
		op = Operation{ID: id, State: OperationAccepted, AcceptedAt: now}
		s.operationOrder = append(s.operationOrder, id)
	}
	op.ID = id
	op.State = state
	op.Progress = progress
	if op.StartedAt.IsZero() && (state == OperationRunning || completedState(state)) {
		op.StartedAt = now
	}
	if completedState(state) {
		op.CompletedAt = now
	}
	if reason.Code != "" || reason.Message != "" {
		op.Error = reason
	}
	s.operations[id] = op
	s.evictOperationsLocked()
	return op
}

func (s *Service) completeOperation(id string, state OperationState, progress Progress, reason core.Reason) Operation {
	return s.updateOperation(id, state, progress, reason)
}

// evictOperationsLocked removes the oldest completed operations. Running
// operations are never evicted, so a long-running stream cannot be dropped from
// the projection mid-flight.
func (s *Service) evictOperationsLocked() {
	excess := len(s.operationOrder) - maxTrackedOperations
	if excess <= 0 {
		return
	}
	kept := make([]string, 0, len(s.operationOrder))
	for _, id := range s.operationOrder {
		if excess > 0 {
			op, ok := s.operations[id]
			if !ok {
				// Stale order entry without a map entry: drop it.
				excess--
				continue
			}
			if !completedState(op.State) {
				// Never evict a running operation.
				kept = append(kept, id)
				continue
			}
			delete(s.operations, id)
			excess--
			continue
		}
		kept = append(kept, id)
	}
	s.operationOrder = kept
}

func (s *Service) listOperations() []Operation {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Operation, 0, len(s.operations))
	seen := make(map[string]struct{}, len(s.operationOrder))
	for _, id := range s.operationOrder {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if op, ok := s.operations[id]; ok {
			op.EntityIDs = append([]string(nil), op.EntityIDs...)
			out = append(out, op)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].AcceptedAt.Equal(out[j].AcceptedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].AcceptedAt.After(out[j].AcceptedAt)
	})
	return out
}

func completedState(state OperationState) bool {
	switch state {
	case OperationSucceeded, OperationFailed, OperationCanceled:
		return true
	}
	return false
}

func newOperationID(kind OperationKind) string {
	var buf [12]byte
	suffix := ""
	if kind != "" {
		suffix = "-" + string(kind)
	}
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("op%s-%d", suffix, time.Now().UnixNano())
	}
	return "op" + suffix + "-" + hex.EncodeToString(buf[:])
}
