package hc

// herdr-core's records, as terminal.list and events.subscribe carry them.

// Status is a program's own status word and extras.
type Status struct {
	State    string `json:"state"`             // idle, working, done, blocked or error
	Msg      string `json:"msg"`               //
	Title    string `json:"title"`             //
	Kind     string `json:"kind"`              // permission, question or auth (blocked only)
	App      string `json:"app"`               //
	Progress *int   `json:"progress,omitzero"` //
}

// Label is one key/value pair a terminal carries, such as branch.
type Label struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Terminal is one pane in the herd.
type Terminal struct {
	Address        string   `json:"address"`              // t7, or box/t7 seen from another machine
	Name           string   `json:"name"`                 //
	Machine        string   `json:"machine"`              // rohan in rohan/t7; empty on this machine
	Cwd            string   `json:"cwd"`                  //
	Title          string   `json:"title"`                //
	Argv           []string `json:"argv"`                 //
	State          string   `json:"state"`                // live or finished
	Cols           int      `json:"cols"`                 //
	Rows           int      `json:"rows"`                 //
	Status         *Status  `json:"status,omitzero"`      //
	StatusMs       uint64   `json:"status_ms,omitzero"`   //
	CreatedMs      uint64   `json:"created_ms,omitzero"`  //
	FinishedMs     *uint64  `json:"finished_ms,omitzero"` //
	Labels         []Label  `json:"labels,omitzero"`      //
	Parent         string   `json:"parent"`               //
	Keep           bool     `json:"keep,omitzero"`        //
	Turn           uint64   `json:"turn,omitzero"`        //
	ForegroundName string   `json:"foreground_name"`      //
	ForegroundCwd  string   `json:"foreground_cwd"`       //
	ExitCode       *int     `json:"exit_code,omitzero"`   //
	Reason         string   `json:"reason"`               //
}

// Live reports whether the terminal still runs.
func (t *Terminal) Live() bool { return t.State == "live" }

// Word is the program's status word, empty when it never said.
func (t *Terminal) Word() string {
	if t.Status == nil {
		return ""
	}
	return t.Status.State
}

// Label returns what to call it: its name, its title, the program it
// runs, its address.
func (t *Terminal) DisplayName() string {
	switch {
	case t.Name != "":
		return t.Name
	case t.Title != "":
		return t.Title
	case len(t.Argv) > 0:
		return baseName(t.Argv[0])
	case t.ForegroundName != "":
		return t.ForegroundName
	}
	return t.Address
}

// Workspace is the space it belongs to: the last folder of where it runs.
func (t *Terminal) Workspace() string {
	dir := t.Cwd
	if dir == "" {
		dir = t.ForegroundCwd
	}
	if dir == "" {
		return "~"
	}
	trimmed := trimEnd(dir, "/")
	if trimmed == "" {
		return "/"
	}
	return baseName(trimmed)
}

// Note is the branch line, agent labels winning over a path guess.
func (t *Terminal) Note() string {
	for _, l := range t.Labels {
		if l.Key == "branch" {
			return l.Value
		}
	}
	return t.Workspace()
}

// Stamp is when the status changed, for "39m".
func (t *Terminal) Stamp() (uint64, bool) {
	if t.StatusMs != 0 {
		return t.StatusMs, true
	}
	if t.FinishedMs != nil && *t.FinishedMs != 0 {
		return *t.FinishedMs, true
	}
	return 0, false
}

// Machine is one machine the core knows.
type Machine struct {
	Name      string  `json:"name"`
	Target    string  `json:"target"`
	Host      string  `json:"host"`
	Version   string  `json:"version"`
	ID        string  `json:"id"`
	State     string  `json:"state"` // connecting, connected, needs_login or unreachable
	Temporary bool    `json:"temporary,omitzero"`
	SinceMs   *uint64 `json:"since_ms,omitzero"`
	Why       string  `json:"why"`
}

// Connected reports whether the machine is reachable.
func (m *Machine) Connected() bool { return m.State == "connected" }

func baseName(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}

func trimEnd(s, cut string) string {
	for len(s) >= len(cut) && s[len(s)-len(cut):] == cut {
		s = s[:len(s)-len(cut)]
	}
	return s
}
