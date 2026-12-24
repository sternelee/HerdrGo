package main

import (
	"strings"
	"testing"

	"sternelee/herdr-go/internal/term"

	"github.com/nsgo-dev/nsgo/core"
)

func TestThemeResolve(t *testing.T) {
	ink := termTheme("Auto", true)
	if !ink.isDark() || ink.Name != "Ink" {
		t.Fatalf("auto dark = %q", ink.Name)
	}
	paper := termTheme("Auto", false)
	if paper.isDark() || paper.Name != "Paper" {
		t.Fatalf("auto light = %q", paper.Name)
	}
	if nord := termTheme("Nord", false); nord.Name != "Nord" || !nord.isDark() {
		t.Fatalf("named theme = %q", nord.Name)
	}
	// A theme's ANSI colours resolve through its own palette.
	var ansi1 = term.Color{Kind: term.ColorANSI, Val: 1}
	if got := ansi1.Resolve(&ink.ANSI); got != ink.ANSI[1] {
		t.Fatalf("ansi 1 = %06x, want %06x", got, ink.ANSI[1])
	}
	if ink.ANSI[4] == paper.ANSI[4] {
		t.Fatal("Ink and Paper should differ in blue")
	}
}

func TestCellAtAndOrder(t *testing.T) {
	c := cellAt(core.Point{X: 20, Y: 40}, 1)
	if c.X != 2 || c.Y != 2 || !c.Set {
		t.Fatalf("cellAt = %+v", c)
	}
	a, b := orderCells(cellPos{X: 5, Y: 2, Set: true}, cellPos{X: 1, Y: 1, Set: true})
	if a.Y != 1 || b.Y != 2 {
		t.Fatalf("order = %+v %+v", a, b)
	}
}

func TestWordSelectionAndText(t *testing.T) {
	screen := term.NewScreen(40, 4)
	p := term.NewParser(screen)
	p.Feed([]byte("hello world again\r\nsecond line"))
	hist := scrollbackTail(screen)
	// Click inside "world": the whole word is selected.
	w := wordSelection(screen, hist, cellPos{X: 8, Y: 0, Set: true})
	if w[0].X != 6 || w[1].X != 10 {
		t.Fatalf("word = %+v..%+v", w[0], w[1])
	}
	if got := selectionText(screen, w[0], w[1]); got != "world" {
		t.Fatalf("word text = %q", got)
	}
	// A multi-line selection keeps the lines, trailing spaces cut.
	got := selectionText(screen,
		cellPos{X: 6, Y: 0, Set: true},
		cellPos{X: 5, Y: 1, Set: true})
	if got != "world again\nsecond" {
		t.Fatalf("multi-line = %q", got)
	}
	// Clicking a space selects nothing.
	sp := wordSelection(screen, hist, cellPos{X: 5, Y: 0, Set: true})
	if sp[0] != sp[1] {
		t.Fatalf("space selected %+v..%+v", sp[0], sp[1])
	}
}

func TestProgramMapping(t *testing.T) {
	if p := programOf("/usr/local/bin/claude"); p.Name != "Claude Code" || p.Shell {
		t.Fatalf("claude = %+v", p)
	}
	if p := programOf("zsh"); !p.Shell || p.Name != "zsh" {
		t.Fatalf("zsh = %+v", p)
	}
	if p := programOf("some-weird-bin"); p.Name != "some-weird-bin" || p.Glyph == nil {
		t.Fatalf("unknown = %+v", p)
	}
}

func TestClipboardTextFormats(t *testing.T) {
	item := func(typ string, data []byte) core.ClipboardItem {
		return core.ClipboardItem{Representations: []core.ClipboardRepresentation{{Type: typ, Data: data}}}
	}
	if got := clipboardText([]core.ClipboardItem{item("public.utf8-plain-text", []byte("hello"))}); got != "hello" {
		t.Fatalf("mac format = %q", got)
	}
	if got := clipboardText([]core.ClipboardItem{item("text/plain", []byte("x"))}); got != "x" {
		t.Fatalf("linux format = %q", got)
	}
	// CF_UNICODETEXT: "hi" in UTF-16LE plus NUL.
	win := []byte{'h', 0, 'i', 0, 0, 0}
	if got := clipboardText([]core.ClipboardItem{item("CF_UNICODETEXT", win)}); got != "hi" {
		t.Fatalf("windows format = %q", got)
	}
}

func TestSettingsOpensThemePicker(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := startDemo(t)
	app.Press("role:button Theme")
	app.Settle()
	if !app.Exists("id:settings-sheet") {
		// The sheet may render in place; look for its select either way.
		if !app.Exists("id:theme-select") {
			t.Fatal("the settings sheet did not open")
		}
	}
	if !strings.Contains(strings.Join(app.Texts(), " "), "Terminal theme") {
		t.Fatal("the sheet has no theme picker title")
	}
}
