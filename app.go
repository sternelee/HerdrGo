// Command HerdrGo is the Herdr desktop client, in NSGo: machines and
// agents in a sidebar, one agent's conversation beside it.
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
	registerFonts(cx)
	store := herd.NewStore(cx)
	store.Connect()
	go startRemote()
	draft := core.NewSignal(cx, "")
	theme := core.NewSignal(cx, "Auto")
	settingsOpen := core.NewSignal(cx, false)
	if cx.Env().Idiom() == core.IdiomWatch {
		return watchRoot(cx, store, draft)
	}
	// Narrow windows (phones) open with the sidebar folded; the header's
	// toggle brings the herd forward.
	sidebarOpen := core.NewSignal(cx, cx.Env().Window().Width >= 700)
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
		Header: []core.Node{
			headerRow(cx, store, draft, theme, settingsOpen),
		},
		Content: []core.Node{
			mainPane(cx, store, draft, theme),
		},
	}
	return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
		shell,
		settingsSheet(cx, theme, settingsOpen),
	}}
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

// terminalGrid is the one grid component for this store, kept across
// rebuilds so its scroll position, refs and follow state survive.
var terminalGrids = map[*herd.Store]*TerminalGrid{}

var gridThemes = map[*herd.Store]func() string{}
var gridFonts = map[*herd.Store]string{}

func getTerminalGrid(store *herd.Store) *TerminalGrid {
	if g, ok := terminalGrids[store]; ok {
		return g
	}
	g := &TerminalGrid{Store: store, Theme: gridThemes[store], Family: gridFonts[store]}
	terminalGrids[store] = g
	return g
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

// agentsSidebar is the machines and agents list.
func agentsSidebar(cx *core.Scope, store *herd.Store, onOpened func()) core.Node {
	return ui.Sidebar{
		SectionsFunc: func() []ui.SidebarSection { return sections(cx, store) },
		Selected: func() string {
			if addr := store.Selected.Get(); addr != "" {
				return "agent:" + addr
			}
			return ""
		},
		OnSelect: func(id string) {
			if after, ok := strings.CutPrefix(id, "agent:"); ok {
				store.Select(after)
				onOpened()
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

// headerRow names the open agent and keeps the sidebar toggle.
func headerRow(cx *core.Scope, store *herd.Store, draft *core.Signal[string], theme *core.Signal[string], settingsOpen *core.Signal[bool]) core.Node {
	_ = draft
	_ = theme
	narrow := cx.Env().Window().Width < 700
	return hStack(core.Style{Gap: 12, AlignItems: core.AlignCenter, FlexGrow: 1}, []core.Node{
		core.Text{
			ContentFunc: func() string { return openName(store) },
			Style:       core.Style{FontSize: 17, FontWeight: core.FontWeightSemibold, FlexGrow: 1},
			TestID:      "open-name",
		},
		ui.Button{
			TextFunc: func() string {
				if store.Grid.Get() {
					return "Chat"
				}
				return "Terminal"
			},
			Icon:    lucide.Terminal,
			OnPress: store.ToggleGrid,
			TestID:  "grid-toggle",
		},
		ui.Button{
			TextFunc: func() string {
				if narrow {
					return ""
				}
				return "New"
			},
			Label:   "New agent",
			Icon:    lucide.Plus,
			OnPress: func() { store.NewAgent("shell", "") },
		},
		ui.Button{
			TextFunc: func() string {
				if narrow {
					return ""
				}
				return "Theme"
			},
			Label:  "Theme",
			Icon:   lucide.Palette,
			TestID: "theme-button",
			OnPress: func() {
				settingsOpen.Set(true)
			},
		},
	})
}

func openName(store *herd.Store) string {
	addr := store.Selected.Get()
	if addr == "" {
		return "Herdr"
	}
	name := terminalName(store, addr)
	if title := store.GridTitle(); store.Grid.Get() && title != "" {
		name = title
	}
	return name + "  ·  " + terminalStatus(store, addr)
}

// mainPane is the open agent: its live terminal grid, or its transcript
// with the composer, depending on the toggle and the platform.
func mainPane(cx *core.Scope, store *herd.Store, draft *core.Signal[string], theme *core.Signal[string]) core.Node {
	gridThemes[store] = theme.Get
	gridFonts[store] = monoFont(cx)
	if g, ok := terminalGrids[store]; ok {
		g.Theme = theme.Get
		g.Family = gridFonts[store]
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if store.Grid.Get() {
			return getTerminalGrid(store).Render(cx)
		}
		return core.View{Style: core.Style{FlexGrow: 1, Direction: core.Row}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, Padding: core.All(12), Gap: 8}, Children: []core.Node{
				transcript(cx, store),
				composer(cx, store, draft),
			}},
		}}
	})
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

// hStack is a row of children with a gap, in a column by default.
func hStack(style core.Style, children []core.Node) core.Node {
	style.Direction = core.Row
	return core.View{Style: style, Children: children}
}

func main() { nsgo.Run(Root) }
