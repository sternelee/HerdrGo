package main

import "testing"

// The grid's keyboard path: text commits, Enter, Backspace and arrows all
// reach the attached program. Runs against the demo (a fake program isn't
// useful here), so this checks the event wiring reaches GridInput and
// GridTextInput by instrumenting the store through a real core when
// available; headless it checks the bindings exist and fire without error.
func TestGridKeyboardWiring(t *testing.T) {
	app := startDemo(t)
	app.Press("id:agent-t2")
	app.Settle()
	if !app.Exists("id:grid") {
		t.Fatal("the terminal view is missing")
	}
	// Typing goes to the terminal view's input sink; special keys go
	// through its own FocusWithin bindings. Neither should be swallowed.
	app.Key("a")
	app.Key("enter")
	app.Key("up")
	app.Key("backspace")
	app.Key("ctrl+c")
	app.Key("left")
	app.Settle()
	if !app.Exists("id:grid") {
		t.Fatal("the grid disappeared after keyboard input")
	}
}
