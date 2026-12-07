package cli_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/cli"
	"github.com/Technik12345/kurcl/pkg/client"
)

func durationMillis(ms int64) *durationpb.Duration {
	return durationpb.New(time.Duration(ms) * time.Millisecond)
}

type fakeDiagnosticAPI struct {
	*fakeAPI
	diagnosticEvents []*kurclv1.EndpointDiagnosticEvent
	diagnosticErr    error
}

func (f *fakeDiagnosticAPI) DiagnoseEndpoint(context.Context, *kurclv1.DiagnoseEndpointRequest) (client.Stream[*kurclv1.EndpointDiagnosticEvent], error) {
	f.record("DiagnoseEndpoint")
	if f.diagnosticErr != nil {
		return nil, f.diagnosticErr
	}
	return &sliceStream[*kurclv1.EndpointDiagnosticEvent]{values: f.diagnosticEvents}, nil
}

func diagnosticStatus(value int32) *int32 { return &value }

func TestCommandTreeContainsNodesDiagnose(t *testing.T) {
	root := cli.New(cli.Options{Client: &fakeDiagnosticAPI{fakeAPI: &fakeAPI{}}})
	cmd, remaining, err := root.Find([]string{"nodes", "diagnose"})
	if err != nil || cmd == nil || len(remaining) != 0 || cmd.Name() != "diagnose" {
		t.Fatalf("nodes diagnose missing: cmd=%v remaining=%v err=%v", cmd, remaining, err)
	}
}

func TestNodesDiagnoseHumanOutputShowsDirectDiagnosticAndPerSchemeResults(t *testing.T) {
	fake := &fakeDiagnosticAPI{
		fakeAPI: &fakeAPI{},
		diagnosticEvents: []*kurclv1.EndpointDiagnosticEvent{
			{
				NodeId: "node-a", Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS,
				Stage:   kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESPONSE,
				Address: "127.0.0.1", Port: 443, Text: "* HTTP/1.1 403 Forbidden",
				Elapsed: durationMillis(12), HttpStatus: diagnosticStatus(403),
			},
			{
				NodeId: "node-a",
				Final: &kurclv1.EndpointDiagnosticResult{
					NodeId: "node-a", Name: "site.test", Addresses: []string{"127.0.0.1"},
					Attempts: []*kurclv1.EndpointDiagnosticAttempt{
						{
							Scheme:  kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS,
							Address: "127.0.0.1", Port: 443,
							Outcome:    kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE,
							HttpStatus: diagnosticStatus(403), Elapsed: durationMillis(30),
						},
						{
							Scheme:  kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP,
							Address: "127.0.0.1", Port: 80,
							Outcome:    kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE,
							HttpStatus: diagnosticStatus(200), Elapsed: durationMillis(25),
						},
					},
					Elapsed: durationMillis(60),
				},
			},
		},
	}
	out, errOut, code := runCommand(t, fake, "nodes", "diagnose", "node-a")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errOut)
	}
	for _, want := range []string{
		"DIRECT", "does not determine proxy health", "REALITY", "tunnel ALPN",
		"* HTTP/1.1 403 Forbidden", "HTTPS", "status=403", "HTTP", "status=200",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("human output missing %q:\n%s", want, out)
		}
	}
	if fake.calls["DiagnoseEndpoint"] != 1 {
		t.Fatalf("DiagnoseEndpoint calls = %d", fake.calls["DiagnoseEndpoint"])
	}
}

func TestNodesDiagnoseJSONStreamsTypedEvents(t *testing.T) {
	fake := &fakeDiagnosticAPI{
		fakeAPI: &fakeAPI{},
		diagnosticEvents: []*kurclv1.EndpointDiagnosticEvent{{
			NodeId: "node-a", Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS,
			Stage:   kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS,
			Address: "127.0.0.1", Port: 443, Text: "* TLS handshake", Elapsed: durationMillis(5),
		}},
	}
	out, errOut, code := runCommand(t, fake, "nodes", "diagnose", "node-a", "--json")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errOut)
	}
	for _, want := range []string{"nodeId", "ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS", "ENDPOINT_DIAGNOSTIC_STAGE_TLS", "* TLS handshake"} {
		if !strings.Contains(out, want) {
			t.Errorf("json output missing %q:\n%s", want, out)
		}
	}
}

func TestNodesDiagnoseLegacyClientIsTypedUnsupported(t *testing.T) {
	fake := &fakeAPI{}
	out, errOut, code := runCommand(t, fake, "nodes", "diagnose", "node-a")
	if code != 4 {
		t.Fatalf("exit = %d, want 4; stdout=%s stderr=%s", code, out, errOut)
	}
	if !strings.Contains(errOut, "not support") {
		t.Fatalf("stderr = %s", errOut)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("legacy client made calls: %v", fake.calls)
	}
}

func TestNodesDiagnoseRequiresNodeID(t *testing.T) {
	fake := &fakeDiagnosticAPI{fakeAPI: &fakeAPI{}}
	_, _, code := runCommand(t, fake, "nodes", "diagnose")
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if fake.calls["DiagnoseEndpoint"] != 0 {
		t.Fatalf("DiagnoseEndpoint called on usage error")
	}
}

func TestNodesDiagnoseMapsStreamErrors(t *testing.T) {
	fake := &fakeDiagnosticAPI{
		fakeAPI:       &fakeAPI{},
		diagnosticErr: errors.New("daemon rejected diagnostic"),
	}
	_, errOut, code := runCommand(t, fake, "nodes", "diagnose", "node-a")
	if code != 1 {
		t.Fatalf("exit = %d, want 1; stderr=%s", code, errOut)
	}
	if !strings.Contains(errOut, "daemon rejected diagnostic") {
		t.Fatalf("stderr = %s", errOut)
	}
}
