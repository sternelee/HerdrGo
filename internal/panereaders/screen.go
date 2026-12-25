package panereaders

// What an agent's screen says, ported from alma's server-go/internal/herdr
// (prompt.ts's screen parts, core-status.ts's waitsOnPerson and
// showsChoice, ompApproval) so a pane the core reports idle, done or
// blocked can be read again: is a question or an approval up, is the
// composer showing, is a model picker open.
//
// JavaScript's \s, ., trim and /i are spelled out: Go's differ. Golden-
// tested against alma's testdata/coreturn-cases.json (golden_test.go).

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	crlf = regexp.MustCompile(`\r?\n`)

	// optionRe is a numbered choice row ("❯ 1. Yes").
	optionRe = regexp.MustCompile(`^([❯›>]` + jsS + `*)?([0-9]{1,2})[.)]` + jsS + `+(` + jsDot + `+)$`)
	// hintRe is HINT: the keys line under a dialog's choices.
	hintRe = regexp.MustCompile(`(\b(` + ci("enter") + `|` + ci("return") + `)\b|⏎|↵)` + jsS + `*(` + ci("to") + jsS + `+)?(` +
		ci("select") + `|` + ci("confirm") + `|` + ci("continue") + `|` + ci("submit") + `|` + ci("choose") + `|` + ci("toggle") +
		`)\b|\b` + ci("esc") + `(` + ci("ape") + `)?\b` + jsS + `*(` + ci("to") + jsS + `+)?(` + ci("cancel") + `|` + ci("go back") + `|` +
		ci("back") + `|` + ci("close") + `|` + ci("dismiss") + `|` + ci("exit") + `|` + ci("skip") + `)\b`)
	parenRe     = regexp.MustCompile(`\([^()]*\)`)
	promptRowRe = regexp.MustCompile(`^[>❯›](` + jsS + `|$)`)
	// agyTaskRe is AGY_TASK: a row of agy's background tasks.
	agyTaskRe = regexp.MustCompile(`^[●○◉◌•]` + jsS + `*\[[0-9]{1,2}:[0-9]{2}(:[0-9]{2})?\]` + jsS)

	hcOpen = regexp.MustCompile(`<hc(` + jsS + `[^>]*)?>`)
	hcRule = regexp.MustCompile(`^[─━═]{3,}$`)

	// agyFooter is agy's footer when it gives no keys: "? for shortcuts",
	// or "Press up to edit queued messages" while a message waits.
	agyFooter = regexp.MustCompile(`^(\? for shortcuts|Press up to edit queued messages)\b`)

	// agyApprovalKeys is the keys row of agy's approval panel for a
	// subagent's call.
	agyApprovalKeys = regexp.MustCompile(`^ctrl\+k approve\b.*\balt\+j manage\b`)
)

// ci spells out JavaScript's /i (without u) for an ASCII word: Go's (?i)
// also folds ſ and K into s and k.
func ci(word string) string {
	var b strings.Builder
	for _, r := range word {
		if r >= 'a' && r <= 'z' {
			b.WriteString("[" + string(r) + string(r-32) + "]")
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// jsTrim is JavaScript's trim().
func jsTrim(s string) string { return TrimJS(s) }

// allIn reports whether every rune of s is in set.
func allIn(s, set string) bool {
	for _, r := range s {
		if !strings.ContainsRune(set, r) {
			return false
		}
	}
	return true
}

// isFrame: a box's side, or a space.
func isFrame(r rune) bool { return r == '│' || r == '┃' || r == '║' || IsJSSpace(r) }

// isRule: three or more of ─━═ and nothing else.
func isRule(t string) bool { return utf8.RuneCountInString(t) >= 3 && allIn(t, "─━═") }

// isBoxEdge is isBoxEdge: a rule, or a rounded box's top or bottom edge.
func isBoxEdge(t string) bool {
	if isRule(t) {
		return true
	}
	r := []rune(t)
	return len(r) >= 3 && (r[0] == '╭' || r[0] == '╰') && (r[len(r)-1] == '╮' || r[len(r)-1] == '╯') && allIn(string(r[1:len(r)-1]), "─━")
}

// trimEndJS is a row without its trailing spaces.
func trimEndJS(s string) string { return strings.TrimRightFunc(s, IsJSSpace) }

// BlankHcNotes is prompt.ts blankHcNotes: the rows of a HERDR Core note
// (`<hc>…</hc>`, which quotes another agent's screen) blanked; a note cut
// off by the input box ends at the box's rule.
func BlankHcNotes(lines []string) []string {
	var out []string
	inside := false
	for i, l := range lines {
		blank := false
		if inside {
			if hcRule.MatchString(strings.TrimFunc(l, isFrame)) {
				inside = false
			} else {
				blank = true
				inside = !strings.Contains(l, "</hc>")
			}
		} else if m := hcOpen.FindStringIndex(l); m != nil {
			blank = true
			inside = !strings.Contains(l[m[1]:], "</hc>")
		}
		if blank {
			if out == nil {
				out = append([]string(nil), lines...)
			}
			out[i] = ""
		}
	}
	if out == nil {
		return lines
	}
	return out
}

// InputBoxBelow is prompt.ts inputBoxBelow: whether the agent's input box
// shows below row end.
func InputBoxBelow(lines []string, end int) bool { return inputBoxBelow(lines, end) }

// UnderInputBox is prompt.ts underInputBox: whether hint row h is the
// footer of the agent's input box.
func UnderInputBox(lines []string, h int) bool { return underInputBox(lines, h) }

// inputBoxBelow is inputBoxBelow: the agent's input box shows below row end.
func inputBoxBelow(lines []string, end int) bool {
	t := make([]string, len(lines))
	for i, l := range lines {
		t[i] = strings.TrimFunc(l, isFrame)
	}
	for i := end + 1; i < len(t); i++ {
		if !isBoxEdge(t[i]) {
			continue
		}
		j := i + 1
		for j < len(t) && t[j] == "" {
			j++
		}
		if j >= len(t) || !promptRowRe.MatchString(t[j]) || optionRe.MatchString(t[j]) {
			continue
		}
		for k := j + 1; k < len(t) && k-i <= 10; k++ {
			if isBoxEdge(t[k]) {
				return true
			}
		}
	}
	return false
}

// underInputBox is underInputBox: the hint row h is the footer of the
// agent's input box.
func underInputBox(lines []string, h int) bool {
	trim := func(s string) string { return strings.TrimFunc(s, isFrame) }
	bottom := -1
	if strings.HasPrefix(trim(lines[h]), "───") {
		bottom = h
	} else {
		for i, seen := h-1, 0; i >= 0 && seen < 3; i-- {
			t := trim(lines[i])
			if t == "" {
				continue
			}
			seen++
			if isRule(t) {
				bottom = i
				break
			}
		}
	}
	for panels := 0; bottom >= 0 && panels < 3; panels++ {
		top := -1
		for i := bottom - 1; i >= 0 && bottom-i <= 10; i-- {
			if isRule(trim(lines[i])) {
				top = i
				break
			}
		}
		if top < 0 {
			return false
		}
		tasks := false
		for j := top + 1; j < bottom; j++ {
			t := trim(lines[j])
			if t == "" {
				continue
			}
			if agyTaskRe.MatchString(t) {
				tasks = true
				continue
			}
			if tasks {
				return false
			}
			return strings.HasPrefix(t, ">") || strings.HasPrefix(t, "❯") || strings.HasPrefix(t, "›")
		}
		if !tasks {
			return false
		}
		bottom = top
	}
	return false
}

// hintRow is the last line that gives the dialog's keys, among the last six
// with text; -1 for none.
func hintRow(lines []string) int {
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < 6; i-- {
		t := strings.TrimFunc(lines[i], isFrame)
		if t == "" {
			continue
		}
		seen++
		// A hint in brackets belongs to a status line: "⠋ Thinking... (Esc to cancel)".
		if hintRe.MatchString(parenRe.ReplaceAllString(t, "")) {
			return i
		}
	}
	return -1
}

// AgyApprovalRow is prompt.ts agyApprovalRow: the keys row of agy's
// approval panel when one stands right over its input box, -1 otherwise. A
// subagent's call waits in a "┃" bar with the input box still up under it,
// so the box says nothing of a question then.
func AgyApprovalRow(lines []string) int {
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-40; i-- {
		if !strings.HasPrefix(strings.TrimLeftFunc(lines[i], IsJSSpace), "┃") || !agyApprovalKeys.MatchString(strings.TrimFunc(lines[i], isFrame)) {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			t := strings.TrimFunc(lines[j], isFrame)
			if t == "" {
				continue
			}
			if isRule(t) {
				return i
			}
			return -1
		}
		return -1
	}
	return -1
}

// InputBoxShows is prompt.ts inputBoxShows: whether the screen ends in the
// agent's input box, its footer under it ("esc to cancel" while agy works,
// "? for shortcuts" when it is idle), so no dialog is up: one takes the
// input box's place.
func InputBoxShows(screen string) bool {
	lines := BlankHcNotes(crlf.Split(screen, -1))
	if AgyApprovalRow(lines) >= 0 || OmpApprovalRow(lines) >= 0 {
		return false
	}
	h := hintRow(lines)
	if h < 0 {
		for i := len(lines) - 1; i >= 0; i-- {
			t := strings.TrimFunc(lines[i], isFrame)
			if t == "" {
				continue
			}
			if agyFooter.MatchString(t) {
				h = i
			}
			break
		}
	}
	return h >= 0 && underInputBox(lines, h)
}

// DialogShows: a dialog's keys stand where the agent's input box would be
// ("↑/↓ Navigate · enter Confirm" under agy's trust question), with no
// input box under or around them.
func DialogShows(screen string) bool {
	lines := BlankHcNotes(crlf.Split(screen, -1))
	if AgyApprovalRow(lines) >= 0 || OmpApprovalRow(lines) >= 0 {
		return true
	}
	h := hintRow(lines)
	return h >= 0 && !underInputBox(lines, h) && !inputBoxBelow(lines, h)
}

// PickerOpen is core-status.ts pickerOpen: whether oh-my-pi or pi has a
// model/thinking picker open over its composer ("⎋ close", "↑/↓ models", or
// pi's "Enter to select · Ctrl+S to set as default · Escape/Ctrl+C to cancel").
func PickerOpen(screen string) bool {
	var rows []string
	for _, l := range crlf.Split(screen, -1) {
		if TrimJS(l) != "" {
			rows = append(rows, l)
		}
	}
	for _, r := range rows[max(0, len(rows)-3):] {
		if pickerHint.MatchString(r) {
			return true
		}
	}
	// pi's ModelSelectorComponent / ThinkingSelectorComponent sit above the
	// 3-line status footer (border + cwd + context/model) and advertise
	// "to set as default" alongside "to select" / "to cancel".
	for _, r := range rows[max(0, len(rows)-6):] {
		if pickerSetDefault.MatchString(r) && pickerActHint.MatchString(r) {
			return true
		}
	}
	// A narrow pane (the phone's) cuts the keys short of "⎋ close": the
	// /switch sheet is still known by its keys over its bottom edge.
	n := len(rows)
	return n >= 2 && pickerEdge.MatchString(TrimJS(rows[n-1])) && pickerKeys.MatchString(rows[n-2])
}

var (
	pickerHint       = regexp.MustCompile(`(?i)(?:⎋|\besc)[` + jsSpace + `]+close\b`)
	pickerEdge       = regexp.MustCompile(`^╰─.*╯$`)
	pickerKeys       = regexp.MustCompile(`^[│` + jsSpace + `]*↑/↓ models\b`)
	pickerSetDefault = regexp.MustCompile(`(?i)\bto[` + jsSpace + `]+set[` + jsSpace + `]+as[` + jsSpace + `]+default\b`)
	pickerActHint    = regexp.MustCompile(`(?i)\bto[` + jsSpace + `]+(?:select|cancel)\b`)
)

var (
	optionRow = regexp.MustCompile(`^[` + jsSpace + `]*(?:[│|][` + jsSpace + `]*)?(?:[❯›>][` + jsSpace + `]*)?(\d+)\.[` + jsSpace + `]+([^\n\r\x{2028}\x{2029}]*?)[` + jsSpace + `]*(?:│[^\n\r\x{2028}\x{2029}]*)?$`)
	yesWord   = regexp.MustCompile(`(?i)^(Yes|Allow|Approve|Proceed)\b`)
	noWord    = regexp.MustCompile(`(?i)^(No|Deny|Reject|Cancel)\b`)
)

// WaitsOnPerson is core-status.ts waitsOnPerson: whether the bottom of a
// screen asks the person to allow something, numbered or not.
func WaitsOnPerson(screen string) bool {
	own := strings.Join(BlankHcNotes(crlf.Split(screen, -1)), "\n")
	return numberedApproval(own) || ShowsChoice(own)
}

// numberedApproval: a numbered list whose first choice is a yes and a later
// one a no, with no input box under it.
func numberedApproval(screen string) bool {
	var rows []string
	for _, l := range crlf.Split(screen, -1) {
		l = trimEndJS(l)
		if TrimJS(l) != "" {
			rows = append(rows, l)
		}
	}
	bottom := rows[max(0, len(rows)-30):]
	yes := -1
	for i, r := range bottom {
		if m := optionRow.FindStringSubmatch(r); m != nil && m[1] == "1" && yesWord.MatchString(m[2]) {
			yes = i
			break
		}
	}
	if yes < 0 {
		return false
	}
	no := -1
	for i := yes + 1; i < len(bottom); i++ {
		if m := optionRow.FindStringSubmatch(bottom[i]); m != nil && noWord.MatchString(m[2]) {
			no = i
			break
		}
	}
	return no > yes && !InputBoxBelow(bottom, no)
}

var (
	choiceHint   = regexp.MustCompile(`(?i)(\b(enter|return)\b|⏎|↵)[` + jsSpace + `]*(to[` + jsSpace + `]+)?(select|confirm|continue|submit|choose|toggle)\b|\besc(ape)?\b[` + jsSpace + `]*(to[` + jsSpace + `]+)?(cancel|go back|back|close|dismiss|exit|skip)\b`)
	choiceCursor = regexp.MustCompile(`^([` + jsSpace + `]*)(?:[❯›→▶]|>)[` + jsSpace + `]+[^` + jsSpace + `]`)
	choiceMark   = regexp.MustCompile(`^[✓✔][` + jsSpace + `]+`)
	leadSpace    = regexp.MustCompile(`^[` + jsSpace + `]*`)
)

// stripFrameLeft is core-status.ts stripFrameLeft: a row without its
// box's left side.
func stripFrameLeft(s string) string {
	t := strings.TrimLeft(s, " ")
	for _, e := range []string{"│", "┃", "║"} {
		if strings.HasPrefix(t, e) {
			return t[len(e):]
		}
	}
	return s
}

// runeLen is a length in UTF-16 units, as JS counts it.
func runeLen(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// ShowsChoice is core-status.ts showsChoice: whether the bottom of a
// screen is a choice drawn without numbers, waiting for a key.
func ShowsChoice(screen string) bool {
	raw := crlf.Split(screen, -1)
	if OmpApprovalRow(raw) >= 0 {
		return true
	}
	hint := -1
	for i, seen := len(raw)-1, 0; i >= 0 && seen < 6; i-- {
		t := strings.TrimFunc(raw[i], isFrame)
		if t == "" {
			continue
		}
		seen++
		if choiceHint.MatchString(t) {
			hint = i
			break
		}
	}
	if hint < 0 || UnderInputBox(raw, hint) || InputBoxBelow(raw, hint) {
		return false
	}
	for i := hint - 1; i >= 0 && hint-i <= 24; i-- {
		line := stripFrameLeft(raw[i])
		m := choiceCursor.FindString(line)
		if m == "" {
			continue
		}
		// m ends in the label's first character: the label begins there.
		_, last := lastRune(m)
		prefix := m[:len(m)-last]
		col := runeLen(prefix)
		if k := choiceMark.FindString(line[len(prefix):]); k != "" {
			col += runeLen(k)
		}
		lead := func(j int) int { return runeLen(leadSpace.FindString(stripFrameLeft(raw[j]))) }
		levelWith := func(j int) bool {
			l := strings.TrimRightFunc(stripFrameLeft(raw[j]), isFrame)
			if TrimJS(l) == "" {
				return false
			}
			n := lead(j)
			if n == col {
				return true
			}
			rest := l[len(leadSpace.FindString(l)):]
			k := choiceMark.FindString(rest)
			return k != "" && n+runeLen(k) == col
		}
		wrapped := func(j int) bool { return col >= 2 && lead(j) == 0 && !levelWith(j) }
		for j := i + 1; j < hint; j++ {
			if strings.TrimFunc(raw[j], isFrame) == "" {
				continue
			}
			if levelWith(j) {
				return true
			}
			if wrapped(j) && strings.TrimFunc(raw[j-1], isFrame) != "" {
				continue
			}
			break
		}
		for j := i - 1; j >= 0; j-- {
			if strings.TrimFunc(raw[j], isFrame) == "" {
				continue
			}
			if levelWith(j) {
				return true
			}
			break
		}
		return false
	}
	return false
}

func lastRune(s string) (rune, int) {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] < 0x80 || s[i] >= 0xC0 {
			r := []rune(s[i:])
			return r[0], len(s) - i
		}
	}
	return 0, 0
}

// OmpApprovalRow is prompt.ts ompApprovalRow: the hints row of omp's framed
// tool-approval box when one stands over its composer, -1 otherwise.
func OmpApprovalRow(lines []string) int {
	_, row := parseOmpApproval(lines)
	return row
}

// ompApproval is the framed tool-approval box omp (oh-my-pi) draws, as
// far as reading it goes: its question, its keys line and its choices.
func ompApproval(lines []string) *ompPrompt {
	p, _ := parseOmpApproval(lines)
	return p
}

type ompChoiceKind uint8

const (
	ompChoiceKindApprove ompChoiceKind = iota + 1
	ompChoiceKindRemember
	ompChoiceKindDeny
)

type ompChoiceRow struct {
	kind     ompChoiceKind
	label    string
	selected bool
	checked  *bool
}

// ompPrompt is what omp's approval box says.
type ompPrompt struct {
	question string
	hints    string
	choices  []ompChoiceRow
	cursor   int
}

var (
	ompApprovalTopUniRe   = regexp.MustCompile(`^[╭┌]─` + jsS + `*(.*?)` + jsS + `*─+[╮┐]$`)
	ompApprovalTopASCIIRe = regexp.MustCompile(`^\+-` + jsS + `*(.*?)` + jsS + `*-+\+$`)
	ompApprovalHintsRe    = regexp.MustCompile(`(?:\bchoose\b.*\bselect\b|\bdeny and send\b|\bapprove\b.*\bdeny\b|\bapprove` + jsS + `*·)`)
	ompApprovalSelectRe   = regexp.MustCompile(`\b(?:choose|select|deny and send)\b`)
	ompApprovalDraftingRe = regexp.MustCompile(`\bdeny and send\b`)
	// The arrow and the checkbox glyphs omp draws are in the private use area.
	ompApprovalCursorRe   = regexp.MustCompile("^([❯›→▶➤>]|" + "\uf054" + `)` + jsS + `+([^` + jsS[1:] + jsDot + `*)$`)
	ompApprovalRememberRe = regexp.MustCompile("^(?:(☐|\\[ \\]|" + "\uf096" + ")|(☑|▣|\\[[xX]\\]|" + "\uf14a" + `))` + jsS + `+(Rem[^` + jsS[1:] + jsDot + `*)$`)
	ompApprovalApproveRe  = regexp.MustCompile(`^(?:Always` + jsS + `+)?Approve(?:\b|…|\.\.\.|$)`)
	ompApprovalDenyRe     = regexp.MustCompile(`^Deny(?:\b|…|\.\.\.|$)`)
)

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func isOmpApprovalBottom(t string) (ascii, ok bool) {
	if utf8.RuneCountInString(t) < 6 {
		return false, false
	}
	if strings.HasPrefix(t, "╰") && strings.HasSuffix(t, "╯") {
		return false, allIn(t[len("╰"):len(t)-len("╯")], "─")
	}
	if strings.HasPrefix(t, "└") && strings.HasSuffix(t, "┘") {
		return false, allIn(t[len("└"):len(t)-len("┘")], "─")
	}
	if strings.HasPrefix(t, "+") && strings.HasSuffix(t, "+") {
		return true, allIn(t[1:len(t)-1], "-")
	}
	return false, false
}

func isOmpApprovalRule(t string, ascii bool) bool {
	if utf8.RuneCountInString(t) < 6 {
		return false
	}
	if ascii {
		return strings.HasPrefix(t, "+") && strings.HasSuffix(t, "+") && allIn(t[1:len(t)-1], "-")
	}
	return strings.HasPrefix(t, "├") && strings.HasSuffix(t, "┤") && allIn(t[len("├"):len(t)-len("┤")], "─")
}

func ompApprovalInner(line string, ascii bool) (string, bool) {
	t := jsTrim(line)
	v := "│"
	if ascii {
		v = "|"
	}
	if len(t) < 2*len(v) || !strings.HasPrefix(t, v) || !strings.HasSuffix(t, v) {
		return "", false
	}
	s := t[len(v) : len(t)-len(v)]
	s = strings.TrimPrefix(s, " ")
	s = strings.TrimSuffix(s, " ")
	return s, true
}

func ompApprovalTopTitle(line string, ascii bool) (string, bool) {
	t := jsTrim(line)
	if utf8.RuneCountInString(t) < 6 {
		return "", false
	}
	if ascii {
		m := ompApprovalTopASCIIRe.FindStringSubmatch(t)
		if m == nil {
			return "", false
		}
		return jsTrim(m[1]), true
	}
	if !((strings.HasPrefix(t, "╭") && strings.HasSuffix(t, "╮")) || (strings.HasPrefix(t, "┌") && strings.HasSuffix(t, "┐"))) {
		return "", false
	}
	m := ompApprovalTopUniRe.FindStringSubmatch(t)
	if m == nil {
		return "", false
	}
	return jsTrim(m[1]), true
}

func parseOmpApprovalChoice(inner string) (ompChoiceRow, bool) {
	s := strings.TrimRight(inner, " \t")
	var selected bool
	var rest string
	if m := ompApprovalCursorRe.FindStringSubmatch(s); m != nil {
		selected = true
		rest = jsTrim(m[2])
	} else if strings.HasPrefix(s, "  ") && len(s) > 2 && s[2] != ' ' && s[2] != '\t' {
		rest = jsTrim(s[2:])
	} else {
		return ompChoiceRow{}, false
	}
	if ompApprovalDenyRe.MatchString(rest) {
		return ompChoiceRow{kind: ompChoiceKindDeny, label: rest, selected: selected}, true
	}
	if ompApprovalApproveRe.MatchString(rest) {
		return ompChoiceRow{kind: ompChoiceKindApprove, label: rest, selected: selected}, true
	}
	if m := ompApprovalRememberRe.FindStringSubmatch(rest); m != nil {
		v := m[2] != ""
		return ompChoiceRow{kind: ompChoiceKindRemember, label: jsTrim(m[3]), selected: selected, checked: &v}, true
	}
	return ompChoiceRow{}, false
}

func extractOmpApprovalChoices(rawInner []string) ([]ompChoiceRow, bool) {
	k := len(rawInner) - 1
	if k < 1 {
		return nil, false
	}
	deny, ok := parseOmpApprovalChoice(rawInner[k])
	if !ok || deny.kind != ompChoiceKindDeny {
		return nil, false
	}
	rev := []ompChoiceRow{deny}
	k--
	c, ok := parseOmpApprovalChoice(rawInner[k])
	if !ok || c.kind != ompChoiceKindApprove {
		return nil, false
	}
	once := c
	if c.label != "Approve" && c.label != "Approve Once" {
		rev = append(rev, c)
		k--
		if k < 0 {
			return nil, false
		}
		once, ok = parseOmpApprovalChoice(rawInner[k])
		if !ok || once.kind != ompChoiceKindApprove || (once.label != "Approve" && once.label != "Approve Once") {
			return nil, false
		}
	}
	rev = append(rev, once)
	k--
	if once.label == "Approve Once" {
		for k >= 0 {
			g, ok := parseOmpApprovalChoice(rawInner[k])
			if !ok {
				break
			}
			if g.kind == ompChoiceKindRemember {
				rev = append(rev, g)
				break
			}
			if g.kind == ompChoiceKindApprove {
				rev = append(rev, g)
				k--
				continue
			}
			break
		}
	}
	choices := make([]ompChoiceRow, len(rev))
	for i := range rev {
		choices[i] = rev[len(rev)-1-i]
	}
	return choices, len(choices) >= 2
}

// parseOmpApproval finds omp's framed approval box at the bottom of the
// screen and reads it: its keys row is what OmpApprovalRow reports.
func parseOmpApproval(lines []string) (*ompPrompt, int) {
	nonBlank := 0
	for bottom := len(lines) - 1; bottom >= 0 && nonBlank < 16; bottom-- {
		t := jsTrim(lines[bottom])
		if t == "" {
			continue
		}
		nonBlank++
		ascii, ok := isOmpApprovalBottom(t)
		if !ok || bottom < 5 {
			continue
		}
		hintIdx := bottom - 1
		hintInner, ok := ompApprovalInner(lines[hintIdx], ascii)
		if !ok {
			continue
		}
		hints := jsTrim(hintInner)
		hintsLower := asciiLower(hints)
		if !ompApprovalHintsRe.MatchString(hintsLower) {
			continue
		}
		ruleIdx := bottom - 2
		if !isOmpApprovalRule(jsTrim(lines[ruleIdx]), ascii) {
			continue
		}
		top := -1
		title := ""
		for i := ruleIdx - 1; i >= 0 && ruleIdx-i <= 32; i-- {
			if tt, ok := ompApprovalTopTitle(lines[i], ascii); ok {
				top = i
				title = tt
				break
			}
			if _, ok := ompApprovalInner(lines[i], ascii); !ok {
				break
			}
		}
		if top < 0 || ruleIdx-top-1 < 2 {
			continue
		}
		rawInner := make([]string, 0, ruleIdx-top-1)
		for i := top + 1; i < ruleIdx; i++ {
			s, _ := ompApprovalInner(lines[i], ascii)
			rawInner = append(rawInner, s)
		}
		choices, ok := extractOmpApprovalChoices(rawInner)
		if !ok {
			continue
		}
		cursor, cursorCount := -1, 0
		for i, c := range choices {
			if c.selected {
				cursor = i
				cursorCount++
			}
		}
		if cursorCount != 1 {
			continue
		}
		question := title
		if question == "" {
			question = "Approve this action?"
		}
		return &ompPrompt{question: question, hints: hints, choices: choices, cursor: cursor}, hintIdx
	}
	return nil, -1
}

// PermissionPrompt is a yes/no question on an agent's screen: Claude
// Code's "Do you want to proceed? ❯ 1. Yes … 3. No", or omp's framed
// approval box.
type PermissionPrompt struct {
	Question string
	Screen   string
}

// permissionScreenMax is SCREEN_MAX, in bytes: a push carrying the screen
// must stay under APNs' 4 KiB.
const permissionScreenMax = 1_500

var (
	permissionOptionRe = regexp.MustCompile(`^(?:❯` + jsS + `*)?(\d+)\.` + jsS + `+(` + jsDot + `*)$`)
	permissionYesRe    = regexp.MustCompile(`^Yes\b`)
	permissionNoRe     = regexp.MustCompile(`^No\b`)
)

// inner is the text between a box's side borders, without a side panel.
func inner(line string) string {
	s := strings.TrimLeftFunc(line, IsJSSpace)
	if strings.HasPrefix(s, "│") {
		line = s[len("│"):]
	}
	if k := strings.Index(line, "│"); k >= 0 {
		line = line[:k]
	}
	return jsTrim(line)
}

// ParsePermissionPrompt is permissionPrompt: Claude Code's "Do you want to
// proceed? ❯ 1. Yes … 3. No" on a screen, or omp's approval box, or nil.
// The screen's bottom is kept with the question, so a notification can
// show what it was read from.
func ParsePermissionPrompt(screen string) *PermissionPrompt {
	lines := strings.Split(screen, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRightFunc(l, IsJSSpace)
	}
	for len(lines) > 0 && TrimJS(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	rows := make([]string, len(lines))
	for i, l := range lines {
		rows[i] = inner(l)
	}
	yes := -1
	for i, r := range rows {
		if m := permissionOptionRe.FindStringSubmatch(r); m != nil && m[1] == "1" && permissionYesRe.MatchString(m[2]) {
			yes = i
			break
		}
	}
	no := -1
	if yes > 0 {
		for i := yes + 1; i < len(rows); i++ {
			m := permissionOptionRe.FindStringSubmatch(rows[i])
			if m == nil {
				break
			}
			if permissionNoRe.MatchString(m[2]) {
				no = i
			}
		}
	}
	if yes > 0 && no >= 0 {
		question := rows[yes-1]
		if question == "" {
			return nil
		}
		fits := func(from int) bool { return len(strings.Join(lines[from:], "\n")) <= permissionScreenMax }
		from := max(0, yes-20)
		for from < yes-1 && !fits(from) {
			from++
		}
		if !fits(from) {
			return nil
		}
		return &PermissionPrompt{Question: question, Screen: strings.Join(lines[from:], "\n")}
	}
	p := ompApproval(lines)
	if p == nil || p.question == "" {
		return nil
	}
	h := OmpApprovalRow(lines)
	if h < 0 {
		return nil
	}
	end := min(len(lines), h+2)
	fits := func(k int) bool { return len(strings.Join(lines[k:end], "\n")) <= permissionScreenMax }
	from := max(0, h-20)
	for from < h && !fits(from) {
		from++
	}
	if !fits(from) {
		return nil
	}
	return &PermissionPrompt{Question: p.question, Screen: strings.Join(lines[from:end], "\n")}
}
