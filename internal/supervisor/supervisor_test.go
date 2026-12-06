package supervisor_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/supervisor"
)

// TestSupervisorHelperProcess is re-executed as a child process by the tests.
// It is not a real test and exits immediately when not invoked by the helper.
func TestSupervisorHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	mode := os.Getenv("HELPER_MODE")
	switch mode {
	case "sleep":
		fmt.Println("helper-ready")
		for {
			time.Sleep(time.Hour)
		}
	case "exit":
		fmt.Println("helper-exiting")
		os.Exit(3)
	case "ignore-term":
		signal.Ignore(syscall.SIGTERM)
		fmt.Println("helper-ignoring-term")
		for {
			time.Sleep(time.Hour)
		}
	case "output":
		fmt.Println("secret-token")
		fmt.Println(strings.Repeat("x", 200))
		fmt.Println("after-output")
		for {
			time.Sleep(time.Hour)
		}
	case "spam":
		for i := 0; i < 200; i++ {
			fmt.Printf("line-%d\n", i)
		}
		for {
			time.Sleep(time.Hour)
		}
	case "output-exit":
		fmt.Println("first-line")
		fmt.Println("second-line")
		os.Exit(0)
	default:
		fmt.Fprintln(os.Stderr, "unknown helper mode")
		os.Exit(2)
	}
}

func helperConfig(t *testing.T, mode string) supervisor.Config {
	t.Helper()
	return supervisor.Config{
		Name:             "helper",
		Path:             os.Args[0],
		Args:             []string{"-test.run=TestSupervisorHelperProcess", "--"},
		Env:              []string{"GO_WANT_HELPER_PROCESS=1", "HELPER_MODE=" + mode},
		InitialBackoff:   10 * time.Millisecond,
		MaxBackoff:       40 * time.Millisecond,
		BackoffFactor:    2,
		ResetAfter:       300 * time.Millisecond,
		StopTimeout:      200 * time.Millisecond,
		ReadinessTimeout: 2 * time.Second,
		OutputQueue:      64,
		EventsQueue:      128,
	}
}

func waitEvent(t *testing.T, events <-chan supervisor.Event, want supervisor.EventType) supervisor.Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatalf("event channel closed before %s", want)
			}
			if event.Type == want {
				return event
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s event", want)
		}
	}
}

func processGone(t *testing.T, pid int) bool {
	t.Helper()
	if pid <= 0 {
		return true
	}
	err := syscall.Kill(pid, 0)
	return errors.Is(err, syscall.ESRCH)
}

func TestStartReadyStop(t *testing.T) {
	cfg := helperConfig(t, "sleep")
	var readyPID atomic.Int32
	cfg.Ready = func(ctx context.Context, pid int) error {
		readyPID.Store(int32(pid))
		return nil
	}
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if !sup.Running() {
		t.Fatalf("Running() = false after Start")
	}
	pid := sup.PID()
	if pid <= 0 {
		t.Fatalf("PID() = %d", pid)
	}
	if int(readyPID.Load()) != pid {
		t.Fatalf("readiness pid = %d, PID() = %d", readyPID.Load(), pid)
	}

	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if sup.Running() {
		t.Fatalf("Running() = true after Stop")
	}
	if !processGone(t, pid) {
		t.Fatalf("process %d still exists after Stop", pid)
	}
	select {
	case <-sup.Done():
	case <-time.After(time.Second):
		t.Fatalf("Done() did not close after Stop")
	}
}

func TestStopIsIdempotent(t *testing.T) {
	cfg := helperConfig(t, "sleep")
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("first Stop() error = %v", err)
	}
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("second Stop() error = %v", err)
	}
}

func TestRestartAfterUnexpectedExit(t *testing.T) {
	cfg := helperConfig(t, "exit")
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events := sup.Events()

	var collected []supervisor.Event
	var mu sync.Mutex
	done := make(chan struct{})
	go func() {
		defer close(done)
		for event := range events {
			mu.Lock()
			collected = append(collected, event)
			mu.Unlock()
		}
	}()

	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	deadline := time.After(5 * time.Second)
	for {
		mu.Lock()
		exits := 0
		restarts := 0
		for _, event := range collected {
			if event.Type == supervisor.EventExited {
				exits++
				if event.ExitCode != 3 {
					t.Fatalf("exit code = %d, want 3", event.ExitCode)
				}
			}
			if event.Type == supervisor.EventRestarting {
				restarts++
			}
		}
		mu.Unlock()
		if exits >= 2 && restarts >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("did not observe enough restart events: %+v", collected)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	<-done
}

func TestReadinessFailureRetriesWithBackoff(t *testing.T) {
	cfg := helperConfig(t, "sleep")
	var attempts atomic.Int32
	cfg.Ready = func(ctx context.Context, pid int) error {
		if attempts.Add(1) < 3 {
			return errors.New("controller not ready")
		}
		return nil
	}
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if attempts.Load() < 3 {
		t.Fatalf("readiness attempts = %d, want >= 3", attempts.Load())
	}
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestStopEscalatesToKillWhenProcessIgnoresTerm(t *testing.T) {
	cfg := helperConfig(t, "ignore-term")
	cfg.StopTimeout = 150 * time.Millisecond
	readyLine := make(chan struct{})
	var once sync.Once
	cfg.Output = func(line supervisor.OutputLine) {
		if strings.Contains(line.Line, "helper-ignoring-term") {
			once.Do(func() { close(readyLine) })
		}
	}
	cfg.Ready = func(ctx context.Context, pid int) error {
		select {
		case <-readyLine:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	pid := sup.PID()
	started := time.Now()
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if elapsed := time.Since(started); elapsed < cfg.StopTimeout {
		t.Fatalf("Stop() returned after %s, expected escalation after %s", elapsed, cfg.StopTimeout)
	}
	if !processGone(t, pid) {
		t.Fatalf("process %d still exists after forced stop", pid)
	}
}

func TestOutputRedactionAndLineBound(t *testing.T) {
	cfg := helperConfig(t, "output")
	cfg.MaxLineBytes = 32
	cfg.Redact = func(line string) string {
		return strings.ReplaceAll(line, "secret-token", "[redacted]")
	}
	lines := make(chan supervisor.OutputLine, 32)
	cfg.Output = func(line supervisor.OutputLine) {
		lines <- line
	}
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	var seen []string
	deadline := time.After(3 * time.Second)
	for len(seen) < 3 {
		select {
		case line := <-lines:
			if len(line.Line) > cfg.MaxLineBytes {
				t.Fatalf("line length = %d, want <= %d", len(line.Line), cfg.MaxLineBytes)
			}
			seen = append(seen, line.Line)
		case <-deadline:
			t.Fatalf("output lines = %v", seen)
		}
	}
	joined := strings.Join(seen, "\n")
	if strings.Contains(joined, "secret-token") {
		t.Fatalf("output leaked secret: %q", joined)
	}
	if !strings.Contains(joined, "[redacted]") {
		t.Fatalf("output did not apply redaction: %q", joined)
	}
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestTrailingOutputIsNotLostBeforeWait(t *testing.T) {
	cfg := helperConfig(t, "output-exit")
	lines := make(chan supervisor.OutputLine, 8)
	cfg.Output = func(line supervisor.OutputLine) { lines <- line }
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	var seen []string
	deadline := time.After(3 * time.Second)
	for len(seen) < 2 {
		select {
		case line := <-lines:
			seen = append(seen, line.Line)
		case <-deadline:
			t.Fatalf("trailing output = %v", seen)
		}
	}
	if seen[0] != "first-line" || seen[1] != "second-line" {
		t.Fatalf("trailing output = %v", seen)
	}
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestOutputQueueBoundsDrops(t *testing.T) {
	cfg := helperConfig(t, "spam")
	cfg.OutputQueue = 8
	block := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	cfg.Output = func(line supervisor.OutputLine) {
		once.Do(func() { close(block) })
		<-release
	}
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	<-block
	deadline := time.After(2 * time.Second)
	for sup.DroppedOutput() == 0 {
		select {
		case <-deadline:
			close(release)
			t.Fatalf("DroppedOutput() stayed 0 with a blocked consumer")
		case <-time.After(5 * time.Millisecond):
		}
	}
	close(release)
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestStartContextCancellationStopsProcess(t *testing.T) {
	cfg := helperConfig(t, "sleep")
	ready := make(chan struct{})
	cfg.Ready = func(ctx context.Context, pid int) error {
		close(ready)
		<-ctx.Done()
		return ctx.Err()
	}
	sup, err := supervisor.New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	err = sup.Start(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Start() error = %v, want DeadlineExceeded", err)
	}
	if sup.Running() {
		t.Fatalf("Running() = true after canceled Start")
	}
}

func TestRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*supervisor.Config)
	}{
		{"missing path", func(c *supervisor.Config) { c.Path = "" }},
		{"bad backoff", func(c *supervisor.Config) { c.InitialBackoff = 0 }},
		{"bad max backoff", func(c *supervisor.Config) { c.MaxBackoff = time.Millisecond }},
		{"bad stop timeout", func(c *supervisor.Config) { c.StopTimeout = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := helperConfig(t, "sleep")
			tt.mutate(&cfg)
			if _, err := supervisor.New(cfg); err == nil {
				t.Fatalf("New() error = nil, want validation error")
			}
		})
	}
}
