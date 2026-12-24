package main

// The bundled terminal font: JetBrains Mono, OFL, embedded so every
// platform draws the grid in the same monospace.

import (
	_ "embed"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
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
