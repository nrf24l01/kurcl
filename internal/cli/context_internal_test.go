package cli

import (
	"context"
	"testing"
	"time"
)

func TestStreamingContextHasNoArtificialDeadline(t *testing.T) {
	ctx, cancel := streamingContext(context.Background())
	defer cancel()
	if _, ok := ctx.Deadline(); ok {
		t.Fatal("streaming context must not impose a fixed CLI deadline")
	}
	// It must still be cancelable so Close/SIGINT can stop the stream.
	if ctx.Done() == nil {
		t.Fatal("streaming context must be cancelable")
	}
}

func TestUnaryContextIsBounded(t *testing.T) {
	ctx, cancel := unaryContext(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("unary context must be bounded")
	}
	if remaining := time.Until(deadline); remaining > unaryTimeout+time.Second {
		t.Fatalf("unary deadline too far in the future: %v", remaining)
	}
}

func TestUnaryContextRespectsCallerDeadline(t *testing.T) {
	parent, parentCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer parentCancel()
	ctx, cancel := unaryContext(parent)
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("unary context lost the caller deadline")
	}
	if remaining := time.Until(deadline); remaining > 6*time.Second {
		t.Fatalf("caller deadline not respected: %v", remaining)
	}
}
