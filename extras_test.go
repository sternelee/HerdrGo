package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	in := lookSettings{Theme: "Nord", Scale: 1.2, LineHeight: 1.3, CellWidth: 0.9}
	saveSettings(in)
	got := loadSettings()
	if got != in {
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
