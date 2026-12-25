package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Full UI path on the real core: open a shell in the grid, type a command
// through the keyboard events and read its output from the rendered rows.
func TestLiveUIFullKeyboard(t *testing.T) {
	if !liveCoreAvailable() {
		t.Skip("no live core")
	}
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	t.Setenv("HERDR_PERSIST", "off")
	app := nsgotest.Start(t, Root)
	addr := firstLiveTerminal(t)
	if addr == "" {
		t.Skip("no live terminal")
	}
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-" + addr) })
	app.Press("id:agent-" + addr)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:grid") })
	// Type "echo ok" letter by letter, then Enter.
	for _, k := range []string{"e", "c", "h", "o", "space", "o", "k"} {
		app.Key(k)
	}
	app.Key("enter")
	app.Settle()
	time.Sleep(700 * time.Millisecond)
	app.Settle()
	found := false
	for _, s := range app.Texts() {
		if strings.Contains(s, "ok") {
			found = true
		}
	}
	if !found {
		t.Logf("texts: %v", app.Texts())
		t.Fatal("the shell's output never appeared in the grid")
	}
}

func liveCoreAvailable() bool {
	return os.Getenv("HERDR_LIVE") == "1"
}
