package main

// The Chat view: an agent's terminal as a conversation, on ui/chat. Each
// of the user's prompts is a turn; the tools and prose between it and the
// reply fold behind a "Worked for 22s" row, the reply renders as Markdown,
// and the composer offers slash commands after "/".

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"sternelee/herdr-go/internal/herd"
)

// chatStates is the conversation state per agent address: its scroll and
// the composer's measurements outlive the view switching to the terminal
// and back.
var chatStates = map[string]*chat.ConversationState{}

func chatState(cx *core.Scope, address string) *chat.ConversationState {
	if s, ok := chatStates[address]; ok {
		return s
	}
	s := chat.NewConversationState(cx)
	chatStates[address] = s
	return s
}

// slashCommand is a command the composer offers after "/".
type slashCommand struct {
	name, desc string
	// local runs in HerdrGo; otherwise the text goes to the agent as typed.
	local func(store *herd.Store, address string)
}

var slashCommands = []slashCommand{
	{"help", "Show the agent's own commands", nil},
	{"clear", "Start a new conversation", nil},
	{"compact", "Summarize the context so far", nil},
	{"cost", "Show this session's cost", nil},
	{"model", "Pick a model", nil},
	{"init", "Write a CLAUDE.md for this folder", nil},
	{"review", "Review a pull request", nil},
	{"pr-comments", "Address review comments", nil},
	{"vim", "Toggle vim mode", nil},
	{"resume", "Resume an earlier conversation", nil},
	{"export", "Copy the conversation to a file or clipboard", nil},
	{"bug", "Report a bug", nil},
	{"release-notes", "Show the release notes", nil},
	{"status", "Show the agent's session status", nil},
	{"terminal", "Show this agent's terminal", func(store *herd.Store, address string) {
		store.ShowTerminal(address)
	}},
	{"stop", "Stop the agent's current turn", func(store *herd.Store, address string) {
		store.Stop(address)
	}},
}

// agentCommands are the slash commands the agent's own screen advertises,
// read from its last `/help` or the lines it prints after a "/" alone;
// the known ones above stand in where it has none yet.
func agentCommands(store *herd.Store, address string) []slashCommand {
	return slashCommands
}

// chatMarkdown is a reply's Markdown, selectable, with code blocks that
// carry a copy action and links that open outside the app.
func chatMarkdown(cx *core.Scope, md func() string) core.Node {
	hl := highlight.New(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return textview.TextView{MarkdownFunc: md, Selectable: true, OpenLinks: true,
			NoCodeBlockScrollbar: true, NoDrawingScrollbar: true, NoTableScrollbar: true,
			StyleOf: chatStyles(cx), Highlighter: hl,
			CodeBlockActions: []textview.CodeAction{{ID: textview.CopyAction, Label: "Copy"}}}
	})
}

// lookKeys finds the look's signals in cx's tree: Root provides them.
var lookOf = func(*core.Scope) appLook { return appLook{} }

// chatStyles is the reading typography by part, following the chat font
// and text size the user chose.
func chatStyles(cx *core.Scope) func(textview.Part) core.Style {
	styles := ui.Themed(cx, func() textview.Styles {
		look := lookOf(cx)
		family, size := look.chatFamily(), 14*look.chatMul()
		colors := ui.ColorsOf(cx).Now()
		codeFont := core.Style{FontFamily: ui.Mono, FontSize: core.Points(size - 1)}
		alert := func(c core.Color) core.Style {
			return core.Style{Gap: 4, Padding: core.Symmetric(8, 12), Borders: core.Edges{Left: 3}, BorderColors: core.EdgeColors{Left: c}, CornerRadius: 4, Background: ui.Alpha(c, 0.08)}
		}
		return textview.Styles{
			textview.PartRoot:              {FontFamily: family, Gap: 10, Color: colors.Text, FontSize: core.Points(size), LineHeight: core.Points(size * 1.65)},
			textview.PartParagraph:         {FontFamily: family},
			textview.PartHeading:           {FontWeight: ui.Semibold, Margin: core.Edges{Top: 6}, Color: colors.Text},
			textview.PartHeading1:          {FontSize: core.Points(size + 6), LineHeight: core.Points(size * 1.9)},
			textview.PartHeading2:          {FontSize: core.Points(size + 3), LineHeight: core.Points(size * 1.8)},
			textview.PartHeading3:          {FontSize: core.Points(size + 1)},
			textview.PartHeading4:          {FontSize: core.Points(size)},
			textview.PartLink:              {Color: colors.Accent, TextDecoration: core.TextDecorationUnderline, TextDecorationColor: ui.Alpha(colors.Accent, 0.4)},
			textview.PartStrong:            {FontWeight: ui.Semibold},
			textview.PartEmphasis:          {FontStyle: core.FontStyleItalic},
			textview.PartStrikethrough:     {TextDecoration: core.TextDecorationLineThrough, Color: colors.Muted},
			textview.PartUnderline:         {TextDecoration: core.TextDecorationUnderline},
			textview.PartMark:              {Background: ui.Alpha(colors.Warn, 0.25)},
			textview.PartSmall:             {FontSize: 12, Color: colors.Muted},
			textview.PartCode:              codeFont.Merge(core.Style{Background: colors.Raised, CornerRadius: 4, Color: colors.Code}),
			textview.PartKeyboard:          codeFont.Merge(core.Style{FontSize: core.Points(size - 2), Background: colors.Raised, CornerRadius: 4, Color: colors.Text}),
			textview.PartBlockquote:        {Padding: core.Edges{Left: 12}, Borders: core.Edges{Left: 3}, BorderColors: core.EdgeColors{Left: colors.Border}, Color: colors.Muted},
			textview.PartAlert:             alert(colors.Info),
			textview.PartAlertNote:         alert(colors.Info),
			textview.PartAlertTip:          alert(colors.Up),
			textview.PartAlertImportant:    alert(core.RGB(0x8b5cf6)),
			textview.PartAlertWarning:      alert(colors.Warn),
			textview.PartAlertCaution:      alert(colors.Danger),
			textview.PartAlertTitle:        {FontWeight: ui.Semibold},
			textview.PartAlertContent:      {Gap: 4},
			textview.PartList:              {Gap: 4},
			textview.PartListItem:          {Direction: core.Row, Gap: 8},
			textview.PartListMarker:        {Color: colors.Muted, MinWidth: core.Pt(14)},
			textview.PartTaskMarker:        {Width: core.Pt(16), Height: core.Pt(16), CornerRadius: 4, BorderWidth: 1, BorderColor: colors.FieldBorder, Background: colors.Field, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Margin: core.Edges{Top: 3}},
			textview.PartTaskMarkerChecked: {Background: colors.AccentFill, BorderColor: colors.AccentFill, Color: colors.OnAccent, FontSize: 11},
			textview.PartTaskDone:          {Color: colors.Muted},
			textview.PartListItemContent:   {FlexGrow: 1, FlexShrink: core.Shrink(1), Gap: 4},
			textview.PartCodeBlock:         {Background: colors.Inset, CornerRadius: ui.RadiusControl, BorderWidth: 1, BorderColor: colors.Line},
			textview.PartCodeBlockScroll:   {Padding: core.Symmetric(10, 12)},
			textview.PartCodeBlockCode:     codeFont.Merge(core.Style{LineHeight: core.Points(size * 1.4), Color: colors.Code}),
			textview.PartCodeBlockHeader:   {Padding: core.All(4)},
			textview.PartCodeBlockAction:   {Padding: core.Symmetric(2, 8), CornerRadius: 6, Background: colors.Raised, BorderWidth: 1, BorderColor: colors.Border, FontSize: 12, Color: colors.Muted, Hover: &core.Style{Color: colors.Text}},
			textview.PartImage:             {CornerRadius: ui.RadiusControl},
			textview.PartTable:             {Gap: 6},
			textview.PartTableActions:      {Direction: core.Row, JustifyContent: core.JustifyEnd},
			textview.PartTableScroll:       {CornerRadius: 8, BorderWidth: 1, BorderColor: colors.Line},
		}
	})
	return func(p textview.Part) core.Style { return styles()[p] }
}

// chatConversation is the open agent's transcript as turns.
func chatConversation(cx *core.Scope, store *herd.Store, address string) core.Node {
	state := chatState(cx, address)
	return chat.Conversation{
		State:        state,
		TestID:       "transcript",
		JumpLabel:    "Jump to latest",
		ContentWidth: 820,
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			store.Age.Get()
			tr := herd.ParseTranscript(store.ScreenOf(address))
			if len(tr.Turns) == 0 {
				return core.Text{Content: "No messages yet.", Style: core.Style{FontSize: 13, Color: ui.ColorsOf(cx).Muted(), Padding: core.Symmetric(24, 0)}}
			}
			turns := make([]core.Node, 0, len(tr.Turns))
			for i := range tr.Turns {
				tu := &tr.Turns[i]
				turns = append(turns, chatTurn(state, store, address, tu, i == len(tr.Turns)-1 && tr.Running()))
			}
			return core.View{Style: core.Style{Direction: core.Column, Gap: 24}, Children: turns}
		})},
	}
}

// chatTurn is one prompt and its response.
func chatTurn(state *chat.ConversationState, store *herd.Store, address string, tu *herd.Turn, running bool) chat.Turn {
	steps := turnSteps(tu)
	thought := tu.Thought
	elapsed := time.Duration(tu.Elapsed) * time.Second
	status := chat.Completed
	if running {
		status = chat.Running
	}
	name := terminalDisplayName(store.Terminal(address))
	return chat.Turn{
		Status:       func() chat.Status { return status },
		Conversation: state,
		TestID:       "turn",
		User:         chat.Author{Name: "You"},
		Agent:        chat.Author{Name: name, Icon: func() *core.SVG { return terminalGlyph(store, address) }},
		Prompt: func(cx *core.Scope) core.Node {
			if tu.Prompt == "" {
				return nil
			}
			return chat.Message{Outgoing: true, Children: []core.Node{chat.Bubble{Children: []core.Node{
				core.Text{Content: tu.Prompt, Selectable: core.SelectableOn, TestID: "prompt"},
			}}}}
		},
		Reasoning: func(cx *core.Scope) core.Node {
			if thought == "" {
				return nil
			}
			return chat.Reasoning{Text: func() string { return thought }, Status: func() chat.Status { return chat.Completed },
				Elapsed: func() time.Duration { return elapsed }, Conversation: state, TestID: "reasoning"}
		},
		Steps: steps,
		Summary: func() string {
			if tu.Failed {
				return fmt.Sprintf("Worked for %s · a step failed", shortDuration(elapsed))
			}
			return "Worked for " + shortDuration(elapsed)
		},
		Working:  func() string { return "Working" },
		Final:    func(cx *core.Scope) core.Node { return chatMarkdown(cx, func() string { return tu.Final }) },
		HasFinal: func() bool { return tu.Final != "" },
		Footer: func(cx *core.Scope) core.Node {
			if tu.Failed && tu.Final != "" {
				danger := ui.ColorsOf(cx).Danger()
				return ui.Text("A stop hook failed after this reply.", 12, ui.Regular, func() core.Color { return danger })
			}
			return nil
		},
		ShowActions: func() bool { return tu.Final != "" && !running },
		Actions: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Gap: 4}, Children: []core.Node{
				chat.IconAction{Icon: lucide.Copy, Label: "Copy reply", OnPress: func() { cx.SetClipboard(tu.Final) }},
				chat.IconAction{Icon: lucide.Terminal, Label: "Show terminal", OnPress: func() { store.ShowTerminal(address) }},
			}}
		},
	}
}

func shortDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	m, s := int(d.Minutes()), int(d.Seconds())%60
	if m < 60 {
		return fmt.Sprintf("%dm %02ds", m, s)
	}
	return fmt.Sprintf("%dh %02dm", m/60, m%60)
}

// turnSteps folds a turn's intermediate work: prose between tools as
// messages, tools as activities with their output, and a hook that failed.
func turnSteps(tu *herd.Turn) func() []chat.Step {
	var activities []chat.Activity
	var steps []chat.Step
	flush := func() {
		if len(activities) > 0 {
			steps = append(steps, chat.Step{ID: fmt.Sprintf("tools-%d", len(steps)), Activities: activities})
			activities = nil
		}
	}
	for i, s := range tu.Steps {
		switch s.Kind {
		case herd.Prose:
			flush()
			text := s.Text
			steps = append(steps, chat.Step{ID: fmt.Sprintf("prose-%d", i), Message: func(cx *core.Scope) core.Node {
				return chatMarkdown(cx, func() string { return text })
			}})
		case herd.Tool:
			a := chat.Activity{ID: fmt.Sprintf("tool-%d", i), Icon: toolIcon(s.Text), Action: toolAction(s.Text), Detail: toolDetail(s.Text), Status: chat.Completed, Mono: true, MaxHeight: 280}
			if s.Failed {
				a.Status = chat.Failed
			}
			out := strings.Join(s.Output, "\n")
			if out != "" {
				a.Content = func(cx *core.Scope) core.Node {
					return core.Text{Content: out, Selectable: core.SelectableOn, Style: core.Style{FontFamily: ui.Mono, FontSize: 12, Color: ui.ColorsOf(cx).Muted()}}
				}
			}
			activities = append(activities, a)
		case herd.Code:
			text, lang := s.Text, s.Lang
			activities = append(activities, chat.Activity{ID: fmt.Sprintf("code-%d", i), Icon: lucide.FileCode, Action: "Wrote " + lang, Status: chat.Completed, Mono: true, MaxHeight: 280,
				Content: func(cx *core.Scope) core.Node {
					return chatMarkdown(cx, func() string { return "```" + lang + "\n" + text + "\n```" })
				}})
		}
	}
	flush()
	return func() []chat.Step { return steps }
}

// toolIcon, toolAction and toolDetail read a Claude Code tool line,
// "Bash(go test ./...)", "Read(src/herdr/relay.zig)" or "Update TodoList".
func splitTool(text string) (verb, arg string) {
	text = strings.TrimSpace(text)
	if i := strings.Index(text, "("); i > 0 && strings.HasSuffix(text, ")") {
		return text[:i], text[i+1 : len(text)-1]
	}
	if i := strings.IndexAny(text, " \t"); i > 0 {
		return text[:i], strings.TrimSpace(text[i+1:])
	}
	return text, ""
}

func toolAction(text string) string {
	verb, _ := splitTool(text)
	switch verb {
	case "Bash", "Shell":
		return "Ran"
	case "Read":
		return "Read"
	case "Write":
		return "Wrote"
	case "Edit", "Update", "MultiEdit":
		return "Edited"
	case "Grep", "Glob":
		return "Searched"
	case "WebFetch":
		return "Fetched"
	case "WebSearch":
		return "Searched the web"
	case "TodoWrite":
		return "Planned"
	case "Task":
		return "Delegated"
	}
	if verb == "" {
		return "Worked"
	}
	return verb
}

func toolDetail(text string) string {
	_, arg := splitTool(text)
	if len(arg) > 80 {
		arg = arg[:77] + "…"
	}
	return arg
}

func toolIcon(text string) func() *core.SVG {
	switch verb, _ := splitTool(text); verb {
	case "Bash", "Shell":
		return lucide.Terminal
	case "Read":
		return lucide.FileText
	case "Write", "Edit", "Update", "MultiEdit":
		return lucide.FilePen
	case "Grep", "Glob":
		return lucide.Search
	case "WebFetch", "WebSearch":
		return lucide.Globe
	case "TodoWrite":
		return lucide.ListTodo
	case "Task":
		return lucide.Users
	}
	return lucide.Wrench
}

// chatComposer is the composer: the draft, "/" commands, Send and Stop.
func chatComposer(cx *core.Scope, store *herd.Store, address string, draft *core.Signal[string], state *chat.ConversationState) core.Node {
	// The agent is working while its last turn has no summary line yet;
	// the terminal prints one when the turn ends.
	running := func() bool { return herd.ParseTranscript(store.ScreenOf(address)).Running() }
	commands := agentCommands(store, address)
	return chat.Composer{
		Draft: draft.Get, OnDraftChange: draft.Set,
		Label: "Message", PlaceholderFunc: func() string { return narrowPlaceholder(cx) },
		SendLabel: "Send", StopLabel: "Stop",
		Running: running,
		OnSend:  func() { sendDraft(store, draft, address) },
		OnStop:  func() { store.Interrupt(address) },
		Triggers: []chat.Trigger{{
			Text: "/", AtStart: true, Label: "Commands",
			Suggest: func(query string) []chat.Suggestion {
				var rows []chat.Suggestion
				for _, c := range commands {
					if strings.HasPrefix(c.name, query) || strings.Contains(c.name, query) {
						rows = append(rows, chat.Suggestion{SuggestItem: base.SuggestItem{ID: c.name, Label: "/" + c.name, Detail: c.desc}, Icon: lucide.Slash})
					}
				}
				return rows
			},
			OnAccept: func(row chat.Suggestion, _ int) string { return "/" + row.ID + " " },
		}},
		Accessory: func(cx *core.Scope) core.Node {
			muted := ui.ColorsOf(cx).Muted()
			return ui.Text("Tab ↹ to accept · / for commands", 11, ui.Regular, func() core.Color { return muted })
		},
		State:  state,
		TestID: "composer",
	}
}

// sendDraft sends the draft: a slash command marked local runs in
// HerdrGo, otherwise the text goes to the agent as typed.
func sendDraft(store *herd.Store, draft *core.Signal[string], address string) {
	text := strings.TrimSpace(draft.Get())
	draft.Set("")
	if text == "" {
		return
	}
	if strings.HasPrefix(text, "/") {
		name := strings.TrimPrefix(strings.SplitN(text, " ", 2)[0], "/")
		for _, c := range slashCommands {
			if c.name == name && c.local != nil {
				c.local(store, address)
				return
			}
		}
	}
	store.Send(text)
}
