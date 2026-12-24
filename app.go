// Command HerdrGo is the Herdr desktop client, in NSGo: machines and
// agents in a sidebar, a workspace of tabs and split panes beside it, and
// a command palette over everything.
package main

import (
	"fmt"
	"strings"

	"sternelee/herdr-go/internal/herd"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// Root is the app's first screen.
func Root(cx *core.Scope) core.Node {
	// One app per process in production; tests start several in a row, so
	// the per-pane state maps start fresh with each root.
	gridStates = map[string]*gridState{}
	splitStates = map[string]*splitState{}
	registerFonts(cx)
	store := herd.NewStore(cx)
	store.Connect()
	go startRemote()
	draft := core.NewSignal(cx, "")
	theme := core.NewSignal(cx, "Auto")
	settingsOpen := core.NewSignal(cx, false)
	paletteOpen := core.NewSignal(cx, false)
	if cx.Env().Idiom() == core.IdiomWatch {
		return watchRoot(cx, store, draft)
	}
	// Narrow windows (phones) open with the sidebar folded; the header's
	// toggle brings the herd forward.
	sidebarOpen := core.NewSignal(cx, cx.Env().Window().Width >= 700)
	bindShortcuts(cx, store, theme, paletteOpen, settingsOpen, sidebarOpen, draft)

	shell := ui.SidebarShell{
		Sidebar: []core.Node{agentsSidebar(cx, store, func() {
			if cx.Env().Window().Width < 700 {
				sidebarOpen.Set(false)
			}
		})},
		Open: sidebarOpen.Get,
		OnOpenChange: func(open bool) {
			sidebarOpen.Set(open)
		},
		ToggleLabel: "Machines and agents",
		// The shell's header is one fixed-height row; the tab strip lives
		// at the top of the content instead of doubling that row.
		Header: []core.Node{
			headerRow(cx, store, draft, settingsOpen, paletteOpen, sidebarOpen),
		},
		Content: []core.Node{
			contentArea(cx, store, theme, draft),
		},
	}
	return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
		shell,
		settingsSheet(cx, theme, settingsOpen),
		palette(cx, store, theme, paletteOpen, settingsOpen, sidebarOpen),
	}}
}

// contentArea is the tab strip over the active tab's split tree, both
// rebuilt when the layout changes. The shell's header is one fixed-height
// row, so the strip lives at the top of the content instead of doubling it.
func contentArea(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string]) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			store.Layout.Version.Get()
			return tabStrip(cx, store)
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			store.Layout.Version.Get()
			return core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				Children: []core.Node{workspaceView(cx, store, theme, draft)}}
		}),
	}}
}

// headerRow names the open agent and holds the window's commands.
func headerRow(cx *core.Scope, store *herd.Store, draft *core.Signal[string], settingsOpen, paletteOpen, sidebarOpen *core.Signal[bool]) core.Node {
	_ = draft
	_ = settingsOpen
	narrow := cx.Env().Window().Width < 700
	label := func(wide string) string {
		if narrow {
			return ""
		}
		return wide
	}
	return hStack(core.Style{Gap: 10, AlignItems: core.AlignCenter, FlexGrow: 1}, []core.Node{
		core.Text{
			ContentFunc: func() string { return openName(store) },
			Style:       core.Style{FontSize: 17, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)},
			TestID:      "open-name",
		},
		ui.Button{
			Icon: lucide.Search, Label: "Command palette", Variant: ui.ButtonGhost,
			Text: label("Commands"), TestID: "palette-button", Shortcut: shortcutLabel("palette"),
			OnPress: func() { paletteOpen.Set(true) },
		},
		ui.Button{
			Icon: lucide.Plus, Label: "New agent", Variant: ui.ButtonGhost,
			Text: label("New"), TestID: "new-agent",
			OnPress: func() { store.NewAgent("shell", "") },
		},
		ui.Button{
			Icon: lucide.Palette, Label: "Theme", Variant: ui.ButtonGhost,
			Text: label("Theme"), TestID: "theme-button",
			OnPress: func() { settingsOpen.Set(true) },
		},
	})
}

// openName is the active pane's terminal, or "Herdr".
func openName(store *herd.Store) string {
	store.Layout.Version.Get() // tracked: the header follows the layout
	if tab := store.Layout.ActiveTab(); tab != nil {
		if _, p := herd.FindPane(tab, tab.Focus); p != nil && p.Address != "" {
			return terminalName(store, p.Address) + "  ·  " + terminalStatus(store, p.Address)
		}
	}
	if addr := store.Selected.Get(); addr != "" {
		return terminalName(store, addr)
	}
	return "Herdr"
}

// bindShortcuts installs the window's global keys: mod is Command on
// Apple platforms and Control elsewhere, with Shift on letters where
// Control is the terminal's own modifier, as gorex does it.
func bindShortcuts(cx *core.Scope, store *herd.Store, theme *core.Signal[string], paletteOpen, settingsOpen, sidebarOpen *core.Signal[bool], draft *core.Signal[string]) {
	for key, fn := range shortcutTable(store, theme, paletteOpen, settingsOpen, sidebarOpen) {
		fn := fn
		cx.OnKey(key, fn)
	}
}

func shortcutTable(store *herd.Store, theme *core.Signal[string], paletteOpen, settingsOpen, sidebarOpen *core.Signal[bool]) map[string]func() {
	focusID := func() string {
		if tab := store.Layout.ActiveTab(); tab != nil {
			return tab.Focus
		}
		return ""
	}
	return map[string]func(){
		shortcutKey("palette"): func() { paletteOpen.Set(true) },
		shortcutKey("newtab"):  store.NewTab,
		shortcutKey("closetab"): func() {
			store.CloseTab(store.Layout.Active)
		},
		shortcutKey("closePane"): func() { store.ClosePane(focusID()) },
		shortcutKey("splitRight"): func() {
			store.SplitFocused(false)
		},
		shortcutKey("splitDown"): func() { store.SplitFocused(true) },
		shortcutKey("zoom"):      func() { store.ToggleZoom(focusID()) },
		shortcutKey("chat"):      func() { store.TogglePaneChat(focusID()) },
		shortcutKey("newAgent"):  func() { store.NewAgent("shell", "") },
		shortcutKey("refresh"):   func() { store.Refresh() },
		shortcutKey("sidebar"):   func() { sidebarOpen.Set(!sidebarOpen.Get()) },
		shortcutKey("settings"):  func() { settingsOpen.Set(true) },
		"mod+1":                  func() { store.SetActiveTab(0) },
		"mod+2":                  func() { store.SetActiveTab(1) },
		"mod+3":                  func() { store.SetActiveTab(2) },
		"mod+4":                  func() { store.SetActiveTab(3) },
		"mod+5":                  func() { store.SetActiveTab(4) },
		"mod+6":                  func() { store.SetActiveTab(5) },
		"mod+7":                  func() { store.SetActiveTab(6) },
		"mod+8":                  func() { store.SetActiveTab(7) },
		"mod+9":                  func() { store.SetActiveTab(8) },
	}
}

// The canonical shortcut per action: "mod" on Apple, Control+Shift on
// the others. Both forms are accepted in the palette's labels.
func shortcutDefs() map[string]struct{ apple, other, label string } {
	return map[string]struct{ apple, other, label string }{
		"palette":    {"mod+shift+p", "ctrl+shift+p", "⇧⌘P / Ctrl+Shift+P"},
		"newtab":     {"mod+t", "ctrl+shift+t", "⌘T / Ctrl+Shift+T"},
		"closetab":   {"mod+shift+w", "ctrl+shift+alt+w", "⇧⌘W"},
		"closePane":  {"mod+w", "ctrl+shift+w", "⌘W / Ctrl+Shift+W"},
		"splitRight": {"mod+d", "ctrl+shift+d", "⌘D / Ctrl+Shift+D"},
		"splitDown":  {"mod+shift+d", "ctrl+shift+e", "⇧⌘D / Ctrl+Shift+E"},
		"zoom":       {"mod+shift+return", "ctrl+shift+return", "⇧⌘↩ / Ctrl+Shift+Return"},
		"chat":       {"mod+e", "ctrl+shift+a", "⌘E"},
		"newAgent":   {"mod+n", "ctrl+shift+n", "⌘N"},
		"refresh":    {"mod+r", "ctrl+shift+r", "⌘R"},
		"sidebar":    {"mod+b", "ctrl+shift+b", "⌘B"},
		"settings":   {"mod+comma", "ctrl+shift+comma", "⌘,"},
	}
}

func isApple(cx *core.Scope) bool {
	switch cx.Env().OS() {
	case core.OSMacOS, core.OSIOS:
		return true
	}
	return false
}

// shortcutKey resolves one action's key for this platform.
func shortcutKey(action string) string {
	return shortcutFor(action, hostIsApple())
}

// hostIsApple is fixed at process start: the platform never changes.
var hostIsApple = func() bool {
	// Root's cx isn't available here; the OS from Go's runtime matches
	// NSGo's.
	return goosIsApple()
}

func shortcutFor(action string, apple bool) string {
	d, ok := shortcutDefs()[action]
	if !ok {
		return ""
	}
	if apple {
		return d.apple
	}
	return d.other
}

// shortcutLabel is what the palette shows beside the action.
func shortcutLabel(action string) string {
	if d, ok := shortcutDefs()[action]; ok {
		return d.label
	}
	return ""
}

// hStack is a row of children with a gap, in a column by default.
func hStack(style core.Style, children []core.Node) core.Node {
	style.Direction = core.Row
	return core.View{Style: style, Children: children}
}

// agentsSidebar is the machines and agents list.
func agentsSidebar(cx *core.Scope, store *herd.Store, onPicked func()) core.Node {
	return ui.Sidebar{
		SectionsFunc: func() []ui.SidebarSection { return sections(cx, store) },
		Selected: func() string {
			addr := store.Selected.Get()
			if addr == "" {
				return ""
			}
			return "agent:" + addr
		},
		OnSelect: func(id string) {
			if after, ok := strings.CutPrefix(id, "agent:"); ok {
				store.Select(after)
				onPicked()
			}
		},
		TestID: "agents",
	}
}

func sections(cx *core.Scope, store *herd.Store) []ui.SidebarSection {
	machines := store.Machines.Get()
	terminals := store.Terminals.Get()

	var machineItems []ui.SidebarItem
	for _, m := range machines {
		name := m.Name
		if name == "" {
			name = m.Target
		}
		machineItems = append(machineItems, ui.SidebarItem{
			ID:               "machine:" + name,
			Text:             name,
			Icon:             lucide.Monitor,
			Subtitle:         machineNote(m),
			Dimmed:           func() bool { return !m.Connected() },
			SubtitleIconTint: func() core.Color { return machineColor(cx, m) },
		})
	}
	var machineSection ui.SidebarSection
	if len(machineItems) > 0 {
		machineSection = ui.SidebarSection{Title: "MACHINES", Items: machineItems}
	}

	// Agents grouped by the folder they run in, the blocked ones counted.
	bySpace := map[string][]herd.Terminal{}
	var order []string
	for _, t := range terminals {
		space := t.Workspace()
		if _, ok := bySpace[space]; !ok {
			order = append(order, space)
		}
		bySpace[space] = append(bySpace[space], t)
	}
	var agentSections []ui.SidebarSection
	if machineSection.Title != "" {
		agentSections = append(agentSections, machineSection)
	}
	for _, space := range order {
		var items []ui.SidebarItem
		for _, t := range bySpace[space] {
			addr := t.Address
			items = append(items, ui.SidebarItem{
				ID:               "agent:" + addr,
				TextFunc:         func() string { return terminalName(store, addr) },
				Icon:             func() *core.SVG { return terminalGlyph(store, addr) },
				SubtitleFunc:     func() string { return terminalStatus(store, addr) },
				SubtitleIcon:     lucide.Bot,
				SubtitleIconTint: func() core.Color { return statusColor(cx, store, addr) },
				TestID:           "agent-" + addr,
			})
		}
		blocked := 0
		for _, t := range bySpace[space] {
			if t.Word() == "blocked" {
				blocked++
			}
		}
		sec := ui.SidebarSection{Title: space, Items: items}
		if blocked > 0 {
			sec.Trailing = core.Text{
				ContentFunc: func() string { return fmt.Sprintf("%d", blockedCount(store, space)) },
				Style:       core.Style{FontSize: 11, Color: statusColorOf(cx, "blocked")},
			}
		}
		agentSections = append(agentSections, sec)
	}
	return agentSections
}

func blockedCount(store *herd.Store, space string) int {
	n := 0
	for _, t := range store.Terminals.Get() {
		if t.Workspace() == space && t.Word() == "blocked" {
			n++
		}
	}
	return n
}

func machineNote(m herd.Machine) string {
	switch m.State {
	case "connected":
		return m.Version
	case "needs_login":
		return "needs login"
	case "unreachable":
		if m.Why != "" {
			return m.Why
		}
		return "unreachable"
	}
	return "connecting"
}

func machineColor(cx *core.Scope, m herd.Machine) core.Color {
	switch m.State {
	case "connected":
		return statusColorOf(cx, "done")
	case "unreachable":
		return statusColorOf(cx, "idle")
	}
	return statusColorOf(cx, "working")
}

func terminalName(store *herd.Store, addr string) string {
	for _, t := range store.Terminals.Get() {
		if t.Address == addr {
			// An explicit name wins; otherwise the program's own name
			// ("Claude Code", "Shell"), not the prompt-like title.
			if t.Name != "" {
				return t.Name
			}
			if p := terminalProgram(t); p.Name != "" {
				return p.Name
			}
			return t.DisplayName()
		}
	}
	return addr
}

func terminalGlyph(store *herd.Store, addr string) *core.SVG {
	for _, t := range store.Terminals.Get() {
		if t.Address == addr {
			if g := terminalProgram(t).Glyph; g != nil {
				return g()
			}
		}
	}
	return nil
}

func terminalStatus(store *herd.Store, addr string) string {
	for _, t := range store.Terminals.Get() {
		if t.Address == addr {
			s := t.Word()
			if s == "" {
				return t.State
			}
			if t.Status != nil && t.Status.Title != "" {
				return t.Status.Title
			}
			return s
		}
	}
	return ""
}

func statusColor(cx *core.Scope, store *herd.Store, addr string) core.Color {
	for _, t := range store.Terminals.Get() {
		if t.Address == addr {
			return statusColorOf(cx, t.Word())
		}
	}
	return statusColorOf(cx, "")
}

// statusColorOf turns a program's word into a colour: blocked red,
// working amber, done green, the rest muted.
func statusColorOf(cx *core.Scope, word string) core.Color {
	c := ui.ColorsOf(cx)
	switch word {
	case "blocked", "error":
		return c.Danger()
	case "working":
		return c.Warn()
	case "done":
		return c.Up()
	}
	return c.Muted()
}

// settingsSheet picks the terminal's colours.
func settingsSheet(cx *core.Scope, theme *core.Signal[string], open *core.Signal[bool]) core.Node {
	opts := make([]ui.Option[string], 0, len(uiThemeNames()))
	for _, name := range uiThemeNames() {
		opts = append(opts, ui.Option[string]{Value: name, Label: name})
	}
	c := ui.ColorsOf(cx)
	return ui.Sheet{
		Open:    open.Get,
		OnClose: func() { open.Set(false) },
		Label:   "Settings",
		TestID:  "settings-sheet",
		Children: []core.Node{
			core.Text{Content: "Terminal theme", Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: c.Text()}},
			ui.Select[string]{
				Label:   "Theme",
				TestID:  "theme-select",
				Options: opts,
				Value:   theme.Get,
				OnChange: func(v string) {
					theme.Set(v)
				},
			},
			core.Text{
				ContentFunc: func() string {
					return "Preset: " + theme.Get() + " — follows the window on Auto."
				},
				Style: core.Style{FontSize: 12, Color: c.Muted()},
			},
		},
	}
}

// watchRoot is the round-screen version: one agent at a time, its
// transcript, a compact composer.
func watchRoot(cx *core.Scope, store *herd.Store, draft *core.Signal[string]) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{Style: core.Style{FlexGrow: 1, Padding: core.All(8), Gap: 6,
		PaddingEnv: core.EnvAll(core.EnvSafeArea)}, Children: []core.Node{
		core.Text{
			ContentFunc: func() string { return openName(store) },
			Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: c.Text()},
			TestID:      "open-name",
		},
		core.Scroll{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
			core.View{Style: core.Style{Gap: 4}, Children: transcriptRows(cx, store)},
		}},
		composer(cx, store, draft),
	}}
}

// transcriptRows builds the transcript's rows as plain children, for the
// small screens where a recycled list is overkill.
func transcriptRows(cx *core.Scope, store *herd.Store) []core.Node {
	blocks := store.Blocks.Get()
	nodes := make([]core.Node, 0, len(blocks))
	for i, b := range blocks {
		nodes = append(nodes, blockRow(cx, b, i))
	}
	return nodes
}

// transcript is the open agent's screen as a conversation.
func transcript(cx *core.Scope, store *herd.Store) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		store.Age.Get()
		blocks := store.Blocks.Get()
		rows := make([]core.Node, 0, len(blocks))
		for i, b := range blocks {
			rows = append(rows, blockRow(cx, b, i))
		}
		if len(rows) == 0 {
			rows = append(rows, core.Text{
				Content: "No messages yet.",
				Style:   core.Style{FontSize: 13, Color: ui.ColorsOf(cx).Muted()},
			})
		}
		return core.Scroll{
			Style:  core.Style{FlexGrow: 1},
			TestID: "transcript",
			Children: []core.Node{
				core.View{Style: core.Style{Gap: 8, FlexGrow: 1}, Children: rows},
			},
		}
	})
}

// blockRow draws one block: the user's line right-aligned, prose plain,
// tool calls with their output in an inset, code in a dark card.
func blockRow(cx *core.Scope, b herd.Block, i int) core.Node {
	c := ui.ColorsOf(cx)
	switch b.Kind {
	case herd.User:
		return core.View{Style: core.Style{AlignSelf: core.AlignEnd, Background: c.AccentFill(),
			CornerRadius: 12, Padding: core.Symmetric(8, 12), MaxWidth: core.Pct(80)}, Children: []core.Node{
			core.Text{Content: b.Text, Style: core.Style{Color: c.OnAccent()}, TestID: fmt.Sprintf("msg-%d", i)},
		}}
	case herd.Tool:
		var children []core.Node
		children = append(children, core.Text{Content: b.Text, Style: core.Style{FontSize: 13, Color: c.Text()}})
		for _, line := range b.Lines {
			children = append(children, core.Text{Content: line, Style: core.Style{FontSize: 12, Color: c.Muted()}})
		}
		return core.View{Style: core.Style{Background: c.Inset(), CornerRadius: 8,
			Padding: core.All(10), Gap: 4, MaxWidth: core.Pct(90)}, Children: children}
	case herd.Code:
		return core.View{Style: core.Style{Background: c.Code(), CornerRadius: 8,
			Padding: core.All(10), MaxWidth: core.Pct(90)}, Children: []core.Node{
			core.Text{Content: b.Text, Style: core.Style{FontSize: 12, Color: c.Text(), FontFamily: "JetBrains Mono"}},
		}}
	default: // Prose and ToolOut
		text := b.Text
		if text == "" {
			text = joinLines(b.Lines)
		}
		return core.Text{Content: text, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1),
			Color: c.Text(), FontSize: 14}, TestID: fmt.Sprintf("msg-%d", i)}
	}
}

func joinLines(lines []string) string {
	out := ""
	for i, l := range lines {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}

// composer sends the draft to the open agent; a leading / is a command.
func composer(cx *core.Scope, store *herd.Store, draft *core.Signal[string]) core.Node {
	send := func() {
		text := draft.Get()
		draft.Set("")
		store.Send(text)
	}
	return hStack(core.Style{Gap: 8, AlignItems: core.AlignEnd,
		PaddingEnv: core.EnvEdges{Bottom: core.EnvKeyboard}}, []core.Node{
		ui.Input{
			Value:       draft.Get,
			OnChange:    draft.Set,
			OnSubmit:    func(string) { send() },
			Placeholder: "Message the agent, or / for commands",
			TestID:      "composer",
			Style:       core.Style{FlexGrow: 1},
		},
		ui.Button{
			Text:     "Send",
			Icon:     lucide.Send,
			OnPress:  send,
			TestID:   "send",
			Disabled: func() bool { return store.Selected.Get() == "" },
		},
		ui.Button{
			Text:     "Stop",
			Icon:     lucide.Square,
			Variant:  ui.ButtonDanger,
			OnPress:  func() { store.Stop(store.Selected.Get()) },
			TestID:   "stop",
			Disabled: func() bool { return store.Selected.Get() == "" },
		},
	})
}

func main() { nsgo.Run(Root) }
