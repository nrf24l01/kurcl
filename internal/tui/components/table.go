package components

import (
	"strings"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// TableColumn is the shared adaptive column policy. The DataTable adapter adds
// a two-cell focus/active marker column ahead of these columns.
type TableColumn = layout.ColumnSpec

// TableCell is one pre-sanitized cell view model.
type TableCell struct {
	Text   string
	Status theme.Status
	Align  layout.Align
	Muted  bool
}

// TableRow is one stable row. ID is used to preserve the cursor across live
// updates; Active is the independent production-node marker, not focus.
type TableRow struct {
	ID       string
	Cells    []TableCell
	Active   bool
	Disabled bool
	// Role is an optional one-cell routing role badge (for example M for a
	// balanced member or P for a persistent single-mode pin). It is rendered in
	// a dedicated marker cell, independent of focus, active selection and cell
	// content, and only when at least one visible row has a role.
	Role string
	// Pending renders a static in-row marker; it never starts animation. The
	// root owns the real spinner state and reduced-motion policy.
	Pending bool
}

// DataTableOption configures a DataTable.
type DataTableOption func(*DataTable)

func WithTableEmpty(text string) DataTableOption {
	return func(d *DataTable) { d.empty = text }
}

func WithTableHeader(show bool) DataTableOption {
	return func(d *DataTable) { d.showHeader = show }
}

func WithTableFocused(focused bool) DataTableOption {
	return func(d *DataTable) { d.focused = focused }
}

// DataTable is a Bubbles-table-backed adapter with custom row rendering. It
// uses Bubbles navigation semantics (cursor movement, page keys, home/end) but
// renders only the visible window and applies a full-row raised background to
// the focused row. One scroll mechanism (the adapter's top offset) serves the
// region; it is never nested inside another viewport.
type DataTable struct {
	cols       []TableColumn
	rows       []TableRow
	cursor     int
	top        int
	width      int
	height     int
	focused    bool
	showHeader bool
	empty      string
	nav        table.Model
	navRows    []table.Row
}

// NewDataTable creates an empty table adapter.
func NewDataTable(cols []TableColumn, opts ...DataTableOption) DataTable {
	d := DataTable{
		cols:       append([]TableColumn(nil), cols...),
		focused:    true,
		showHeader: true,
		empty:      "No rows",
		nav:        table.New(table.WithFocused(true), table.WithHeight(1), table.WithWidth(1)),
	}
	for _, opt := range opts {
		opt(&d)
	}
	return d
}

// WithRows returns a copy with new rows and a cursor restored by stable ID.
func (d DataTable) WithRows(rows []TableRow) DataTable {
	d.SetRows(rows)
	return d
}

// SetRows replaces rows while preserving the selected stable ID. If the selected
// row disappears, the nearest surviving index is selected; production selection
// is never changed by this adapter.
func (d *DataTable) SetRows(rows []TableRow) {
	oldID := d.SelectedID()
	oldCursor := d.cursor
	d.rows = rows

	cursor := oldCursor
	if oldID != "" {
		if idx := d.rowIndex(oldID); idx >= 0 {
			cursor = idx
		} else if len(rows) == 0 {
			cursor = 0
		} else {
			cursor = min(max(0, oldCursor), len(rows)-1)
		}
	}
	if len(rows) == 0 {
		cursor = 0
	} else {
		cursor = min(max(0, cursor), len(rows)-1)
	}
	d.cursor = cursor

	// Bubbles table only needs the row count for navigation bounds. Updating
	// its rows re-renders every row internally (O(n) transient); skip that
	// work when the count is unchanged, and only move its cursor when ours
	// actually changed. Steady-state snapshots therefore allocate nothing.
	if len(d.navRows) != len(rows) {
		d.navRows = make([]table.Row, len(rows))
		d.nav.SetRows(d.navRows)
	}
	if d.nav.Cursor() != d.cursor {
		d.nav.SetCursor(d.cursor)
	}
	d.top = layout.EnsureVisible(d.top, d.cursor, len(d.rows), d.visibleRows())
}

func (d DataTable) rowIndex(id string) int {
	for i := range d.rows {
		if d.rows[i].ID == id {
			return i
		}
	}
	return -1
}

// WithRect sets the exact terminal-cell region and updates navigation bounds.
func (d DataTable) WithRect(r layout.Rect) DataTable {
	d.width = max(0, r.W)
	d.height = max(0, r.H)
	d.nav.SetWidth(max(1, d.width))
	d.nav.SetHeight(max(1, d.visibleRows()))
	d.top = layout.EnsureVisible(d.top, d.cursor, len(d.rows), d.visibleRows())
	return d
}

func (d DataTable) WithFocused(focused bool) DataTable {
	d.focused = focused
	if focused {
		d.nav.Focus()
	} else {
		d.nav.Blur()
	}
	return d
}

func (d DataTable) Focused() bool { return d.focused }

// Focus returns a focused copy; Blur returns a blurred copy. Pages own the
// DataTable value, so focus changes are explicit and testable.
func (d DataTable) Focus() DataTable { return d.WithFocused(true) }
func (d DataTable) Blur() DataTable  { return d.WithFocused(false) }

func (d DataTable) Width() int  { return d.width }
func (d DataTable) Height() int { return d.height }

func (d DataTable) Cursor() int { return d.cursor }

func (d DataTable) SelectedID() string {
	if d.cursor < 0 || d.cursor >= len(d.rows) {
		return ""
	}
	return d.rows[d.cursor].ID
}

func (d DataTable) SelectedRow() (TableRow, bool) {
	if d.cursor < 0 || d.cursor >= len(d.rows) {
		return TableRow{}, false
	}
	return d.rows[d.cursor], true
}

func (d DataTable) Rows() []TableRow {
	return append([]TableRow(nil), d.rows...)
}

func (d DataTable) Columns() []TableColumn { return d.cols }

// SetCursor moves the cursor and keeps it visible. It never changes production
// selection.
func (d *DataTable) SetCursor(n int) {
	if len(d.rows) == 0 {
		d.cursor = 0
		return
	}
	d.cursor = min(max(0, n), len(d.rows)-1)
	d.nav.SetCursor(d.cursor)
	d.top = layout.EnsureVisible(d.top, d.cursor, len(d.rows), d.visibleRows())
}

// Update delegates navigation to the Bubbles table model, then syncs the
// adapter cursor and scroll window. Only the focused table consumes keys.
func (d DataTable) Update(msg tea.Msg, km keymap.KeyMap) (DataTable, tea.Cmd) {
	if !d.focused {
		return d, nil
	}
	d.nav.KeyMap = km.TableKeyMap()
	var cmd tea.Cmd
	d.nav, cmd = d.nav.Update(msg)
	old := d.cursor
	d.cursor = d.nav.Cursor()
	if d.cursor != old {
		d.top = layout.EnsureVisible(d.top, d.cursor, len(d.rows), d.visibleRows())
	}
	return d, cmd
}

func (d DataTable) visibleRows() int {
	header := 0
	if d.showHeader {
		header = 1
	}
	return layout.VisibleRows(d.height, header)
}

// View renders exactly width x height cells and only the visible row window.
func (d DataTable) View(t theme.Theme) string {
	if d.width <= 0 || d.height <= 0 {
		return ""
	}
	if len(d.rows) == 0 {
		line := t.Styles.Muted.Render(SanitizeLine(d.empty))
		return FitBlock(line, d.width, d.height)
	}

	markerW := 2
	gap := 1
	if d.width < markerW+gap+4 {
		markerW = 0
		gap = 0
	}
	if markerW > 0 {
		for i := range d.rows {
			if d.rows[i].Role != "" {
				markerW = 3
				break
			}
		}
	}
	dataW := max(0, d.width-markerW-gap)
	cols := d.cols
	if len(cols) == 0 {
		cols = []TableColumn{{Key: "value", Title: "", Min: 1, Preferred: dataW, Max: dataW, Flexible: true}}
	}
	alloc := layout.AllocateColumns(dataW, cols, 1)

	lines := make([]string, 0, d.height)
	if d.showHeader {
		header := d.renderHeader(t, alloc, markerW, gap)
		lines = append(lines, header)
	}
	visible := d.visibleRows()
	top := layout.EnsureVisible(d.top, d.cursor, len(d.rows), visible)
	end := min(len(d.rows), top+visible)
	for i := top; i < end; i++ {
		lines = append(lines, d.renderRow(t, i, alloc, markerW, gap))
	}
	return FitBlock(strings.Join(lines, "\n"), d.width, d.height)
}

func (d DataTable) renderHeader(t theme.Theme, alloc []layout.Column, markerW, gap int) string {
	var b strings.Builder
	if markerW > 0 {
		b.WriteString(t.Styles.TableHeader.Inline(true).Render(strings.Repeat(" ", markerW)))
		b.WriteString(strings.Repeat(" ", gap))
	}
	for i, col := range alloc {
		if !col.Visible || col.Width <= 0 {
			continue
		}
		title := ""
		if i < len(d.cols) {
			title = d.cols[i].Title
		}
		cell := alignCell(SanitizeLine(title), col.Width, col.Align)
		b.WriteString(t.Styles.TableHeader.Inline(true).Render(cell))
		if i < len(alloc)-1 {
			b.WriteString(" ")
		}
	}
	return Pad(b.String(), d.width)
}

func (d DataTable) renderRow(t theme.Theme, index int, alloc []layout.Column, markerW, gap int) string {
	row := d.rows[index]
	selected := d.focused && index == d.cursor
	rowStyle := t.Styles.TableRow
	if selected {
		rowStyle = t.Styles.RowFocused
	}
	rowStyle = rowStyle.Inline(true)

	var b strings.Builder
	if markerW > 0 {
		focus := t.FocusMarker(selected)
		active := t.ActiveMarker(row.Active)
		if selected {
			focusStyle := rowStyle
			if fg := t.Styles.FocusMarker.GetForeground(); fg != nil {
				focusStyle = focusStyle.Foreground(fg)
			}
			activeStyle := rowStyle
			if fg := t.Styles.ActiveMark.GetForeground(); fg != nil {
				activeStyle = activeStyle.Foreground(fg)
			}
			b.WriteString(focusStyle.Render(focus))
			b.WriteString(activeStyle.Render(active))
		} else {
			b.WriteString(t.Styles.FocusMarker.Render(focus))
			b.WriteString(t.Styles.ActiveMark.Render(active))
		}
		if markerW >= 3 {
			role := SanitizeLine(row.Role)
			if role == "" {
				role = " "
			}
			if selected {
				roleStyle := rowStyle
				if fg := t.Styles.Accent.GetForeground(); fg != nil {
					roleStyle = roleStyle.Foreground(fg)
				}
				b.WriteString(roleStyle.Render(role))
			} else {
				b.WriteString(t.Styles.Accent.Render(role))
			}
		}
		if gap > 0 {
			if selected {
				b.WriteString(rowStyle.Render(strings.Repeat(" ", gap)))
			} else {
				b.WriteString(strings.Repeat(" ", gap))
			}
		}
	}

	for i, col := range alloc {
		if !col.Visible || col.Width <= 0 {
			continue
		}
		cell := TableCell{}
		if i < len(row.Cells) {
			cell = row.Cells[i]
		}
		text := SanitizeLine(cell.Text)
		if row.Pending && i == 0 {
			text += " " + t.Symbols.Ellipsis
		}
		text = alignCell(text, col.Width, col.Align)
		style := t.Styles.TableRow
		if row.Disabled {
			style = t.Styles.Muted
		}
		if cell.Muted {
			style = t.Styles.Muted
		}
		if cell.Status != theme.StatusNeutral {
			style = t.StatusStyle(cell.Status)
		}
		// Semantic cell styles apply to every row, not only the focused one.
		// The focused row keeps its raised background and combines it with the
		// cell's semantic foreground so status remains legible.
		cellStyle := style
		if selected {
			cellStyle = rowStyle
			if fg := style.GetForeground(); fg != nil {
				cellStyle = cellStyle.Foreground(fg)
			}
		}
		b.WriteString(cellStyle.Render(text))
		if i < len(alloc)-1 {
			if selected {
				b.WriteString(rowStyle.Render(" "))
			} else {
				b.WriteString(" ")
			}
		}
	}
	out := b.String()
	if n := d.width - CellWidth(out); n > 0 {
		spaces := strings.Repeat(" ", n)
		if selected {
			out += rowStyle.Render(spaces)
		} else {
			out += spaces
		}
	}
	return Pad(out, d.width)
}

func alignCell(s string, width int, align layout.Align) string {
	if width <= 0 {
		return ""
	}
	s = Clip(s, width)
	n := width - CellWidth(s)
	if n <= 0 {
		return s
	}
	switch align {
	case layout.AlignRight:
		return strings.Repeat(" ", n) + s
	case layout.AlignCenter:
		left := n / 2
		return strings.Repeat(" ", left) + s + strings.Repeat(" ", n-left)
	default:
		return s + strings.Repeat(" ", n)
	}
}
