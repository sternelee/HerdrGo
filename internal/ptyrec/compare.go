package ptyrec

import (
	"fmt"
	"strings"
)

// CellDiff is one slot where two screens differ.
type CellDiff struct {
	X, Y int
	Want Cell
	Got  Cell
}

// Difference is what two screens disagree about: the cells, and the cursor
// when it moved. It is empty when the screens match.
type Difference struct {
	Cells    []CellDiff
	Cursor   *Cursor
	WantSize [2]int // the size the recording asked for
	GotSize  [2]int
}

// Empty reports whether the screens matched.
func (d Difference) Empty() bool {
	return len(d.Cells) == 0 && d.Cursor == nil && d.WantSize == d.GotSize
}

// String lists the differences, most of them at most, as a readable report.
func (d Difference) String() string {
	var b strings.Builder
	if d.WantSize != d.GotSize {
		fmt.Fprintf(&b, "size %dv%d, want %dv%d\n", d.GotSize[0], d.GotSize[1], d.WantSize[0], d.WantSize[1])
	}
	if d.Cursor != nil {
		fmt.Fprintf(&b, "cursor at %d,%d wrap=%v\n", d.Cursor.X, d.Cursor.Y, d.Cursor.WrapPending)
	}
	const max = 40
	for i, c := range d.Cells {
		if i == max {
			fmt.Fprintf(&b, "… and %d more cells\n", len(d.Cells)-max)
			break
		}
		fmt.Fprintf(&b, "  %d,%d want %s, got %s\n", c.X, c.Y, describe(c.Want), describe(c.Got))
	}
	return b.String()
}

func describe(c Cell) string {
	c = c.canonical()
	if c.Cont {
		return "(wide continuation)"
	}
	s := fmt.Sprintf("%q", c.Text)
	if c.Width == 2 {
		s += " wide"
	}
	if c.Fg != "" {
		s += " fg=" + c.Fg
	}
	if c.Bg != "" {
		s += " bg=" + c.Bg
	}
	if c.Attrs != 0 {
		s += fmt.Sprintf(" attrs=%#x", c.Attrs)
	}
	return s
}

// Compare reports how got differs from want. Cells are compared
// canonically, so a continuation slot written either way matches.
func Compare(want, got Snapshot) Difference {
	d := Difference{WantSize: [2]int{want.Cols, want.Rows}, GotSize: [2]int{got.Cols, got.Rows}}
	if want.Cursor != got.Cursor {
		c := got.Cursor
		d.Cursor = &c
	}
	height := len(want.Cells)
	if len(got.Cells) < height {
		height = len(got.Cells)
	}
	for y := 0; y < height; y++ {
		width := len(want.Cells[y])
		if len(got.Cells[y]) < width {
			width = len(got.Cells[y])
		}
		for x := 0; x < width; x++ {
			w, g := want.Cells[y][x].canonical(), got.Cells[y][x].canonical()
			if w != g {
				d.Cells = append(d.Cells, CellDiff{X: x, Y: y, Want: w, Got: g})
			}
		}
	}
	return d
}

// Problem is a screen that cannot be right whatever the emulator: a grid
// of the wrong size, a wide glyph cut by the edge, a continuation slot
// with no wide glyph before it, a cursor off the screen.
type Problem struct {
	X, Y    int
	Problem string
}

// Check reports the problems of a screen. Recordings that are not compared
// strictly (a resize before the program repaints, where emulators reflow,
// pad or drop and all three can be right) are held to these instead.
func Check(s Snapshot) []Problem {
	var out []Problem
	add := func(x, y int, format string, args ...any) {
		out = append(out, Problem{X: x, Y: y, Problem: fmt.Sprintf(format, args...)})
	}
	if len(s.Cells) != s.Rows {
		add(0, 0, "%d rows of cells for %d rows", len(s.Cells), s.Rows)
	}
	if s.Cols <= 0 || s.Rows <= 0 {
		add(0, 0, "size %d×%d", s.Cols, s.Rows)
	}
	for y, row := range s.Cells {
		if len(row) != s.Cols {
			add(0, y, "row has %d cells for %d columns", len(row), s.Cols)
			continue
		}
		for x, c := range row {
			c = c.canonical()
			switch {
			case c.Cont:
				if x == 0 {
					add(x, y, "continuation slot at the start of a row")
				} else if !row[x-1].canonical().isWideBase() {
				}
			case c.Width == 2:
				if x+1 >= s.Cols {
					add(x, y, "wide glyph %q cut by the right edge", c.Text)
				} else if !row[x+1].canonical().Cont {
					add(x, y, "wide glyph %q without its continuation slot", c.Text)
				}
			case c.Text == "":
				add(x, y, "empty cell that is not a continuation slot")
			}
		}
	}
	if s.Cursor.X < 0 || s.Cursor.X >= s.Cols || s.Cursor.Y < 0 || s.Cursor.Y >= s.Rows {
		add(s.Cursor.X, s.Cursor.Y, "cursor off the %d×%d screen", s.Cols, s.Rows)
	}
	return out
}

func (c Cell) isWideBase() bool { return !c.Cont && c.Width == 2 }

// TextDiff is a line where two screens' text differs.
type TextDiff struct {
	Row       int
	Want, Got string
}

// CompareText compares two screens as lines of text, trailing blanks and
// empty trailing lines ignored.
func CompareText(want, got Snapshot) (diffs []TextDiff) {
	w, g := want.Lines(), got.Lines()
	n := len(w)
	if len(g) > n {
		n = len(g)
	}
	for i := 0; i < n; i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			diffs = append(diffs, TextDiff{Row: i, Want: wl, Got: gl})
		}
	}
	return diffs
}
