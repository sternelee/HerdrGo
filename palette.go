package main

// The command palette: every command, every agent, every tab and every
// theme, fuzzy-matched by ui.CommandDialog.

import (
	"fmt"
	"strings"

	"sternelee/herdr-go/internal/herd"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// palette is the command dialog. open is the signal the shortcuts and the
// header button set.
func palette(cx *core.Scope, store *herd.Store, theme *core.Signal[string], open *core.Signal[bool], settingsOpen *core.Signal[bool], toggleSidebar func(), scale *core.Signal[float32], addMachineOpen *core.Signal[bool]) core.Node {
	return ui.CommandDialog{
		Open: open.Get,
		OnOpenChange: func(v bool, _ base.Reason) {
			open.Set(v)
		},
		TestID: "palette",
		Command: ui.Command{
			Placeholder: "Type a command, agent, tab or theme…",
			SearchLabel: "Command",
			EmptyText:   "No matching command",
			Items:       func() []base.CommandItem { return paletteItems(store) },
			OnSelect: func(id string) {
				open.Set(false)
				runPaletteItem(store, theme, settingsOpen, toggleSidebar, scale, addMachineOpen, id)
			},
		},
	}
}

func paletteItems(store *herd.Store) []base.CommandItem {
	items := []base.CommandItem{
		{ID: "cmd:layout-single", Label: "Layout: Single pane", Keywords: []string{"layout", "arrange"}, Group: "Panes", Icon: lucide.Square()},
		{ID: "cmd:layout-columns", Label: "Layout: Two columns", Keywords: []string{"layout", "arrange"}, Group: "Panes", Icon: lucide.Columns2()},
		{ID: "cmd:layout-grid", Label: "Layout: 2×2 grid", Keywords: []string{"layout", "arrange", "2x2", "grid", "quad"}, Group: "Panes", Icon: lucide.LayoutGrid()},
		{ID: "cmd:newtab", Label: "New tab", Keywords: []string{"tab"}, Group: "Tabs", Icon: lucide.Plus(), Shortcut: boundLabel("newtab")},
		{ID: "cmd:closetab", Label: "Close tab", Group: "Tabs", Icon: lucide.X(), Shortcut: boundLabel("closetab")},
		{ID: "cmd:prevtab", Label: "Previous tab", Keywords: []string{"tab"}, Group: "Tabs", Icon: lucide.ArrowLeft(), Shortcut: "Ctrl+Shift+Tab"},
		{ID: "cmd:nexttab", Label: "Next tab", Keywords: []string{"tab"}, Group: "Tabs", Icon: lucide.ArrowRight(), Shortcut: "Ctrl+Tab"},
		{ID: "cmd:movetableft", Label: "Move tab left", Group: "Tabs", Icon: lucide.ArrowLeft()},
		{ID: "cmd:movetabright", Label: "Move tab right", Group: "Tabs", Icon: lucide.ArrowRight()},
		{ID: "cmd:rename", Label: "Rename tab…", Keywords: []string{"tab", "name"}, Group: "Tabs", Icon: lucide.Pencil(), Shortcut: boundLabel("renameTab")},
		{ID: "cmd:split-right", Label: "Split right", Keywords: []string{"pane", "vertical"}, Group: "Panes", Icon: lucide.Columns2(), Shortcut: boundLabel("splitRight")},
		{ID: "cmd:split-down", Label: "Split down", Keywords: []string{"pane", "horizontal"}, Group: "Panes", Icon: lucide.Rows2(), Shortcut: boundLabel("splitDown")},
		{ID: "cmd:close-pane", Label: "Close pane", Group: "Panes", Icon: lucide.X(), Shortcut: boundLabel("closePane")},
		{ID: "cmd:zoom", Label: "Zoom / unzoom pane", Group: "Panes", Icon: lucide.Maximize2(), Shortcut: boundLabel("zoom")},
		{ID: "cmd:chat", Label: "Toggle terminal / transcript", Group: "Panes", Icon: lucide.MessageSquare(), Shortcut: boundLabel("chat")},
		{ID: "cmd:focus-left", Label: "Focus pane left", Group: "Panes", Icon: lucide.ArrowLeft(), Shortcut: boundLabel("focusLeft")},
		{ID: "cmd:focus-right", Label: "Focus pane right", Group: "Panes", Icon: lucide.ArrowRight(), Shortcut: boundLabel("focusRight")},
		{ID: "cmd:focus-up", Label: "Focus pane up", Group: "Panes", Icon: lucide.ArrowUp(), Shortcut: boundLabel("focusUp")},
		{ID: "cmd:focus-down", Label: "Focus pane down", Group: "Panes", Icon: lucide.ArrowDown(), Shortcut: boundLabel("focusDown")},
		{ID: "cmd:clear", Label: "Clear terminal", Keywords: []string{"clear", "screen"}, Group: "Panes", Icon: lucide.Eraser(), Shortcut: boundLabel("clear")},
		{ID: "cmd:select-all", Label: "Select all in terminal", Keywords: []string{"copy", "selection"}, Group: "Panes", Icon: lucide.TextCursor(), Shortcut: "⌘A / Ctrl+Shift+A"},
		{ID: "cmd:copy", Label: "Copy selection", Keywords: []string{"copy", "clipboard"}, Group: "Panes", Icon: lucide.Copy()},
		{ID: "cmd:new-agent", Label: "New shell", Keywords: []string{"agent", "terminal"}, Group: "App", Icon: lucide.Terminal(), Shortcut: boundLabel("newAgent")},
		{ID: "cmd:refresh", Label: "Refresh", Group: "App", Icon: lucide.RefreshCw(), Shortcut: boundLabel("refresh")},
		{ID: "cmd:sidebar", Label: "Toggle sidebar", Group: "App", Icon: lucide.PanelLeft(), Shortcut: boundLabel("sidebar")},
		{ID: "cmd:zoom-in", Label: "Text size: Larger", Group: "App", Icon: lucide.ZoomIn(), Shortcut: boundLabel("zoomIn")},
		{ID: "cmd:zoom-out", Label: "Text size: Smaller", Group: "App", Icon: lucide.ZoomOut(), Shortcut: boundLabel("zoomOut")},
		{ID: "cmd:zoom-reset", Label: "Text size: Reset", Group: "App", Icon: lucide.RotateCcw(), Shortcut: boundLabel("zoomReset")},
		{ID: "cmd:add-machine", Label: "Add machine…", Keywords: []string{"ssh", "remote", "host"}, Group: "App", Icon: lucide.Server()},
		{ID: "cmd:peek-close", Label: "Close peek", Keywords: []string{"peek"}, Group: "App", Icon: lucide.Eye()},
		{ID: "cmd:settings", Label: "Settings…", Group: "App", Icon: lucide.Settings()},
	}
	for i, name := range uiThemeNames() {
		items = append(items, base.CommandItem{
			ID: "theme:" + name, Label: "Theme: " + name, Group: "Themes",
			Icon: lucide.Palette(), Checked: false,
		})
		_ = i
	}
	// Tabs
	for i, tab := range store.Layout.Tabs {
		items = append(items, base.CommandItem{
			ID: fmt.Sprintf("tab:%d", i), Label: "Tab: " + tabTitle(store, tab),
			Group: "Tabs", Icon: lucide.AppWindow(), Shortcut: fmt.Sprintf("mod+%d", i+1),
			Checked: i == store.Layout.Active,
		})
	}
	// Agents, blocked first.
	for _, t := range store.Terminals.Get() {
		name := terminalName(store, t.Address)
		desc := terminalStatus(store, t.Address)
		if ws := t.Workspace(); ws != "" && desc != "" {
			desc += " · " + ws
		}
		items = append(items, base.CommandItem{
			ID: "agent:" + t.Address, Label: "Agent: " + name, Description: desc,
			Group: "Agents", Icon: programGlyph(t), Checked: store.Selected.Get() == t.Address,
		})
		items = append(items, base.CommandItem{
			ID: "peek:" + t.Address, Label: "Peek: " + name, Description: desc,
			Keywords: []string{"peek", "overlay"}, Group: "Agents", Icon: lucide.Eye(),
		})
	}
	return items
}

func programGlyph(t herd.Terminal) *core.SVG {
	if g := terminalProgram(t).Glyph; g != nil {
		return g()
	}
	return lucide.SquareTerminal()
}

func runPaletteItem(store *herd.Store, theme *core.Signal[string], settingsOpen *core.Signal[bool], toggleSidebar func(), scale *core.Signal[float32], addMachineOpen *core.Signal[bool], id string) {
	switch {
	case id == "cmd:newtab":
		store.NewTab()
	case id == "cmd:closetab":
		store.CloseTab(store.Layout.Active)
	case id == "cmd:prevtab":
		cycleTab(store, -1)
	case id == "cmd:nexttab":
		cycleTab(store, 1)
	case id == "cmd:movetableft":
		store.MoveTab(store.Layout.Active, -1)
	case id == "cmd:movetabright":
		store.MoveTab(store.Layout.Active, 1)
	case id == "cmd:rename":
		if tab := store.Layout.ActiveTab(); tab != nil {
			openRenameTab(store, tab)
		}
	case id == "cmd:focus-left":
		store.FocusDirection("left")
	case id == "cmd:focus-right":
		store.FocusDirection("right")
	case id == "cmd:focus-up":
		store.FocusDirection("up")
	case id == "cmd:focus-down":
		store.FocusDirection("down")
	case id == "cmd:clear":
		if tab := store.Layout.ActiveTab(); tab != nil {
			if _, p := herd.FindPane(tab, tab.Focus); p != nil && p.Address != "" && !p.Chat {
				store.GridInput(p.Address, "ctrl+l")
			}
		}
	case id == "cmd:select-all":
		if addr := focusedGridAddress(store); addr != "" {
			selectAllInGrid(store, addr)
		}
	case id == "cmd:copy":
		if addr := focusedGridAddress(store); addr != "" {
			if ref := gridRefs[addr]; ref != nil && ref.Selected() {
				ref.Copy()
			} else {
				copyTextToClipboard(store.Scope(), store.GridText(addr))
			}
		}
	case id == "cmd:add-machine":
		addMachineOpen.Set(true)
	case id == "cmd:peek-close":
		store.PeekClose()
	case id == "cmd:zoom-in":
		adjustScale(scale, 0.1)
	case id == "cmd:zoom-out":
		adjustScale(scale, -0.1)
	case id == "cmd:zoom-reset":
		scale.Set(1)
	case id == "cmd:layout-single":
		store.ApplyLayoutPreset("single")
	case id == "cmd:layout-columns":
		store.ApplyLayoutPreset("columns")
	case id == "cmd:layout-grid":
		store.ApplyLayoutPreset("grid")
	case id == "cmd:split-right":
		store.SplitFocused(false)
	case id == "cmd:split-down":
		store.SplitFocused(true)
	case id == "cmd:close-pane":
		if tab := store.Layout.ActiveTab(); tab != nil {
			store.ClosePane(tab.Focus)
		}
	case id == "cmd:zoom":
		if tab := store.Layout.ActiveTab(); tab != nil {
			store.ToggleZoom(tab.Focus)
		}
	case id == "cmd:chat":
		if tab := store.Layout.ActiveTab(); tab != nil {
			store.TogglePaneChat(tab.Focus)
		}
	case id == "cmd:new-agent":
		store.NewAgent("shell", "")
	case id == "cmd:refresh":
		store.Send("/refresh")
		store.Refresh()
	case id == "cmd:sidebar":
		toggleSidebar()
	case id == "cmd:settings":
		settingsOpen.Set(true)
	case strings.HasPrefix(id, "theme:"):
		theme.Set(strings.TrimPrefix(id, "theme:"))
	case strings.HasPrefix(id, "tab:"):
		var i int
		fmt.Sscanf(strings.TrimPrefix(id, "tab:"), "%d", &i)
		store.SetActiveTab(i)
	case strings.HasPrefix(id, "agent:"):
		store.Select(strings.TrimPrefix(id, "agent:"))
		if phoneSwitchToContent != nil {
			phoneSwitchToContent()
		}
	case strings.HasPrefix(id, "peek:"):
		store.PeekOpen(strings.TrimPrefix(id, "peek:"))
	}
}
