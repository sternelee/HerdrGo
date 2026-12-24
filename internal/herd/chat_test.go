package herd

import (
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
