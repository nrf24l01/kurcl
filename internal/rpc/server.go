// Package rpc implements Kurcl's gRPC server and service handlers over a
// private Unix-domain socket. It depends only on the neutral contract package
// and never imports a concrete core adapter, SQLite or the daemon.
package rpc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

// defaultStopTimeout bounds Stop when the caller supplies no deadline, so a
// stuck long-lived stream can never hang shutdown forever.
const defaultStopTimeout = 5 * time.Second

// Config configures the gRPC server.
type Config struct {
	SocketPath     string
	Dependencies   contract.Dependencies
	Logger         *slog.Logger
	MaxRecvMsgSize int
	ProbeTimeout   time.Duration
	// StopTimeout bounds Stop when the caller context has no deadline.
	StopTimeout time.Duration
}

// Server serves the kurcl.v1 API on a private Unix socket.
type Server struct {
	cfg    Config
	logger *slog.Logger
	grpc   *grpc.Server

	mu        sync.Mutex
	ownership *socketOwnership
	started   bool
	stopped   bool
	serveErr  chan error
	serveDone chan struct{}

	releaseOnce sync.Once
}

// New constructs a server. It does not create the socket until Start/Serve.
func New(cfg Config) (*Server, error) {
	if cfg.SocketPath == "" {
		return nil, errors.New("rpc: socket path is required")
	}
	if err := cfg.Dependencies.Validate(); err != nil {
		return nil, err
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.MaxRecvMsgSize <= 0 {
		cfg.MaxRecvMsgSize = 16 << 20
	}
	if cfg.ProbeTimeout <= 0 {
		cfg.ProbeTimeout = 300 * time.Millisecond
	}
	if cfg.StopTimeout <= 0 {
		cfg.StopTimeout = defaultStopTimeout
	}
	server := &Server{
		cfg:       cfg,
		logger:    logger,
		serveErr:  make(chan error, 1),
		serveDone: make(chan struct{}),
	}
	server.grpc = grpc.NewServer(
		grpc.MaxRecvMsgSize(cfg.MaxRecvMsgSize),
		grpc.ChainUnaryInterceptor(unaryTraceInterceptor(logger)),
		grpc.ChainStreamInterceptor(streamTraceInterceptor(logger)),
	)
	kurclv1.RegisterDaemonServiceServer(server.grpc, &daemonServer{deps: cfg.Dependencies})
	kurclv1.RegisterNodeServiceServer(server.grpc, &nodeServer{deps: cfg.Dependencies})
	kurclv1.RegisterSubscriptionServiceServer(server.grpc, &subscriptionServer{deps: cfg.Dependencies})
	kurclv1.RegisterCoreServiceServer(server.grpc, &coreServer{deps: cfg.Dependencies})
	kurclv1.RegisterConfigServiceServer(server.grpc, &configServer{deps: cfg.Dependencies})
	kurclv1.RegisterMonitorServiceServer(server.grpc, &monitorServer{deps: cfg.Dependencies, logger: logger})
	return server, nil
}

// Start acquires exclusive socket ownership and begins serving in the
// background. A live daemon holding the same lock yields ErrSocketInUse.
func (s *Server) Start() error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("rpc: server already started")
	}
	if s.stopped {
		s.mu.Unlock()
		return errors.New("rpc: server already stopped")
	}
	s.mu.Unlock()

	ownership, err := prepareSocket(s.cfg.SocketPath, s.cfg.ProbeTimeout)
	if err != nil {
		return err
	}

	s.mu.Lock()
	if s.started || s.stopped {
		s.mu.Unlock()
		ownership.release()
		return errors.New("rpc: server state changed while starting")
	}
	s.ownership = ownership
	s.started = true
	listener := ownership.listener
	s.mu.Unlock()

	go func() {
		err := s.grpc.Serve(listener)
		if errors.Is(err, grpc.ErrServerStopped) {
			err = nil
		}
		if err != nil {
			// Unexpected serve failure: release ownership so a restart can
			// rebind. Stop also releases; sync.Once dedupes.
			s.releaseOwnership()
		}
		s.serveErr <- err
		close(s.serveDone)
	}()
	s.logger.Info("rpc server listening", "socket", s.cfg.SocketPath)
	return nil
}

// Serve starts the server and blocks until ctx is canceled or serving fails.
// Cancellation triggers a bounded graceful shutdown and returns nil.
func (s *Server) Serve(ctx context.Context) error {
	if err := s.Start(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		_ = s.Stop(context.Background())
		return nil
	case err := <-s.serveErr:
		return err
	}
}

// Stop gracefully stops the server and releases socket ownership. When ctx has
// no deadline, Config.StopTimeout bounds the wait.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.started || s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	s.mu.Unlock()

	stopCtx, cancel := s.stopContext(ctx)
	defer cancel()

	stopped := make(chan struct{})
	go func() {
		s.grpc.GracefulStop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-stopCtx.Done():
		s.grpc.Stop()
		<-stopped
	}
	select {
	case <-s.serveDone:
	case <-time.After(time.Second):
	}
	s.releaseOwnership()
	s.logger.Info("rpc server stopped", "socket", s.cfg.SocketPath)
	return nil
}

func (s *Server) stopContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx != nil {
		if _, ok := ctx.Deadline(); ok {
			return context.WithCancel(ctx)
		}
		return context.WithTimeout(ctx, s.cfg.StopTimeout)
	}
	return context.WithTimeout(context.Background(), s.cfg.StopTimeout)
}

// releaseOwnership releases the socket lock and removes only the socket this
// server created. It is idempotent.
func (s *Server) releaseOwnership() {
	s.releaseOnce.Do(func() {
		s.mu.Lock()
		ownership := s.ownership
		s.ownership = nil
		s.mu.Unlock()
		if ownership != nil {
			ownership.release()
		}
	})
}

// SocketPath returns the configured Unix socket path.
func (s *Server) SocketPath() string { return s.cfg.SocketPath }
