package panereaders

// The readers' own tests: what a session's transcript says of its model,
// an omp goal that goes on, and where a pane's transcript is.

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeSettingsSkipsSynthetic(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeFile(t, file, `{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"You've hit your limit"}]}}
{"type":"assistant","message":{"model":"claude-sonnet-4-5-20250929","content":[{"type":"text","text":"ok"}]}}
`)
	got := ReadSettings("claude", file)
	if got == nil || got.Model != "claude-sonnet-4-5-20250929" {
		t.Fatalf("claude settings = %+v", got)
	}
}

func TestCodexSettingsReadsTurnContext(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rollout-1.jsonl")
	writeFile(t, file, `{"type":"session_meta","payload":{"cwd":"/w/proj","model":"gpt-5.1-codex"}}
{"type":"turn_context","payload":{"model":"gpt-5.1-codex-max"}}
`)
	got := ReadSettings("codex", file)
	if got == nil || got.Model != "gpt-5.1-codex-max" || got.Cwd != "/w/proj" {
		t.Fatalf("codex settings = %+v", got)
	}
}

func TestPiSettingsReadsModelChange(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, file, `{"type":"session","cwd":"/w/proj"}
{"type":"model_change","model":"magpie/auto/gemini-4-neon"}
{"type":"model_change","modelId":"anthropic/claude-sonnet-4-5"}
{"type":"thinking_level_change","thinkingLevel":"High"}
`)
	got := ReadSettings("omp", file)
	if got == nil || got.Model != "anthropic/claude-sonnet-4-5" || got.Effort != "high" || got.Cwd != "/w/proj" {
		t.Fatalf("pi settings = %+v", got)
	}
}

func TestPiGoalGoesOn(t *testing.T) {
	now := float64(time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC).UnixMilli())
	file := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, file, `{"type":"mode_change","timestamp":"2026-12-25T09:00:00.000Z","mode":"goal","data":{"goal":{"objective":"ship it","status":"active","createdAt":1797000000000,"updatedAt":1797000000000}}}
`)
	goal := PiGoal(file, now)
	if goal == nil || goal.Status != "active" || goal.Objective != "ship it" {
		t.Fatalf("goal = %+v", goal)
	}
	if !goal.Active(now) {
		t.Errorf("an active goal written to today goes on")
	}
	// Between two rounds: the transcript was written to a moment ago.
	if !PiGoalBetweenRounds(true, now-1_000, now) {
		t.Errorf("a goal written to a second ago is between rounds")
	}
	if PiGoalBetweenRounds(true, now-float64(PiGoalGapMs+1), now) {
		t.Errorf("a goal whose transcript went quiet is not between rounds")
	}
	// Out of goal mode with no goal said: the goal no longer runs.
	writeFile(t, file, `{"type":"mode_change","timestamp":"2026-12-25T09:00:00.000Z","mode":"goal","data":{"goal":{"objective":"ship it","status":"active"}}}
{"type":"mode_change","timestamp":"2026-12-25T09:30:00.000Z","mode":"none"}
`)
	if goal := PiGoal(file, now); goal == nil || goal.Status != "paused" {
		t.Fatalf("a goal left by its mode is paused, got %+v", goal)
	}
	if PiGoalGoesOn(file, now) {
		t.Errorf("a paused goal does not go on")
	}
}

func TestFindTranscripts(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(home, "w", "proj")

	// Claude: the project folder of cwd, newest transcript.
	claudeDir := filepath.Join(home, ".claude", "projects", ClaudeProjectDir(cwd))
	writeFile(t, filepath.Join(claudeDir, "a.jsonl"), "{}\n")
	writeFile(t, filepath.Join(claudeDir, "b.jsonl"), "{}\n")
	if err := os.Chtimes(filepath.Join(claudeDir, "b.jsonl"), time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(claudeDir, "a.jsonl"), time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := FindClaudeTranscript(cwd, home, ""); got != filepath.Join(claudeDir, "b.jsonl") {
		t.Errorf("claude = %q", got)
	}

	// pi: the folder pi keeps a folder's sessions in.
	piDir := filepath.Join(home, ".pi", "agent", "sessions", PiSessionDirName(cwd))
	piFile := filepath.Join(piDir, "2026-12-25T09-00-00-000Z_sess1.jsonl")
	writeFile(t, piFile, "{}\n")
	if got := FindPiTranscript(cwd, home, "pi"); got != piFile {
		t.Errorf("pi = %q", got)
	}

	// Codex: today's rollout whose session_meta names cwd.
	day := time.Now().UTC()
	codexDir := filepath.Join(home, ".codex", "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
	rollout := filepath.Join(codexDir, "rollout-2026-12-25T09-00-00-sess.jsonl")
	writeFile(t, rollout, `{"type":"session_meta","payload":{"cwd":"`+cwd+`"}}
`)
	if got := FindCodexTranscript(cwd, home, ""); got != rollout {
		t.Errorf("codex = %q", got)
	}
	// Another folder's rollout is not this pane's.
	if got := FindCodexTranscript(filepath.Join(home, "elsewhere"), home, ""); got != "" {
		t.Errorf("codex of another folder = %q", got)
	}

	if got := FindTranscript("claude", cwd, home, func(string) string { return "" }); got != filepath.Join(claudeDir, "b.jsonl") {
		t.Errorf("FindTranscript(claude) = %q", got)
	}
	if got := FindTranscript("zsh", cwd, home, nil); got != "" {
		t.Errorf("a shell has no transcript, got %q", got)
	}
}

func TestReadersScreenAndTranscript(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(home, "w", "proj")
	claudeDir := filepath.Join(home, ".claude", "projects", ClaudeProjectDir(cwd))
	writeFile(t, filepath.Join(claudeDir, "s.jsonl"), `{"type":"assistant","message":{"model":"claude-opus-4-6","stop_reason":"end_turn","content":[{"type":"text","text":"done"}]}}
`)

	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	reads := 0
	screen := "Do you want to proceed?\n❯ 1. Yes\n  2. No\n"
	r := &Readers{
		Home:  home,
		Now:   func() time.Time { return now },
		Spawn: func(f func()) { f() },
		Read: func(string) (string, error) {
			reads++
			return screen, nil
		},
	}
	pane := Pane{Address: "t1", Agent: "claude", Cwd: cwd, Status: "blocked", Live: true}
	info := r.Observe(pane)
	if reads != 1 {
		t.Fatalf("first look reads the screen, reads = %d", reads)
	}
	// The transcript is read at once; the screen's answer comes back through
	// Redecorate, so the first look says nothing of it yet.
	if info.Model != "claude-opus-4-6" {
		t.Errorf("model = %q", info.Model)
	}
	if info.Turn == nil || info.Turn.State != "done" {
		t.Errorf("turn = %+v", info.Turn)
	}
	if info.Asks || info.Permission != nil {
		t.Fatalf("the screen is not read yet: %+v", info)
	}
	seen := r.Snapshot("t1")
	if !seen.Asks || seen.Permission == nil || seen.Permission.Question != "Do you want to proceed?" {
		t.Fatalf("a numbered yes/no is a permission prompt: %+v", seen)
	}
	// Before 2 s pass, the screen is not read again.
	if got := r.Observe(pane); reads != 1 {
		t.Errorf("a screen is read at most every 2 s, reads = %d", reads)
	} else if !got.Asks {
		t.Errorf("the last read still says what it said")
	}
	// A change of the pane's signature reads at once.
	pane.Status = "working"
	r.Observe(pane)
	if reads != 2 {
		t.Errorf("a new signature reads again, reads = %d", reads)
	}

	// A usage-limit screen is the pane's limit.
	screen = "■ You've hit your usage limit. or try again at 3:06 PM.\n\n› \n"
	now = now.Add(3 * time.Second)
	r.Observe(pane)
	info = r.Snapshot("t1")
	if info.Limit == nil || info.Limit.ResetText != "3:06 PM" {
		t.Errorf("limit = %+v", info.Limit)
	}
	if info.Permission != nil {
		t.Errorf("a limit banner is not a permission prompt: %+v", info.Permission)
	}

	// An omp pane's goal goes on: its transcript was written to just now.
	ompDir := filepath.Join(home, ".omp", "agent", "sessions", PiSessionDirName(cwd))
	ompFile := filepath.Join(ompDir, "2026-12-25T09-00-00-000Z_g.jsonl")
	writeFile(t, ompFile, `{"type":"mode_change","timestamp":"2026-12-25T09:59:00.000Z","mode":"goal","data":{"goal":{"objective":"ship it","status":"active"}}}
`)
	now = now.Add(time.Second)
	// Between two rounds is asked of the transcript's own clock.
	if err := os.Chtimes(ompFile, now, now); err != nil {
		t.Fatal(err)
	}
	info = r.Observe(Pane{Address: "t2", Agent: "omp", Cwd: cwd, Status: "done", Live: true})
	if !info.Goal {
		t.Errorf("an omp goal written to just now goes on: %+v", info)
	}

	// A remote machine's transcript is not this computer's.
	info = r.Observe(Pane{Address: "box/t3", Agent: "claude", Cwd: cwd, Status: "idle", Machine: "box", Live: true})
	if info.Model != "" || info.Transcript != "" {
		t.Errorf("a remote pane's transcript is not read: %+v", info)
	}

	// A closed pane is forgotten.
	r.Forget("t1")
	if got := r.Snapshot("t1"); got != (Info{}) {
		t.Errorf("a forgotten pane reads empty, got %+v", got)
	}
}
