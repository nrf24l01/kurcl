package app

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/daemon"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

const maxAppOperations = 32

func (r *Runtime) beginAppOperation(kind daemon.OperationKind, entityIDs []string, requestedID string) daemon.Operation {
	now := time.Now()
	op := daemon.Operation{
		ID:         requestedID,
		Kind:       kind,
		State:      daemon.OperationAccepted,
		EntityIDs:  append([]string(nil), entityIDs...),
		AcceptedAt: now,
	}
	r.opMu.Lock()
	if op.ID == "" || r.operations[op.ID].ID != "" {
		op.ID = newAppOperationID(kind)
	}
	r.operations[op.ID] = op
	r.operationOrder = append(r.operationOrder, op.ID)
	r.evictAppOperationsLocked()
	r.opMu.Unlock()
	return op
}

func (r *Runtime) updateAppOperation(id string, state daemon.OperationState, progress daemon.Progress, reason core.Reason) daemon.Operation {
	now := time.Now()
	r.opMu.Lock()
	defer r.opMu.Unlock()
	op, exists := r.operations[id]
	if !exists {
		op = daemon.Operation{ID: id, State: daemon.OperationAccepted, AcceptedAt: now}
		r.operationOrder = append(r.operationOrder, id)
	}
	op.ID = id
	op.State = state
	op.Progress = progress
	if op.StartedAt.IsZero() && state != daemon.OperationAccepted {
		op.StartedAt = now
	}
	if state == daemon.OperationSucceeded || state == daemon.OperationFailed || state == daemon.OperationCanceled {
		op.CompletedAt = now
	}
	if reason.Code != "" || reason.Message != "" {
		op.Error = reason
	}
	r.operations[id] = op
	r.evictAppOperationsLocked()
	return op
}

func (r *Runtime) evictAppOperationsLocked() {
	excess := len(r.operationOrder) - maxAppOperations
	if excess <= 0 {
		return
	}
	kept := make([]string, 0, len(r.operationOrder))
	for _, id := range r.operationOrder {
		if excess > 0 {
			op, ok := r.operations[id]
			if !ok {
				excess--
				continue
			}
			if op.State != daemon.OperationSucceeded && op.State != daemon.OperationFailed && op.State != daemon.OperationCanceled {
				kept = append(kept, id)
				continue
			}
			delete(r.operations, id)
			excess--
			continue
		}
		kept = append(kept, id)
	}
	r.operationOrder = kept
}

func (r *Runtime) appOperations() []contract.Operation {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	ops := make([]daemon.Operation, 0, len(r.operations))
	seen := make(map[string]struct{}, len(r.operationOrder))
	for _, id := range r.operationOrder {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if op, ok := r.operations[id]; ok {
			op.EntityIDs = append([]string(nil), op.EntityIDs...)
			ops = append(ops, op)
		}
	}
	sort.SliceStable(ops, func(i, j int) bool {
		if ops[i].AcceptedAt.Equal(ops[j].AcceptedAt) {
			return ops[i].ID < ops[j].ID
		}
		return ops[i].AcceptedAt.After(ops[j].AcceptedAt)
	})
	return operationsFromDaemon(ops)
}

func newAppOperationID(kind daemon.OperationKind) string {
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
