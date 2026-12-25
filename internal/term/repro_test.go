package term

import (
	"strings"
	"testing"
)

// Simulate a slash-command autocomplete redraw: prompt line rewritten many
// times with cursor positioning and EL, then the suggestion box drawn below.
func TestSlashCommandRedraw(t *testing.T) {
	s := NewScreen(30, 6)
	p := NewParser(s)
	// First paint: prompt "> " then user types "/"
	p.Feed([]byte("\x1b[?25l> /\x1b[?25h"))
	// Redraw with suggestions: move to col 1, clear line, print prompt,
	// then newline and a box of suggestions
	p.Feed([]byte("\r\x1b[K> /\r\n"))
	p.Feed([]byte("  model   Set the model\r\n"))
	p.Feed([]byte("  clear   Clear context\x1b[K\r\n"))
	// Repaint suggestions (cursor back up 2 lines then rewrite)
	p.Feed([]byte("\x1b[2A\r\x1b[K  model   Set the model\r\n"))
	p.Feed([]byte("\x1b[K  clear   Clear context\x1b[K\x1b[2A"))
	got := screenText(s)
	t.Logf("screen:\n%s", got)
	lines := strings.Split(got, "\n")
	if lines[0] != "> /" {
		t.Fatalf("prompt line = %q", lines[0])
	}
	// Exactly three non-empty lines: the prompt and the two suggestions,
	// each on its own row (no redraw left a duplicate row behind).
	if len(lines) != 3 || lines[1] != "  model   Set the model" || lines[2] != "  clear   Clear context" {
		t.Fatalf("redraw left rows: %q", got)
	}
}

// The same with DECAWM wrap at the right edge (long prompt wraps, then CR EL
// rewrite) — a common source of leftover glyphs.
func TestWrapAndRewrite(t *testing.T) {
	s := NewScreen(10, 4)
	p := NewParser(s)
	p.Feed([]byte("0123456789ABC"))
	// pendingWrap after col 10; printing C wraps to next line
	if got := screenText(s); !strings.Contains(got, "0123456789") || !strings.Contains(got, "ABC") {
		t.Fatalf("wrapped text = %q", got)
	}
	// CR + EL at the wrapped line clears only that line, not the previous.
	p.Feed([]byte("\r\x1b[KXYZ"))
	if got := screenText(s); strings.Contains(got, "ABC") {
		t.Fatalf("leftover ABC: %q", got)
	}
}

// SGR must not leave stale pendingWrap semantics: text at the last column
// followed by SGR then CR must not emit a stray newline.
func TestPendingWrapAcrossSGR(t *testing.T) {
	s := NewScreen(5, 3)
	p := NewParser(s)
	p.Feed([]byte("abcde\x1b[31m\x1b[1;1H\x1b[K"))
	// Redraw from home: the previous full line must be erasable cleanly.
	p.Feed([]byte("Z"))
	row := s.Row(0)
	if row[0].Rune != 'Z' {
		t.Fatalf("first cell = %q", row[0].Rune)
	}
}

// Autocomplete often uses CSI C (forward) and CSI D (back) with EL; ensure
// the cursor's saved column and pendingWrap interact correctly.
func TestCursorForwardBackWithEL(t *testing.T) {
	s := NewScreen(20, 2)
	p := NewParser(s)
	p.Feed([]byte("> /mod"))
	p.Feed([]byte("\x1b[10D\x1b[K> /model"))
	got := screenText(s)
	if strings.Contains(got, "mod\x00") {
		t.Fatal("nul in text")
	}
	lines := strings.Split(got, "\n")
	if lines[0] != "> /model" {
		t.Fatalf("line = %q", lines[0])
	}
}
