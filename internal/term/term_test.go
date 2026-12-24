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
	if !row[0].Fg.Set || row[0].Fg.RGB != 0xcd3131 {
		t.Fatalf("red cell %+v", row[0])
	}
	if row[3].Attr&Bold == 0 || row[3].Fg.RGB != 0x010203 {
		t.Fatalf("bold truecolor cell %+v", row[3])
	}
	if row[8].Fg.Set {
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
