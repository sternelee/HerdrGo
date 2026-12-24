package main

// The terminal grid view: the attached screen drawn as monospace rows with
// per-cell colours, and the keyboard wired to the program.

import (
	"strings"

	"sternelee/herdr-go/internal/herd"
	"sternelee/herdr-go/internal/term"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	termBg     uint32 = 0x0d1117
	termFg     uint32 = 0xd6dde8
	termCursor uint32 = 0x58a6ff
)

// gridView draws the open terminal. The whole view is rebuilt by the
// caller's Dynamic whenever GridRev bumps, so it reads the screen as it is.
func gridView(cx *core.Scope, store *herd.Store) core.Node {
	store.GridRev.Get()
	font := monoFont(cx)
	ref := &core.Ref{}
	screen := store.GridScreen()

	rows := []core.Node{
		core.Text{
			Content: "Attaching…",
			Style:   core.Style{FontFamily: font, FontSize: 12, Color: core.RGB(termFg)},
		},
	}
	if screen != nil {
		rows = rows[:0]
		for y := 0; y < screen.Rows; y++ {
			row := screen.Row(y)
			if row == nil {
				continue
			}
			rows = append(rows, core.Text{
				Spans:         rowSpans(row, screen, y),
				NoFontScaling: true,
				Style: core.Style{
					FontFamily: font, FontSize: 12,
					LineHeight: 17, LineHeightMultiple: 1,
					Color: core.RGB(termFg), Background: core.RGB(termBg),
				},
				TestID: "term-row",
			})
		}
	}

	return core.View{
		Style:     core.Style{FlexGrow: 1, Background: core.RGB(termBg)},
		TestID:    "grid",
		Ref:       ref,
		Focusable: func() bool { return true },
		OnLayout: func(b core.Bounds) {
			if !ref.HoldsFocus() {
				ref.Focus()
			}
			store.GridSize(float32(b.Size.Width), float32(b.Size.Height))
		},
		OnKeyDown: func(e core.KeyEvent) bool {
			if e.Modifiers.Platform {
				return false // leave the window's own shortcuts alone
			}
			store.GridInput(e.Key, term.Mods{Shift: e.Modifiers.Shift, Ctrl: e.Modifiers.Control, Alt: e.Modifiers.Alt})
			return true
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, Padding: core.All(6), Background: core.RGB(termBg)},
				Children: []core.Node{
					core.View{Style: core.Style{Gap: 0, Background: core.RGB(termBg)}, Children: rows},
				},
			},
		},
	}
}

// runStyle is the style key a run is grouped by.
type runStyle struct {
	fg, bg uint32
	bold   bool
	italic bool
}

// rowSpans groups a row's cells into styled runs. The cursor cell is
// drawn as a coloured block.
func rowSpans(row []term.Cell, screen *term.Screen, y int) []core.Span {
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
		spans = append(spans, core.Span{Content: cur.String(), Style: st})
		cur.Reset()
	}
	for x, cell := range row {
		if cell.Width == 0 {
			continue
		}
		fg, bg := termFg, termBg
		if cell.Fg.Set {
			fg = cell.Fg.RGB
		}
		if cell.Bg.Set {
			bg = cell.Bg.RGB
		}
		if cell.Attr&term.Reverse != 0 {
			fg, bg = bg, fg
		}
		if screen.CursorVisible && y == screen.CursorY && x == screen.CursorX {
			// A block cursor: the cell's foreground becomes its background.
			bg, fg = fg, termBg
		}
		key := runStyle{fg: fg, bg: bg, bold: cell.Attr&term.Bold != 0, italic: cell.Attr&term.Italic != 0}
		ch := string(cell.Rune)
		if cell.Rune == 0 {
			ch = " "
		}
		if cur.Len() > 0 && key != curKey {
			flush()
		}
		curKey = key
		cur.WriteString(ch)
	}
	flush()
	if len(spans) == 0 {
		return []core.Span{{Content: " ", Style: core.Style{Color: core.RGB(termFg), Background: core.RGB(termBg)}}}
	}
	return spans
}

// monoFont is the platform's monospace family: what a terminal needs.
func monoFont(cx *core.Scope) string {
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
