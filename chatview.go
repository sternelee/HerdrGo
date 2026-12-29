package main

// The Chat view: an agent's terminal as a conversation, on ui/chat. Each
// of the user's prompts is a turn; the tools and prose between it and the
// reply fold behind a "Worked for 22s" row, the reply renders as Markdown,
// and the composer offers slash commands after "/".

import (
	"fmt"
	"hash/fnv"
	"strings"
	"time"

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

// resetChatState starts the conversation and command-menu state fresh for
// a new root (one app per process, several roots in tests).
func resetChatState() {
	chatStates = map[string]*chat.ConversationState{}
	slashStates = map[string]*slashState{}
}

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
// carry a copy action and links that open outside the app. streaming
// keeps the parser incremental so a reply arriving while the agent works
// only renders the block it is writing.
func chatMarkdown(cx *core.Scope, md func() string, streaming bool) core.Node {
	hl := highlight.New(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return textview.TextView{MarkdownFunc: md, Selectable: true, OpenLinks: true,
			Options:              textview.Options{Streaming: streaming},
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

// turnItem identifies one turn in the transcript's keyed list: the index
// keeps its row, and the revision changes only when the turn's content
// does, so a streaming last turn rebuilds alone while the completed ones
// stay mounted (their Markdown is not parsed again on every poll).
type turnItem struct {
	Index   int
	Rev     uint64
	Running bool
	Name    string
}

// turnData is what a turn's row reads when it builds: the latest parsed
// turns, replaced as the screen changes. It is plain memory, not a signal,
// so a row that does not rebuild reads no reactive dependency.
type turnData struct {
	turns []herd.Turn
	glyph func() *core.SVG
}

// turnRev hashes a turn's content so a row rebuilds only when it changed.
func turnRev(tu *herd.Turn) uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00%d\x00%v\x00%v\x00", tu.Prompt, tu.Thought, tu.Final, tu.Elapsed, tu.Spent, tu.Done, tu.Failed)
	for _, st := range tu.Steps {
		fmt.Fprintf(h, "%d\x00%v\x00%v\x00%s\x00%s\x00%s\x00", st.Kind, st.Failed, st.Copy, st.Text, st.Lang, strings.Join(st.Output, "\n"))
	}
	return h.Sum64()
}

// chatConversation is the open agent's transcript as turns.
func chatConversation(cx *core.Scope, store *herd.Store, address string) core.Node {
	state := chatState(cx, address)
	data := &turnData{}
	items := func() []turnItem {
		store.Age.Get()
		if !store.ScreenLoaded(address) {
			data.turns = nil
			return nil
		}
		tr := herd.ParseTranscript(store.ScreenOf(address))
		data.turns = tr.Turns
		// Read the agent's name and glyph here, in the reactive items
		// pass, so a turn's row holds a static func and does not watch
		// the terminal list itself (which updates as the agent prints).
		name := terminalDisplayName(store.Terminal(address))
		if name == "" {
			name = address
		}
		svg := terminalGlyph(store, address)
		data.glyph = func() *core.SVG { return svg }
		out := make([]turnItem, len(tr.Turns))
		running := tr.Running()
		for i := range tr.Turns {
			out[i] = turnItem{Index: i, Rev: turnRev(&tr.Turns[i]), Running: running && i == len(tr.Turns)-1, Name: name}
		}
		return out
	}
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Overflow: core.Hidden}, Children: []core.Node{
		// ui/chat pads the transcript 22 pt at the top for a page under a
		// title bar; under the pane header the first bubble then floats
		// too far down. Take the surplus back.
		core.View{Style: core.Style{Margin: core.Edges{Top: core.Points(-14)}}},
		chat.Conversation{
			State:     state,
			TestID:    "transcript",
			JumpLabel: "Jump to latest",
			Children: []core.Node{
				// Only the empty state when the screen has been read and holds
				// no turn yet: before the first read nothing shows, so the view
				// does not flash "No messages yet.".
				core.Show{
					When: func() bool {
						store.Age.Get()
						if !store.ScreenLoaded(address) {
							return false
						}
						return len(herd.ParseTranscript(store.ScreenOf(address)).Turns) == 0
					},
					Then: func(cx *core.Scope) core.Node {
						return core.Text{Content: "No messages yet.", Style: core.Style{FontSize: 13, Color: ui.ColorsOf(cx).Muted(), Padding: core.Symmetric(24, 0)}}
					},
				},
				core.Each(items,
					func(it turnItem) int { return it.Index },
					func(cx *core.Scope, item func() turnItem, _ func() int) core.Node {
						it := item()
						if it.Index < 0 || it.Index >= len(data.turns) {
							return core.View{}
						}
						return chatTurn(state, store, address, &data.turns[it.Index], it.Running, it.Name, data.glyph)
					}),
			},
		},
	}}
}

// chatTurn is one prompt and its response. name and glyph are the agent's
// own, read when the row builds so the row subscribes to no terminal
// signal of its own (which would rebuild every turn on each terminal
// update while an agent prints).
func chatTurn(state *chat.ConversationState, store *herd.Store, address string, tu *herd.Turn, running bool, name string, glyph func() *core.SVG) chat.Turn {
	steps := turnSteps(tu)
	thought := tu.Thought
	elapsed := time.Duration(tu.Elapsed) * time.Second
	status := chat.Completed
	if running {
		status = chat.Running
	}
	if name == "" {
		name = address
	}
	return chat.Turn{
		Status:       func() chat.Status { return status },
		Conversation: state,
		TestID:       "turn",
		User:         chat.Author{Name: "You"},
		Agent:        chat.Author{Name: name, Icon: glyph},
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
		Final:    func(cx *core.Scope) core.Node { return chatMarkdown(cx, func() string { return tu.Final }, running) },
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
				return chatMarkdown(cx, func() string { return text }, false)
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
					return chatMarkdown(cx, func() string { return "```" + lang + "\n" + text + "\n```" }, false)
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

// slashState is the slash-command menu's state per agent address: the
// highlighted row, the draft Escape closed it at, and the composer's ref
// so accepting a command puts the focus back in the editor.
type slashState struct {
	index       *core.Signal[int]
	dismissedAt *core.Signal[string]
	ref         *core.Ref
}

var slashStates = map[string]*slashState{}

func slashStateOf(cx *core.Scope, address string) *slashState {
	if s, ok := slashStates[address]; ok {
		return s
	}
	s := &slashState{
		index:       core.NewSignal(cx, 0),
		dismissedAt: core.NewSignal(cx, ""),
		ref:         &core.Ref{},
	}
	slashStates[address] = s
	return s
}

// slashQuery is the draft's command query when the composer holds a
// command being typed: "/" alone is "", "/rev" is "rev". ok is false when
// the draft is not a command (it has text before the slash or a space
// after it, so the command's arguments are being typed).
func slashQuery(draft string) (query string, ok bool) {
	if !strings.HasPrefix(draft, "/") || strings.ContainsAny(draft, " \t\n") {
		return "", false
	}
	return draft[1:], true
}

// matchCommands filters the command list by query: a name that starts
// with it, or, when none does, a name that contains it.
func matchCommands(commands []slashCommand, query string) []slashCommand {
	if query == "" {
		return commands
	}
	q := strings.ToLower(query)
	var prefix, contains []slashCommand
	for _, c := range commands {
		name := strings.ToLower(c.name)
		switch {
		case strings.HasPrefix(name, q):
			prefix = append(prefix, c)
		case strings.Contains(name, q):
			contains = append(contains, c)
		}
	}
	if len(prefix) > 0 {
		return prefix
	}
	return contains
}

// chatComposer is the composer: the draft, the slash-command menu that
// opens above the card while a "/" command is typed, Send and Stop.
func chatComposer(cx *core.Scope, store *herd.Store, address string, draft *core.Signal[string], state *chat.ConversationState) core.Node {
	// The agent is working while its last turn has no summary line yet;
	// the terminal prints one when the turn ends.
	running := func() bool { return herd.ParseTranscript(store.ScreenOf(address)).Running() }
	st := slashStateOf(cx, address)
	commands := agentCommands(store, address)

	accept := func(c slashCommand, run bool) {
		if run {
			draft.Set("/" + c.name)
			sendDraft(store, draft, address)
		} else {
			draft.Set("/" + c.name + " ")
		}
		st.index.Set(0)
		st.ref.Focus()
	}

	field := chat.Composer{
		Draft: draft.Get,
		OnDraftChange: func(v string) {
			// Typing filters the list: start again at the first row and
			// reopen a menu Escape closed.
			st.index.Set(0)
			st.dismissedAt.Set("")
			draft.Set(v)
		},
		Label: "Message", PlaceholderFunc: func() string { return narrowPlaceholder(cx) },
		SendLabel: "Send", StopLabel: "Stop",
		Running: running,
		OnSend:  func() { sendDraft(store, draft, address) },
		OnStop:  func() { store.Interrupt(address) },
		Accessory: func(cx *core.Scope) core.Node {
			muted := ui.ColorsOf(cx).Muted()
			return ui.Text("Type / for commands", 11, ui.Regular, func() core.Color { return muted })
		},
		Ref:    st.ref,
		State:  state,
		TestID: "composer",
	}

	menu := core.Show{
		When: func() bool {
			q, ok := slashQuery(draft.Get())
			if !ok || draft.Get() == st.dismissedAt.Get() {
				return false
			}
			return len(matchCommands(commands, q)) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				q, _ := slashQuery(draft.Get())
				rows := matchCommands(commands, q)
				highlighted := func() int {
					i := st.index.Get()
					if i < 0 {
						return 0
					}
					if i >= len(rows) {
						return len(rows) - 1
					}
					return i
				}
				cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() {
					st.index.Set((highlighted() + 1) % len(rows))
				})
				cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() {
					st.index.Set((highlighted() - 1 + len(rows)) % len(rows))
				})
				cx.OnKeyWith("tab", core.KeyOptions{When: core.KeyAlways}, func() {
					accept(rows[highlighted()], false)
				})
				cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, func() {
					accept(rows[highlighted()], true)
				})
				cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
					st.dismissedAt.Set(draft.Get())
					st.ref.Focus()
				})
				return slashMenu(cx, rows, highlighted, func(i int) { accept(rows[i], true) })
			})
		},
	}

	return core.View{Style: core.Style{Direction: core.Column, Gap: 6}, Children: []core.Node{menu, field}}
}

// slashMenu is the command list above the composer: a titled panel with
// one row per command (icon, name, description), the highlighted row
// tinted, and a key hint along the bottom.
func slashMenu(cx *core.Scope, rows []slashCommand, highlighted func() int, run func(i int)) core.Node {
	c := ui.ColorsOf(cx)
	items := make([]core.Node, 0, len(rows))
	for idx, cmd := range rows {
		idx, cmd := idx, cmd
		iconTint := func() core.Color {
			if idx == highlighted() {
				return c.Accent()
			}
			return c.Muted()
		}
		badge := core.View{
			StyleFunc: func() core.Style {
				bg := c.Raised()
				if idx == highlighted() {
					bg = ui.Alpha(c.Accent(), 0.14)
				}
				return core.Style{Width: core.Pt(22), Height: core.Pt(22), CornerRadius: 6,
					AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: bg}
			},
			Children: []core.Node{ui.Icon(lucide.Terminal, 12, iconTint)},
		}
		row := core.View{
			TestID:  "slash-row-" + cmd.name,
			OnPress: func(core.PressEvent) { run(idx) },
			StyleFunc: func() core.Style {
				st := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
					Padding: core.Symmetric(5, 8), CornerRadius: 7}
				if idx == highlighted() {
					st.Background = ui.Alpha(c.Accent(), 0.10)
				}
				return st
			},
			Children: []core.Node{
				badge,
				core.Text{Content: "/" + cmd.name, Style: core.Style{FontFamily: ui.Mono, FontSize: 13, FontWeight: ui.Semibold, Color: c.Text()}, MaxLines: 1},
				core.Text{Content: cmd.desc, Style: core.Style{FontSize: 12, Color: c.Muted(), FlexGrow: 1, FlexShrink: core.Shrink(1)}, MaxLines: 1},
				core.Show{When: func() bool { return idx == highlighted() }, Then: func(cx *core.Scope) core.Node {
					return ui.Icon(lucide.CornerDownLeft, 13, func() core.Color { return c.Muted() })
				}},
			},
		}
		items = append(items, row)
	}
	header := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)}, Children: []core.Node{
		ui.Icon(lucide.Command, 12, func() core.Color { return c.Muted() }),
		ui.Text("Commands", 11, ui.Semibold, func() core.Color { return c.Muted() }),
		core.View{Style: core.Style{FlexGrow: 1}},
		ui.Text("↑↓ choose · Tab complete · ↵ run · Esc close", 11, ui.Regular, func() core.Color { return c.Muted() }),
	}}
	return core.View{
		TestID: "slash-commands",
		Style: core.Style{Background: c.Surface(), BorderWidth: 1, BorderColor: c.Border(), CornerRadius: 12,
			Padding: core.All(5), Gap: 1, Overflow: core.Hidden},
		Children: []core.Node{
			header,
			// The list scrolls past a bound so a phone keeps some of the
			// transcript in view while the menu is open.
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(320)}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Column, Gap: 1}, Children: items},
			}},
		},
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
