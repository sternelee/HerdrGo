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
func palette(cx *core.Scope, store *herd.Store, theme *core.Signal[string], open *core.Signal[bool], settingsOpen, sidebarOpen *core.Signal[bool]) core.Node {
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
				runPaletteItem(store, theme, settingsOpen, sidebarOpen, id)
			},
		},
	}
}

func paletteItems(store *herd.Store) []base.CommandItem {
	items := []base.CommandItem{
		{ID: "cmd:newtab", Label: "New tab", Keywords: []string{"tab"}, Group: "Tabs", Icon: lucide.Plus(), Shortcut: shortcutLabel("newtab")},
		{ID: "cmd:closetab", Label: "Close tab", Group: "Tabs", Icon: lucide.X(), Shortcut: shortcutLabel("closetab")},
		{ID: "cmd:split-right", Label: "Split right", Keywords: []string{"pane", "vertical"}, Group: "Panes", Icon: lucide.Columns2(), Shortcut: shortcutLabel("splitRight")},
		{ID: "cmd:split-down", Label: "Split down", Keywords: []string{"pane", "horizontal"}, Group: "Panes", Icon: lucide.Rows2(), Shortcut: shortcutLabel("splitDown")},
		{ID: "cmd:close-pane", Label: "Close pane", Group: "Panes", Icon: lucide.X(), Shortcut: shortcutLabel("closePane")},
		{ID: "cmd:zoom", Label: "Zoom / unzoom pane", Group: "Panes", Icon: lucide.Maximize2(), Shortcut: shortcutLabel("zoom")},
		{ID: "cmd:chat", Label: "Toggle terminal / transcript", Group: "Panes", Icon: lucide.MessageSquare(), Shortcut: shortcutLabel("chat")},
		{ID: "cmd:new-agent", Label: "New shell", Keywords: []string{"agent", "terminal"}, Group: "App", Icon: lucide.Terminal(), Shortcut: shortcutLabel("newAgent")},
		{ID: "cmd:refresh", Label: "Refresh", Group: "App", Icon: lucide.RefreshCw(), Shortcut: shortcutLabel("refresh")},
		{ID: "cmd:sidebar", Label: "Toggle sidebar", Group: "App", Icon: lucide.PanelLeft(), Shortcut: shortcutLabel("sidebar")},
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
	}
	return items
}

func programGlyph(t herd.Terminal) *core.SVG {
	if g := terminalProgram(t).Glyph; g != nil {
		return g()
	}
	return lucide.SquareTerminal()
}

func runPaletteItem(store *herd.Store, theme *core.Signal[string], settingsOpen, sidebarOpen *core.Signal[bool], id string) {
	switch {
	case id == "cmd:newtab":
		store.NewTab()
	case id == "cmd:closetab":
		store.CloseTab(store.Layout.Active)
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
		sidebarOpen.Set(!sidebarOpen.Get())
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
	}
}
