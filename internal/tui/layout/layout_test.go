package layout

import "testing"

func TestComputeAllRequiredSizes(t *testing.T) {
	sizes := []struct{ w, h int }{
		{40, 12}, {60, 18}, {71, 24}, {72, 24}, {80, 24}, {95, 30},
		{96, 30}, {100, 30}, {119, 40}, {120, 40}, {150, 70}, {196, 70},
	}
	for _, s := range sizes {
		l := Compute(s.w, s.h)
		if l.Size.W != s.w || l.Size.H != s.h {
			t.Fatalf("%dx%d: size %+v", s.w, s.h, l.Size)
		}
		for name, r := range map[string]Rect{
			"header": l.Header, "tabs": l.Tabs, "divider": l.Divider,
			"body": l.Body, "footerSep": l.FooterSeparator, "footer": l.Footer,
			"notification": l.Notification, "help": l.Help,
		} {
			if r.X < 0 || r.Y < 0 || r.Right() > s.w || r.Bottom() > s.h {
				t.Fatalf("%dx%d: %s out of bounds: %+v", s.w, s.h, name, r)
			}
		}
		if l.Footer.H > 0 && l.Footer.Bottom() != s.h {
			t.Fatalf("%dx%d: footer bottom=%d, want %d", s.w, s.h, l.Footer.Bottom(), s.h)
		}
		if l.Body.H < 0 || l.Body.W < 0 {
			t.Fatalf("%dx%d: negative body %+v", s.w, s.h, l.Body)
		}
		if l.HasDetail {
			if l.Main.Right()+l.Gap != l.Detail.X {
				t.Fatalf("%dx%d: pane gap wrong main=%+v detail=%+v gap=%d", s.w, s.h, l.Main, l.Detail, l.Gap)
			}
			if l.Detail.W > MaxDetail {
				t.Fatalf("%dx%d: detail width %d > cap %d", s.w, s.h, l.Detail.W, MaxDetail)
			}
			if l.Main.Right() > s.w || l.Detail.Right() > s.w {
				t.Fatalf("%dx%d: panes out of bounds", s.w, s.h)
			}
		}
	}
}

func TestBreakpointTransitions(t *testing.T) {
	if got := Compute(95, 30).Mode; got != ModeCompact {
		t.Fatalf("95 width mode = %s", got)
	}
	if got := Compute(96, 30).Mode; got != ModeStandard {
		t.Fatalf("96 width mode = %s", got)
	}
	if got := Compute(119, 40).Mode; got != ModeStandard {
		t.Fatalf("119 width mode = %s", got)
	}
	if got := Compute(120, 40).Mode; got != ModeWide {
		t.Fatalf("120 width mode = %s", got)
	}
	if got := Compute(59, 24).Mode; got != ModeMinimal {
		t.Fatalf("59 width mode = %s", got)
	}
	if got := Compute(80, 17).Mode; got != ModeMinimal {
		t.Fatalf("17 height mode = %s", got)
	}
	if got := Compute(80, 18).Mode; got != ModeCompact {
		t.Fatalf("18 height mode = %s", got)
	}
}

func TestWideSplitRatioAndCap(t *testing.T) {
	for _, w := range []int{120, 150, 196} {
		l := Compute(w, 40)
		if !l.HasDetail {
			t.Fatalf("%d: expected split", w)
		}
		ratio := l.Main.W * 100 / l.Content.W
		if w <= 150 && (ratio < 65 || ratio > 73) {
			t.Fatalf("%d: main ratio %d%% outside 65-73%%", w, ratio)
		}
		if l.Detail.W > MaxDetail {
			t.Fatalf("%d: detail %d exceeds cap", w, l.Detail.W)
		}
	}
}

func TestCompactAndNarrowAreSinglePane(t *testing.T) {
	for _, w := range []int{60, 71, 72, 80, 95} {
		l := Compute(w, 24)
		if l.HasDetail {
			t.Fatalf("%d: compact/narrow must not split", w)
		}
		if l.Main != l.Body || l.Detail != l.Body {
			t.Fatalf("%d: main/detail should equal body: %+v %+v %+v", w, l.Main, l.Detail, l.Body)
		}
	}
	if !Compute(80, 24).DetailFull {
		t.Fatal("compact should set DetailFull")
	}
}

func TestMinimalModeSafe(t *testing.T) {
	l := Compute(40, 12)
	if !l.Minimal || l.ShowTabs || l.HasDetail {
		t.Fatalf("minimal flags wrong: %+v", l)
	}
	if l.Footer.H != 1 || l.Footer.Bottom() != 12 {
		t.Fatalf("minimal footer wrong: %+v", l.Footer)
	}
	if l.Body.Empty() {
		t.Fatal("minimal body should remain usable")
	}
	if Compute(1, 1).Body.H < 0 {
		t.Fatal("1x1 must not panic or go negative")
	}
	if Compute(0, 0).Size.W < 1 {
		t.Fatal("zero size must normalise")
	}
}

func TestHeightClasses(t *testing.T) {
	cases := map[int]HeightClass{
		17: HeightTiny, 18: HeightEssential, 23: HeightEssential,
		24: HeightCompact, 35: HeightCompact, 36: HeightExpanded, 70: HeightExpanded,
	}
	for h, want := range cases {
		if got := Compute(120, h).Height; got != want {
			t.Fatalf("height %d class = %s, want %s", h, got, want)
		}
	}
}

func TestOverlayRect(t *testing.T) {
	r, fits := OverlayRect(120, 40, 60, 20, 1)
	if !fits || r.W != 60 || r.H != 20 || r.X != 30 || r.Y != 10 {
		t.Fatalf("overlay = %+v fits=%v", r, fits)
	}
	r, fits = OverlayRect(40, 12, 60, 20, 1)
	if fits || r.W != 40 || r.H != 12 {
		t.Fatalf("narrow overlay should fullscreen: %+v fits=%v", r, fits)
	}
}

func TestScrollHelpers(t *testing.T) {
	if got := ClampScroll(99, 10, 4); got != 6 {
		t.Fatalf("ClampScroll = %d", got)
	}
	if got := EnsureVisible(0, 8, 10, 4); got != 5 {
		t.Fatalf("EnsureVisible = %d", got)
	}
	if got := EnsureVisible(5, 2, 10, 4); got != 2 {
		t.Fatalf("EnsureVisible up = %d", got)
	}
	if got := Ratio(1, 4); got != 25 {
		t.Fatalf("Ratio = %d", got)
	}
}

func TestAllocateColumns(t *testing.T) {
	specs := NodeColumns()
	alloc := AllocateColumns(80, specs, 1)
	sum, visible := 0, 0
	for _, c := range alloc {
		if c.Width < 0 {
			t.Fatalf("negative width: %+v", c)
		}
		if c.Visible {
			visible++
			sum += c.Width
		}
	}
	if visible == 0 {
		t.Fatal("no visible columns")
	}
	if sum+(visible-1) > 80 {
		t.Fatalf("columns exceed width: sum=%d visible=%d", sum, visible)
	}
	// A very narrow table must drop low-priority metadata but keep a column.
	narrow := AllocateColumns(28, specs, 1)
	count := 0
	for _, c := range narrow {
		if c.Visible {
			count++
		}
	}
	if count == 0 || count >= len(specs) {
		t.Fatalf("narrow allocation should drop some columns, got %d", count)
	}
	// Wide allocation must grow the flexible name column.
	wide := AllocateColumns(160, specs, 1)
	if wide[0].Width <= specs[0].Preferred {
		t.Fatalf("name column did not grow: %+v", wide[0])
	}
}

func TestAllocateColumnsTinyWidths(t *testing.T) {
	for _, w := range []int{0, 1, 2, 5, 10, 16} {
		alloc := AllocateColumns(w, NodeColumns(), 1)
		for _, c := range alloc {
			if c.Width < 0 {
				t.Fatalf("width %d: negative column %+v", w, c)
			}
			if c.Visible && c.Width > w {
				t.Fatalf("width %d: visible column %d exceeds region", w, c.Width)
			}
		}
	}
}

func TestFooterHeightBreakpoints(t *testing.T) {
	cases := map[int]int{17: 1, 18: 1, 23: 1, 24: 2, 40: 2}
	for h, want := range cases {
		if got := Compute(120, h).Footer.H; got != want {
			t.Fatalf("height %d footer lines = %d, want %d", h, got, want)
		}
	}
}

func TestSafeModeAlwaysOneFooterLine(t *testing.T) {
	for _, h := range []int{18, 24, 40} {
		if got := Compute(40, h).Footer.H; got != 1 {
			t.Fatalf("safe mode %dx%d footer lines = %d, want 1", 40, h, got)
		}
	}
}

func TestRequiredSizesBodyUsable(t *testing.T) {
	for _, s := range []struct{ w, h int }{
		{60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}, {40, 12},
	} {
		l := Compute(s.w, s.h)
		if l.Body.H < 1 || l.Body.W < 1 {
			t.Fatalf("%dx%d body = %+v", s.w, s.h, l.Body)
		}
	}
}

func TestNodeColumnsCompactPolicy(t *testing.T) {
	specs := NodeColumnsCompact()
	for _, c := range specs {
		switch c.Key {
		case "protocol", "age", "source":
			t.Fatalf("compact policy includes optional column %q", c.Key)
		}
	}
	alloc := AllocateColumns(72, specs, 1)
	visible := 0
	for _, c := range alloc {
		if c.Visible {
			visible++
		}
	}
	if visible == 0 || visible > 3 {
		t.Fatalf("compact visible columns = %d, want 1-3", visible)
	}
}
