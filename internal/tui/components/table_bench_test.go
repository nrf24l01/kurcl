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

// BenchmarkDataTableSetRows5k measures steady-state snapshots where the row
// count and selected stable ID are unchanged. The adapter skips Bubbles'
// internal O(n) row re-render in this case.
func BenchmarkDataTableSetRows5k(b *testing.B) {
	rows := benchRows(5000)
	dt := NewDataTable(layout.NodeColumns()).WithRect(layout.Rect{W: 120, H: 40})
	dt.SetRows(rows)   // warm the navigation model
	dt.SetCursor(2500) // stable-ID restore scans to the selected row
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dt.SetRows(rows)
	}
}

// BenchmarkDataTableSetRows5kReorder keeps the row count and selected stable ID
// but moves the selected ID to a different index. The cursor follows the ID, so
// Bubbles re-renders its navigation window and allocates; this is the honest
// residual cost, not the steady-state 0-allocation case.
func BenchmarkDataTableSetRows5kReorder(b *testing.B) {
	forward := benchRows(5000)
	swapped := append([]TableRow(nil), forward...)
	// Move node-2500 (the selected ID) to index 0, keeping every ID present.
	swapped[0], swapped[2500] = swapped[2500], swapped[0]
	dt := NewDataTable(layout.NodeColumns()).WithRect(layout.Rect{W: 120, H: 40})
	dt.SetRows(forward)
	dt.SetCursor(2500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			dt.SetRows(swapped)
		} else {
			dt.SetRows(forward)
		}
	}
}

// BenchmarkDataTableSetRows5kResize forces the row count to change every
// iteration, so Bubbles re-renders its navigation rows. This is the honest
// transient O(n) cost, not a steady-state claim.
func BenchmarkDataTableSetRows5kResize(b *testing.B) {
	full := benchRows(5000)
	short := benchRows(4999)
	dt := NewDataTable(layout.NodeColumns()).WithRect(layout.Rect{W: 120, H: 40})
	dt.SetRows(full)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			dt.SetRows(short)
		} else {
			dt.SetRows(full)
		}
	}
}

func TestDataTableReorderKeepsSelectedIDAndMovesCursor(t *testing.T) {
	forward := benchRows(5000)
	swapped := append([]TableRow(nil), forward...)
	swapped[0], swapped[2500] = swapped[2500], swapped[0]
	dt := NewDataTable(layout.NodeColumns()).WithRect(layout.Rect{W: 120, H: 40})
	dt.SetRows(forward)
	dt.SetCursor(2500)
	if dt.SelectedID() != "node-2500" || dt.Cursor() != 2500 {
		t.Fatalf("initial selected=%q cursor=%d", dt.SelectedID(), dt.Cursor())
	}
	dt.SetRows(swapped)
	if dt.SelectedID() != "node-2500" || dt.Cursor() != 0 {
		t.Fatalf("reorder selected=%q cursor=%d, want node-2500 at 0", dt.SelectedID(), dt.Cursor())
	}
	dt.SetRows(forward)
	if dt.SelectedID() != "node-2500" || dt.Cursor() != 2500 {
		t.Fatalf("restore selected=%q cursor=%d, want node-2500 at 2500", dt.SelectedID(), dt.Cursor())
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
