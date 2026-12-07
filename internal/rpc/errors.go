package rpc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/events"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/subscription/parser"
)

type traceContextKey struct{}

func withTraceID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceContextKey{}, id)
}

func traceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(traceContextKey{}).(string); ok {
		return id
	}
	return ""
}

func newTraceID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

var (
	urlPattern = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)

	// Header-style credentials with a name separator: redact the entire header
	// value up to the end of the line. Covers "Authorization: Bearer <token>",
	// "Proxy-Authorization: Basic <b64>", "Cookie: a=b; c=d" and "Set-Cookie: …"
	// where the secret is not the first whitespace-delimited token. [ \t]* keeps
	// the match from crossing a line break before the separator; (?m) bounds the
	// value at end-of-line.
	authHeaderPattern = regexp.MustCompile(`(?im)\b((?:proxy-)?authorization|set-cookie|cookie)\b[ \t]*[:=][^\r\n]*`)

	// Scheme-prefixed credentials without a name separator, e.g. the non-standard
	// "Authorization Bearer <token>" or "Proxy-Authorization Basic <b64>" seen in
	// free-form error/log text.
	authSchemePattern = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization)\b[ \t]+(?:bearer|basic|digest|token|bot)[ \t]+[^\s,;]+`)

	// key=value / key: value secrets. The value stops at whitespace, comma or
	// semicolon. This covers password=..., token: ..., api_key=..., etc.
	secretPattern = regexp.MustCompile(`(?i)\b(password|passwd|pass|token|secret|uuid|session|api[_-]?key|access[_-]?key|private[_-]?key|credential)\b(\s*[=:]\s*)([^\s,;]+)`)
)

// sanitizeMessage removes URLs and credential-bearing header/assignment values
// from error text before it reaches a client or log. It is deliberately
// conservative: it may redact more than strictly necessary, but never leaves an
// auth scheme's token (Bearer/Basic) or a multi-part cookie value intact.
func sanitizeMessage(message string) string {
	message = strings.TrimSpace(message)
	if message == "" {
		return ""
	}
	message = urlPattern.ReplaceAllString(message, "<redacted-url>")
	message = authHeaderPattern.ReplaceAllString(message, "$1: <redacted>")
	message = authSchemePattern.ReplaceAllString(message, "$1: <redacted>")
	message = secretPattern.ReplaceAllString(message, "$1$2<redacted>")
	return message
}

func statusError(ctx context.Context, operation string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := status.FromError(err); ok {
		// Preserve an already typed gRPC error. Handlers normally construct
		// errors through this helper, but stream callbacks may return one.
		return err
	}

	code, detailCode, retryable := classifyError(err)
	message := sanitizeMessage(err.Error())
	if message == "" {
		message = strings.ToLower(code.String())
	}
	detail := &kurclv1.ErrorDetail{
		Code:      detailCode,
		Message:   message,
		TraceId:   traceIDFromContext(ctx),
		Operation: operation,
		Retryable: retryable,
	}
	if validation, ok := asValidationError(err); ok {
		// FieldError.Redacted accurately means "the rejected value was withheld":
		// this server never populates RejectedValue (it would echo user input,
		// which may be a credential/URI), so Redacted=true is the truthful flag
		// for every field error rather than a claim about the field's sensitivity.
		detail.FieldErrors = []*kurclv1.FieldError{{
			Field:         validation.Field,
			Issue:         validation.Issue,
			RejectedValue: "",
			Redacted:      true,
		}}
	}
	typed, withErr := status.New(code, message).WithDetails(detail)
	if withErr != nil {
		return status.Error(code, message)
	}
	return typed.Err()
}

func asValidationError(err error) (*node.ValidationError, bool) {
	var validation *node.ValidationError
	if errors.As(err, &validation) {
		return validation, true
	}
	return nil, false
}

func classifyError(err error) (codes.Code, kurclv1.ErrorCode, bool) {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, core.ErrCanceled):
		return codes.Canceled, kurclv1.ErrorCode_ERROR_CODE_CANCELED, false
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, core.ErrTimeout):
		return codes.DeadlineExceeded, kurclv1.ErrorCode_ERROR_CODE_TIMEOUT, true
	case errors.Is(err, contract.ErrUnsupported), errors.Is(err, core.ErrUnsupported):
		return codes.Unimplemented, kurclv1.ErrorCode_ERROR_CODE_UNSUPPORTED, false
	case errors.Is(err, storage.ErrRevisionConflict), errors.Is(err, contract.ErrConfigConflict):
		return codes.Aborted, kurclv1.ErrorCode_ERROR_CODE_REVISION_CONFLICT, false
	case errors.Is(err, contract.ErrConfigValidation):
		return codes.InvalidArgument, kurclv1.ErrorCode_ERROR_CODE_VALIDATION_FAILED, false
	case errors.Is(err, events.ErrResyncRequired):
		return codes.FailedPrecondition, kurclv1.ErrorCode_ERROR_CODE_RESYNC_REQUIRED, false
	case errors.Is(err, storage.ErrNotFound), errors.Is(err, core.ErrNotFound):
		return codes.NotFound, kurclv1.ErrorCode_ERROR_CODE_NOT_FOUND, false
	case errors.Is(err, storage.ErrConflict):
		return codes.AlreadyExists, kurclv1.ErrorCode_ERROR_CODE_CONFLICT, false
	case errors.Is(err, storage.ErrInvalid), errors.Is(err, core.ErrInvalidConfig),
		errors.Is(err, parser.ErrEmptyPayload), errors.Is(err, parser.ErrUnsupportedFormat),
		errors.Is(err, parser.ErrLimitExceeded):
		return codes.InvalidArgument, kurclv1.ErrorCode_ERROR_CODE_VALIDATION_FAILED, false
	case errors.Is(err, core.ErrNotReady):
		return codes.FailedPrecondition, kurclv1.ErrorCode_ERROR_CODE_CORE_NOT_READY, true
	case errors.Is(err, core.ErrUnavailable):
		return codes.Unavailable, kurclv1.ErrorCode_ERROR_CODE_CORE_UNAVAILABLE, true
	case errors.Is(err, core.ErrRejected):
		return codes.FailedPrecondition, kurclv1.ErrorCode_ERROR_CODE_FAIL_CLOSED, false
	case errors.Is(err, core.ErrNoSelection):
		return codes.FailedPrecondition, kurclv1.ErrorCode_ERROR_CODE_NO_AVAILABLE_NODES, true
	}
	var validation *node.ValidationError
	if errors.As(err, &validation) {
		return codes.InvalidArgument, kurclv1.ErrorCode_ERROR_CODE_VALIDATION_FAILED, false
	}
	var entry parser.EntryError
	if errors.As(err, &entry) {
		return codes.InvalidArgument, kurclv1.ErrorCode_ERROR_CODE_VALIDATION_FAILED, false
	}
	return codes.Internal, kurclv1.ErrorCode_ERROR_CODE_INTERNAL, false
}

func unsupportedError(ctx context.Context, operation, feature string) error {
	return statusError(ctx, operation, fmt.Errorf("%w: %s is not supported by the current core/daemon", contract.ErrUnsupported, feature))
}

func invalidArgument(ctx context.Context, operation, message string) error {
	return statusError(ctx, operation, fmt.Errorf("%w: %s", storage.ErrInvalid, message))
}

func notFound(ctx context.Context, operation, message string) error {
	return statusError(ctx, operation, fmt.Errorf("%w: %s", storage.ErrNotFound, message))
}
