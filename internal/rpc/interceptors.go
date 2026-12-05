package rpc

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type traceServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *traceServerStream) Context() context.Context { return s.ctx }

func unaryTraceInterceptor(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		traceID := newTraceID()
		ctx = withTraceID(ctx, traceID)
		start := time.Now()
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("rpc handler panic", "method", info.FullMethod, "trace_id", traceID,
					"panic", sanitizeMessage(toString(recovered)))
				err = status.Error(codes.Internal, "internal error")
			}
			logRPC(logger, info.FullMethod, traceID, time.Since(start), err)
		}()
		return handler(ctx, req)
	}
}

func streamTraceInterceptor(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		traceID := newTraceID()
		wrapped := &traceServerStream{ServerStream: stream, ctx: withTraceID(stream.Context(), traceID)}
		start := time.Now()
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("rpc stream handler panic", "method", info.FullMethod, "trace_id", traceID,
					"panic", sanitizeMessage(toString(recovered)), "stack", string(debug.Stack()))
				err = status.Error(codes.Internal, "internal error")
			}
			logRPC(logger, info.FullMethod, traceID, time.Since(start), err)
		}()
		return handler(srv, wrapped)
	}
}

func logRPC(logger *slog.Logger, method, traceID string, duration time.Duration, err error) {
	if logger == nil {
		return
	}
	attributes := []any{
		"method", method,
		"trace_id", traceID,
		"duration_ms", duration.Milliseconds(),
	}
	if err != nil {
		code := status.Code(err)
		attributes = append(attributes, "code", code.String(), "error", sanitizeMessage(err.Error()))
		logger.Warn("rpc call failed", attributes...)
		return
	}
	logger.Debug("rpc call completed", attributes...)
}

func toString(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	if err, ok := value.(error); ok {
		return err.Error()
	}
	return "non-string panic value"
}
