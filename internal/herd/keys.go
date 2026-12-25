package herd

// Keyboard input to the program in a pane. Keys herdr has names for go to
// the core by name over terminal.keys, so it encodes them for the program's
// own modes (application cursor keys, the kitty keyboard protocol); keys it
// has no name for go as the xterm byte sequence on the attach channel.

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

// keySend is what a key press sends: herdr key names for terminal.keys, or
// xterm bytes for the attach channel. At most one is set.
type keySend struct {
	keys  []string
	bytes []byte
}

// keyMods are the modifiers held for a key press.
type keyMods struct {
	ctrl, alt, shift bool
}

func modsOf(e core.KeyEvent) keyMods {
	return keyMods{ctrl: e.Modifiers.Control, alt: e.Modifiers.Alt, shift: e.Modifiers.Shift}
}

func (m keyMods) any() bool { return m.ctrl || m.alt || m.shift }

// prefix spells the modifiers in the order herdr's key names take them.
func (m keyMods) prefix() string {
	var parts []string
	if m.ctrl {
		parts = append(parts, "ctrl")
	}
	if m.alt {
		parts = append(parts, "alt")
	}
	if m.shift {
		parts = append(parts, "shift")
	}
	return strings.Join(parts, "+")
}

// xterm is the modifier parameter xterm puts in CSI sequences: 1 plus
// shift 1, alt 2 and ctrl 4.
func (m keyMods) xterm() int {
	n := 1
	if m.shift {
		n++
	}
	if m.alt {
		n += 2
	}
	if m.ctrl {
		n += 4
	}
	return n
}

// herdrNamed are the named keys terminal.keys knows, by the key name
// OnKeyDown gives them.
var herdrNamed = map[string]string{
	"enter":     "enter",
	"return":    "enter",
	"tab":       "tab",
	"escape":    "esc",
	"esc":       "esc",
	"backspace": "backspace",
	"up":        "up",
	"down":      "down",
	"left":      "left",
	"right":     "right",
}

// xterm's sequences for the keys herdr has no name for: a final for
// CSI 1;m <final>, a number for CSI n;m ~.
var xtermFinal = map[string]string{"home": "H", "end": "F"}
var xtermNum = map[string]int{"insert": 2, "delete": 3, "pageup": 5, "pagedown": 6}

// isFKey reports whether key is f1 through f12.
func isFKey(key string) bool {
	if len(key) < 2 || key[0] != 'f' {
		return false
	}
	n, err := strconv.Atoi(key[1:])
	return err == nil && n >= 1 && n <= 12 && strconv.Itoa(n) == key[1:]
}

// isHCChar reports whether terminal.keys has a key name for the character:
// hc's keys are lowercase letters and digits and these symbols, plus space.
// (ovis's HC_KEY_CHARACTER, from herdr-core's keys.rs.)
func isHCChar(key string) bool {
	if key == "space" {
		return true
	}
	if len(key) != 1 {
		return false
	}
	c := key[0]
	if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '`', '\\', '[', ']', ',', '=', '-', '.', '\'', ';', '/':
		return true
	}
	return false
}

// isHCCtrlChar reports whether a bare ctrl+<character> is a key hc accepts:
// letters other than i and m (those are tab and enter in a terminal), digits,
// space, and ], \ and /. The rest of the symbols are not hc keys.
func isHCCtrlChar(key string) bool {
	if key == "space" {
		return true
	}
	if len(key) != 1 {
		return false
	}
	c := key[0]
	if c >= 'a' && c <= 'z' && c != 'i' && c != 'm' {
		return true
	}
	if c >= '0' && c <= '9' {
		return true
	}
	switch c {
	case ']', '\\', '/':
		return true
	}
	return false
}

// hcCharName is the herdr key name for a character chord, when hc accepts
// that combination of modifiers. Measured against hc 0.1.23: shift and alt
// work on every character; ctrl works on letters and digits (but not i or m)
// and ], \, / and space; ctrl+shift+<character> is not key at all; ctrl+alt
// and ctrl+alt+shift work on every character.
func hcCharName(key string, m keyMods) (string, bool) {
	if !isHCChar(key) || !m.any() {
		return "", false
	}
	if !m.ctrl {
		return withMods(m, key), true
	}
	if m.alt {
		return withMods(m, key), true
	}
	if m.shift {
		return "", false
	}
	if isHCCtrlChar(key) {
		return "ctrl+" + key, true
	}
	return "", false
}

func withMods(m keyMods, name string) string {
	if p := m.prefix(); p != "" {
		return p + "+" + name
	}
	return name
}

// parseKey turns an NSGo key name with modifiers ("ctrl+l", "shift+up",
// "left", "a") into a KeyEvent.
func parseKey(shortcut string) core.KeyEvent {
	var e core.KeyEvent
	k := shortcut
	for {
		switch {
		case strings.HasPrefix(k, "ctrl+"):
			e.Modifiers.Control = true
			k = k[len("ctrl+"):]
		case strings.HasPrefix(k, "shift+"):
			e.Modifiers.Shift = true
			k = k[len("shift+"):]
		case strings.HasPrefix(k, "alt+"):
			e.Modifiers.Alt = true
			k = k[len("alt+"):]
		case strings.HasPrefix(k, "meta+"):
			e.Modifiers.Platform = true
			k = k[len("meta+"):]
		default:
			e.Key = k
			return e
		}
	}
}

// mapKeyName turns an NSGo key name with modifiers into what it sends.
func mapKeyName(name string) keySend {
	return mapKey(parseKey(name))
}

// mapKey turns a key press into herdr key names or xterm bytes.
func mapKey(e core.KeyEvent) keySend {
	key := e.Key
	lower := strings.ToLower(key)
	m := modsOf(e)

	if name, ok := herdrNamed[lower]; ok {
		return keySend{keys: []string{withMods(m, name)}}
	}
	if isFKey(lower) {
		return keySend{keys: []string{withMods(m, lower)}}
	}
	if final, ok := xtermFinal[lower]; ok {
		return keySend{bytes: csiFinal(final, m)}
	}
	if n, ok := xtermNum[lower]; ok {
		return keySend{bytes: csiNum(n, m)}
	}
	if name, ok := hcCharName(key, m); ok {
		return keySend{keys: []string{name}}
	}
	if b := fallbackBytes(key, m); len(b) > 0 {
		return keySend{bytes: b}
	}
	return keySend{}
}

func csiFinal(final string, m keyMods) []byte {
	if x := m.xterm(); x > 1 {
		return []byte("\x1b[1;" + strconv.Itoa(x) + final)
	}
	return []byte("\x1b[" + final)
}

func csiNum(n int, m keyMods) []byte {
	if x := m.xterm(); x > 1 {
		return []byte("\x1b[" + strconv.Itoa(n) + ";" + strconv.Itoa(x) + "~")
	}
	return []byte("\x1b[" + strconv.Itoa(n) + "~")
}

// fallbackBytes encodes a key herdr has no accepted name for the way a
// terminal sends it: control characters for Ctrl, Shift's symbol for a
// shifted character, and ESC before a character for Alt.
func fallbackBytes(key string, m keyMods) []byte {
	if m.ctrl {
		switch key {
		case "space", "@":
			return []byte{0}
		case "[":
			return []byte{0x1b}
		case "\\":
			return []byte{0x1c}
		case "]":
			return []byte{0x1d}
		case "^":
			return []byte{0x1e}
		case "_":
			return []byte{0x1f}
		case "?":
			return []byte{0x7f}
		}
		if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
			return []byte{key[0] - 'a' + 1}
		}
		if len(key) == 1 && key[0] >= 'A' && key[0] <= 'Z' {
			return []byte{key[0] - 'A' + 1}
		}
	}
	if key == "space" {
		key = " "
	}
	if key == "" {
		return nil
	}
	if len(key) == 1 {
		c := key[0]
		if m.shift {
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			} else {
				c = shifted(c)
			}
		}
		out := []byte{c}
		if m.alt {
			out = append([]byte{0x1b}, out...)
		}
		return out
	}
	if utf8.RuneCountInString(key) == 1 {
		out := []byte(key)
		if m.alt {
			out = append([]byte{0x1b}, out...)
		}
		return out
	}
	return nil
}

// shifted maps the US keyboard's unshifted symbol keys to what Shift makes.
func shifted(c byte) byte {
	const from = "`1234567890-=[]\\;',./"
	const to = "~!@#$%^&*()_+{}|:\"<>?"
	for i := 0; i < len(from); i++ {
		if from[i] == c {
			return to[i]
		}
	}
	return c
}
