package main

// The terminal grid view: the attached screen drawn as monospace rows with
// theme colours, scrollback above it, mouse selection, the keyboard wired
// to the program and the clipboard wired to the screen.

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"

	"sternelee/herdr-go/internal/herd"
	"sternelee/herdr-go/internal/term"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	// scrollbackShown caps how many rows of history are drawn; the
	// emulator keeps more.
	scrollbackShown = 400
	// Cell metrics for the 12pt line-height-17 grid, shared by layout
	// and pointer math.
	cellW = 7.8
	cellH = 17.0
)

// TerminalGrid is one terminal pane's component, keyed by the terminal
// address. Its Render may run again when the tab tree rebuilds; the refs
// and signals below live in gridStates so scroll position, follow and the
// selection survive.
type TerminalGrid struct {
	Store *herd.Store
	// Address is the terminal this pane shows.
	Address string
	// Theme names the palette ("Auto", "Ink", …); nil means Auto.
	Theme func() string
	// Family is the monospace family (registered font or fallback).
	Family string
	// Scale is the text size multiplier (nil means 1).
	Scale func() float32
}

// Look settings: the line height and cell width multipliers (1 = 100%),
// kept in package globals the grid reads; nil outside the app.
var lookLineH, lookCellW *core.Signal[float32]

func lookMul(sig *core.Signal[float32]) float32 {
	if sig == nil {
		return 1
	}
	if v := sig.Get(); v >= 0.8 && v <= 2.0 {
		return v
	}
	return 1
}

// bindGridKeys binds the terminal's special keys to the grid's focus
// scope. A View's OnKeyDown only fires when that view itself has the
// focus; with the hidden text field holding it, FocusWithin bindings are
// what delivers Enter, arrows, Tab, Ctrl chords and friends.
func bindGridKeys(cx *core.Scope, ref *core.Ref, handler func(core.KeyEvent) bool) {
	// Keys with modifiers and named keys. Letters with Control are the
	// terminal's control characters; with Alt they are ESC-prefixed.
	// Enter, Backspace and Space are the text field's own: OnSubmit sends
	// CR, OnKeyPress sends DEL and committed text includes spaces. Binding
	// them here too would send each key twice.
	named := []string{
		"tab", "escape",
		"left", "right", "up", "down", "home", "end", "pageup", "pagedown",
		"delete", "insert",
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12",
	}
	letters := "abcdefghijklmnopqrstuvwxyz0123456789"
	var keys []string
	for _, k := range named {
		keys = append(keys, k, "shift+"+k, "alt+"+k)
	}
	for i := 0; i < len(letters); i++ {
		c := string(letters[i])
		keys = append(keys, "ctrl+"+c, "ctrl+shift+"+c, "alt+"+c, "meta+"+c, "ctrl+alt+"+c)
	}
	keys = append(keys, "ctrl+space", "ctrl+enter", "ctrl+backspace", "shift+enter", "alt+enter", "alt+backspace",
		"ctrl+@", "ctrl+[", "ctrl+]", "ctrl+^", "ctrl+_", "ctrl+?")
	for _, key := range keys {
		key := key
		cx.OnKeyWith(key, core.KeyOptions{When: core.KeyAlways, FocusWithin: ref, Repeat: true}, func() {
			ev := keyEventFromName(key)
			handler(ev)
		})
	}
}

// keyEventFromName rebuilds the KeyEvent a binding fires for, from its
// normalized shortcut string ("ctrl+shift+c", "left", "alt+up").
func keyEventFromName(shortcut string) core.KeyEvent {
	var mods core.Modifiers
	key := shortcut
	for {
		switch {
		case strings.HasPrefix(key, "ctrl+"):
			mods.Control = true
			key = key[len("ctrl+"):]
		case strings.HasPrefix(key, "shift+"):
			mods.Shift = true
			key = key[len("shift+"):]
		case strings.HasPrefix(key, "alt+"):
			mods.Alt = true
			key = key[len("alt+"):]
		case strings.HasPrefix(key, "meta+"):
			mods.Platform = true
			key = key[len("meta+"):]
		default:
			return core.KeyEvent{Key: key, Modifiers: mods}
		}
	}
}

// isPrintableKey reports whether a key types a character the hidden text
// field will commit: letters, digits, symbols and space, with no Control,
// Alt or Command held (those are terminal control sequences or the app's
// own shortcuts).
func isPrintableKey(e core.KeyEvent) bool {
	if e.Modifiers.Control || e.Modifiers.Alt || e.Modifiers.Platform {
		return false
	}
	switch e.Key {
	case "enter", "return", "backspace", "tab", "escape", "space",
		"left", "right", "up", "down", "home", "end", "pageup", "pagedown",
		"delete", "insert", "shift", "ctrl", "alt", "meta", "capslock",
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
		return false
	}
	// A letter, digit, punctuation or symbol key (a single character).
	return len(e.Key) == 1
}

// modsMask is the xterm mouse modifier mask: shift 4, alt 8, ctrl 16.
func modsMask(m core.Modifiers) int {
	mask := 0
	if m.Shift {
		mask |= 4
	}
	if m.Alt {
		mask |= 8
	}
	if m.Control {
		mask |= 16
	}
	return mask
}

// gridMetrics returns the cell box and font sizes for a scale, applying
// the Look line-height and cell-width multipliers.
func gridMetrics(scale float32) (cellWv, cellHv, fontSize, lineHeight float32) {
	if scale <= 0 {
		scale = 1
	}
	lineMul := lookMul(lookLineH)
	cellMul := lookMul(lookCellW)
	return 7.8 * scale * cellMul, 17.0 * scale * lineMul, 12 * scale, 17 * scale * lineMul
}

// gridState is one pane's persistent state.
type gridState struct {
	follow   *core.Signal[bool]
	selStart *core.Signal[cellPos]
	selEnd   *core.Signal[cellPos]
	ref      *core.Ref

	// Mouse reporting state: the button held for a press we sent, and the
	// last cell reported for motion, so a drag does not repeat.
	mouseDown bool
	mouseBtn  int
	mouseLast cellPos

	// The hidden text field that commits typed text (any layout, IME).
	input     *core.Ref
	inputSig  *core.Signal[string]
	keysBound bool
}

var gridStates = map[string]*gridState{}

func paneState(cx *core.Scope, address string) *gridState {
	if st, ok := gridStates[address]; ok {
		return st
	}
	st := &gridState{
		follow:   core.NewSignal(cx, true),
		selStart: core.NewSignal(cx, cellPos{}),
		selEnd:   core.NewSignal(cx, cellPos{}),
		ref:      &core.Ref{},
		input:    &core.Ref{},
		inputSig: core.NewSignal(cx, ""),
	}
	gridStates[address] = st
	return st
}

// cellPos is a cell in the content grid: scrollback rows then visible ones.
type cellPos struct {
	X, Y int
	Set  bool
}

func (g TerminalGrid) Render(cx *core.Scope) core.Node {
	store := g.Store
	address := g.Address
	font := g.Family
	scaleNow := func() float32 {
		if g.Scale == nil {
			return 1
		}
		if sc := g.Scale(); sc > 0 {
			return sc
		}
		return 1
	}
	st := paneState(cx, address)
	ref := st.ref
	follow := st.follow
	selStart := st.selStart
	selEnd := st.selEnd

	themeOf := func() TermTheme {
		name := ""
		if g.Theme != nil {
			name = g.Theme()
		}
		return resolveTheme(cx, name)
	}

	scrollToBottom := func() {
		ref.ScrollToEnd(false)
		follow.Set(true)
	}

	// New output: follow the bottom when the user is already there.
	core.Watch(cx, func() int { return store.GridRev.Get() }, func(int) {
		if follow.Get() {
			ref.ScrollToEnd(false)
		}
	})

	selectText := func() string {
		s, e := selStart.Get(), selEnd.Get()
		if !s.Set || !e.Set || s == e {
			return ""
		}
		screen := store.GridScreen(address)
		if screen == nil {
			return ""
		}
		a, b := orderCells(s, e)
		return selectionText(screen, a, b)
	}

	// Special keys are bound with FocusWithin: the hidden text field holds
	// the keyboard focus (so the platform delivers real typed text), and a
	// View's own OnKeyDown only fires on the focused view itself — it never
	// bubbles. FocusWithin bindings fire while the grid or anything inside
	// it has the focus, which is exactly the terminal's keyboard scope.
	keyHandler := func(e core.KeyEvent) bool {
		mods := term.Mods{Shift: e.Modifiers.Shift, Ctrl: e.Modifiers.Control, Alt: e.Modifiers.Alt}

		copyNow := func() {
			if text := selectText(); text != "" {
				copyTextToClipboard(cx, text)
				return
			}
			copyTextToClipboard(cx, store.GridText(address))
		}
		pasteNow := func() {
			readTextFromClipboard(cx, func(text string) {
				if text != "" {
					store.GridPaste(address, text)
					scrollToBottom()
				}
			})
		}
		if e.Modifiers.Platform {
			switch e.Key {
			case "c":
				copyNow()
				return true
			case "v":
				pasteNow()
				return true
			case "a":
				selectAllInGrid(store, address)
				return true
			}
			return false
		}
		if e.Modifiers.Control && e.Modifiers.Shift {
			switch e.Key {
			case "c":
				copyNow()
				return true
			case "v":
				pasteNow()
				return true
			case "a":
				selectAllInGrid(store, address)
				return true
			}
		}
		// PageUp/PageDown walk the scrollback on the main screen; a
		// full-screen program owns them.
		screen := store.GridScreen(address)
		if (e.Key == "pageup" || e.Key == "pagedown") && (screen == nil || !screen.Alt) {
			h := core.Points(400)
			if b, ok := ref.Bounds(); ok {
				h = b.Size.Height
			}
			dy := h * 0.9
			if e.Key == "pageup" {
				dy = -dy
			}
			ref.ScrollBy(core.Point{Y: dy})
			return true
		}
		if e.Key == "escape" {
			selStart.Set(cellPos{})
			selEnd.Set(cellPos{})
		}
		// Printable characters are committed by the hidden text field's
		// OnChange (real layout/IME text); everything else goes to the
		// program as the bytes a terminal sends.
		if isPrintableKey(e) {
			return true
		}
		store.GridInput(address, e.Key, mods)
		scrollToBottom()
		return true
	}
	// Bind the grid's special keys once per attach; Render can run again
	// when the tab tree rebuilds, and rebinding would stack handlers.
	if !st.keysBound {
		st.keysBound = true
		bindGridKeys(cx, ref, keyHandler)
	}

	return core.View{
		Style:     core.Style{FlexGrow: 1},
		TestID:    "grid",
		Ref:       ref,
		Focusable: func() bool { return true },
		OnLayout: func(b core.Bounds) {
			if st.input != nil {
				st.input.Focus()
			} else if !ref.HoldsFocus() {
				ref.Focus()
			}
			cw, ch, _, _ := gridMetrics(scaleNow())
			store.GridSize(address, float32(b.Size.Width), float32(b.Size.Height), cw, ch)
		},
		OnKeyDown: keyHandler,
		OnPress: func(core.PressEvent) {
			if st.input != nil {
				st.input.Focus()
			} else {
				ref.Focus()
			}
		},
		OnFocus: func() {
			if scr := store.GridScreen(address); scr != nil && scr.FocusReporting {
				store.GridWrite(address, []byte("\x1b[I"))
			}
		},
		OnBlur: func() {
			if scr := store.GridScreen(address); scr != nil && scr.FocusReporting {
				store.GridWrite(address, []byte("\x1b[O"))
			}
		},
		OnMouseMove: func(ev core.MouseEvent) {
			scr := store.GridScreen(address)
			if scr != nil && scr.MouseOn() {
				// Drag (1002 with a button held) and any-motion (1003).
				reporting := scr.MouseMode == 1003 || (scr.MouseMode == 1002 && st.mouseDown)
				if !reporting {
					return
				}
				sc := scaleNow()
				c := cellAtScale(ev.Position, sc)
				if c == st.mouseLast {
					return
				}
				st.mouseLast = c
				histNow := scrollbackTail(scr)
				btn := -1 // no button: 1003 hover motion
				if st.mouseDown {
					btn = st.mouseBtn
				}
				store.GridWrite(address, scr.MouseReport(term.MouseMove, btn, c.X, c.Y-len(histNow), modsMask(ev.Modifiers)))
				return
			}
			if ev.PressedButton != core.MouseButtonLeft || !selStart.Get().Set {
				return
			}
			selEnd.Set(cellAtScale(ev.Position, scaleNow()))
		},
		OnPressUp: func(ev core.PressEvent) {
			if s, e := selStart.Get(), selEnd.Get(); s.Set && s == e {
				// A click without a drag is no selection.
				selStart.Set(cellPos{})
				selEnd.Set(cellPos{})
			}
		},
		Children: []core.Node{
			// The hidden text field: it takes the keyboard focus so the
			// platform delivers the text the user actually typed (letters,
			// shifted symbols, dead keys, IME compositions). OnChange sends
			// the committed text as UTF-8 bytes to the program and clears
			// itself, keeping the field empty.
			ui.Input{
				Ref:    st.input,
				Value:  st.inputSig.Get,
				Label:  "Terminal input",
				TestID: "grid-input",
				Style:  core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Width: core.Pt(1), Height: core.Pt(1), Opacity: core.Alpha(0.01)},
				OnChange: func(v string) {
					if v != "" {
						store.GridTextInput(address, v)
						st.inputSig.Set("")
						scrollToBottom()
					}
				},
				OnSubmit: func(string) {
					// Return reaches OnKeyPress on some backends and only
					// OnSubmit on others; OnKeyPress is the single path.
				},
				// Backspace and Return are not text: the field reports them
				// by name. Sending them here (not also in OnSubmit and not
				// as FocusWithin bindings) keeps one CR/DEL per key.
				OnKeyPress: func(key string) {
					switch key {
					case "Backspace":
						store.GridWrite(address, []byte{0x7f})
					case "Enter":
						store.GridWrite(address, []byte("\r"))
					}
				},
			},
			// A status strip when the attach is down or coming up.
			core.Dynamic(func(cx *core.Scope) core.Node {
				status := store.GridStatus(address)
				if status == "attached" {
					return core.View{Style: core.Style{Height: core.Pt(0)}}
				}
				msg := "Attaching…"
				if status == "reconnecting" {
					msg = "Connection lost — reconnecting…"
				}
				return core.View{
					Style: core.Style{Padding: core.Symmetric(2, 8), Background: core.RGB(0x161b22)},
					Children: []core.Node{core.Text{
						Content: msg,
						Style:   core.Style{FontSize: 11, Color: core.RGB(0xf0b429)},
					}},
				}
			}),
			core.View{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.Scroll{
						TestID: "grid-scroll",
						Style:  core.Style{FlexGrow: 1, Padding: core.All(6)},
						StyleFunc: func() core.Style {
							th := themeOf()
							return core.Style{FlexGrow: 1, Padding: core.All(6), Background: core.RGB(th.Bg)}
						},
						OnScroll: func(ev core.ScrollEvent) {
							if ev.Stale {
								return
							}
							// At the bottom within a line or so: follow new output.
							dist := float32(ev.ContentSize.Height) - float32(ev.Size.Height) - float32(ev.Offset.Y)
							follow.Set(dist < 24)
						},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								store.GridRev.Get() // subscribe: repaint when the screen changes
								th := themeOf()     // repaint when the theme changes
								screen := store.GridScreen(address)
								if screen == nil {
									return core.Text{
										Content: "Attaching…",
										Style:   core.Style{FontFamily: font, FontSize: 12, Color: core.RGB(th.Fg)},
									}
								}
								s0, s1 := selStart.Get(), selEnd.Get()
								selActive := s0.Set && s1.Set && s0 != s1
								if selActive {
									s0, s1 = orderCells(s0, s1)
								}
								sc := scaleNow()
								// Tracked reads: repaint when Look changes.
								_ = lookMul(lookLineH)
								_ = lookMul(lookCellW)
								cw, ch, fs, lh := gridMetrics(sc)
								_ = cw
								_ = ch
								links := addressResolver(store, address)
								rows := make([]core.Node, 0, screen.Rows+64)
								hist := scrollbackTail(screen)
								total := len(hist) + screen.Rows
								for idx := 0; idx < total; idx++ {
									var line []term.Cell
									if idx < len(hist) {
										line = hist[idx]
									} else {
										line = screen.Row(idx - len(hist))
									}
									if line == nil {
										continue
									}
									var sel *[2]int
									if selActive && idx >= s0.Y && idx <= s1.Y {
										from, to := 0, len(line)-1
										if idx == s0.Y {
											from = s0.X
										}
										if idx == s1.Y {
											to = s1.X
										}
										if from <= to {
											sel = &[2]int{from, to}
										}
									}
									// Cursor is only on the visible grid.
									visY := -1
									if idx >= len(hist) {
										visY = idx - len(hist)
									}
									rows = append(rows, rowNode(line, screen, visY, font, fs, lh, &th, sel, links))
								}
								children := append([]core.Node{}, rows...)
								// The cursor is drawn over the grid as an absolute
								// layer: a translucent block, a bottom bar or a
								// thin left bar, in the theme's cursor colour.
								if screen.CursorVisible {
									ox := float32(screen.CursorX) * cw
									oy := float32(len(hist)+screen.CursorY) * ch
									w := cw
									if row := screen.Row(screen.CursorY); row != nil && screen.CursorX < len(row) && row[screen.CursorX].Width == 2 {
										w = cw * 2
									}
									var cur core.Node
									switch screen.CursorStyle {
									case term.CursorUnderline:
										cur = core.View{TestID: "term-cursor", Style: core.Style{Position: core.Absolute, Left: core.Pt(core.Points(ox)), Top: core.Pt(core.Points(oy + ch - 2)),
											Width: core.Pt(core.Points(w)), Height: core.Pt(2), Background: core.RGB(th.Cursor)}, PointerEvents: core.PointerEventsNone}
									case term.CursorBar:
										cur = core.View{TestID: "term-cursor", Style: core.Style{Position: core.Absolute, Left: core.Pt(core.Points(ox)), Top: core.Pt(core.Points(oy)),
											Width: core.Pt(2), Height: core.Pt(core.Points(ch)), Background: core.RGB(th.Cursor)}, PointerEvents: core.PointerEventsNone}
									default:
										cur = core.View{TestID: "term-cursor", Style: core.Style{Position: core.Absolute, Left: core.Pt(core.Points(ox)), Top: core.Pt(core.Points(oy)),
											Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(ch)), Background: core.RGBA(th.Cursor, 0.5)}, PointerEvents: core.PointerEventsNone}
									}
									children = append(children, cur)
								}
								// A fresh handler context per paint: the screen,
								// scrollback and metrics as they are now.
								mouseCell := func(p core.Point) (int, int) {
									scr := store.GridScreen(address)
									if scr == nil {
										return 0, 0
									}
									c := cellAtScale(p, sc)
									return c.X, c.Y - len(scrollbackTail(scr))
								}
								handlePress := func(ev core.PressEvent, button int) bool {
									scr := store.GridScreen(address)
									if scr == nil || !scr.MouseOn() || ev.Modifiers.Shift {
										return false
									}
									col, row := mouseCell(ev.Position)
									st.mouseDown = true
									st.mouseBtn = button
									st.mouseLast = cellAtScale(ev.Position, sc)
									store.GridWrite(address, scr.MouseReport(term.MousePress, button, col, row, modsMask(ev.Modifiers)))
									return true
								}
								return core.View{
									Style: core.Style{Gap: 0, Background: core.RGB(th.Bg)},
									// Pointer events on the content: positions are
									// cell coordinates through scrollback + screen.
									OnPressDown: func(ev core.PressEvent) {
										ref.Focus()
										if handlePress(ev, term.MouseLeft) {
											return
										}
										if ev.Clicks == 2 {
											word := wordSelection(screen, hist, cellAtScale(ev.Position, sc))
											selStart.Set(word[0])
											selEnd.Set(word[1])
											return
										}
										c := cellAtScale(ev.Position, sc)
										selStart.Set(c)
										selEnd.Set(c)
									},
									OnPressUp: func(ev core.PressEvent) {
										if st.mouseDown {
											if scr := store.GridScreen(address); scr != nil && scr.MouseOn() {
												col, row := mouseCell(ev.Position)
												store.GridWrite(address, scr.MouseReport(term.MouseRelease, st.mouseBtn, col, row, modsMask(ev.Modifiers)))
											}
											st.mouseDown = false
											return
										}
										if s, e := selStart.Get(), selEnd.Get(); s.Set && s == e {
											selStart.Set(cellPos{})
											selEnd.Set(cellPos{})
										}
									},
									// Right and middle buttons report as presses of
									// their own numbers; left is OnPressDown's.
									OnMouseDown: func(ev core.MouseButtonEvent) {
										button := -1
										switch ev.Button {
										case core.MouseButtonMiddle:
											button = term.MouseMiddle
										case core.MouseButtonRight:
											button = term.MouseRight
										}
										if button < 0 {
											return
										}
										scr := store.GridScreen(address)
										if scr == nil || !scr.MouseOn() || ev.Modifiers.Shift {
											return
										}
										// mouseCell takes a Point; MouseButtonEvent
										// reports in the same view coordinates.
										c := cellAtScale(ev.Position, sc)
										row := c.Y - len(scrollbackTail(scr))
										mods := modsMask(ev.Modifiers)
										store.GridWrite(address, scr.MouseReport(term.MousePress, button, c.X, row, mods))
										store.GridWrite(address, scr.MouseReport(term.MouseRelease, button, c.X, row, mods))
									},
									// The wheel goes to the program when it asked for
									// mouse reports; otherwise the scroll view keeps
									// it for the scrollback.
									OnWheel: func(ev core.WheelEvent) {
										scr := store.GridScreen(address)
										if scr == nil || !scr.MouseOn() || ev.Delta.Y == 0 {
											return
										}
										c := cellAtScale(ev.Position, sc)
										row := c.Y - len(scrollbackTail(scr))
										btn := term.MouseWheelUp
										if ev.Delta.Y > 0 {
											btn = term.MouseWheelDown
										}
										store.GridWrite(address, scr.MouseReport(term.MousePress, btn, c.X, row, modsMask(ev.Modifiers)))
									},
									Children: children,
								}
							}),
						},
					},
					// Jump back to the bottom while scrolled up.
					core.Dynamic(func(cx *core.Scope) core.Node {
						if follow.Get() {
							return core.View{}
						}
						return core.View{
							Style: core.Style{Position: core.Absolute, Right: core.Pt(14), Bottom: core.Pt(12)},
							Children: []core.Node{ui.Button{
								Text:    "Jump to bottom",
								Icon:    lucide.ArrowDown,
								Variant: ui.ButtonSecondary,
								OnPress: scrollToBottom,
								TestID:  "grid-bottom",
							}},
						}
					}),
				},
			},
		},
	}
}

// scrollbackTail is the most recent scrollback rows, capped for drawing.
func scrollbackTail(screen *term.Screen) [][]term.Cell {
	hist := screen.Scrollback
	if len(hist) > scrollbackShown {
		hist = hist[len(hist)-scrollbackShown:]
	}
	return hist
}

// cellAt maps a point in the content view to a content cell at a scale.
func cellAt(p core.Point, scale float32) cellPos {
	return cellAtScale(p, scale)
}

// cellAtScale maps a point to a content cell at a given text scale.
func cellAtScale(p core.Point, scale float32) cellPos {
	cw, ch, _, _ := gridMetrics(scale)
	x := int(float32(p.X) / cw)
	y := int(float32(p.Y) / ch)
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	return cellPos{X: x, Y: y, Set: true}
}

// orderCells puts an unordered pair of selection ends in reading order.
func orderCells(a, b cellPos) (cellPos, cellPos) {
	if a.Y > b.Y || (a.Y == b.Y && a.X > b.X) {
		return b, a
	}
	return a, b
}

// lineAt returns the cells of a content row.
func lineAt(screen *term.Screen, hist [][]term.Cell, y int) []term.Cell {
	if y < 0 {
		return nil
	}
	if y < len(hist) {
		return hist[y]
	}
	return screen.Row(y - len(hist))
}

// wordSelection finds the run of non-space cells around a click.
func wordSelection(screen *term.Screen, hist [][]term.Cell, at cellPos) [2]cellPos {
	line := lineAt(screen, hist, at.Y)
	if line == nil {
		return [2]cellPos{at, at}
	}
	blank := func(x int) bool {
		if x < 0 || x >= len(line) {
			return true
		}
		c := line[x]
		return c.Rune == ' ' || c.Rune == 0
	}
	x := at.X
	if x >= len(line) {
		x = len(line) - 1
	}
	if blank(x) {
		return [2]cellPos{at, at}
	}
	from, to := x, x
	for from > 0 && !blank(from-1) {
		from--
	}
	for to+1 < len(line) && !blank(to+1) {
		to++
	}
	// A wide glyph's second half belongs with it.
	if line[from].Width == 0 && from > 0 {
		from--
	}
	return [2]cellPos{{X: from, Y: at.Y, Set: true}, {X: to, Y: at.Y, Set: true}}
}

// selectionText is the selected cells, each line's trailing spaces cut.
func selectionText(screen *term.Screen, s, e cellPos) string {
	hist := scrollbackTail(screen)
	var out []string
	for y := s.Y; y <= e.Y; y++ {
		line := lineAt(screen, hist, y)
		if line == nil {
			continue
		}
		from, to := 0, len(line)-1
		if y == s.Y {
			from = s.X
		}
		if y == e.Y {
			to = e.X
		}
		var b strings.Builder
		for x := from; x <= to && x < len(line); x++ {
			c := line[x]
			if c.Width == 0 {
				continue
			}
			b.WriteString(c.Text())
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return strings.Join(out, "\n")
}

// rowNode draws one row of cells as a single monospace Text with spans.
// y is the row in the visible grid, or -1 for a scrollback line.
func rowNode(row []term.Cell, screen *term.Screen, y int, font string, fontSize, lineHeight float32, th *TermTheme, sel *[2]int, links map[string]string) core.Node {
	return core.Text{
		Spans:         linkAddresses(rowSpans(row, screen, y, th, sel), links),
		NoFontScaling: true,
		Style: core.Style{
			FontFamily: font, FontSize: core.Points(fontSize),
			LineHeight: core.Points(lineHeight), LineHeightMultiple: 1,
			WhiteSpace: core.WhiteSpaceNoWrap,
			Color:      core.RGB(th.Fg), Background: core.RGB(th.Bg),
		},
		TestID: "term-row",
	}
}

// runStyle is the style key a run is grouped by.
type runStyle struct {
	fg, bg     uint32
	bold       bool
	italic     bool
	dim        bool
	strike     bool
	underline  uint8 // term.UnderlineNone..Dashed
	ulColor    uint32
	ulColorSet bool
	link       string
}

// rowSpans groups a row's cells into styled runs: colours resolved through
// the theme, attributes (bold, dim, italic, underline styles with their
// own colour, strikethrough), selection and OSC 8 links.
func rowSpans(row []term.Cell, screen *term.Screen, y int, th *TermTheme, sel *[2]int) []core.Span {
	var spans []core.Span
	var cur strings.Builder
	var curKey runStyle
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		st := core.Style{Color: core.RGB(curKey.fg), Background: core.RGB(curKey.bg)}
		if curKey.bold {
			st.FontWeight = core.FontWeightBold
		}
		if curKey.italic {
			st.FontStyle = core.FontStyleItalic
		}
		if curKey.dim {
			st.Opacity = core.Alpha(0.6)
		}
		dec := core.TextDecoration(0)
		if curKey.underline != term.UnderlineNone {
			dec |= core.TextDecorationUnderline
			st.TextDecorationStyle = decorationStyle(curKey.underline)
		}
		if curKey.strike {
			dec |= core.TextDecorationLineThrough
		}
		if curKey.link != "" && curKey.underline == term.UnderlineNone {
			dec |= core.TextDecorationUnderline
		}
		if dec != 0 {
			st.TextDecoration = dec
		}
		if curKey.ulColorSet {
			st.TextDecorationColor = core.RGB(curKey.ulColor)
		}
		var onPress func(core.PressEvent)
		if curKey.link != "" {
			uri := curKey.link
			onPress = func(core.PressEvent) { openURL(uri) }
		}
		spans = append(spans, core.Span{Content: cur.String(), Style: st, OnPress: onPress})
		cur.Reset()
	}
	pal := &th.ANSI
	for x, cell := range row {
		if cell.Width == 0 {
			continue
		}
		fg, bg := th.Fg, th.Bg
		if cell.Fg.IsSet() {
			// Bold brightens the 8 named colours, as terminals do.
			if cell.Attr&term.Bold != 0 && cell.Fg.Kind == term.ColorANSI && cell.Fg.Val < 8 {
				fg = term.Color{Kind: term.ColorANSI, Val: cell.Fg.Val + 8}.Resolve(pal)
			} else {
				fg = cell.Fg.Resolve(pal)
			}
		}
		if cell.Bg.IsSet() {
			bg = cell.Bg.Resolve(pal)
		}
		if cell.Attr&term.Reverse != 0 {
			fg, bg = bg, fg
		}
		if sel != nil && x >= sel[0] && x <= sel[1] {
			bg = th.Selection
		}
		under := cell.UnderlineStyle
		if cell.Attr&term.Underline != 0 && under == term.UnderlineNone {
			under = term.UnderlineSingle
		}
		key := runStyle{
			fg: fg, bg: bg,
			bold:      cell.Attr&term.Bold != 0,
			italic:    cell.Attr&term.Italic != 0,
			dim:       cell.Attr&term.Dim != 0,
			strike:    cell.Attr&term.Strike != 0,
			underline: under,
		}
		if cell.UnderlineColor.IsSet() {
			key.ulColorSet = true
			key.ulColor = cell.UnderlineColor.Resolve(pal)
		}
		if cell.Link > 0 && int(cell.Link) <= len(screen.Links) {
			key.link = screen.Links[cell.Link-1]
		}
		ch := cell.Text()
		if cur.Len() > 0 && key != curKey {
			flush()
		}
		curKey = key
		cur.WriteString(ch)
	}
	flush()
	if len(spans) == 0 {
		return []core.Span{{Content: " ", Style: core.Style{Color: core.RGB(th.Fg), Background: core.RGB(th.Bg)}}}
	}
	return spans
}

// decorationStyle maps an underline style to NSGo's decoration style.
func decorationStyle(u uint8) core.TextDecorationStyle {
	switch u {
	case term.UnderlineDouble:
		return core.DecorationDouble
	case term.UnderlineCurly:
		return core.DecorationWavy
	case term.UnderlineDotted:
		return core.DecorationDotted
	case term.UnderlineDashed:
		return core.DecorationDashed
	}
	return core.DecorationSolid
}

// addressResolver maps the tokens a row may print to the live terminal
// they name: bare addresses (t7) resolve on the terminal's own machine,
// "vps/t7" names one on another (herdr-app's clickable addresses).
func addressResolver(store *herd.Store, current string) map[string]string {
	terms := store.Terminals.Get()
	curMachine := ""
	for _, t := range terms {
		if t.Address == current {
			if t.Machine != "" {
				curMachine = t.Machine
			} else if i := strings.IndexByte(current, '/'); i > 0 {
				curMachine = current[:i]
			}
			break
		}
	}
	if len(terms) < 2 {
		return nil
	}
	out := map[string]string{}
	for _, t := range terms {
		full := t.Address
		if t.Machine != "" && !strings.Contains(full, "/") {
			full = t.Machine + "/" + full
		}
		if full != "" {
			out[full] = t.Address
		}
		// Short form names a terminal on the same machine.
		if t.Machine == curMachine && t.Address != full {
			out[t.Address] = t.Address
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// addressTokenRune reports whether c can be part of an address token.
func addressTokenRune(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '/' || c == '_' || c == '-' || c == '.'
}

// linkAddresses splits spans at terminal addresses and makes those tokens
// press to peek the terminal they name.
func linkAddresses(spans []core.Span, links map[string]string) []core.Span {
	if len(links) == 0 {
		return spans
	}
	var out []core.Span
	for _, sp := range spans {
		text := sp.Content
		if text == "" || sp.OnPress != nil {
			out = append(out, sp)
			continue
		}
		// Find address tokens in the plain text.
		i := 0
		last := 0
		emit := func(piece string, target string) {
			piece = strings.TrimRight(piece, ".,:;)")
			if piece == "" {
				return
			}
			n := sp
			n.Content = piece
			if target != "" {
				target := target
				n.OnPress = func(core.PressEvent) { peekTerminal(target) }
			}
			out = append(out, n)
		}
		for i < len(text) {
			if !addressTokenRune(text[i]) {
				i++
				continue
			}
			j := i
			for j < len(text) && addressTokenRune(text[j]) {
				j++
			}
			token := text[i:j]
			trimmed := strings.TrimRight(token, ".,:;)")
			if target, ok := links[trimmed]; ok {
				if i > last {
					emit(text[last:i], "")
				}
				n := sp
				n.Content = trimmed
				n.Content = trimmed
				t := target
				n.OnPress = func(core.PressEvent) { peekTerminal(t) }
				n.Style = sp.Style
				out = append(out, n)
				// Trailing punctuation back as plain text.
				if rest := token[len(trimmed):]; rest != "" {
					tail := sp
					tail.Content = rest
					tail.OnPress = nil
					out = append(out, tail)
				}
				last = j
			}
			i = j
		}
		if last == 0 {
			out = append(out, sp)
			continue
		}
		if last < len(text) {
			emit(text[last:], "")
		}
	}
	return out
}

// peekTerminal opens an address in the peek overlay; the app wires the
// current store in Root.
var peekTerminal = func(address string) {}

// openURL opens an OSC 8 link's target; the app wires the scope in Root.
var openURL = func(uri string) {}

// monoFont is the platform's monospace family: the embedded font when it
// registered, else the system's.
func monoFont(cx *core.Scope) string {
	if f := registerFonts(cx); f != "" {
		return f
	}
	switch cx.Env().OS() {
	case core.OSMacOS, core.OSIOS:
		return "Menlo"
	case core.OSWindows:
		return "Consolas"
	case core.OSAndroid:
		return "monospace"
	}
	return "DejaVu Sans Mono"
}

// focusedGridAddress is the focused pane's address when it shows a grid.
func focusedGridAddress(store *herd.Store) string {
	tab := store.Layout.ActiveTab()
	if tab == nil {
		return ""
	}
	if _, p := herd.FindPane(tab, tab.Focus); p != nil && p.Address != "" && !p.Chat {
		return p.Address
	}
	return ""
}

// selectAllInGrid selects the screen and its scrollback on the main
// screen, or just the screen in a full-screen program (herdr-app's
// terminal.select_all).
func selectAllInGrid(store *herd.Store, address string) {
	st, ok := gridStates[address]
	if !ok {
		return
	}
	screen := store.GridScreen(address)
	if screen == nil {
		return
	}
	hist := len(scrollbackTail(screen))
	startY := 0
	if screen.Alt {
		startY = hist
	}
	cols := screen.Cols
	if cols < 1 {
		cols = 1
	}
	st.selStart.Set(cellPos{X: 0, Y: startY, Set: true})
	st.selEnd.Set(cellPos{X: cols - 1, Y: hist + screen.Rows - 1, Set: true})
}

// selectionTextIn is an address's current selected text.
func selectionTextIn(store *herd.Store, address string) string {
	st, ok := gridStates[address]
	if !ok {
		return ""
	}
	s, e := st.selStart.Get(), st.selEnd.Get()
	if !s.Set || !e.Set || s == e {
		return ""
	}
	screen := store.GridScreen(address)
	if screen == nil {
		return ""
	}
	a, b := orderCells(s, e)
	return selectionText(screen, a, b)
}

// --- clipboard ---

// clipboardText pulls plain text out of native clipboard items, whichever
// format the platform puts it in.
func clipboardText(items []core.ClipboardItem) string {
	for _, item := range items {
		for _, rep := range item.Representations {
			switch rep.Type {
			case "public.utf8-plain-text", "text/plain", "text/plain;charset=utf-8", "UTF8_STRING":
				return string(rep.Data)
			case "CF_UNICODETEXT":
				return decodeUTF16(rep.Data)
			}
		}
	}
	return ""
}

func decodeUTF16(b []byte) string {
	units := make([]uint16, 0, len(b)/2)
	for len(b) >= 2 {
		u := binary.LittleEndian.Uint16(b)
		if u == 0 {
			break
		}
		units = append(units, u)
		b = b[2:]
	}
	return string(utf16.Decode(units))
}

func readTextFromClipboard(cx *core.Scope, done func(string)) {
	cx.ReadClipboardItems(func(items []core.ClipboardItem, err error) {
		if err != nil {
			done("")
			return
		}
		done(clipboardText(items))
	})
}

func copyTextToClipboard(cx *core.Scope, text string) {
	if text == "" {
		return
	}
	cx.WriteClipboardItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{{Type: "text/plain", Data: []byte(text)}},
	}})
}
