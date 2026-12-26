package main

// The terminal grid view: an NSGo terminal.View (ui's look) bound to the
// attach's terminal emulator. The view handles drawing, scrollback,
// selection, keyboard, mouse reporting, focus reporting, links, OSC 8,
// bracketed paste and the cursor.

import (
	"encoding/binary"
	"math"
	"strings"
	"sync"
	"unicode/utf16"

	"sternelee/herdr-go/internal/herd"

	baseterm "github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	uiterm "github.com/nsgo-dev/nsgo/ui/terminal"
)

// TerminalGrid is one terminal pane's component, keyed by the terminal
// address.
type TerminalGrid struct {
	Store *herd.Store
	// Address is the terminal this pane shows.
	Address string
	// Theme names the palette ("Auto", "Ink", …); nil means Auto.
	Theme func() string
	// Family is the monospace family (registered font or fallback).
	Family string
	// FamilyFunc, when set, supplies the family on each paint (it reads
	// the font setting signal).
	FamilyFunc func() string
	// Scale is the text size multiplier (nil means 1).
	Scale func() float32
}

func (g TerminalGrid) familyNow() string {
	if g.FamilyFunc != nil {
		return g.FamilyFunc()
	}
	return g.Family
}

// Grid content padding shared by the terminal view and the size the store
// is told on layout, so first attach and mounted view agree.
const (
	gridPadX core.Points = 6
	gridPadY core.Points = 4
)

var gridPadding = baseterm.Padding{X: gridPadX, Y: gridPadY}

// gridContentBox turns an outer pane body box into the terminal view's
// content box (its Padding is drawn inside it; the status strip overlays
// and takes no layout height).
func gridContentBox(width, height core.Points) (float32, float32) {
	w := float32(width) - 2*float32(gridPadX)
	h := float32(height) - 2*float32(gridPadY)
	return w, h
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

// gridMetricKey is the family and point size a measured cell box belongs
// to (before the Look width/height multipliers).
type gridMetricKey struct {
	family string
	size   float32
}

type gridCellBox struct {
	w, h float32
}

var (
	gridMetricMu    sync.Mutex
	gridMetricCache = map[gridMetricKey]gridCellBox{}
)

// gridMetrics returns the cell box and font sizes for a scale, applying
// the Look line-height and cell-width multipliers. The cell box is measured
// from the selected font the way base/terminal/view.go does, and cached by
// (family, size); without a scope or when the measurement is zero it falls
// back to the JetBrains Mono 12 pt metrics.
func gridMetrics(cx *core.Scope, scale float32, family string) (cellWv, cellHv, fontSize, lineHeight float32) {
	if scale <= 0 {
		scale = 1
	}
	lineMul := lookMul(lookLineH)
	cellMul := lookMul(lookCellW)
	cellW, cellH := float32(7.8*scale), float32(17.0*scale)
	if cx != nil {
		size := core.Points(12 * scale)
		key := gridMetricKey{family: family, size: float32(size)}
		gridMetricMu.Lock()
		box, ok := gridMetricCache[key]
		gridMetricMu.Unlock()
		if !ok {
			f := core.Font{Family: family, Size: size}
			m := cx.MeasureText(strings.Repeat("M", 16), f)
			rawW := m.Width / 16
			rawH := max(m.LineHeight, m.Ascent+m.Descent)
			if rawW > 0 && rawH > 0 {
				box = gridCellBox{
					w: max(rawW, 1),
					h: max(float32(math.Ceil(float64(rawH))), 1),
				}
				gridMetricMu.Lock()
				gridMetricCache[key] = box
				gridMetricMu.Unlock()
				ok = true
			}
		}
		if ok && box.w > 0 && box.h > 0 {
			cellW, cellH = box.w, box.h
		}
	}
	return cellW * cellMul, cellH * lineMul, 12 * scale, 17 * scale * lineMul
}

// gridPaneSizes remembers each grid's box, so a follower's (phone's)
// terminal view can size its panned content and fit its rows.
var gridPaneSizes = map[string]*core.Signal[core.Size]{}

func gridPaneSize(cx *core.Scope, address string) *core.Signal[core.Size] {
	if sig, ok := gridPaneSizes[address]; ok {
		return sig
	}
	sig := core.NewSignal(cx, core.Size{})
	gridPaneSizes[address] = sig
	return sig
}

// viewerCellBox measures the cell box the NSGo terminal view will use for
// a font size, the way its layout does (16 M's width over 16, and the
// taller of the line height and ascent+descent, rounded up).
func viewerCellBox(cx *core.Scope, font core.Font) (float32, float32) {
	if cx != nil {
		m := cx.MeasureText(strings.Repeat("M", 16), font)
		rawW := m.Width / 16
		rawH := max(m.LineHeight, m.Ascent+m.Descent)
		if rawW > 0 && rawH > 0 {
			return float32(max(rawW, 1)), float32(max(core.Points(math.Ceil(float64(rawH))), 1))
		}
	}
	return 7.8, 17
}

// gridPan is a phone terminal's pan offset over the core's grid: (0,0)
// shows the top-left of the screen, larger values show further right/down.
type gridPan struct {
	x, y *core.Signal[float32]
}

var gridPans = map[string]*gridPan{}

func gridPanOf(cx *core.Scope, address string) *gridPan {
	if p, ok := gridPans[address]; ok {
		return p
	}
	p := &gridPan{x: core.NewSignal(cx, float32(0)), y: core.NewSignal(cx, float32(0))}
	gridPans[address] = p
	return p
}

// phoneKeyBarHeight is the height of the phone's key bar under the grid.
const phoneKeyBarHeight core.Points = 40

// followerView is a phone's terminal: it shows the core's own grid at the
// user's text size instead of resizing the program, and a finger drag pans
// over it when the grid is larger than the screen. Resizing the program is
// the desktop's business: a phone narrowing its window (or opening a
// sidebar) never changes the desktop's terminal width.
func followerView(cx *core.Scope, store *herd.Store, address string, t *baseterm.Terminal,
	th *baseterm.Theme, family string, scale float32, ref *baseterm.Ref) core.Node {
	store.GridDimsRev.Get()
	pane := gridPaneSize(cx, address)
	box := pane.Get()
	cols, rows := store.GridDims(address)
	if cols <= 0 || rows <= 0 {
		cols, rows = store.TerminalDims(address)
	}
	if cols <= 0 || rows <= 0 {
		cols, rows = 100, 30
	}
	fontSize := 12 * scale
	cw, ch := viewerCellBox(cx, core.Font{Family: family, Size: core.Points(fontSize)})
	gridW := float32(cols)*cw + 2*float32(gridPadX)
	gridH := float32(rows)*ch + 2*float32(gridPadY)
	pan := gridPanOf(cx, address)
	viewportW := float32(box.Width)
	if viewportW <= 0 {
		viewportW = 360
	}
	viewportH := float32(box.Height) - float32(phoneKeyBarHeight)
	if viewportH <= 0 {
		viewportH = 560
	}
	maxX := max(float32(0), gridW-viewportW)
	maxY := max(float32(0), gridH-viewportH)
	// The offsets are read in a StyleFunc, not here: panning must not
	// rebuild the view tree (it would drop the pan gesture mid-drag).
	panX := func() float32 { return min(max(pan.x.Get(), 0), maxX) }
	panY := func() float32 { return min(max(pan.y.Get(), 0), maxY) }

	tv := uiterm.View{
		Terminal:     t,
		Theme:        th,
		DarkTheme:    th,
		Font:         core.Font{Family: family, Size: core.Points(fontSize)},
		Padding:      gridPadding,
		Cols:         cols,
		Rows:         rows,
		NoKeyBar:     true,
		AutoFocus:    true,
		PassKeys:     gridPassKeys(),
		Label:        "Terminal input",
		TestID:       "grid",
		Ref:          ref,
		OnFocus:      func() { store.GridClaim(address) },
		OnSizeChange: func(cols, rows int) { store.GridResized(address, cols, rows) },
		Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0),
			Width: core.Pt(core.Points(gridW)), Height: core.Pt(core.Points(gridH))},
	}
	var baseX, baseY float32
	return core.View{
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Direction: core.Column},
		Children: []core.Node{
			core.View{
				TestID: "grid-pan",
				Style:  core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Overflow: core.Hidden, Position: core.Relative},
				Children: []core.Node{
					core.View{
						TestID: "grid-canvas",
						StyleFunc: func() core.Style {
							return core.Style{Position: core.Absolute, Left: core.Pt(core.Points(-panX())), Top: core.Pt(core.Points(-panY())),
								Width: core.Pt(core.Points(gridW)), Height: core.Pt(core.Points(gridH))}
						},
						Children: []core.Node{tv},
					},
					// The finger layer above the terminal: a drag pans the
					// grid, a tap focuses the terminal for typing. It is
					// nearly invisible so native hit testing gives it the
					// touch instead of the terminal's inner scroll layer.
					core.View{
						TestID: "grid-touch",
						Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0),
							Background: core.RGBA(0x000000, 0.002)},
						OnPan: func(e core.PanEvent) {
							switch e.Phase {
							case core.GestureBegan:
								baseX, baseY = pan.x.Get(), pan.y.Get()
							case core.GestureChanged, core.GestureEnded:
								pan.x.Set(min(max(baseX-float32(e.Translation.X), 0), maxX))
								pan.y.Set(min(max(baseY-float32(e.Translation.Y), 0), maxY))
							}
						},
						OnPress: func(core.PressEvent) { ref.Focus() },
					},
				},
			},
			phoneKeyBar(cx, store, address, ref),
		},
	}
}

// phoneKeyBar is the phone's own key bar over the software keyboard: the
// keys a phone keyboard lacks (Esc, Tab, Ctrl chords, arrows), fixed at
// the bottom of the screen while the terminal above it is panned.
func phoneKeyBar(cx *core.Scope, store *herd.Store, address string, ref *baseterm.Ref) core.Node {
	keys := []struct{ label, key string }{
		{"Esc", "escape"}, {"Tab", "tab"},
		{"^C", "ctrl+c"}, {"^D", "ctrl+d"}, {"^L", "ctrl+l"},
		{"←", "left"}, {"↑", "up"}, {"↓", "down"}, {"→", "right"},
	}
	var items []core.Node
	for _, k := range keys {
		k := k
		items = append(items, ui.Button{
			Text: k.label, Label: k.label, Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
			TestID: "kbar-" + strings.ReplaceAll(k.key, "+", "-"),
			OnPress: func() {
				store.GridInput(address, k.key)
				// Keep the keyboard on the terminal for the next typed key.
				ref.Focus()
			},
		})
	}
	return core.Scroll{
		Horizontal: true, HideIndicator: true, TestID: "phone-keybar",
		Style:    core.Style{FlexShrink: core.NoShrink, Padding: core.Symmetric(4, 6), Background: ui.ColorsOf(cx).Raised()},
		Children: []core.Node{hStack(core.Style{Gap: 6, AlignItems: core.AlignCenter}, items)},
	}
}

// gridRefs binds each address's terminal.View ref so the palette's
// selection and copy actions can reach the mounted view.
var gridRefs = map[string]*baseterm.Ref{}

func gridRef(address string) *baseterm.Ref {
	if r, ok := gridRefs[address]; ok {
		return r
	}
	r := &baseterm.Ref{}
	gridRefs[address] = r
	return r
}

func (g TerminalGrid) Render(cx *core.Scope) core.Node {
	store := g.Store
	address := g.Address
	ref := gridRef(address)
	scaleNow := func() float32 {
		if g.Scale == nil {
			return 1
		}
		if sc := g.Scale(); sc > 0 {
			return sc
		}
		return 1
	}
	themeOf := func(cx *core.Scope) *baseterm.Theme {
		return gridTheme(resolveTheme(cx, g.themeName()))
	}

	return core.View{
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Direction: core.Column, Position: core.Relative},
		OnLayout: func(b core.Bounds) {
			// The pane measured its box: the first OnLayout starts the
			// attach at that size; after that the mounted view owns sizing.
			if b.Size.Width <= 0 || b.Size.Height <= 0 {
				return
			}
			gridPaneSize(cx, address).Set(b.Size)
			w, h := gridContentBox(b.Size.Width, b.Size.Height)
			if w < 1 {
				w = 1
			}
			if h < 1 {
				h = 1
			}
			cw, ch, _, _ := gridMetrics(cx, scaleNow(), g.familyNow())
			store.GridSize(address, w, h, cw, ch)
		},
		Children: []core.Node{
			// A status strip when the attach is down or coming up.
			core.Dynamic(func(cx *core.Scope) core.Node {
				store.GridRev.Get()
				status := store.GridStatus(address)
				if status == "attached" {
					return core.View{TestID: "grid-status", Style: core.Style{Position: core.Absolute, Height: core.Pt(0)}}
				}
				msg := "Attaching…"
				if status == "reconnecting" {
					msg = "Connection lost — reconnecting…"
				}
				return core.View{
					TestID: "grid-status",
					Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), ZIndex: 1,
						Padding: core.Symmetric(2, 8), Background: core.RGB(0x161b22)},
					Children: []core.Node{core.Text{
						Content: msg,
						Style:   core.Style{FontSize: 11, Color: core.RGB(0xf0b429)},
					}},
				}
			}),
			// The terminal view rebinds only when the attach gets a new
			// terminal or theme/scale change; output repaints itself.
			core.Dynamic(func(cx *core.Scope) core.Node {
				store.GridTermRev.Get()
				t := store.GridTerminal(address)
				if t == nil {
					return core.View{
						TestID: "grid",
						Style:  core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{core.Text{
							Content: "Attaching…",
							Style:   core.Style{FontFamily: g.familyNow(), FontSize: 12, Color: core.RGB(resolveTheme(cx, g.themeName()).Fg)},
						}},
					}
				}
				scale := scaleNow()
				family := g.familyNow()
				th := themeOf(cx)
				if store.RemoteLink() != "" {
					return followerView(cx, store, address, t, th, family, scale, ref)
				}
				return uiterm.View{
					Terminal:     t,
					Theme:        th,
					DarkTheme:    th,
					Font:         core.Font{Family: family, Size: core.Points(12 * scale)},
					Padding:      gridPadding,
					AutoFocus:    true,
					PassKeys:     gridPassKeys(),
					Label:        "Terminal input",
					TestID:       "grid",
					Ref:          ref,
					OnFocus:      func() { store.GridClaim(address) },
					OnSizeChange: func(cols, rows int) { store.GridResized(address, cols, rows) },
					Style:        core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				}
			}),
		},
	}
}

// gridPassKeys leaves the app's own shortcuts to the app, so the terminal
// view's FocusWithin key bindings do not swallow them (Ctrl+Tab cycles
// tabs, and Ctrl+Shift+<letter> chords belong to the app off Apple).
func gridPassKeys() []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for action := range keyActions() {
		add(boundKey(action))
	}
	return out
}

func (g TerminalGrid) themeName() string {
	if g.Theme == nil {
		return ""
	}
	return g.Theme()
}

// gridTheme maps the app's palette to NSGo terminal's theme.
func gridTheme(t TermTheme) *baseterm.Theme {
	th := &baseterm.Theme{
		Foreground: core.RGB(t.Fg),
		Background: core.RGB(t.Bg),
		Cursor:     core.RGB(t.Cursor),
		Selection:  core.RGB(t.Selection),
	}
	for i, c := range t.ANSI {
		th.Palette[i] = core.RGB(c)
	}
	return th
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
	_ = store
	if ref := gridRefs[address]; ref != nil {
		ref.SelectAll()
	}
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
