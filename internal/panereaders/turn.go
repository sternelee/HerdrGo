package panereaders

// An agent's turn as its transcript tells it (core-status.ts claudeTurn,
// codexTurn, piTurn, agyTurn, piTurnRuns, transcriptBusy, tailLines),
// ported from alma's server-go/internal/herdr/coreturn.go. herdr-core
// reports no status for a program that does not speak its protocol; a
// transcript that is still growing, or that stops on a question, says what
// the program is doing. Golden-tested against alma's
// testdata/coreturn-cases.json (golden_test.go).

import (
	"io"
	"os"
	"regexp"
	"strings"
)

// Turn is core-status.ts Turn.
type Turn struct {
	// State is working, done or idle.
	State string
	// ToolPending: a tool call has been made and its result hasn't come.
	ToolPending bool
	// Asks: the pending call is a question for the person.
	Asks bool
	// At is when the line that settled it was written (ms); HasAt false
	// where the transcript doesn't say.
	At    float64
	HasAt bool
}

// MarshalJSON is the turn as Node's object, key for key.
func (t *Turn) MarshalJSON() ([]byte, error) {
	if t == nil {
		return []byte("null"), nil
	}
	var b strings.Builder
	b.WriteString(`{"state":`)
	writeJSONString(&b, t.State)
	if t.ToolPending {
		b.WriteString(`,"toolPending":true`)
	} else {
		b.WriteString(`,"toolPending":false`)
	}
	if t.Asks {
		b.WriteString(`,"asks":true`)
	}
	if t.HasAt {
		b.WriteString(`,"at":`)
		b.WriteString(formatJSNumber(t.At))
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

var (
	localOutput   = regexp.MustCompile(`^<(?:local-command-stdout|local-command-stderr|bash-stdout|bash-stderr)>`)
	localCommand  = regexp.MustCompile(`^<(?:command-name|bash-input)>`)
	interruptedRe = regexp.MustCompile(`^\[Request interrupted by user`)
	callEnd       = regexp.MustCompile(`_call$`)
)

// ClaudeTurn is core-status.ts claudeTurn: Claude Code's turn from its
// transcript's lines, nil when they say nothing of one.
func ClaudeTurn(lines []string) *Turn {
	local, ranLocal := false, false
	for i := len(lines) - 1; i >= 0; i-- {
		j := parseLine(lines[i])
		if j == nil || j.Val("isSidechain") == true {
			continue
		}
		turn := func(state string, pending bool) *Turn {
			t := &Turn{State: state, ToolPending: pending}
			if s, ok := j.Val("timestamp").(string); ok {
				t.At, t.HasAt = dateParseISO(s)
			}
			return t
		}
		switch j.Val("type") {
		case "system":
			sub := j.Val("subtype")
			if sub == "turn_duration" || sub == "stop_hook_summary" || (sub == "compact_boundary" && ranLocal) {
				return turn("done", false)
			}
			continue
		case "user":
			message := objOrEmpty(j.Val("message"))
			var text string
			if s, ok := message.Val("content").(string); ok {
				text = s
			} else {
				var b strings.Builder
				for _, blk := range blockList(message.Val("content")) {
					b.WriteString(orBlank(blk.Val("text")))
				}
				text = b.String()
			}
			text = TrimJS(text)
			if interruptedRe.MatchString(text) {
				return turn("done", false)
			}
			if j.Val("isMeta") == true || j.Val("isCompactSummary") == true {
				continue
			}
			if localOutput.MatchString(text) {
				local, ranLocal = true, true
				continue
			}
			if local && localCommand.MatchString(text) {
				local = false
				continue
			}
			return turn("working", false)
		case "assistant":
			message := objOrEmpty(j.Val("message"))
			blocks := blockList(message.Val("content"))
			toolUse, asks, text := false, false, false
			for _, b := range blocks {
				switch b.Val("type") {
				case "tool_use":
					toolUse = true
					if b.Val("name") == "AskUserQuestion" {
						asks = true
					}
				case "text":
					text = true
				}
			}
			if toolUse {
				t := turn("working", true)
				t.Asks = asks
				return t
			}
			if message.Val("stop_reason") == "end_turn" && text {
				return turn("done", false)
			}
			return turn("working", false)
		}
	}
	return nil
}

// CodexTurn is core-status.ts codexTurn: task_started and task_complete /
// turn_aborted bracket each turn; a call with no output after it is a tool
// at work.
func CodexTurn(lines []string) *Turn {
	var newest *string
	for i := len(lines) - 1; i >= 0; i-- {
		j := parseLine(lines[i])
		if j == nil {
			continue
		}
		typ := orBlank(objOrEmpty(j.Val("payload")).Val("type"))
		switch j.Val("type") {
		case "event_msg":
			if typ == "task_complete" || typ == "turn_aborted" {
				return &Turn{State: "done"}
			}
			if typ == "task_started" {
				return &Turn{State: "working", ToolPending: newest != nil && callEnd.MatchString(*newest)}
			}
		case "response_item":
			if newest == nil {
				newest = &typ
			}
		}
	}
	return nil
}

// PiTurn is core-status.ts piTurn: an assistant message that stopped (not
// for a tool) ends the turn.
func PiTurn(lines []string) *Turn {
	for i := len(lines) - 1; i >= 0; i-- {
		j := parseLine(lines[i])
		if j == nil || j.Val("type") != "message" {
			continue
		}
		m := objOrEmpty(j.Val("message"))
		switch m.Val("role") {
		case "assistant":
			switch m.Val("stopReason") {
			case "toolUse":
				asks := false
				for _, b := range blockList(m.Val("content")) {
					if b.Val("type") == "toolCall" {
						if n, _ := b.Val("name").(string); n == "ask" || n == "ask_user_question" || n == "AskUserQuestion" {
							asks = true
							break
						}
					}
				}
				return &Turn{State: "working", ToolPending: true, Asks: asks}
			case "stop", "aborted", "error", "length":
				return &Turn{State: "done"}
			}
			return &Turn{State: "working"}
		case "user", "toolResult":
			return &Turn{State: "working"}
		}
	}
	return nil
}

// PiTurnRuns is core-status.ts piTurnRuns: whether a pi or omp turn the
// transcript leaves open still runs, while it is written to (or longer
// while a tool it called hasn't answered).
func PiTurnRuns(turn *Turn, writtenAt, now float64) bool {
	if turn == nil || turn.State != "working" {
		return false
	}
	limit := 3 * 60_000.0
	if turn.ToolPending {
		limit = 30 * 60_000.0
	}
	return now-writtenAt < limit
}

// AgyAsks is core-status.ts agyAsks.
func AgyAsks(lines []string) bool {
	t := AgyTurn(lines)
	return t != nil && t.Asks
}

// AgyTurn is core-status.ts agyTurn: agy's turn from its steps, a call
// waiting while the latest response has more calls than results after it.
func AgyTurn(lines []string) *Turn {
	results := 0
	floor, hasFloor := 0.0, false
	for i := len(lines) - 1; i >= 0; i-- {
		e := parseLine(lines[i])
		if e == nil {
			continue
		}
		step, ok := e.Val("step_index").(float64)
		if !ok || step < 0 || (hasFloor && step >= floor) {
			continue
		}
		floor, hasFloor = step, true
		switch e.Val("type") {
		case "GENERIC":
			results++
		case "USER_INPUT", "CHECKPOINT":
			return &Turn{State: "working"}
		case "ERROR_MESSAGE":
			return &Turn{State: "done"}
		case "PLANNER_RESPONSE":
			calls, _ := e.Val("tool_calls").([]any)
			if len(calls) == 0 {
				return &Turn{State: "done"}
			}
			if results >= len(calls) {
				return &Turn{State: "working"}
			}
			at := -1
			for k, c := range calls {
				if o, ok := c.(*Object); ok && o.Val("name") == "ask_question" {
					at = k
					break
				}
			}
			return &Turn{State: "working", ToolPending: true, Asks: at >= 0 && results <= at}
		}
	}
	return nil
}

// TranscriptBusy is core-status.ts transcriptBusy: a transcript written to
// in the last ten minutes says its agent works on its next step, with no
// call of its waiting.
func TranscriptBusy(turn *Turn, writtenAt, now float64) bool {
	return turn != nil && turn.State == "working" && !turn.ToolPending && now-writtenAt < 10*60_000
}

// TurnReaders is core-status.ts TURN_READERS.
var TurnReaders = map[string]func([]string) *Turn{"claude": ClaudeTurn, "codex": CodexTurn, "pi": PiTurn, "omp": PiTurn}

// TailLines is core-status.ts tailLines: the last whole lines of a file
// that aren't blank, from its final bytes (256 KiB for bytes <= 0).
func TailLines(file string, bytes int64) []string {
	if bytes <= 0 {
		bytes = 256 * 1024
	}
	f, err := os.Open(file)
	if err != nil {
		return []string{}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return []string{}
	}
	start := max(int64(0), st.Size()-bytes)
	buf := make([]byte, st.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return []string{}
	}
	lines := strings.Split(strings.ToValidUTF8(string(buf), "�"), "\n")
	if start > 0 {
		lines = lines[1:]
	}
	out := []string{}
	for _, l := range lines {
		if TrimJS(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// mtimeMS is fs.Stats.mtimeMs.
func mtimeMS(st os.FileInfo) float64 {
	t := st.ModTime()
	return float64(t.Unix())*1e3 + float64(t.Nanosecond())/1e6
}

// fileExists reports whether a path can be stat'ed.
func fileExists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}
