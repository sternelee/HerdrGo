package main

// How programs show: a friendly name and a glyph, by the name of the
// process a terminal runs, as gorex's programs.go does.

import (
	"strings"

	"sternelee/herdr-go/internal/hc"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

type program struct {
	Name string
	// Glyph is the icon of the terminal's row and header.
	Glyph func() *core.SVG
	// Shell is a shell at its prompt.
	Shell bool
}

var shellProgram = program{Name: "Shell", Glyph: lucide.SquareTerminal, Shell: true}

var programs = map[string]program{
	"claude":   {Name: "Claude Code", Glyph: lucide.Bot},
	"codex":    {Name: "Codex", Glyph: lucide.Bot},
	"pi":       {Name: "Pi", Glyph: lucide.Bot},
	"gemini":   {Name: "Gemini", Glyph: lucide.Bot},
	"opencode": {Name: "opencode", Glyph: lucide.Bot},
	"aider":    {Name: "Aider", Glyph: lucide.Bot},
	"amp":      {Name: "Amp", Glyph: lucide.Bot},

	"node":      {Name: "Node", Glyph: lucide.Code},
	"bun":       {Name: "Bun", Glyph: lucide.Code},
	"deno":      {Name: "Deno", Glyph: lucide.Code},
	"python":    {Name: "Python", Glyph: lucide.Code},
	"python3":   {Name: "Python", Glyph: lucide.Code},
	"ipython":   {Name: "IPython", Glyph: lucide.Code},
	"ruby":      {Name: "Ruby", Glyph: lucide.Code},
	"irb":       {Name: "IRB", Glyph: lucide.Code},
	"lua":       {Name: "Lua", Glyph: lucide.Code},
	"go":        {Name: "Go", Glyph: lucide.Code},
	"cargo":     {Name: "Cargo", Glyph: lucide.Code},
	"rustc":     {Name: "Rust", Glyph: lucide.Code},
	"make":      {Name: "Make", Glyph: lucide.Cpu},
	"php":       {Name: "PHP", Glyph: lucide.Code},
	"swift":     {Name: "Swift", Glyph: lucide.Code},
	"kotlin":    {Name: "Kotlin", Glyph: lucide.Code},
	"tmux":      {Name: "tmux", Glyph: lucide.SquareTerminal},
	"docker":    {Name: "Docker", Glyph: lucide.Container},
	"ssh":       {Name: "SSH", Glyph: lucide.Globe},
	"mosh":      {Name: "Mosh", Glyph: lucide.Globe},
	"lazygit":   {Name: "Git Changes", Glyph: lucide.GitBranch},
	"tig":       {Name: "Git Log", Glyph: lucide.GitBranch},
	"git":       {Name: "Git", Glyph: lucide.GitBranch},
	"vim":       {Name: "Vim", Glyph: lucide.FileCode},
	"nvim":      {Name: "Neovim", Glyph: lucide.FileCode},
	"vi":        {Name: "Vim", Glyph: lucide.FileCode},
	"view":      {Name: "Vim", Glyph: lucide.FileCode},
	"hx":        {Name: "Helix", Glyph: lucide.FileCode},
	"emacs":     {Name: "Emacs", Glyph: lucide.FileCode},
	"less":      {Name: "Pager", Glyph: lucide.FileCode},
	"man":       {Name: "Manual", Glyph: lucide.FileCode},
	"htop":      {Name: "Activity", Glyph: lucide.Activity},
	"btop":      {Name: "Activity", Glyph: lucide.Activity},
	"top":       {Name: "Activity", Glyph: lucide.Activity},
	"psql":      {Name: "PostgreSQL", Glyph: lucide.Database},
	"mysql":     {Name: "MySQL", Glyph: lucide.Database},
	"redis-cli": {Name: "Redis", Glyph: lucide.Database},
}

var shells = map[string]bool{
	"zsh": true, "bash": true, "fish": true, "sh": true, "dash": true, "nu": true,
	"pwsh": true, "elvish": true, "xonsh": true, "tcsh": true, "csh": true, "ksh": true,
	"cmd": true, "powershell": true,
}

func init() {
	for _, s := range []string{"zsh", "bash", "fish", "sh", "dash", "nu", "pwsh", "elvish", "xonsh", "tcsh", "csh", "ksh", "cmd", "powershell"} {
		p := shellProgram
		p.Name = s
		programs[s] = p
	}
}

// programOf returns how a program shows, by process name.
func programOf(name string) program {
	name = strings.TrimPrefix(baseName(name), "-")
	if p, ok := programs[strings.ToLower(name)]; ok {
		return p
	}
	if name == "" {
		return program{Name: "Terminal", Glyph: lucide.SquareTerminal}
	}
	return program{Name: name, Glyph: lucide.SquareTerminal}
}

// terminalProcessName picks the process a terminal runs: its foreground
// program, else its argv[0], else its short agent name.
func terminalProcessName(t hc.Terminal) string {
	if t.Foreground != nil && t.Foreground.Name != "" {
		return t.Foreground.Name
	}
	if len(t.Argv) > 0 {
		return t.Argv[0]
	}
	if t.Agent != "" {
		return t.Agent
	}
	if t.ForegroundName != "" {
		return t.ForegroundName
	}
	return ""
}

// terminalProgram is how a terminal's program shows.
func terminalProgram(t hc.Terminal) program {
	name := terminalProcessName(t)
	if name == "" {
		if t.Name != "" {
			return program{Name: t.Name, Glyph: lucide.SquareTerminal}
		}
		return program{Name: "Terminal", Glyph: lucide.SquareTerminal}
	}
	return programOf(name)
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}
