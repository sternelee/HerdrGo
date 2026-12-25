package panereaders

// Where a pane's transcript is. herdr-core names a terminal's program and
// its folder but not its session, so the newest transcript an agent keeps
// for that folder is the pane's (alma's herdrtranscript finders know the
// session id; these don't, and say so).

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reLeadSep  = regexp.MustCompile(`^[/\\]`)
	reDirSeps  = regexp.MustCompile(`[/\\:]`)
	rePiFile   = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d-\d{3}Z_[0-9A-Za-z_-]+\.jsonl$`)
	reRollout  = regexp.MustCompile(`^rollout-.*\.jsonl$`)
	reValidSID = regexp.MustCompile(`^[0-9a-fA-F-]+$`)
)

// ValidSessionID is validSessionId: what an agent's own id looks like.
func ValidSessionID(id string) bool {
	return len(id) > 0 && len(id) <= 80 && reValidSID.MatchString(id)
}

// ClaudeProjectDir is cwd.replace(/[^A-Za-z0-9]/g, '-'), per UTF-16 unit:
// the folder Claude Code keeps a project's transcripts in.
func ClaudeProjectDir(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// PiSessionDirName is piSessionDirName: `--a-b--`.
func PiSessionDirName(cwd string) string {
	return "--" + reDirSeps.ReplaceAllString(reLeadSep.ReplaceAllString(cwd, ""), "-") + "--"
}

// FindClaudeTranscript is the newest Claude Code transcript of cwd, in the
// config folder $CLAUDE_CONFIG_DIR names or ~/.claude; "" for none.
func FindClaudeTranscript(cwd, home, envDir string) string {
	if cwd == "" {
		return ""
	}
	var roots []string
	for _, d := range []string{envDir, filepath.Join(home, ".claude")} {
		if d != "" {
			roots = append(roots, filepath.Join(d, "projects", ClaudeProjectDir(cwd)))
		}
	}
	roots = uniqNonEmpty(roots)
	for _, root := range roots {
		if file := newestIn(root, func(name string) bool { return strings.HasSuffix(name, ".jsonl") }); file != "" {
			return file
		}
	}
	return ""
}

// FindClaudeSession is the transcript of one Claude session id, where the
// config folders keep it: cwd's project folder first, then any.
func FindClaudeSession(id, cwd, home, envDir string) string {
	if !ValidSessionID(id) {
		return ""
	}
	var roots []string
	for _, d := range []string{envDir, filepath.Join(home, ".claude")} {
		if d != "" {
			roots = append(roots, filepath.Join(d, "projects"))
		}
	}
	roots = uniqNonEmpty(roots)
	if cwd != "" {
		for _, root := range roots {
			if p := filepath.Join(root, ClaudeProjectDir(cwd), id+".jsonl"); fileExists(p) {
				return p
			}
		}
	}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if p := filepath.Join(root, e.Name(), id+".jsonl"); fileExists(p) {
				return p
			}
		}
	}
	return ""
}

// FindPiTranscript is the newest pi (or omp) session file of cwd, from the
// folder pi keeps a folder's sessions in; "" for none.
func FindPiTranscript(cwd, home, agent string) string {
	if cwd == "" {
		return ""
	}
	kind := ".pi"
	if agent == "omp" {
		kind = ".omp"
	}
	root := filepath.Join(home, kind, "agent", "sessions", PiSessionDirName(cwd))
	return newestIn(root, func(name string) bool { return rePiFile.MatchString(name) })
}

// CodexHomes is the Codex homes to look in: $CODEX_HOME and ~/.codex.
func CodexHomes(home, envDir string) []string {
	var out []string
	for _, d := range []string{envDir, filepath.Join(home, ".codex")} {
		if d == "" {
			continue
		}
		if abs, err := filepath.Abs(d); err == nil {
			out = append(out, abs)
		}
	}
	return uniqNonEmpty(out)
}

// FindCodexTranscript is the newest Codex rollout whose session_meta names
// cwd, in the Codex homes; "" for none. Only today's and yesterday's
// folders are walked: Codex starts a rollout in today's.
func FindCodexTranscript(cwd, home, envDir string) string {
	if cwd == "" {
		return ""
	}
	for _, h := range CodexHomes(home, envDir) {
		root := filepath.Join(h, "sessions")
		years, _ := os.ReadDir(root)
		// Years, then months, then days: newest first, two days deep.
		for yi := len(years) - 1; yi >= 0; yi-- {
			if !years[yi].IsDir() {
				continue
			}
			months, _ := os.ReadDir(filepath.Join(root, years[yi].Name()))
			for mi := len(months) - 1; mi >= 0; mi-- {
				if !months[mi].IsDir() {
					continue
				}
				days, _ := os.ReadDir(filepath.Join(root, years[yi].Name(), months[mi].Name()))
				for di := len(days) - 1; di >= 0 && di >= len(days)-2; di-- {
					if !days[di].IsDir() {
						continue
					}
					dir := filepath.Join(root, years[yi].Name(), months[mi].Name(), days[di].Name())
					if file := newestIn(dir, func(name string) bool {
						return reRollout.MatchString(name) && codexRolloutCwd(filepath.Join(dir, name)) == cwd
					}); file != "" {
						return file
					}
				}
			}
		}
	}
	return ""
}

// codexRolloutCwd is the folder a rollout's first line says it began in.
func codexRolloutCwd(file string) string {
	lines, err := headLines(file, 64*1024)
	if err != nil || len(lines) == 0 {
		return ""
	}
	e := parseLine(lines[0])
	if e == nil {
		return ""
	}
	return orBlank(objOf(e.Val("payload")).Val("cwd"))
}

// FindTranscript is the pane's transcript by its program and folder.
func FindTranscript(agent, cwd, home string, getenv func(string) string) string {
	if cwd == "" || home == "" {
		return ""
	}
	switch agent {
	case "claude":
		return FindClaudeTranscript(cwd, home, getenv("CLAUDE_CONFIG_DIR"))
	case "codex":
		return FindCodexTranscript(cwd, home, getenv("CODEX_HOME"))
	case "pi", "omp":
		return FindPiTranscript(cwd, home, agent)
	}
	return ""
}

// newestIn is the newest file in dir that fits, by its modification time;
// "" for none.
func newestIn(dir string, fits func(string) bool) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best, bestAt := "", int64(-1)
	for _, e := range entries {
		if e.IsDir() || !fits(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if at := info.ModTime().UnixMilli(); at > bestAt {
			best, bestAt = filepath.Join(dir, e.Name()), at
		}
	}
	return best
}

func uniqNonEmpty(list []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
