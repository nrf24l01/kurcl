package supervisor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultInitialBackoff   = 500 * time.Millisecond
	defaultMaxBackoff       = 30 * time.Second
	defaultBackoffFactor    = 2.0
	defaultResetAfter       = 60 * time.Second
	defaultStopTimeout      = 10 * time.Second
	defaultReadinessTimeout = 30 * time.Second
	defaultMaxLineBytes     = 64 * 1024
	defaultOutputQueue      = 256
	defaultEventsQueue      = 128
)

// Config configures one supervised process. Path and Args are passed directly
// to exec; no shell is involved.
type Config struct {
	Name string
	Path string
	Args []string
	Env  []string
	Dir  string

	InitialBackoff   time.Duration
	MaxBackoff       time.Duration
	BackoffFactor    float64
	ResetAfter       time.Duration
	StopTimeout      time.Duration
	ReadinessTimeout time.Duration

	// Ready is called after every spawn. Returning an error kills that spawn
	// and retries with backoff. The context is bounded by ReadinessTimeout.
	Ready func(ctx context.Context, pid int) error
	// Output receives redacted, bounded lines. It must not block; the
	// supervisor drops lines when the queue is full.
	Output func(line OutputLine)
	// Redact is applied to every output line before Output. It must be safe
	// for concurrent use.
	Redact func(string) string

	MaxLineBytes int
	OutputQueue  int
	EventsQueue  int

	Logger *slog.Logger
}

func (c Config) withDefaults() Config {
	if c.InitialBackoff <= 0 {
		c.InitialBackoff = defaultInitialBackoff
	}
	if c.BackoffFactor < 1 {
		c.BackoffFactor = defaultBackoffFactor
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = defaultMaxBackoff
	}
	if c.MaxBackoff < c.InitialBackoff {
		c.MaxBackoff = c.InitialBackoff
	}
	if c.ResetAfter <= 0 {
		c.ResetAfter = defaultResetAfter
	}
	if c.StopTimeout <= 0 {
		c.StopTimeout = defaultStopTimeout
	}
	if c.ReadinessTimeout <= 0 {
		c.ReadinessTimeout = defaultReadinessTimeout
	}
	if c.MaxLineBytes <= 0 {
		c.MaxLineBytes = defaultMaxLineBytes
	}
	if c.OutputQueue <= 0 {
		c.OutputQueue = defaultOutputQueue
	}
	if c.EventsQueue <= 0 {
		c.EventsQueue = defaultEventsQueue
	}
	if c.Redact == nil {
		c.Redact = func(line string) string { return line }
	}
	return c
}

// Supervisor manages one subprocess and restarts it after unexpected exits or
// readiness failures until Stop is called.
type Supervisor struct {
	cfg Config

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	done    chan struct{}
	ready   chan struct{}
	pid     int
	running bool

	events chan Event
	output chan OutputLine

	outputClosed atomic.Bool
	dropped      atomic.Uint64
}

// New validates cfg and constructs a supervisor. Start may be called once.
func New(cfg Config) (*Supervisor, error) {
	if cfg.Path == "" {
		return nil, errors.New("supervisor: path must not be empty")
	}
	if cfg.InitialBackoff <= 0 || cfg.MaxBackoff <= 0 || cfg.MaxBackoff < cfg.InitialBackoff {
		return nil, errors.New("supervisor: invalid backoff bounds")
	}
	if cfg.BackoffFactor < 1 {
		return nil, errors.New("supervisor: backoff factor must be >= 1")
	}
	if cfg.StopTimeout <= 0 || cfg.ReadinessTimeout <= 0 {
		return nil, errors.New("supervisor: timeouts must be positive")
	}
	cfg = cfg.withDefaults()
	return &Supervisor{
		cfg:    cfg,
		done:   make(chan struct{}),
		ready:  make(chan struct{}),
		events: make(chan Event, cfg.EventsQueue),
		output: make(chan OutputLine, cfg.OutputQueue),
	}, nil
}

// Start launches the process loop and waits until the first readiness check
// succeeds. If ctx ends first, the process is stopped and ctx.Err is returned.
func (s *Supervisor) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("supervisor: already started")
	}
	s.started = true
	runCtx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	done := s.done
	ready := s.ready
	s.mu.Unlock()

	go s.loop(runCtx)
	go s.outputPump()

	select {
	case <-ready:
		return nil
	case <-ctx.Done():
		stopCtx, stopCancel := context.WithTimeout(context.Background(), s.cfg.StopTimeout+2*time.Second)
		_ = s.Stop(stopCtx)
		stopCancel()
		return ctx.Err()
	case <-done:
		return errors.New("supervisor: stopped before becoming ready")
	}
}

// Stop cancels the loop and terminates the child process group. It is
// idempotent and safe after a failed Start.
func (s *Supervisor) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancel
	done := s.done
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.killNow()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
		return ctx.Err()
	}
}

// Done closes when the supervisor loop has fully stopped.
func (s *Supervisor) Done() <-chan struct{} { return s.done }

// Events returns the bounded lifecycle event stream. It closes after Stop.
func (s *Supervisor) Events() <-chan Event { return s.events }

// PID returns the current child PID, or zero when no process is running.
func (s *Supervisor) PID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pid
}

// Running reports whether the current spawn passed readiness.
func (s *Supervisor) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// DroppedOutput reports how many output lines were dropped because the
// consumer could not keep up.
func (s *Supervisor) DroppedOutput() uint64 { return s.dropped.Load() }

func (s *Supervisor) loop(ctx context.Context) {
	defer close(s.done)
	defer close(s.events)
	defer s.closeOutput()

	attempt := 0
	for {
		if ctx.Err() != nil {
			break
		}
		attempt++
		s.emit(Event{At: time.Now(), Type: EventStarting, Attempt: attempt})

		proc, err := startProcess(s.cfg, s.emitOutput)
		if err != nil {
			s.emit(Event{At: time.Now(), Type: EventError, Attempt: attempt, Message: s.redact(err.Error())})
			if !s.waitBackoff(ctx, attempt) {
				break
			}
			continue
		}
		s.setPID(proc.pid, false)

		readyCtx, cancel := context.WithTimeout(ctx, s.cfg.ReadinessTimeout)
		err = s.checkReady(readyCtx, proc.pid)
		cancel()
		if err != nil {
			s.emit(Event{At: time.Now(), Type: EventError, Attempt: attempt, Message: "readiness: " + s.redact(err.Error())})
			proc.terminate(s.cfg.StopTimeout)
			s.setPID(0, false)
			if !s.waitBackoff(ctx, attempt) {
				break
			}
			continue
		}

		s.setPID(proc.pid, true)
		s.emit(Event{At: time.Now(), Type: EventReady, PID: proc.pid, Attempt: attempt})
		s.markReady()
		startedAt := time.Now()

		select {
		case <-ctx.Done():
			proc.terminate(s.cfg.StopTimeout)
			s.setPID(0, false)
			break
		case exit := <-proc.done:
			s.setPID(0, false)
			s.emit(Event{
				At: time.Now(), Type: EventExited, PID: proc.pid,
				ExitCode: exit.code, Attempt: attempt, Message: exit.message,
			})
			if ctx.Err() != nil {
				break
			}
			if time.Since(startedAt) >= s.cfg.ResetAfter {
				attempt = 0
			}
			delay := s.backoff(attempt + 1)
			s.emit(Event{At: time.Now(), Type: EventRestarting, Attempt: attempt + 1, RestartIn: delay})
			if !s.waitFor(ctx, delay) {
				break
			}
			continue
		}
		break
	}

	s.setPID(0, false)
	s.emit(Event{At: time.Now(), Type: EventStopped})
}

func (s *Supervisor) checkReady(ctx context.Context, pid int) error {
	if s.cfg.Ready == nil {
		return nil
	}
	return s.cfg.Ready(ctx, pid)
}

func (s *Supervisor) markReady() {
	s.mu.Lock()
	if !isClosed(s.ready) {
		close(s.ready)
	}
	s.mu.Unlock()
}

func isClosed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (s *Supervisor) setPID(pid int, running bool) {
	s.mu.Lock()
	s.pid = pid
	s.running = running
	s.mu.Unlock()
}

func (s *Supervisor) killNow() {
	s.mu.Lock()
	pid := s.pid
	s.mu.Unlock()
	if pid > 0 {
		_ = killGroup(pid, true)
	}
}

func (s *Supervisor) waitBackoff(ctx context.Context, attempt int) bool {
	return s.waitFor(ctx, s.backoff(attempt))
}

func (s *Supervisor) waitFor(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Supervisor) backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := s.cfg.InitialBackoff
	for i := 1; i < attempt; i++ {
		next := time.Duration(float64(delay) * s.cfg.BackoffFactor)
		if next <= delay || next >= s.cfg.MaxBackoff {
			return s.cfg.MaxBackoff
		}
		delay = next
	}
	if delay > s.cfg.MaxBackoff {
		delay = s.cfg.MaxBackoff
	}
	return delay
}

func (s *Supervisor) emit(event Event) {
	select {
	case s.events <- event:
	default:
	}
}

func (s *Supervisor) emitOutput(line OutputLine) {
	if s.outputClosed.Load() {
		return
	}
	select {
	case s.output <- line:
	default:
		s.dropped.Add(1)
	}
}

func (s *Supervisor) outputPump() {
	for line := range s.output {
		if s.cfg.Output != nil {
			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						if s.cfg.Logger != nil {
							s.cfg.Logger.Error("supervisor output callback panic", "panic", fmt.Sprint(recovered))
						}
					}
				}()
				s.cfg.Output(line)
			}()
		}
	}
}

func (s *Supervisor) closeOutput() {
	if s.outputClosed.Swap(true) {
		return
	}
	close(s.output)
}

func (s *Supervisor) redact(line string) string {
	if s.cfg.Redact == nil {
		return line
	}
	return s.cfg.Redact(line)
}
