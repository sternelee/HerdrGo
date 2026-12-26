package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// Relay sync is opt-in: without a server address the switch will not turn
// on, and with one it does.
func TestRelaySettingsNeedAnAddress(t *testing.T) {
	t.Setenv("HERDR_CONFIG_DIR", t.TempDir())
	app := startDemo(t)
	app.Press("id:settings-button")
	relaySection(app)
	if !app.Exists("id:relay-url") || !app.Exists("id:relay-toggle") {
		t.Fatal("relay controls are missing from Settings")
	}
	if got := app.Find("id:relay-status").Text; !strings.Contains(got, "Set a server address") {
		t.Fatalf("relay state = %q, want the hint to set an address", got)
	}
	if !app.Find("id:relay-toggle").Props.Disabled {
		t.Fatal("relay toggle should be disabled with no address")
	}
	app.Type("id:relay-url", "wss://relay.example.test")
	app.Settle()
	app.Press("id:relay-toggle")
	app.Settle()
	if got := app.Find("id:relay-status").Text; !strings.Contains(got, "Relay sync is on") {
		t.Fatalf("relay state = %q, want on", got)
	}
	// With relay sync on, the phone's connect link is shown.
	if !app.Exists("id:relay-link") {
		t.Fatal("the mobile connect link is not shown while relay sync is on")
	}
	link := app.Find("id:relay-link").Text
	if !strings.HasPrefix(link, "wss://relay.example.test/c/") || !strings.HasSuffix(link, "/nano") {
		t.Fatalf("relay link = %q, want wss://relay.example.test/c/<code>/nano", link)
	}
	// Turning it off hides the link again.
	app.Press("id:relay-toggle")
	app.Settle()
	if app.Exists("id:relay-link") {
		t.Fatal("the connect link is still shown after relay sync was turned off")
	}
}

// The connect link must be copyable: it sits in a Selectable area for
// drag/Cmd+C, and the Copy button puts the whole wss://…/c/<code>/nano on
// the clipboard; turning relay off hides both.
func TestRelayLinkIsSelectableAndCopyable(t *testing.T) {
	t.Setenv("HERDR_CONFIG_DIR", t.TempDir())
	app := startDemo(t)
	app.Press("id:settings-button")
	relaySection(app)
	app.Type("id:relay-url", "wss://relay.example.test")
	app.Settle()
	app.Press("id:relay-toggle")
	app.Settle()
	link := app.Find("id:relay-link").Text
	if !app.Exists("id:relay-copy") {
		t.Fatal("the connect link has no Copy button")
	}
	// The link sits inside a Selectable view (SelectionArea), so it can be
	// dragged, long-pressed and copied with Cmd+C too.
	area := false
	for n := app.Find("id:relay-link"); n != nil; n = n.Parent {
		if n.Props.SelectionArea {
			area = true
			break
		}
	}
	if !area {
		t.Fatal("the connect link is not inside a Selectable view")
	}
	if got := app.Find("id:relay-link").Props.Selectable; got != core.SelectableAuto && got != core.SelectableOn {
		t.Fatalf("the connect link is not selectable (Selectable = %v)", got)
	}
	app.Press("id:relay-copy")
	app.Settle()
	if app.Clipboard != link {
		t.Fatalf("clipboard = %q, want the whole connect link %q", app.Clipboard, link)
	}
	if !app.Exists("text:Copied") {
		t.Fatal("the Copy button does not say Copied after pressing")
	}
	app.Advance(2 * time.Second)
	app.Settle()
	if app.Exists("text:Copied") || !app.Exists("text:Copy") {
		t.Fatal("the Copied hint did not fade back to Copy")
	}
	app.Press("id:relay-toggle")
	app.Settle()
	if app.Exists("id:relay-copy") {
		t.Fatal("the Copy button is still shown after relay sync was turned off")
	}
}
