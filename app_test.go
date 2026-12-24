package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// The demo herd stands in with no core: machines in the sidebar, one
// agent open, its transcript on screen.
func TestDemoHerd(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := nsgotest.Start(t, Root)
	// On a phone the sidebar starts folded; the toggle opens it.
	app.Press("role:button Machines and agents")
	if !app.Exists("id:agents") {
		t.Fatal("the agents sidebar is missing")
	}
	// The demo opens t1, whose transcript has a user line.
	if !app.Exists("id:msg-0") {
		t.Fatal("the transcript is empty in the demo")
	}
	if !app.Exists("id:composer") {
		t.Fatal("the composer is missing")
	}
}

// Selecting an agent swaps the transcript; the composer sends.
func TestSelectAndSend(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := nsgotest.Start(t, Root)
	// On a phone the sidebar starts folded; open it, then pick t2, the
	// codex agent in the demo.
	app.Press("role:button Machines and agents")
	app.Press("id:agent-t2")
	app.Settle()
	if name := app.Find("id:open-name").Text; !strings.Contains(name, "codex") {
		t.Fatalf("header reads %q, want codex", name)
	}
	// The composer sends to the open agent; the demo echoes the line into
	// the transcript.
	app.Type("id:composer", "hello there")
	app.Press("id:send")
	if !app.Exists("text:hello there") {
		t.Fatal("the sent line is not in the transcript")
	}
}

// TestLiveUI connects the whole app to this machine's real herdr-core and
// opens a terminal's grid. HERDR_LIVE=1 activates it.
func TestLiveUI(t *testing.T) {
	if os.Getenv("HERDR_LIVE") != "1" {
		t.Skip("HERDR_LIVE=1 activates the real herdr-core test")
	}
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := nsgotest.Start(t, Root)
	// A real core opens in the grid: wait for the terminal list, pick the
	// first agent row, and the live screen comes in.
	app.Press("role:button Machines and agents")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agents") })
	var row string
	for _, id := range []string{"agent-t10p", "agent-t10q"} {
		if app.Exists("id:" + id) {
			row = "id:" + id
			break
		}
	}
	if row == "" {
		t.Skip("no known live terminal in this core's list")
	}
	app.Press(row)
	t.Logf("opened %s", row)
	app.WaitUntil(5*time.Second, func() bool {
		if !app.Exists("id:grid") {
			return false
		}
		for _, s := range app.Texts() {
			if strings.TrimSpace(s) != "" && strings.Contains(s, "➜") {
				return true
			}
		}
		return false
	})
	for _, s := range app.Texts() {
		if strings.Contains(s, "pi-bunny") || strings.Contains(s, "➜") {
			t.Logf("screen row: %q", s)
		}
	}
}
