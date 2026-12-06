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
	id := requestedID
	if id == "" {
		id = newOperationID()
	}
	op := Operation{
		ID:         id,
		Kind:       kind,
		State:      OperationAccepted,
		EntityIDs:  append([]string(nil), entityIDs...),
		AcceptedAt: now,
	}
	s.mu.Lock()
	s.operations[id] = op
	s.operationOrder = append(s.operationOrder, id)
	for len(s.operationOrder) > maxTrackedOperations {
		oldest := s.operationOrder[0]
		delete(s.operations, oldest)
		s.operationOrder = s.operationOrder[1:]
	}
	s.mu.Unlock()
	return op
}

func (s *Service) updateOperation(id string, state OperationState, progress Progress, reason core.Reason) Operation {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	op := s.operations[id]
	op.ID = id
	op.State = state
	op.Progress = progress
	if op.StartedAt.IsZero() && (state == OperationRunning || completedState(state)) {
		op.StartedAt = now
	}
	if completedState(state) {
		op.CompletedAt = now
	}
	if reason.Code != "" {
		op.Error = reason
	}
	s.operations[id] = op
	return op
}

func (s *Service) completeOperation(id string, state OperationState, progress Progress, reason core.Reason) Operation {
	return s.updateOperation(id, state, progress, reason)
}

func (s *Service) listOperations() []Operation {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Operation, 0, len(s.operations))
	for _, id := range s.operationOrder {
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

func newOperationID() string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("op-%d", time.Now().UnixNano())
	}
	return "op-" + hex.EncodeToString(buf[:])
}
