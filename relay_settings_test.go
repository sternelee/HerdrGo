package main

import (
	"strings"
	"testing"
)

// Relay sync is opt-in: without a server address the switch will not turn
// on, and with one it does.
func TestRelaySettingsNeedAnAddress(t *testing.T) {
	app := startDemo(t)
	app.Press("id:settings-button")
	app.Settle()
	if !app.Exists("id:relay-url") || !app.Exists("id:relay-toggle") {
		t.Fatal("relay controls are missing from Settings")
	}
	if got := app.Find("id:relay-state").Text; !strings.Contains(got, "Set a server address") {
		t.Fatalf("relay state = %q, want the hint to set an address", got)
	}
	app.Press("id:relay-toggle")
	app.Settle()
	if got := app.Find("id:relay-state").Text; !strings.Contains(got, "Set a server address") {
		t.Fatalf("relay turned on with no address: %q", got)
	}
	app.Type("id:relay-url", "wss://relay.example.test")
	app.Settle()
	app.Press("id:relay-toggle")
	app.Settle()
	if got := app.Find("id:relay-state").Text; !strings.Contains(got, "Relay sync is on") {
		t.Fatalf("relay state = %q, want on", got)
	}
}
