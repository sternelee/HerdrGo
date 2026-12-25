package panereaders

// Golden tests: the screen and transcript readers were ported from alma's
// server-go/internal/herdr, which holds them to Node's answers
// (testdata/coreturn-cases.json against testdata/coreturn-golden.jsonl,
// written by electron/herdr/coreturn.golden.test.ts). The same cases run
// here, so the port reads a screen or a transcript the way TypeScript does.
// claudeComposer and composerHoldsPaste are not ported (a composer is for
// sending, not for reading a pane) and are skipped.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goldenCase is one case of coreturn-cases.json.
type goldenCase struct {
	name      string
	op        string
	lines     []string
	screen    string
	content   string
	turn      *Turn
	writtenAt float64
	now       float64
	bytes     int64
	h         int
	end       int
}

func TestCoreTurnGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/coreturn-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := doc.([]any)
	goldenRaw, err := os.ReadFile("testdata/coreturn-golden.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	golden := strings.Split(strings.TrimSuffix(string(goldenRaw), "\n"), "\n")
	if len(golden) != len(list) {
		t.Fatalf("golden has %d lines, cases %d", len(golden), len(list))
	}
	for i, cv := range list {
		c := parseGoldenCase(t, cv)
		out, ok := runGoldenCase(t, c)
		if !ok {
			t.Logf("%s: %s is not ported", c.name, c.op)
			continue
		}
		var b strings.Builder
		b.WriteString(`{"name":`)
		writeJSONString(&b, c.name)
		b.WriteString(`,"out":`)
		b.WriteString(out)
		b.WriteByte('}')
		if got := b.String(); got != golden[i] {
			t.Errorf("%s (%s):\n got %s\nwant %s", c.name, c.op, got, golden[i])
		}
	}
}

func parseGoldenCase(t *testing.T, v any) goldenCase {
	t.Helper()
	o, ok := AsObject(v)
	if !ok {
		t.Fatal("case is not an object")
	}
	c := goldenCase{}
	c.name, _ = o.Val("name").(string)
	c.op, _ = o.Val("op").(string)
	if l, ok := o.Val("lines").([]any); ok {
		for _, lv := range l {
			if s, ok := lv.(string); ok {
				c.lines = append(c.lines, s)
			}
		}
	}
	c.screen, _ = o.Val("screen").(string)
	c.content, _ = o.Val("content").(string)
	if w, ok := o.Val("writtenAt").(float64); ok {
		c.writtenAt = w
	}
	if n, ok := o.Val("now").(float64); ok {
		c.now = n
	}
	if n, ok := o.Val("bytes").(float64); ok {
		c.bytes = int64(n)
	}
	if n, ok := o.Val("h").(float64); ok {
		c.h = int(n)
	}
	if n, ok := o.Val("end").(float64); ok {
		c.end = int(n)
	}
	if tv := o.Val("turn"); tv != nil {
		to := objOf(tv)
		state, _ := to.Val("state").(string)
		c.turn = &Turn{State: state, ToolPending: to.Val("toolPending") == true}
	}
	return c
}

// runGoldenCase is the case's answer as JSON; ok false for an op that is
// not ported.
func runGoldenCase(t *testing.T, c goldenCase) (string, bool) {
	t.Helper()
	lines := c.lines
	if lines == nil {
		lines = []string{}
	}
	switch c.op {
	case "claudeTurn":
		return mustJSON(t, ClaudeTurn(lines)), true
	case "codexTurn":
		return mustJSON(t, CodexTurn(lines)), true
	case "piTurn":
		return mustJSON(t, PiTurn(lines)), true
	case "agyTurn":
		return mustJSON(t, AgyTurn(lines)), true
	case "agyAsks":
		return boolJSON(AgyAsks(lines)), true
	case "piTurnRuns":
		return boolJSON(PiTurnRuns(c.turn, c.writtenAt, c.now)), true
	case "transcriptBusy":
		return boolJSON(TranscriptBusy(c.turn, c.writtenAt, c.now)), true
	case "tailLines":
		file := filepath.Join(t.TempDir(), "log.jsonl")
		if c.content != "" {
			if err := os.WriteFile(file, []byte(c.content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return jsonStringList(TailLines(file, c.bytes)), true
	case "pickerOpen":
		return boolJSON(PickerOpen(c.screen)), true
	case "waitsOnPerson":
		return boolJSON(WaitsOnPerson(c.screen)), true
	case "showsChoice":
		return boolJSON(ShowsChoice(c.screen)), true
	case "blankHcNotes":
		return jsonStringList(BlankHcNotes(lines)), true
	case "underInputBox":
		return boolJSON(UnderInputBox(lines, c.h)), true
	case "inputBoxBelow":
		return boolJSON(InputBoxBelow(lines, c.end)), true
	}
	return "", false
}

func mustJSON(t *testing.T, turn *Turn) string {
	t.Helper()
	b, err := turn.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
