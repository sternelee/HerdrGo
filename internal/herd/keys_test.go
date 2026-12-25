package herd

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func keyEvent(key string, mods ...string) core.KeyEvent {
	e := core.KeyEvent{Key: key}
	for _, m := range mods {
		switch m {
		case "ctrl":
			e.Modifiers.Control = true
		case "alt":
			e.Modifiers.Alt = true
		case "shift":
			e.Modifiers.Shift = true
		}
	}
	return e
}

func TestMapKeyNamesAndBytes(t *testing.T) {
	cases := []struct {
		name string
		e    core.KeyEvent
		keys []string
		data string
	}{
		// By name: keys herdr encodes for the program's current modes.
		{"enter", keyEvent("enter"), []string{"enter"}, ""},
		{"return alias", keyEvent("return"), []string{"enter"}, ""},
		{"tab", keyEvent("tab"), []string{"tab"}, ""},
		{"shift+tab", keyEvent("tab", "shift"), []string{"shift+tab"}, ""},
		{"escape", keyEvent("escape"), []string{"esc"}, ""},
		{"backspace", keyEvent("backspace"), []string{"backspace"}, ""},
		{"up", keyEvent("up"), []string{"up"}, ""},
		{"down", keyEvent("down"), []string{"down"}, ""},
		{"left", keyEvent("left"), []string{"left"}, ""},
		{"right", keyEvent("right"), []string{"right"}, ""},
		{"f1", keyEvent("f1"), []string{"f1"}, ""},
		{"f12", keyEvent("f12"), []string{"f12"}, ""},
		{"f5 with mods", keyEvent("f5", "ctrl", "alt", "shift"), []string{"ctrl+alt+shift+f5"}, ""},
		{"alt+enter", keyEvent("enter", "alt"), []string{"alt+enter"}, ""},
		{"ctrl+enter", keyEvent("enter", "ctrl"), []string{"ctrl+enter"}, ""},
		{"ctrl+shift+up", keyEvent("up", "ctrl", "shift"), []string{"ctrl+shift+up"}, ""},

		// As xterm bytes: keys herdr has no name for.
		{"home", keyEvent("home"), nil, "\x1b[H"},
		{"end", keyEvent("end"), nil, "\x1b[F"},
		{"home shift", keyEvent("home", "shift"), nil, "\x1b[1;2H"},
		{"end alt", keyEvent("end", "alt"), nil, "\x1b[1;3F"},
		{"end ctrl", keyEvent("end", "ctrl"), nil, "\x1b[1;5F"},
		{"home ctrl+alt+shift", keyEvent("home", "ctrl", "alt", "shift"), nil, "\x1b[1;8H"},
		{"insert", keyEvent("insert"), nil, "\x1b[2~"},
		{"delete", keyEvent("delete"), nil, "\x1b[3~"},
		{"pageup", keyEvent("pageup"), nil, "\x1b[5~"},
		{"pagedown", keyEvent("pagedown"), nil, "\x1b[6~"},
		{"delete ctrl", keyEvent("delete", "ctrl"), nil, "\x1b[3;5~"},
		{"pageup alt+shift", keyEvent("pageup", "alt", "shift"), nil, "\x1b[5;4~"},
		{"insert ctrl+alt", keyEvent("insert", "ctrl", "alt"), nil, "\x1b[2;7~"},

		// Characters: chords hc has keys for go by name.
		{"ctrl+c", keyEvent("c", "ctrl"), []string{"ctrl+c"}, ""},
		{"ctrl+l", keyEvent("l", "ctrl"), []string{"ctrl+l"}, ""},
		{"alt+x", keyEvent("x", "alt"), []string{"alt+x"}, ""},
		{"alt+shift+x", keyEvent("x", "alt", "shift"), []string{"alt+shift+x"}, ""},
		{"ctrl+alt+x", keyEvent("x", "ctrl", "alt"), []string{"ctrl+alt+x"}, ""},
		{"ctrl+alt+shift+x", keyEvent("x", "ctrl", "alt", "shift"), []string{"ctrl+alt+shift+x"}, ""},
		{"ctrl+space", keyEvent("space", "ctrl"), []string{"ctrl+space"}, ""},
		{"alt+space", keyEvent("space", "alt"), []string{"alt+space"}, ""},
		{"shift+space", keyEvent("space", "shift"), []string{"shift+space"}, ""},
		{"ctrl+]", keyEvent("]", "ctrl"), []string{"ctrl+]"}, ""},
		{"ctrl+/", keyEvent("/", "ctrl"), []string{"ctrl+/"}, ""},
		{"ctrl+\\", keyEvent("\\", "ctrl"), []string{"ctrl+\\"}, ""},
		{"shift+1", keyEvent("1", "shift"), []string{"shift+1"}, ""},

		// Chords hc rejects fall back to bytes where a terminal sends them.
		{"ctrl+shift+c", keyEvent("c", "ctrl", "shift"), nil, "\x03"},
		{"ctrl+i", keyEvent("i", "ctrl"), nil, "\x09"},
		{"ctrl+m", keyEvent("m", "ctrl"), nil, "\x0d"},
		{"ctrl+@", keyEvent("@", "ctrl"), nil, "\x00"},
		{"ctrl+[", keyEvent("[", "ctrl"), nil, "\x1b"},
		{"ctrl+^", keyEvent("^", "ctrl"), nil, "\x1e"},
		{"ctrl+_", keyEvent("_", "ctrl"), nil, "\x1f"},
		{"ctrl+?", keyEvent("?", "ctrl"), nil, "\x7f"},
		{"ctrl+shift+space", keyEvent("space", "ctrl", "shift"), nil, "\x00"},

		// Typing and characters herdr has no name for.
		{"plain a", keyEvent("a"), nil, "a"},
		{"plain digit", keyEvent("1"), nil, "1"},
		{"plain space", keyEvent("space"), nil, " "},
		{"alt+pipe", keyEvent("|", "alt"), nil, "\x1b|"},
		{"unknown key", keyEvent("capslock"), nil, ""},
		{"f13", keyEvent("f13"), nil, ""},
	}
	for _, c := range cases {
		got := mapKey(c.e)
		if len(got.keys) != len(c.keys) || (len(c.keys) > 0 && got.keys[0] != c.keys[0]) {
			t.Errorf("%s: keys %v, want %v", c.name, got.keys, c.keys)
		}
		if string(got.bytes) != c.data {
			t.Errorf("%s: bytes %q, want %q", c.name, got.bytes, c.data)
		}
		if len(got.keys) > 0 && len(got.bytes) > 0 {
			t.Errorf("%s: both keys and bytes set", c.name)
		}
	}
}

func TestMapKeyNameParsesModifiers(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want keySend
	}{
		{"ctrl+l", "ctrl+l", keySend{keys: []string{"ctrl+l"}}},
		{"ctrl+c", "ctrl+c", keySend{keys: []string{"ctrl+c"}}},
		{"ctrl+shift+c", "ctrl+shift+c", keySend{bytes: []byte{0x03}}},
		{"left", "left", keySend{keys: []string{"left"}}},
		{"shift+up", "shift+up", keySend{keys: []string{"shift+up"}}},
		{"alt+enter", "alt+enter", keySend{keys: []string{"alt+enter"}}},
		{"home", "home", keySend{bytes: []byte("\x1b[H")}},
		{"ctrl+delete", "ctrl+delete", keySend{bytes: []byte("\x1b[3;5~")}},
		{"ctrl+[", "ctrl+[", keySend{bytes: []byte{0x1b}}},
	}
	for _, c := range cases {
		got := mapKeyName(c.key)
		if len(got.keys) != len(c.want.keys) || len(got.bytes) != len(c.want.bytes) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
			continue
		}
		if len(got.keys) > 0 && got.keys[0] != c.want.keys[0] {
			t.Errorf("%s: keys %v, want %v", c.name, got.keys, c.want.keys)
		}
		if len(got.bytes) > 0 && string(got.bytes) != string(c.want.bytes) {
			t.Errorf("%s: bytes %q, want %q", c.name, got.bytes, c.want.bytes)
		}
	}
}

func TestAllFunctionKeysNamed(t *testing.T) {
	names := []string{"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12"}
	for _, name := range names {
		got := mapKey(keyEvent(name))
		if len(got.keys) != 1 || got.keys[0] != name {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}
