package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// The sidebar footer's gear opens Settings, and the header entry still does.
func TestSidebarFooterSettings(t *testing.T) {
	app := startDemo(t)
	if !app.Exists("id:sidebar-footer") {
		t.Fatal("sidebar footer is missing")
	}
	if !app.Exists("id:settings-button") {
		t.Fatal("settings button is missing from the sidebar footer")
	}
	app.Press("id:settings-button")
	app.Settle()
	if !app.Exists("id:settings-dialog") && !app.Exists("id:theme-select") {
		t.Fatal("the footer settings button did not open the sheet")
	}
	texts := strings.Join(app.Texts(), " ")
	for _, want := range []string{"Terminal font", "Chat font", "Chat text size"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("settings sheet is missing %q: %s", want, texts)
		}
	}
	// The header's Theme button is gone: the sidebar gear is the one entry.
	app.Key("escape")
	app.Settle()
	if app.Exists("id:theme-button") {
		t.Fatal("the header Theme button should be gone")
	}
	app.Press("id:settings-button")
	app.Settle()
	if !app.Exists("id:settings-dialog") && !app.Exists("id:theme-select") {
		t.Fatal("the sidebar settings button did not reopen Settings")
	}
}

// Terminal and chat text sizes and fonts can be changed from Settings.
func TestSettingsFontsAndSizes(t *testing.T) {
	app := startDemo(t)
	app.Press("id:settings-button")
	app.Settle()
	app.Press("id:chat-scale-up")
	app.Settle()
	if v := app.Find("id:chat-scale-value").Text; v != "110%" {
		t.Fatalf("chat scale after + = %q, want 110%%", v)
	}
	app.Press("id:scale-up")
	app.Settle()
	if v := app.Find("id:scale-value").Text; v != "110%" {
		t.Fatalf("terminal scale after + = %q, want 110%%", v)
	}
	// Select a different terminal font: the field shows the chosen option.
	app.Press("id:terminal-font-select")
	app.Settle()
	app.Press("id:terminal-font-select-1")
	app.Settle()
	if !strings.Contains(strings.Join(app.Texts(), " "), "System Default") {
		t.Fatal("terminal font selection did not show System Default")
	}
	app.Press("id:chat-font-select")
	app.Settle()
	app.Press("id:chat-font-select-0")
	app.Settle()
	if !strings.Contains(strings.Join(app.Texts(), " "), "JetBrains Mono") {
		t.Fatal("chat font selection did not show JetBrains Mono")
	}
}

// The sidebar switches between all sessions and only agent terminals; the
// shell entry disappears in Agents mode while agents stay.
func TestSidebarAgentsOnlyMode(t *testing.T) {
	app := startDemo(t)
	app.Settle()
	if !app.Exists("id:agent-t4") {
		t.Fatal("the demo shell session is missing in Sessions mode")
	}
	if !app.Exists("id:list-sessions") || !app.Exists("id:list-agents") {
		t.Fatal("the Sessions/Agents switch is missing")
	}
	app.Press("id:list-agents")
	app.Settle()
	if app.Exists("id:agent-t4") {
		t.Fatal("the shell session is still listed in Agents mode")
	}
	if !app.Exists("id:agent-t1") || !app.Exists("id:agent-t2") {
		t.Fatal("agent sessions disappeared in Agents mode")
	}
	app.Press("id:list-sessions")
	app.Settle()
	if !app.Exists("id:agent-t4") {
		t.Fatal("Sessions mode did not bring the shell back")
	}
}

// The desktop settings dialog is wide enough for its rows: 720 wide (not
// the dialog's own 440), and never more than 90% of a narrower window.
func TestSettingsDialogWidth(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	for _, tc := range []struct {
		w        core.Points
		min, max core.Points
	}{
		{1440, 700, 740},
		{1000, 700, 740},
		{800, 700, 800}, // the dialog's inset caps it just under the window
	} {
		app := nsgotest.Start(t, Root, nsgotest.Size(tc.w, 900),
			nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
		app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:settings-button") })
		app.Press("id:settings-button")
		app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:settings-dialog") })
		app.Settle()
		v := app.FindMounted("id:settings-dialog")
		got := core.Points(v.Frame.Size.Width)
		if got < tc.min || got > tc.max {
			t.Fatalf("width %v: dialog is %v wide, want %v..%v", tc.w, got, tc.min, tc.max)
		}
	}
	// A compact window (under 960) shows Settings as a full screen instead.
	app := nsgotest.Start(t, Root, nsgotest.Size(640, 900),
		nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:settings-button") })
	app.Press("id:settings-button")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:settings-done") })
	app.Settle()
	if w := app.FindMounted("id:settings-done"); w == nil {
		t.Fatal("compact settings page is missing its Done button")
	}
}

// The settings sheet's text follows a theme that changes the app's
// appearance: it is built inside a Dynamic that reads the palette, so
// the headings take the new ink instead of keeping the one they were
// first laid out in (a light theme used to show headings in the dark
// theme's near-white).
func TestSettingsTextFollowsAppearance(t *testing.T) {
	app := startDemo(t)
	app.Press("id:settings-button")
	app.Settle()
	colorOf := func() uint32 {
		vs := app.Query("text:Terminal theme")
		if len(vs) == 0 {
			t.Fatal("the Terminal theme heading is missing")
		}
		return uint32(vs[0].TextStyle.Color)
	}
	luma := func(c uint32) float32 {
		r := float32((c >> 24) & 0xff)
		g := float32((c >> 16) & 0xff)
		b := float32((c >> 8) & 0xff)
		return 0.2126*r + 0.7152*g + 0.0722*b
	}
	app.Post(func() { lastRootStore.Scope().SetAppearance(core.AppearanceDark) })
	app.Settle()
	dark := colorOf()
	app.Post(func() { lastRootStore.Scope().SetAppearance(core.AppearanceLight) })
	app.Settle()
	light := colorOf()
	if dark == light {
		t.Fatalf("the settings heading kept its colour across appearances: %08x", dark)
	}
	// Dark's ink is light on a dark page; light's is dark on a light one.
	if luma(dark) <= luma(light) {
		t.Fatalf("the inks did not flip: dark %08x light %08x", dark, light)
	}
}
