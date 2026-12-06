package client

import (
	"context"
	"errors"
	"fmt"
	"io"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

// ErrDaemonUnavailable means the Unix socket could not be reached. It is
// distinct from a typed RPC error returned by a running daemon.
var ErrDaemonUnavailable = errors.New("kurcl: daemon unavailable")

// ErrResyncRequired means the requested event/log cursor is outside the bounded
// replay window (or belongs to a previous snapshot). The caller must fetch a
// fresh snapshot and restart the stream from its cursor.
var ErrResyncRequired = errors.New("kurcl: resync required")

// RPCError is a typed daemon error. Message is already sanitized by the server.
type RPCError struct {
	Code        kurclv1.ErrorCode
	GRPCCode    codes.Code
	Message     string
	Operation   string
	TraceID     string
	Retryable   bool
	FieldErrors []*kurclv1.FieldError
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	prefix := e.GRPCCode.String()
	if e.Operation != "" {
		prefix = e.Operation + ": " + prefix
	}
	if e.Message == "" {
		return prefix
	}
	return prefix + ": " + e.Message
}

// IsDaemonUnavailable reports whether err means the daemon could not be
// reached (as opposed to an operation error from a running daemon).
func IsDaemonUnavailable(err error) bool {
	return errors.Is(err, ErrDaemonUnavailable)
}

// IsResyncRequired reports a typed cursor/resync failure.
func IsResyncRequired(err error) bool {
	return errors.Is(err, ErrResyncRequired)
}

// IsCoreUnavailable reports a typed core-side unavailability returned by a
// running daemon (the daemon is up but the managed core is not). It lets the
// CLI give core-specific remediation instead of the daemon-start hint.
func IsCoreUnavailable(err error) bool {
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	switch rpcErr.Code {
	case kurclv1.ErrorCode_ERROR_CODE_CORE_UNAVAILABLE,
		kurclv1.ErrorCode_ERROR_CODE_CORE_NOT_READY:
		return true
	}
	return false
}

func wrapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, io.EOF) {
		return io.EOF
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	for _, detail := range st.Details() {
		if typed, ok := detail.(*kurclv1.ErrorDetail); ok {
			if typed.GetCode() == kurclv1.ErrorCode_ERROR_CODE_RESYNC_REQUIRED {
				return fmt.Errorf("%w: %s", ErrResyncRequired, typed.GetMessage())
			}
			return &RPCError{
				Code:        typed.GetCode(),
				GRPCCode:    st.Code(),
				Message:     typed.GetMessage(),
				Operation:   typed.GetOperation(),
				TraceID:     typed.GetTraceId(),
				Retryable:   typed.GetRetryable(),
				FieldErrors: typed.GetFieldErrors(),
			}
		}
	}
	if st.Code() == codes.Canceled {
		return context.Canceled
	}
	if st.Code() == codes.DeadlineExceeded {
		return context.DeadlineExceeded
	}
	if st.Code() == codes.Unavailable {
		// Reached only when the server attached no structured ErrorDetail, i.e.
		// a transport-level failure: the daemon socket is unreachable. A typed
		// application error such as CORE_UNAVAILABLE carries an ErrorDetail and
		// is returned above as an RPCError, so it is never misreported here.
		return fmt.Errorf("%w: %s", ErrDaemonUnavailable, st.Message())
	}
	return &RPCError{
		GRPCCode: st.Code(),
		Message:  st.Message(),
	}
}

func wrapStreamError(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return err
	}
	return wrapError(err)
}
