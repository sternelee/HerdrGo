package main

// The workspace: the tab strip over each tab's tree of split panes, each
// pane a card with its program's header over a terminal grid or a
// transcript.

import (
	"strings"

	"sternelee/herdr-go/internal/herd"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// workspaceView renders the active tab's tree. The caller wraps it in a
// Dynamic on Layout.Version so structural changes rebuild it.
func workspaceView(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string]) core.Node {
	tab := store.Layout.ActiveTab()
	if tab == nil {
		return emptyWorkspace(cx, store)
	}
	if tab.Zoom != "" {
		if _, p := herd.FindPane(tab, tab.Zoom); p != nil {
			return renderPane(cx, store, theme, draft, tab, p)
		}
	}
	if tab.Root == nil {
		return emptyWorkspace(cx, store)
	}
	return renderNode(cx, store, theme, draft, tab, tab.Root, true)
}

func emptyWorkspace(cx *core.Scope, store *herd.Store) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 12}, Children: []core.Node{
		core.Text{Content: "No tabs open", Style: core.Style{FontSize: 15, Color: c.Muted()}},
		ui.Button{Text: "New tab", Icon: lucide.Plus, OnPress: store.NewTab, TestID: "empty-newtab"},
	}}
}

// renderNode lays out one node of the split tree: a pane card at a leaf,
// or two children around a draggable divider at a split.
func renderNode(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string], tab *herd.Tab, n *herd.Node, root bool) core.Node {
	if n == nil {
		return core.View{}
	}
	if n.Pane != nil {
		return renderPane(cx, store, theme, draft, tab, n.Pane)
	}
	return splitNode{store: store, theme: theme, draft: draft, tab: tab, node: n}.Render(cx)
}

// splitState remembers a split's drag between rebuilds.
type splitState struct {
	ref      *core.Ref
	dragging *core.Signal[bool]
	start    *core.Signal[float32]
	startRat *core.Signal[float32]
}

var splitStates = map[string]*splitState{}

func stateOfSplit(cx *core.Scope, id string) *splitState {
	if st, ok := splitStates[id]; ok {
		return st
	}
	st := &splitState{
		ref:      &core.Ref{},
		dragging: core.NewSignal(cx, false),
		start:    core.NewSignal(cx, float32(0)),
		startRat: core.NewSignal(cx, float32(0)),
	}
	splitStates[id] = st
	return st
}

type splitNode struct {
	store *herd.Store
	theme *core.Signal[string]
	draft *core.Signal[string]
	tab   *herd.Tab
	node  *herd.Node
}

func (s splitNode) Render(cx *core.Scope) core.Node {
	st := stateOfSplit(cx, s.node.ID)
	n := s.node
	c := ui.ColorsOf(cx)

	dir := core.Row
	if n.Vertical {
		dir = core.Column
	}
	childA := renderNode(cx, s.store, s.theme, s.draft, s.tab, n.A, false)
	childB := renderNode(cx, s.store, s.theme, s.draft, s.tab, n.B, false)

	// The divider: drag moves the ratio by the pointer, double-click halves.
	divider := core.View{
		Style:  core.Style{Background: c.Border(), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		TestID: "divider-" + n.ID,
		OnPressDown: func(ev core.PressEvent) {
			st.dragging.Set(true)
			st.startRat.Set(n.Ratio)
			if n.Vertical {
				st.start.Set(float32(ev.PagePosition.Y))
			} else {
				st.start.Set(float32(ev.PagePosition.X))
			}
		},
		OnMouseMove: func(ev core.MouseEvent) {
			if !st.dragging.Get() || ev.PressedButton != core.MouseButtonLeft {
				return
			}
			b, ok := st.ref.Bounds()
			if !ok {
				return
			}
			var total float32
			var pos, start float32
			if n.Vertical {
				total = float32(b.Size.Height)
				pos = float32(ev.PagePosition.Y - b.Origin.Y)
				start = st.start.Get() - float32(b.Origin.Y)
			} else {
				total = float32(b.Size.Width)
				pos = float32(ev.PagePosition.X - b.Origin.X)
				start = st.start.Get() - float32(b.Origin.X)
			}
			if total <= 0 {
				return
			}
			_ = start
			s.store.SetRatio(n.ID, pos/total)
		},
		OnPressUp: func(core.PressEvent) { st.dragging.Set(false) },
		OnPress:   func(core.PressEvent) {},
	}
	aGrow, bGrow := n.Ratio, 1-n.Ratio
	if aGrow <= 0 {
		aGrow = 0.5
	}
	if bGrow <= 0 {
		bGrow = 0.5
	}
	if n.Vertical {
		divider.Style.Height = core.Pt(6)
		divider.Style.AlignSelf = core.AlignStretch
	} else {
		divider.Style.Width = core.Pt(6)
		divider.Style.AlignSelf = core.AlignStretch
	}
	// Double-click on the divider resets to half.
	divider.OnPress = func(ev core.PressEvent) {
		if ev.Clicks == 2 {
			s.store.SetRatio(n.ID, 0.5)
		}
	}
	// A tiny grip line in the middle.
	gripW, gripH := core.Points(2), core.Points(28)
	if n.Vertical {
		gripW, gripH = 28, 2
	}
	divider.Children = []core.Node{core.View{
		Style: core.Style{Width: core.Pt(gripW), Height: core.Pt(gripH), Background: c.Muted(), CornerRadius: 2},
	}}

	return core.View{
		Ref:   st.ref,
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Direction: dir},
		Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: aGrow, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{childA}},
			divider,
			core.View{Style: core.Style{FlexGrow: bGrow, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{childB}},
		},
	}
}

// renderPane draws one pane card: its header and its grid or transcript.
func renderPane(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string], tab *herd.Tab, p *herd.Pane) core.Node {
	c := ui.ColorsOf(cx)
	focused := tab.Focus == p.ID
	if p.Address == "" {
		return emptyPane(cx, store, p, focused)
	}

	// The pane's header line: glyph, name, title, then the buttons.
	glyph := terminalGlyph(store, p.Address)

	zoomLabel := "Zoom pane"
	if tab.Zoom == p.ID {
		zoomLabel = "Unzoom pane"
	}
	chatLabel := "Show transcript"
	chatIcon := lucide.MessageSquare
	if p.Chat {
		chatLabel = "Show terminal"
		chatIcon = lucide.Terminal
	}
	var buttons []core.Node
	if focused {
		buttons = append(buttons,
			ui.Button{
				Icon: lucide.Columns2, Label: "Split right", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				TestID:  "split-right",
				OnPress: func() { store.SplitPane(p.ID, false) },
			},
			ui.Button{
				Icon: lucide.Rows2, Label: "Split down", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				TestID:  "split-down",
				OnPress: func() { store.SplitPane(p.ID, true) },
			},
			ui.Button{
				Icon: chatIcon, Label: chatLabel, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				TestID:  "pane-chat",
				OnPress: func() { store.TogglePaneChat(p.ID) },
			},
			ui.Button{
				Icon: lucide.Maximize2, Label: zoomLabel, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				TestID:  "pane-zoom",
				OnPress: func() { store.ToggleZoom(p.ID) },
			},
			ui.Button{
				Icon: lucide.X, Label: "Close pane", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				TestID:  "pane-close",
				OnPress: func() { store.ClosePane(p.ID) },
			},
		)
	}

	headerChildren := []core.Node{}
	if glyph != nil {
		headerChildren = append(headerChildren, core.Icon{SVG: glyph, Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: c.Text()}})
	}
	headerChildren = append(headerChildren,
		core.Text{ContentFunc: func() string { return terminalName(store, p.Address) }, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: c.Text()}, TestID: "pane-name"},
		core.Text{ContentFunc: func() string { return paneSubtitle(store, p) }, Style: core.Style{FontSize: 12, Color: c.Muted(), FlexShrink: core.Shrink(1)}, TestID: "pane-title"},
		core.View{Style: core.Style{FlexGrow: 1}},
	)
	headerChildren = append(headerChildren, buttons...)

	focusRing := core.Style{}
	if focused {
		focusRing = core.Style{BorderColor: c.Accent(), BorderWidth: 1}
	}
	border := core.Style{BorderColor: c.Border(), BorderWidth: 1}
	if focused {
		border = focusRing
	}

	var body core.Node
	if p.Chat {
		body = core.View{Style: core.Style{FlexGrow: 1, Padding: core.All(10), Gap: 8}, Children: []core.Node{
			transcript(cx, store),
			composer(cx, store, draft),
		}}
	} else {
		body = TerminalGrid{Store: store, Address: p.Address, Theme: theme.Get, Family: monoFont(cx)}.Render(cx)
	}

	return core.View{
		Style:  core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}.Merge(border),
		TestID: "pane-" + p.Address,
		OnPress: func(core.PressEvent) {
			if !focused {
				store.FocusPane(p.ID)
			}
		},
		Children: []core.Node{
			hStack(core.Style{Padding: core.Symmetric(4, 6), Gap: 6, AlignItems: core.AlignCenter,
				Background: c.Inset(), Height: core.Pt(30)}, headerChildren),
			body,
		},
	}
}

// paneSubtitle is the terminal's own title or its status.
func paneSubtitle(store *herd.Store, p *herd.Pane) string {
	if p == nil || p.Address == "" {
		return ""
	}
	store.GridRev.Get() // tracked: the pane's title follows new output
	if t := store.GridTitle(p.Address); t != "" {
		return t
	}
	return terminalStatus(store, p.Address)
}

// emptyPane draws a pane with no terminal: one button starts a new shell.
func emptyPane(cx *core.Scope, store *herd.Store, p *herd.Pane, focused bool) core.Node {
	c := ui.ColorsOf(cx)
	border := core.Style{BorderColor: c.Border(), BorderWidth: 1, BorderStyle: core.BorderDashed}
	if focused {
		border.BorderColor = c.Accent()
	}
	return core.View{
		Style:  core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10}.Merge(border),
		TestID: "pane-empty",
		OnPress: func(core.PressEvent) {
			store.FocusPane(p.ID)
		},
		Children: []core.Node{
			core.Text{Content: "No terminal in this pane", Style: core.Style{FontSize: 13, Color: c.Muted()}},
			ui.Button{
				Text: "New shell", Icon: lucide.Plus, OnPress: func() { store.NewAgent("shell", "") },
				TestID: "pane-newshell",
			},
		},
	}
}

// tabStrip draws the tabs, each with a title and a close button, and a
// plus button for a new tab.
func tabStrip(cx *core.Scope, store *herd.Store) core.Node {
	c := ui.ColorsOf(cx)
	items := []core.Node{}
	for i, tab := range store.Layout.Tabs {
		index := i
		t := tab
		active := i == store.Layout.Active
		bg := c.Background()
		if active {
			bg = c.Raised()
		}
		items = append(items, core.View{
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 8), CornerRadius: 6, Background: bg},
			TestID: "tab-" + index2str(index),
			OnPress: func(core.PressEvent) {
				store.SetActiveTab(index)
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return tabTitle(store, t) },
					Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: map[bool]core.Color{true: c.Text(), false: c.Muted()}[active]},
					TestID:      "tab-title-" + index2str(index),
				},
				core.View{
					Style:   core.Style{Padding: core.All(2), CornerRadius: 4},
					TestID:  "tab-close-" + index2str(index),
					OnPress: func(core.PressEvent) { store.CloseTab(index) },
					Children: []core.Node{
						core.Icon{SVG: lucide.X(), Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: c.Muted()}},
					},
				},
			},
		})
	}
	items = append(items, ui.Button{
		Icon: lucide.Plus, Label: "New tab", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
		TestID:  "new-tab",
		OnPress: store.NewTab,
	})
	return core.Scroll{
		Horizontal: true, HideIndicator: true, TestID: "tabs",
		Style: core.Style{Height: core.Pt(32), FlexShrink: core.Shrink(0), Background: ui.ColorsOf(cx).Background()},
		Children: []core.Node{
			hStack(core.Style{Gap: 4, AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 6)}, items),
		},
	}
}

// tabTitle names a tab: its chosen title, else the focused pane's agent.
func tabTitle(store *herd.Store, t *herd.Tab) string {
	if t.Title != "" {
		return t.Title
	}
	if _, p := herd.FindPane(t, t.Focus); p != nil && p.Address != "" {
		return terminalName(store, p.Address)
	}
	if ps := herd.AllPanes(t); len(ps) > 0 {
		for _, p := range ps {
			if p.Address != "" {
				return terminalName(store, p.Address)
			}
		}
	}
	return "Tab"
}

func index2str(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return strings.TrimSpace(strings.Join([]string{string(rune('0' + i/10)), string(rune('0' + i%10))}, ""))
}
