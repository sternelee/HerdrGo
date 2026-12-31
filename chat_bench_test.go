package main

import (
	"testing"

	"sternelee/herdr-go/internal/herd"
)

func benchTranscript(turns int) []herd.Turn {
	var out []herd.Turn
	for i := 0; i < turns; i++ {
		out = append(out, herd.Turn{
			Prompt: "do the thing",
			Final:  "This is **HerdrGo** – a Go reimplementation of the Herdr desktop client (a multi-agent terminal workspace), built on the NSGo framework so one codebase runs on macOS, Windows, Linux, iOS, Android, watchOS, tvOS, HarmonyOS, and the web.\n\n- Herd view – machines and workspaces\n- Terminal – a full xterm-style emulator",
			Steps: []herd.Step{
				{Kind: herd.Tool, Text: "Bash(go test ./...)", Output: []string{"ok  sternelee/herdr-go  0.825s", "⚠ FAIL: TestX"}},
				{Kind: herd.Prose, Text: "I will fix the failures one by one."},
				{Kind: herd.Tool, Text: "Read(app.go)", Output: []string{"Read 50 lines"}},
			},
			Elapsed: 22, Done: true,
		})
	}
	return out
}

// BenchmarkTurnRev measures the transcript's revision hash, computed on
// every screen change to decide which rows to rebuild.
func BenchmarkTurnRev(b *testing.B) {
	turns := benchTranscript(40)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = turnRev(turns)
	}
}

// BenchmarkStepsOf measures a turn's steps built once and then cached:
// the second and later reads of the same turn's content must not rebuild.
func BenchmarkStepsOf(b *testing.B) {
	turns := benchTranscript(1)
	data := &turnData{turns: turns}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		steps, _ := data.stepsOf(&turns[0])
		if len(steps()) != 3 {
			b.Fatal("steps lost")
		}
	}
}
