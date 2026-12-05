package rpc

import (
	"context"
	"testing"
	"time"
)

func TestStopContextIsBoundedWithoutCallerDeadline(t *testing.T) {
	server := &Server{cfg: Config{StopTimeout: 200 * time.Millisecond}}
	ctx, cancel := server.stopContext(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("stop context must be bounded when the caller has no deadline")
	}
	if remaining := time.Until(deadline); remaining > time.Second {
		t.Fatalf("stop deadline too far in the future: %v", remaining)
	}
}

func TestStopContextRespectsCallerDeadline(t *testing.T) {
	server := &Server{cfg: Config{StopTimeout: time.Minute}}
	parent, parentCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer parentCancel()
	ctx, cancel := server.stopContext(parent)
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("stop context lost the caller deadline")
	}
	if remaining := time.Until(deadline); remaining > time.Second {
		t.Fatalf("caller stop deadline not respected: %v", remaining)
	}
}
