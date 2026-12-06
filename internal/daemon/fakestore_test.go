package daemon

import (
	"context"
	"sync"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// fakeStore is a deterministic in-memory storage.Store for daemon tests. It is
// not a production store and makes no SQL claims.
type fakeStore struct {
	mu          sync.Mutex
	desired     storage.DesiredConnectivity
	initialized bool
	last        node.ID
	nodes       map[node.ID]storage.NodeRecord
	order       []node.ID
	subs        map[string]storage.Subscription
	health      map[node.ID]map[string]storage.HealthRecord

	// Optional hooks for deterministic concurrency tests. They run without the
	// store lock held.
	beforeListNodes  func()
	beforeSetDesired func(storage.DesiredConnectivity)
	poolErr          error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		nodes:  make(map[node.ID]storage.NodeRecord),
		subs:   make(map[string]storage.Subscription),
		health: make(map[node.ID]map[string]storage.HealthRecord),
	}
}

func (s *fakeStore) Close() error                               { return nil }
func (s *fakeStore) SchemaVersion(context.Context) (int, error) { return 2, nil }

func (s *fakeStore) InitDesiredConnectivity(_ context.Context, autoConnect bool) (storage.DesiredConnectivity, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initialized {
		return s.desired, false, nil
	}
	s.initialized = true
	if autoConnect {
		s.desired = storage.DesiredConnected
	} else {
		s.desired = storage.DesiredDisconnected
	}
	return s.desired, true, nil
}

func (s *fakeStore) DesiredConnectivity(context.Context) (storage.DesiredConnectivity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.initialized {
		return "", storage.ErrNotFound
	}
	return s.desired, nil
}

func (s *fakeStore) SetDesiredConnectivity(_ context.Context, d storage.DesiredConnectivity) error {
	s.mu.Lock()
	hook := s.beforeSetDesired
	s.mu.Unlock()
	if hook != nil {
		hook(d)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.desired = d
	s.initialized = true
	return nil
}

func (s *fakeStore) LastSelectedNode(context.Context) (node.ID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last, nil
}

func (s *fakeStore) SetLastSelectedNode(_ context.Context, id node.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = id
	return nil
}

func (s *fakeStore) CreateSubscription(_ context.Context, sub storage.Subscription) (storage.Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subs[sub.ID] = sub
	return sub, nil
}

func (s *fakeStore) GetSubscription(_ context.Context, id string) (storage.Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subs[id]
	if !ok {
		return storage.Subscription{}, storage.ErrNotFound
	}
	return sub, nil
}

func (s *fakeStore) ListSubscriptions(context.Context) ([]storage.Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]storage.Subscription, 0, len(s.subs))
	for _, sub := range s.subs {
		out = append(out, sub)
	}
	return out, nil
}

func (s *fakeStore) SetSubscriptionEnabled(_ context.Context, id string, enabled bool) (storage.Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subs[id]
	if !ok {
		return storage.Subscription{}, storage.ErrNotFound
	}
	sub.Enabled = enabled
	sub.Revision++
	s.subs[id] = sub
	return sub, nil
}

func (s *fakeStore) UpdateSubscription(_ context.Context, id string, patch storage.SubscriptionPatch) (storage.Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subs[id]
	if !ok {
		return storage.Subscription{}, storage.ErrNotFound
	}
	if patch.ExpectedRevision != 0 && sub.Revision != patch.ExpectedRevision {
		return storage.Subscription{}, storage.ErrRevisionConflict
	}
	if patch.Name != nil {
		sub.Name = *patch.Name
	}
	if patch.ReplaceURL && patch.URL != nil {
		sub.URL = *patch.URL
	}
	if patch.Enabled != nil {
		sub.Enabled = *patch.Enabled
	}
	if patch.RefreshInterval != nil {
		sub.RefreshInterval = *patch.RefreshInterval
	}
	if patch.FetchMode != nil {
		sub.FetchMode = *patch.FetchMode
	}
	sub.Revision++
	s.subs[id] = sub
	return sub, nil
}

func (s *fakeStore) DeleteSubscription(_ context.Context, id string, _ bool) (storage.DeleteSubscriptionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.subs[id]
	delete(s.subs, id)
	return storage.DeleteSubscriptionResult{Removed: ok}, nil
}

func (s *fakeStore) RecordSubscriptionRefresh(_ context.Context, id string, at time.Time, lastErr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subs[id]
	if !ok {
		return storage.ErrNotFound
	}
	if !at.IsZero() {
		sub.LastRefresh = at
		sub.LastSuccess = at
	}
	sub.LastAttempt = time.Now()
	sub.LastError = lastErr
	s.subs[id] = sub
	return nil
}

func (s *fakeStore) ApplySubscriptionRefresh(_ context.Context, id string, nodes []node.Node, at time.Time) (storage.RefreshCommit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	commit := storage.RefreshCommit{}
	for _, n := range nodes {
		if _, ok := s.nodes[n.ID]; !ok {
			commit.Added++
			s.order = append(s.order, n.ID)
		} else {
			commit.Updated++
		}
		s.nodes[n.ID] = storage.NodeRecord{Node: n, InPool: true}
	}
	commit.Total = len(s.order)
	sub, ok := s.subs[id]
	if ok {
		sub.LastRefresh = at
		sub.LastAttempt = at
		sub.LastSuccess = at
		sub.LastError = ""
		sub.NodeCount = len(nodes)
		s.subs[id] = sub
	}
	return commit, nil
}

func (s *fakeStore) AddManualNode(_ context.Context, n node.Node) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.nodes[n.ID]; ok {
		record := s.nodes[n.ID]
		record.Manual = true
		s.nodes[n.ID] = record
		return false, nil
	}
	n.Metadata.ImportedFrom = "manual"
	s.nodes[n.ID] = storage.NodeRecord{Node: n, Manual: true, InPool: true}
	s.order = append(s.order, n.ID)
	return true, nil
}

func (s *fakeStore) ListNodes(_ context.Context, includeDisabled bool) ([]storage.NodeRecord, error) {
	s.mu.Lock()
	hook := s.beforeListNodes
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]storage.NodeRecord, 0, len(s.order))
	for _, id := range s.order {
		record := s.nodes[id]
		if !includeDisabled && !record.Node.Enabled {
			continue
		}
		out = append(out, record)
	}
	return out, nil
}

func (s *fakeStore) Pool(ctx context.Context) ([]node.Node, error) {
	s.mu.Lock()
	poolErr := s.poolErr
	s.mu.Unlock()
	if poolErr != nil {
		return nil, poolErr
	}
	records, err := s.ListNodes(ctx, false)
	if err != nil {
		return nil, err
	}
	pool := make([]node.Node, len(records))
	for i, record := range records {
		pool[i] = record.Node
	}
	return pool, nil
}

func (s *fakeStore) GetNode(_ context.Context, id node.ID) (storage.NodeRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.nodes[id]
	if !ok {
		return storage.NodeRecord{}, storage.ErrNotFound
	}
	return record, nil
}

func (s *fakeStore) SetNodeEnabled(_ context.Context, id node.ID, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.nodes[id]
	if !ok {
		return storage.ErrNotFound
	}
	record.Node.Enabled = enabled
	s.nodes[id] = record
	return nil
}

func (s *fakeStore) DeleteNode(_ context.Context, id node.ID) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.nodes[id]; !ok {
		return false, nil
	}
	delete(s.nodes, id)
	return true, nil
}

func (s *fakeStore) RecordHealth(_ context.Context, record storage.HealthRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.health[record.NodeID] == nil {
		s.health[record.NodeID] = make(map[string]storage.HealthRecord)
	}
	s.health[record.NodeID][record.CheckType] = record
	return nil
}

func (s *fakeStore) ListHealth(_ context.Context, nodeID node.ID) ([]storage.HealthRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]storage.HealthRecord, 0, len(s.health[nodeID]))
	for _, record := range s.health[nodeID] {
		out = append(out, record)
	}
	return out, nil
}

// addNode seeds a node directly (test helper).
func (s *fakeStore) addNode(n node.Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.nodes[n.ID]; !ok {
		s.order = append(s.order, n.ID)
	}
	s.nodes[n.ID] = storage.NodeRecord{Node: n, InPool: true}
}
