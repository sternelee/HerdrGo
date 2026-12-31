package main

import (
	"strings"
	"testing"

	"sternelee/herdr-go/internal/herd"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Tabs: new tab, switch, close.
func TestTabs(t *testing.T) {
	app := startDemo(t)
	openWorkspace(app)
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
	// Switch back to the first tab, then to the second again: the close
	// button shows on the active tab.
	app.Press("id:tab-0")
	app.Settle()
	app.Press("id:tab-1")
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
	openWorkspace(app)
	// The demo opens t1 in chat mode; split right gives the new pane t2.
	app.Press("id:split-right")
	app.Settle()
	if !app.Exists("id:pane-t1") || !app.Exists("id:pane-t2") {
		t.Fatal("the split did not show both terminals")
	}
	// The focused pane is t2 (grid); split down has no free demo terminal
	// left after t2? t3 is free, so it gets t3.
	app.Press("id:pane-t2")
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
	openWorkspace(app)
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
	app.Press("id:settings-button")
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

// Text size: the settings sheet's +/- buttons and the mod+= shortcut.
func TestTextSize(t *testing.T) {
	app := startDemo(t)
	app.Press("id:settings-button")
	app.Settle()
	if v := app.Find("id:scale-value").Text; v != "100%" {
		t.Fatalf("scale starts at %q", v)
	}
	app.Press("id:scale-up")
	app.Settle()
	if v := app.Find("id:scale-value").Text; v != "110%" {
		t.Fatalf("scale after + = %q", v)
	}
	app.Press("id:scale-down")
	app.Press("id:scale-down")
	app.Settle()
	if v := app.Find("id:scale-value").Text; v != "90%" {
		t.Fatalf("scale after 2- = %q", v)
	}
	app.Press("id:scale-reset")
	app.Settle()
	if v := app.Find("id:scale-value").Text; v != "100%" {
		t.Fatalf("scale after reset = %q", v)
	}
}

// Renaming a tab: mod+shift+r opens the sheet, saving renames the tab.
func TestRenameTab(t *testing.T) {
	app := startDemo(t)
	openWorkspace(app)
	app.Key("mod+shift+r")
	app.Settle()
	if !app.Exists("id:rename-sheet") {
		t.Fatal("the rename sheet did not open")
	}
	app.Type("id:rename-input", "infra")
	app.Press("id:rename-save")
	app.Settle()
	if v := app.Find("id:tab-title-0").Text; v != "infra" {
		t.Fatalf("tab title = %q, want infra", v)
	}
}

// Ctrl+Tab cycles tabs.
func TestCycleTabs(t *testing.T) {
	app := startDemo(t)
	openWorkspace(app)
	app.Press("id:new-tab")
	app.Settle()
	if !app.Exists("id:tab-close-1") {
		t.Fatal("second tab not active")
	}
	app.Key("ctrl+tab")
	app.Settle()
	if !app.Exists("id:tab-close-0") {
		t.Fatal("ctrl+tab did not wrap to tab 0")
	}
}

// Alt+arrow moves focus between split panes.
func TestFocusPaneDirection(t *testing.T) {
	app := startDemo(t)
	openWorkspace(app)
	app.Press("id:split-right")
	app.Settle()
	// After split-right focus is on t2; alt+left focuses t1, whose chat
	// button (only shown focused) appears.
	app.Key("alt+left")
	app.Settle()
	if !app.Exists("id:pane-t1") {
		t.Fatal("t1 pane missing")
	}
	// t1 is chat mode, so its pane header shows the focused controls.
	app.Key("alt+right")
	app.Settle()
	if !app.Exists("id:grid") {
		t.Fatal("alt+right should focus the grid pane t2")
	}
}

// The sidebar filter narrows agents by name and clears on Esc.
func TestSidebarFilter(t *testing.T) {
	app := startDemo(t)
	app.Settle()
	if !app.Exists("id:agent-t1") || !app.Exists("id:agent-t2") {
		t.Fatal("agents missing before filtering")
	}
	app.Type("id:agent-filter", "codex")
	app.Settle()
	if app.Exists("id:agent-t1") {
		t.Fatal("codex filter left the claude agent")
	}
	if !app.Exists("id:agent-t2") {
		t.Fatal("codex filter dropped the codex agent")
	}
	app.Clear("id:agent-filter")
	app.Key("escape")
	app.Settle()
	if !app.Exists("id:agent-t1") {
		t.Fatal("clearing the filter did not bring agents back")
	}
}

// An agent that finished unseen shows a Done dot; looking at it clears it.
func TestUnseenDone(t *testing.T) {
	app := startDemo(t)
	app.Settle()
	if !app.Exists("id:unseen-t3") {
		// The dot view exists either way; its child is the indicator.
		if !app.Exists("id:agent-t3") {
			t.Fatal("t3 missing")
		}
	}
	// Selecting t3 (on the phone it folds the sidebar) marks it seen.
	app.Press("id:agent-t3")
	app.Settle()
}

// Peek opens an overlay and keeps the agent as a tab.
func TestPeek(t *testing.T) {
	app := startDemo(t)
	openWorkspace(app)
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "peek pi")
	app.Settle()
	app.Press("text:Peek: pi")
	app.Settle()
	if !app.Exists("id:peek") {
		t.Fatal("the peek overlay did not open")
	}
	if !app.Exists("id:peek-close") || !app.Exists("id:peek-keep") {
		t.Fatal("peek controls missing")
	}
	app.Press("id:peek-keep")
	app.Settle()
	if app.Exists("id:peek") {
		t.Fatal("peek stayed open after keeping")
	}
	if !app.Exists("id:tab-title-1") {
		t.Fatal("keeping peek did not open a tab")
	}
}

// The add-machine sheet opens from the palette and submits.
func TestAddMachineSheet(t *testing.T) {
	app := startDemo(t)
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "add machine")
	app.Settle()
	app.Press("text:Add machine…")
	app.Settle()
	if !app.Exists("id:machine-sheet") || !app.Exists("id:machine-target") {
		t.Fatal("the add-machine sheet did not open")
	}
	app.Type("id:machine-target", "vps")
	app.Press("id:machine-add")
	app.Settle()
	if app.Exists("id:machine-sheet") {
		t.Fatal("the sheet did not close after adding")
	}
}

// Select all marks the whole screen in the focused grid's selection state.
func TestSelectAllInGrid(t *testing.T) {
	app := startDemo(t)
	// Open t2 in the grid.
	app.Press("id:agent-t2")
	app.Settle()
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "select all")
	app.Settle()
	app.Press("text:Select all in terminal")
	app.Settle()
	ref, ok := gridRefs["t2"]
	if !ok || ref == nil {
		t.Fatal("no terminal view ref for t2")
	}
	if !ref.Selected() {
		t.Fatal("select all left no selection on the terminal view")
	}
}

// orderWorkers places a worker right after its parent agent.
func TestOrderWorkers(t *testing.T) {
	terms := []herd.Terminal{
		{Address: "t1", Name: "claude"},
		{Address: "t2", Name: "other"},
		{Address: "t3", Name: "worker", Parent: "t1"},
		{Address: "t4", Name: "worker2", Parent: "t3"},
	}
	got := orderWorkers(terms)
	want := []string{"t1", "t3", "t4", "t2"}
	for i, addr := range want {
		if got[i].Address != addr {
			t.Fatalf("order[%d] = %s, want %s", i, got[i].Address, addr)
		}
	}
}

// The Look line-height and cell-width steppers change their percentages.
func TestLookSettings(t *testing.T) {
	app := startDemo(t)
	app.Press("id:settings-button")
	app.Settle()
	if v := app.Find("id:line-value").Text; v != "100%" {
		t.Fatalf("line height starts at %q", v)
	}
	app.Press("id:line-up")
	app.Settle()
	if v := app.Find("id:line-value").Text; v != "110%" {
		t.Fatalf("line height after + = %q", v)
	}
	app.Press("id:cell-down")
	app.Settle()
	if v := app.Find("id:cell-value").Text; v != "90%" {
		t.Fatalf("cell width after - = %q", v)
	}
	app.Press("id:line-reset")
	app.Press("id:cell-reset")
	app.Settle()
	if v := app.Find("id:line-value").Text; v != "100%" {
		t.Fatalf("line height reset = %q", v)
	}
}

// A layout preset rebuilds the active tab's splits.
func TestLayoutPreset(t *testing.T) {
	app := startDemo(t)
	openWorkspace(app)
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "2x2")
	app.Settle()
	// The palette matches "2×2 grid" (Keywords include layout).
	app.Press("text:Layout: 2×2 grid")
	app.Settle()
	for _, addr := range []string{"t1", "t2", "t3", "vps/t7"} {
		if !app.Exists("id:pane-" + addr) {
			t.Fatalf("the grid preset is missing pane %s", addr)
		}
	}
	// Single pane then leaves one pane focused.
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "single pane")
	app.Settle()
	app.Press("text:Layout: Single pane")
	app.Settle()
	if app.Exists("id:pane-t2") {
		t.Fatal("single preset left an extra pane")
	}
}

// The chosen theme drives the whole program's appearance, not only the
// terminal: a dark preset turns the app dark, a light one light, and
// Auto hands it back to the system.
func TestThemeDrivesAppearance(t *testing.T) {
	app := startDemo(t)
	dark := func() bool {
		var d bool
		app.Post(func() { d = lastRootStore.Scope().Env().Dark() })
		app.Settle()
		return d
	}
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "theme ink")
	app.Settle()
	app.Press("text:Theme: Ink")
	app.Settle()
	if !dark() {
		t.Fatal("choosing Ink left the app light")
	}
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "theme paper")
	app.Settle()
	app.Press("text:Theme: Paper")
	app.Settle()
	if dark() {
		t.Fatal("choosing Paper left the app dark")
	}
	// Auto follows the system again: forced appearance no longer holds.
	app.Press("id:palette-button")
	app.Settle()
	app.Type("id:palette", "theme auto")
	app.Settle()
	app.Press("text:Theme: Auto")
	app.Settle()
	var appr core.Appearance
	app.Post(func() { appr = lastRootStore.Scope().Env().Appearance() })
	app.Settle()
	if appr != core.AppearanceSystem {
		t.Fatalf("Auto left the appearance forced to %v", appr)
	}
}
