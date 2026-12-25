package main

// The bundled terminal font: JetBrains Mono, OFL, embedded so every
// platform draws the grid in the same monospace.

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

//go:embed assets/fonts/JetBrainsMono-Regular.ttf
var fontRegular []byte

//go:embed assets/fonts/JetBrainsMono-Bold.ttf
var fontBold []byte

//go:embed assets/fonts/JetBrainsMono-Italic.ttf
var fontItalic []byte

//go:embed assets/fonts/JetBrainsMono-BoldItalic.ttf
var fontBoldItalic []byte

var (
	fontOnce   sync.Once
	fontFamily string
)

// registerFonts embeds the terminal font once and returns the family
// name NSGo knows it by (empty when registration failed, so callers fall
// back to a system monospace).
func registerFonts(cx *core.Scope) string {
	fontOnce.Do(func() {
		for _, data := range [][]byte{fontRegular, fontBold, fontItalic, fontBoldItalic} {
			if families, err := cx.RegisterFont(data); err == nil && len(families) > 0 {
				if fontFamily == "" {
					fontFamily = families[0]
				}
			}
		}
	})
	return fontFamily
}

// builtinFont is the bundled terminal font's family name, or its usual name
// before registration has succeeded.
func builtinFont(cx *core.Scope) string {
	if f := registerFonts(cx); f != "" {
		return f
	}
	return "JetBrains Mono"
}

// fontOptions lists the selectable font families: the bundled JetBrains
// Mono first, the system default (an empty FontFamily) second, then the
// installed monospace families.
func fontOptions(cx *core.Scope) []ui.Option[string] {
	builtin := builtinFont(cx)
	opts := []ui.Option[string]{
		{Value: builtin, Label: "JetBrains Mono"},
		{Value: "", Label: "System Default"},
	}
	for _, name := range systemMonoFonts() {
		if name == builtin {
			continue
		}
		opts = append(opts, ui.Option[string]{Value: name, Label: name})
	}
	return opts
}

var (
	monoFontsOnce sync.Once
	monoFonts     []string
)

// systemMonoFonts is the host's installed monospace families, queried once.
func systemMonoFonts() []string {
	monoFontsOnce.Do(func() {
		for _, f := range core.SystemFonts() {
			name := strings.TrimSpace(f.Name)
			if f.Monospace && name != "" {
				monoFonts = append(monoFonts, name)
			}
		}
	})
	return monoFonts
}
