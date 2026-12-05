package core

import (
	"context"
	"errors"
)

// ErrorKind is a stable machine-readable failure category.
type ErrorKind string

const (
	ErrorKindUnsupported   ErrorKind = "unsupported"
	ErrorKindNotReady      ErrorKind = "not_ready"
	ErrorKindUnavailable   ErrorKind = "unavailable"
	ErrorKindInvalidConfig ErrorKind = "invalid_config"
	ErrorKindTimeout       ErrorKind = "timeout"
	ErrorKindCanceled      ErrorKind = "canceled"
	ErrorKindRejected      ErrorKind = "rejected"
	ErrorKindNotFound      ErrorKind = "not_found"
	ErrorKindNoSelection   ErrorKind = "no_selection"
	ErrorKindInternal      ErrorKind = "internal"
)

var (
	ErrUnsupported   = errors.New("core: unsupported capability")
	ErrNotReady      = errors.New("core: not ready")
	ErrUnavailable   = errors.New("core: unavailable")
	ErrInvalidConfig = errors.New("core: invalid configuration")
	ErrTimeout       = errors.New("core: timeout")
	ErrCanceled      = errors.New("core: canceled")
	ErrRejected      = errors.New("core: rejected")
	ErrNotFound      = errors.New("core: not found")
	ErrNoSelection   = errors.New("core: no selection")
	ErrInternal      = errors.New("core: internal error")
)

// Error is a typed core failure. Callers must use errors.Is/As and IsKind,
// never string matching.
type Error struct {
	Kind      ErrorKind
	Op        string
	Cause     error
	Detail    string
	Retryable bool
}

// NewError constructs a typed error with default retryability for its kind.
func NewError(kind ErrorKind, op string, cause error, detail string) *Error {
	return &Error{
		Kind:      kind,
		Op:        op,
		Cause:     cause,
		Detail:    detail,
		Retryable: defaultRetryable(kind),
	}
}

func (e *Error) Error() string {
	message := string(e.Kind)
	if e.Op != "" {
		message = e.Op + ": " + message
	}
	if e.Detail != "" {
		message += ": " + e.Detail
	}
	if e.Cause != nil && e.Detail == "" {
		message += ": " + e.Cause.Error()
	}
	return message
}

// Unwrap exposes the cause to errors.Is/As.
func (e *Error) Unwrap() error { return e.Cause }

// Is maps the typed kind onto its sentinel so errors.Is works across packages.
func (e *Error) Is(target error) bool {
	switch e.Kind {
	case ErrorKindUnsupported:
		return target == ErrUnsupported
	case ErrorKindNotReady:
		return target == ErrNotReady
	case ErrorKindUnavailable:
		return target == ErrUnavailable
	case ErrorKindInvalidConfig:
		return target == ErrInvalidConfig
	case ErrorKindTimeout:
		return target == ErrTimeout || target == context.DeadlineExceeded
	case ErrorKindCanceled:
		return target == ErrCanceled || target == context.Canceled
	case ErrorKindRejected:
		return target == ErrRejected
	case ErrorKindNotFound:
		return target == ErrNotFound
	case ErrorKindNoSelection:
		return target == ErrNoSelection
	case ErrorKindInternal:
		return target == ErrInternal
	}
	return false
}

// IsKind reports whether err is a typed core error of kind.
func IsKind(err error, kind ErrorKind) bool {
	var typed *Error
	return errors.As(err, &typed) && typed.Kind == kind
}

// IsCanceled reports context cancellation or a typed canceled error.
func IsCanceled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, ErrCanceled)
}

// IsTimeout reports deadline expiry or a typed timeout error.
func IsTimeout(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTimeout)
}

func defaultRetryable(kind ErrorKind) bool {
	switch kind {
	case ErrorKindNotReady, ErrorKindUnavailable, ErrorKindTimeout:
		return true
	}
	return false
}

func invalidConfig(op, detail string) error {
	return NewError(ErrorKindInvalidConfig, op, nil, detail)
}
