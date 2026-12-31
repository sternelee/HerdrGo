package main

// The terminal's colors: a foreground, a background, a cursor, a
// selection and the 16 ANSI colors a program names. Following gorex's
// palettes, with a few more schemes.

import "github.com/nsgo-dev/nsgo/core"

// TermTheme is one terminal palette.
type TermTheme struct {
	Name      string
	Dark      bool
	Bg, Fg    uint32
	Cursor    uint32
	Selection uint32
	ANSI      [16]uint32
}

// themeNames is the picker's order; the first is Auto, which follows the
// window's appearance.
var themeNames = []string{"Auto", "Ink", "Paper", "Solarized Dark", "Solarized Light", "Nord", "Dracula"}

var termThemes = []TermTheme{
	{
		Name: "Ink", Dark: true,
		Bg: 0x1e1e22, Fg: 0xe6e6ea, Cursor: 0xe6e6ea, Selection: 0x2f4f7f,
		ANSI: [16]uint32{
			0x3a3a40, 0xff6b7f, 0x7bd88f, 0xe5c07b,
			0x6cb2ff, 0xc792ea, 0x56d4dd, 0xd0d0d6,
			0x6e6e78, 0xff8c9c, 0x9be8a8, 0xf2d28a,
			0x8ec5ff, 0xd7a8f2, 0x7fe3ea, 0xffffff,
		},
	},
	{
		Name: "Paper", Dark: false,
		Bg: 0xfbfbfb, Fg: 0x2a2d31, Cursor: 0x3a3d42, Selection: 0xbcd6f7,
		ANSI: [16]uint32{
			0x2a2d31, 0xc2465a, 0x4e8e5f, 0xb07a1e,
			0x2e6fd0, 0x9050c8, 0x1e8c9c, 0x8a8d93,
			0x6e7178, 0xd9566b, 0x5ba671, 0xc89026,
			0x4a8fe0, 0xa56bd8, 0x2ba2b3, 0xb5b8be,
		},
	},
	{
		Name: "Solarized Dark", Dark: true,
		Bg: 0x002b36, Fg: 0x93a1a1, Cursor: 0x93a1a1, Selection: 0x0a4a5a,
		ANSI: [16]uint32{
			0x073642, 0xdc322f, 0x859900, 0xb58900,
			0x268bd2, 0xd33682, 0x2aa198, 0xeee8d5,
			0x002b36, 0xcb4b16, 0x586e75, 0x657b83,
			0x839496, 0x6c71c4, 0x93a1a1, 0xfdf6e3,
		},
	},
	{
		Name: "Solarized Light", Dark: false,
		Bg: 0xfdf6e3, Fg: 0x657b83, Cursor: 0x586e75, Selection: 0xd3d0c0,
		ANSI: [16]uint32{
			0x073642, 0xdc322f, 0x859900, 0xb58900,
			0x268bd2, 0xd33682, 0x2aa198, 0xeee8d5,
			0x002b36, 0xcb4b16, 0x586e75, 0x657b83,
			0x839496, 0x6c71c4, 0x93a1a1, 0xfdf6e3,
		},
	},
	{
		Name: "Nord", Dark: true,
		Bg: 0x2e3440, Fg: 0xd8dee9, Cursor: 0xd8dee9, Selection: 0x434c5e,
		ANSI: [16]uint32{
			0x3b4252, 0xbf616a, 0xa3be8c, 0xebcb8b,
			0x81a1c1, 0xb48ead, 0x88c0d0, 0xe5e9f0,
			0x4c566a, 0xbf616a, 0xa3be8c, 0xebcb8b,
			0x81a1c1, 0xb48ead, 0x8fbcbb, 0xeceff4,
		},
	},
	{
		Name: "Dracula", Dark: true,
		Bg: 0x282a36, Fg: 0xf8f8f2, Cursor: 0xf8f8f2, Selection: 0x44475a,
		ANSI: [16]uint32{
			0x21222c, 0xff5555, 0x50fa7b, 0xf1fa8c,
			0xbd93f9, 0xff79c6, 0x8be9fd, 0xf8f8f2,
			0x6272a4, 0xff6e6e, 0x69ff94, 0xffffa5,
			0xd6acff, 0xff92d0, 0xa4ffff, 0xffffff,
		},
	},
}

// termTheme picks the palette by name; "Auto" or "" follows the window's
// appearance.
func termTheme(name string, windowDark bool) TermTheme {
	if name == "" || name == "Auto" {
		if windowDark {
			return termThemes[0] // Ink
		}
		return termThemes[1] // Paper
	}
	for _, t := range termThemes {
		if t.Name == name {
			return t
		}
	}
	if windowDark {
		return termThemes[0]
	}
	return termThemes[1]
}

// isAutoTheme reports whether the chosen name follows the window's
// appearance rather than forcing one.
func isAutoTheme(name string) bool { return name == "" || name == "Auto" }

// uiThemeNames is the picker's labels.
func uiThemeNames() []string { return themeNames }

// dark reports whether the theme is dark, for tests and color choices.
func (t TermTheme) isDark() bool { return t.Dark }

// resolveTheme reads the window's appearance and the chosen name.
func resolveTheme(cx *core.Scope, chosen string) TermTheme {
	return termTheme(chosen, cx.Env().Dark())
}
