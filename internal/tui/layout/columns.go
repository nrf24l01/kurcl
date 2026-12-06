package layout

import "sort"

// Align is a horizontal cell alignment.
type Align int

const (
	AlignLeft Align = iota
	AlignRight
	AlignCenter
)

// ColumnSpec describes a table column before allocation. Priority is a drop
// priority: lower values are more important and survive first. A zero Max is
// treated as Min. Flexible columns receive leftover width after required
// metadata has been allocated.
type ColumnSpec struct {
	Key       string
	Title     string
	Min       int
	Preferred int
	Max       int
	Flexible  bool
	Priority  int
	Align     Align
}

// Column is an allocated column. Width is zero when the column is hidden.
type Column struct {
	ColumnSpec
	Width   int
	Visible bool
}

// AllocateColumns fits columns into available cells. It never returns a
// negative width and never hides the last visible column. Remaining space is
// distributed only to flexible columns, so names/messages grow while protocol,
// health and latency keep their required metadata widths.
func AllocateColumns(available int, specs []ColumnSpec, gap int) []Column {
	n := len(specs)
	out := make([]Column, n)
	if n == 0 {
		return out
	}
	for i := range specs {
		out[i] = Column{ColumnSpec: specs[i]}
		if out[i].Min < 1 {
			out[i].Min = 1
		}
		if out[i].Max <= 0 {
			out[i].Max = out[i].Min
		}
		if out[i].Max < out[i].Min {
			out[i].Max = out[i].Min
		}
		if out[i].Preferred < out[i].Min {
			out[i].Preferred = out[i].Min
		}
		if out[i].Preferred > out[i].Max {
			out[i].Preferred = out[i].Max
		}
	}
	if available <= 0 {
		return out
	}
	gap = max(0, gap)

	visible := make([]bool, n)
	for i := range visible {
		visible[i] = true
	}

	totalMin := func() int {
		sum, count := 0, 0
		for i := range out {
			if !visible[i] {
				continue
			}
			sum += out[i].Min
			count++
		}
		if count > 1 {
			sum += gap * (count - 1)
		}
		return sum
	}

	// Drop the least important columns (highest Priority, then rightmost)
	// until the minimum widths fit. Always keep at least one column.
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		if out[ia].Priority != out[ib].Priority {
			return out[ia].Priority > out[ib].Priority
		}
		return ia > ib
	})
	for totalMin() > available {
		dropped := false
		for _, i := range order {
			if !visible[i] {
				continue
			}
			if countVisible(visible) <= 1 {
				break
			}
			visible[i] = false
			dropped = true
			break
		}
		if !dropped {
			break
		}
	}

	used := 0
	count := 0
	for i := range out {
		if !visible[i] {
			continue
		}
		out[i].Visible = true
		out[i].Width = out[i].Min
		used += out[i].Width
		count++
	}
	if count > 1 {
		used += gap * (count - 1)
	}
	// Even a single required column must fit the available width; the caller
	// may clip its content but geometry must never exceed the region.
	if used > available {
		for i := range out {
			if visible[i] {
				out[i].Width = min(out[i].Width, available)
			}
		}
		used = available
	}

	// First grow to preferred widths in importance order.
	growOrder := make([]int, 0, n)
	for i := range out {
		if visible[i] {
			growOrder = append(growOrder, i)
		}
	}
	sort.SliceStable(growOrder, func(a, b int) bool {
		ia, ib := growOrder[a], growOrder[b]
		if out[ia].Priority != out[ib].Priority {
			return out[ia].Priority < out[ib].Priority
		}
		return ia < ib
	})
	for _, i := range growOrder {
		need := out[i].Preferred - out[i].Width
		if need <= 0 {
			continue
		}
		take := min(need, available-used)
		out[i].Width += take
		used += take
		if used >= available {
			break
		}
	}

	// Then give any remainder to flexible columns, round-robin, respecting Max.
	for used < available {
		progress := false
		for _, i := range growOrder {
			if used >= available {
				break
			}
			if !out[i].Flexible || out[i].Width >= out[i].Max {
				continue
			}
			out[i].Width++
			used++
			progress = true
		}
		if !progress {
			break
		}
	}
	return out
}

func countVisible(visible []bool) int {
	n := 0
	for _, v := range visible {
		if v {
			n++
		}
	}
	return n
}

// NodeColumns is the default responsive node-table policy. The marker column is
// supplied by the DataTable adapter, not by this list.
func NodeColumns() []ColumnSpec {
	return []ColumnSpec{
		{Key: "name", Title: "NAME", Min: 12, Preferred: 28, Max: 40, Flexible: true, Priority: 0},
		{Key: "protocol", Title: "PROTOCOL", Min: 9, Preferred: 12, Max: 13, Priority: 2},
		{Key: "state", Title: "STATE", Min: 8, Preferred: 11, Max: 13, Priority: 1},
		{Key: "ping", Title: "PING", Min: 6, Preferred: 8, Max: 9, Priority: 1, Align: AlignRight},
		{Key: "age", Title: "AGE", Min: 6, Preferred: 8, Max: 9, Priority: 3, Align: AlignRight},
		{Key: "source", Title: "SOURCE", Min: 8, Preferred: 14, Max: 18, Priority: 4},
	}
}

// NodeColumnsCompact is the compact (72-95 column) node-table policy: name,
// health and ping only. Protocol, age and source belong in the detail pane.
func NodeColumnsCompact() []ColumnSpec {
	return []ColumnSpec{
		{Key: "name", Title: "NAME", Min: 12, Preferred: 24, Max: 36, Flexible: true, Priority: 0},
		{Key: "state", Title: "STATE", Min: 8, Preferred: 11, Max: 13, Priority: 1},
		{Key: "ping", Title: "PING", Min: 6, Preferred: 8, Max: 9, Priority: 1, Align: AlignRight},
	}
}

// SubscriptionColumns is the default responsive subscription-table policy.
func SubscriptionColumns() []ColumnSpec {
	return []ColumnSpec{
		{Key: "name", Title: "NAME", Min: 12, Preferred: 24, Max: 36, Flexible: true, Priority: 0},
		{Key: "state", Title: "STATE", Min: 8, Preferred: 10, Max: 12, Priority: 1},
		{Key: "nodes", Title: "NODES", Min: 5, Preferred: 6, Max: 7, Priority: 1, Align: AlignRight},
		{Key: "refresh", Title: "LAST REFRESH", Min: 10, Preferred: 14, Max: 16, Priority: 2, Align: AlignRight},
		{Key: "error", Title: "ERROR", Min: 6, Preferred: 10, Max: 14, Priority: 3},
	}
}
