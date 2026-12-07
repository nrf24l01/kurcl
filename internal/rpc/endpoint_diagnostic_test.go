package rpc_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/rpc"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/rpc/rpctest"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/pkg/client"
)

func intPointer(value int) *int { return &value }

func requireDiagnosticRPCError(t *testing.T, err error, want codes.Code) *client.RPCError {
	t.Helper()
	var rpcErr *client.RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("error = %T %v, want *client.RPCError", err, err)
	}
	if rpcErr.GRPCCode != want {
		t.Fatalf("gRPC code = %v, want %v (error %v)", rpcErr.GRPCCode, want, err)
	}
	return rpcErr
}

func TestNodeDiagnoseStreamsTypedEventsAndFinalResult(t *testing.T) {
	fake := rpctest.New()
	httpsStatus := 403
	fake.EndpointDiagnosticEvents = []contract.EndpointDiagnosticEvent{
		{
			NodeID: "node-a", Scheme: "https", Stage: "response", Address: "127.0.0.1", Port: 443,
			Text: "* HTTP/1.1 403 Forbidden", Elapsed: 12 * time.Millisecond, Status: &httpsStatus,
		},
		{
			NodeID: "node-a",
			Final: &contract.EndpointDiagnosticResult{
				NodeID: "node-a", Name: "site.test", Addresses: []string{"127.0.0.1"},
				Attempts: []contract.EndpointDiagnosticAttempt{
					{
						Scheme: "https", Address: "127.0.0.1", Port: 443, Outcome: "tls",
						ExitCode: 60, Error: "certificate verify failed",
						Elapsed: 30 * time.Millisecond, NameLookup: time.Millisecond,
						Connect: 2 * time.Millisecond, TLSHandshake: 10 * time.Millisecond,
					},
					{
						Scheme: "http", Address: "127.0.0.1", Port: 80, Outcome: "complete",
						Status: intPointer(200), ExitCode: 0,
						Elapsed: 25 * time.Millisecond, NameLookup: time.Millisecond,
						Connect: 2 * time.Millisecond, FirstByte: 15 * time.Millisecond,
					},
				},
				Elapsed: 60 * time.Millisecond, Truncated: true,
			},
		},
	}
	cl, _ := setup(t, fake)

	stream, err := cl.DiagnoseEndpoint(context.Background(), &kurclv1.DiagnoseEndpointRequest{NodeId: "node-a"})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint: %v", err)
	}
	defer stream.Close()

	first, err := stream.Recv()
	if err != nil {
		t.Fatalf("first Recv: %v", err)
	}
	if first.GetNodeId() != "node-a" || first.GetScheme() != kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS ||
		first.GetStage() != kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESPONSE {
		t.Fatalf("first event = %+v", first)
	}
	if first.GetAddress() != "127.0.0.1" || first.GetPort() != 443 || first.GetText() == "" {
		t.Fatalf("first event fields = %+v", first)
	}
	if first.HttpStatus == nil || *first.HttpStatus != 403 {
		t.Fatalf("first status = %+v", first.HttpStatus)
	}
	if first.GetElapsed().AsDuration() != 12*time.Millisecond {
		t.Fatalf("first elapsed = %s", first.GetElapsed().AsDuration())
	}

	finalEvent, err := stream.Recv()
	if err != nil {
		t.Fatalf("final Recv: %v", err)
	}
	final := finalEvent.GetFinal()
	if final == nil || final.GetNodeId() != "node-a" || final.GetName() != "site.test" {
		t.Fatalf("final = %+v", final)
	}
	if len(final.GetAttempts()) != 2 {
		t.Fatalf("attempts = %+v", final.GetAttempts())
	}
	httpsAttempt := final.GetAttempts()[0]
	if httpsAttempt.GetScheme() != kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS ||
		httpsAttempt.GetOutcome() != kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS ||
		httpsAttempt.GetExitCode() != 60 || httpsAttempt.HttpStatus != nil {
		t.Fatalf("https attempt = %+v", httpsAttempt)
	}
	if httpsAttempt.GetTlsHandshake().AsDuration() != 10*time.Millisecond {
		t.Fatalf("https tls timing = %s", httpsAttempt.GetTlsHandshake().AsDuration())
	}
	httpAttempt := final.GetAttempts()[1]
	if httpAttempt.GetScheme() != kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP ||
		httpAttempt.GetOutcome() != kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE ||
		httpAttempt.HttpStatus == nil || *httpAttempt.HttpStatus != 200 {
		t.Fatalf("http attempt = %+v", httpAttempt)
	}
	if !final.GetTruncated() {
		t.Fatalf("final truncation flag lost")
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("final Recv error = %v, want EOF", err)
	}
}

func TestNodeDiagnoseRejectsMissingID(t *testing.T) {
	fake := rpctest.New()
	fake.EndpointDiagnosticEvents = []contract.EndpointDiagnosticEvent{{NodeID: "node-a"}}
	cl, _ := setup(t, fake)
	stream, err := cl.DiagnoseEndpoint(context.Background(), &kurclv1.DiagnoseEndpointRequest{})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint: %v", err)
	}
	defer stream.Close()
	_, err = stream.Recv()
	requireDiagnosticRPCError(t, err, codes.InvalidArgument)
}

func TestNodeDiagnoseUnsupportedFakeIsTypedUnimplemented(t *testing.T) {
	cl, _ := setup(t, rpctest.New())
	stream, err := cl.DiagnoseEndpoint(context.Background(), &kurclv1.DiagnoseEndpointRequest{NodeId: "node-a"})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint: %v", err)
	}
	defer stream.Close()
	_, err = stream.Recv()
	rpcErr := requireDiagnosticRPCError(t, err, codes.Unimplemented)
	if rpcErr.Code != kurclv1.ErrorCode_ERROR_CODE_UNSUPPORTED {
		t.Fatalf("typed error code = %v, want UNSUPPORTED", rpcErr.Code)
	}
}

func TestNodeDiagnoseMapsUnknownNode(t *testing.T) {
	fake := rpctest.New()
	fake.SetError("DiagnoseEndpoint", fmt.Errorf("%w: node missing", storage.ErrNotFound))
	cl, _ := setup(t, fake)
	stream, err := cl.DiagnoseEndpoint(context.Background(), &kurclv1.DiagnoseEndpointRequest{NodeId: "missing"})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint: %v", err)
	}
	defer stream.Close()
	_, err = stream.Recv()
	requireDiagnosticRPCError(t, err, codes.NotFound)
}

func TestNodeDiagnoseClientCloseCancelsDaemonWork(t *testing.T) {
	fake := rpctest.New()
	emitted := make(chan struct{})
	canceled := make(chan struct{})
	fake.EndpointDiagnosticsFunc = func(ctx context.Context, _ string, emit func(contract.EndpointDiagnosticEvent) error) error {
		if err := emit(contract.EndpointDiagnosticEvent{NodeID: "node-a", Scheme: "https", Stage: "tls", Text: "* TLS"}); err != nil {
			return err
		}
		close(emitted)
		<-ctx.Done()
		close(canceled)
		return ctx.Err()
	}
	cl, _ := setup(t, fake)
	stream, err := cl.DiagnoseEndpoint(context.Background(), &kurclv1.DiagnoseEndpointRequest{NodeId: "node-a"})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint: %v", err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatalf("first Recv: %v", err)
	}
	select {
	case <-emitted:
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not emit the first event")
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("client Close did not cancel daemon diagnostic work")
	}
}

func TestNodeDiagnosePreserves500AsResponseAndOptionalStatus(t *testing.T) {
	fake := rpctest.New()
	fake.EndpointDiagnosticEvents = []contract.EndpointDiagnosticEvent{{
		NodeID: "node-a",
		Final: &contract.EndpointDiagnosticResult{
			NodeID: "node-a", Name: "site.test",
			Attempts: []contract.EndpointDiagnosticAttempt{
				{Scheme: "https", Address: "127.0.0.1", Port: 443, Outcome: "complete", Status: intPointer(500)},
				{Scheme: "http", Address: "127.0.0.1", Port: 80, Outcome: "tcp", Error: "connection refused"},
			},
		},
	}}
	cl, _ := setup(t, fake)
	stream, err := cl.DiagnoseEndpoint(context.Background(), &kurclv1.DiagnoseEndpointRequest{NodeId: "node-a"})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint: %v", err)
	}
	defer stream.Close()
	event, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	attempts := event.GetFinal().GetAttempts()
	if attempts[0].GetOutcome() != kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE ||
		attempts[0].HttpStatus == nil || *attempts[0].HttpStatus != 500 {
		t.Fatalf("500 response lost: %+v", attempts[0])
	}
	if attempts[1].GetOutcome() != kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TCP || attempts[1].HttpStatus != nil {
		t.Fatalf("optional status/failure stage = %+v", attempts[1])
	}
}

func TestNodeDiagnoseNilOptionalDependencyIsTypedUnimplemented(t *testing.T) {
	fake := rpctest.New()
	deps := fake.Dependencies()
	deps.EndpointDiagnostics = nil
	socketPath := t.TempDir() + "/daemon.sock"
	server, err := rpc.New(rpc.Config{SocketPath: socketPath, Dependencies: deps})
	if err != nil {
		t.Fatalf("rpc.New: %v", err)
	}
	if err := server.Start(); err != nil {
		t.Fatalf("server.Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Stop(ctx)
	})
	cl := startClient(t, socketPath)
	stream, err := cl.DiagnoseEndpoint(context.Background(), &kurclv1.DiagnoseEndpointRequest{NodeId: "node-a"})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint: %v", err)
	}
	defer stream.Close()
	_, err = stream.Recv()
	rpcErr := requireDiagnosticRPCError(t, err, codes.Unimplemented)
	if rpcErr.Code != kurclv1.ErrorCode_ERROR_CODE_UNSUPPORTED {
		t.Fatalf("typed error code = %v, want UNSUPPORTED", rpcErr.Code)
	}
}

func TestNodeDiagnoseDurationMappingUsesTypedDurations(t *testing.T) {
	fake := rpctest.New()
	fake.EndpointDiagnosticEvents = []contract.EndpointDiagnosticEvent{{
		NodeID: "node-a",
		Final: &contract.EndpointDiagnosticResult{
			NodeID: "node-a", Elapsed: 1500 * time.Millisecond,
			Attempts: []contract.EndpointDiagnosticAttempt{{Scheme: "http", Address: "127.0.0.1", Port: 80, Outcome: "tcp", Elapsed: 900 * time.Millisecond}},
		},
	}}
	cl, _ := setup(t, fake)
	stream, err := cl.DiagnoseEndpoint(context.Background(), &kurclv1.DiagnoseEndpointRequest{NodeId: "node-a"})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint: %v", err)
	}
	defer stream.Close()
	event, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	if event.GetFinal().GetElapsed().AsDuration() != 1500*time.Millisecond {
		t.Fatalf("final elapsed = %v", event.GetFinal().GetElapsed())
	}
	if event.GetFinal().GetAttempts()[0].GetElapsed().AsDuration() != 900*time.Millisecond {
		t.Fatalf("attempt elapsed = %v", event.GetFinal().GetAttempts()[0].GetElapsed())
	}
}
