package tui

import (
	"fmt"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// BenchmarkLogsBusy measures appending 100k log entries through the root ring;
// the Logs page renders a visible window, never the whole buffer.
func BenchmarkLogsBusy(b *testing.B) {
	m, _ := newModelForTest(b, fixtures.F01, 120, 40)
	m.logGen = 1
	m.logStream = nil
	base := testClock().At
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Update(logEntryMsg{gen: 1, entry: &kurclv1.LogEntry{
			At: timestamppb.New(base), Level: kurclv1.LogLevel_LOG_LEVEL_INFO,
			Source: "daemon", Message: fmt.Sprintf("entry %d", i), Sequence: uint64(i + 1),
		}})
	}
}

// BenchmarkTrafficTick measures one 1 Hz traffic sample with a bounded 60s ring.
func BenchmarkTrafficTick(b *testing.B) {
	m, _ := newModelForTest(b, fixtures.F01, 120, 40)
	m.trafficGen = 1
	base := testClock().At
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
			At:      timestamppb.New(base.Add(time.Duration(i) * time.Second)),
			UpBytes: 1000, DownBytes: 20000, Interval: durationpbSeconds(1),
			SessionUpBytes: uint64(i * 1000), SessionDownBytes: uint64(i * 20000),
		}})
	}
}
