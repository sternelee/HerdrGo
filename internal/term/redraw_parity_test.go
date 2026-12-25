package term

// The bytes a real herdr-core attach sent while a keyboard-driven redraw
// program (slash-command style) repainted its suggestion list: the same
// bytes must leave the emulator showing exactly the core's screen.
// Captured with internal/hc's TestLiveRedrawParity.

import (
	"os"
	"strings"
	"testing"
)

func TestRedrawParityWithCore(t *testing.T) {
	data, err := os.ReadFile("testdata/redraw.bin")
	if err != nil {
		t.Skip("no captured core bytes")
	}
	s := NewScreen(60, 12)
	NewParser(s).Feed(data)
	got := screenText(s)
	// The attach's first paint is the core's current screen; the core's
	// terminal.read afterwards showed this tail, so compare the tail.
	lines := strings.Split(got, "\n")
	tail := lines[len(lines)-3:]
	want := []string{"> mox", "  model   Set model", "  mode    Set mode"}
	for i := range want {
		if tail[i] != want[i] {
			t.Fatalf("line %d = %q, want %q (full %q)", i, tail[i], want[i], got)
		}
	}
}
