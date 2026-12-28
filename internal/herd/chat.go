package herd

// The screen's text as conversation blocks: ANSI stripped, the markers a
// coding agent prints turned into messages the chat view can draw.

import (
	"regexp"
	"strconv"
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
	// Lang is a Code block's fence language, "go" in ```go.
	Lang string
	// Thought marks the agent's thinking (Claude Code's ✻ … lines), which
	// the chat folds apart from the reply.
	Thought bool
	// Failed marks a tool whose output says it failed (⚠ in the output,
	// or "No such file", "error:" on the first line).
	Failed bool
	// Elapsed is the seconds a "✳ Sautéed for 22s" or "Worked for 1m 3s"
	// summary line reports; 0 when the screen has none.
	Elapsed int
	// Spent is a usage footer's context share ("4% context").
	Spent int
	// Meta is a status or usage line the agent prints between turns
	// (model name, context usage, permission mode).
	Meta bool
}

// Parse turns a terminal's screen text into blocks.
func Parse(screen string) []Block {
	screen = stripANSI(screen)
	lines := strings.Split(screen, "\n")
	var blocks []Block
	var prose []string
	var fence []string
	inFence := false
	lang := ""
	prevBlank := true
	hookReport := false

	flushProse := func() {
		if len(prose) > 0 {
			blocks = append(blocks, Block{Kind: Prose, Text: strings.Join(prose, "\n")})
			prose = nil
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		wasBlank := prevBlank
		prevBlank = trimmed == ""
		switch {
		case strings.HasPrefix(trimmed, "```"):
			if inFence {
				inFence = false
				if len(fence) > 0 {
					blocks = append(blocks, Block{Kind: Code, Text: strings.Join(fence, "\n"), Copy: true, Lang: lang})
				}
				fence, lang = nil, ""
			} else {
				flushProse()
				inFence = true
				lang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			}
		case inFence:
			fence = append(fence, line)
		case strings.HasPrefix(trimmed, "❯") || strings.HasPrefix(trimmed, ">"):
			flushProse()
			if text := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(trimmed, "❯"), ">")); text != "" {
				blocks = append(blocks, Block{Kind: User, Text: text})
			}
		case isPromptBubble(line, wasBlank):
			// A TUI agent draws the prompt as a right-aligned bubble with
			// blank lines around it; the ❯ marker is the scrollback's.
			flushProse()
			blocks = append(blocks, Block{Kind: User, Text: strings.TrimSpace(trimmed)})
		case strings.HasPrefix(trimmed, "⏺"):
			flushProse()
			text := strings.TrimSpace(strings.TrimPrefix(trimmed, "⏺"))
			if isToolCall(text) {
				blocks = append(blocks, Block{Kind: Tool, Text: text})
			} else {
				// The agent's reply is also marked ⏺; its first line starts
				// the reply's prose, which the wrapped lines continue.
				prose = append(prose, text)
			}
		case hookReport && (strings.HasPrefix(strings.TrimSpace(trimmed), "⎿") || strings.HasPrefix(strings.TrimSpace(trimmed), "└")):
			// A line under the hook report: a failed one marks the turn.
			flushProse()
			if strings.Contains(trimmed, "failed") || strings.Contains(trimmed, "error") {
				blocks = append(blocks, Block{Kind: ToolOut, Lines: []string{strings.TrimSpace(trimmed)}, Failed: true, Meta: true})
			}
		case strings.HasPrefix(trimmed, "⎿"):
			flushProse()
			text := strings.TrimSpace(strings.TrimPrefix(trimmed, "⎿"))
			if n := len(blocks); n > 0 && blocks[n-1].Kind == ToolOut {
				blocks[n-1].Lines = append(blocks[n-1].Lines, text)
				blocks[n-1].Failed = blocks[n-1].Failed || strings.Contains(text, "⚠") || strings.Contains(text, "No such file")
			} else {
				b := Block{Kind: ToolOut, Lines: []string{text}, Copy: true}
				b.Failed = strings.Contains(text, "⚠") || strings.Contains(text, "No such file") || strings.HasPrefix(text, "Error:")
				blocks = append(blocks, b)
			}
		case isSummaryLine(trimmed) || isUsageLine(trimmed):
			// A turn's summary and the usage footer that follows it.
			flushProse()
			b := Block{Kind: Prose, Text: trimmed, Meta: true, Elapsed: elapsedOf(trimmed), Spent: spentOf(trimmed)}
			blocks = append(blocks, b)
		case strings.HasPrefix(trimmed, "✻"), strings.HasPrefix(trimmed, "✽"), strings.HasPrefix(trimmed, "·"):
			// Claude Code's thinking bullets.
			flushProse()
			text := strings.TrimSpace(strings.TrimLeft(trimmed, "✻✽· "))
			if n := len(blocks); n > 0 && blocks[n-1].Thought && blocks[n-1].Kind == Prose {
				blocks[n-1].Text += "\n" + text
			} else {
				blocks = append(blocks, Block{Kind: Prose, Text: text, Thought: true})
			}

			flushProse()
			blocks = append(blocks, Block{Kind: Prose, Text: trimmed, Meta: true, Elapsed: elapsedOf(trimmed)})

		case strings.HasPrefix(trimmed, "::"), strings.HasPrefix(trimmed, "∷"), strings.HasPrefix(trimmed, "  └"), strings.HasPrefix(trimmed, "└"):
			// ":: Ran 5 stop hooks" and its tree: a turn's hook report, which
			// the terminal prints after the reply; a failed one is worth a mark.
			flushProse()
			hookReport = true
		case isRule(trimmed):
			flushProse()
		case isModeLine(trimmed):
			flushProse()
			blocks = append(blocks, Block{Kind: Prose, Text: trimmed, Meta: true})
		case trimmed == "":
			flushProse()
			hookReport = false
		default:
			if hookReport && strings.HasPrefix(line, "    ") {
				// The hook report's detail line under its tree.
				continue
			}
			prose = append(prose, strings.TrimLeft(trimmed, " "))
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

// thoughtSummaryRe matches Claude Code's own fold row for a finished
// turn's work, "Thought for 18s, read 1 file, ran 3 shell commands".
var thoughtSummaryRe = regexp.MustCompile(`^Thought for \d+[smh][,\dsmh ]*(, (read|ran|edited|searched|list|listened) \d+ [a-z ]+)*`)

func isThoughtSummary(text string) bool { return thoughtSummaryRe.MatchString(strings.TrimSpace(text)) }

// toolCallRe matches a tool line, "Bash(go test ./...)", "Read(file)",
// "Update(file)" or "WebSearch(query)", as against the prose a reply
// starts with. A verb in CamelCase, then a parenthesised argument.
var toolCallRe = regexp.MustCompile(`^[A-Z][A-Za-z]+\(.*\)$`)

func isToolCall(text string) bool { return toolCallRe.MatchString(text) }

// isPromptBubble matches a prompt a TUI agent (Claude Code, Codex) draws
// without a marker: a short line pushed far right, after a blank line.
// The indent must be at least a third of the line's width and 12 columns,
// so a wrapped paragraph's last line does not pass.
func isPromptBubble(line string, prevBlank bool) bool {
	t := strings.TrimRight(line, " \t")
	if !prevBlank || t == "" {
		return false
	}
	indent := len(t) - len(strings.TrimLeft(t, " "))
	text := strings.TrimLeft(t, " ")
	if indent < 12 || indent*3 < len(t) || len([]rune(text)) > 120 || strings.HasPrefix(text, "/") {
		return false
	}
	return true
}

// isRule matches the line of box-drawing a Claude Code screen draws
// between turns.
func isRule(line string) bool {
	t := strings.TrimSpace(line)
	if len(t) < 8 {
		return false
	}
	for _, r := range t {
		if r != '─' && r != '━' && r != '-' {
			return false
		}
	}
	return true
}

// modeLineRe matches the permission-mode footer, "»» bypass permissions on".
var modeLineRe = regexp.MustCompile(`^(»»|››|>>|⏵⏵|▶▶)\s`)

func isModeLine(line string) bool { return modeLineRe.MatchString(strings.TrimSpace(line)) }

// isSummaryLine matches a turn's closing summary, "✳ Sautéed for 22s · done
// 3:37 PM" or "Worked for 1m 3s", which the terminal prints between turns.
func isSummaryLine(line string) bool {
	return summaryRe.MatchString(line)
}

var summaryRe = regexp.MustCompile(`^[✳✶✻∗*·]?\s*(Sautéed|Worked|Cooked|Baked|Simmer|Brewed) for \d+(s|m(\s?\d+s)?|h)`)

// elapsedOf reads the seconds a summary line reports.
func elapsedOf(line string) int {
	re := regexp.MustCompile(`for (?:(\d+)h\s*)?(?:(\d+)m\s*)?(?:(\d+)s)?`)
	m := re.FindStringSubmatch(line)
	if m == nil {
		return 0
	}
	h, mn, s := atoi(m[1]), atoi(m[2]), atoi(m[3])
	return h*3600 + mn*60 + s
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// usageRe matches a usage footer, "DeepSeek V4.1 Flash 1214 · routing group ·
// 4% context"; the percent is what the context holds.
var usageRe = regexp.MustCompile(`\b(\d{1,3})% context\b`)

func isUsageLine(line string) bool { return usageRe.MatchString(line) }

func spentOf(line string) int {
	m := usageRe.FindStringSubmatch(line)
	if m == nil {
		return 0
	}
	return atoi(m[1])
}

// Transcript is a terminal's screen as turns: each of the user's prompts
// with what the agent did about it, ending in its reply. The last turn may
// be the one in progress.
type Transcript struct {
	Turns []Turn
}

// Turn is one prompt and its response.
type Turn struct {
	Prompt string
	// Thought is the agent's thinking, folded on its own.
	Thought string
	// Steps are the intermediate prose and tool calls before the reply.
	Steps []Step
	// Final is the reply's Markdown, "" while the turn is in progress or
	// when the agent only ran tools.
	Final string
	// Elapsed is the seconds the summary line reports, 0 when none.
	Elapsed int
	// Spent is the context share a usage footer reports after the turn.
	Spent int
	// Done reports whether a summary line closed the turn.
	Done bool
	// Failed reports a tool that failed in the turn.
	Failed bool
}

// Step is intermediate work: prose between tools, or a tool call with its
// output.
type Step struct {
	Kind   Kind // Prose, Tool or Code
	Text   string
	Lang   string
	Output []string
	Failed bool
	Copy   bool
}

// Running reports whether the last turn is still in progress: the agent
// has not printed its summary yet and the screen ends without one.
func (t Transcript) Running() bool {
	if len(t.Turns) == 0 {
		return false
	}
	return !t.Turns[len(t.Turns)-1].Done
}

// ParseTranscript groups the screen's blocks into turns. A User block
// starts a turn; the prose after the last tool or thought is the reply,
// and a summary line closes the turn.
func ParseTranscript(screen string) Transcript {
	var tr Transcript
	var turn *Turn
	closed := false
	start := func(prompt string) {
		closed = false
		tr.Turns = append(tr.Turns, Turn{Prompt: prompt})
		turn = &tr.Turns[len(tr.Turns)-1]
	}
	for _, b := range Parse(screen) {
		if turn == nil && closed && b.Meta && b.Spent > 0 && len(tr.Turns) > 0 {
			// The usage footer after a closed turn is its turn's.
			tr.Turns[len(tr.Turns)-1].Spent = b.Spent
			continue
		}
		if b.Failed && b.Meta {
			// A hook that failed around the reply marks the turn it
			// belongs to: the open one, or the one just closed.
			if len(tr.Turns) > 0 {
				tr.Turns[len(tr.Turns)-1].Failed = true
			}
			continue
		}
		if turn == nil && b.Kind != User {
			// Outside a turn the lines are the terminal's own: the agent's
			// banner before the first prompt, hook reports and a usage
			// footer after a closed one. They stay out of the transcript.
			continue
		}
		if b.Kind == User {
			start(b.Text)
			continue
		}
		switch {
		case b.Thought:
			if turn.Thought != "" {
				turn.Thought += "\n"
			}
			turn.Thought += b.Text
			// A thought that has no tools after it is not a step.
		case b.Meta && b.Elapsed > 0:
			turn.Done = true
			turn.Elapsed = b.Elapsed
			turn = nil
			closed = true
		case b.Meta:
			turn.Spent = b.Spent
		case b.Kind == Prose && isThoughtSummary(b.Text):
			// "Thought for 18s, read 1 file, ran 3 shell commands": the
			// terminal's own fold row for the turn's work; the chat folds
			// the steps itself and draws nothing for it.
		case b.Kind == Prose:
			// Prose after the last tool is the reply; prose before a tool
			// is a step. Decided once the turn closes: keep it as a step
			// tentatively and move the trailing ones to Final below.
			turn.Steps = append(turn.Steps, Step{Kind: Prose, Text: b.Text})
		case b.Kind == Code:
			turn.Steps = append(turn.Steps, Step{Kind: Code, Text: b.Text, Lang: b.Lang, Copy: true})
		case b.Kind == Tool:
			turn.Steps = append(turn.Steps, Step{Kind: Tool, Text: b.Text})
		case b.Kind == ToolOut:
			if n := len(turn.Steps); n > 0 && turn.Steps[n-1].Kind == Tool {
				turn.Steps[n-1].Output = append(turn.Steps[n-1].Output, b.Lines...)
				turn.Steps[n-1].Copy = true
				if b.Failed {
					turn.Steps[n-1].Failed = true
					turn.Failed = true
				}
			} else {
				turn.Steps = append(turn.Steps, Step{Kind: ToolOut, Output: b.Lines, Copy: true, Failed: b.Failed})
			}
		}
	}
	for i := range tr.Turns {
		tt := &tr.Turns[i]
		// Trailing prose steps are the reply.
		last := -1
		for j, s := range tt.Steps {
			if s.Kind != Prose {
				last = j
			}
		}
		var reply []string
		for j, s := range tt.Steps {
			if j > last && s.Kind == Prose {
				reply = append(reply, s.Text)
			}
		}
		if len(reply) > 0 {
			tt.Steps = tt.Steps[:last+1]
			tt.Final = unwrapMarkdown(strings.Join(reply, "\n\n"))
		}
		// A turn with only prose and no tools has no steps: it is a reply.
		if last < 0 && tt.Final == "" && len(tt.Steps) > 0 {
			for _, s := range tt.Steps {
				if s.Kind == Prose {
					reply = append(reply, s.Text)
				}
			}
			tt.Steps = nil
			tt.Final = unwrapMarkdown(strings.Join(reply, "\n\n"))
		}
	}
	return tr
}

// unwrapMarkdown rejoins the lines a terminal hard-wrapped inside each
// paragraph of an agent's reply, so the Markdown view reflows them at its
// own width. A list item starts a new line, and a line ending in a
// sentence ends one too; a paragraph break (a blank line) is kept. Lines
// inside a fenced code block stay as they are.
func unwrapMarkdown(md string) string {
	lines := strings.Split(md, "\n")
	var out []string
	inFence := false
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], " ")
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			out = append(out, line)
			continue
		}
		if inFence || line == "" || isListItem(line) || isTableLine(line) || isHeading(line) {
			out = append(out, line)
			continue
		}
		if isLoneBullet(line) {
			// A TUI agent draws a list's bullet on a line of its own; the
			// text under it is the item.
			out = append(out, "\x00bullet")
			continue
		}
		if n := len(out); n > 0 && out[n-1] == "\x00bullet" {
			out[n-1] = "- " + strings.TrimLeft(line, " ")
			continue
		}

		// Join with the previous line when it continues this paragraph:
		// a prose line that did not end a sentence, or a list item's
		// continuation.
		if n := len(out); n > 0 {
			prev := out[n-1]
			if prev != "" && !isTableLine(prev) && !isHeading(prev) && (isListItem(prev) || !endsSentence(prev)) && !prevEndsListBlock(prev) {
				out[n-1] = prev + " " + line
				continue
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

var listItemRe = regexp.MustCompile(`^\s*([-*•–] |\d+\. |[a-z]\. |[A-Za-z]\. )`)
var tableLineRe = regexp.MustCompile(`^\s*\|.*\|\s*$|^\s*\|?\s*:?-{3,}`)
var headingRe = regexp.MustCompile(`^#{1,6} \S`)

func isListItem(line string) bool  { return listItemRe.MatchString(line) }
func isTableLine(line string) bool { return tableLineRe.MatchString(line) }
func isHeading(line string) bool   { return headingRe.MatchString(line) }

// isLoneBullet matches a list bullet a TUI agent drew on a line of its
// own, the item's text on the next.
func isLoneBullet(line string) bool {
	t := strings.TrimSpace(line)
	return t == "•" || t == "·" || t == "-" || t == "*"
}

// endsSentence reports whether a line ends a sentence or paragraph: a
// terminal punctuation, a colon before a list or code, or a closing
// bracket/quote after one.
func endsSentence(line string) bool {
	t := strings.TrimRight(line, " ")
	if t == "" {
		return true
	}
	last := t[len(t)-1]
	return strings.ContainsRune(".!?:;)", rune(last)) || strings.HasSuffix(t, "`") || strings.HasSuffix(t, "**")
}

// prevEndsListBlock reports whether prev is a list item whose text ended
// a sentence and the next line is not its continuation; the next line
// then starts its own item or paragraph.
func prevEndsListBlock(prev string) bool { return false }
