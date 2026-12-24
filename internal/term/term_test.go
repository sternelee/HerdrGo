package term

import (
	"strings"
	"testing"
)

// screenText is the visible grid with each line's trailing spaces cut.
func screenText(s *Screen) string {
	var b strings.Builder
	for y := 0; y < s.Rows; y++ {
		line := s.Row(y)
		var lt strings.Builder
		for _, c := range line {
			if c.Width == 0 {
				continue
			}
			lt.WriteRune(c.Rune)
		}
		b.WriteString(strings.TrimRight(lt.String(), " "))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func TestPrintAndCursor(t *testing.T) {
	s := NewScreen(20, 5)
	p := NewParser(s)
	p.Feed([]byte("hello\r\nworld"))
	if got := screenText(s); got != "hello\nworld" {
		t.Fatalf("got %q", got)
	}
	if s.CursorX != 5 || s.CursorY != 1 {
		t.Fatalf("cursor %d,%d", s.CursorX, s.CursorY)
	}
	// Cursor positioning and erase line.
	p.Feed([]byte("\x1b[1;3H\x1b[K"))
	if got := screenText(s); got != "he\nworld" {
		t.Fatalf("got %q", got)
	}
}

func TestSGRColors(t *testing.T) {
	s := NewScreen(20, 3)
	p := NewParser(s)
	p.Feed([]byte("\x1b[31mred\x1b[1;38;2;1;2;3mbold\x1b[0m plain"))
	row := s.Row(0)
	if row[0].Fg.Kind != ColorANSI || row[0].Fg.Val != 1 {
		t.Fatalf("red cell %+v", row[0])
	}
	if row[3].Attr&Bold == 0 || row[3].Fg.Kind != ColorRGB || row[3].Fg.Val != 0x010203 {
		t.Fatalf("bold truecolor cell %+v", row[3])
	}
	if row[8].Fg.IsSet() {
		t.Fatalf("plain cell should reset: %+v", row[8])
	}
}

func TestAltScreenAndScrollback(t *testing.T) {
	s := NewScreen(10, 3)
	p := NewParser(s)
	p.Feed([]byte("one\r\ntwo\r\nthree\r\nfour"))
	// four scrolled the first line off into scrollback.
	if len(s.Scrollback) != 1 || string(rune(0)) == "" {
		t.Fatalf("scrollback %d", len(s.Scrollback))
	}
	p.Feed([]byte("\x1b[?1049hfull screen stuff"))
	if !s.Alt {
		t.Fatal("alternate screen not entered")
	}
	p.Feed([]byte("\x1b[?1049l"))
	if s.Alt || !strings.Contains(screenText(s), "four") {
		t.Fatalf("main screen lost: %q", screenText(s))
	}
}

func TestReply(t *testing.T) {
	s := NewScreen(10, 3)
	p := NewParser(s)
	p.Feed([]byte("\x1b[2;4H\x1b[6n"))
	if got := string(s.TakeReplies()); got != "\x1b[2;4R" {
		t.Fatalf("reply %q", got)
	}
}

func TestUTF8Split(t *testing.T) {
	s := NewScreen(10, 2)
	p := NewParser(s)
	data := []byte("héllo 中")
	for _, b := range data {
		p.Feed([]byte{b})
	}
	if got := screenText(s); got != "héllo 中" {
		t.Fatalf("got %q", got)
	}
}

func TestKeyBytes(t *testing.T) {
	if got := string(KeyBytes("a", Mods{Ctrl: true}, false)); got != "\x01" {
		t.Fatalf("ctrl+a %q", got)
	}
	if got := string(KeyBytes("up", Mods{}, false)); got != "\x1b[A" {
		t.Fatalf("up %q", got)
	}
	if got := string(KeyBytes("up", Mods{}, true)); got != "\x1bOA" {
		t.Fatalf("app up %q", got)
	}
	if got := string(KeyBytes("enter", Mods{}, false)); got != "\r" {
		t.Fatalf("enter %q", got)
	}
	if got := string(KeyBytes("c", Mods{Ctrl: true, Alt: false}, false)); got != "\x03" {
		t.Fatalf("ctrl+c %q", got)
	}
}

func TestColonSGR(t *testing.T) {
	s := NewScreen(20, 2)
	p := NewParser(s)
	// 38:2::r:g:b truecolour, 48:5:n indexed background, 4:3 curly underline,
	// 4:0 turns underline off.
	p.Feed([]byte("\x1b[38:2::10:20:30;48:5:196;4:3mA\x1b[4:0mB"))
	row := s.Row(0)
	if row[0].Fg.Kind != ColorRGB || row[0].Fg.Val != 0x0a141e {
		t.Fatalf("fg %+v", row[0].Fg)
	}
	if row[0].Bg.Kind != ColorIndexed || row[0].Bg.Val != 196 {
		t.Fatalf("bg %+v", row[0].Bg)
	}
	var pal [16]uint32
	if row[0].Fg.Resolve(&pal) != 0x0a141e {
		t.Fatal("truecolour resolve")
	}
	if row[0].Bg.Resolve(&pal) != 0xff0000 {
		t.Fatalf("indexed 196 resolves to %06x", row[0].Bg.Resolve(&pal))
	}
	if row[0].Attr&Underline == 0 {
		t.Fatal("no underline on A")
	}
	if row[1].Attr&Underline != 0 {
		t.Fatal("underline not turned off on B")
	}
}

func TestDECGraphics(t *testing.T) {
	s := NewScreen(20, 3)
	p := NewParser(s)
	p.Feed([]byte("\x1b(0lqqk\nx  x\n\x1b(Bq"))
	got := screenText(s)
	// lqqk is ┌──┐, x is │, q after ESC ( B is a plain q
	if !strings.Contains(got, "┌──┐") || !strings.Contains(got, "│  │") || !strings.Contains(got, "q") {
		t.Fatalf("got %q", got)
	}
}

func TestCombiningMarks(t *testing.T) {
	s := NewScreen(10, 1)
	p := NewParser(s)
	p.Feed([]byte("e\u0301x"))
	row := s.Row(0)
	if row[0].Text() != "e\u0301" {
		t.Fatalf("cell %q", row[0].Text())
	}
	if len(row[0].Combining) != 1 || row[1].Text() != "x" {
		t.Fatalf("combining %+v next %q", row[0].Combining, row[1].Text())
	}
}

func TestWideGlyphOverwrite(t *testing.T) {
	s := NewScreen(10, 1)
	p := NewParser(s)
	p.Feed([]byte("中文"))
	row := s.Row(0)
	if row[0].Width != 2 || row[1].Width != 0 || row[2].Rune != '文' {
		t.Fatalf("wide layout %+v %+v %+v", row[0], row[1], row[2])
	}
	// Overwrite the second half of 中: the first half is cleared too.
	p.Feed([]byte("\x1b[1;2Hx"))
	row = s.Row(0)
	if row[0].Rune != ' ' || row[0].Width != 1 || row[1].Rune != 'x' {
		t.Fatalf("after overwrite %+v %+v", row[0], row[1])
	}
}

func TestInsertModeAndREP(t *testing.T) {
	s := NewScreen(10, 1)
	p := NewParser(s)
	p.Feed([]byte("abcd\x1b[1;2H\x1b[4hX\x1b[4l"))
	if got := screenText(s); got != "aXbcd" {
		t.Fatalf("insert mode %q", got)
	}
	s = NewScreen(10, 1)
	p = NewParser(s)
	p.Feed([]byte("-\x1b[3b"))
	if got := screenText(s); got != "----" {
		t.Fatalf("REP %q", got)
	}
}

func TestTabStops(t *testing.T) {
	s := NewScreen(30, 1)
	p := NewParser(s)
	p.Feed([]byte("a\tb"))
	row := s.Row(0)
	if row[1].Rune != ' ' || row[8].Rune != 'b' {
		t.Fatalf("tab stop at %d: %q", row[8].Rune, screenText(s))
	}
	// Clear the stop at 16 only, then two tabs jump 8 then past 16 to 24.
	p.Feed([]byte("\x1b[1;17H\x1b[0g\x1b[1;1H\t\t"))
	if s.CursorX != 24 {
		t.Fatalf("cursor at %d, want 24", s.CursorX)
	}
}

func TestCursorStyleAndTitle(t *testing.T) {
	s := NewScreen(10, 2)
	p := NewParser(s)
	p.Feed([]byte("\x1b[4 q\x1b]0;herdr — shell\x07"))
	if s.CursorStyle != CursorUnderline {
		t.Fatalf("cursor style %d", s.CursorStyle)
	}
	if s.Title != "herdr — shell" {
		t.Fatalf("title %q", s.Title)
	}
}

func TestSecondaryDAAndSoftReset(t *testing.T) {
	s := NewScreen(10, 2)
	p := NewParser(s)
	p.Feed([]byte("\x1b[>c"))
	if got := string(s.TakeReplies()); got != "\x1b[>0;1;0c" {
		t.Fatalf("DA2 %q", got)
	}
	p.Feed([]byte("\x1b[?6h\x1b[31;1m\x1b[!p"))
	if s.originMode || s.attr.flags != 0 || s.attr.fg.IsSet() {
		t.Fatalf("soft reset left %+v origin=%v", s.attr, s.originMode)
	}
}

func TestOriginModeClamps(t *testing.T) {
	s := NewScreen(10, 5)
	p := NewParser(s)
	p.Feed([]byte("\x1b[2;4r\x1b[?6h\x1b[1;1HA"))
	// A lands at the top of the scrolling region (row 1), not row 0.
	if s.Row(0)[0].Rune == 'A' || s.Row(1)[0].Rune != 'A' {
		t.Fatalf("origin mode put A at %d,%d", s.CursorX, s.CursorY)
	}
	// Moving up past the top clamps to the region.
	p.Feed([]byte("\x1b[9A"))
	if s.CursorY != 1 {
		t.Fatalf("cursor escaped the region to row %d", s.CursorY)
	}
}

func TestOSC7And7577(t *testing.T) {
	s := NewScreen(20, 2)
	p := NewParser(s)
	p.Feed([]byte("\x1b]7;file://myhost/Users/me/my%20dir\x07"))
	if s.Cwd != "/Users/me/my dir" {
		t.Fatalf("cwd %q", s.Cwd)
	}
	p.Feed([]byte("\x1b]7;file:///\x1b\\"))
	if s.Cwd != "/" {
		t.Fatalf("root cwd %q", s.Cwd)
	}
	p.Feed([]byte("\x1b]7577;pi --resume abc123\x07"))
	if s.Resume != "pi --resume abc123" {
		t.Fatalf("resume %q", s.Resume)
	}
}

func TestUnderlineStyleAndColor(t *testing.T) {
	s := NewScreen(10, 2)
	p := NewParser(s)
	p.Feed([]byte("\x1b[4:3;58:5:196mA\x1b[4:0mB\x1b[21mC\x1b[24mD"))
	row := s.Row(0)
	if row[0].Attr&Underline == 0 || row[0].UnderlineStyle != UnderlineCurly {
		t.Fatalf("curly underline %+v", row[0])
	}
	if row[0].UnderlineColor.Kind != ColorIndexed || row[0].UnderlineColor.Val != 196 {
		t.Fatalf("underline colour %+v", row[0].UnderlineColor)
	}
	if row[1].Attr&Underline != 0 {
		t.Fatalf("4:0 left underline %+v", row[1])
	}
	if row[2].UnderlineStyle != UnderlineDouble {
		t.Fatalf("21 should be double underline: %+v", row[2])
	}
	if row[3].Attr&Underline != 0 || row[3].UnderlineColor.IsSet() {
		t.Fatalf("24 should clear underline and its colour: %+v", row[3])
	}
	// Semicolon form 58;2;r;g;b.
	s2 := NewScreen(5, 1)
	p2 := NewParser(s2)
	p2.Feed([]byte("\x1b[4;58;2;1;2;3mZ"))
	c := s2.Row(0)[0]
	if c.UnderlineColor.Kind != ColorRGB || c.UnderlineColor.Val != 0x010203 {
		t.Fatalf("semicolon underline rgb %+v", c.UnderlineColor)
	}
}

func TestOSC8Links(t *testing.T) {
	s := NewScreen(20, 1)
	p := NewParser(s)
	p.Feed([]byte("\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\ done"))
	row := s.Row(0)
	if len(s.Links) != 1 || s.Links[0] != "https://example.com" {
		t.Fatalf("links %v", s.Links)
	}
	if row[0].Link != 1 || row[3].Link != 1 {
		t.Fatalf("cells not linked: %+v %+v", row[0], row[3])
	}
	if row[5].Link != 0 {
		t.Fatalf("after reset still linked: %+v", row[5])
	}
}

func TestMouseModesAndReports(t *testing.T) {
	s := NewScreen(20, 5)
	p := NewParser(s)
	if s.MouseOn() {
		t.Fatal("mouse on by default")
	}
	p.Feed([]byte("\x1b[?1000h\x1b[?1006h\x1b[?1004h"))
	if !s.MouseOn() || !s.MouseSGR || !s.FocusReporting {
		t.Fatalf("modes: on=%v sgr=%v focus=%v", s.MouseOn(), s.MouseSGR, s.FocusReporting)
	}
	// SGR press, release (m), wheel, modifiers.
	if got := string(s.MouseReport(MousePress, MouseLeft, 0, 0, 0)); got != "\x1b[<0;1;1M" {
		t.Fatalf("press %q", got)
	}
	if got := string(s.MouseReport(MouseRelease, MouseLeft, 2, 3, 0)); got != "\x1b[<0;3;4m" {
		t.Fatalf("release %q", got)
	}
	if got := string(s.MouseReport(MousePress, MouseWheelDown, 4, 1, 4)); got != "\x1b[<69;5;2M" {
		t.Fatalf("wheel+shift %q", got)
	}
	// Drag mode reports motion with the button held (bit 32).
	p.Feed([]byte("\x1b[?1002h"))
	s.MouseMode = 1002
	if got := string(s.MouseReport(MouseMove, MouseLeft, 1, 1, 0)); got != "\x1b[<32;2;2M" {
		t.Fatalf("drag move %q", got)
	}
	// Legacy X10: ESC [ M + three bytes.
	s2 := NewScreen(10, 4)
	NewParser(s2).Feed([]byte("\x1b[?1000h"))
	if got := s2.MouseReport(MousePress, MouseLeft, 0, 0, 0); string(got) != "\x1b[M\x20\x21\x21" {
		t.Fatalf("x10 press %q", got)
	}
	if got := s2.MouseReport(MouseRelease, MouseLeft, 0, 0, 0); string(got) != "\x1b[M\x23\x21\x21" {
		t.Fatalf("x10 release %q", got)
	}
	// Modes off again.
	p.Feed([]byte("\x1b[?1000l\x1b[?1002l"))
	if s.MouseOn() {
		t.Fatal("mouse still on")
	}
}
