package panereaders

// The readers behind a pane's extras (alma's PaneReaders): where herdr-core
// misreads an agent, its transcript or its screen says what it does. A
// transcript is read again only when it changes; a screen is read in the
// background, at most every 2 s, and a change sends the snapshot again.
//
// The hooks may be nil: Spawn falls back to a goroutine, After to
// time.AfterFunc, Read to no screen at all.

import (
	"os"
	"sync"
	"time"
)

// Pane is what the readers need of a pane.
type Pane struct {
	Address string
	// Agent is the program's short name as the core sends it: claude, codex,
	// pi, omp, agy, grok or a shell's name.
	Agent string
	// Cwd is where it runs.
	Cwd string
	// Status is the core's status word: idle, working, done, blocked or "".
	Status string
	// Machine is "" on this computer, else the machine's name.
	Machine string
	// Live is false once the program exited.
	Live bool
}

// Info is what the readers say of a pane.
type Info struct {
	// Asks: a question of the person is up, on the screen or in the
	// transcript (Claude's AskUserQuestion, pi's ask, agy's ask_question).
	Asks bool
	// Permission is a yes/no approval on the screen (Claude Code's "Do you
	// want to proceed?", omp's framed approval box).
	Permission *PermissionPrompt
	// Limit is the usage limit the agent hit, from its transcript or its
	// screen's tail.
	Limit *UsageLimitInfo
	// Model is the model the session runs on, as its transcript says.
	Model string
	// Goal: an omp or pi goal goes on between two rounds.
	Goal bool
	// GoalDetail is that goal.
	GoalDetail *Goal
	// Turn is the transcript's turn, when one was read.
	Turn *Turn
	// Transcript is the file that was read, "" for none.
	Transcript string
	// ScreenAt is when the screen was last read (zero: never).
	ScreenAt time.Time
}

// KnownAgent reports whether the readers know an agent's transcripts and
// screens. A shell's screen says nothing they can read.
func KnownAgent(agent string) bool {
	switch agent {
	case "claude", "codex", "pi", "omp", "agy", "grok":
		return true
	}
	return false
}

// Readers keeps what each reader last saw. Every hook may be nil.
type Readers struct {
	// Read asks for a pane's screen; "" and an error when it can't.
	Read func(address string) (string, error)
	// Home is the user's home ("" for os.UserHomeDir).
	Home string
	// Getenv is the environment (nil: os.Getenv).
	Getenv func(string) string
	// Now is the clock (nil: time.Now).
	Now func() time.Time
	// Spawn runs a screen read (nil: a goroutine).
	Spawn func(func())
	// After schedules f after d (nil: time.AfterFunc).
	After func(time.Duration, func())
	// Redecorate asks for the pane's info again: a screen read changed what
	// the pane shows.
	Redecorate func()

	mu    sync.Mutex
	panes map[string]*paneSeen
}

type paneSeen struct {
	agent, cwd, machine string
	live                bool

	// screen: what the last read said, and when the pane was last asked.
	screen   string
	screenAt time.Time
	sig      string
	asks     bool
	perm     *PermissionPrompt
	limit    *UsageLimitInfo

	// transcript: where it is, when it was looked for, and what it said.
	trFile   string
	trLooked time.Time
	trMtime  int64
	trSize   int64
	settings *Settings
	turn     *Turn
	trLimit  *UsageLimitInfo
	goal     *Goal
}

func (r *Readers) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Readers) home() string {
	if r.Home != "" {
		return r.Home
	}
	h, _ := os.UserHomeDir()
	return h
}

func (r *Readers) getenv(k string) string {
	if r.Getenv != nil {
		return r.Getenv(k)
	}
	return os.Getenv(k)
}

func (r *Readers) spawn(f func()) {
	if r.Spawn != nil {
		r.Spawn(f)
		return
	}
	go f()
}

func (r *Readers) after(d time.Duration, f func()) {
	if r.After != nil {
		r.After(d, f)
		return
	}
	time.AfterFunc(d, f)
}

func (r *Readers) redecorate() {
	if r.Redecorate != nil {
		r.Redecorate()
	}
}

func (r *Readers) init() {
	if r.panes == nil {
		r.panes = map[string]*paneSeen{}
	}
}

// Forget drops what was kept of an address (its pane closed).
func (r *Readers) Forget(address string) {
	if r == nil || address == "" {
		return
	}
	r.mu.Lock()
	r.init()
	delete(r.panes, address)
	r.mu.Unlock()
}

// Retain forgets every pane not in keep: their panes closed.
func (r *Readers) Retain(keep map[string]bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.init()
	for addr := range r.panes {
		if !keep[addr] {
			delete(r.panes, addr)
		}
	}
	r.mu.Unlock()
}

// Observe is what the readers say of pane now, from what they read before.
// A due screen read is started in the background; its answer comes back
// through Redecorate.
func (r *Readers) Observe(p Pane) Info {
	if r == nil || p.Address == "" {
		return Info{}
	}
	r.mu.Lock()
	r.init()
	seen := r.panes[p.Address]
	if seen == nil || seen.agent != p.Agent || seen.cwd != p.Cwd || seen.machine != p.Machine {
		seen = &paneSeen{agent: p.Agent, cwd: p.Cwd, machine: p.Machine, trSize: -1}
		r.panes[p.Address] = seen
	}
	seen.live = p.Live
	now := r.now()
	nowMS := float64(now.UnixMilli())

	// 1. The transcript: read again when its file changes; looked for again
	//    every 30 s while it is missing.
	if p.Machine == "" && KnownAgent(p.Agent) {
		if seen.trFile == "" && now.Sub(seen.trLooked) > 30*time.Second {
			seen.trLooked = now
			seen.trFile = FindTranscript(p.Agent, p.Cwd, r.home(), r.getenv)
		}
		if seen.trFile != "" {
			if st, err := os.Stat(seen.trFile); err == nil {
				if mt, sz := st.ModTime().UnixMilli(), st.Size(); mt != seen.trMtime || sz != seen.trSize {
					seen.trMtime, seen.trSize = mt, sz
					seen.settings = ReadSettings(p.Agent, seen.trFile)
					seen.goal = readGoal(p.Agent, seen.trFile, nowMS)
					lines := TailLines(seen.trFile, 0)
					seen.turn = turnOf(p.Agent, lines)
					seen.trLimit = TranscriptUsageLimit(p.Agent, lines, now)
				}
			} else {
				seen.trFile = ""
				seen.settings, seen.turn, seen.goal, seen.trLimit = nil, nil, nil, nil
			}
		}
	}

	// 2. The screen: read again when the pane's signature changes or every
	//    2 s, for agents whose screens the readers know.
	sig := p.Agent + "|" + p.Status + "|" + p.Cwd
	due := p.Live && r.Read != nil && (seen.sig != sig || now.Sub(seen.screenAt) >= 2*time.Second)
	if due {
		seen.screenAt = now
		seen.sig = sig
	}
	info := seen.info(nowMS)
	r.mu.Unlock()

	if due {
		address := p.Address
		r.spawn(func() {
			text, err := r.Read(address)
			if err != nil {
				return
			}
			now := r.now()
			r.mu.Lock()
			s := r.panes[address]
			if s == nil {
				r.mu.Unlock()
				return
			}
			asks, perm := WaitsOnPerson(text), ParsePermissionPrompt(text)
			limit := ParseScreenUsageLimit(text, now)
			changed := asks != s.asks || !permEqual(perm, s.perm) || !limit.Equal(s.limit)
			s.screen, s.screenAt = text, now
			s.asks, s.perm, s.limit = asks, perm, limit
			r.mu.Unlock()
			// The core sends nothing new while the agent waits, so look again
			// until it stops.
			r.after(2*time.Second, r.redecorate)
			if changed {
				r.redecorate()
			}
		})
	}
	return info
}

// Snapshot is what the readers last said of address, without reading again.
func (r *Readers) Snapshot(address string) Info {
	if r == nil {
		return Info{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.panes[address]
	if s == nil {
		return Info{}
	}
	return s.info(float64(r.now().UnixMilli()))
}

// info is what the pane's last reads say. Caller holds r.mu.
func (s *paneSeen) info(nowMS float64) Info {
	var out Info
	out.Turn = s.turn
	out.Transcript = s.trFile
	out.ScreenAt = s.screenAt
	if s.settings != nil {
		out.Model = s.settings.Model
	}
	out.Limit = s.trLimit
	out.Asks = s.turn != nil && s.turn.Asks
	if s.screen != "" {
		out.Asks = out.Asks || s.asks
		out.Permission = s.perm
		if out.Limit == nil {
			out.Limit = s.limit
		}
	}
	if s.goal != nil {
		out.GoalDetail = s.goal
		out.Goal = PiGoalBetweenRounds(s.goal.Active(nowMS), float64(s.trMtime), nowMS)
	}
	return out
}

func permEqual(a, b *PermissionPrompt) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Question == b.Question && a.Screen == b.Screen
}

func turnOf(agent string, lines []string) *Turn {
	if read, ok := TurnReaders[agent]; ok {
		return read(lines)
	}
	return nil
}

// readGoal is the goal an agent's transcript says: omp and pi write one.
func readGoal(agent, file string, nowMS float64) *Goal {
	switch agent {
	case "pi", "omp":
		return PiGoal(file, nowMS)
	}
	return nil
}
