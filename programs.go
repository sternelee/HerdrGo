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
	// TileBg and TileFg color the tab tile: a rounded square with the
	// glyph on it, as gorex's tabs do.
	TileBg, TileFg uint32
	// Shell is a shell at its prompt.
	Shell bool
	// Agent is a coding agent rather than a utility program or a shell.
	Agent bool
}

var shellTile = program{Name: "Shell", Glyph: lucide.SquareTerminal, Shell: true, TileBg: 0x1d2420, TileFg: 0x5fd38d}

var tileColors = map[string][2]uint32{
	"claude":    {0xd97757, 0xffffff},
	"codex":     {0xf7f7f7, 0x1a1a1a},
	"pi":        {0x8b5cf6, 0xffffff},
	"gemini":    {0x4285f4, 0xffffff},
	"grok":      {0x141414, 0xffffff},
	"opencode":  {0x1f2937, 0xffffff},
	"aider":     {0x7c3aed, 0xffffff},
	"amp":       {0xef4444, 0xffffff},
	"node":      {0x5fa04e, 0xffffff},
	"bun":       {0xfbf0df, 0x3b2a20},
	"deno":      {0x1b1b1b, 0xffffff},
	"python":    {0x3776ab, 0xffd43b},
	"python3":   {0x3776ab, 0xffd43b},
	"ipython":   {0x3776ab, 0xffd43b},
	"ruby":      {0xcc342d, 0xffffff},
	"irb":       {0xcc342d, 0xffffff},
	"lua":       {0x2c2d72, 0xffffff},
	"go":        {0x00add8, 0xffffff},
	"cargo":     {0x2b2b2b, 0xf4a261},
	"rustc":     {0x2b2b2b, 0xf4a261},
	"php":       {0x777bb4, 0xffffff},
	"swift":     {0xf05138, 0xffffff},
	"kotlin":    {0x7f52ff, 0xffffff},
	"make":      {0x6b7280, 0xffffff},
	"tmux":      {0x1bb91f, 0xffffff},
	"docker":    {0x2496ed, 0xffffff},
	"ssh":       {0x5b4bd6, 0xffffff},
	"mosh":      {0x5b4bd6, 0xffffff},
	"lazygit":   {0x3f8f4f, 0xffffff},
	"tig":       {0xf05032, 0xffffff},
	"git":       {0xf05032, 0xffffff},
	"vim":       {0x019733, 0xffffff},
	"nvim":      {0x2b7a3d, 0xffffff},
	"vi":        {0x019733, 0xffffff},
	"view":      {0x019733, 0xffffff},
	"hx":        {0x281733, 0xc7a3f5},
	"emacs":     {0x7f5ab6, 0xffffff},
	"less":      {0x475569, 0xffffff},
	"man":       {0x475569, 0xffffff},
	"htop":      {0x1f6f43, 0xa7f3c4},
	"btop":      {0x1f6f43, 0xa7f3c4},
	"top":       {0x1f6f43, 0xa7f3c4},
	"psql":      {0x336791, 0xffffff},
	"mysql":     {0x00758f, 0xffffff},
	"redis-cli": {0xd82c20, 0xffffff},
}

var programs = map[string]program{
	"claude":      {Name: "Claude Code", Glyph: glyphOf(glyphClaude), Agent: true},
	"claude-code": {Name: "Claude Code", Glyph: glyphOf(glyphClaude), Agent: true},
	"codex":       {Name: "Codex", Glyph: glyphOf(glyphCodex), Agent: true},
	"pi":          {Name: "Pi", Glyph: glyphOf(glyphPi), Agent: true},
	"gemini":      {Name: "Gemini", Glyph: glyphOf(glyphGemini), Agent: true},
	"opencode":    {Name: "opencode", Glyph: glyphOf(glyphOpenCode), Agent: true},
	"aider":       {Name: "Aider", Glyph: lucide.Bot, Agent: true},
	"amp":         {Name: "Amp", Glyph: glyphOf(glyphAmp), Agent: true},
	"grok":        {Name: "Grok", Glyph: glyphOf(glyphGrok), Agent: true},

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

// coreAgentNames are the coding agents herdr-core reports that have no brand
// mark yet: they still get the generic agent tile and count as agents in the
// sidebar's Agents view, so aliases such as "cursor-agent" do not vanish into
// a hash-coloured square.
var coreAgentNames = map[string]string{
	"copilot": "Copilot", "cursor": "Cursor", "kiro": "Kiro", "agy": "Antigravity",
	"qodercli": "Qoder", "kilo": "Kilo Code", "qwen": "Qwen Code", "kimi": "Kimi",
	"devin": "Devin", "droid": "Droid", "cline": "Cline", "goose": "Goose",
	"hermes": "Hermes", "mastracode": "Mastra Code", "letta": "Letta", "crush": "Crush",
}

func init() {
	for name, label := range coreAgentNames {
		if _, ok := programs[name]; ok {
			continue
		}
		programs[name] = program{Name: label, Glyph: lucide.Bot, Agent: true}
	}
	for name, p := range programs {
		if tc, ok := tileColors[name]; ok {
			p.TileBg, p.TileFg = tc[0], tc[1]
		} else if p.Agent && p.TileBg == 0 {
			p.TileBg, p.TileFg = 0x1f2937, 0xffffff
		}
		programs[name] = p
	}
	for _, s := range []string{"zsh", "bash", "fish", "sh", "dash", "nu", "pwsh", "elvish", "xonsh", "tcsh", "csh", "ksh", "cmd", "powershell"} {
		p := shellTile
		p.Name = s
		programs[s] = p
	}
}

// programAliases folds the names herdr-core and npm report a coding agent
// under onto the program table's key, as alma's hubsnap.go does. Without
// this "gemini-cli" or "grok-build" falls through to a hash-coloured tile
// and Agents misses the terminal.
var programAliases = map[string]string{
	"claude-code":     "claude",
	"github-copilot":  "copilot",
	"cursor-agent":    "cursor",
	"kiro-cli":        "kiro",
	"antigravity":     "agy",
	"antigravity-cli": "agy",
	"qoder":           "qodercli",
	"kilo-code":       "kilo",
	"kilocode":        "kilo",
	"open-code":       "opencode",
	"open_code":       "opencode",
	"qwen-code":       "qwen",
	"gemini-cli":      "gemini",
	"kimi-cli":        "kimi",
	"grok-cli":        "grok",
	"grok-build":      "grok",
	"omp":             "pi",
}

// programOf returns how a program shows, by process name.
func programOf(name string) program {
	name = strings.TrimPrefix(baseName(name), "-")
	key := strings.ToLower(name)
	if alias, ok := programAliases[key]; ok {
		key = alias
	}
	if p, ok := programs[key]; ok {
		return p
	}
	if name == "" {
		return program{Name: "Terminal", Glyph: lucide.SquareTerminal, TileBg: 0x1d2420, TileFg: 0x5fd38d}
	}
	bg, fg := hashTile(name)
	return program{Name: name, Glyph: lucide.SquareTerminal, TileBg: bg, TileFg: fg}
}

// hashTile picks a tile colour for an unknown program, the same every time.
func hashTile(s string) (bg, fg uint32) {
	palette := []uint32{0x6d5bd0, 0x2f80ed, 0x0f9d8a, 0xd9822b, 0xc2417d, 0x3a7d44, 0x8a5a44, 0x4e5d94}
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return palette[h%uint32(len(palette))], 0xffffff
}

// terminalProcessName picks the process a terminal runs: its foreground
// program, else its argv[0], else its short agent name.
func terminalProcessName(t hc.Terminal) string {
	if t.Foreground != nil {
		if t.Foreground.Name != "" {
			return t.Foreground.Name
		}
		if len(t.Foreground.Argv) > 0 {
			return t.Foreground.Argv[0]
		}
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
		if t.Name == "shell" {
			return shellTile
		}
		if t.Name != "" {
			return program{Name: t.Name, Glyph: lucide.SquareTerminal, TileBg: 0x1d2420, TileFg: 0x5fd38d}
		}
		return program{Name: "Terminal", Glyph: lucide.SquareTerminal, TileBg: 0x1d2420, TileFg: 0x5fd38d}
	}
	return programOf(name)
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}
