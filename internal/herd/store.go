package herd

// The app's state: machines, terminals and the open transcript, as NSGo
// signals the UI reads. The hc client's callbacks arrive on its reader
// goroutines and post onto the engine's.

import (
	"encoding/json"
	"os"
	"reflect"
	"sync"
	"time"

	"sternelee/herdr-go/internal/hc"

	"github.com/nsgo-dev/nsgo/core"
)

// Machine is one machine the core knows.
type Machine = hc.Machine

// Terminal is one pane in the herd.
type Terminal = hc.Terminal

// ConnState is how the connection stands.
type ConnState int

const (
	ConnOff ConnState = iota
	ConnConnecting
	ConnReady
	ConnFailed
	ConnDemo
)

// Store holds the reactive app state and the hc client behind it.
type Store struct {
	cx *core.Scope

	Conn      *core.Signal[ConnState]
	Machines  *core.Signal[[]Machine]
	Terminals *core.Signal[[]Terminal]
	// Selected is the open agent's address, "" when none is.
	Selected *core.Signal[string]
	// Blocks is the open agent's transcript.
	Blocks *core.Signal[[]Block]
	// Age is a monotonically growing revision of the transcript, so rows
	// can key on it.
	Age *core.Signal[int]
	// GridRev bumps whenever any grid paints.
	GridRev *core.Signal[int]
	// Layout is the tabs and split panes.
	Layout *Layout

	client *hc.Client
	// atts are the live attaches by terminal address.
	atts map[string]*attachState
	// sizes remembers each pane's box in cols and rows.
	sizes map[string][2]int

	mu       sync.Mutex
	demo     bool
	lastRead string

	pollMu  sync.Mutex
	polling string
	cancel  chan struct{}
}

// NewStore builds the signals under cx.
func NewStore(cx *core.Scope) *Store {
	store := &Store{
		cx:        cx,
		Conn:      core.NewSignal(cx, ConnOff),
		Machines:  core.NewSignalFunc(cx, []Machine{}, sliceEqual[Machine]),
		Terminals: core.NewSignalFunc(cx, []Terminal{}, sliceEqual[Terminal]),
		Selected:  core.NewSignal(cx, ""),
		Blocks:    core.NewSignalFunc(cx, []Block{}, sliceEqual[Block]),
		Age:       core.NewSignal(cx, 0),
		GridRev:   core.NewSignal(cx, 0),
		atts:      map[string]*attachState{},
		sizes:     map[string][2]int{},
	}
	store.Layout = NewLayout(cx)
	return store
}

// sliceEqual compares slices of app records cheaply enough for a signal's
// notification dedup.
func sliceEqual[T any](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

// post runs fn on the engine goroutine under the root's scope.
func (s *Store) post(fn func()) {
	if s.cx.Disposed() {
		return
	}
	s.cx.Post(fn)
}

// showDemo stands in when there is no core to reach. It runs on the
// engine goroutine, so the signals set directly.
func (s *Store) showDemo() {
	s.mu.Lock()
	s.demo = true
	s.mu.Unlock()
	s.Conn.Set(ConnDemo)
	s.Machines.Set(demoMachines)
	s.Terminals.Set(demoTerminals)
	s.Layout.OpenAddress("t1")
	// The demo opens the agent's transcript, not the grid.
	if _, p := s.Layout.FocusedPane(); p != nil {
		p.Chat = true
	}
	s.syncPanes()
}

// Connect dials herdr-core: the socket when there is one, else
// `hc connect`; with neither it stands in with the demo herd.
func (s *Store) Connect() {
	if os.Getenv("HERDR_DEMO") == "1" {
		s.showDemo()
		return
	}
	socket := hc.SocketPath()
	exe := hc.FindHc()
	if socket == "" && exe == "" {
		s.showDemo()
		return
	}
	s.post(func() { s.Conn.Set(ConnConnecting) })
	c := hc.NewClient(hc.Handler{
		Result: func(method string, result json.RawMessage, errText string) {
			if errText != "" {
				return
			}
			switch method {
			case "terminal.list":
				var reply struct {
					Terminals []Terminal `json:"terminals"`
					Machines  []Machine  `json:"machines"`
				}
				if json.Unmarshal(result, &reply) == nil {
					s.post(func() {
						s.Terminals.Set(reply.Terminals)
						if len(reply.Machines) > 0 {
							s.Machines.Set(reply.Machines)
						}
					})
				}
			case "terminal.read":
				var reply struct {
					Text string `json:"text"`
				}
				if json.Unmarshal(result, &reply) == nil {
					blocks := Parse(reply.Text)
					s.post(func() {
						// A read races a selection change; keep the
						// agent the read was for only.
						if s.lastRead != "" && s.Selected.Get() == s.lastRead {
							s.Blocks.Set(blocks)
							s.Age.Update(func(n int) int { return n + 1 })
						}
					})
				}
			}
		},
		Event: func(params json.RawMessage) { s.onEvent(params) },
		StateChanged: func(state hc.State, why string) {
			s.post(func() {
				switch state {
				case hc.StateReady:
					s.Conn.Set(ConnReady)
					s.mu.Lock()
					cc := s.client
					s.mu.Unlock()
					if cc != nil {
						s.refreshLists(cc)
					}
				case hc.StateFailed:
					s.Conn.Set(ConnFailed)
				}
			})
		},
	})
	s.mu.Lock()
	s.client = c
	s.mu.Unlock()
	if err := c.Start(socket, exe); err != nil {
		s.showDemo()
	}
}

func (s *Store) refreshLists(c *hc.Client) {
	c.Call("terminal.list", map[string]any{"all": true})
	c.Call("machine.list", map[string]any{})
}

// onEvent refreshes what an event touches.
func (s *Store) onEvent(params json.RawMessage) {
	var ev struct {
		Type     string    `json:"type"`
		Address  string    `json:"address"`
		Terminal *Terminal `json:"terminal"`
	}
	if json.Unmarshal(params, &ev) != nil {
		return
	}
	switch ev.Type {
	case "created", "removed", "restarted", "finished", "title", "status":
		s.mu.Lock()
		c := s.client
		s.mu.Unlock()
		if c != nil {
			c.Call("terminal.list", map[string]any{"all": true})
		}
	}
	// An event about the open agent reads its screen at once.
	s.pollMu.Lock()
	open := s.polling
	s.pollMu.Unlock()
	if ev.Address != "" && ev.Address == open && ev.Terminal != nil {
		t := *ev.Terminal
		s.post(func() { s.refreshOne(t) })
	}
}

// Select opens an agent in the focused pane of the active tab.
// Called from UI handlers, on the engine goroutine.
func (s *Store) Select(address string) {
	s.Layout.OpenAddress(address)
	s.syncPanes()
}

// FocusDirection moves the focus to the pane in dir and re-syncs.
func (s *Store) FocusDirection(dir string) bool {
	if !s.Layout.FocusDirection(dir) {
		return false
	}
	s.syncPanes()
	return true
}

// MoveTab moves tab i by delta.
func (s *Store) MoveTab(i, delta int) {
	s.Layout.MoveTab(i, delta)
}

// FocusPane gives a pane the focus and re-syncs attaches and the chat
// poller. Engine goroutine.
func (s *Store) FocusPane(paneID string) {
	s.Layout.FocusPane(paneID)
	s.syncPanes()
}

// OpenPaneAddress shows address in a specific pane.
func (s *Store) OpenPaneAddress(paneID, address string) {
	t := s.Layout.ActiveTab()
	if t == nil {
		return
	}
	if _, p := FindPane(t, paneID); p == nil {
		return
	}
	if t.Zoom != "" && t.Zoom != paneID {
		t.Zoom = ""
	}
	// If another pane in this tab already shows the address, swap it out
	// so one terminal is never attached twice in a tab.
	if other := PaneByAddress(t, address); other != nil && other.ID != paneID {
		other.Address = ""
	}
	_, p := FindPane(t, paneID)
	p.Address = address
	p.Chat = false
	t.Focus = paneID
	s.Layout.Version.Update(func(n int) int { return n + 1 })
	s.syncPanes()
}

// SplitFocused splits the focused pane; vertical stacks (split down). The
// new pane takes the next free terminal, or is left empty.
func (s *Store) SplitFocused(vertical bool) {
	t := s.Layout.ActiveTab()
	if t == nil {
		return
	}
	p := s.Layout.Split("", vertical, s.freeAddress(t))
	_ = p
	s.syncPanes()
}

// SplitPane splits a specific pane.
func (s *Store) SplitPane(paneID string, vertical bool) {
	t := s.Layout.ActiveTab()
	if t == nil {
		return
	}
	s.Layout.Split(paneID, vertical, s.freeAddress(t))
	s.syncPanes()
}

// freeAddress picks the first terminal not yet shown in the tab.
func (s *Store) freeAddress(t *Tab) string {
	used := map[string]bool{}
	for _, p := range AllPanes(t) {
		if p.Address != "" {
			used[p.Address] = true
		}
	}
	for _, term := range s.Terminals.Get() {
		if !used[term.Address] {
			return term.Address
		}
	}
	return ""
}

// ClosePane closes a pane, folds its split and re-syncs.
func (s *Store) ClosePane(paneID string) {
	s.Layout.ClosePane(paneID)
	s.syncPanes()
}

// CloseTab closes tab i, then re-syncs.
func (s *Store) CloseTab(i int) {
	s.Layout.CloseTab(i)
	s.syncPanes()
}

// NewTab opens a new tab showing the first free terminal.
func (s *Store) NewTab() {
	t := s.Layout.NewTab()
	if t == nil {
		return
	}
	if p := AllPanes(t); len(p) > 0 {
		if addr := s.freeAddress(t); addr != "" {
			p[0].Address = addr
		}
	}
	s.syncPanes()
}

// SetActiveTab switches tabs and re-syncs.
func (s *Store) SetActiveTab(i int) {
	s.Layout.SetActive(i)
	s.syncPanes()
}

// ToggleZoom toggles zoom on the focused (or given) pane.
func (s *Store) ToggleZoom(paneID string) {
	s.Layout.ToggleZoom(paneID)
	s.syncPanes()
}

// TogglePaneChat flips a pane between terminal grid and transcript.
func (s *Store) TogglePaneChat(paneID string) {
	s.Layout.ToggleChat(paneID)
	s.syncPanes()
}

// SetRatio resizes a split.
func (s *Store) SetRatio(nodeID string, ratio float32) {
	s.Layout.SetRatio(nodeID, ratio)
}

// RenameTab names a tab.
func (s *Store) RenameTab(i int, title string) {
	s.Layout.RenameTab(i, title)
}

// startPolling reads the open agent's screen: at once, then 0.2 s while
// it keeps changing, 1.2 s once it has been still twice.
func (s *Store) startPolling(address string) {
	s.pollMu.Lock()
	if s.cancel != nil {
		close(s.cancel)
	}
	s.cancel = make(chan struct{})
	stop := s.cancel
	s.polling = address
	s.pollMu.Unlock()
	s.mu.Lock()
	s.lastRead = address
	demo := s.demo
	c := s.client
	s.mu.Unlock()
	if address == "" {
		return
	}
	if demo || c == nil {
		s.Blocks.Set(demoTranscripts[address])
		s.Age.Update(func(n int) int { return n + 1 })
		return
	}

	go func() {
		var last string
		still := 0
		delay := 200 * time.Millisecond
		for {
			select {
			case <-stop:
				return
			default:
			}
			text := s.readOnce(address, stop)
			if text != last {
				last = text
				still = 0
				delay = 200 * time.Millisecond
				blocks := Parse(text)
				s.post(func() {
					s.Blocks.Set(blocks)
					s.Age.Update(func(n int) int { return n + 1 })
				})
			} else {
				still++
				if still >= 2 {
					delay = 1200 * time.Millisecond
				}
			}
			select {
			case <-stop:
				return
			case <-time.After(delay):
			}
		}
	}()
}

// readOnce asks the core for the screen plus scrollback and waits for the
// reply, bounded by 2 s, on the caller's goroutine.
func (s *Store) readOnce(address string, stop chan struct{}) string {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c == nil {
		return ""
	}
	done := make(chan string, 1)
	c.CallFunc("terminal.read", map[string]any{"terminal": address, "lines": 200},
		func(result json.RawMessage, errText string) {
			var reply struct {
				Text string `json:"text"`
			}
			if errText == "" && json.Unmarshal(result, &reply) == nil {
				done <- reply.Text
			} else {
				done <- ""
			}
		})
	select {
	case t := <-done:
		return t
	case <-stop:
		return ""
	case <-time.After(2 * time.Second):
		return ""
	}
}

// refreshOne updates one terminal in the list.
func (s *Store) refreshOne(t Terminal) {
	list := s.Terminals.Get()
	for i := range list {
		if list[i].Address == t.Address {
			list[i] = t
			break
		}
	}
	s.Terminals.Set(list)
}

// Refresh asks the core for fresh lists.
func (s *Store) Refresh() {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c != nil {
		c.Call("terminal.list", map[string]any{"all": true})
		c.Call("machine.list", map[string]any{})
	}
}

// Send sends the composer's text to the open agent. A leading / that the
// app knows is a command; anything else goes to the terminal.
func (s *Store) Send(text string) {
	if text == "" {
		return
	}
	switch text {
	case "/refresh":
		s.mu.Lock()
		c := s.client
		s.mu.Unlock()
		if c != nil {
			c.Call("terminal.list", map[string]any{"all": true})
		}
		return
	}
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil {
		// The demo appends the user's line so the view feels alive.
		blocks := append(append([]Block{}, s.Blocks.Get()...), Block{Kind: User, Text: text})
		s.Blocks.Set(blocks)
		s.Age.Update(func(n int) int { return n + 1 })
		return
	}
	c.Call("terminal.send", map[string]any{"terminal": s.Selected.Get(), "text": text + "\n"})
}

// NewAgent starts one on this machine, in cwd, with no line (a shell or
// the machine's default agent).
func (s *Store) NewAgent(name, cwd string) {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil {
		return
	}
	params := map[string]any{"name": name}
	if cwd != "" {
		params["cwd"] = cwd
	}
	c.Call("terminal.run", params)
}

// Stop ends an agent and removes its pane once it is gone.
func (s *Store) Stop(address string) {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil {
		return
	}
	c.Call("terminal.kill", map[string]any{"terminal": address})
}
