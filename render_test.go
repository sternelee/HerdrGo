package main

import (
	"strings"
	"testing"

	"sternelee/herdr-go/internal/term"

	"github.com/nsgo-dev/nsgo/core"
)

// spanOf finds the span whose content is exactly s.
func spanOf(spans []core.Span, s string) core.Span {
	for _, sp := range spans {
		if strings.Contains(sp.Content, s) {
			return sp
		}
	}
	return core.Span{}
}

func TestRowSpansAttributes(t *testing.T) {
	scr := term.NewScreen(40, 2)
	term.NewParser(scr).Feed([]byte(
		"\x1b[31;1mA" + "\x1b[0m" + // bold red 1 → bright red (ANSI 9)
			"\x1b[2mB" + "\x1b[0m" + // dim
			"\x1b[3mC" + "\x1b[0m" + // italic
			"\x1b[4:3;58:5:196mD" + "\x1b[0m" + // curly underline, red underline
			"\x1b[9mE" + "\x1b[0m" + // strike
			"\x1b]8;;https://example.com\x1b\\L\x1b]8;;\x1b\\"))
	th := termTheme("Ink", true)
	spans := rowSpans(scr.Row(0), scr, 0, &th, nil)

	a := spanOf(spans, "A")
	if a.Style.FontWeight != core.FontWeightBold || a.Style.Color != core.RGB(th.ANSI[9]) {
		t.Fatalf("bold bright A: weight=%v color=%06x want %06x", a.Style.FontWeight, uint32(a.Style.Color), th.ANSI[9])
	}
	b := spanOf(spans, "B")
	if b.Style.Opacity == (core.Opacity{}) {
		t.Fatalf("dim B has no opacity: %+v", b.Style)
	}
	c := spanOf(spans, "C")
	if c.Style.FontStyle != core.FontStyleItalic {
		t.Fatalf("italic C style %v", c.Style.FontStyle)
	}
	d := spanOf(spans, "D")
	if d.Style.TextDecoration&core.TextDecorationUnderline == 0 || d.Style.TextDecorationStyle != core.DecorationWavy {
		t.Fatalf("curly D: dec=%v style=%v", d.Style.TextDecoration, d.Style.TextDecorationStyle)
	}
	if d.Style.TextDecorationColor != core.RGB(0xff0000) {
		t.Fatalf("underline colour %06x", uint32(d.Style.TextDecorationColor))
	}
	e := spanOf(spans, "E")
	if e.Style.TextDecoration&core.TextDecorationLineThrough == 0 {
		t.Fatalf("strike E dec=%v", e.Style.TextDecoration)
	}
	l := spanOf(spans, "L")
	if l.OnPress == nil || l.Style.TextDecoration&core.TextDecorationUnderline == 0 {
		t.Fatalf("link L: onPress=%v dec=%v", l.OnPress != nil, l.Style.TextDecoration)
	}
}

func TestOSC8LinkOpens(t *testing.T) {
	scr := term.NewScreen(20, 1)
	term.NewParser(scr).Feed([]byte("\x1b]8;id=x;https://example.com/a\x1b\\go\x1b]8;;\x1b\\"))
	th := termTheme("Ink", true)
	spans := rowSpans(scr.Row(0), scr, 0, &th, nil)
	link := spanOf(spans, "go")
	if link.OnPress == nil {
		t.Fatal("no press handler on the link")
	}
	var opened string
	old := openURL
	openURL = func(u string) { opened = u }
	defer func() { openURL = old }()
	link.OnPress(core.PressEvent{})
	if opened != "https://example.com/a" {
		t.Fatalf("opened %q", opened)
	}
}

// The grid draws the cursor as an absolute overlay, whatever its shape.
func TestCursorOverlay(t *testing.T) {
	app := startDemo(t)
	app.Press("role:button Machines and agents")
	app.Press("id:agent-t2")
	app.Settle()
	if !app.Exists("id:grid") {
		t.Fatal("grid did not open")
	}
	if !app.Exists("id:term-cursor") {
		t.Fatal("no cursor overlay on the grid")
	}
}

// Scrollbar/grid still renders the demo screen's text after the overlay.
func TestGridRowsStillRender(t *testing.T) {
	app := startDemo(t)
	app.Press("role:button Machines and agents")
	app.Press("id:agent-t2")
	app.Settle()
	found := false
	for _, s := range app.Texts() {
		if strings.Contains(s, "README.md") {
			found = true
		}
	}
	if !found {
		t.Fatal("demo screen rows not rendered")
	}
}
