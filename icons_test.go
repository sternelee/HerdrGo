package main

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// The coding agents wear their own brand marks, as alma draws them.
func TestAgentBrandGlyphs(t *testing.T) {
	cases := map[string]*core.SVG{
		"claude":      glyphClaude,
		"claude-code": glyphClaude,
		"codex":       glyphCodex,
		"pi":          glyphPi,
		"opencode":    glyphOpenCode,
		"amp":         glyphAmp,
		"grok":        glyphGrok,
		"gemini":      glyphGemini,
	}
	for name, want := range cases {
		if got := programOf(name).Glyph(); got != want {
			t.Errorf("programOf(%q).Glyph() is not its brand mark", name)
		}
	}
}

// A hard-coded brand fill cannot be recoloured by core.Icon, and Claude's
// spark is the same orange as its tile: the glyph disappears into a solid
// square. Every mark must be painted by the tile's foreground instead.
func TestBrandGlyphsArePaintedByTheTile(t *testing.T) {
	for name, raw := range map[string]string{
		"claude": rawGlyphClaude, "pi": rawGlyphPi, "amp": rawGlyphAmp,
		"opencode": rawGlyphOpenCode, "grok": rawGlyphGrok,
		"gemini": rawGlyphGemini, "codex": rawGlyphCodex,
	} {
		if strings.Contains(raw, `fill="#`) {
			t.Errorf("%s glyph hard-codes a colour; it must fill currentColor", name)
		}
	}
}

// The glyph is drawn in TileFg over TileBg: same colour means an empty tile.
func TestAgentTilesHaveAContrastingGlyph(t *testing.T) {
	for name, p := range programs {
		if !p.Agent {
			continue
		}
		if p.TileBg == 0 {
			t.Errorf("%s has no tile colour", name)
		}
		if p.TileFg == p.TileBg {
			t.Errorf("%s tile foreground equals its background (%#x): the glyph is invisible", name, p.TileBg)
		}
	}
}

// herdr-core and npm report agents under names the table does not use
// verbatim; their terminals must still be agents with a real tile.
func TestAgentAliasesResolve(t *testing.T) {
	aliases := map[string]string{
		"claude-code": "claude", "gemini-cli": "gemini", "grok-build": "grok",
		"grok-cli": "grok", "open-code": "opencode", "qwen-code": "qwen",
		"antigravity-cli": "agy", "cursor-agent": "cursor", "github-copilot": "copilot",
		"kimi-cli": "kimi", "kiro-cli": "kiro", "omp": "pi",
	}
	for alias, want := range aliases {
		got := programOf(alias)
		if !got.Agent {
			t.Errorf("programOf(%q) is not an agent", alias)
		}
		if got.TileBg == 0 || got.TileFg == got.TileBg {
			t.Errorf("programOf(%q) has no visible tile: %#x/%#x", alias, got.TileBg, got.TileFg)
		}
		if got.Name != programs[want].Name {
			t.Errorf("programOf(%q).Name = %q, want the %s entry's %q", alias, got.Name, want, programs[want].Name)
		}
	}
}
