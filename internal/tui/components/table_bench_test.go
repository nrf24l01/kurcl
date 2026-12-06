package components

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

func benchRows(n int) []TableRow {
	rows := make([]TableRow, n)
	for i := 0; i < n; i++ {
		rows[i] = TableRow{
			ID: "node-" + itoa(i),
			Cells: []TableCell{
				{Text: "Node name " + itoa(i)},
				{Text: "VLESS/XHTTP"},
				{Text: "HEALTHY", Status: theme.StatusSuccess},
				{Text: "24 ms", Align: layout.AlignRight},
			},
			Active: i == 7,
		}
	}
	return rows
}

func BenchmarkDataTableView5k(b *testing.B) {
	th := theme.DarkTheme()
	dt := NewDataTable(layout.NodeColumns()).WithRows(benchRows(5000)).WithRect(layout.Rect{W: 120, H: 40})
	dt.SetCursor(2500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := dt.View(th)
		if len(out) == 0 {
			b.Fatal("empty view")
		}
	}
}

func BenchmarkDataTableSetRows5k(b *testing.B) {
	rows := benchRows(5000)
	dt := NewDataTable(layout.NodeColumns()).WithRect(layout.Rect{W: 120, H: 40})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dt.SetRows(rows)
	}
}

func TestDataTable5kOnlyRendersVisibleRows(t *testing.T) {
	th := theme.DarkTheme()
	dt := NewDataTable(layout.NodeColumns()).WithRows(benchRows(5000)).WithRect(layout.Rect{W: 120, H: 40})
	out := dt.View(th)
	if strings.Count(out, "\n")+1 != 40 {
		t.Fatalf("height = %d", strings.Count(out, "\n")+1)
	}
	if strings.Contains(out, "Node name 4000") {
		t.Fatal("rendered an off-window row")
	}
	if !strings.Contains(out, "Node name 0") {
		t.Fatal("missing visible row")
	}
}
