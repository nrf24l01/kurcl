package fixtures

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

func TestDiagnoseEndpointFixtureIsLabelledAndDeterministic(t *testing.T) {
	clock := FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	c := NewClient(MustLookup(F01), clock)
	req := &kurclv1.DiagnoseEndpointRequest{NodeId: "n-fi-3-main"}
	stream, err := c.DiagnoseEndpoint(context.Background(), req)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer stream.Close()

	var texts []string
	var final *kurclv1.EndpointDiagnosticResult
	for {
		ev, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		if ev.GetFinal() != nil {
			final = ev.GetFinal()
			break
		}
		texts = append(texts, ev.GetText())
	}
	if final == nil {
		t.Fatal("fixture diagnostic emitted no final result")
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, "TEST FIXTURE") || !strings.Contains(all, "not live network output") {
		t.Fatalf("fixture trace is not clearly labelled:\n%s", all)
	}
	if !strings.Contains(all, "certificate verify failed") {
		t.Fatalf("fixture HTTPS failure missing:\n%s", all)
	}
	var httpsAttempt, httpAttempt *kurclv1.EndpointDiagnosticAttempt
	for _, a := range final.GetAttempts() {
		switch a.GetScheme() {
		case kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS:
			httpsAttempt = a
		case kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP:
			httpAttempt = a
		}
	}
	if httpsAttempt == nil || httpsAttempt.GetOutcome() != kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS {
		t.Fatalf("HTTPS attempt = %+v", httpsAttempt)
	}
	if httpAttempt == nil || httpAttempt.HttpStatus == nil || *httpAttempt.HttpStatus != 403 ||
		httpAttempt.GetOutcome() != kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE {
		t.Fatalf("HTTP attempt = %+v", httpAttempt)
	}
	for _, call := range c.Calls() {
		if strings.HasPrefix(call, "SelectNode") || call == "TestNodes" {
			t.Fatalf("fixture diagnostic recorded %q", call)
		}
	}
}
