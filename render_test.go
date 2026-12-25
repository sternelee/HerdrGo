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
