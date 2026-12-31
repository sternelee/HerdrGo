package main

// The app's chrome theme: Tern's paper-and-ink palette, mapped onto
// NSGo's palette roles so every ui component (sidebar, buttons, fields,
// tabs) draws in it.
//
// Tern's kit is a restrained warm-paper ladder: a sunken field, a page,
// a content surface under it, cards above, all barely apart, with ink
// text in four steps and hairlines (never filled borders) between them.
// The accent is a quiet blue used for small marks and the one primary
// action, never a row fill: a selected row is a neutral lifted plate.

import "github.com/nsgo-dev/nsgo/core"

func twHex(hex uint32, alpha float32) core.Color { return core.RGBA(hex, alpha) }

// ternPalette returns one appearance's palette. Dark is Tern's dark
// ladder: the surfaces get lighter as they rise, depth from lightness and
// hairlines, not glow.
func ternPalette(dark bool) core.Palette {
	var (
		page, surface, field, inset, raised uint32
		text, textMuted                     uint32
		accent, accentHover, accentPressed  uint32
		border, line, hover, pressed        core.Color
	)
	if dark {
		// Tern dark: #09090b page, #0f0f12 content, #17171a cards,
		// #1d1d20 raised, #232326 popovers.
		page, surface, field, inset, raised = 0x09090b, 0x17171a, 0x070709, 0x0f0f12, 0x232326
		text, textMuted = 0xededed, 0x8a8a92
		accent, accentHover, accentPressed = 0x5a8cff, 0x75a0ff, 0x4478e6
		border, line = twHex(0xffffff, 0.10), twHex(0xffffff, 0.07)
		hover, pressed = twHex(0xffffff, 0.06), twHex(0xffffff, 0.10)
	} else {
		// Tern light: #efefec page, #fbfbfa content, #f6f6f5 cards,
		// #ffffff lifted card, #ededeb sunken field.
		page, surface, field, inset, raised = 0xefefec, 0xfbfbfa, 0xededeb, 0xf6f6f5, 0xffffff
		text, textMuted = 0x1b1c20, 0x6a6c74
		accent, accentHover, accentPressed = 0x3d6fff, 0x2f60e6, 0x2552cc
		border, line = twHex(0x181a2c, 0.09), twHex(0x181a2c, 0.06)
		hover, pressed = twHex(0x181a2c, 0.06), twHex(0x181a2c, 0.10)
	}

	p := core.Palette{
		Background:     core.RGB(page),
		Surface:        core.RGB(surface),
		SurfaceHover:   hover,
		SurfacePressed: pressed,
		Border:         border,
		Text:           core.RGB(text),
		TextMuted:      core.RGB(textMuted),
		Accent:         core.RGB(accent),
		AccentHover:    core.RGB(accentHover),
		AccentPressed:  core.RGB(accentPressed),
		AccentText:     core.RGB(0xffffff),
		Selection:      twHex(accent, 0.22),
		Focus:          twHex(accent, 0.55),
	}
	p.Colors = map[string]core.Color{
		// Surfaces below and above the page.
		"inset":  core.RGB(inset),
		"raised": core.RGB(raised),
		"field":  core.RGB(field),
		// A field's rim is a hairline, and the same wash the ladder uses.
		"fieldBorder": border,
		"line":        line,
		"faint":       twHex(text, 0.38),
		"accentFill":  core.RGB(accent),
		"light":       core.RGB(text),
		"onLight":     core.RGB(page),
		"track":       twHex(text, 0.22),
		"knob":        core.RGB(raised),
		"code":        core.RGB(text),
	}
	// Status hues: quiet, readable on the paper; Tern's ok/warn/bad inks.
	if dark {
		p.Success = core.RGB(0x3ecf8e)
		p.Warning = core.RGB(0xf5a524)
		p.Danger = core.RGB(0xff7b7f)
	} else {
		p.Success = core.RGB(0x15784b)
		p.Warning = core.RGB(0x9a5a00)
		p.Danger = core.RGB(0xc4262e)
	}
	p.Colors["info"] = p.Accent
	p.Colors["down"] = p.Danger
	return p
}

// appTheme is the theme the app sets at its root: Tern's paper palette in
// both appearances, with NSGo's controls and cards at its radius.
func appTheme() *core.Theme {
	return &core.Theme{
		Light:  ternPalette(false),
		Dark:   ternPalette(true),
		Radius: 8,
	}
}
