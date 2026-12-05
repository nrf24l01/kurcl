package supervisor

import "time"

// EventType is a normalized supervisor lifecycle event.
type EventType string

const (
	EventStarting   EventType = "starting"
	EventReady      EventType = "ready"
	EventExited     EventType = "exited"
	EventRestarting EventType = "restarting"
	EventStopped    EventType = "stopped"
	EventError      EventType = "error"
)

// Event describes a supervisor transition. Messages are already redacted and
// safe to log.
type Event struct {
	At        time.Time
	Type      EventType
	PID       int
	ExitCode  int
	Attempt   int
	RestartIn time.Duration
	Message   string
}

// Stream identifies a child output stream.
type Stream string

const (
	StreamStdout Stream = "stdout"
	StreamStderr Stream = "stderr"
)

// OutputLine is one redacted, length-bounded child output line.
type OutputLine struct {
	At     time.Time
	Stream Stream
	Line   string
}
