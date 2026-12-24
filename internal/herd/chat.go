package herd

// The screen's text as conversation blocks: ANSI stripped, the markers a
// coding agent prints turned into messages the chat view can draw.

import (
	"strings"
)

// Kind of a block: the user's line, the agent's prose, a tool call and
// its output, or a fenced code card.
type Kind int

const (
	User Kind = iota
	Prose
	Tool
	ToolOut
	Code
)

// Block is one piece of the transcript.
type Block struct {
	Kind  Kind
	Text  string // the body; Code keeps its fences, ToolOut its ⎿ lines
	Copy  bool   // a copy chip is worth showing (code and tool output)
	Lines []string
}

// Parse turns a terminal's screen text into blocks.
func Parse(screen string) []Block {
	screen = stripANSI(screen)
	lines := strings.Split(screen, "\n")
	var blocks []Block
	var prose []string
	var fence []string
	inFence := false

	flushProse := func() {
		if len(prose) > 0 {
			blocks = append(blocks, Block{Kind: Prose, Text: strings.Join(prose, "\n")})
			prose = nil
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		switch {
		case strings.HasPrefix(trimmed, "```"):
			if inFence {
				inFence = false
				if len(fence) > 0 {
					blocks = append(blocks, Block{Kind: Code, Text: strings.Join(fence, "\n"), Copy: true})
				}
				fence = nil
			} else {
				flushProse()
				inFence = true
			}
		case inFence:
			fence = append(fence, line)
		case strings.HasPrefix(trimmed, "❯") || strings.HasPrefix(trimmed, ">"):
			flushProse()
			blocks = append(blocks, Block{Kind: User, Text: strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(trimmed, "❯"), ">"))})
		case strings.HasPrefix(trimmed, "⏺"):
			flushProse()
			blocks = append(blocks, Block{Kind: Tool, Text: strings.TrimSpace(strings.TrimPrefix(trimmed, "⏺"))})
		case strings.HasPrefix(trimmed, "⎿"):
			flushProse()
			text := strings.TrimSpace(strings.TrimPrefix(trimmed, "⎿"))
			if n := len(blocks); n > 0 && blocks[n-1].Kind == ToolOut {
				blocks[n-1].Lines = append(blocks[n-1].Lines, text)
			} else {
				blocks = append(blocks, Block{Kind: ToolOut, Lines: []string{text}, Copy: true})
			}
		case trimmed == "":
			flushProse()
		default:
			prose = append(prose, trimmed)
		}
	}
	if inFence && len(fence) > 0 {
		blocks = append(blocks, Block{Kind: Code, Text: strings.Join(fence, "\n"), Copy: true})
	}
	flushProse()
	return blocks
}

// stripANSI removes escape sequences the way nanoherdr's chat.zig does
// well enough for a transcript: CSI, OSC and two-character escapes.
func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c != 0x1b {
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			break
		}
		switch s[i+1] {
		case '[': // CSI: skip to a final byte 0x40–0x7e
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j + 1
		case ']': // OSC: skip to BEL or ST
			j := i + 2
			for j < len(s) {
				if s[j] == 0x07 {
					j++
					break
				}
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
		case '(', ')': // a two-character escape with one more byte after
			i += 3
		default: // a two-character escape
			i += 2
		}
	}
	return b.String()
}
