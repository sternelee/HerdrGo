package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// The demo herd stands in with no core: machines in the sidebar, one
// agent open, its transcript on screen.
func TestDemoHerd(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	app := nsgotest.Start(t, Root)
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
	app := nsgotest.Start(t, Root)
	// t2 is the codex agent in the demo; find its row by its subtitle.
	app.Press("id:agent-t2")
	app.WaitUntil(2_000_000_000, func() bool { return app.Exists("id:open-name") })

	app.Type("id:composer", "/refresh")
	app.Press("id:send")
	if !app.Exists("id:transcript") {
		t.Fatal("the transcript is gone")
	}
}
