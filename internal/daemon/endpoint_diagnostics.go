package daemon

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/endpointdiag"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// EndpointDiagnosticScheme is the website scheme tested by a direct diagnostic.
type EndpointDiagnosticScheme string

const (
	EndpointSchemeHTTPS EndpointDiagnosticScheme = "https"
	EndpointSchemeHTTP  EndpointDiagnosticScheme = "http"
)

// EndpointDiagnosticStage is a structured direct-diagnostic stage. A failed
// attempt reports the stage at which it failed; a complete HTTP response reports
// EndpointStageComplete with a status.
type EndpointDiagnosticStage string

const (
	EndpointStageResolve  EndpointDiagnosticStage = "resolve"
	EndpointStageTCP      EndpointDiagnosticStage = "tcp"
	EndpointStageTLS      EndpointDiagnosticStage = "tls"
	EndpointStageRequest  EndpointDiagnosticStage = "request"
	EndpointStageResponse EndpointDiagnosticStage = "response"
	EndpointStageComplete EndpointDiagnosticStage = "complete"
)

// EndpointDiagnosticEvent is one sanitized transcript/stage observation or the
// terminal final result. Final is authoritative and is always emitted after the
// runner completes, including unavailable, DNS-failure, timeout and canceled
// outcomes.
type EndpointDiagnosticEvent struct {
	NodeID  node.ID
	Scheme  EndpointDiagnosticScheme
	Stage   EndpointDiagnosticStage
	Address string
	Port    int
	Text    string
	Elapsed time.Duration
	Status  *int
	Final   *EndpointDiagnosticResult
}

// EndpointDiagnosticAttempt is the structured outcome of one address/scheme
// pair. Outcome is EndpointStageComplete iff a complete HTTP response was
// received; any 4xx/5xx status is a response, never a failed stage.
type EndpointDiagnosticAttempt struct {
	Scheme       EndpointDiagnosticScheme
	Address      string
	Port         int
	Outcome      EndpointDiagnosticStage
	Status       *int
	ExitCode     int
	Error        string
	Elapsed      time.Duration
	NameLookup   time.Duration
	Connect      time.Duration
	TLSHandshake time.Duration
	FirstByte    time.Duration
	TimedOut     bool
	Canceled     bool
	Truncated    bool
}

// EndpointDiagnosticResult is the bounded summary of one direct diagnostic. It
// never mutates node health, latency, selection or routing state.
type EndpointDiagnosticResult struct {
	NodeID            node.ID
	Name              string
	Addresses         []string
	Attempts          []EndpointDiagnosticAttempt
	ResolveError      string
	Unavailable       bool
	UnavailableReason string
	Canceled          bool
	TimedOut          bool
	Truncated         bool
	Elapsed           time.Duration
}

// EndpointDiagnosticRunner is the trusted construction-time runner contract.
// Production uses endpointdiag.New(); tests may inject a deterministic runner
// through Deps without widening any RPC/client surface.
type EndpointDiagnosticRunner interface {
	Run(ctx context.Context, n node.Node, emit func(endpointdiag.Event) error) (endpointdiag.Result, error)
}

const maxConcurrentEndpointDiagnostics = 2

// DiagnoseEndpoint streams a direct endpoint/SNI diagnostic for one stored node.
// It reads and clones the node before starting so a later removal or change
// cannot attach the result to another node identity. It works while the proxy
// core is stopped and never participates in the serialized mutation loop or
// mutates health, latency, selection, cooldown or routing.
func (s *Service) DiagnoseEndpoint(ctx context.Context, nodeID string, emit func(EndpointDiagnosticEvent) error) error {
	if emit == nil {
		emit = func(EndpointDiagnosticEvent) error { return nil }
	}
	if strings.TrimSpace(nodeID) == "" {
		return fmt.Errorf("%w: node id is required", storage.ErrInvalid)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	originalID := node.ID(nodeID)
	s.mu.Lock()
	started := s.started
	stopped := s.stopped
	s.mu.Unlock()
	if !started {
		return ErrNotRunning
	}
	if stopped {
		return ErrStopped
	}

	runCtx, cancel, runID, err := s.registerEndpointDiagnostic(ctx)
	if err != nil {
		return err
	}
	defer s.finishEndpointDiagnostic(runID, cancel)

	record, err := s.store.GetNode(runCtx, originalID)
	if err != nil {
		return err
	}
	snapshot := record.Node.Clone()
	snapshot.ID = originalID

	select {
	case s.endpointSlots <- struct{}{}:
		defer func() { <-s.endpointSlots }()
	case <-runCtx.Done():
		return runCtx.Err()
	}

	result, runErr := s.endpointDiag.Run(runCtx, snapshot, func(event endpointdiag.Event) error {
		converted := endpointEventFromRunner(event)
		converted.NodeID = originalID
		return emit(converted)
	})
	final := endpointResultFromRunner(result)
	final.NodeID = originalID
	if final.Name == "" {
		final.Name = snapshot.Name
	}
	if emitErr := emit(EndpointDiagnosticEvent{NodeID: originalID, Stage: EndpointStageComplete, Final: &final, Elapsed: final.Elapsed}); emitErr != nil && runErr == nil {
		runErr = emitErr
	}
	return runErr
}

// registerEndpointDiagnostic reserves one owned diagnostic slot without racing
// Stop's Wait. The mutex closes the Add/Wait window: Stop flips closed under the
// same lock before waiting.
func (s *Service) registerEndpointDiagnostic(parent context.Context) (context.Context, context.CancelFunc, uint64, error) {
	s.diagMu.Lock()
	defer s.diagMu.Unlock()
	if s.diagClosed {
		return nil, nil, 0, ErrStopped
	}
	runCtx, cancel := context.WithCancel(parent)
	s.diagNext++
	id := s.diagNext
	s.diagCancels[id] = cancel
	s.diagWG.Add(1)
	return runCtx, cancel, id, nil
}

func (s *Service) finishEndpointDiagnostic(id uint64, cancel context.CancelFunc) {
	cancel()
	s.diagMu.Lock()
	delete(s.diagCancels, id)
	s.diagMu.Unlock()
	s.diagWG.Done()
}

// stopEndpointDiagnostics cancels and waits for every owned diagnostic. It is
// called during Stop after the service lifetime is canceled so queued slot
// acquisitions and active runner subprocesses are reaped promptly.
func (s *Service) stopEndpointDiagnostics() {
	s.diagMu.Lock()
	s.diagClosed = true
	cancels := make([]context.CancelFunc, 0, len(s.diagCancels))
	for _, cancel := range s.diagCancels {
		cancels = append(cancels, cancel)
	}
	s.diagMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	s.diagWG.Wait()
}

func endpointEventFromRunner(event endpointdiag.Event) EndpointDiagnosticEvent {
	var status *int
	if event.Status != nil {
		value := *event.Status
		status = &value
	}
	return EndpointDiagnosticEvent{
		NodeID:  event.NodeID,
		Scheme:  EndpointDiagnosticScheme(event.Scheme),
		Stage:   EndpointDiagnosticStage(event.Stage),
		Address: event.Address,
		Port:    event.Port,
		Text:    event.Text,
		Elapsed: event.Elapsed,
		Status:  status,
	}
}

func endpointResultFromRunner(result endpointdiag.Result) EndpointDiagnosticResult {
	converted := EndpointDiagnosticResult{
		NodeID:            result.NodeID,
		Name:              result.Name,
		Addresses:         append([]string(nil), result.Addresses...),
		ResolveError:      result.ResolveErr,
		Unavailable:       result.Unavailable,
		UnavailableReason: result.UnavailableReason,
		Canceled:          result.Canceled,
		TimedOut:          result.TimedOut,
		Truncated:         result.Truncated,
		Elapsed:           result.Elapsed,
		Attempts:          make([]EndpointDiagnosticAttempt, 0, len(result.Attempts)),
	}
	for _, attempt := range result.Attempts {
		var status *int
		if attempt.Status != nil {
			value := *attempt.Status
			status = &value
		}
		converted.Attempts = append(converted.Attempts, EndpointDiagnosticAttempt{
			Scheme:       EndpointDiagnosticScheme(attempt.Scheme),
			Address:      attempt.Address,
			Port:         attempt.Port,
			Outcome:      EndpointDiagnosticStage(attempt.Outcome),
			Status:       status,
			ExitCode:     attempt.ExitCode,
			Error:        attempt.Error,
			Elapsed:      attempt.Elapsed,
			NameLookup:   attempt.NameLookup,
			Connect:      attempt.Connect,
			TLSHandshake: attempt.TLSHandshake,
			FirstByte:    attempt.FirstByte,
			TimedOut:     attempt.TimedOut,
			Canceled:     attempt.Canceled,
			Truncated:    attempt.Truncated,
		})
	}
	return converted
}
