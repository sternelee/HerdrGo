// Command HerdrGo is the Herdr desktop client, in NSGo: machines and
// agents in a sidebar, a workspace of tabs and split panes beside it, and
// a command palette over everything.
package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"sternelee/herdr-go/internal/herd"
	"sternelee/herdr-go/internal/relay"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/base"
	baseterm "github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"sternelee/herdr-go/internal/winframe"
)

// lastRootStore is the store the last Root made: UI tests read the
// terminal emulator's screen through it (on the engine goroutine).
var lastRootStore *herd.Store

// clampLook keeps a Look multiplier in range; zero or out-of-range values
// fall back to 1 (100%).
func clampLook(v, lo, hi float32) float32 {
	if v <= 0 {
		return 1
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// appLook carries the terminal and chat text signals through the view tree.
type appLook struct {
	termScale *core.Signal[float32]
	chatScale *core.Signal[float32]
	termFont  *core.Signal[string]
	chatFont  *core.Signal[string]
}

func (l appLook) termMul() float32 {
	if l.termScale == nil {
		return 1
	}
	if v := l.termScale.Get(); v > 0 {
		return v
	}
	return 1
}

func (l appLook) termFamily() string {
	if l.termFont == nil {
		return ""
	}
	return l.termFont.Get()
}

func (l appLook) chatMul() float32 {
	if l.chatScale == nil {
		return 1
	}
	if v := l.chatScale.Get(); v > 0 {
		return v
	}
	return 1
}

func (l appLook) chatFamily() string {
	if l.chatFont == nil {
		return ""
	}
	return l.chatFont.Get()
}

// adjustLook nudges a Look multiplier by delta, staying in [0.8, 2.0] on
// tenths.
func adjustLook(sig *core.Signal[float32], delta float32) {
	v := clampLook(sig.Get(), 0.8, 2.0) + delta
	if v < 0.8 {
		v = 0.8
	}
	if v > 2.0 {
		v = 2.0
	}
	v = float32(int(v*10+0.5)) / 10
	sig.Set(v)
}

// Root is the app's first screen.
func Root(cx *core.Scope) core.Node {
	// One app per process in production; tests start several in a row, so
	// the per-pane state maps start fresh with each root.
	gridRefs = map[string]*baseterm.Ref{}
	gridPaneSizes = map[string]*core.Signal[core.Size]{}
	gridPans = map[string]*gridPan{}
	splitStates = map[string]*splitState{}
	paneWidths = map[string]*core.Signal[float32]{}
	resetChatState()
	registerFonts(cx)
	// The app's chrome draws in Tern's paper-and-ink palette: a sunken
	// page, quiet hairlines, ink text and a restrained accent.
	cx.SetTheme(appTheme())
	setConfigRoot(cx)
	winframe.FillWorkArea(cx)
	saved := loadSettings()
	keyOverrides = loadKeyOverrides()
	// A phone link pasted into the desktop Relay field is adopted as this
	// app's desktop link, so an existing setup starts working.
	if strings.TrimSpace(saved.PhoneLink) == "" && relay.IsPhoneLink(saved.RelayURL) {
		saved.PhoneLink = strings.TrimSpace(saved.RelayURL)
		saved.RelayURL = ""
		saved.RelayOn = false
	}
	store := herd.NewStore(cx)
	lastRootStore = store
	store.SavedTabs, store.SavedActive = loadTabs()
	// A phone link (the Mobile connect link from the desktop's Settings →
	// Relay, or a LAN ws:// link) makes this app the phone: it reaches the
	// desktop's core through the relay instead of a local core.
	link := strings.TrimSpace(saved.PhoneLink)
	if env := strings.TrimSpace(os.Getenv("HERDR_LINK")); env != "" {
		link = env
	}
	phoneLink := core.NewSignal(cx, link)
	if link != "" && os.Getenv("HERDR_DEMO") != "1" {
		if err := store.ConnectVia(link); err != nil {
			store.Connect()
		}
	} else {
		store.Connect()
	}
	draft := core.NewSignal(cx, "")
	themeName := saved.Theme
	if themeName == "" {
		themeName = "Auto"
	}
	theme := core.NewSignal(cx, themeName)
	// The chosen theme drives the whole program, not just the terminal's
	// colors: a dark preset sets the app's appearance dark (title bar,
	// system controls and chrome), a light one light, and Auto follows
	// the system again. Changing it in Settings or the palette re-tints
	// every surface at once.
	cx.Effect(func() {
		name := theme.Get()
		switch {
		case isAutoTheme(name):
			cx.SetAppearance(core.AppearanceSystem)
		case termTheme(name, false).Dark:
			cx.SetAppearance(core.AppearanceDark)
		default:
			cx.SetAppearance(core.AppearanceLight)
		}
	})
	settingsOpen := core.NewSignal(cx, false)
	paletteOpen := core.NewSignal(cx, false)
	termScale := core.NewSignal(cx, clampLook(saved.TerminalScale, 0.8, 1.4))
	chatScale := core.NewSignal(cx, clampLook(saved.ChatScale, 0.8, 1.4))
	lineMul := core.NewSignal(cx, clampLook(saved.LineHeight, 0.8, 2.0))
	cellMul := core.NewSignal(cx, clampLook(saved.CellWidth, 0.8, 2.0))
	termFontDefault := builtinFont(cx)
	if saved.TerminalFont != nil {
		termFontDefault = *saved.TerminalFont
	}
	chatFontDefault := ""
	if saved.ChatFont != nil {
		chatFontDefault = *saved.ChatFont
	}
	termFont := core.NewSignal(cx, termFontDefault)
	chatFont := core.NewSignal(cx, chatFontDefault)
	sidebarMode := core.NewSignal(cx, normalizeSidebarMode(saved.SidebarMode))
	// Relay sync is opt-in: it runs only with a server address set and the
	// switch turned on.
	relayURL := core.NewSignal(cx, normalizeRelayURL(saved.RelayURL))
	relayOn := core.NewSignal(cx, saved.RelayOn && validRelayURL(saved.RelayURL))
	// relayLink is what a phone opens to reach this herd, shown in Settings
	// once relay sync is on. relayCopied briefly flips the Copy button text.
	relayLink := core.NewSignal(cx, "")
	relayCopied := core.NewSignal(cx, false)
	remote := makeRemoteCtl()
	remote.onLink = relayLink.Set
	remote.Sync(relayURL.Get(), relayOn.Get())
	saveLook := func() {
		if persistOn() {
			saveSettings(lookSettingsFromSignals(theme, termScale, chatScale, lineMul, cellMul,
				termFont, chatFont, sidebarMode, relayURL, relayOn, phoneLink))
		}
	}
	phoneConnect := func(link string) {
		link = strings.TrimSpace(link)
		if link == "" {
			return
		}
		phoneLink.Set(link)
		if err := store.ConnectVia(link); err != nil {
			store.Notice.Set("Invalid desktop link: " + err.Error())
			return
		}
		store.Notice.Set("")
		saveLook()
	}
	phoneDisconnect := func() {
		store.Disconnect()
		saveLook()
	}
	if link != "" && os.Getenv("HERDR_DEMO") != "1" {
		// Remember a link that came from HERDR_LINK, so the next launch
		// connects without it.
		saveLook()
	}
	look := appLook{termScale: termScale, chatScale: chatScale, termFont: termFont, chatFont: chatFont}
	lookLineH, lookCellW = lineMul, cellMul
	peekTerminal = store.PeekOpen
	openURL = func(uri string) { cx.OpenURL(uri, nil) }
	cx.OnNotificationPress(func(id string) {
		if rest, ok := strings.CutPrefix(id, "herdrgo:"); ok {
			if i := strings.LastIndexByte(rest, ':'); i > 0 {
				rest = rest[:i]
			}
			store.Select(rest)
		}
	})
	persistWorkspace(cx, store, theme, termScale, chatScale, lineMul, cellMul, termFont, chatFont, sidebarMode, relayURL, relayOn, phoneLink)
	renameOpen := core.NewSignal(cx, false)
	renameDraft := core.NewSignal(cx, "")
	renameCtl = &renameState{open: renameOpen, draft: renameDraft}
	addMachineOpen := core.NewSignal(cx, false)
	machineTarget := core.NewSignal(cx, "")
	machineName := core.NewSignal(cx, "")
	machineCtl.open = addMachineOpen
	if cx.Env().Idiom() == core.IdiomWatch {
		return watchRoot(cx, store, draft, look)
	}
	// The sidebar starts expanded, including on phones: the herd is the
	// app's entry point.
	sidebarOpen := core.NewSignal(cx, true)
	// compactContent is the compact layout's screen: false is the herd
	// list, true the workspace. It is separate from sidebarOpen (the wide
	// layout's sidebar visibility) so widening a window after picking an
	// agent on a narrow one brings the sidebar back beside the workspace.
	compactContent := core.NewSignal(cx, false)
	toggleSidebar := func() {
		if compactUI(cx) {
			compactContent.Set(!compactContent.Get())
			return
		}
		sidebarOpen.Set(!sidebarOpen.Get())
	}
	bindShortcuts(cx, store, theme, paletteOpen, settingsOpen, toggleSidebar, draft, termScale)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, OverModals: true}, func() {
		if settingsOpen.Get() {
			settingsOpen.Set(false)
		}
	})

	// The shell follows the window width: wide windows keep the sidebar
	// beside the workspace; narrow ones (and phones, whose idiom is always
	// compact) switch to one screen at a time, the herd list first and the
	// workspace at full width after picking an agent. A Dynamic reads the
	// width, so resizing a window (or rotating a tablet) switches live.
	sidebarWidth := core.NewSignal(cx, core.Points(0))
	shell := core.Dynamic(func(cx *core.Scope) core.Node {
		if compactUI(cx) {
			phoneSwitchToContent = func() { compactContent.Set(true) }
			if compactContent.Get() {
				return phoneContentScreen(cx, store, theme, draft, look, settingsOpen, paletteOpen, compactContent)
			}
			return phoneSidebarScreen(cx, store, sidebarMode, paletteOpen, settingsOpen, func() {
				compactContent.Set(true)
			})
		}
		phoneSwitchToContent = nil
		return desktopShell(cx, store, theme, draft, look, sidebarMode, sidebarOpen, sidebarWidth, settingsOpen, paletteOpen)
	})
	return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
		shell,
		peekOverlay(cx, store, theme, look),
		settingsSheet(cx, store, theme, settingsOpen, termScale, chatScale, lineMul, cellMul, termFont, chatFont, relayURL, relayOn, relayLink, relayCopied, remote, phoneLink, phoneConnect, phoneDisconnect, saveLook),
		renameSheet(cx, store, renameOpen, renameDraft),
		machineSheet(cx, store, addMachineOpen, machineTarget, machineName),
		palette(cx, store, theme, paletteOpen, settingsOpen, toggleSidebar, termScale, addMachineOpen),
	}}
}

// minContentWidth is the workspace's floor in the wide layout. The
// sidebar (however wide it is dragged) stops at the window's edge minus
// this, and the workspace itself is never laid out narrower: it keeps its
// width rather than squeezing the tabs and panes.
const minContentWidth core.Points = 720

// defaultSidebarWidth is the shell's sidebar width when the user has not
// dragged it (ui.SidebarShell's own default).
const defaultSidebarWidth core.Points = 240

// compactBreakpoint is the narrowest window that holds the sidebar beside
// the workspace (240 + 720). Narrower windows — and phones, whatever their
// reported width — use the compact one-screen layout.
const compactBreakpoint core.Points = defaultSidebarWidth + minContentWidth

// compactUI reports whether the window is too narrow for the sidebar
// beside the workspace: the herd list and the workspace then take turns
// at full width. It reads the window width, so a Dynamic that calls it
// follows window resizes (and tablet rotation) live; a phone idiom is
// always compact. A width of 0 means the window has not reported its size
// yet (a desktop window does so after its first layout): stay wide, the
// default desktop arrangement.
func compactUI(cx *core.Scope) bool {
	if cx.Env().Idiom() == core.IdiomPhone {
		return true
	}
	w := cx.Env().Window().Width
	return w > 0 && w < compactBreakpoint
}

// desktopShell is the wide-window layout: the sidebar beside the
// workspace in a ui.SidebarShell. The sidebar's width is the user's
// (drag its edge), capped so the workspace keeps minContentWidth:
// expanding the sidebar gives way instead of squeezing the workspace.
func desktopShell(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string], look appLook, sidebarMode *core.Signal[string], sidebarOpen *core.Signal[bool], sidebarWidth *core.Signal[core.Points], settingsOpen, paletteOpen *core.Signal[bool]) core.Node {
	return ui.SidebarShell{
		Width: func() core.Points {
			w := sidebarWidth.Get()
			if w <= 0 {
				w = defaultSidebarWidth
			}
			if win := cx.Env().Window().Width; win > 0 {
				if room := win - minContentWidth; w > room {
					w = room
				}
			}
			return w
		},
		OnWidthChange: func(w core.Points) {
			if win := cx.Env().Window().Width; win > 0 {
				if room := win - minContentWidth; room > 0 && w > room {
					w = room
				}
			}
			sidebarWidth.Set(w)
		},
		Sidebar: []core.Node{agentsSidebar(cx, store, sidebarMode, func() {})},
		SidebarFooter: []core.Node{
			ui.Button{
				Icon: lucide.Settings, Label: "Settings", Text: "Settings",
				Variant: ui.ButtonGhost, Size: ui.SizeSmall, Style: core.Style{FlexGrow: 1},
				TestID: "settings-button",
				OnPress: func() {
					settingsOpen.Set(true)
				},
			},
		},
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
			contentArea(cx, store, theme, draft, look, settingsOpen),
		},
	}
}

// phoneSwitchToContent leaves the herd list screen for the workspace in
// the compact layout (the palette picks an agent too). Nil in the wide
// layout, where the sidebar stays beside the workspace.
var phoneSwitchToContent func()

// phoneSidebarScreen is the phone's first screen: the full-width herd list
// (machines, agents, filter), with the palette and Settings.
func phoneSidebarScreen(cx *core.Scope, store *herd.Store, sidebarMode *core.Signal[string], paletteOpen, settingsOpen *core.Signal[bool], onPicked func()) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0),
			PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Bottom: core.EnvSafeArea}},
		Children: []core.Node{
			hStack(core.Style{Padding: core.Symmetric(6, 14), Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
				core.Text{Content: "HerdrGo", Style: core.Style{FontSize: 22, FontWeight: core.FontWeightBold, Color: c.Text(), FlexGrow: 1}},
				ui.Button{Icon: lucide.Search, Label: "Command palette", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
					Side: 34, IconSize: 18, TestID: "palette-button", OnPress: func() { paletteOpen.Set(true) }},
			}),
			connBanner(cx, store, settingsOpen),
			core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
				agentsSidebar(cx, store, sidebarMode, onPicked),
			}},
			core.View{TestID: "sidebar-footer", Style: core.Style{Padding: core.Symmetric(4, 8)}, Children: []core.Node{
				ui.Button{
					Icon: lucide.Settings, Label: "Settings", Text: "Settings",
					Variant: ui.ButtonGhost, Size: ui.SizeSmall, Style: core.Style{FlexGrow: 1},
					TestID:  "settings-button",
					OnPress: func() { settingsOpen.Set(true) },
				},
			}},
		},
	}
}

// phoneContentScreen is the phone's workspace screen: a header with the
// toggle back to the herd, the tab strip and the active tab's panes, all
// at the window's full width.
func phoneContentScreen(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string], look appLook, settingsOpen, paletteOpen, compactContent *core.Signal[bool]) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0),
			PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Bottom: core.EnvSafeArea}},
		Children: []core.Node{
			hStack(core.Style{Height: core.Pt(48), Padding: core.Symmetric(0, 6), Gap: 4, AlignItems: core.AlignCenter,
				Background: c.Background()}, []core.Node{
				ui.Button{Icon: lucide.PanelLeft, Label: "Machines and agents", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
					Side: 34, IconSize: 18, TestID: "sidebar-toggle", OnPress: func() { compactContent.Set(false) }},
				core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
					headerRow(cx, store, draft, settingsOpen, paletteOpen, compactContent),
				}},
			}),
			core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
				contentArea(cx, store, theme, draft, look, settingsOpen),
			}},
		},
	}
}

// peekOverlay shows a peeked agent as a floating card over the workspace
// (herdr-app's peek): its live terminal, a "Keep as tab" button and close.
func peekOverlay(cx *core.Scope, store *herd.Store, theme *core.Signal[string], look appLook) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		addr := store.Peek.Get()
		if addr == "" {
			return core.View{}
		}
		c := ui.ColorsOf(cx)
		prog := terminalProgramOf(store, addr)
		return core.View{
			Style: core.Style{Position: core.Absolute, Right: core.Pt(18), Bottom: core.Pt(18),
				Width: core.Pct(66), Height: core.Pct(58), MinWidth: core.Pt(320), MinHeight: core.Pt(220),
				Background: c.Surface(), CornerRadius: 12, BorderWidth: 1, BorderColor: c.Accent(),
				Overflow: core.Hidden, ShadowRadius: 24, ShadowColor: core.RGBA(0x000000, 0.35), ShadowOffset: core.Point{Y: 6}},
			TestID: "peek",
			Children: []core.Node{
				hStack(core.Style{Padding: core.Symmetric(5, 8), Gap: 7, AlignItems: core.AlignCenter, Background: c.Inset()}, []core.Node{
					programTile(cx, prog, 18, 15),
					core.Text{
						ContentFunc: func() string { return terminalName(store, addr) + "  ·  " + terminalStatus(store, addr) },
						Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: c.Text(), FlexGrow: 1},
						MaxLines:    1,
					},
					ui.Button{Text: "Keep as tab", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
						TestID: "peek-keep", OnPress: store.PeekKeep},
					ui.Button{Icon: lucide.X, Label: "Close peek", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
						Side: 22, IconSize: 12, TestID: "peek-close", OnPress: store.PeekClose},
				}),
				TerminalGrid{Store: store, Address: addr, Theme: theme.Get, FamilyFunc: look.termFamily,
					Scale: look.termMul}.Render(cx),
			},
		}
	})
}

// machineSheet adds an SSH machine to the core (hc machine add).
func machineSheet(cx *core.Scope, store *herd.Store, open *core.Signal[bool], target, name *core.Signal[string]) core.Node {
	add := func() {
		if target.Get() != "" {
			store.AddMachine(name.Get(), target.Get())
			name.Set("")
			target.Set("")
		}
		open.Set(false)
	}
	return ui.Sheet{
		Open:    open.Get,
		OnClose: func() { open.Set(false) },
		Label:   "Add machine",
		TestID:  "machine-sheet",
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			c := ui.ColorsOf(cx)
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				core.Text{Content: "Add machine", Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: c.Text()}},
				core.Text{Content: "How SSH reaches it: a host from ~/.ssh/config or user@host.",
					Style: core.Style{FontSize: 12, Color: c.Muted()}},
				ui.Input{Value: target.Get, OnChange: target.Set, Label: "SSH target",
					Placeholder: "vps or you@10.0.0.7", TestID: "machine-target", OnSubmit: func(string) { add() }},
				ui.Input{Value: name.Get, OnChange: name.Set, Label: "Name (optional)",
					Placeholder: "What to call it here", TestID: "machine-name", OnSubmit: func(string) { add() }},
				hStack(core.Style{Gap: 8}, []core.Node{
					ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: func() { open.Set(false) }, TestID: "machine-cancel"},
					ui.Button{Text: "Add", OnPress: add, TestID: "machine-add"},
				}),
			}}
		})},
	}
}

// contentArea is the tab strip over the active tab's split tree, both
// rebuilt when the layout changes. The shell's header is one fixed-height
// row, so the strip lives at the top of the content instead of doubling it.
func contentArea(cx *core.Scope, store *herd.Store, theme *core.Signal[string], draft *core.Signal[string], look appLook, settingsOpen *core.Signal[bool]) core.Node {
	// The wide layout never lays out the workspace narrower than
	// minContentWidth: the sidebar gives way first, and the area keeps its
	// width rather than squeezing the tabs and panes into a deformed
	// arrangement. In the compact layout the workspace is the whole
	// window, like a phone's.
	minW := core.Pt(0)
	if !compactUI(cx) {
		minW = core.Pt(minContentWidth)
	}
	return core.View{TestID: "workspace-area", Style: core.Style{FlexGrow: 1, MinWidth: minW, MinHeight: core.Pt(0)}, Children: []core.Node{
		connBanner(cx, store, settingsOpen),
		noticeBar(cx, store),
		core.Dynamic(func(cx *core.Scope) core.Node {
			store.Layout.Version.Get()
			return tabStrip(cx, store)
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			store.Layout.Version.Get()
			return core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				Children: []core.Node{workspaceView(cx, store, theme, draft, look)}}
		}),
	}}
}

// connBanner narrates a desktop link that is connecting, reconnecting or
// down, with a way into Settings to change the link.
func connBanner(cx *core.Scope, store *herd.Store, settingsOpen *core.Signal[bool]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		conn := store.Conn.Get()
		detail := store.ConnDetail.Get()
		if conn == herd.ConnReady || detail == "" {
			return core.View{}
		}
		c := ui.ColorsOf(cx)
		col := statusColorOf(cx, "working")
		if conn == herd.ConnFailed {
			col = statusColorOf(cx, "blocked")
		}
		return core.View{
			TestID: "conn-banner",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 10), Background: c.Inset(), BorderWidth: 1, BorderColor: col},
			Children: []core.Node{
				core.Text{ContentFunc: func() string { return store.ConnDetail.Get() }, Style: core.Style{FontSize: 12.5, Color: col, FlexGrow: 1}, MaxLines: 1},
				ui.Button{Text: "Link settings", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "conn-settings",
					OnPress: func() { settingsOpen.Set(true) }},
			},
		}
	})
}

// noticeBar shows the store's last error (such as a failed terminal.run)
// as a one-line hint over the workspace.
func noticeBar(cx *core.Scope, store *herd.Store) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		msg := store.Notice.Get()
		if msg == "" {
			return core.View{}
		}
		c := ui.ColorsOf(cx)
		col := statusColorOf(cx, "blocked")
		return core.View{
			Style:  core.Style{Padding: core.Symmetric(5, 10), Background: c.Inset(), BorderWidth: 1, BorderColor: col},
			TestID: "notice",
			Children: []core.Node{core.Text{
				ContentFunc: func() string { return store.Notice.Get() },
				Style:       core.Style{FontSize: 12.5, Color: col},
				MaxLines:    1,
			}},
		}
	})
}

// headerRow names the open agent and holds the window's commands.
func headerRow(cx *core.Scope, store *herd.Store, draft *core.Signal[string], settingsOpen, paletteOpen, sidebarOpen *core.Signal[bool]) core.Node {
	_ = draft
	_ = settingsOpen
	narrow := compactUI(cx)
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
func bindShortcuts(cx *core.Scope, store *herd.Store, theme *core.Signal[string], paletteOpen, settingsOpen *core.Signal[bool], toggleSidebar func(), draft *core.Signal[string], scale *core.Signal[float32]) {
	table := shortcutTable(store, theme, paletteOpen, settingsOpen, toggleSidebar, scale)
	for action, fn := range table {
		fn := fn
		if key := boundKey(action); key != "" {
			// App-wide shortcuts must fire even while a text field (the
			// terminal's hidden input, the composer, a rename field) has
			// the focus: KeyAuto would leave Ctrl+Tab and friends to the
			// field's own editing keys.
			cx.OnKeyWith(key, core.KeyOptions{When: core.KeyAlways, OverModals: true}, fn)
		}
	}
}

// cycleTab switches to the next/previous tab, wrapping.
func cycleTab(store *herd.Store, delta int) {
	n := len(store.Layout.Tabs)
	if n == 0 {
		return
	}
	next := (store.Layout.Active + delta + n) % n
	store.SetActiveTab(next)
}

// adjustScale nudges the terminal text size between 80% and 140%.
func adjustScale(scale *core.Signal[float32], delta float32) {
	v := scale.Get() + delta
	if v < 0.8 {
		v = 0.8
	}
	if v > 1.4 {
		v = 1.4
	}
	// Keep steps on tenths so it reads as 80%…140%.
	v = float32(int(v*10+0.5)) / 10
	scale.Set(v)
}

func shortcutTable(store *herd.Store, theme *core.Signal[string], paletteOpen, settingsOpen *core.Signal[bool], toggleSidebar func(), scale *core.Signal[float32]) map[string]func() {
	focusID := func() string {
		if tab := store.Layout.ActiveTab(); tab != nil {
			return tab.Focus
		}
		return ""
	}
	return map[string]func(){
		"palette": func() { paletteOpen.Set(true) },
		"newtab":  store.NewTab,
		"closetab": func() {
			store.CloseTab(store.Layout.Active)
		},
		"closePane": func() { store.ClosePane(focusID()) },
		"splitRight": func() {
			store.SplitFocused(false)
		},
		"splitDown": func() { store.SplitFocused(true) },
		"zoom":      func() { store.ToggleZoom(focusID()) },
		"chat":      func() { store.TogglePaneChat(focusID()) },
		"newAgent":  func() { store.NewAgent("shell", "") },
		"refresh":   func() { store.Refresh() },
		"sidebar":   toggleSidebar,
		"settings":  func() { settingsOpen.Set(true) },
		"renameTab": func() {
			if tab := store.Layout.ActiveTab(); tab != nil {
				openRenameTab(store, tab)
			}
		},
		"clear": func() {
			if tab := store.Layout.ActiveTab(); tab != nil {
				if _, p := herd.FindPane(tab, tab.Focus); p != nil && p.Address != "" && !p.Chat {
					store.GridInput(p.Address, "ctrl+l")
				}
			}
		},
		"zoomIn":     func() { adjustScale(scale, 0.1) },
		"zoomOut":    func() { adjustScale(scale, -0.1) },
		"zoomReset":  func() { scale.Set(1) },
		"focusLeft":  func() { store.FocusDirection("left") },
		"focusRight": func() { store.FocusDirection("right") },
		"focusUp":    func() { store.FocusDirection("up") },
		"focusDown":  func() { store.FocusDirection("down") },
		"paletteAlt": func() { paletteOpen.Set(true) },
		"nextTab":    func() { cycleTab(store, 1) },
		"prevTab":    func() { cycleTab(store, -1) },
		"tab1":       func() { store.SetActiveTab(0) },
		"tab2":       func() { store.SetActiveTab(1) },
		"tab3":       func() { store.SetActiveTab(2) },
		"tab4":       func() { store.SetActiveTab(3) },
		"tab5":       func() { store.SetActiveTab(4) },
		"tab6":       func() { store.SetActiveTab(5) },
		"tab7":       func() { store.SetActiveTab(6) },
		"tab8":       func() { store.SetActiveTab(7) },
		"tab9":       func() { store.SetActiveTab(8) },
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
		"chat":       {"mod+e", "ctrl+shift+m", "⌘E"},
		"newAgent":   {"mod+n", "ctrl+shift+n", "⌘N"},
		"refresh":    {"mod+r", "ctrl+shift+r", "⌘R"},
		"sidebar":    {"mod+b", "ctrl+shift+b", "⌘B"},
		"settings":   {"mod+comma", "ctrl+shift+comma", "⌘,"},
		"renameTab":  {"mod+shift+r", "ctrl+shift+r", "⇧⌘R / Ctrl+Shift+R"},
		"clear":      {"mod+k", "ctrl+shift+k", "⌘K / Ctrl+Shift+K"},
		"zoomIn":     {"mod+=", "ctrl+shift+=", "⌘+ / Ctrl+="},
		"zoomOut":    {"mod+-", "ctrl+-", "⌘− / Ctrl+-"},
		"zoomReset":  {"mod+0", "ctrl+0", "⌘0 / Ctrl+0"},
		"focusLeft":  {"alt+left", "alt+left", "⌥← / Alt+←"},
		"focusRight": {"alt+right", "alt+right", "⌥→ / Alt+→"},
		"focusUp":    {"alt+up", "alt+up", "⌥↑ / Alt+↑"},
		"focusDown":  {"alt+down", "alt+down", "⌥↓ / Alt+↓"},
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

// agentsSidebar is the machines and agents list, switchable between all
// live sessions and only agent terminals.
func agentsSidebar(cx *core.Scope, store *herd.Store, mode *core.Signal[string], onPicked func()) core.Node {
	c := ui.ColorsOf(cx)
	sidebar := ui.Sidebar{
		SectionsFunc: func() []ui.SidebarSection { return sections(cx, store, mode) },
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
	// The agent filter sits over the list; Esc clears it when focused.
	filterBox := core.View{Style: core.Style{Padding: core.Symmetric(6, 8)}, Children: []core.Node{
		ui.Input{
			Value:       store.Filter.Get,
			OnChange:    store.Filter.Set,
			Placeholder: "Filter agents",
			Label:       "Filter agents",
			TestID:      "agent-filter",
			Style:       core.Style{Height: core.Pt(26), FontSize: 12, Background: c.Field(), BorderColor: c.FieldBorder(), BorderWidth: 1, CornerRadius: 6},
			OnKeyPress: func(key string) {
				if key == "escape" {
					store.Filter.Set("")
				}
			},
		},
	}}
	// A Tern segmented control: an outlined track with a neutral raised
	// plate on the chosen segment, never the accent filling a row.
	modeBar := core.View{Style: core.Style{Padding: core.Symmetric(6, 8)}, Children: []core.Node{
		sidebarSegmented(cx, "Sidebar list", "sidebar-mode", []sidebarSegment{
			{Text: "Sessions", TestID: "list-sessions", On: func() bool { return normalizeSidebarMode(mode.Get()) != "agents" },
				OnPress: func() { mode.Set("sessions") }},
			{Text: "Agents", TestID: "list-agents", On: func() bool { return mode.Get() == "agents" },
				OnPress: func() { mode.Set("agents") }},
		}),
	}}
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
		modeBar,
		filterBox,
		core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{sidebar}},
	}}
}

func normalizeSidebarMode(mode string) string {
	if mode == "agents" {
		return "agents"
	}
	return "sessions"
}

func sections(cx *core.Scope, store *herd.Store, mode *core.Signal[string]) []ui.SidebarSection {
	machines := store.Machines.Get()
	terminals := store.Terminals.Get()

	var machineItems []ui.SidebarItem
	for _, m := range machines {
		name := m.Name
		if name == "" {
			name = m.Target
		}
		machineName := name
		machineItems = append(machineItems, ui.SidebarItem{
			ID:               "machine:" + name,
			Text:             name,
			Icon:             lucide.Monitor,
			Subtitle:         machineNote(m),
			Dimmed:           func() bool { return !m.Connected() },
			SubtitleIconTint: func() core.Color { return machineColor(cx, m) },
			Menu: []core.Node{
				ui.MenuItem{Text: "Remove machine", Icon: lucide.Trash, Variant: ui.MenuItemDanger,
					TestID: "machine-remove-" + machineName, OnSelect: func() { store.RemoveMachine(machineName) }},
			},
		})
	}
	machineActions := ui.Button{
		Icon: lucide.Plus, Label: "Add machine", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
		Side: 22, IconSize: 13, TestID: "add-machine",
		OnPress: func() {
			if machineCtl.open != nil {
				machineCtl.open.Set(true)
			}
		},
	}
	machineSection := ui.SidebarSection{Title: "MACHINES", Items: machineItems, Actions: machineActions}

	// Agents grouped by the folder they run in, the blocked ones counted.
	// The filter narrows them by name, address, folder or status.
	filter := strings.ToLower(strings.TrimSpace(store.Filter.Get()))
	agentsOnly := mode != nil && mode.Get() == "agents"
	bySpace := map[string][]herd.Terminal{}
	var order []string
	for _, t := range terminals {
		if !t.Live() {
			continue
		}
		if agentsOnly && !isAgentTerminal(t) {
			continue
		}
		if filter != "" && !agentMatches(store, t, filter) {
			continue
		}
		space := t.Workspace()
		if _, ok := bySpace[space]; !ok {
			order = append(order, space)
		}
		bySpace[space] = append(bySpace[space], t)
	}
	var agentSections []ui.SidebarSection
	agentSections = append(agentSections, machineSection)
	for _, space := range order {
		var items []ui.SidebarItem
		for _, t := range orderWorkers(bySpace[space]) {
			addr := t.Address
			worker := t.Parent != ""
			items = append(items, ui.SidebarItem{
				ID: "agent:" + addr,
				TextFunc: func() string {
					name := terminalName(store, addr)
					if worker {
						name = "↳ " + name
					}
					return name
				},
				Icon: func() *core.SVG { return terminalGlyph(store, addr) },
				SubtitleFunc: func() string {
					store.SeenRev.Get() // tracked: unseen-done changes the label
					if store.UnseenDone(addr) {
						return "Done"
					}
					return terminalStatus(store, addr)
				},
				SubtitleIcon:     lucide.Bot,
				SubtitleIconTint: func() core.Color { return statusColor(cx, store, addr) },
				Trailing:         unseenDot(cx, store, addr),
				Menu: []core.Node{
					ui.MenuItem{Text: "Peek", Icon: lucide.Eye, TestID: "menu-peek-" + addr, OnSelect: func() { store.PeekOpen(addr) }},
					ui.MenuItem{Text: "Open in split right", Icon: lucide.Columns2, OnSelect: func() { store.OpenInSplit(addr, false) }},
					ui.MenuItem{Text: "Open in split down", Icon: lucide.Rows2, OnSelect: func() { store.OpenInSplit(addr, true) }},
					ui.MenuItem{Text: "Stop agent", Icon: lucide.Square, Variant: ui.MenuItemDanger, OnSelect: func() { store.Stop(addr) }},
				},
				TestID: "agent-" + addr,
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

// isAgentTerminal reports whether a terminal runs a coding agent rather
// than a plain shell or utility. The core names it in Agent; when a list
// omits that (as the demo does), the foreground program and status app
// still identify known agents.
func isAgentTerminal(t herd.Terminal) bool {
	if a := strings.ToLower(baseName(t.Agent)); a != "" {
		if a == "shell" || shells[a] {
			return false
		}
		return true
	}
	for _, cand := range []string{terminalProcessName(t), baseName(t.Name), t.ForegroundName} {
		c := strings.ToLower(cand)
		if c == "" || c == "shell" || shells[c] {
			continue
		}
		if programOf(c).Agent {
			return true
		}
	}
	if t.Status != nil {
		c := strings.ToLower(baseName(t.Status.App))
		if c != "" && programOf(c).Agent {
			return true
		}
	}
	return false
}

// agentMatches reports whether a terminal matches the sidebar filter.
func agentMatches(store *herd.Store, t herd.Terminal, filter string) bool {
	hay := strings.ToLower(strings.Join([]string{
		terminalName(store, t.Address), t.Address, t.Workspace(), terminalStatus(store, t.Address), t.Name, t.Agent,
	}, " "))
	return strings.Contains(hay, filter)
}

// orderWorkers places workers (terminals with a Parent) directly under
// their parent agent, as herdr-app lists agents started by another agent.
func orderWorkers(terms []herd.Terminal) []herd.Terminal {
	byAddr := map[string]herd.Terminal{}
	for _, t := range terms {
		byAddr[t.Address] = t
	}
	children := map[string][]herd.Terminal{}
	for _, t := range terms {
		if t.Parent != "" {
			if _, ok := byAddr[t.Parent]; ok {
				children[t.Parent] = append(children[t.Parent], t)
			}
		}
	}
	seen := map[string]bool{}
	var out []herd.Terminal
	var add func(t herd.Terminal)
	add = func(t herd.Terminal) {
		if seen[t.Address] {
			return
		}
		seen[t.Address] = true
		out = append(out, t)
		for _, c := range children[t.Address] {
			add(c)
		}
	}
	for _, t := range terms {
		if t.Parent == "" {
			add(t)
		}
	}
	for _, t := range terms {
		add(t)
	}
	return out
}

// unseenDot marks an agent that finished while the user looked elsewhere.
func unseenDot(cx *core.Scope, store *herd.Store, addr string) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{
		Style:  core.Style{Width: core.Pt(8), Height: core.Pt(8)},
		TestID: "unseen-" + addr,
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			store.SeenRev.Get()
			if store.UnseenDone(addr) {
				return dot(c.Up())
			}
			return core.View{}
		})},
	}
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
			return terminalDisplayName(t)
		}
	}
	return addr
}

// terminalExists reports whether the herd still lists addr.
func terminalExists(store *herd.Store, addr string) bool {
	if addr == "" {
		return false
	}
	for _, t := range store.Terminals.Get() {
		if t.Address == addr {
			return true
		}
	}
	return false
}

// terminalDisplayName names a terminal by the program it runs ("Claude
// Code", "Shell"), not the prompt-like title; a non-synthetic name is
// the fallback. Store.spawnShell labels new tabs "shell", which is ours
// rather than a user rename.
func terminalDisplayName(t herd.Terminal) string {
	if p := terminalProgram(t); p.Name != "" && p.Name != "shell" {
		return p.Name
	}
	if t.Name != "" && t.Name != "shell" {
		return t.Name
	}
	return t.DisplayName()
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

// renameState is the open rename sheet's target and signals.
type renameState struct {
	open  *core.Signal[bool]
	draft *core.Signal[string]
	id    string
}

var renameCtl *renameState

// machineCtl is the add-machine sheet's signals, set by Root.
var machineCtl struct {
	open *core.Signal[bool]
}

// renameCtlMachine binds the add-machine sheet's open signal.
func init() {}

// openRenameTab opens the rename sheet for a tab.
func openRenameTab(store *herd.Store, t *herd.Tab) {
	if renameCtl == nil || t == nil {
		return
	}
	renameCtl.id = t.ID
	renameCtl.draft.Set(t.Title)
	renameCtl.open.Set(true)
}

// renameSheet edits the active tab's name; an empty name follows the
// focused pane again.
func renameSheet(cx *core.Scope, store *herd.Store, open *core.Signal[bool], draft *core.Signal[string]) core.Node {
	save := func() {
		if renameCtl != nil {
			for i, tab := range store.Layout.Tabs {
				if tab.ID == renameCtl.id {
					store.RenameTab(i, draft.Get())
					break
				}
			}
		}
		open.Set(false)
	}
	return ui.Sheet{
		Open:    open.Get,
		OnClose: func() { open.Set(false) },
		Label:   "Rename tab",
		TestID:  "rename-sheet",
		// Built from the Dynamic's palette: a theme switching the app's
		// appearance re-inks the sheet's text instead of leaving it in the
		// appearance it was first laid out in.
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			c := ui.ColorsOf(cx)
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				core.Text{Content: "Rename tab", Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: c.Text()}},
				ui.Input{Value: draft.Get, OnChange: draft.Set, Label: "Tab name",
					Placeholder: "Empty follows the pane", TestID: "rename-input",
					OnSubmit: func(string) { save() }},
				hStack(core.Style{Gap: 8}, []core.Node{
					ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: func() { open.Set(false) }, TestID: "rename-cancel"},
					ui.Button{Text: "Rename", OnPress: save, TestID: "rename-save"},
				}),
			}}
		})},
	}
}

// mobileHostless reports whether this device is a phone (Android or iOS),
// which cannot host a herdr-core of its own: the desktop-only Relay
// section is hidden there and only Connect to a desktop shows.
func mobileHostless(cx *core.Scope) bool {
	switch cx.Env().OS() {
	case core.OSAndroid, core.OSIOS:
		return true
	}
	return false
}

// settingsSheet picks the theme, fonts and text sizes for the terminal
// and the chat transcript.
func settingsSheet(cx *core.Scope, store *herd.Store, theme *core.Signal[string], open *core.Signal[bool],
	termScale, chatScale, lineMul, cellMul *core.Signal[float32],
	termFont, chatFont *core.Signal[string],
	relayURL *core.Signal[string], relayOn *core.Signal[bool], relayLink *core.Signal[string],
	relayCopied *core.Signal[bool],
	remote *remoteCtl, phoneLink *core.Signal[string], phoneConnect func(string), phoneDisconnect func(), saveNow func()) core.Node {
	// rootCx outlives the Dynamic nodes below: a node's own scope is
	// replaced when it re-renders, which would cancel the Copied timer.
	rootCx := cx
	// The sections are built inside the Dynamic below, from that scope's
	// palette, so a theme that changes the appearance re-inks the text
	// here instead of keeping the colours it was first laid out with.
	build := func(cx *core.Scope) []core.Node {
		opts := make([]ui.Option[string], 0, len(uiThemeNames()))
		for _, name := range uiThemeNames() {
			opts = append(opts, ui.Option[string]{Value: name, Label: name})
		}
		fontOpts := fontOptions(cx)
		c := ui.ColorsOf(cx)
		heading := func(text string) core.Node {
			return core.Text{Content: text, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: c.Text()}}
		}
		fontRow := func(label, testID string, opts []ui.Option[string], sig *core.Signal[string]) core.Node {
			return hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
				core.Text{Content: label, Style: core.Style{FontSize: 13, Color: c.Text(), FlexGrow: 1}},
				ui.Select[string]{
					Label:    label,
					TestID:   testID,
					Options:  opts,
					Value:    sig.Get,
					OnChange: sig.Set,
					Style:    core.Style{Width: core.Pt(200)},
				},
			})
		}
		// A dialog: on a desktop a centred modal over the dimmed app, on a
		// phone the same content as a sheet from the bottom.
		sections := []core.Node{}
		// herdr-core is what this app is a window onto. On a desktop, the
		// first section says whether it is here and how to get it if not;
		// a phone only connects to a desktop and has no core of its own.
		if !mobileHostless(cx) {
			sections = append(sections, coreSetupSection(rootCx, store)...)
		}
		sections = append(sections,
			heading("Connect to a desktop"),
			core.Text{
				Content: "Paste the Mobile connect link shown on the desktop under Settings → Relay (or a LAN ws:// link). This app then reaches the desktop's herd through the relay.",
				Style:   core.Style{FontSize: 12, Color: c.Muted()},
			},
			ui.Input{
				Label:       "Desktop link",
				Placeholder: "wss://herdr.leeapp.dev/c/…/nano",
				Value:       phoneLink.Get,
				OnChange: func(v string) {
					phoneLink.Set(v)
					if saveNow != nil {
						saveNow()
					}
				},
				OnSubmit: func(v string) { phoneConnect(v) },
				TestID:   "phone-link",
			},
			hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
				ui.Button{
					Text: "Connect", Label: "Connect to desktop", Variant: ui.ButtonPrimary,
					TestID: "phone-connect",
					OnPress: func() {
						phoneConnect(phoneLink.Get())
					},
				},
				ui.Button{
					Text: "Disconnect", Label: "Disconnect from desktop", Variant: ui.ButtonSecondary,
					Disabled: func() bool { return store.RemoteLink() == "" },
					TestID:   "phone-disconnect",
					OnPress:  func() { phoneDisconnect() },
				},
				core.Text{
					ContentFunc: func() string { return phoneLinkStatus(store) },
					Style:       core.Style{FontSize: 12, Color: c.Muted()},
					TestID:      "phone-link-status",
				},
			}),
			heading("Terminal theme"),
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
					name := theme.Get()
					if isAutoTheme(name) {
						return "Preset: Auto — the whole app follows the window's appearance."
					}
					return "Preset: " + name + " — the whole app takes its " + map[bool]string{true: "dark", false: "light"}[termTheme(name, false).Dark] + " appearance."
				},
				Style: core.Style{FontSize: 12, Color: c.Muted()},
			},
			heading("Terminal font"),
			fontRow("Terminal font", "terminal-font-select", fontOpts, termFont),
			heading("Terminal text size"),
			lookRow(cx, termScale, "scale", "Terminal text size", func() { adjustScale(termScale, -0.1) }, func() { adjustScale(termScale, 0.1) }),
			hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
				core.Text{Content: "Terminal line height", Style: core.Style{FontSize: 13, Color: c.Text(), FlexGrow: 1}},
				lookRow(cx, lineMul, "line", "Line height", func() { adjustLook(lineMul, -0.1) }, func() { adjustLook(lineMul, 0.1) }),
			}),
			hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
				core.Text{Content: "Terminal cell width", Style: core.Style{FontSize: 13, Color: c.Text(), FlexGrow: 1}},
				lookRow(cx, cellMul, "cell", "Cell width", func() { adjustLook(cellMul, -0.1) }, func() { adjustLook(cellMul, 0.1) }),
			}),
			heading("Chat font"),
			fontRow("Chat font", "chat-font-select", fontOpts, chatFont),
			heading("Chat text size"),
			lookRow(cx, chatScale, "chat-scale", "Chat text size", func() { adjustScale(chatScale, -0.1) }, func() { adjustScale(chatScale, 0.1) }),
		)
		// The desktop Relay section (run an agent, show the mobile connect
		// link) belongs on a computer: a phone has no local core to share, so
		// it only offers Connect to a desktop.
		if mobileHostless(cx) == false {
			sections = append(sections, []core.Node{
				heading("Relay"),
				core.Text{
					Content: "Sync this herd with phones and the web through a relay server. Nothing dials out until a server address is set and relay sync is turned on.",
					Style:   core.Style{FontSize: 12, Color: c.Muted()},
				},
				ui.Input{
					Label:       "Relay server address",
					Placeholder: "wss://herdr.leeapp.dev",
					Value:       relayURL.Get,
					OnChange: func(v string) {
						trimmed := strings.TrimSpace(v)
						// Only a complete pasted link (…/c/<code>/nano) is adopted:
						// a link typed a key at a time is not taken mid-way.
						if strings.HasSuffix(trimmed, "/nano") {
							if _, err := relay.PhoneLink(trimmed); err == nil {
								// A phone link pasted here belongs in Connect to a
								// desktop above: take it as the desktop link.
								phoneLink.Set(trimmed)
								relayURL.Set("")
								if relayOn.Get() {
									relayOn.Set(false)
									if remote != nil {
										remote.Sync("", false)
									}
								}
								if saveNow != nil {
									saveNow()
								}
								return
							}
						}
						relayURL.Set(v)
						if relayOn.Get() {
							if validRelayURL(v) {
								if remote != nil {
									remote.Sync(v, true)
								}
							} else {
								relayOn.Set(false)
								if remote != nil {
									remote.Sync(v, false)
								}
							}
						}
						if saveNow != nil {
							saveNow()
						}
					},
					TestID: "relay-url",
				},
				hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
					ui.Button{
						TextFunc: func() string {
							if relayOn.Get() {
								return "Disable relay"
							}
							return "Enable relay"
						},
						LabelFunc: func() string {
							if relayOn.Get() {
								return "Disable relay"
							}
							return "Enable relay"
						},
						Variant: ui.ButtonSecondary,
						Disabled: func() bool {
							return strings.TrimSpace(relayURL.Get()) == ""
						},
						OnPress: func() {
							if relayOn.Get() {
								relayOn.Set(false)
								if remote != nil {
									remote.Sync(relayURL.Get(), false)
								}
								if saveNow != nil {
									saveNow()
								}
								return
							}
							url := normalizeRelayURL(relayURL.Get())
							if !validRelayURL(url) {
								relayOn.Set(false)
								if remote != nil {
									remote.Sync(url, false)
								}
								if saveNow != nil {
									saveNow()
								}
								return
							}
							relayOn.Set(true)
							if saveNow != nil {
								saveNow()
							}
							if remote != nil {
								remote.Sync(url, true)
							}
						},
						TestID: "relay-toggle",
					},
					core.Text{
						ContentFunc: func() string {
							url := normalizeRelayURL(relayURL.Get())
							switch {
							case relay.IsPhoneLink(url):
								return "That is a mobile connect link — paste it under Connect to a desktop above"
							case url != "" && !validRelayURL(url):
								return "Invalid address — must start with ws:// or wss://"
							case relayOn.Get():
								return "On · " + url + " — Relay sync is on"
							case url == "":
								return "Off — Set a server address"
							default:
								return "Off"
							}
						},
						Style:  core.Style{FontSize: 12, Color: c.Muted()},
						TestID: "relay-status",
					},
				}),
				core.Dynamic(func(cx *core.Scope) core.Node {
					link := relayLink.Get()
					if link == "" {
						return core.View{Style: core.Style{Height: core.Pt(0)}}
					}
					copyLabel := "Copy"
					if relayCopied.Get() {
						copyLabel = "Copied"
					}
					return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
						core.Text{Content: "Mobile connect link", Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: c.Text()}},
						hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
							core.View{Selectable: true, Style: core.Style{FlexGrow: 1}, Children: []core.Node{
								core.Text{Content: link, Style: core.Style{FontSize: 12, Color: c.Text()}, TestID: "relay-link"},
							}},
							ui.Button{Text: copyLabel, Label: "Copy mobile connect link", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
								TestID: "relay-copy", OnPress: func() {
									copyTextToClipboard(cx, link)
									relayCopied.Set(true)
									// Armed under rootCx.Run: a Dynamic's own owner is
									// replaced when the label flips, which would stop
									// the timer before it fires.
									rootCx.Run(func() {
										rootCx.AfterFunc(1500*time.Millisecond, func() {
											rootCx.Post(func() { relayCopied.Set(false) })
										})
									})
								}},
						}),
						core.Text{Content: "On the phone's HerdrGo: Settings → Connect to a desktop → paste this link → Connect.", Style: core.Style{FontSize: 11, Color: c.Muted()}},
					}}
				}),
			}...)
		}
		return sections
	}
	// On a compact window (a phone, or a window too narrow for the sidebar
	// beside the workspace) Settings is a full screen of its own: a long
	// list in a sheet over a small window (or under the software keyboard)
	// hides most of it. Done or Escape closes it. A wide window keeps the
	// centred dialog; the width is read in a Dynamic so resizing switches.
	return core.Dynamic(func(cx *core.Scope) core.Node {
		sections := build(cx)
		if compactUI(cx) {
			if !open.Get() {
				return core.View{}
			}
			cc := ui.ColorsOf(cx)
			return core.View{
				TestID: "settings-dialog",
				Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0),
					ZIndex: 20, Background: cc.Background(),
					PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Bottom: core.EnvSafeArea}},
				Children: []core.Node{
					hStack(core.Style{Padding: core.Symmetric(8, 14), Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
						core.Text{Content: "Settings", Style: core.Style{FontSize: 20, FontWeight: core.FontWeightBold, Color: cc.Text(), FlexGrow: 1}},
						ui.Button{Text: "Done", Variant: ui.ButtonSecondary, TestID: "settings-done", OnPress: func() { open.Set(false) }},
					}),
					core.Scroll{
						TestID:   "settings-scroll",
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{core.View{Style: core.Style{Gap: 12, Padding: core.All(14)}, Children: sections}},
					},
				},
			}
		}
		// The settings are taller than a window: the scroll keeps every
		// section reachable inside the dialog.
		return ui.Dialog{
			Open:         open.Get,
			OnOpenChange: func(on bool, _ base.Reason) { open.Set(on) },
			// The dialog's own width is 440, which cramps the settings'
			// two-column rows; a settings window is 720 wide and never
			// more than 90% of the window.
			StyleFunc: func() core.Style {
				w := cx.Env().Window().Width
				if w <= 0 {
					w = 1000
				}
				return core.Style{Width: core.Pt(core.Points(min(720, w*0.9)))}
			},
			Title:  "Settings",
			Label:  "Settings",
			TestID: "settings-dialog",
			Children: []core.Node{
				core.Scroll{
					TestID: "settings-scroll",
					StyleFunc: func() core.Style {
						h := cx.Env().Window().Height
						if h <= 0 {
							h = 700
						}
						return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), MaxHeight: core.Pt(core.Points(h * 0.72))}
					},
					Children: []core.Node{core.View{Style: core.Style{Gap: 12}, Children: sections}},
				},
			},
		}
	})
}

// phoneLinkStatus is the desktop link's one-line state for Settings.
func phoneLinkStatus(store *herd.Store) string {
	link := store.RemoteLink()
	switch store.Conn.Get() {
	case herd.ConnReady:
		if link != "" {
			return "Connected to desktop"
		}
		return "Connected to local herdr-core"
	case herd.ConnConnecting:
		if detail := store.ConnDetail.Get(); detail != "" {
			return detail
		}
		return "Connecting…"
	case herd.ConnFailed:
		if detail := store.ConnDetail.Get(); detail != "" {
			return detail
		}
		return "Not connected"
	}
	if link != "" {
		return "Not connected"
	}
	return "No desktop link"
}

// lookRow is a Look multiplier's −/value/+ row.
func lookRow(cx *core.Scope, sig *core.Signal[float32], id, label string, down, up func()) core.Node {
	c := ui.ColorsOf(cx)
	return hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
		ui.Button{Text: "−", Label: "Smaller " + strings.ToLower(label), Variant: ui.ButtonSecondary, OnPress: down, TestID: id + "-down"},
		core.Text{ContentFunc: func() string { return fmt.Sprintf("%d%%", int(sig.Get()*100+0.5)) },
			Style: core.Style{FontSize: 13, Color: c.Text(), MinWidth: core.Pt(48)}, TestID: id + "-value"},
		ui.Button{Text: "+", Label: "Larger " + strings.ToLower(label), Variant: ui.ButtonSecondary, OnPress: up, TestID: id + "-up"},
		ui.Button{Text: "Reset", Variant: ui.ButtonGhost, OnPress: func() { sig.Set(1) }, TestID: id + "-reset"},
	})
}

// watchRoot is the round-screen version: one agent at a time, its
// transcript, a compact composer.
func watchRoot(cx *core.Scope, store *herd.Store, draft *core.Signal[string], look appLook) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{Style: core.Style{FlexGrow: 1, Padding: core.All(8), Gap: 6,
		PaddingEnv: core.EnvAll(core.EnvSafeArea)}, Children: []core.Node{
		core.Text{
			ContentFunc: func() string { return openName(store) },
			Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: c.Text()},
			TestID:      "open-name",
		},
		chatConversation(cx, store, store.Selected.Get()),
		chatComposer(cx, store, store.Selected.Get(), draft, chatState(cx, store.Selected.Get())),
	}}
}

// chatPane is a pane's chat view: the transcript and the composer for
// the agent in address.
func chatPane(cx *core.Scope, store *herd.Store, address string, draft *core.Signal[string], look appLook) core.Node {
	lookOf = func(*core.Scope) appLook { return look }
	state := chatState(cx, address)
	c := ui.ColorsOf(cx)
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Background: c.Surface(), Overflow: core.Visible}, Children: []core.Node{
		chatConversation(cx, store, address),
		core.View{Style: core.Style{FlexShrink: core.NoShrink, Padding: core.Symmetric(6, 10), PaddingEnv: core.EnvEdges{Bottom: core.EnvKeyboard}},
			Children: []core.Node{chatComposer(cx, store, address, draft, state)}},
	}}
}

// narrowPlaceholder is the composer's hint: shorter on a phone, where the
// full one would be cut off beside the buttons.
func narrowPlaceholder(cx *core.Scope) string {
	if compactUI(cx) {
		return "Message the agent, or /"
	}
	return "Message the agent, or / for commands"
}

// The window takes its screen's work area in Root (winframe.FillWorkArea);
// a zoomed start (WindowMaximized) would race it back to the standard state.
func main() { nsgo.Run(Root, nsgo.WindowSize(1200, 800)) }

// sidebarSegment is one choice of sidebarSegmented.
type sidebarSegment struct {
	Text    string
	TestID  string
	On      func() bool
	OnPress func()
}

// sidebarSegmented draws Tern's segmented control: a hairline-outlined
// track whose chosen segment is a neutral fill (the text's color at low
// opacity) with the text at full ink, the rest quiet. The accent is for
// small marks, not for filling a row.
func sidebarSegmented(cx *core.Scope, label, testID string, segs []sidebarSegment) core.Node {
	c := ui.ColorsOf(cx)
	var children []core.Node
	for _, s := range segs {
		seg := s
		children = append(children, core.View{
			Role:   core.RoleButton,
			Label:  seg.Text,
			TestID: seg.TestID,
			OnPress: func(core.PressEvent) {
				if seg.OnPress != nil {
					seg.OnPress()
				}
			},
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
				Height: core.Pt(24), Padding: core.Symmetric(0, 9), CornerRadius: 4,
				Hover: &core.Style{Background: c.Hover()}},
			StyleFunc: func() core.Style {
				on := seg.On != nil && seg.On()
				st := core.Style{}
				if on {
					st.Background = c.Hover()
				}
				return st
			},
			Children: []core.Node{core.Text{
				Content: seg.Text,
				Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium,
					Color: segColor(c, seg)},
				MaxLines: 1,
			}},
		})
	}
	return core.View{
		Label: label,
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2,
			Padding: core.All(2), CornerRadius: 6, BorderWidth: 1, BorderColor: c.Border(),
			FlexGrow: 1},
		Children: children,
	}
}

func segColor(c ui.Colors, seg sidebarSegment) core.Color {
	if seg.On != nil && seg.On() {
		return c.Text()
	}
	return c.Muted()
}
