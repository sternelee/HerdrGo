package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMobileScreens captures the phone-sized UI for review. Run it on a
// target: nsgo test -target ios_simulator -run TestMobileScreens .
func TestMobileScreens(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root,
		nsgotest.Size(390, 844),
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	app.Settle()
	// The phone's first screen: the full-width herd list.
	app.Screenshot("mobile/01-sidebar")

	// Picking an agent opens the workspace at full width.
	app.Press("id:agent-t2")
	app.Settle()
	app.Screenshot("mobile/02-terminal")

	// The same pane as a transcript: the chat button in the pane header.
	app.Press("id:pane-chat")
	app.Settle()
	app.Screenshot("mobile/03-chat")

	// Settings, from the list's footer.
	app.Press("id:sidebar-toggle")
	app.Settle()
	app.Press("id:settings-button")
	app.Settle()
	app.Screenshot("mobile/04-settings")
	app.Key("escape")
	app.Settle()
}

// TestLiveMobileScreens captures the app on a real desktop link, when one
// is given: nsgo test -target ios_simulator -run TestLiveMobileScreens -env HERDR_LIVE_LINK=wss://…
func TestLiveMobileScreens(t *testing.T) {
	link := os.Getenv("HERDR_LIVE_LINK")
	if link == "" {
		t.Skip("HERDR_LIVE_LINK not set")
	}
	t.Setenv("HERDR_DEMO", "")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	t.Setenv("HERDR_LINK", link)
	app := nsgotest.Start(t, Root,
		nsgotest.Size(390, 844),
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	var addr string
	app.WaitUntil(20*time.Second, func() bool {
		ts := storeTerminalsNow(app)
		for _, term := range ts {
			if term.Live() {
				addr = term.Address
				return true
			}
		}
		return false
	})
	app.Settle()
	app.Screenshot("mobile/live-01-list")

	row := "id:agent-" + addr
	app.WaitUntil(5*time.Second, func() bool { return app.Exists(row) })
	app.Press(row)
	app.WaitUntil(20*time.Second, func() bool {
		return strings.TrimSpace(screenTextNow(app, addr)) != ""
	})
	app.Settle()
	app.Screenshot("mobile/live-02-terminal")
	// Pan the terminal by a finger: left/up to see the right and lower
	// parts of the desktop's grid; the key bar stays fixed below.
	app.DragAt("id:grid-pan", core.Point{X: 300, Y: 300}, core.Point{X: -60, Y: -40}, core.Point{X: -120, Y: -80}, core.Point{X: -180, Y: -120})
	app.Settle()
	if v := app.FindMounted("id:grid-canvas"); v != nil {
		t.Logf("after pan: canvas frame=%+v", v.Frame)
	}
	app.Screenshot("mobile/live-03-panned")

}
