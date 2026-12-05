// Package rpc implements Kurcl's gRPC server and service handlers over a
// private Unix-domain socket. It depends only on the neutral contract package
// and never imports a concrete core adapter, SQLite or the daemon.
package rpc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"google.golang.org/grpc"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

// Config configures the gRPC server.
type Config struct {
	SocketPath     string
	Dependencies   contract.Dependencies
	Logger         *slog.Logger
	MaxRecvMsgSize int
	ProbeTimeout   time.Duration
}

// Server serves the kurcl.v1 API on a private Unix socket.
type Server struct {
	cfg    Config
	logger *slog.Logger
	grpc   *grpc.Server

	mu         sync.Mutex
	listener   net.Listener
	socketInfo os.FileInfo
	started    bool
	stopped    bool
	serveErr   chan error
	serveDone  chan struct{}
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

// Start prepares the private socket and begins serving in the background.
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

	listener, info, err := prepareSocket(s.cfg.SocketPath, s.cfg.ProbeTimeout)
	if err != nil {
		return err
	}

	s.mu.Lock()
	if s.started || s.stopped {
		s.mu.Unlock()
		_ = listener.Close()
		removeOwnedSocket(s.cfg.SocketPath, info)
		return errors.New("rpc: server state changed while starting")
	}
	s.listener = listener
	s.socketInfo = info
	s.started = true
	s.mu.Unlock()

	go func() {
		err := s.grpc.Serve(listener)
		if errors.Is(err, grpc.ErrServerStopped) {
			err = nil
		}
		removeOwnedSocket(s.cfg.SocketPath, info)
		s.serveErr <- err
		close(s.serveDone)
	}()
	s.logger.Info("rpc server listening", "socket", s.cfg.SocketPath)
	return nil
}

// Serve starts the server and blocks until ctx is canceled or serving fails.
// Cancellation triggers a graceful shutdown and returns nil.
func (s *Server) Serve(ctx context.Context) error {
	if err := s.Start(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Stop(stopCtx)
		return nil
	case err := <-s.serveErr:
		return err
	}
}

// Stop gracefully stops the server and removes the socket it created.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.started || s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	info := s.socketInfo
	s.mu.Unlock()

	stopped := make(chan struct{})
	go func() {
		s.grpc.GracefulStop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-ctx.Done():
		s.grpc.Stop()
		<-stopped
	}
	select {
	case <-s.serveDone:
	case <-time.After(time.Second):
	}
	removeOwnedSocket(s.cfg.SocketPath, info)
	s.logger.Info("rpc server stopped", "socket", s.cfg.SocketPath)
	return nil
}

// SocketPath returns the configured Unix socket path.
func (s *Server) SocketPath() string { return s.cfg.SocketPath }
