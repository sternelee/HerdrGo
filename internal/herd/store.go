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
	// Grid is true when the open agent shows as a terminal grid rather
	// than as a transcript.
	Grid *core.Signal[bool]
	// GridRev bumps whenever the grid changes.
	GridRev *core.Signal[int]

	// Grid is the attached terminal's screen; only touched on the engine
	// goroutine, and the grid's revision via GridRev.
	// (Screen reads happen on the engine goroutine too: GridRev bumps are
	// posted there and the render reads Screen after bumping.)

	client *hc.Client
	att    *attachState

	mu       sync.Mutex
	demo     bool
	lastRead string

	pollMu  sync.Mutex
	polling string
	cancel  chan struct{}

	// The grid's box, in cols and rows, kept across selections.
	gridCols, gridRows int
	gridTouched        bool
}

// NewStore builds the signals under cx.
func NewStore(cx *core.Scope) *Store {
	return &Store{
		cx:        cx,
		Conn:      core.NewSignal(cx, ConnOff),
		Machines:  core.NewSignalFunc(cx, []Machine{}, sliceEqual[Machine]),
		Terminals: core.NewSignalFunc(cx, []Terminal{}, sliceEqual[Terminal]),
		Selected:  core.NewSignal(cx, ""),
		Blocks:    core.NewSignalFunc(cx, []Block{}, sliceEqual[Block]),
		Age:       core.NewSignal(cx, 0),
		Grid:      core.NewSignal(cx, false),
		GridRev:   core.NewSignal(cx, 0),
	}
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
	s.Grid.Set(false)
	s.Machines.Set(demoMachines)
	s.Terminals.Set(demoTerminals)
	s.startPolling("t1")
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
					touched := s.gridTouched
					s.mu.Unlock()
					if cc != nil {
						s.refreshLists(cc)
					}
					// A real core opens in the terminal: the grid is
					// what a terminal app is for. Toggling to the
					// transcript is the user's choice, remembered.
					if !touched {
						s.Grid.Set(true)
						if addr := s.Selected.Get(); addr != "" {
							s.stopAttach()
							s.cancelPolling()
							s.startAttach(addr)
						}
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

// Select opens an agent: its transcript loads and the poller follows it.
// Called from UI handlers, on the engine goroutine.
func (s *Store) Select(address string) {
	s.selectNow(address)
}

func (s *Store) selectNow(address string) {
	s.Selected.Set(address)
	s.Blocks.Set(nil)
	s.stopAttach()
	s.cancelPolling()
	if s.Grid.Get() {
		s.startAttach(address)
		return
	}
	s.startPolling(address)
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
