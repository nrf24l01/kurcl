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
	id := requestedID
	if id == "" {
		id = newAppOperationID()
	}
	op := daemon.Operation{
		ID:         id,
		Kind:       kind,
		State:      daemon.OperationAccepted,
		EntityIDs:  append([]string(nil), entityIDs...),
		AcceptedAt: now,
	}
	r.opMu.Lock()
	r.operations[id] = op
	r.operationOrder = append(r.operationOrder, id)
	for len(r.operationOrder) > maxAppOperations {
		oldest := r.operationOrder[0]
		delete(r.operations, oldest)
		r.operationOrder = r.operationOrder[1:]
	}
	r.opMu.Unlock()
	return op
}

func (r *Runtime) updateAppOperation(id string, state daemon.OperationState, progress daemon.Progress, reason core.Reason) daemon.Operation {
	now := time.Now()
	r.opMu.Lock()
	defer r.opMu.Unlock()
	op := r.operations[id]
	op.ID = id
	op.State = state
	op.Progress = progress
	if op.StartedAt.IsZero() && state != daemon.OperationAccepted {
		op.StartedAt = now
	}
	if state == daemon.OperationSucceeded || state == daemon.OperationFailed || state == daemon.OperationCanceled {
		op.CompletedAt = now
	}
	if reason.Code != "" {
		op.Error = reason
	}
	r.operations[id] = op
	return op
}

func (r *Runtime) appOperations() []contract.Operation {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	ops := make([]daemon.Operation, 0, len(r.operations))
	for _, id := range r.operationOrder {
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

func newAppOperationID() string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("op-%d", time.Now().UnixNano())
	}
	return "op-" + hex.EncodeToString(buf[:])
}
