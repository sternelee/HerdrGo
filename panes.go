package main

// The workspace, after gorex's look: a rounded pill track of tabs with
// program tiles, and pane cards with a program header over the terminal
// grid or the transcript.

import (
	"fmt"
	"strings"

	"sternelee/herdr-go/internal/herd"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// workspaceView renders the active tab's tree. The caller wraps it in a
// Dynamic on Layout.Version so structural changes rebuild it.
func workspaceView(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string], look appLook) core.Node {
	tab := store.Layout.ActiveTab()
	if tab == nil {
		return emptyWorkspace(cx, store)
	}
	if tab.Zoom != "" {
		if _, p := herd.FindPane(tab, tab.Zoom); p != nil {
			return renderPane(cx, store, theme, draft, look, tab, p)
		}
	}
	if tab.Root == nil {
		return emptyWorkspace(cx, store)
	}
	return renderNode(cx, store, theme, draft, look, tab, tab.Root)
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
func renderNode(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string], look appLook, tab *herd.Tab, n *herd.Node) core.Node {
	if n == nil {
		return core.View{}
	}
	if n.Pane != nil {
		return renderPane(cx, store, theme, draft, look, tab, n.Pane)
	}
	return splitNode{store: store, theme: theme, draft: draft, look: look, tab: tab, node: n}.Render(cx)
}

// splitState remembers a split's drag between rebuilds.
type splitState struct {
	ref      *core.Ref
	dragging *core.Signal[bool]
	hovered  *core.Signal[bool]
	// live is the ratio the drag shows as it goes: it updates the panes
	// at once without a layout change, which would rebuild the tree and
	// drop the pan in progress. The drag's end writes it into the layout.
	live *core.Signal[float32]
	// has reports whether live holds a drag's ratio yet.
	has bool
}

var splitStates = map[string]*splitState{}

func stateOfSplit(cx *core.Scope, id string) *splitState {
	if st, ok := splitStates[id]; ok {
		return st
	}
	st := &splitState{
		ref:      &core.Ref{},
		dragging: core.NewSignal(cx, false),
		hovered:  core.NewSignal(cx, false),
		live:     core.NewSignal(cx, float32(0.5)),
	}
	splitStates[id] = st
	return st
}

type splitNode struct {
	store *herd.Store
	theme *core.Signal[string]
	draft *core.Signal[string]
	look  appLook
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
	childA := renderNode(cx, s.store, s.theme, s.draft, s.look, s.tab, n.A)
	childB := renderNode(cx, s.store, s.theme, s.draft, s.look, s.tab, n.B)

	// The divider: drag moves its share to the pointer, double-click halves.
	// The drag is a pan gesture: the platform keeps reporting it to the bar
	// for the whole drag once the mouse went down on it, however far the
	// pointer travels. (A mouse-move handler only fires while the pointer
	// is over the bar, so a quick drag slipped off the 8pt bar and the
	// split stopped following.)
	vertical := n.Vertical
	divider := core.View{
		Style:  core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		TestID: "divider-" + n.ID,
		OnPan: func(ev core.PanEvent) {
			switch ev.Phase {
			case core.GestureBegan:
				st.dragging.Set(true)
				st.live.Set(n.Ratio)
				st.has = true
			case core.GestureEnded:
				// The drag is over: its ratio becomes the layout's, and
				// the tree this rebuild replaces is no longer mid-drag.
				st.dragging.Set(false)
				r := st.live.Get()
				st.has = false
				s.store.SetRatio(n.ID, r)
				return
			case core.GestureCancelled:
				st.dragging.Set(false)
				st.has = false
				st.live.Set(n.Ratio)
				return
			}
			// The boundary goes where the pointer is: measured against
			// the split's box on every step, so the bar tracks the pointer
			// exactly however fast it moves and whichever way it turns,
			// with no accumulated offset to drift or slip behind.
			b, ok := st.ref.Bounds()
			if !ok {
				return
			}
			var total, pos float32
			if vertical {
				total = float32(b.Size.Height)
				pos = float32(ev.PagePosition.Y - b.Origin.Y)
			} else {
				total = float32(b.Size.Width)
				pos = float32(ev.PagePosition.X - b.Origin.X)
			}
			if total <= 0 {
				return
			}
			st.live.Set(pos / total)
		},
		OnPress: func(ev core.PressEvent) {
			if ev.Clicks == 2 {
				s.store.SetRatio(n.ID, 0.5)
			}
		},
	}
	gripW, gripH := core.Points(3), core.Points(30)
	if vertical {
		gripW, gripH = 30, 3
	}
	// Hovering the bar lights the grip. The grip takes no pointer events
	// itself, so the hover follows the bar's enter and leave.
	divider.OnMouseEnter = func(core.MouseEvent) { st.hovered.Set(true) }
	divider.OnMouseLeave = func(core.MouseEvent) { st.hovered.Set(false) }
	divider.Children = []core.Node{core.View{
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			bg := c.Border()
			if st.hovered.Get() {
				bg = c.Muted()
			}
			return core.Style{Width: core.Pt(gripW), Height: core.Pt(gripH), Background: bg, CornerRadius: 2}
		},
	}}
	if vertical {
		divider.Style.Height = core.Pt(8)
		divider.Style.AlignSelf = core.AlignStretch
	} else {
		divider.Style.Width = core.Pt(8)
		divider.Style.AlignSelf = core.AlignStretch
	}

	// The two panes and the divider between them. While a drag goes on the
	// panes' flex weights follow the live ratio through their style alone:
	// the nodes stay mounted, so nothing is rebuilt under the pointer and
	// the divider keeps its gesture (a rebuilt tree replaced it and cut
	// the drag short, and a pane remounted mid-frame could show at the
	// wrong width). Outside a drag the weights are the layout's ratio.
	growA := func() core.Style {
		return core.Style{FlexGrow: growOf(st, n, true), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0), Padding: core.All(3)}
	}
	growB := func() core.Style {
		return core.Style{FlexGrow: growOf(st, n, false), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0), Padding: core.All(3)}
	}
	return core.View{
		Ref:   st.ref,
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Direction: dir, Background: c.Background()},
		Children: []core.Node{
			core.View{StyleFunc: growA, Children: []core.Node{childA}},
			divider,
			core.View{StyleFunc: growB, Children: []core.Node{childB}},
		},
	}
}

// growOf is a pane's flex weight in its split: the live ratio during a
// drag, else the layout's, each kept above a floor so neither pane closes.
// The live signal is read on every run, drag or not, so the style is
// bound to it from the start and follows every step of the drag.
func growOf(st *splitState, n *herd.Node, first bool) float32 {
	r := st.live.Get()
	if !st.has {
		r = n.Ratio
	}
	if first {
		return max(r, 0.02)
	}
	return max(1-r, 0.02)
}

// renderPane draws one pane card: a rounded card with its program header
// over the terminal grid or transcript.
func renderPane(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string], look appLook, tab *herd.Tab, p *herd.Pane) core.Node {
	c := ui.ColorsOf(cx)
	focused := tab.Focus == p.ID
	if p.Address == "" {
		return emptyPane(cx, store, p, focused)
	}

	prog := terminalProgramOf(store, p.Address)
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
	// The focused pane's actions. A narrow pane (one of three or more)
	// keeps only the close button; the rest appear as the pane widens.
	width := paneWidthOf(cx, p.ID)
	var buttons []core.Node
	if focused {
		w := width.Get()
		// Splitting and closing are the pane's basic actions, shown at any
		// width; the extras (pop out, chat, zoom) join as it widens.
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
		)
		if w >= 320 && len(herd.AllPanes(tab)) > 1 {
			// Only in a split: a single pane has nothing to move out.
			buttons = append(buttons, ui.Button{
				Icon: lucide.SquareSplitHorizontal, Label: "Move to new tab", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				TestID:  "pane-popout",
				OnPress: func() { store.PopPaneToNewTab(p.ID) },
			})
		}
		if w >= 220 {
			buttons = append(buttons,
				ui.Button{
					Icon: chatIcon, Label: chatLabel, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
					TestID:  "pane-chat",
					OnPress: func() { store.TogglePaneChat(p.ID) },
				},
			)
		}
		if w >= 180 {
			buttons = append(buttons,
				ui.Button{
					Icon: lucide.Maximize2, Label: zoomLabel, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
					TestID:  "pane-zoom",
					OnPress: func() { store.ToggleZoom(p.ID) },
				},
			)
		}
		buttons = append(buttons, ui.Button{
			Icon: lucide.X, Label: "Close pane", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
			TestID:  "pane-close",
			OnPress: func() { store.ClosePane(p.ID) },
		})
	}

	header := core.Dynamic(func(cx *core.Scope) core.Node {
		w := width.Get()
		children := []core.Node{programTile(cx, prog, 18, 15)}
		// Narrow panes drop the name, then the title, so the buttons keep
		// their room.
		if w >= 230 {
			children = append(children, core.Text{
				ContentFunc: func() string { return terminalName(store, p.Address) },
				Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: c.Text()},
				TestID:      "pane-name",
			})
		}
		if w >= 300 {
			children = append(children, core.Text{
				ContentFunc: func() string { return paneSubtitle(store, p.Address) },
				Style:       core.Style{FontSize: 12, Color: c.Muted(), FlexShrink: core.Shrink(1)},
				MaxLines:    1,
				TestID:      "pane-title",
			})
		}
		children = append(children, core.View{Style: core.Style{FlexGrow: 1}}, activityBadge(cx, store, p.Address))
		children = append(children, buttons...)
		return hStack(core.Style{Padding: core.Symmetric(4, 8), Gap: 6, AlignItems: core.AlignCenter,
			Background: c.Inset(), Height: core.Pt(31)}, children)
	})

	card := core.Style{
		FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0),
		Background: c.Background(), CornerRadius: 10, BorderWidth: 1, BorderColor: c.Border(),
		Overflow: core.Hidden,
	}
	if focused {
		card.BorderColor = c.Accent()
		card.Background = c.Surface()
	}

	var body core.Node
	if p.Chat {
		// The composer's suggestion list opens upward over the transcript;
		// clipping the card would cut it off at the bottom.
		card.Overflow = core.Visible
		body = chatPane(cx, store, p.Address, draft, look)
	} else {
		body = TerminalGrid{Store: store, Address: p.Address, Theme: theme.Get, FamilyFunc: look.termFamily,
			Scale: look.termMul}.Render(cx)
	}

	return core.View{
		Style:  card,
		TestID: "pane-" + p.Address,
		OnPress: func(core.PressEvent) {
			if !focused {
				store.FocusPane(p.ID)
			}
		},
		OnLayout: func(b core.Bounds) { width.Set(float32(b.Size.Width)) },
		Children: []core.Node{
			header,
			body,
		},
	}
}

// paneWidths remembers each pane's width so its header can drop the name
// and title when the pane is narrow.
var paneWidths = map[string]*core.Signal[float32]{}

func paneWidthOf(cx *core.Scope, paneID string) *core.Signal[float32] {
	if sig, ok := paneWidths[paneID]; ok {
		return sig
	}
	sig := core.NewSignal(cx, float32(400))
	paneWidths[paneID] = sig
	return sig
}

// programTile is a program's colored tile: a rounded square with the
// glyph on it, as gorex's tabs show.
func programTile(cx *core.Scope, prog program, w, h core.Points) core.Node {
	if prog.Glyph == nil {
		prog.Glyph = lucide.SquareTerminal
	}
	return core.View{
		Style: core.Style{Width: core.Pt(w), Height: core.Pt(h), Background: core.RGB(prog.TileBg),
			CornerRadius: 5, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			core.Icon{SVG: prog.Glyph(), Style: core.Style{Width: core.Pt(h * 0.68), Height: core.Pt(h * 0.68), Color: core.RGB(prog.TileFg)}},
		},
	}
}

// activityBadge shows a program printing (a green dot) or asking for
// attention (an amber dot), as gorex's panes do.
func activityBadge(cx *core.Scope, store *herd.Store, address string) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{
		Style:  core.Style{Width: core.Pt(8), Height: core.Pt(8)},
		TestID: "activity-" + address,
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			store.GridRev.Get()
			word := ""
			for _, t := range store.Terminals.Get() {
				if t.Address == address {
					word = t.Word()
					break
				}
			}
			switch {
			case word == "blocked" || word == "error":
				return dot(c.Warn())
			case store.Printing(address):
				return dot(c.Up())
			}
			return core.View{}
		})},
	}
}

func dot(col core.Color) core.Node {
	return core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: col}}
}

// programOfAddress resolves a terminal's program record.
func terminalProgramOf(store *herd.Store, addr string) program {
	for _, t := range store.Terminals.Get() {
		if t.Address == addr {
			return terminalProgram(t)
		}
	}
	return program{Name: addr, Glyph: lucide.SquareTerminal, TileBg: 0x1d2420, TileFg: 0x5fd38d}
}

// tabDetail is the faint text after a tab's name: where its agent runs.
func tabDetail(store *herd.Store, t *herd.Tab) string {
	var p *herd.Pane
	if _, fp := herd.FindPane(t, t.Focus); fp != nil {
		p = fp
	} else if ps := herd.AllPanes(t); len(ps) > 0 {
		p = ps[0]
	}
	if p == nil || p.Address == "" {
		return ""
	}
	for _, term := range store.Terminals.Get() {
		if term.Address == p.Address {
			if ws := term.Workspace(); ws != "" && ws != "~" {
				return ws
			}
		}
	}
	return ""
}

// tabAttention reports whether any pane of a tab is blocked.
func tabAttention(store *herd.Store, t *herd.Tab) bool {
	for _, p := range herd.AllPanes(t) {
		if p.Address == "" {
			continue
		}
		for _, term := range store.Terminals.Get() {
			if term.Address == p.Address {
				if w := term.Word(); w == "blocked" || w == "error" {
					return true
				}
			}
		}
	}
	return false
}

// tabBusy reports whether any pane of a tab is printing.
func tabBusy(store *herd.Store, t *herd.Tab) bool {
	for _, p := range herd.AllPanes(t) {
		if p.Address != "" && store.Printing(p.Address) {
			return true
		}
	}
	return false
}

// tabStrip draws the pill track of tabs, each with its panes' program
// tiles, its name and where it runs, and its close button, plus the plus
// button for a new tab. The caller wraps it in a Dynamic on Layout.Version.
func tabStrip(cx *core.Scope, store *herd.Store) core.Node {
	c := ui.ColorsOf(cx)
	var items []core.Node
	for i, tab := range store.Layout.Tabs {
		index := i
		t := tab
		active := i == store.Layout.Active
		items = append(items, tabItem(cx, store, index, t, active))
	}
	items = append(items, ui.Button{
		Icon: lucide.Plus, Label: "New tab", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
		Side: 24, IconSize: 14,
		TestID:  "new-tab",
		OnPress: store.NewTab,
	})
	// Tern's flat tab row: the tabs sit directly on the page under the
	// header, a hairline running the width below them, the open tab a
	// lifted plate in it. No capsule track around them.
	track := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(3, 8),
			FlexGrow: 1, MinWidth: core.Pt(0)},
		Children: items,
	}
	return core.View{
		TestID: "tabs",
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink,
			Background: c.Background(), BorderColor: c.Border(),
			Borders: core.Edges{Bottom: 1}, Height: core.Pt(40)},
		Children: []core.Node{core.Scroll{
			Horizontal: true, HideIndicator: true,
			Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
			Children: []core.Node{track},
		}},
	}
}

// tabItem draws one tab pill: the program tiles of its panes, the name and
// faint detail, and its close button (or, inactive, an attention dot or
// the printing dot).
func tabItem(cx *core.Scope, store *herd.Store, i int, t *herd.Tab, active bool) core.Node {
	c := ui.ColorsOf(cx)
	style := core.Style{
		Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Height: core.Pt(28),
		Padding: core.Symmetric(0, 9), CornerRadius: 7,
		Hover: &core.Style{Background: c.Hover()},
	}
	if active {
		// Tern's open tab: a neutral lifted plate with a hairline ring,
		// the same on the page either appearance.
		style.Background = c.Raised()
		style.BorderWidth = 1
		style.BorderColor = c.Border()
		style.FontWeight = core.FontWeightMedium
	}

	// Tiles: the focused pane's program in front, up to three stacked.
	panes := herd.AllPanes(t)
	front := 0
	for k, p := range panes {
		if p.ID == t.Focus {
			front = k
			break
		}
	}
	if front > 0 {
		panes[0], panes[front] = panes[front], panes[0]
	}
	var tiles []core.Node
	shown := 0
	for _, p := range panes {
		if p.Address == "" || shown >= 3 {
			continue
		}
		tiles = append(tiles, programTile(cx, terminalProgramOf(store, p.Address), 20, 16))
		shown++
	}

	nameCol := c.Muted()
	if active {
		nameCol = c.Text()
	}
	children := []core.Node{}
	if len(tiles) > 0 {
		children = append(children, core.View{Style: core.Style{Direction: core.Row, Gap: 1}, Children: tiles})
	}
	children = append(children,
		core.Text{
			ContentFunc: func() string { return tabTitle(store, t) },
			Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: nameCol},
			TestID:      "tab-title-" + index2str(i),
		},
		core.Text{
			ContentFunc: func() string { return tabDetail(store, t) },
			Style:       core.Style{FontSize: 11.5, Color: c.Muted()},
		},
	)

	// End cap: close on the active tab, else a status dot, else nothing.
	if active {
		children = append(children, core.View{
			Style:   core.Style{Padding: core.All(2), CornerRadius: 8, Hover: &core.Style{Background: c.Pressed()}},
			TestID:  "tab-close-" + index2str(i),
			OnPress: func(core.PressEvent) { store.CloseTab(i) },
			Children: []core.Node{
				core.Icon{SVG: lucide.X(), Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: c.Muted()}},
			},
		})
	} else {
		children = append(children, core.View{
			Style:  core.Style{Width: core.Pt(8), Height: core.Pt(8)},
			TestID: "tab-dot-" + index2str(i),
			Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
				store.GridRev.Get()
				store.Terminals.Get()
				switch {
				case tabAttention(store, t):
					return dot(c.Warn())
				case tabBusy(store, t):
					return dot(c.Up())
				}
				return core.View{}
			})},
		})
	}

	return core.View{
		Style:  style,
		TestID: "tab-" + index2str(i),
		OnPress: func(ev core.PressEvent) {
			if ev.Clicks == 2 {
				store.SetActiveTab(i)
				openRenameTab(store, t)
				return
			}
			store.SetActiveTab(i)
		},
		Children: children,
	}
}

// paneSubtitle is the terminal's own title, or its status.
func paneSubtitle(store *herd.Store, address string) string {
	if address == "" {
		return ""
	}
	store.GridRev.Get() // tracked: follows new output and activity
	if t := store.GridTitle(address); t != "" {
		return t
	}
	return terminalStatus(store, address)
}

// emptyPane draws a pane with no terminal: a dashed card with one button.
func emptyPane(cx *core.Scope, store *herd.Store, p *herd.Pane, focused bool) core.Node {
	c := ui.ColorsOf(cx)
	border := core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0),
		AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10,
		BorderColor: c.Border(), BorderWidth: 1, BorderStyle: core.BorderDashed, CornerRadius: 10}
	if focused {
		border.BorderColor = c.Accent()
	}
	return core.View{
		Style:  border,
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

// tabTitle names a tab: its chosen title, else the focused pane's agent.
func tabTitle(store *herd.Store, t *herd.Tab) string {
	if t.Title != "" {
		return t.Title
	}
	if _, p := herd.FindPane(t, t.Focus); p != nil && p.Address != "" && terminalExists(store, p.Address) {
		return terminalName(store, p.Address)
	}
	for _, p := range herd.AllPanes(t) {
		if p.Address != "" && terminalExists(store, p.Address) {
			return terminalName(store, p.Address)
		}
	}
	// An empty tab (a shell still starting) gets a quiet name rather than
	// the literal word "Tab", which said nothing.
	if t.Title != "" {
		return t.Title
	}
	return "Shell"
}

func index2str(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return fmt.Sprintf("%d", i)
}

var _ = strings.TrimSpace
