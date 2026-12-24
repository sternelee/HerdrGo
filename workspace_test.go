package main

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Tabs: new tab, switch, close.
func TestTabs(t *testing.T) {
	app := startDemo(t)
	if !app.Exists("id:tabs") {
		t.Fatal("the tab strip is missing")
	}
	if !app.Exists("id:tab-title-0") {
		t.Fatal("the first tab is missing")
	}
	app.Press("id:new-tab")
	app.Settle()
	if !app.Exists("id:tab-title-1") {
		t.Fatal("the new tab did not appear")
	}
	// Switch back to the first tab by its title row.
	app.Press("id:tab-0")
	app.Settle()
	app.Press("id:tab-close-1")
	app.Settle()
	if app.Exists("id:tab-title-1") {
		t.Fatal("the second tab was not closed")
	}
}

// Splitting the focused pane shows two panes, and the second starts empty
// once every demo terminal is already shown.
func TestSplitPanes(t *testing.T) {
	app := startDemo(t)
	// The demo opens t1 in chat mode; split right gives the new pane t2.
	app.Press("id:split-right")
	app.Settle()
	if !app.Exists("id:pane-t1") || !app.Exists("id:pane-t2") {
		t.Fatal("the split did not show both terminals")
	}
	// The focused pane is t2 (grid); split down has no free demo terminal
	// left after t2? t3 is free, so it gets t3.
	app.Press("id:split-down")
	app.Settle()
	if !app.Exists("id:pane-t3") {
		t.Fatal("the split down did not open a third pane")
	}
	// Close the focused pane (t3) and check one fewer.
	app.Press("id:pane-close")
	app.Settle()
	if app.Exists("id:pane-t3") {
		t.Fatal("the pane was not closed")
	}
}

// The command palette opens, filters and runs: "Split right" adds a pane.
func TestCommandPalette(t *testing.T) {
	app := startDemo(t)
	app.Press("id:palette-button")
	app.Settle()
	if !app.Exists("id:palette") {
		t.Fatal("the palette did not open")
	}
	app.Type("id:palette", "split right")
	app.Settle()
	app.Press("text:Split right")
	app.Settle()
	if !app.Exists("id:pane-t1") || !app.Exists("id:pane-t2") {
		t.Fatal("the palette's split right did not split")
	}
}

// The palette changes the terminal theme.
func TestPaletteChangesTheme(t *testing.T) {
	app := startDemo(t)
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "theme ink")
	app.Settle()
	app.Press("text:Theme: Ink")
	app.Settle()
	// The sheet's picker now reads Ink when opened.
	app.Press("id:theme-button")
	app.Settle()
	texts := strings.Join(app.Texts(), " ")
	if !strings.Contains(texts, "Ink") {
		t.Fatal("theme did not change to Ink")
	}
}

// A global shortcut opens the palette: mod+shift+p.
func TestShortcutOpensPalette(t *testing.T) {
	app := startDemo(t)
	app.Key("mod+shift+p")
	app.Settle()
	if !app.Exists("id:palette") {
		t.Fatal("mod+shift+p did not open the palette")
	}
}

var _ = nsgotest.Start
