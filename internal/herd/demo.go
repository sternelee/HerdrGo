package herd

// The made-up herd the app shows with no core to reach.

import (
	"time"

	"sternelee/herdr-go/internal/hc"
)

var demoMachines = []hc.Machine{
	{Name: "this mac", Target: "local", State: "connected", Version: "1.2.3"},
	{Name: "vps", Target: "ssh", State: "connected", Version: "1.2.3"},
	{Name: "studio", Target: "relay", State: "unreachable", Why: "asleep"},
}

var demoTerminals = []hc.Terminal{
	{
		Address: "t1", Name: "claude", Cwd: "/Users/sternelee/www/github/HerdrGo",
		State: "live", Cols: 80, Rows: 24, CreatedMs: ms(90 * time.Minute),
		Status: &hc.Status{State: "blocked", Msg: "Needs your permission", Kind: "permission", Title: "Fix the tests",
			App: "claude"}, StatusMs: ms(4 * time.Minute), Labels: []hc.Label{{Key: "branch", Value: "main"}},
	},
	{
		Address: "t2", Name: "codex", Cwd: "/Users/sternelee/www/github/herdr-app",
		State: "live", Cols: 80, Rows: 24, CreatedMs: ms(35 * time.Minute),
		Status: &hc.Status{State: "working", Msg: "Writing terminal.go", Title: "Rewrite the shell",
			App: "codex", Progress: intp(60)}, StatusMs: ms(2 * time.Minute),
	},
	{
		Address: "t3", Name: "pi", Cwd: "/Users/sternelee/www/github/nanoherdr",
		State: "live", Cols: 80, Rows: 24, CreatedMs: ms(3 * time.Hour),
		Status: &hc.Status{State: "done", Msg: "Refactor finished", Title: "Tidy the relay",
			App: "pi"}, StatusMs: ms(20 * time.Minute),
	},
	{
		Address: "vps/t7", Name: "agent", Machine: "vps", Cwd: "/srv/site",
		State: "live", Cols: 80, Rows: 24, CreatedMs: ms(50 * time.Minute),
		Status: &hc.Status{State: "working", Msg: "Deploying", App: "claude"}, StatusMs: ms(90 * time.Second),
	},
	{
		Address: "t4", Name: "shell", Cwd: "/Users/sternelee/www/github/PinPon",
		State: "live", Cols: 80, Rows: 24, CreatedMs: ms(10 * time.Minute),
	},
}

var demoTranscripts = map[string][]Block{
	"t1": {
		{Kind: User, Text: "run the tests and fix what fails"},
		{Kind: Prose, Text: "I will run the test suite, read the failures and fix them one by one."},
		{Kind: Tool, Text: "Bash(go test ./...)"},
		{Kind: ToolOut, Lines: []string{"ok  sternelee/herdr-go  0.825s"}, Copy: true},
		{Kind: Prose, Text: "The suite passes. Want me to add a test for the events stream?"},
	},
	"t2": {
		{Kind: User, Text: "rewrite the shell in go"},
		{Kind: Tool, Text: "Write(internal/hc/client.go)"},
		{Kind: ToolOut, Lines: []string{"Created internal/hc/client.go with the calls and events connections."}, Copy: true},
		{Kind: Prose, Text: "Halfway through the connections; the frame codec comes next."},
	},
	"t3": {
		{Kind: User, Text: "tidy the relay module"},
		{Kind: Tool, Text: "Read(src/herdr/relay.zig)"},
		{Kind: Prose, Text: "Done. The resume list now survives a desktop restart within the grace window."},
	},
}

func ms(d time.Duration) uint64 { return uint64(d / time.Millisecond) }

func intp(n int) *int { return &n }

// demoScreen is a demo agent's terminal text, which its chat transcript
// is parsed from like a live one's.
func demoScreen(address string) string {
	return demoScreens[address]
}

var demoScreens = map[string]string{
	"t1": "❯ run the tests and fix what fails\n\nI will run the test suite, read the failures and fix them one by one.\n\n⏺ Bash(go test ./...)\n⎿  ok  sternelee/herdr-go  0.825s\n\nThe suite passes. Want me to add a test for the **events** stream?\n\n✳ Sautéed for 22s · done 3:37 PM",
	"t2": "❯ rewrite the shell in go\n\n⏺ Write(internal/hc/client.go)\n⎿  Created internal/hc/client.go with the calls and events connections.\n\nHalfway through the connections; the frame codec comes next.",
	"t3": "❯ tidy the relay module\n\n⏺ Read(internal/relay/pair.go)\n\nDone. The resume list now survives a desktop restart within the grace window.\n\n✳ Sautéed for 1m 3s · done 3:40 PM",
}
