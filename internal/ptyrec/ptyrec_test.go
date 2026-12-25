package ptyrec

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestCellEncodingRoundTrips(t *testing.T) {
	cases := []struct {
		name string
		cell Cell
		json string
	}{
		{"blank", Blank(), `{}`},
		{"space with a colour", Cell{Text: " ", Fg: "a1"}, `{"t":" ","fg":"a1"}`},
		{"glyph", Cell{Text: "A", Width: 1}, `{"t":"A"}`},
		{"wide", Wide("中"), `{"t":"中","w":2}`},
		{"continuation", Cont(), `{"c":true}`},
		{"styled", Cell{Text: "x", Width: 1, Fg: "#ff0000", Bg: "a4", Attrs: AttrBold | AttrItalic},
			`{"t":"x","fg":"#ff0000","bg":"a4","a":3}`},
	}
	for _, c := range cases {
		data, err := json.Marshal(c.cell)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if string(data) != c.json {
			t.Errorf("%s marshals as %s, want %s", c.name, data, c.json)
		}
		var back Cell
		if err := json.Unmarshal([]byte(c.json), &back); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if back.canonical() != c.cell.canonical() {
			t.Errorf("%s came back as %+v, want %+v", c.name, back, c.cell)
		}
	}
}

func TestDecodeGivesACellItsDefaults(t *testing.T) {
	// The three ways a recording writes an empty slot are one cell.
	for _, in := range []string{`{}`, `{"t":" "}`, `{"w":1}`} {
		var c Cell
		if err := json.Unmarshal([]byte(in), &c); err != nil {
			t.Fatal(err)
		}
		if c.canonical() != Blank() {
			t.Errorf("%s decodes to %+v, want a blank cell", in, c)
		}
	}
}

func TestCompareFindsTheCellsThatDiffer(t *testing.T) {
	want := BlankSnapshot(4, 2)
	want.Cells[0][0] = Cell{Text: "A"}
	want.Cells[0][1] = Wide("中")
	want.Cells[0][2] = Cont()
	want.Cursor = Cursor{X: 3, Y: 0, WrapPending: true}

	same := want
	if diff := Compare(want, same); !diff.Empty() {
		t.Errorf("a screen does not differ from itself: %s", &diff)
	}

	got := BlankSnapshot(4, 2)
	got.Cells[0] = []Cell{{Text: "A"}, {Text: "中", Width: 2}, {}, Blank()}
	got.Cursor = Cursor{X: 3, Y: 0}
	diff := Compare(want, got)
	if len(diff.Cells) != 1 || diff.Cells[0].X != 2 {
		t.Fatalf("the differing cell is %+v, want the continuation at 2", diff.Cells)
	}
	if diff.Cursor == nil {
		t.Error("the cursor's wrap state differs and Compare said nothing")
	}
	if !strings.Contains(diff.String(), `" "`) || !strings.Contains(diff.String(), "wrap=") {
		t.Errorf("the report does not show what differed:\n%s", &diff)
	}
}

func TestCheckReportsWhatNoScreenCanBe(t *testing.T) {
	ok := BlankSnapshot(6, 2)
	ok.Cells[0][0] = Wide("中")
	ok.Cells[0][1] = Cont()
	if problems := Check(ok); len(problems) != 0 {
		t.Errorf("a well-formed screen has problems: %v", problems)
	}

	cut := BlankSnapshot(5, 2)
	cut.Cells[0][4] = Wide("界") // nothing after it: cut by the edge
	cut.Cells[1][0] = Cont()    // nothing wide before it
	cut.Cursor = Cursor{X: 9, Y: 0}
	problems := Check(cut)
	joined := make([]string, len(problems))
	for i, p := range problems {
		joined[i] = p.Problem
	}
	want := []string{
		`wide glyph "界" cut by the right edge`,
		"continuation slot at the start of a row",
		"cursor off the 5×2 screen",
	}
	if strings.Join(joined, "|") != strings.Join(want, "|") {
		t.Errorf("problems %q, want %q", joined, want)
	}
}

// A recording's cells and the lines of text a real terminal showed for the
// same bytes have to agree: the text is what arbitrates a difference between
// the oracle and an emulator, so a recording whose own two disagree is worth
// nothing. This is what a mistake in recording looks like.
func TestRecordingsAgreeWithThemselves(t *testing.T) {
	dir := filepath.Join("testdata")
	names, err := Names(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no recordings in testdata")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			r, err := Load(filepath.Join(dir, name+".ptyrec.json"))
			if err != nil {
				t.Fatal(err)
			}
			checkpoints := 0
			for _, ev := range r.Checkpoints() {
				checkpoints++
				if ev.Snap == nil {
					t.Errorf("%s: no screen recorded", ev.Name)
					continue
				}
				if len(ev.Snap.Cells) != ev.Snap.Rows {
					t.Errorf("%s: %d rows of cells for %d rows", ev.Name, len(ev.Snap.Cells), ev.Snap.Rows)
				}
				// A checkpoint that is not strict records a screen as a
				// resize left it, which can be one no emulator should show:
				// the emulator under test is held to Check there, not to the
				// cells.
				if ev.IsStrict() {
					if problems := Check(*ev.Snap); len(problems) != 0 {
						t.Errorf("%s: the oracle's own screen is not well formed: %v", ev.Name, problems)
					}
				}
				if len(ev.Snap.Text) == 0 {
					continue
				}
				if diffs := CompareText(*ev.Snap, *ev.Snap); len(diffs) > 0 {
					t.Errorf("%s: %v", ev.Name, diffs)
				}
			}
			if checkpoints == 0 {
				t.Error("no checkpoints")
			}
		})
	}
}

func TestReplayDrivesATarget(t *testing.T) {
	rec := &Recording{Format: Format, Name: "probe", Cols: 3, Rows: 1, Events: []Event{
		{Kind: KindResize, Cols: 3, Rows: 1},
		{Kind: KindOut, Data: []byte("abc")},
		{Kind: KindIn, Data: []byte("x")},
		{Kind: KindSnap, Name: "one", Snap: &Snapshot{Cols: 3, Rows: 1,
			Cells: [][]Cell{{{Text: "a"}, {Text: "b"}, {Text: "c"}}}}},
	}}
	var fed []byte
	var sizes [][2]int
	visited := 0
	target := targetFuncs{
		feed:   func(p []byte) { fed = append(fed, p...) },
		resize: func(cols, rows int) { sizes = append(sizes, [2]int{cols, rows}) },
		snapshot: func() Snapshot {
			return Snapshot{Cols: 3, Rows: 1, Cells: [][]Cell{{{Text: "a"}, {Text: "b"}, {Text: "c"}}}}
		},
	}
	visited = rec.Replay(target, func(ev Event, got Snapshot) {
		visited++
		if ev.Name != "one" {
			t.Errorf("visited %q", ev.Name)
		}
		if diff := Compare(*ev.Snap, got); !diff.Empty() {
			t.Errorf("the target's screen differs: %s", &diff)
		}
	})
	if visited != 1 {
		t.Errorf("visited %d checkpoints, want 1", visited)
	}
	if string(fed) != "abc" {
		t.Errorf("fed %q: the keys sent to the program are not its output", fed)
	}
	if len(sizes) != 1 || sizes[0] != [2]int{3, 1} {
		t.Errorf("resized to %v, want one resize to 3×1", sizes)
	}
}

// targetFuncs is a Target made of three functions.
type targetFuncs struct {
	feed     func(p []byte)
	resize   func(cols, rows int)
	snapshot func() Snapshot
}

func (t targetFuncs) Feed(p []byte)         { t.feed(p) }
func (t targetFuncs) Resize(cols, rows int) { t.resize(cols, rows) }
func (t targetFuncs) Snapshot() Snapshot    { return t.snapshot() }
