package panereaders

// What a session's transcript says it runs on: its model, its thinking
// level and its folder. herdr-core names a terminal's program but not its
// model, so the model a pane shows is read where the agent wrote it down —
// pi and omp in their session file's model_change entries (alma's
// herdrtranscript settings_other.go), Claude Code in each assistant
// message's model, Codex in a rollout's turn_context.

import (
	"os"
	"path/filepath"
	"strings"
)

// Settings is what a transcript says of its session.
type Settings struct {
	Cwd    string
	Model  string
	Effort string
}

// ReadSettings reads the model (and the folder, where the transcript says
// it) of agent's transcript at file; nil when nothing is known.
func ReadSettings(agent, file string) *Settings {
	if file == "" {
		return nil
	}
	switch agent {
	case "claude":
		return claudeSettings(file)
	case "codex":
		return codexSettings(file)
	case "pi", "omp":
		return piSettings(file)
	}
	return nil
}

// claudeSettings is the newest assistant message's model. Claude writes the
// model on every assistant record; a synthetic record (`<synthetic>`, its
// own API-error stand-in) says nothing of the session.
func claudeSettings(file string) *Settings {
	out := &Settings{}
	for _, line := range TailLines(file, 256*1024) {
		j := parseLine(line)
		if j == nil || j.Val("isSidechain") == true || j.Val("type") != "assistant" {
			continue
		}
		model := orBlank(objOrEmpty(j.Val("message")).Val("model"))
		if model == "" || model == "<synthetic>" {
			continue
		}
		out.Model = model
	}
	if out.Model == "" {
		return nil
	}
	return out
}

// codexSettings is the model of the newest turn_context, else of the
// rollout's session_meta, which also names the folder.
func codexSettings(file string) *Settings {
	out := &Settings{}
	for _, line := range TailLines(file, 0) {
		j := parseLine(line)
		if j == nil {
			continue
		}
		p := objOrEmpty(j.Val("payload"))
		switch j.Val("type") {
		case "session_meta":
			if out.Cwd == "" {
				out.Cwd = orBlank(p.Val("cwd"))
			}
			if out.Model == "" {
				out.Model = orBlank(p.Val("model"))
			}
		case "turn_context":
			if m := orBlank(p.Val("model")); m != "" {
				out.Model = m
			}
		}
	}
	if out.Model == "" && out.Cwd == "" {
		return nil
	}
	return out
}

// piSettings is what pi's footer shows, from its session file: the folder
// of its `session` line, and the model and thinking level of the newest
// model_change / thinking_level_change (a message's model stands in where
// there was no change yet).
func piSettings(file string) *Settings {
	out := &Settings{}
	lines, err := headLines(file, 256*1024)
	if err != nil {
		return nil
	}
	for _, line := range lines {
		e := parseLine(line)
		if e == nil {
			continue
		}
		switch e.Val("type") {
		case "session":
			if out.Cwd == "" {
				out.Cwd = orBlank(e.Val("cwd"))
			}
		case "model_change":
			if m := orBlank(e.Val("modelId")); m != "" {
				out.Model = m
			} else if m := orBlank(e.Val("model")); m != "" {
				out.Model = m
			}
		case "thinking_level_change":
			if s := orBlank(e.Val("thinkingLevel")); s != "" {
				out.Effort = strings.ToLower(s)
			}
		case "message":
			m := objOrEmpty(e.Val("message"))
			if out.Model == "" && m.Val("role") == "assistant" {
				out.Model = orBlank(m.Val("model"))
			}
		}
	}
	if out.Model == "" && out.Cwd == "" {
		return nil
	}
	return out
}

// headLines is the file's opening lines: all complete lines within max
// bytes, empty when none ends there.
func headLines(file string, max int64) ([]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	buf := make([]byte, min(max, st.Size()))
	n, err := f.ReadAt(buf, 0)
	if err != nil && n == 0 {
		return nil, err
	}
	buf = buf[:n]
	i := lastIndexByte(buf, '\n')
	if i < 0 {
		return nil, nil
	}
	return strings.Split(string(buf[:i]), "\n"), nil
}

func lastIndexByte(b []byte, c byte) int {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] == c {
			return i
		}
	}
	return -1
}

// TranscriptName is the file's base name, for a label.
func TranscriptName(file string) string { return filepath.Base(file) }
