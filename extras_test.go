package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sternelee/herdr-go/internal/herd"

	"github.com/nsgo-dev/nsgo/core"
)

func TestKeyOverrides(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	// A broken file leaves defaults; a valid one overrides known actions
	// and ignores unknown ones.
	_ = os.WriteFile(filepath.Join(dir, "keys.json"), []byte(`{"newtab":"mod+k","splitRight":"mod+shift+d","nonsense":"mod+z"}`), 0o600)
	old := keyOverrides
	defer func() { keyOverrides = old }()
	keyOverrides = loadKeyOverrides()
	if got := boundKey("newtab"); got != "mod+k" {
		t.Fatalf("newtab = %q", got)
	}
	if got := boundKey("splitRight"); got != "mod+shift+d" {
		t.Fatalf("splitRight = %q", got)
	}
	if _, ok := keyOverrides["nonsense"]; ok {
		t.Fatal("unknown action kept")
	}
	// An action not overridden falls back to its platform default.
	if got := boundKey("sidebar"); got == "" {
		t.Fatal("sidebar unbound")
	}
	// Labels follow the override.
	if got := boundLabel("newtab"); got != "mod+k" {
		t.Fatalf("label = %q", got)
	}
}

func TestKeyOverridesBrokenFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	_ = os.WriteFile(filepath.Join(dir, "keys.json"), []byte(`{not json`), 0o600)
	if got := loadKeyOverrides(); len(got) != 0 {
		t.Fatalf("broken keys.json gave %v", got)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	t.Setenv("HERDR_PERSIST", "on")
	t.Setenv("HERDR_DEMO", "")
	tf, cf := "", "Menlo"
	in := lookSettings{Theme: "Nord", TerminalScale: 1.2, ChatScale: 1.1,
		LineHeight: 1.3, CellWidth: 0.9, TerminalFont: &tf, ChatFont: &cf, SidebarMode: "agents"}
	saveSettings(in)
	got := loadSettings()
	if got.Theme != in.Theme || got.TerminalScale != in.TerminalScale || got.ChatScale != in.ChatScale ||
		got.LineHeight != in.LineHeight || got.CellWidth != in.CellWidth ||
		got.SidebarMode != in.SidebarMode ||
		got.TerminalFont == nil || *got.TerminalFont != tf ||
		got.ChatFont == nil || *got.ChatFont != cf {
		t.Fatalf("round trip %+v, want %+v", got, in)
	}
	// Persistence off touches nothing.
	t.Setenv("HERDR_PERSIST", "off")
	_ = os.Remove(filepath.Join(dir, "settings.json"))
	saveSettings(in)
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("persistence off wrote a file")
	}
}

// An older settings.json with the single scale migrates it to the terminal
// font size and keeps the other fields at their defaults.
func TestSettingsMigratesLegacyScale(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	t.Setenv("HERDR_PERSIST", "on")
	t.Setenv("HERDR_DEMO", "")
	raw := `{"theme":"Nord","scale":1.2,"line_height":1.3}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadSettings()
	if got.TerminalScale != 1.2 || got.Scale != 0 || got.Theme != "Nord" || got.LineHeight != 1.3 {
		t.Fatalf("migrated settings = %+v, want terminal_scale 1.2", got)
	}
	if got.TerminalFont != nil || got.ChatFont != nil {
		t.Fatalf("legacy file invented fonts: %+v", got)
	}
}

func TestLayoutRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	t.Setenv("HERDR_PERSIST", "on")
	t.Setenv("HERDR_DEMO", "")
	// A layout file as saved: two tabs, the first split with a nested pane.
	raw := `{
	  "active": 1,
	  "tabs": [
	    {"title":"work","focus":"t2","zoom":"","root":{"vertical":false,"ratio":0.4,
	      "a":{"pane":{"id":"p1","address":"t1","chat":true}},
	      "b":{"pane":{"id":"p2","address":"t2"}}}},
	    {"focus":"t3","root":{"pane":{"id":"p3","address":"t3"}}}
	  ]
	}`
	if err := os.WriteFile(filepath.Join(dir, "layout.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	tabs, active := loadTabs()
	if len(tabs) != 2 || active != 1 {
		t.Fatalf("tabs %d active %d", len(tabs), active)
	}
	if tabs[0].Title != "work" || tabs[0].Root.Ratio != 0.4 || tabs[0].Root.Vertical {
		t.Fatalf("tab0 %+v root %+v", tabs[0], tabs[0].Root)
	}
	// Focus and zoom were restored by address.
	if _, p := herd.FindPane(tabs[0], tabs[0].Focus); p == nil || p.Address != "t2" {
		t.Fatalf("focus restored to %+v", p)
	}
	if p := herd.PaneByAddress(tabs[0], "t1"); p == nil || !p.Chat {
		t.Fatalf("t1 pane %+v", p)
	}
	// Snapshotting and reloading keeps addresses, chat and ratio.
	l := &herd.Layout{Tabs: tabs, Active: active}
	saveLayout(l)
	b, _ := os.ReadFile(filepath.Join(dir, "layout.json"))
	if !strings.Contains(string(b), `"address": "t1"`) || !strings.Contains(string(b), `"chat": true`) {
		t.Fatalf("saved layout lost panes: %s", b)
	}
}

func TestLinkAddresses(t *testing.T) {
	var opened string
	old := peekTerminal
	peekTerminal = func(addr string) { opened = addr }
	defer func() { peekTerminal = old }()

	links := map[string]string{"t7": "t7", "vps/t2": "vps/t2"}
	spans := linkAddresses([]core.Span{
		{Content: "run on vps/t2 or t7."},
	}, links)
	if len(spans) != 5 {
		t.Fatalf("got %d spans: %+v", len(spans), spans)
	}
	if spans[0].Content != "run on " || spans[0].OnPress != nil {
		t.Fatalf("span0 %+v", spans[0])
	}
	if spans[1].Content != "vps/t2" || spans[1].OnPress == nil {
		t.Fatalf("span1 %+v", spans[1])
	}
	spans[1].OnPress(core.PressEvent{})
	if opened != "vps/t2" {
		t.Fatalf("opened %q", opened)
	}
	if spans[2].Content != " or " {
		t.Fatalf("span2 %+v", spans[2])
	}
	if spans[3].Content != "t7" || spans[3].OnPress == nil {
		t.Fatalf("span3 %+v", spans[3])
	}
	if spans[4].Content != "." || spans[4].OnPress != nil {
		t.Fatalf("trailing punctuation %+v", spans[4])
	}
	// Without links the spans pass through untouched.
	if got := linkAddresses(spans, nil); len(got) != len(spans) {
		t.Fatal("nil links changed spans")
	}
}

func TestAddressResolver(t *testing.T) {
	// The resolver needs a store's terminals; test the pure shape via a
	// store would need a scope, so check the token rules through
	// addressTokenRune instead.
	for _, c := range []byte("abcXYZ019/_-.") {
		if !addressTokenRune(c) {
			t.Fatalf("%q should be a token rune", c)
		}
	}
	for _, c := range []byte(" \t,:;)!") {
		if addressTokenRune(c) {
			t.Fatalf("%q should end a token", c)
		}
	}
}

func TestLayoutIDsSpaceAndTabTitle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	t.Setenv("HERDR_PERSIST", "on")
	t.Setenv("HERDR_DEMO", "")
	raw := `{
	  "active": 0,
	  "tabs": [
	    {"id":"tab-a","space_id":"sp211b","title":"work","focus":"t1",
	     "root":{"pane":{"id":"p1","address":"t1"}}},
	    {"title":"legacy","focus":"t2","root":{"pane":{"id":"p2","address":"t2"}}}
	  ]
	}`
	if err := os.WriteFile(filepath.Join(dir, "layout.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	// First load restores the saved ID and SpaceID, and gives the legacy
	// entry without an ID a fresh non-empty one.
	tabs, _ := loadTabs()
	if len(tabs) != 2 || tabs[0].ID != "tab-a" || tabs[0].SpaceID != "sp211b" {
		t.Fatalf("first load tabs = %+v", tabs)
	}
	if tabs[1].ID == "" || tabs[1].ID == tabs[0].ID {
		t.Fatalf("legacy tab id = %q, want fresh non-empty", tabs[1].ID)
	}
	legacyID := tabs[1].ID
	// Two save/load cycles keep every tab ID and its space.
	for i := 0; i < 2; i++ {
		saveLayout(&herd.Layout{Tabs: tabs, Active: 0})
		tabs, _ = loadTabs()
		if len(tabs) != 2 {
			t.Fatalf("cycle %d tabs %d", i, len(tabs))
		}
		if tabs[0].ID != "tab-a" || tabs[0].SpaceID != "sp211b" || tabs[1].ID != legacyID {
			t.Fatalf("cycle %d tabs = %+v, %+v", i, tabs[0], tabs[1])
		}
	}

	// tabTitle never shows a dead pane's bare address.
	clk := core.NewManualClock(time.Now())
	cx := core.NewRoot(core.RootOptions{Post: func(fn func()) { fn() }, Clock: clk})
	defer cx.Dispose()
	store := &herd.Store{Terminals: core.NewSignalFunc(cx, []herd.Terminal{},
		func(a, b []herd.Terminal) bool { return len(a) == len(b) })}
	store.Terminals.Set([]herd.Terminal{{Address: "t1", State: "live", Name: "shell"}})
	dead := &herd.Tab{ID: "tab-d", Root: &herd.Node{ID: "n1", Pane: &herd.Pane{ID: "p1", Address: "t10p"}}, Focus: "p1"}
	if got := tabTitle(store, dead); got != "Shell" {
		t.Fatalf("dead tab title = %q, want Shell (no address shown)", got)
	}
	titled := &herd.Tab{ID: "tab-t", Title: "work", Root: dead.Root, Focus: "p1"}
	if got := tabTitle(store, titled); got != "work" {
		t.Fatalf("titled dead tab = %q, want work", got)
	}
	split := &herd.Tab{ID: "tab-s", Focus: "p2", Root: &herd.Node{ID: "n2", Ratio: 0.5,
		A: &herd.Node{ID: "n3", Pane: &herd.Pane{ID: "p1", Address: "t10p"}},
		B: &herd.Node{ID: "n4", Pane: &herd.Pane{ID: "p2", Address: "t1"}}}}
	if got := tabTitle(store, split); got == "t10p" || got == "" {
		t.Fatalf("split tab title = %q, want the live terminal's name", got)
	}
}

// Changing chat/terminal text settings and the sidebar mode through the
// watched signals writes them to settings.json.
func TestPersistWorkspaceWritesLookFields(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_CONFIG_DIR", dir)
	t.Setenv("HERDR_PERSIST", "on")
	t.Setenv("HERDR_DEMO", "")
	clk := core.NewManualClock(time.Now())
	cx := core.NewRoot(core.RootOptions{Post: func(fn func()) { fn() }, Clock: clk})
	defer cx.Dispose()
	store := herd.NewStore(cx)
	theme := core.NewSignal(cx, "Ink")
	termScale := core.NewSignal(cx, float32(1.1))
	chatScale := core.NewSignal(cx, float32(1.2))
	lineH := core.NewSignal(cx, float32(1))
	cellW := core.NewSignal(cx, float32(1))
	termFont := core.NewSignal(cx, "")
	chatFont := core.NewSignal(cx, "Menlo")
	mode := core.NewSignal(cx, "sessions")
	relayURL := core.NewSignal(cx, "")
	relayOn := core.NewSignal(cx, false)
	persistWorkspace(cx, store, theme, termScale, chatScale, lineH, cellW, termFont, chatFont, mode, relayURL, relayOn, nil)
	cx.Post(func() {})
	chatScale.Set(1.3)
	termFont.Set("Menlo")
	chatFont.Set("")
	mode.Set("agents")
	cx.Post(func() {})
	var got lookSettings
	deadline := time.Now().Add(2 * time.Second)
	for {
		got = loadSettings()
		if got.ChatScale == 1.3 && got.SidebarMode == "agents" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("settings.json never saw the change: %+v", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got.TerminalScale != 1.1 || got.ChatScale != 1.3 || got.SidebarMode != "agents" {
		t.Fatalf("persisted look = %+v", got)
	}
	if got.TerminalFont == nil || *got.TerminalFont != "Menlo" {
		t.Fatalf("terminal_font = %v, want Menlo", got.TerminalFont)
	}
	if got.ChatFont == nil || *got.ChatFont != "" {
		t.Fatalf("chat_font = %v, want empty system default", got.ChatFont)
	}
}
