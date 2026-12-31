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
	// Choice is a dialog a TUI agent puts up and waits on: a numbered
	// or bulleted list with one row highlighted ("❯"), closed by a key
	// hint ("enter to confirm · esc to cancel"). Its rows are Options,
	// the highlighted one Selected, and the lines above them Prompt.
	Choice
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
	// Idle marks the agent's empty input box ("❯" on a line of its own),
	// which a TUI agent draws once it has answered and waits again.
	Idle bool
	// Status marks an agent's status line under a turn, such as codex's
	// "■ Conversation interrupted": the turn's closing footer.
	Status bool
	// Offset is the byte index of this block's first line in the screen
	// Parse was given (after the ANSI was stripped). The transcript's
	// incremental parse uses a User block's offset to resume from the
	// prompt of the turn still open.
	Offset int
	// Prompt, Options, Selected, Numbered and More describe a Choice:
	// the lines introducing it, its rows as the agent printed them (the
	// numbers off a numbered list), the highlighted row's index, whether
	// the rows carried "1." numbers in order (a number key picks one),
	// and the count the list scrolls past ("↓ 37 more"), 0 when it shows
	// them all.
	Prompt   []string
	Options  []string
	Selected int
	Numbered bool
	More     int
	// Widget is a sub-control under the list that the arrow keys change
	// ("● High effort (default) ←/→ to adjust"), "" when there is none.
	Widget string
	// Numbers is the number each numbered row carried, 0 for an
	// unnumbered one; a number key picks that row when it is 1–9.
	Numbers []int
}

// Parse turns a terminal's screen text into blocks.
func Parse(screen string) []Block {
	screen = stripANSI(screen)
	lines := strings.Split(screen, "\n")
	offsets := make([]int, len(lines))
	off := 0
	for i, l := range lines {
		offsets[i] = off
		off += len(l) + 1
	}
	var blocks []Block
	var prose []string
	var fence []string
	inFence := false
	lang := ""
	prevBlank := true
	hookReport := false
	inNotice := false

	// proseFrom is the screen offset of the prose being gathered, which
	// a dialog found at its end uses to cut the blocks it replaces.
	proseFrom := 0
	flushProse := func() {
		if len(prose) > 0 {
			blocks = append(blocks, Block{Kind: Prose, Text: strings.Join(prose, "\n"), Offset: proseFrom})
			prose = nil
		}
	}
	for li, line := range lines {
		lineOffset := offsets[li]
		_ = lineOffset
		trimmed := strings.TrimRight(line, " \t")
		// TUI agents indent their markers by a column (pi's " ❯", " ●",
		// "   └"); the marker is what starts the line once the screen's
		// own left margin is taken off.
		lead := strings.TrimLeft(trimmed, " ")
		wasBlank := prevBlank
		prevBlank = trimmed == ""
		switch {
		case inNotice:
			// The package-updates notice a TUI agent draws between two
			// rules is the agent's own, not the conversation's.
			if isRule(lead) {
				inNotice = false
			}
		case strings.HasPrefix(lead, "```"):
			if inFence {
				inFence = false
				if len(fence) > 0 {
					blocks = append(blocks, Block{Kind: Code, Text: strings.Join(fence, "\n"), Copy: true, Lang: lang})
				}
				fence, lang = nil, ""
			} else {
				flushProse()
				inFence = true
				lang = strings.TrimSpace(strings.TrimPrefix(lead, "```"))
			}
		case inFence:
			fence = append(fence, line)
		case isRule(lead):
			flushProse()
		case isChoiceHint(lead):
			// The key hint under a dialog: the rows above it (and the
			// lines introducing them) are a Choice the agent waits on,
			// replacing the prose they were parsed as so far. The hint
			// is checked before the user marker: a "❯" row is a row.
			flushProse()
			b, span := choiceFrom(lines, li)
			first := offsets[li-span]
			for len(blocks) > 0 && blocks[len(blocks)-1].Offset >= first &&
				(blocks[len(blocks)-1].Kind == Prose || blocks[len(blocks)-1].Kind == User && !blocks[len(blocks)-1].Idle) {
				blocks = blocks[:len(blocks)-1]
			}
			b.Offset = first
			blocks = append(blocks, b)
		case strings.HasPrefix(lead, "Package Updates Available"):
			flushProse()
			inNotice = true
		case isUserMarker(lead) && isInputBox(lead):
			// The agent's input box waiting for the next prompt: codex's
			// "› Ask Codex to do anything", Claude Code's and pi's bare "❯".
			flushProse()
			blocks = append(blocks, Block{Kind: User, Idle: true, Offset: lineOffset})
		case isUserMarker(lead):
			flushProse()
			if text := userText(lead); text != "" {
				blocks = append(blocks, Block{Kind: User, Text: text, Offset: lineOffset})
			} else {
				blocks = append(blocks, Block{Kind: User, Idle: true, Offset: lineOffset})
			}
		case strings.HasPrefix(lead, "■"):
			// codex's status line after a turn: "Conversation interrupted"
			// or an error. It belongs to the turn just above, as a footer.
			flushProse()
			text := strings.TrimSpace(strings.TrimLeft(lead, "■ "))
			b := Block{Kind: Prose, Text: text, Meta: true, Status: true}
			b.Failed = strings.Contains(strings.ToLower(text), "interrupted") || strings.Contains(strings.ToLower(text), "error") || strings.Contains(strings.ToLower(text), "went wrong")
			blocks = append(blocks, b)
		case isPromptBubble(line, wasBlank):
			// A TUI agent draws the prompt as a right-aligned bubble with
			// blank lines around it; the ❯ marker is the scrollback's.
			flushProse()
			blocks = append(blocks, Block{Kind: User, Text: strings.TrimSpace(trimmed)})
		case strings.HasPrefix(lead, "⏺") || strings.HasPrefix(lead, "●") || strings.HasPrefix(lead, "•"):
			flushProse()
			text := strings.TrimSpace(strings.TrimLeft(lead, "⏺●• "))
			if isSpinner(lead) {
				// codex's working line, "• Working (1s)".
			} else if isToolCall(text) {
				text = toolLabel(text)
				blocks = append(blocks, Block{Kind: Tool, Text: text})
			} else {
				// The agent's reply carries the same bullet as its tools;
				// its first line starts the reply's prose, which the
				// wrapped lines continue.
				if len(prose) == 0 {
					proseFrom = lineOffset
				}
				prose = append(prose, text)
			}
		case strings.HasPrefix(lead, "∴"):
			// pi's reasoning line, "∴ Thinking: ...".
			flushProse()
			text := strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(lead, "∴"), " "))
			if n := len(blocks); n > 0 && blocks[n-1].Thought && blocks[n-1].Kind == Prose {
				blocks[n-1].Text += "\n" + text
			} else {
				blocks = append(blocks, Block{Kind: Prose, Text: text, Thought: true})
			}
		case isSummaryLine(lead) || isUsageLine(lead):
			// A turn's summary and the usage footer that follows it.
			flushProse()
			b := Block{Kind: Prose, Text: strings.TrimSpace(lead), Meta: true, Elapsed: elapsedOf(lead), Spent: spentOf(lead)}
			blocks = append(blocks, b)
		case isSpinner(lead):
			// The agent's working line, "✻ Debugging… (thinking · ↓ 3
			// tokens · 13s)": not part of the conversation.
			flushProse()
		case strings.HasPrefix(lead, "✻"), strings.HasPrefix(lead, "✽"), strings.HasPrefix(lead, "✳"), strings.HasPrefix(lead, "✶"), strings.HasPrefix(lead, "✢"), strings.HasPrefix(lead, "·"):
			// Claude Code's thinking bullets.
			flushProse()
			text := strings.TrimSpace(strings.TrimLeft(lead, "✻✽✳✶✢· "))
			if n := len(blocks); n > 0 && blocks[n-1].Thought && blocks[n-1].Kind == Prose {
				blocks[n-1].Text += "\n" + text
			} else {
				blocks = append(blocks, Block{Kind: Prose, Text: text, Thought: true})
			}
		case hookReport && (strings.HasPrefix(lead, "⎿") || strings.HasPrefix(lead, "└")):
			// A line under the hook report: a failed one marks the turn.
			flushProse()
			if strings.Contains(trimmed, "failed") || strings.Contains(trimmed, "error") {
				blocks = append(blocks, Block{Kind: ToolOut, Lines: []string{strings.TrimSpace(lead)}, Failed: true, Meta: true})
			}
		case strings.HasPrefix(lead, "⎿") || strings.HasPrefix(lead, "└"):
			flushProse()
			text := strings.TrimSpace(strings.TrimLeft(lead, "⎿└ "))
			text = strings.TrimSuffix(text, " (ctrl+o to toggle)")
			b := Block{Kind: ToolOut, Lines: []string{text}, Copy: true}
			if strings.Contains(text, "⚠") || strings.Contains(text, "No such file") || strings.HasPrefix(text, "Error:") {
				b.Failed = true
			}
			if n := len(blocks); n > 0 && blocks[n-1].Kind == ToolOut {
				blocks[n-1].Lines = append(blocks[n-1].Lines, text)
				blocks[n-1].Failed = blocks[n-1].Failed || b.Failed
			} else {
				blocks = append(blocks, b)
			}
		case strings.HasPrefix(lead, "::"), strings.HasPrefix(lead, "∷"):
			// ":: Ran 5 stop hooks" and its tree: a turn's hook report, which
			// the terminal prints after the reply; a failed one is worth a mark.
			flushProse()
			hookReport = true
		case isModeLine(lead):
			flushProse()
			blocks = append(blocks, Block{Kind: Prose, Text: strings.TrimSpace(lead), Meta: true})
		case trimmed == "":
			flushProse()
			hookReport = false
		default:
			if hookReport && strings.HasPrefix(line, "    ") {
				// The hook report's detail line under its tree.
				continue
			}
			if len(prose) == 0 {
				proseFrom = lineOffset
			}
			prose = append(prose, strings.TrimLeft(trimmed, " "))
		}
	}
	if inFence && len(fence) > 0 {
		blocks = append(blocks, Block{Kind: Code, Text: strings.Join(fence, "\n"), Copy: true, Lang: lang})
	}
	flushProse()
	return blocks
}

// choiceHintPartRe matches one key hint of the "·"-joined line a TUI
// agent prints under a dialog it waits on: "enter to confirm · esc to
// cancel", "↓ to navigate · enter to save · esc to cancel", "↑/↓ to
// navigate · space to toggle · / to search · esc to close".
var choiceHintPartRe = regexp.MustCompile(`^(?:[↑↓←→](?:/?[↑↓←→])*\s*(?:to )?(?:navigate|adjust|switch tabs?|move|cycle)(?: tabs?)?|enter to (?:confirm|save|select|submit|apply|continue|accept|open)|(?:esc|escape) to (?:cancel|close|go back|reject|interrupt|exit)|(?:space|tab|/[a-z]?|[a-z]) to (?:toggle|search|adjust|switch tabs?|edit|select|filter|clear|expand|collapse)|[a-z]+ to [a-z ]+)$`)

// choiceWidgetRe matches a sub-control a dialog prints under its list
// and above its key hint: Claude Code's "● High effort (default) ←/→ to
// adjust", which ←/→ change while ↑/↓ move in the list.
var choiceWidgetRe = regexp.MustCompile(`^[●•○]\s+.*←/→`)

// isChoiceHint reports whether a line is the key hint under a dialog: a
// short line of two or more "·"-joined key hints, one of which is the
// escape or the enter.
func isChoiceHint(lead string) bool {
	if len(lead) > 100 || !strings.Contains(lead, "·") {
		return false
	}
	parts := strings.Split(lead, "·")
	if len(parts) < 2 {
		return false
	}
	hasEscOrEnter := false
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if !choiceHintPartRe.MatchString(p) {
			return false
		}
		if strings.HasPrefix(p, "esc ") || strings.HasPrefix(p, "escape ") || strings.HasPrefix(p, "enter ") {
			hasEscOrEnter = true
		}
	}
	return hasEscOrEnter
}

// choiceRowRe matches the highlighted row of a dialog's list: "❯ Label",
// "❯ 8. Label ✔". Captures the row without the marker.
var choiceRowRe = regexp.MustCompile(`^❯\s+(.+)$`)

// choiceMoreRe matches the scroll count under a list: "↓ 37 more".
var choiceMoreRe = regexp.MustCompile(`^↓\s*(\d+) more`)

// numberedRowRe matches a numbered row: "8. Label".
var numberedRowRe = regexp.MustCompile(`^(\d+)\.\s+(\S.*)$`)

// padRe matches a label and a value pushed right by four or more spaces.
var padRe = regexp.MustCompile(`\S\s{4,}\S`)

// isChoiceRow reports whether a line is the highlighted row of a dialog.
func isChoiceRow(line string) (text string, ok bool) {
	m := choiceRowRe.FindStringSubmatch(strings.TrimLeft(line, " "))
	if m == nil {
		return "", false
	}
	return strings.TrimSpace(m[1]), true
}

// choiceFrom reads a dialog out of the screen's lines, ending at the key
// hint at index hi. The rows are the highlighted "❯" row, the rows under
// it (past blank lines and a "↓ 37 more" scroll count), and the rows
// above it that look like rows; the lines above them, back to a rule, a
// blank run or the user's marker, are the introduction. A hint with no
// highlighted row above it is a dialog whose rows scrolled off (or a
// single input): its Prompt is the lines above and it has no Options.
//
// It returns the block and the number of screen lines it spans above
// the hint, which the caller uses to cut the blocks those lines were
// parsed into.
func choiceFrom(lines []string, hi int) (Block, int) {
	b := Block{Kind: Choice, Selected: -1, Text: strings.TrimLeft(lines[hi], " ")}
	k := hi
	// Up from the hint, past blank lines, a "←/→ to adjust" sub-control
	// and the "↓ 37 more" scroll count, to the last row.
	for k > 0 {
		t := strings.TrimLeft(lines[k-1], " ")
		switch {
		case strings.TrimSpace(t) == "":
			k--
		case choiceWidgetRe.MatchString(t):
			b.Widget = t
			k--
		case choiceMoreRe.MatchString(t):
			m := choiceMoreRe.FindStringSubmatch(t)
			b.More = atoi(m[1])
			k--
		default:
			goto rows
		}
	}
rows:
	// The rows under the highlighted one, up to it.
	var below []string
	for k > 0 {
		t := strings.TrimLeft(lines[k-1], " ")
		if t == "" {
			break
		}
		if text, ok := isChoiceRow(lines[k-1]); ok {
			b.Options = append([]string{text}, b.Options...)
			b.Selected = 0
			k--
			break
		}
		below = append([]string{t}, below...)
		k--
	}
	if b.Selected < 0 {
		b.Prompt = nonBlank(lines[:hi])
		b.Options = below
		b.Selected = 0
		return b, hi
	}
	b.Options = append(b.Options, below...)
	// Rows above the highlighted one, back to a blank line.
	var above []string
	for k > 0 {
		t := strings.TrimLeft(lines[k-1], " ")
		if t == "" || !rowLooksLikeRow(t) {
			break
		}
		above = append([]string{t}, above...)
		k--
	}
	b.Options = append(above, b.Options...)
	b.Selected = len(above)
	if b.Numbered = choiceRowsNumbered(b.Options); b.Numbered {
		b.Numbers = choiceNumbers(b.Options)
		b.Options = choiceStripNumbers(b.Options)
	}
	// The introduction: the lines above the rows, back to a rule, a run
	// of two blank lines, the user's marker or a summary line.
	end := k
	for k > 0 {
		t := strings.TrimSpace(lines[k-1])
		if t == "" {
			if k > 1 && strings.TrimSpace(lines[k-2]) == "" {
				break
			}
			k--
			continue
		}
		if isRule(t) || isUserMarker(t) || isSummaryLine(t) || isModeLine(t) {
			break
		}
		k--
	}
	b.Prompt = nonBlank(lines[k:end])
	return b, hi - k
}

// rowLooksLikeRow reports whether a line above a dialog's highlighted row
// is one of its rows: a numbered one, or a settings row "Name   value"
// with its value pushed right, or one ending in "›" or "✔".
func rowLooksLikeRow(t string) bool {
	if numberedRowRe.MatchString(t) {
		return true
	}
	if strings.HasSuffix(t, "›") || strings.HasSuffix(t, "✔") {
		return true
	}
	return padRe.MatchString(t)
}

// choiceStripNumbers takes "N. " off each numbered row.
func choiceStripNumbers(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		m := numberedRowRe.FindStringSubmatch(strings.TrimLeft(r, " "))
		if m != nil {
			out[i] = m[2]
		} else {
			out[i] = r
		}
	}
	return out
}

// choiceRowsNumbered reports whether every row carries a "N." number (a
// number key then picks one). The numbers need not run 1..N: a list
// that scrolls shows a window of a longer one, "1. 2. 3. ❯ 8. 9.".
func choiceRowsNumbered(rows []string) bool {
	if len(rows) == 0 {
		return false
	}
	for _, r := range rows {
		if !numberedRowRe.MatchString(strings.TrimLeft(r, " ")) {
			return false
		}
	}
	return true
}

// choiceNumbers gives the number each numbered row carried, in order.
func choiceNumbers(rows []string) []int {
	out := make([]int, len(rows))
	for i, r := range rows {
		m := numberedRowRe.FindStringSubmatch(strings.TrimLeft(r, " "))
		if m != nil {
			out[i] = atoi(m[1])
		}
	}
	return out
}

// nonBlank is the lines trimmed and without the blank ones.
func nonBlank(lines []string) []string {
	var out []string
	for _, l := range lines {
		if t := strings.TrimLeft(l, " "); strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	return out
}

// choiceStep is a Choice block as a Step.
func choiceStep(b *Block) *Step {
	s := &Step{Kind: Choice, Text: b.Text, Prompt: b.Prompt, Options: b.Options, Selected: b.Selected,
		Numbers: b.Numbers, More: b.More, Widget: b.Widget}
	if s.Selected < 0 || s.Selected >= len(s.Options) {
		s.Selected = 0
	}
	return s
}

// isUserMarker reports whether a line starts with a prompt marker: Claude
// Code's and pi's "❯", codex's "›", or a "> " line.
func isUserMarker(lead string) bool {
	return strings.HasPrefix(lead, "❯") || strings.HasPrefix(lead, "›") ||
		(strings.HasPrefix(lead, "> ") && !strings.HasPrefix(lead, ">>>"))
}

// inputBoxRe matches an agent's input box placeholder: codex's "› Ask
// Codex to do anything". A bare marker is an input box too.
var inputBoxRe = regexp.MustCompile(`^(❯|›)\s*(Ask .* to do|Ask .* anything|Message .*|What.*\?)?$`)

func isInputBox(lead string) bool { return inputBoxRe.MatchString(lead) }

// userText is what a prompt line says after its marker.
func userText(lead string) string {
	for _, m := range []string{"❯", "›", ">"} {
		if strings.HasPrefix(lead, m) {
			return strings.TrimSpace(strings.TrimPrefix(lead, m))
		}
	}
	return strings.TrimSpace(lead)
}

// isToolCall reports whether the text after an agent's bullet is a tool
// call rather than the reply: "Bash(go test ./...)", "Read(file)" (Claude
// Code) or "Bash Echo hello" (pi). A pi reply starts with a sentence, not
// one of the tools' names.
func isToolCall(text string) bool {
	if parenToolRe.MatchString(text) {
		return true
	}
	verb, rest, ok := strings.Cut(text, " ")
	if !ok || rest == "" {
		return false
	}
	_, isVerb := toolVerbs[strings.TrimRight(verb, "(\"")]
	return isVerb
}

var parenToolRe = regexp.MustCompile(`^[A-Z][A-Za-z]+\(.*\)$`)

var toolVerbs = map[string]bool{
	"Bash": true, "Shell": true, "Exec": true, "Run": true, "Command": true,
	"Read": true, "Write": true, "Edit": true, "MultiEdit": true, "Update": true,
	"Delete": true, "Remove": true, "Grep": true, "Glob": true, "Search": true,
	"Find": true, "List": true, "LS": true, "WebFetch": true, "WebSearch": true,
	"Fetch": true, "Task": true, "TodoWrite": true, "TodoRead": true, "NotebookEdit": true,
	"Patch": true, "ApplyPatch": true, "Think": true, "Agents": true,
}

// isSpinner matches a TUI agent's working line: a spinner glyph and a
// word ending in an ellipsis, or codex's "• Working (1s)".
var spinnerRe = regexp.MustCompile(`^[✻✽✳✶✢·✢✣✤✦✧★☆•]?\s*\S+…(?:\s*\(.*\))?$`)
var workingRe = regexp.MustCompile(`^[•●⏺]?\s*\w+ing\b.*\(\s*\d+(?:\.\d+)?[smh]`)

func isSpinner(lead string) bool {
	if strings.HasPrefix(lead, "✻") || strings.HasPrefix(lead, "✽") ||
		strings.HasPrefix(lead, "✳") || strings.HasPrefix(lead, "✶") ||
		strings.HasPrefix(lead, "✢") || strings.HasPrefix(lead, "·") {
		return true
	}
	if workingRe.MatchString(lead) {
		return true
	}
	return spinnerRe.MatchString(lead) && strings.Contains(lead, "…")
}

// toolLabel tidies a tool call's line: a TUI agent pads it and prints its
// duration at the right edge ("Bash Echo hello            <1s").
func toolLabel(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	return toolTimeRe.ReplaceAllString(text, "")
}

var toolTimeRe = regexp.MustCompile(`\s+<?\d+(?:\.\d+)?s$`)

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

// isRule matches the line of box-drawing a TUI agent draws between turns
// and panels.
func isRule(line string) bool {
	t := strings.TrimSpace(line)
	if len(t) < 8 {
		return false
	}
	for _, r := range t {
		switch r {
		case '─', '━', '-', '═', '▔', '▁', '▄', '▀', '▂', '▃', '▅', '▆', '▇', '█', '░', '▒', '▓', '╌', '┄', '┈':
		default:
			return false
		}
	}
	return true
}

// modeLineRe matches the permission-mode footer, "»» bypass permissions on"
// or pi's "⏵⏵ bypass permissions on".
var modeLineRe = regexp.MustCompile(`^(»»|››|>>|⏵⏵|▶▶)\s`)

func isModeLine(line string) bool { return modeLineRe.MatchString(strings.TrimSpace(line)) }

// summaryRe matches the line that closes a turn: Claude Code's
// "✳ Sautéed for 22s · done 3:37 PM" or pi's "✻ Turn took 14s (Total
// time 14s · 1 turn)".
var summaryRe = regexp.MustCompile(`^[✳✶✻∗*·]?\s*(Sautéed|Worked|Cooked|Baked|Simmer|Brewed) for \d+(s|m(\s?\d+s)?|h)|^[✳✶✻∗*·]?\s*Turn took \d+(s|m(\s?\d+s)?|h)`)

func isSummaryLine(line string) bool { return summaryRe.MatchString(strings.TrimSpace(line)) }

// elapsedOf reads the seconds a summary line reports.
func elapsedOf(line string) int {
	re := regexp.MustCompile(`(?:for|took)\s+(?:(\d+)h\s*)?(?:(\d+)m\s*)?(?:(\d+)s)?`)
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

// usageRe matches a usage footer: Claude Code's "4% context", pi's
// "↑46k ↓4 $0.036 4% ..." and "clm 22.2k / 1.05m · r0 ...".
var usageRe = regexp.MustCompile(`\b(\d{1,3})% context\b`)

func isUsageLine(line string) bool {
	t := strings.TrimSpace(line)
	if usageRe.MatchString(t) {
		return true
	}
	return strings.HasPrefix(t, "↑") || strings.HasPrefix(t, "clm ")
}

func spentOf(line string) int {
	m := usageRe.FindStringSubmatch(line)
	if m == nil {
		return 0
	}
	return atoi(m[1])
}

// thoughtSummaryRe matches Claude Code's own fold row for a finished
// turn's work, "Thought for 18s, read 1 file, ran 3 shell commands".
var thoughtSummaryRe = regexp.MustCompile(`^Thought for \d+[smh][,\dsmh ]*(, (read|ran|edited|searched|list|listened) \d+ [a-z ]+)*`)

func isThoughtSummary(text string) bool { return thoughtSummaryRe.MatchString(strings.TrimSpace(text)) }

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

// Transcript is a terminal's screen as turns: each of the user's prompts
// with what the agent did about it, ending in its reply. The last turn may
// be the one in progress.
type Transcript struct {
	Turns []Turn
	// Source is the screen text it was parsed from, for a cache keyed on
	// the text; ParseTranscript itself leaves it empty.
	Source string
	// OpenTurn is the index of the last turn in Turns, and OpenOffset the
	// byte index in the parsed screen of the prompt line that started it.
	// An incremental parse of a screen that grew at its end re-parses from
	// that prompt and keeps the turns before it. A transcript parsed from
	// a whole screen always has these set for its last turn.
	OpenTurn   int
	OpenOffset int
	// Pending is a dialog the agent waits on at the screen's end with no
	// turn open under it (Claude Code's /model picker, its folder-trust
	// prompt): nil when the screen ends in the input box. The chat draws
	// it where the reply would go, with its rows as buttons, and the
	// agent is not Running while it is up.
	Pending *Step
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
	// Interrupted marks a turn the user cut short (codex's "Conversation
	// interrupted"), as against one where a tool or hook failed.
	Interrupted bool
	// Choice is a dialog the agent put up in the turn and still waits
	// on (a permission prompt, a picker): the turn is open until it is
	// answered. The chat draws its rows as buttons.
	Choice *Step
}

// Step is intermediate work: prose between tools, or a tool call with its
// output.
type Step struct {
	Kind   Kind // Prose, Tool, Code or Choice
	Text   string
	Lang   string
	Output []string
	Failed bool
	Copy   bool
	// Prompt, Options, Selected, Numbers, More and Widget are a Choice
	// step's dialog: the lines introducing it, its rows, the highlighted
	// row, the number each row carried (0 for none), the rows it scrolls
	// past and the "←/→ to adjust" control under it.
	Prompt   []string
	Options  []string
	Selected int
	Numbers  []int
	More     int
	Widget   string
}

// Numbered reports whether a choice's rows can be picked by number.
func (s *Step) Numbered() bool {
	for _, n := range s.Numbers {
		if n == 0 {
			return false
		}
	}
	return len(s.Numbers) > 0
}

// Running reports whether the last turn is still in progress: the agent
// has printed neither a summary line nor its empty input box since the
// last prompt. A TUI agent that is waiting for the next prompt always
// draws the input box at the end of the screen, so a turn that ends
// without one is still being worked on.
func (t Transcript) Running() bool {
	if t.Waiting() {
		// A dialog is up: the agent waits on keys, not on work.
		return false
	}
	if len(t.Turns) == 0 {
		return false
	}
	return !t.Turns[len(t.Turns)-1].Done
}

// Waiting reports whether the agent is on a dialog the user must answer
// with keys: a pending one at the screen's end, or one in the open turn.
func (t Transcript) Waiting() bool {
	if t.Pending != nil {
		return true
	}
	if len(t.Turns) == 0 {
		return false
	}
	last := t.Turns[len(t.Turns)-1]
	return !last.Done && last.Choice != nil
}

// ParseTranscript groups the screen's blocks into turns. A User block
// starts a turn; the prose after the last tool or thought is the reply,
// and a summary line closes the turn.
func ParseTranscript(screen string) Transcript {
	return parseTranscript(screen)
}

// ParseTranscriptIncremental parses a screen that has grown since prev
// was parsed: the new screen must start with prev.Source. The turns that
// were already closed at the old screen's end are kept; only the last
// turn, which may still be growing, is re-parsed from the prompt line
// that started it. If the new screen does not start with the old one
// (the core's buffer wrapped, or the agent redrew its history), the whole
// screen is parsed again.
//
// A terminal's screen grows at its end as the agent writes, so during a
// long turn a poll re-parses only that turn instead of the whole screen.
func ParseTranscriptIncremental(prev Transcript, new string) Transcript {
	if prev.Source == "" || len(prev.Turns) == 0 || !strings.HasPrefix(new, prev.Source) || prev.OpenOffset <= 0 || prev.OpenOffset > len(new) {
		return ParseTranscript(new)
	}
	tr := parseTranscript(new[prev.OpenOffset:])
	kept := prev.Turns
	if prev.OpenTurn >= 0 && prev.OpenTurn < len(prev.Turns) {
		kept = prev.Turns[:prev.OpenTurn]
	}
	tr.Turns = append(append([]Turn{}, kept...), tr.Turns...)
	tr.Source = new
	return tr
}

// parseTranscript parses a whole screen (or a suffix that begins at a
// prompt) into turns.
func parseTranscript(screen string) Transcript {
	var tr Transcript
	var turn *Turn
	closed := false
	tr.OpenTurn, tr.OpenOffset = -1, -1
	startTurn := func(prompt string, offset int) {
		closed = false
		tr.Turns = append(tr.Turns, Turn{Prompt: prompt})
		turn = &tr.Turns[len(tr.Turns)-1]
		tr.OpenTurn, tr.OpenOffset = len(tr.Turns)-1, offset
	}
	for _, b := range Parse(screen) {
		if turn == nil && closed && b.Meta && b.Spent > 0 && len(tr.Turns) > 0 {
			// The usage footer after a closed turn is its turn's.
			tr.Turns[len(tr.Turns)-1].Spent = b.Spent
			continue
		}
		if b.Status {
			// codex's status line ends the turn it follows.
			if turn != nil {
				turn.Done = true
				turn = nil
				closed = true
			}
			if b.Failed && len(tr.Turns) > 0 {
				tr.Turns[len(tr.Turns)-1].Failed = true
				if strings.Contains(strings.ToLower(b.Text), "interrupted") {
					tr.Turns[len(tr.Turns)-1].Interrupted = true
				}
			}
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
		if turn == nil && b.Kind != User && b.Kind != Choice {
			// Outside a turn the lines are the terminal's own: the agent's
			// banner before the first prompt, hook reports and a usage
			// footer after a closed one. They stay out of the transcript.
			continue
		}
		if b.Kind == User && b.Idle {
			// The agent's empty input box: it has answered and waits.
			if turn != nil {
				turn.Done = true
				turn = nil
				closed = true
			}
			// It is also below a dialog that was answered: that dialog
			// is over, the last turn's or the screen's.
			tr.Pending = nil
			if n := len(tr.Turns); n > 0 {
				tr.Turns[n-1].Choice = nil
			}
			continue
		}
		if b.Kind == User {
			startTurn(b.Text, b.Offset)
			continue
		}
		if b.Kind == Choice {
			// A dialog: the turn's while one is open (a permission
			// prompt in the middle of the work), or the screen's when
			// none is (a picker opened from the input box). It ends a
			// reply in progress, since the agent stopped to ask.
			st := choiceStep(&b)
			if turn != nil {
				turn.Choice = st
			} else {
				tr.Pending = st
			}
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
			// The summary line comes after the turn's work, a dialog it
			// asked on the way included: that one is answered.
			turn.Choice = nil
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
			// Work after a dialog: it was answered.
			turn.Choice = nil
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
