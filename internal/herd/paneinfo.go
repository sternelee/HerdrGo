package herd

// What the pane readers say of each agent, as the store keeps it: alma's
// snapshot extras for HerdrGo. herdr-core names a program's status when the
// program speaks its protocol; where it doesn't, or where its word is
// wrong, the agent's screen and its transcript say what it does — a
// question waiting for the person, an approval, a usage limit, the model
// it runs on, an omp goal going on between two rounds.
//
// A screen is read through the core (terminal.read), at most every 2 s per
// pane, in the background; a transcript is read when its file changes; and
// Infos changes only when one of them says something new, so a view can
// key a badge on it.

import (
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"sternelee/herdr-go/internal/panereaders"

	"github.com/nsgo-dev/nsgo/core"
)

// PaneInfo is what the readers say of one agent.
type PaneInfo = panereaders.Info

// infosEqual compares two snapshots cheaply enough for a signal's
// notification dedup.
func infosEqual(a, b map[string]PaneInfo) bool {
	return reflect.DeepEqual(a, b)
}

// Infos is what the readers say of each agent, by address.
func (s *Store) Infos() *core.Signal[map[string]PaneInfo] { return s.infos }

// PaneInfo is what the readers say of address; the zero Info while nothing
// is known of it.
func (s *Store) PaneInfo(address string) PaneInfo {
	if s.infos == nil {
		return PaneInfo{}
	}
	return s.infos.Get()[address]
}

// paneReaders builds the readers behind Infos: they read a pane's screen
// through the core, and ask for the snapshot again when a read says
// something new.
func (s *Store) paneReaders() *panereaders.Readers {
	return &panereaders.Readers{
		Read:       s.readScreen,
		Redecorate: func() { s.post(s.observePanes) },
	}
}

// readScreen asks the core for a pane's screen plus scrollback, bounded by
// 3 s; the text, or an error when the core can't be asked.
func (s *Store) readScreen(address string) (string, error) {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c == nil || !c.Alive() {
		return "", errNoCore
	}
	type reply struct {
		Text string `json:"text"`
	}
	done := make(chan reply, 1)
	failed := make(chan struct{}, 1)
	err := c.CallFunc("terminal.read", map[string]any{"terminal": address, "lines": 200},
		func(result json.RawMessage, errText string) {
			var r reply
			if errText == "" && json.Unmarshal(result, &r) == nil {
				done <- r
				return
			}
			failed <- struct{}{}
		})
	if err != nil {
		return "", err
	}
	select {
	case r := <-done:
		return r.Text, nil
	case <-failed:
		return "", errNoScreen
	case <-time.After(3 * time.Second):
		return "", errNoScreen
	}
}

// paneReadTick is how often the herd's agents are looked at again while one
// is live, so a pane that changed without an event is still read.
const paneReadTick = 2 * time.Second

// observePanes reads what it can of every agent pane and publishes it.
// Engine goroutine.
func (s *Store) observePanes() {
	if s.readers == nil || s.infos == nil || s.demo {
		return
	}
	keep := map[string]bool{}
	live := false
	next := map[string]PaneInfo{}
	for _, t := range s.Terminals.Get() {
		if !panereaders.KnownAgent(t.Agent) {
			continue
		}
		keep[t.Address] = true
		if t.Live() {
			live = true
		}
		next[t.Address] = s.readers.Observe(panereaders.Pane{
			Address: t.Address,
			Agent:   t.Agent,
			Cwd:     paneFolder(t),
			Status:  t.Word(),
			Machine: t.Machine,
			Live:    t.Live(),
		})
	}
	s.readers.Retain(keep)
	if len(next) == 0 {
		if len(s.infos.Get()) > 0 {
			s.infos.Set(map[string]PaneInfo{})
		}
		return
	}
	if !reflect.DeepEqual(s.infos.Get(), next) {
		s.infos.Set(next)
	}
	// Look again in a moment while an agent is live: the core sends nothing
	// new while an agent waits on the person.
	if live {
		s.armPaneRead()
	}
}

// paneReadGen tells a scheduled look apart from a newer one, so only the
// last of them arms another.
func (s *Store) armPaneRead() {
	s.paneGen++
	gen := s.paneGen
	s.cx.AfterFunc(paneReadTick, func() {
		if s.paneGen != gen {
			return
		}
		s.observePanes()
	})
}

// paneFolder is where a terminal runs: its own folder, else its foreground
// program's.
func paneFolder(t Terminal) string {
	if t.Cwd != "" {
		return t.Cwd
	}
	if t.Foreground != nil && t.Foreground.Cwd != "" {
		return t.Foreground.Cwd
	}
	return t.ForegroundCwd
}

// errNoCore is what readScreen answers with no core to ask.
var errNoCore = errors.New("herdr: no core")

// errNoScreen is what readScreen answers when the core couldn't read it.
var errNoScreen = errors.New("herdr: no screen")
