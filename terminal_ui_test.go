package main

import (
	"strings"
	"testing"

	"sternelee/herdr-go/internal/hc"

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
	// A theme's ANSI colours resolve into NSGo terminal's palette.
	th := gridTheme(ink)
	if th.Palette[1] != core.RGB(ink.ANSI[1]) {
		t.Fatalf("ansi 1 = %06x, want %06x", uint32(th.Palette[1]), ink.ANSI[1])
	}
	if ink.ANSI[4] == paper.ANSI[4] {
		t.Fatal("Ink and Paper should differ in blue")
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
	app.Press("id:settings-button")
	app.Settle()
	if !app.Exists("id:settings-dialog") {
		// The sheet may render in place; look for its select either way.
		if !app.Exists("id:theme-select") {
			t.Fatal("the settings sheet did not open")
		}
	}
	if !strings.Contains(strings.Join(app.Texts(), " "), "Terminal theme") {
		t.Fatal("the sheet has no theme picker title")
	}
}

// A terminal started as "shell" still names the program it runs: the
// sidebar and the pane icon read the same terminalProgram.
func TestTerminalNamePrefersRunningProgram(t *testing.T) {
	claude := hc.Terminal{
		Name:       "shell",
		Foreground: &hc.Foreground{Argv: []string{"/usr/local/bin/claude"}},
	}
	if got := terminalDisplayName(claude); got != "Claude Code" {
		t.Fatalf("name = %q, want Claude Code", got)
	}
	p := terminalProgram(claude)
	if p.Name != "Claude Code" || p.Glyph == nil {
		t.Fatalf("program = %+v, want Claude Code with a glyph", p)
	}
	renamed := hc.Terminal{Name: "my build"}
	if got := terminalDisplayName(renamed); got != "my build" {
		t.Fatalf("renamed = %q, want my build", got)
	}
	programRenamed := hc.Terminal{Name: "my build", Foreground: &hc.Foreground{Argv: []string{"zsh"}}}
	if got := terminalDisplayName(programRenamed); got != "zsh" {
		t.Fatalf("renamed program = %q, want zsh", got)
	}
	// Our own "shell" name is not a user rename.
	shell := hc.Terminal{Name: "shell"}
	if got := terminalDisplayName(shell); got == "shell" || got != "Shell" {
		t.Fatalf("shell = %q, want Shell", got)
	}
	if p := terminalProgram(shell); p.Name != "Shell" {
		t.Fatalf("shell program = %+v, want Shell", p)
	}
}
