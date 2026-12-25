package main

import (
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
