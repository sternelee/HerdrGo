package ptyrec

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Attribute bits a snapshot's cell carries. These are the attributes the
// oracle can see, so the ones every emulator under test is asked about:
// dim and blink are kept apart because one side or the other cannot show
// them, and a checkpoint that uses them is not compared strictly.
const (
	AttrBold = 1 << iota
	AttrItalic
	AttrUnderline
	AttrStrike
	AttrReverse
	AttrDim
	AttrBlink
)

// Cell is one column slot of a screen.
//
// A wide glyph takes two slots: its own, with Width 2, and the one after,
// with Cont set and no text. Everything else has Width 1 and Text as its
// glyph with its combining marks; a blank slot is a single space.
//
// Fg and Bg name colours the way a program asked for them, not the way a
// theme resolves them: empty is the default, "a0".."a15" is one of the 16
// ANSI colours, and "#rrggbb" is an indexed colour from 16 up or a
// truecolour value. The 256-colour palette's first 16 slots are asked for
// with the same numbers as the ANSI colours and resolve differently per
// emulator, so recordings do not use them.
type Cell struct {
	Text  string `json:"t,omitempty"`
	Width int    `json:"w,omitempty"` // 2 for a wide glyph; 1 when unset
	Cont  bool   `json:"c,omitempty"` // the slot after a wide glyph
	Fg    string `json:"fg,omitempty"`
	Bg    string `json:"bg,omitempty"`
	Attrs int    `json:"a,omitempty"`
}

// MarshalJSON writes a cell the way a recording keeps it: an empty slot is
// {}, a wide glyph's continuation is {"c":true}, and a glyph's width is left
// out when it is one.
func (c Cell) MarshalJSON() ([]byte, error) {
	c = c.canonical()
	if c.IsBlank() {
		return []byte("{}"), nil
	}
	type plain Cell
	if c.Width == 1 {
		c.Width = 0
	}
	return json.Marshal(plain(c))
}

// Blank is an empty slot.
func Blank() Cell { return Cell{Text: " ", Width: 1} }

// Wide is a wide glyph in its first slot.
func Wide(text string) Cell { return Cell{Text: text, Width: 2} }

// Cont is the slot a wide glyph leaves after it.
func Cont() Cell { return Cell{Cont: true} }

// IsBlank reports whether the slot holds a space with no colour or style.
func (c Cell) IsBlank() bool {
	return !c.Cont && (c.Text == " " || c.Text == "") && c.Fg == "" && c.Bg == "" && c.Attrs == 0
}

// canonical gives a decoded cell its defaults, so that {} and {"t":" "}
// and {"w":1} compare equal.
func (c Cell) canonical() Cell {
	if c.Cont {
		return Cell{Cont: true}
	}
	if c.Text == "" {
		c.Text = " "
	}
	if c.Width != 2 {
		c.Width = 1
	}
	return c
}

// Cursor is where the screen's cursor is. X is the column it is on, and
// whether a line written to its last column left the cursor waiting to
// wrap is kept in WrapPending rather than in X: emulators disagree on
// whether the cursor then sits on the last column or one past it.
type Cursor struct {
	X           int  `json:"x"`
	Y           int  `json:"y"`
	WrapPending bool `json:"wp,omitempty"`
}

// Snapshot is a screen at a checkpoint: its grid, and where its cursor is.
//
// Text, when recorded, is the screen as lines of text an independent
// emulator showed for the same bytes (tmux, usually): it arbitrates
// between the oracle that gave Cells and the emulator under test, which is
// what a cell-level difference needs to be judged. Note says why a
// checkpoint is not compared strictly.
type Snapshot struct {
	Cols   int      `json:"cols"`
	Rows   int      `json:"rows"`
	Cells  [][]Cell `json:"cells"`
	Cursor Cursor   `json:"cur"`
	Text   []string `json:"text,omitempty"`
	Note   string   `json:"note,omitempty"`
}

// BlankSnapshot is an empty screen of the given size with its cursor home.
func BlankSnapshot(cols, rows int) Snapshot {
	s := Snapshot{Cols: cols, Rows: rows}
	for y := 0; y < rows; y++ {
		row := make([]Cell, cols)
		for x := range row {
			row[x] = Blank()
		}
		s.Cells = append(s.Cells, row)
	}
	return s
}

// At returns the cell at x, y, or a blank cell outside the grid.
func (s Snapshot) At(x, y int) Cell {
	if y < 0 || y >= len(s.Cells) || x < 0 || x >= len(s.Cells[y]) {
		return Blank()
	}
	return s.Cells[y][x].canonical()
}

// RowText is row y as a line of text: continuation slots are skipped, so a
// wide glyph counts as one character, and trailing blanks are cut.
func (s Snapshot) RowText(y int) string {
	if y < 0 || y >= len(s.Cells) {
		return ""
	}
	var b strings.Builder
	for _, c := range s.Cells[y] {
		c = c.canonical()
		if c.Cont {
			continue
		}
		b.WriteString(c.Text)
	}
	return strings.TrimRight(b.String(), " ")
}

// Lines is the screen as the lines of text a terminal shows, without the
// empty lines at its end.
func (s Snapshot) Lines() []string {
	out := make([]string, len(s.Cells))
	for y := range s.Cells {
		out[y] = s.RowText(y)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// String renders the screen with a ruler, for failure messages.
func (s Snapshot) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "    %d×%d cursor %d,%d wrap=%v\n", s.Cols, s.Rows, s.Cursor.X, s.Cursor.Y, s.Cursor.WrapPending)
	for y, row := range s.Cells {
		var line strings.Builder
		for _, c := range row {
			c = c.canonical()
			if c.Cont {
				continue
			}
			line.WriteString(c.Text)
		}
		fmt.Fprintf(&b, "%2d |%-*s|\n", y, s.Cols, strings.TrimRight(line.String(), " "))
	}
	return b.String()
}
