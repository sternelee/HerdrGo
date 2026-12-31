package main

// The Chat view: an agent's terminal as a conversation, on ui/chat. Each
// of the user's prompts is a turn; the tools and prose between it and the
// reply fold behind a "Worked for 22s" row, the reply renders as Markdown,
// and the composer offers slash commands after "/".

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strconv"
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

// turnItem identifies the transcript for the keyed list: the index keeps
// the row, and the revision changes only when a turn's content does, so
// a streaming last turn rebuilds alone while the completed ones stay
// mounted (their Markdown is not parsed again on every poll).
type turnItem struct {
	Index int
	Rev   uint64
}

// turnData is what the transcript row reads when it builds: the latest
// parsed turns, replaced as the screen changes. It is plain memory, not a
// signal, so the row reads its reactive dependency through items alone.
type turnData struct {
	turns   []herd.Turn
	running bool
	// steps caches a turn's built chat steps by the turn's content
	// revision: a poll that only extends the last turn does not rebuild
	// the completed turns' steps (activities, Markdown closures and maps)
	// along with it.
	steps map[uint64]cachedSteps
}

type cachedSteps struct {
	steps    func() []chat.Step
	proseIDs map[string]bool
}

// stepsOf builds a turn's steps once per content revision.
func (d *turnData) stepsOf(tu *herd.Turn) (func() []chat.Step, map[string]bool) {
	rev := turnRev([]herd.Turn{*tu})
	if d.steps != nil {
		if c, ok := d.steps[rev]; ok {
			return c.steps, c.proseIDs
		}
	}
	steps, proseIDs := turnSteps(tu)
	if d.steps == nil {
		d.steps = map[uint64]cachedSteps{}
	}
	// Keep the cache small: entries whose turn has changed are dropped
	// when it grows past the transcript's size.
	if len(d.steps) > len(d.turns)+8 {
		d.steps = map[uint64]cachedSteps{}
	}
	d.steps[rev] = cachedSteps{steps: steps, proseIDs: proseIDs}
	return steps, proseIDs
}

// turnRev hashes the whole transcript so the one row rebuilds only when
// something in it changed.
func turnRev(turns []herd.Turn) uint64 {
	h := fnv.New64a()
	// Bytes are written directly: formatting every field (the previous
	// version's Fprintf) dominated the cost of hashing a long transcript,
	// which the chat does on every screen change.
	var scratch [24]byte
	put := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	num := func(n int) {
		h.Write(strconv.AppendInt(scratch[:0], int64(n), 10))
		h.Write([]byte{0})
	}
	flag := func(v bool) {
		if v {
			h.Write([]byte{1, 0})
		} else {
			h.Write([]byte{0, 0})
		}
	}
	for i := range turns {
		tu := &turns[i]
		put(tu.Prompt)
		put(tu.Thought)
		put(tu.Final)
		num(tu.Elapsed)
		num(tu.Spent)
		flag(tu.Done)
		flag(tu.Failed)
		flag(tu.Interrupted)
		for _, st := range tu.Steps {
			num(int(st.Kind))
			flag(st.Failed)
			flag(st.Copy)
			put(st.Text)
			put(st.Lang)
			for _, line := range st.Output {
				put(line)
			}
			h.Write([]byte{0})
		}
	}
	return h.Sum64()
}

// chatConversation is the open agent's transcript as turns.
//
// ui/chat's Conversation spaces its rows 48 pt apart and gives each
// chat.Turn a 16 pt inner gap, both fixed, for a page of long replies. A
// terminal transcript is denser, so the whole transcript is one keyed
// row that lays its turns out itself with tighter gaps: the
// Conversation still scrolls and follows the latest turn, and the turn
// parts are ui/chat's own (bubbles, activities, reasoning).
func chatConversation(cx *core.Scope, store *herd.Store, address string) core.Node {
	state := chatState(cx, address)
	data := &turnData{}
	items := func() []turnItem {
		store.Age.Get()
		if !store.ScreenLoaded(address) {
			data.turns = nil
			return nil
		}
		tr := store.TranscriptOf(address)
		data.turns = tr.Turns
		data.running = tr.Running()
		if len(tr.Turns) == 0 {
			return nil
		}
		return []turnItem{{Index: 0, Rev: turnRev(tr.Turns)}}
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
				core.Show{
					When: func() bool {
						store.Age.Get()
						tr := store.TranscriptOf(address)
						// A dialog at the screen's end is a message of
						// the agent's: the conversation is not empty.
						return store.ScreenLoaded(address) && len(tr.Turns) == 0 && tr.Pending == nil
					},
					Then: func(cx *core.Scope) core.Node {
						return core.Text{Content: "No messages yet.", Style: core.Style{FontSize: 13, Color: ui.ColorsOf(cx).Muted(), Padding: core.Symmetric(24, 0)}}
					},
				},
				core.Each(items,
					func(it turnItem) int { return it.Index },
					func(cx *core.Scope, item func() turnItem, _ func() int) core.Node {
						// Each keeps this row for the one key and updates
						// its item; the column is rebuilt by a Dynamic that
						// reads the item, so a new screen (a bumped revision)
						// lays the fresh turns out again.
						return core.Dynamic(func(cx *core.Scope) core.Node {
							item()
							return transcriptColumn(cx, state, store, address, data)
						})
					}),
				// A dialog at the screen's end with no turn of its own
				// (the folder-trust prompt before the first prompt): it
				// follows the turns, where the agent's next reply would
				// go. It reads the age so a new screen lays it out again.
				core.Dynamic(func(cx *core.Scope) core.Node {
					store.Age.Get()
					p := store.TranscriptOf(address).Pending
					if p == nil {
						return core.View{}
					}
					return choiceCard(cx, store, address, p, "choice")
				}),
			},
		},
	}}
}

// transcriptGap is the space between two turns.
const transcriptGap core.Points = 10

// transcriptColumn lays the turns out with the app's own spacing.
// rowOf identifies one turn in the column: the index keeps its row, and
// the revision changes only when that turn's content (or its running
// state) does, so a poll that grows only the last turn leaves the other
// turns' rows mounted, their Markdown included.
type rowOf struct {
	Index   int
	Rev     uint64
	Running bool
}

func transcriptColumn(cx *core.Scope, state *chat.ConversationState, store *herd.Store, address string, data *turnData) core.Node {
	items := func() []rowOf {
		out := make([]rowOf, len(data.turns))
		for i := range data.turns {
			tu := &data.turns[i]
			rev := turnRev([]herd.Turn{*tu})
			running := data.running && i == len(data.turns)-1
			if running {
				rev++
			}
			out[i] = rowOf{Index: i, Rev: rev, Running: running}
		}
		return out
	}
	return core.View{Style: core.Style{Direction: core.Column, Gap: transcriptGap, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Each(items, func(r rowOf) int { return r.Index },
			func(cx *core.Scope, item func() rowOf, _ func() int) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node {
					r := item()
					if r.Index < 0 || r.Index >= len(data.turns) {
						return core.View{}
					}
					return transcriptTurn(cx, state, store, address, &data.turns[r.Index], r.Running, data)
				})
			}),
	}}
}

// choiceCard is a dialog the agent waits on, drawn where its reply would
// go: the lines that introduce it, one button per row (the highlighted
// one marked with a dot and an accent ring), the rows it scrolls past,
// the "←/→ to adjust" control, and the agent's own key hint with
// Cancel. Picking a row answers the agent with the keys its terminal
// would take (pickChoice).
func choiceCard(cx *core.Scope, store *herd.Store, address string, st *herd.Step, testID string) core.Node {
	c := ui.ColorsOf(cx)
	var children []core.Node
	for i, p := range st.Prompt {
		// The first line is the dialog's title; the rest is its text.
		st := core.Style{FontSize: 13, Color: c.Text()}
		if i == 0 {
			st.FontWeight = core.FontWeightSemibold
			st.FontSize = 14
		}
		children = append(children, core.Text{Content: p, Selectable: core.SelectableOn, Style: st})
	}
	if len(st.Prompt) > 0 {
		children = append(children, core.View{Style: core.Style{Height: core.Pt(4)}})
	}
	if len(st.Options) == 0 {
		// The rows scrolled off the screen: say so, and offer the keys.
		children = append(children, core.Text{Content: "The agent is waiting for a choice. Answer it in the terminal.",
			Style: core.Style{FontSize: 12.5, Color: c.Muted()}})
	}
	for i, opt := range st.Options {
		label, detail := choiceRowParts(opt)
		current := st.Selected == i
		var row []core.Node
		if st.Numbered() && i < len(st.Numbers) && st.Numbers[i] > 0 {
			row = append(row, core.Text{Content: strconv.Itoa(st.Numbers[i]),
				Style: core.Style{FontSize: 12, FontFamily: ui.Mono, Color: c.Muted(), MinWidth: core.Pt(20)}})
		} else {
			// The highlighted row's dot, where a number would be: the
			// accent on the highlighted row, faint elsewhere.
			dot := c.Faint()
			if current {
				dot = c.Accent()
			}
			row = append(row, core.View{Style: core.Style{Width: core.Pt(20), AlignItems: core.AlignStart}, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.Edges{Top: 5}}, Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: dot}},
				}},
			}})
		}
		row = append(row, core.Text{Content: label, Selectable: core.SelectableOn,
			Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: c.Text(), FlexGrow: 1, MinWidth: core.Pt(0)}})
		if detail != "" {
			row = append(row, core.Text{Content: detail, Selectable: core.SelectableOn, MaxLines: 1,
				Style: core.Style{FontSize: 12, Color: c.Muted(), MaxWidth: core.Pct(42), FlexShrink: core.Shrink(1)}})
		}
		i := i
		ring := c.Border()
		if current {
			ring = c.Accent()
		}
		children = append(children, base.Button{
			TestID: fmt.Sprintf("choice-pick-%d", i),
			Label:  label,
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
				Padding: core.Symmetric(7, 12), CornerRadius: 8, BorderWidth: 1, BorderColor: ring,
				Background: c.Raised(), Cursor: core.CursorPointer},
			OnPress:  func(core.PressEvent) { pickChoice(store, address, st, i) },
			Children: row,
		})
	}
	if st.More > 0 {
		children = append(children, core.Text{Content: fmt.Sprintf("%d more · scroll the list in the terminal", st.More),
			Style: core.Style{FontSize: 12, Color: c.Muted()}})
	}
	if st.Widget != "" {
		children = append(children, core.Text{Content: st.Widget, Style: core.Style{FontSize: 12, Color: c.Muted()}})
	}
	children = append(children, hStack(core.Style{Gap: 8, AlignItems: core.AlignCenter}, []core.Node{
		core.Text{Content: st.Text, Style: core.Style{FontSize: 11.5, Color: c.Muted(), FlexGrow: 1, MinWidth: core.Pt(0)}, MaxLines: 2},
		ui.Button{Text: "Cancel", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TestID: "choice-cancel",
			OnPress: func() { store.GridInput(address, "escape") }},
	}))
	return chat.Message{Children: []core.Node{core.View{TestID: testID, Style: core.Style{Direction: core.Column, Gap: 6}, Children: children}}}
}

// choiceRowParts splits a dialog row into its label and the detail the
// agent pushed to the right of it ("Default (recommended)      Use the
// default model…" or "Theme       Auto ›"): the gap is four or more
// spaces; a trailing "›" or "✔" is the agent's marker, not the label.
func choiceRowParts(row string) (label, detail string) {
	row = strings.TrimRight(row, " ")
	// The agent's check mark is its highlighted-row marker; the card
	// rings that row instead.
	row = strings.TrimSuffix(row, "✔")
	row = strings.TrimRight(row, " ")
	if i := strings.Index(row, "›"); i >= 0 && strings.TrimSpace(row[i+1:]) == "" {
		row = strings.TrimSpace(strings.TrimSuffix(row, "›"))
	}
	parts := choiceGapRe.Split(row, 2)
	label = strings.TrimSpace(parts[0])
	if len(parts) == 2 {
		detail = strings.TrimSpace(parts[1])
	}
	if detail == "✔" {
		detail = ""
	}
	return label, detail
}

var choiceGapRe = regexp.MustCompile(`\s{3,}`)

// pickChoice answers a dialog: move the agent's cursor from its
// highlighted row to row i (down or up, whichever is shorter) and press
// enter. A numbered list takes the row's number where it is a single
// digit, which Claude Code and codex accept; the cursor is moved for
// the rest.
func pickChoice(store *herd.Store, address string, st *herd.Step, i int) {
	if i < 0 || i >= len(st.Options) {
		return
	}
	if st.Numbered() && i < len(st.Numbers) && st.Numbers[i] > 0 && st.Numbers[i] <= 9 {
		store.GridInput(address, strconv.Itoa(st.Numbers[i]))
		return
	}
	d := i - st.Selected
	key := "down"
	if d < 0 {
		key, d = "up", -d
	}
	for ; d > 0; d-- {
		store.GridInput(address, key)
	}
	store.GridInput(address, "enter")
}

// transcriptTurn is one prompt and its response, at the app's spacing:
// the prompt bubble, the reasoning (folded), the work folded behind a
// summary row, the reply, and under it the actions. A running turn ends
// with a working row instead of folding.
func transcriptTurn(cx *core.Scope, state *chat.ConversationState, store *herd.Store, address string, tu *herd.Turn, running bool, data *turnData) core.Node {
	c := ui.ColorsOf(cx)
	steps, proseIDs := data.stepsOf(tu)
	thought := tu.Thought
	elapsed := time.Duration(tu.Elapsed) * time.Second
	foldOpen := core.NewSignal(cx, false)
	hasSteps := len(tu.Steps) > 0
	hasFinal := tu.Final != ""
	foldable := !running && hasFinal && hasSteps

	// The prompt is a right-aligned bubble with no signature: the bubble's
	// position already says whose side of the conversation it is on.
	prompt := core.View{Style: core.Style{AlignItems: core.AlignEnd}, Children: []core.Node{
		chat.Message{Outgoing: true, Children: []core.Node{chat.Bubble{Children: []core.Node{
			core.Text{Content: tu.Prompt, Selectable: core.SelectableOn, TestID: "prompt"},
		}}}},
	}}

	var children []core.Node
	children = append(children, prompt)
	if thought != "" {
		children = append(children, chat.Reasoning{Text: func() string { return thought }, Status: func() chat.Status { return chat.Completed },
			Elapsed: func() time.Duration { return elapsed }, Conversation: state, TestID: "reasoning"})
	}
	if hasSteps {
		summary := "Worked for " + shortDuration(elapsed)
		if tu.Elapsed == 0 {
			summary = "Worked"
		}
		if tu.Failed {
			summary += " · a step failed"
		}
		if foldable {
			children = append(children, foldRow(cx, summary, foldOpen, state))
		}
		children = append(children, core.Show{When: func() bool { return running || foldOpen.Get() }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Column, Gap: 6, Padding: core.Edges{Left: 14}, Borders: core.Edges{Left: 1},
				BorderColors: core.EdgeColors{Left: c.Border()}},
				Children: []core.Node{core.Each(stepRows(steps, proseIDs), func(r stepRow) string { return r.ID },
					func(cx *core.Scope, r func() stepRow, _ func() int) core.Node {
						row := r()
						if row.Prose {
							// A prose row shows its Markdown as is.
							return core.Dynamic(func(cx *core.Scope) core.Node {
								a := row.Activity()
								if a.Content == nil {
									return core.View{}
								}
								return a.Content(cx)
							})
						}
						return chat.ActivityRow{Activity: row.Activity, Conversation: state}
					})}}
		}})
	}
	if tu.Choice != nil {
		// A dialog the agent stopped on: its rows are buttons, and the
		// turn is open until one is picked.
		children = append(children, choiceCard(cx, store, address, tu.Choice, "choice"))
	}
	if running {
		children = append(children, workingRow(cx))
	} else if hasFinal {
		md := tu.Final
		if note := failureNote(tu); note != "" {
			md += "\n\n*" + note + "*"
		}
		children = append(children, chat.Message{Children: []core.Node{chatMarkdown(cx, func() string { return md }, running)}})
	}
	if !running && hasFinal {
		children = append(children, core.View{Style: core.Style{Direction: core.Row, Gap: 4}, Children: []core.Node{
			chat.IconAction{Icon: lucide.Copy, Label: "Copy reply", OnPress: func() { cx.SetClipboard(tu.Final) }},
			chat.IconAction{Icon: lucide.Terminal, Label: "Show terminal", OnPress: func() { store.ShowTerminal(address) }},
		}})
	}
	return core.View{TestID: "turn", Style: core.Style{Direction: core.Column, Gap: 6, MinWidth: core.Pt(0)}, Children: children}
}

// stepRow is one line of a turn's folded work: a prose message between
// tools, or a single tool activity.
type stepRow struct {
	ID       string
	Prose    bool
	Activity func() chat.Activity
}

// stepRows flattens the turn's steps into rows, one per activity, so the
// folded list lays them out with the app's own gap.
func stepRows(steps func() []chat.Step, proseIDs map[string]bool) func() []stepRow {
	return func() []stepRow {
		var out []stepRow
		for _, st := range steps() {
			for i, a := range st.Activities {
				a := a
				out = append(out, stepRow{ID: fmt.Sprintf("%s-%d", st.ID, i), Prose: proseIDs[a.ID], Activity: func() chat.Activity { return a }})
			}
		}
		return out
	}
}

// foldRow is the divider-centred summary of a completed turn's work,
// which opens and closes the steps on a press.
func foldRow(cx *core.Scope, label string, open *core.Signal[bool], state *chat.ConversationState) core.Node {
	c := ui.ColorsOf(cx)
	divider := func() core.Node {
		return core.View{StyleFunc: func() core.Style { return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: c.Border()} }}
	}
	button := core.View{
		TestID:  "turn-fold",
		OnPress: func(core.PressEvent) { open.Set(!open.Get()); state.StopFollowing() },
		Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(2, 6), CornerRadius: 6, Hover: &core.Style{Background: c.Hover()}},
		Children: []core.Node{
			ui.Text(label, 13, ui.Medium, func() core.Color { return c.Muted() }),
			core.Dynamic(func(cx *core.Scope) core.Node {
				icon := lucide.ChevronRight
				if open.Get() {
					icon = lucide.ChevronDown
				}
				return ui.Icon(icon, 11, func() core.Color { return c.Muted() })
			}),
		}}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
		divider(), button, divider(),
	}}
}

// workingRow is the live indicator at the end of a running turn.
func workingRow(cx *core.Scope) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{TestID: "working", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
		ui.Text("Working", 13, ui.Medium, func() core.Color { return c.Muted() }),
	}}
}

// failureNote is the line a failed turn shows under its reply: what
// failed, in the agent's own terms.
func failureNote(tu *herd.Turn) string {
	if !tu.Failed {
		return ""
	}
	if tu.Interrupted {
		return "Conversation interrupted."
	}
	return "A stop hook failed after this reply."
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
func turnSteps(tu *herd.Turn) (func() []chat.Step, map[string]bool) {
	proseIDs := map[string]bool{}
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
			// Prose between tools is a row of its own, rendered as
			// Markdown, not an expandable tool.
			flush()
			text := s.Text
			steps = append(steps, chat.Step{ID: fmt.Sprintf("prose-%d", i), Activities: []chat.Activity{{
				ID: fmt.Sprintf("prose-%d", i), Status: chat.Completed,
				Content: func(cx *core.Scope) core.Node { return chatMarkdown(cx, func() string { return text }, false) },
			}}})
			proseIDs[fmt.Sprintf("prose-%d", i)] = true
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
	return func() []chat.Step { return steps }, proseIDs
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
	running := func() bool { return store.TranscriptOf(address).Running() }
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
