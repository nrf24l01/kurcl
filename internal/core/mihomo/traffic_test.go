package mihomo

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

func int64ptr(v int64) *int64 { return &v }

func TestTrafficDifferDiffsNativeTotals(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	differ := &trafficDiffer{}
	line := func(up, down *int64, blipUp, blipDown int64) trafficLine {
		return trafficLine{UpTotal: up, DownTotal: down, Up: blipUp, Down: blipDown}
	}

	// First sample primes with a metadata-only sample: no lifetime-total delta.
	prime, ok := differ.sample(line(int64ptr(1000), int64ptr(2000), 999, 999), base)
	if !ok {
		t.Fatalf("priming sample must be emitted")
	}
	if prime.UpBytes != 0 || prime.DownBytes != 0 {
		t.Fatalf("priming deltas = %d/%d, want 0/0 (never the lifetime total)", prime.UpBytes, prime.DownBytes)
	}
	if prime.Interval != 0 {
		t.Fatalf("priming Interval = %v, want 0 (rate unavailable)", prime.Interval)
	}
	if !prime.HasTotals || prime.UpTotal != 1000 || prime.DownTotal != 2000 {
		t.Fatalf("priming totals = %+v, want HasTotals with 1000/2000", prime)
	}

	// Real deltas, with deliberately misleading blips that must be ignored.
	sample, ok := differ.sample(line(int64ptr(1500), int64ptr(2600), 7, 7), base.Add(2*time.Second))
	if !ok {
		t.Fatalf("second sample was not emitted")
	}
	if sample.UpBytes != 500 || sample.DownBytes != 600 {
		t.Fatalf("deltas = %d/%d, want 500/600 (blips must not be summed)", sample.UpBytes, sample.DownBytes)
	}
	if sample.Interval != 2*time.Second {
		t.Fatalf("Interval = %v, want the real 2s elapsed between samples", sample.Interval)
	}
	if !sample.HasTotals || sample.UpTotal != 1500 || sample.DownTotal != 2600 || sample.CounterReset {
		t.Fatalf("sample metadata = %+v, want totals 1500/2600 and no reset", sample)
	}

	// Equal totals are a real zero delta over a real interval, not a reason to skip.
	duplicate, ok := differ.sample(line(int64ptr(1500), int64ptr(2600), 7, 7), base.Add(3*time.Second))
	if !ok {
		t.Fatalf("duplicate totals sample was skipped")
	}
	if duplicate.UpBytes != 0 || duplicate.DownBytes != 0 {
		t.Fatalf("duplicate deltas = %d/%d, want 0/0", duplicate.UpBytes, duplicate.DownBytes)
	}
	if duplicate.Interval != time.Second {
		t.Fatalf("duplicate Interval = %v, want 1s", duplicate.Interval)
	}
}

func TestTrafficDifferSkipsMissingTotalsWithoutFakeZeros(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	differ := &trafficDiffer{}
	if _, ok := differ.sample(trafficLine{UpTotal: int64ptr(100), DownTotal: int64ptr(200)}, base); !ok {
		t.Fatalf("priming sample must be emitted")
	}
	// Missing upTotal: unsupported/unknown for this sample, never guessed as 0.
	if _, ok := differ.sample(trafficLine{DownTotal: int64ptr(260), Up: 5, Down: 5}, base.Add(time.Second)); ok {
		t.Fatalf("sample with a missing total must be skipped, not emitted as a zero delta")
	}
	// The baseline must not advance across the gap: the next valid sample covers
	// the whole interval since the last emitted sample.
	sample, ok := differ.sample(trafficLine{UpTotal: int64ptr(400), DownTotal: int64ptr(500)}, base.Add(3*time.Second))
	if !ok {
		t.Fatalf("valid sample after a gap was not emitted")
	}
	if sample.UpBytes != 300 || sample.DownBytes != 300 {
		t.Fatalf("gap deltas = %d/%d, want 300/300 (no fake zeros, no lost bytes)", sample.UpBytes, sample.DownBytes)
	}
	if sample.Interval != 3*time.Second {
		t.Fatalf("gap Interval = %v, want the real 3s elapsed", sample.Interval)
	}
}

func TestTrafficDifferHandlesCounterReset(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	differ := &trafficDiffer{}
	if _, ok := differ.sample(trafficLine{UpTotal: int64ptr(1 << 40), DownTotal: int64ptr(1 << 40)}, base); !ok {
		t.Fatalf("priming sample must be emitted")
	}
	sample, ok := differ.sample(trafficLine{UpTotal: int64ptr(10), DownTotal: int64ptr(20)}, base.Add(time.Second))
	if !ok {
		t.Fatalf("reset sample was not emitted")
	}
	if sample.UpBytes != 10 || sample.DownBytes != 20 {
		t.Fatalf("reset deltas = %d/%d, want 10/20 (new baseline, no underflow)", sample.UpBytes, sample.DownBytes)
	}
	if !sample.CounterReset {
		t.Fatalf("CounterReset = false, want true on a counter decrease")
	}
	if sample.CounterEpoch != 1 {
		t.Fatalf("CounterEpoch = %d, want 1 after one reset", sample.CounterEpoch)
	}
	// Normal deltas resume from the new baseline without a second epoch bump.
	next, ok := differ.sample(trafficLine{UpTotal: int64ptr(15), DownTotal: int64ptr(30)}, base.Add(2*time.Second))
	if !ok || next.UpBytes != 5 || next.DownBytes != 10 {
		t.Fatalf("post-reset deltas = %+v, want 5/10", next)
	}
	if next.CounterReset || next.CounterEpoch != 1 {
		t.Fatalf("post-reset metadata = %+v, want no reset and epoch 1", next)
	}
}

func TestTrafficDifferRejectsInvalidTotals(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	differ := &trafficDiffer{}
	if _, ok := differ.sample(trafficLine{UpTotal: int64ptr(10), DownTotal: int64ptr(20)}, base); !ok {
		t.Fatalf("priming sample must be emitted")
	}
	if _, ok := differ.sample(trafficLine{UpTotal: int64ptr(-1), DownTotal: int64ptr(30)}, base.Add(time.Second)); ok {
		t.Fatalf("negative total must be skipped, not wrapped to a huge unsigned value")
	}
	if _, ok := differ.sample(trafficLine{UpTotal: int64ptr(10), DownTotal: int64ptr(-5)}, base.Add(2*time.Second)); ok {
		t.Fatalf("negative down total must be skipped")
	}
}

func TestTrafficDifferZeroTotalsAreValid(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	differ := &trafficDiffer{}
	if _, ok := differ.sample(trafficLine{UpTotal: int64ptr(0), DownTotal: int64ptr(0)}, base); !ok {
		t.Fatalf("priming sample must be emitted")
	}
	sample, ok := differ.sample(trafficLine{UpTotal: int64ptr(0), DownTotal: int64ptr(0)}, base.Add(time.Second))
	if !ok {
		t.Fatalf("a present zero total is real data and must be emitted")
	}
	if sample.UpBytes != 0 || sample.DownBytes != 0 {
		t.Fatalf("zero deltas = %d/%d", sample.UpBytes, sample.DownBytes)
	}
	if sample.CounterReset {
		t.Fatalf("0 -> 0 is not a counter reset")
	}
}

// fakeTrafficTransport serves a scripted /traffic body.
type fakeTrafficTransport struct {
	path string
	body func() io.ReadCloser
}

func (f fakeTrafficTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Path != f.path {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Body: f.body(), Header: http.Header{}, Request: request}, nil
}

func newTrafficTestCore(t *testing.T, body io.ReadCloser) *Core {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	coreImpl := &Core{
		cfg:      Config{RuntimeDir: t.TempDir()}.withDefaults(),
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		state:    core.StateReady,
		started:  true,
		watchCtx: ctx,
	}
	coreImpl.api = &apiClient{
		socket:  "test",
		secret:  "secret",
		timeout: time.Second,
		http:    &http.Client{Transport: fakeTrafficTransport{path: "/traffic", body: func() io.ReadCloser { return body }}},
	}
	return coreImpl
}

func encodeTraffic(t *testing.T, up, down int64) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"up": int64(1), "down": int64(2), "upTotal": up, "downTotal": down})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return append(raw, '\n')
}

func TestTrafficStreamEmitsTotalDeltasAfterPriming(t *testing.T) {
	reader, writer := io.Pipe()
	coreImpl := newTrafficTestCore(t, reader)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream, err := coreImpl.WatchTraffic(ctx)
	if err != nil {
		t.Fatalf("WatchTraffic: %v", err)
	}
	if _, err := writer.Write(encodeTraffic(t, 1000, 2000)); err != nil {
		t.Fatalf("write prime: %v", err)
	}
	if _, err := writer.Write(encodeTraffic(t, 1500, 2600)); err != nil {
		t.Fatalf("write delta: %v", err)
	}

	prime := receiveTraffic(t, stream)
	if !prime.HasTotals || prime.UpBytes != 0 || prime.DownBytes != 0 || prime.Interval != 0 {
		t.Fatalf("priming sample = %+v, want HasTotals with zero deltas and zero interval", prime)
	}
	sample := receiveTraffic(t, stream)
	if sample.UpBytes != 500 || sample.DownBytes != 600 {
		t.Fatalf("sample = %d/%d, want 500/600", sample.UpBytes, sample.DownBytes)
	}
	if sample.Interval <= 0 {
		t.Fatalf("Interval = %v, want the real elapsed interval", sample.Interval)
	}
	if !sample.HasTotals || sample.UpTotal != 1500 || sample.DownTotal != 2600 {
		t.Fatalf("sample totals = %+v", sample)
	}

	cancel()
	writer.Close()
	select {
	case _, ok := <-stream:
		if ok {
			t.Fatalf("received a sample after cancellation")
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("stream did not close after context cancellation")
	}
}

func receiveTraffic(t *testing.T, stream <-chan core.TrafficSample) core.TrafficSample {
	t.Helper()
	select {
	case sample, ok := <-stream:
		if !ok {
			t.Fatalf("stream closed before a sample")
		}
		return sample
	case <-time.After(5 * time.Second):
		t.Fatalf("no sample emitted")
		return core.TrafficSample{}
	}
}

func TestTrafficStreamSkipsMalformedAndMissingTotals(t *testing.T) {
	reader, writer := io.Pipe()
	coreImpl := newTrafficTestCore(t, reader)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream, err := coreImpl.WatchTraffic(ctx)
	if err != nil {
		t.Fatalf("WatchTraffic: %v", err)
	}
	if _, err := writer.Write(encodeTraffic(t, 100, 200)); err != nil {
		t.Fatalf("write prime: %v", err)
	}
	// Missing totals: blips only.
	if _, err := writer.Write([]byte(`{"up":9,"down":9}` + "\n")); err != nil {
		t.Fatalf("write missing: %v", err)
	}
	// Malformed line.
	if _, err := writer.Write([]byte("not-json\n")); err != nil {
		t.Fatalf("write malformed: %v", err)
	}
	if _, err := writer.Write(encodeTraffic(t, 400, 500)); err != nil {
		t.Fatalf("write valid: %v", err)
	}
	if prime := receiveTraffic(t, stream); !prime.HasTotals || prime.UpBytes != 0 {
		t.Fatalf("priming sample = %+v", prime)
	}
	sample := receiveTraffic(t, stream)
	if sample.UpBytes != 300 || sample.DownBytes != 300 {
		t.Fatalf("sample = %d/%d, want 300/300 spanning the skipped lines", sample.UpBytes, sample.DownBytes)
	}
	cancel()
	writer.Close()
}

func TestTrafficSampleFromPinnedSourceShape(t *testing.T) {
	// Exact pinned v1.19.34 /traffic JSON shape (hub/route/server.go Traffic).
	raw := []byte(`{"up":123,"down":456,"upTotal":7890,"downTotal":9876}`)
	var line trafficLine
	if err := json.Unmarshal(raw, &line); err != nil {
		t.Fatalf("unmarshal pinned shape: %v", err)
	}
	if line.UpTotal == nil || *line.UpTotal != 7890 {
		t.Fatalf("upTotal not parsed from camelCase key: %+v", line)
	}
	if line.DownTotal == nil || *line.DownTotal != 9876 {
		t.Fatalf("downTotal not parsed from camelCase key: %+v", line)
	}
}
