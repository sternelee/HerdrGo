package term

// Keys to the bytes a terminal sends.

// Mods are the modifier keys held when a key goes down.
type Mods struct {
	Shift, Ctrl, Alt, Meta bool
}

// KeyBytes turns a key as OnKeyDown names it ("enter", "escape", "left",
// "a", "1", "space"…) into the bytes a terminal program expects.
// appCursor picks the SS3 form for the arrows and Home/End, which is what
// a program asked for with mode 1.
func KeyBytes(key string, mods Mods, appCursor bool) []byte {
	// Control characters first, by key name.
	if mods.Ctrl {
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
	switch key {
	case "enter", "return":
		return []byte{'\r'}
	case "backspace":
		return []byte{0x7f}
	case "tab":
		if mods.Shift {
			return []byte("\x1b[Z")
		}
		return []byte{'\t'}
	case "escape":
		return []byte{0x1b}
	case "space":
		return []byte{' '}
	case "left":
		return arrow("D", appCursor)
	case "right":
		return arrow("C", appCursor)
	case "up":
		return arrow("A", appCursor)
	case "down":
		return arrow("B", appCursor)
	case "home":
		if appCursor {
			return []byte("\x1bOH")
		}
		return []byte("\x1b[H")
	case "end":
		if appCursor {
			return []byte("\x1bOF")
		}
		return []byte("\x1b[F")
	case "pageup":
		return []byte("\x1b[5~")
	case "pagedown":
		return []byte("\x1b[6~")
	case "delete":
		return []byte("\x1b[3~")
	case "insert":
		return []byte("\x1b[2~")
	case "f1":
		return []byte("\x1bOP")
	case "f2":
		return []byte("\x1bOQ")
	case "f3":
		return []byte("\x1bOR")
	case "f4":
		return []byte("\x1bOS")
	case "f5":
		return []byte("\x1b[15~")
	case "f6":
		return []byte("\x1b[17~")
	case "f7":
		return []byte("\x1b[18~")
	case "f8":
		return []byte("\x1b[19~")
	case "f9":
		return []byte("\x1b[20~")
	case "f10":
		return []byte("\x1b[21~")
	case "f11":
		return []byte("\x1b[23~")
	case "f12":
		return []byte("\x1b[24~")
	}
	// A printable key: shift turns a letter to its upper case; Alt is the
	// Escape prefix.
	if len(key) == 1 {
		c := key[0]
		if mods.Shift {
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			} else {
				c = shifted(c)
			}
		}
		out := []byte{c}
		if mods.Alt {
			out = append([]byte{0x1b}, out...)
		}
		return out
	}
	if key == "" {
		return nil
	}
	// A named key we do not know: nothing.
	return nil
}

func arrow(final string, app bool) []byte {
	if app {
		return []byte{0x1b, 'O', final[0]}
	}
	return []byte("\x1b[" + final)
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
