package herd

import (
	"strings"
	"testing"

	"sternelee/herdr-go/internal/hc"
)

func TestParseUserProseTool(t *testing.T) {
	screen := "\x1b[1m❯\x1b[0m run the tests\nI will run them now.\n⏺ Bash(go test ./...)\n⎿ ok  herd  1s\n⎿ another line\n\nMore prose.\n"
	blocks := Parse(screen)
	if len(blocks) != 5 {
		t.Fatalf("got %d blocks: %+v", len(blocks), blocks)
	}
	if blocks[0].Kind != User || blocks[0].Text != "run the tests" {
		t.Fatalf("first block %+v", blocks[0])
	}
	if blocks[1].Kind != Prose || blocks[1].Text != "I will run them now." {
		t.Fatalf("second block %+v", blocks[1])
	}
	if blocks[2].Kind != Tool || blocks[2].Text != "Bash(go test ./...)" {
		t.Fatalf("tool block %+v", blocks[2])
	}
	if blocks[3].Kind != ToolOut {
		t.Fatalf("output block %+v", blocks[3])
	}
	if len(blocks[3].Lines) != 2 {
		t.Fatalf("output lines %+v", blocks[3].Lines)
	}
	if blocks[4].Kind != Prose || blocks[4].Text != "More prose." {
		t.Fatalf("trailing prose %+v", blocks[4])
	}
}

func TestParseFence(t *testing.T) {
	screen := "```go\nfunc main() {}\n```\ndone\n"
	blocks := Parse(screen)
	if len(blocks) != 2 {
		t.Fatalf("got %d blocks: %+v", len(blocks), blocks)
	}
	if blocks[0].Kind != Code || blocks[0].Text != "func main() {}" {
		t.Fatalf("code block %+v", blocks[0])
	}
	if blocks[1].Kind != Prose {
		t.Fatalf("prose block %+v", blocks[1])
	}
}

func TestStripANSI(t *testing.T) {
	if got := stripANSI("\x1b[31mred\x1b[0m \x1b]0;title\x07plain \x1b(Bx"); got != "red plain x" {
		t.Fatalf("got %q", got)
	}
}

func TestTerminalLabels(t *testing.T) {
	term := Terminal{
		Address: "t7", Name: "", Title: "", Argv: []string{"/usr/local/bin/claude"},
		Cwd: "/Users/sternelee/www/github/herdr-app",
	}
	if term.DisplayName() != "claude" || term.Workspace() != "herdr-app" {
		t.Fatalf("name %q space %q", term.DisplayName(), term.Workspace())
	}
	term.Labels = []hc.Label{{Key: "branch", Value: "main"}}
	if term.Note() != "main" {
		t.Fatalf("note %q", term.Note())
	}
}

// A Claude Code screen as turns: the prompt, a thought, tools with their
// output, the reply, and the summary and usage lines that close the turn.
func TestParseTranscriptClaudeCodeScreen(t *testing.T) {
	screen := strings.Join([]string{
		" Claude Code v2.1.348",
		" DeepSeek V4.1 Flash 1214 · routing group · API Usage Billing",
		" ~/www/github/HerdrGo",
		"",
		"",
		"                                                  hi, what is it?",
		"",
		"Thought for 18s, read 1 file, ran 3 shell commands",
		"",
		"This is **Herdrgo** – a Go reimplementation of the Herdr desktop client, built on the NSGo",
		"framework so one codebase runs on macOS, Windows, Linux, iOS, Android and the web.",
		"",
		"In short, it's a terminal multiplexer + agent dashboard:",
		"",
		"- Herd view – machines and workspaces with each agent's status",
		"- Conversation view – the same session rendered as a readable transcript",
		"",
		"Did you mean something more specific – the current working tree?",
		"",
		":: Ran 5 stop hooks",
		"  └ Stop hook failed",
		"    /bin/sh: /Users/x/.claude/skills/gstack/hooks/timeline-stop-hook: No such file or directory",
		"",
		"✳ Sautéed for 22s · done 3:37 PM",
		"",
		"────────────────────────────────────────────────────────",
		"",
		" DeepSeek V4.1 Flash 1214 · routing group · 4% context",
		"»» bypass permissions on",
	}, "\n")
	tr := ParseTranscript(screen)
	if len(tr.Turns) != 1 {
		t.Fatalf("got %d turns: %+v", len(tr.Turns), tr.Turns)
	}
	tu := tr.Turns[0]
	if tu.Prompt != "hi, what is it?" {
		t.Fatalf("prompt %q", tu.Prompt)
	}
	if tu.Done != true || tu.Elapsed != 22 {
		t.Fatalf("turn not closed: done=%v elapsed=%d", tu.Done, tu.Elapsed)
	}
	if tu.Spent != 4 {
		t.Fatalf("spent %d", tu.Spent)
	}
	if !strings.Contains(tu.Final, "**Herdrgo**") || !strings.Contains(tu.Final, "- Herd view") {
		t.Fatalf("reply lost its markdown: %q", tu.Final)
	}
	if tr.Running() {
		t.Fatal("a closed transcript reports running")
	}
}

func TestParseTranscriptRunningTurnWithTools(t *testing.T) {
	screen := "❯ run the tests\nI will run them now.\n⏺ Bash(go test ./...)\n⎿  ok  herd  1s\n⎿  ⚠ FAIL: TestX\n⏺ Read(app.go)\n⎿  Read 50 lines\nStill fixing it.\n"
	tr := ParseTranscript(screen)
	if len(tr.Turns) != 1 {
		t.Fatalf("got %d turns", len(tr.Turns))
	}
	tu := tr.Turns[0]
	if !tr.Running() {
		t.Fatal("a turn with no summary line is running")
	}
	if tu.Final != "Still fixing it." {
		t.Fatalf("final %q", tu.Final)
	}
	if len(tu.Steps) != 3 || tu.Steps[0].Kind != Prose || tu.Steps[1].Kind != Tool || tu.Steps[2].Kind != Tool {
		t.Fatalf("steps %+v", tu.Steps)
	}
	if tu.Steps[1].Text != "Bash(go test ./...)" || len(tu.Steps[1].Output) != 2 || !tu.Steps[1].Failed || !tu.Failed {
		t.Fatalf("bash step %+v", tu.Steps[1])
	}
	if tu.Steps[2].Failed {
		t.Fatal("a read that worked is not failed")
	}
}

func TestParseTranscriptCodeFenceLanguage(t *testing.T) {
	blocks := Parse("```go\nfunc main() {}\n```\n")
	if len(blocks) != 1 || blocks[0].Lang != "go" {
		t.Fatalf("blocks %+v", blocks)
	}
}

func TestElapsedOf(t *testing.T) {
	for line, want := range map[string]int{"✳ Sautéed for 22s · done 3:37 PM": 22, "Worked for 1m 3s": 63, "✳ Worked for 2h 5m": 7500, "Thought for 18s, read 1 file": 18} {
		if got := elapsedOf(line); got != want {
			t.Errorf("%q: got %d want %d", line, got, want)
		}
	}
	if isSummaryLine("Thought for 18s, read 1 file, ran 3 shell commands") {
		t.Error("a thought summary closes no turn")
	}
	if !isThoughtSummary("Thought for 18s, read 1 file, ran 3 shell commands") {
		t.Error("thought summary not recognised")
	}
}

// A real Claude Code screen, as herdr-core's terminal.read returns it: the
// reply is marked ⏺ and hard-wrapped at the terminal's width, the list
// items and bold are already rendered, and the summary uses ✻. The reply
// reflows as paragraphs and a list.
func TestParseTranscriptRealClaudeCode(t *testing.T) {
	screen := strings.Join([]string{
		" ▐▛███▛█   Claude Code v2.1.348",
		"▝▜██████▀  DeepSeek V4.1 Flash 1214 · routing group · API Usage Billing",
		"",
		"❯ hi, what is it?",
		"",
		"  Thought for 18s, read 1 file, ran 3 shell commands",
		"",
		"⏺ This is HerdrGo — a Go reimplementation of the Herdr desktop client (a multi-agent terminal workspace), built on the NSGo framework so one codebase",
		"  watchOS, tvOS, HarmonyOS, and the web.",
		"",
		"  In short, it's a terminal multiplexer + agent dashboard:",
		"",
		"  - Herd view — machines and workspaces with each agent's status (blocked/working/done)",
		"  - Terminal — a full xterm-style emulator with tabs, split panes, themes, mouse reporting, scrollback, live attach to herdr-core",
		"    follow mode, and key bar",
		"",
		"  Did you mean something more specific — the current working tree, a particular commit, or a file? The working tree is currently clean (the app.go/set",
		"  are no longer pending).",
		"",
		"∷ Ran 5 stop hooks",
		"  ⎿  Stop hook failed",
		"    /bin/sh: /Users/x/.claude/skills/gstack/hooks/timeline-stop-hook: No such file or directory",
		"",
		"✻ Sautéed for 22s · done 3:37 PM",
		"",
		"❯",
		"  DeepSeek V4.1 Flash 1214 · routing group · 4% context",
		"  ⏵⏵ bypass permissions on",
	}, "\n")
	tr := ParseTranscript(screen)
	if len(tr.Turns) != 1 {
		t.Fatalf("got %d turns: %+v", len(tr.Turns), tr.Turns)
	}
	tu := tr.Turns[0]
	if tu.Prompt != "hi, what is it?" || !tu.Done || tu.Elapsed != 22 || tu.Spent != 4 {
		t.Fatalf("turn %+v", tu)
	}
	if tu.Failed != true {
		t.Fatal("the failed hook did not mark the turn")
	}
	if len(tu.Steps) != 0 {
		t.Fatalf("a reply with no tools has steps: %+v", tu.Steps)
	}
	want := "This is HerdrGo — a Go reimplementation of the Herdr desktop client (a multi-agent terminal workspace), built on the NSGo framework so one codebase watchOS, tvOS, HarmonyOS, and the web.\n\nIn short, it's a terminal multiplexer + agent dashboard:\n\n- Herd view — machines and workspaces with each agent's status (blocked/working/done)\n- Terminal — a full xterm-style emulator with tabs, split panes, themes, mouse reporting, scrollback, live attach to herdr-core follow mode, and key bar\n\nDid you mean something more specific — the current working tree, a particular commit, or a file? The working tree is currently clean (the app.go/set are no longer pending)."
	if tu.Final != want {
		t.Fatalf("final:\n%q\nwant:\n%q", tu.Final, want)
	}
}

func TestUnwrapMarkdownKeepsFencesAndTables(t *testing.T) {
	md := "Intro text that\nwraps twice.\n\n```go\nif x {\n\ty()\n}\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n## Heading\nAfter heading text\ncontinues here."
	want := "Intro text that wraps twice.\n\n```go\nif x {\n\ty()\n}\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n## Heading\nAfter heading text continues here."
	if got := unwrapMarkdown(md); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

// A TUI agent draws a list's bullets on their own lines; the view gets
// the items back as a Markdown list.
func TestUnwrapLoneBullets(t *testing.T) {
	md := "Intro:\n\n•\nHerd view — machines\n•\nTerminal — emulator with a long\nwrapped text\n\nAfter."
	want := "Intro:\n\n- Herd view — machines\n- Terminal — emulator with a long wrapped text\n\nAfter."
	if got := unwrapMarkdown(md); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

// A real pi screen, as herdr-core's terminal.read returns it: every line is
// indented one column, the prompt is "❯", the tool call and reply both use
// "●", the tool's output starts with "└", the thinking line uses "∴", and
// the turn closes with "✻ Turn took 7s". A package-updates notice sits
// between rules and is not the conversation.
func TestParseTranscriptPiScreen(t *testing.T) {
	screen := strings.Join([]string{
		" ❯ run the bash tool to echo hello, then answer ok",
		"",
		"",
		" ● Bash Echo hello                                                                                                  <1s",
		"   └ Done (1 lines) (ctrl+o to toggle)",
		"",
		"",
		" ● ok",
		"",
		" ✻ Turn took 7s (Total time 7s · 1 turn)",
		"",
		"────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────",
		" Package Updates Available",
		" Package updates are available. Run pi-bolt update --extensions",
		" Packages:",
		" - context-mode",
		"────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────",
		"",
		" ❯",
		" ↑46k ↓23 R46k CH99.9% $0.039 4.3%/1.0M (auto)                                                 (magpie) group/auto • high",
		" clm 22.2k / 1.05m · r0 🔌 MCP: 2 servers enabled",
	}, "\n")
	tr := ParseTranscript(screen)
	if len(tr.Turns) != 1 {
		t.Fatalf("got %d turns: %+v", len(tr.Turns), tr.Turns)
	}
	tu := tr.Turns[0]
	if tu.Prompt != "run the bash tool to echo hello, then answer ok" {
		t.Fatalf("prompt %q", tu.Prompt)
	}
	if tu.Final != "ok" {
		t.Fatalf("final %q", tu.Final)
	}
	if !tu.Done || tu.Elapsed != 7 {
		t.Fatalf("turn not closed right: done=%v elapsed=%d", tu.Done, tu.Elapsed)
	}
	if len(tu.Steps) != 1 || tu.Steps[0].Kind != Tool || tu.Steps[0].Text != "Bash Echo hello" {
		t.Fatalf("steps %+v", tu.Steps)
	}
	if len(tu.Steps[0].Output) != 1 || tu.Steps[0].Output[0] != "Done (1 lines)" {
		t.Fatalf("tool output %+v", tu.Steps[0].Output)
	}
	for _, bad := range []string{"Package", "context-mode", "↑46k", "clm"} {
		if strings.Contains(tu.Final, bad) || strings.Contains(tu.Prompt, bad) {
			t.Fatalf("terminal chrome %q leaked into the turn", bad)
		}
	}
}

// pi's reasoning line is folded apart from the reply, not left in it.
func TestParsePiThinkingLine(t *testing.T) {
	tr := ParseTranscript(" ❯ hi\n ∴ Thinking: The user wants a greeting. No tools needed.\n ● Hi!\n ✻ Turn took 2s (Total time 2s · 1 turn)\n")
	if len(tr.Turns) != 1 {
		t.Fatalf("turns %+v", tr.Turns)
	}
	tu := tr.Turns[0]
	if !strings.Contains(tu.Thought, "The user wants a greeting") {
		t.Fatalf("thought %q", tu.Thought)
	}
	if tu.Final != "Hi!" {
		t.Fatalf("final %q", tu.Final)
	}
	if len(tu.Steps) != 0 {
		t.Fatalf("thinking leaked into steps: %+v", tu.Steps)
	}
}

// codex marks its prompts with "›" and its working line with a bullet.
func TestParseCodexPromptMarker(t *testing.T) {
	tr := ParseTranscript("› say hi\n\n• Working (1s)\n\nHello there.\n")
	if len(tr.Turns) != 1 || tr.Turns[0].Prompt != "say hi" {
		t.Fatalf("turns %+v", tr.Turns)
	}
	if tr.Turns[0].Final != "Hello there." {
		t.Fatalf("final %q", tr.Turns[0].Final)
	}
}

// pi's start screen: the greeting turn has no "Turn took" line, but the
// empty input box after it says the agent is waiting, not working.
func TestParsePiGreetingIsNotRunning(t *testing.T) {
	screen := " ❯ hi\n\n ● Hi! What would you like to work on today?\n\n ● I'm in /Users/x/HerdrGo – happy to help.\n\n ● Resumed session\n\n ~/www/github/HerdrGo (main)\n\n ❯\n ↑46k ↓4 $0.036 4.3%/1.0M (auto)\n"
	tr := ParseTranscript(screen)
	if len(tr.Turns) != 1 {
		t.Fatalf("turns %+v", tr.Turns)
	}
	if tr.Running() {
		t.Fatal("a turn followed by the input box reports running")
	}
	if tr.Turns[0].Final == "" {
		t.Fatalf("greeting reply lost: %+v", tr.Turns[0])
	}
}

// While the agent works there is no input box and no summary: running.
func TestParseRunningWithoutInputBox(t *testing.T) {
	screen := " ❯ hi\n\n ∴ Thinking: ...\n\n ● Hi!\n\n ✻ Debugging… (thinking · 13s)\n"
	tr := ParseTranscript(screen)
	if len(tr.Turns) != 1 || !tr.Running() {
		t.Fatalf("a turn with no input box and no summary should be running: %+v", tr.Turns)
	}
}

// A codex screen: "›" prompts, the agent's "• Working…" and "└" detail
// lines, "■ Conversation interrupted" as a turn's footer, and the input
// box placeholder "› Ask Codex to do anything" at the end, which is not
// a prompt. Interrupted turns are done, not working, and the placeholder
// opens no turn of its own.
func TestParseTranscriptCodexScreen(t *testing.T) {
	screen := strings.Join([]string{
		"",
		"  >_ OpenAI Codex (v0.174.0)",
		"     ~/www/github/HerdrGo",
		"",
		"",
		"› hi, just a test message",
		"",
		"",
		"■ Conversation interrupted - use /feedback if something went wrong",
		"",
		"",
		"› hi",
		"",
		"",
		"■ Conversation interrupted - use /feedback if something went wrong",
		"",
		"",
		"› Reply with exactly: hello world. Then run the shell command echo done and tell me its output.",
		"",
		"",
		"• Reconnecting... 2/5 (32s • esc to interrupt)",
		"  └ Request timed out",
		"  └ Tip: Use ⌃x p to open presets.",
		"",
		"",
		"› Ask Codex to do anything",
		"",
		"  GPT-6.1 Terra medium · ~/www/github/HerdrGo · hi, just a test message",
		"  ← for agents · ? for shortcuts                                                                                    ⚠ 3 warnings · f2 to view",
	}, "\n")
	tr := ParseTranscript(screen)
	if len(tr.Turns) != 3 {
		t.Fatalf("got %d turns: %+v", len(tr.Turns), tr.Turns)
	}
	for i, tu := range tr.Turns {
		if !tu.Done {
			t.Errorf("turn %d still working: %+v", i, tu)
		}
		if strings.Contains(tu.Prompt, "Ask Codex") {
			t.Errorf("turn %d took the input box for a prompt", i)
		}
	}
	if !tr.Turns[0].Failed || !tr.Turns[1].Failed {
		t.Error("interrupted turns are not marked failed")
	}
	if tr.Turns[2].Prompt != "Reply with exactly: hello world. Then run the shell command echo done and tell me its output." {
		t.Errorf("prompt %q", tr.Turns[2].Prompt)
	}
	for _, bad := range []string{"Reconnecting", "Request timed out", "Tip:", "OpenAI Codex", "GPT-6.1", "warnings"} {
		if tr.Turns[2].Final != "" && strings.Contains(tr.Turns[2].Final, bad) {
			t.Errorf("codex chrome %q leaked into the reply: %q", bad, tr.Turns[2].Final)
		}
	}
}

// A screen that only grows at its end parses incrementally to exactly
// what a full parse gives: the completed turns are kept, the last one is
// re-read as it grows.
func TestParseTranscriptIncrementalMatchesFull(t *testing.T) {
	screens := []string{
		"❯ first\n\nWorking on it.\n\n✳ Sautéed for 3s · done 1:00 PM\n\n",
		"❯ first\n\nWorking on it.\n\n✳ Sautéed for 3s · done 1:00 PM\n\n❯ second\n\n",
		"❯ first\n\nWorking on it.\n\n✳ Sautéed for 3s · done 1:00 PM\n\n❯ second\n\n⏺ Bash(go test ./...)\n⎿  ok\n\n",
		"❯ first\n\nWorking on it.\n\n✳ Sautéed for 3s · done 1:00 PM\n\n❯ second\n\n⏺ Bash(go test ./...)\n⎿  ok\n\nDone with the second.\n\n✳ Sautéed for 5s · done 1:01 PM\n\n",
		"❯ first\n\nWorking on it.\n\n✳ Sautéed for 3s · done 1:01 PM\n\n❯ second\n\n⏺ Bash(go test ./...)\n⎿  ok\n\nDone with the second.\n\n✳ Sautéed for 5s · done 1:01 PM\n\n❯ third\n\n",
	}
	prev := Transcript{}
	for i, scr := range screens {
		got := ParseTranscriptIncremental(prev, scr)
		want := ParseTranscript(scr)
		if len(got.Turns) != len(want.Turns) {
			t.Fatalf("step %d: incremental %d turns, full %d", i, len(got.Turns), len(want.Turns))
		}
		for j := range want.Turns {
			g, w := got.Turns[j], want.Turns[j]
			if g.Prompt != w.Prompt || g.Final != w.Final || g.Done != w.Done || g.Elapsed != w.Elapsed || len(g.Steps) != len(w.Steps) {
				t.Fatalf("step %d turn %d: incremental %+v\nfull %+v", i, j, g, w)
			}
		}
		got.Source = scr
		prev = got
	}
	// A screen that does not start with the old one is parsed fresh.
	fresh := ParseTranscriptIncremental(prev, "❯ different\n\nreply\n")
	if len(fresh.Turns) != 1 || fresh.Turns[0].Prompt != "different" {
		t.Fatalf("a redrawn screen was not re-parsed: %+v", fresh.Turns)
	}
}

// modelDialog is Claude Code's /model picker as its screen prints it: a
// titled list with numbered rows, the current one marked, more rows
// scrolled off, and the key hint under it.
const modelDialog = ` ▐▛███▛█   Claude Code v2.1.348
 ▝▜██████▀  DeepSeek V4.1 Flash 1214 · routing group · API Usage Billing
 ▝▝   ▝▝   ~/.herdr-scratch

❯ /model

▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔
  Select model
  Your pick is the default for new sessions. For other models, use --model.

  ⌕ Search models…

    1.  Default (recommended)                                 Use the default model (currently DeepSeek V4.1 Flash 1214 · routing group)
    2.  auto/deepseek-v4.1-flash-1214[1m]                     Custom Opus model (1M context)
    3.  Fable                                                 Fable 5.1 · Most capable for your hardest and longest-running tasks
  ❯ 8.  DeepSeek V4.1 Flash 1214 · routing group ✔            via magpie
    9.  Kimi K3.2 Flash · Kimi Code (China)                   via magpie
    ↓ 37 more


  ● High effort (default) ←/→ to adjust

  ↓ to navigate · enter to save · esc to cancel`

func TestParseModelDialog(t *testing.T) {
	blocks := Parse(modelDialog)
	var ch *Block
	for i := range blocks {
		if blocks[i].Kind == Choice {
			ch = &blocks[i]
		}
	}
	if ch == nil {
		t.Fatalf("no Choice block: %+v", blocks)
	}
	if !ch.Numbered {
		t.Error("rows should be numbered")
	}
	if ch.More != 37 {
		t.Errorf("More = %d", ch.More)
	}
	if len(ch.Options) != 5 || ch.Selected != 3 {
		t.Fatalf("got %d options, selected %d: %q", len(ch.Options), ch.Selected, ch.Options)
	}
	if !strings.HasPrefix(ch.Options[3], "DeepSeek V4.1 Flash 1214 · routing group") {
		t.Errorf("selected row %q", ch.Options[3])
	}
	if ch.Options[0] != "Default (recommended)" && !strings.HasPrefix(ch.Options[0], "Default (recommended)") {
		t.Errorf("first row %q", ch.Options[0])
	}
	// The rows are not the user's line, and the title stays above them.
	for _, b := range blocks {
		if b.Kind == User && !b.Idle && b.Text != "/model" {
			t.Errorf("a row was taken for the user's line: %q", b.Text)
		}
	}
	// The introduction is the dialog's prompt: its title and the line
	// under it, not a reply of the agent's.
	if len(ch.Prompt) == 0 || ch.Prompt[0] != "Select model" {
		t.Errorf("prompt %q", ch.Prompt)
	}
	for _, b := range blocks {
		if b.Kind == Prose && strings.Contains(b.Text, "Select model") {
			t.Error("the dialog's title was left in the prose as well")
		}
	}
	// The rows keep their numbers: a number key picks one.
	if len(ch.Numbers) != 5 || ch.Numbers[3] != 8 {
		t.Errorf("numbers %v", ch.Numbers)
	}
	if ch.Widget != "● High effort (default) ←/→ to adjust" {
		t.Errorf("widget %q", ch.Widget)
	}
}

// trustDialog is the folder-trust prompt Claude Code opens with: two
// unnumbered rows, the first highlighted, under an introduction.
const trustDialog = ` Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from your team). If not, take a moment to review what's in this
 folder first.

 Claude Code'll be able to read, edit, and execute files here.

 Files here can run code and change settings without asking. Security guide

 ❯ No, exit
   Yes, I trust this folder

 enter to confirm · esc to cancel`

func TestParseTrustDialog(t *testing.T) {
	blocks := Parse(trustDialog)
	var ch *Block
	for i := range blocks {
		if blocks[i].Kind == Choice {
			ch = &blocks[i]
		}
	}
	if ch == nil {
		t.Fatalf("no Choice block: %+v", blocks)
	}
	if ch.Numbered {
		t.Error("rows should not be numbered")
	}
	if len(ch.Options) != 2 || ch.Selected != 0 {
		t.Fatalf("got %d options, selected %d: %q", len(ch.Options), ch.Selected, ch.Options)
	}
	if ch.Options[0] != "No, exit" || ch.Options[1] != "Yes, I trust this folder" {
		t.Errorf("rows %q", ch.Options)
	}
	// "❯ No, exit" is the highlighted row, not something the user said.
	for _, b := range blocks {
		if b.Kind == User && !b.Idle {
			t.Errorf("a row was taken for the user's line: %q", b.Text)
		}
	}
}

// configDialog is Claude Code's /config screen: a tab row, a search
// field, and "Name   value" rows with the highlighted one under "❯".
const configDialog = `  Settings   Status   Config   Usage   Stats
  ⌕ Search settings…
  ❯ Auto-compact                                on
    Auto-compact window                         auto ›
    Idle compaction                             on
    Thinking mode                               on

  ↑/↓ to navigate · space to toggle · / to search · esc to close`

func TestParseConfigDialog(t *testing.T) {
	blocks := Parse(configDialog)
	var ch *Block
	for i := range blocks {
		if blocks[i].Kind == Choice {
			ch = &blocks[i]
		}
	}
	if ch == nil {
		t.Fatalf("no Choice block: %+v", blocks)
	}
	if len(ch.Options) != 4 || ch.Selected != 0 {
		t.Fatalf("got %d options, selected %d: %q", len(ch.Options), ch.Selected, ch.Options)
	}
	if ch.Options[1] != "Auto-compact window                         auto ›" {
		t.Errorf("row %q", ch.Options[1])
	}
}

// A dialog at the screen's end, with no turn open, is the transcript's
// Pending: the agent waits on keys, so it is not Running.
func TestTranscriptPendingDialog(t *testing.T) {
	tr := ParseTranscript(modelDialog)
	if len(tr.Turns) != 1 || tr.Turns[0].Prompt != "/model" {
		t.Fatalf("turns %+v", tr.Turns)
	}
	// The command opened a turn of its own whose only content is the
	// dialog, so the dialog is the turn's.
	if tr.Pending != nil {
		t.Fatalf("a dialog in a turn is not the transcript's pending one: %+v", tr.Pending)
	}
	tu := tr.Turns[0]
	if tu.Choice == nil {
		t.Fatal("no dialog in the turn")
	}
	if tr.Running() {
		t.Error("the agent is not working while a dialog is up")
	}
	if !tr.Waiting() {
		t.Error("the agent is waiting on the dialog")
	}
	if len(tu.Choice.Options) != 5 || tu.Choice.Selected != 3 {
		t.Errorf("choice %+v", tu.Choice)
	}
	// Answering it: the agent prints its input box under the dialog.
	answered := modelDialog + "\n\n────────────────────────────────────────────────────────\n\n❯ \n"
	tr = ParseTranscript(answered)
	if tr.Turns[0].Choice != nil {
		t.Errorf("the answered dialog is still the turn's: %+v", tr.Turns[0].Choice)
	}
	if tr.Running() || tr.Waiting() {
		t.Error("the agent is idle after the dialog")
	}
}

// The folder-trust prompt before any prompt: pending with no turn.
func TestTranscriptTrustDialogNoTurn(t *testing.T) {
	tr := ParseTranscript(trustDialog)
	if len(tr.Turns) != 0 {
		t.Fatalf("the rows were taken as turns: %+v", tr.Turns)
	}
	if tr.Pending == nil || len(tr.Pending.Options) != 2 {
		t.Fatalf("pending %+v", tr.Pending)
	}
	if tr.Waiting() != true || tr.Running() {
		t.Error("waiting, not running")
	}
}

// A permission prompt in the middle of a turn is the turn's Choice,
// cleared once the work goes on after it.
func TestTranscriptTurnDialog(t *testing.T) {
	screen := strings.Join([]string{
		"❯ run the tests",
		"",
		"⏺ Bash(go test ./...)",
		"",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. Yes, and don't ask again for go test commands",
		"   3. No, and tell Claude what to do differently (esc)",
		"",
		" enter to confirm · esc to cancel",
	}, "\n")
	tr := ParseTranscript(screen)
	if len(tr.Turns) != 1 {
		t.Fatalf("turns %+v", tr.Turns)
	}
	tu := tr.Turns[0]
	if tu.Choice == nil || len(tu.Choice.Options) != 3 || tu.Choice.Selected != 0 {
		t.Fatalf("choice %+v", tu.Choice)
	}
	if tr.Pending != nil {
		t.Errorf("a dialog in a turn is not the transcript's pending one: %+v", tr.Pending)
	}
	if tr.Running() {
		t.Error("the agent waits on the dialog, not on work")
	}
	if !tr.Waiting() {
		t.Error("waiting")
	}
	// The tool runs after the answer: the dialog is over.
	answered := screen + "\n\n  ⎿  ok   0.5s\n\n✳ Worked for 3s · done 3:37 PM\n"
	tr = ParseTranscript(answered)
	if tr.Turns[0].Choice != nil {
		t.Errorf("the answered dialog is still the turn's: %+v", tr.Turns[0].Choice)
	}
	if tr.Turns[0].Done != true {
		t.Error("the turn is done")
	}
}
