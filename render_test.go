package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// A grid pane mounts the NSGo terminal view over the attach's terminal
// (the grid and its scroll layer are the view's own parts).
func TestGridOpensWithTerminalView(t *testing.T) {
	app := startDemo(t)
	app.Press("id:agent-t2")
	app.Settle()
	if !app.Exists("id:grid") {
		t.Fatal("grid did not open")
	}
	if !app.Exists("id:grid-scroll") {
		t.Fatal("terminal view's scroll layer is missing")
	}
}

// The app palette maps onto NSGo terminal's theme fields.
func TestGridThemeMapping(t *testing.T) {
	th := termTheme("Ink", true)
	got := gridTheme(th)
	if got.Background != core.RGB(th.Bg) || got.Foreground != core.RGB(th.Fg) {
		t.Fatalf("theme bg/fg = %06x/%06x, want %06x/%06x",
			uint32(got.Background), uint32(got.Foreground), th.Bg, th.Fg)
	}
	for i, c := range th.ANSI {
		if got.Palette[i] != core.RGB(c) {
			t.Fatalf("palette[%d] = %06x, want %06x", i, uint32(got.Palette[i]), c)
		}
	}
}

// Without a scope the grid metrics fall back to the JetBrains Mono 12 pt
// box (7.8 x 17 pt cells) and scale linearly with the text size.
func TestGridMetricsFallbackScales(t *testing.T) {
	oldLine, oldCell := lookLineH, lookCellW
	lookLineH, lookCellW = nil, nil
	defer func() { lookLineH, lookCellW = oldLine, oldCell }()
	w1, h1, f1, l1 := gridMetrics(nil, 1, "Menlo")
	if w1 != 7.8 || h1 != 17.0 || f1 != 12 || l1 != 17.0 {
		t.Fatalf("scale 1 metrics = %v %v %v %v, want 7.8 17 12 17", w1, h1, f1, l1)
	}
	w2, h2, f2, l2 := gridMetrics(nil, 2, "Menlo")
	if w2 != 2*w1 || h2 != 2*h1 || f2 != 2*f1 || l2 != 2*l1 {
		t.Fatalf("scale 2 metrics = %v %v %v %v, want twice scale 1", w2, h2, f2, l2)
	}
	// Zero or negative scale behaves as 1.
	w0, h0, f0, _ := gridMetrics(nil, 0, "Menlo")
	if w0 != w1 || h0 != h1 || f0 != f1 {
		t.Fatalf("scale 0 metrics = %v %v %v, want scale 1 fallback", w0, h0, f0)
	}
}

// The grid tells the store the content box after subtracting the terminal
// view's padding, so the first attach matches what the mounted view draws.
func TestGridContentBoxSubtractsPadding(t *testing.T) {
	w, h := gridContentBox(812, 428)
	if w != 800 || h != 420 {
		t.Fatalf("content box = %vx%v, want 800x420 (812-12, 428-8)", w, h)
	}
	cols := int(w / 7.8)
	rows := int(h / 17)
	if cols != 102 || rows != 24 {
		t.Fatalf("cells = %dx%d, want 102x24", cols, rows)
	}
	// The outer box would have given a different grid, which is the bug.
	ow, oh := float32(812), float32(428)
	outerCols, outerRows := int(ow/7.8), int(oh/17)
	if outerCols == cols || outerRows == rows {
		t.Fatalf("outer box %dx%d should differ from content %dx%d", outerCols, outerRows, cols, rows)
	}
}
