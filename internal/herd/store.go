package herd

// The app's state: machines, terminals and the open transcript, as NSGo
// signals the UI reads. The hc client's callbacks arrive on its reader
// goroutines and post onto the engine's.

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"sternelee/herdr-go/internal/hc"
	"sternelee/herdr-go/internal/panereaders"
	"sternelee/herdr-go/internal/relay"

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
	// GridDimsRev bumps when an attached terminal's grid size changes (the
	// core's size, which a phone follower's view follows).
	GridDimsRev *core.Signal[int]
	// GridTermRev bumps whenever an attach's terminal is created or dropped,
	// so a mounted view rebinds to the new terminal without rebuilding on
	// every paint.
	GridTermRev *core.Signal[int]
	// Layout is the tabs and split panes.
	Layout *Layout
	// Filter is the sidebar's agent search text.
	Filter *core.Signal[string]
	// Peek is the address shown in the peek overlay, "" when closed.
	Peek *core.Signal[string]
	// SeenRev bumps when the seen state of an agent changes.
	SeenRev *core.Signal[int]
	// Infos is what the pane readers say of each agent, by address.
	infos *core.Signal[map[string]PaneInfo]
	// Notice is the last user-visible error, such as a failed terminal.run
	// ("" when there is none).
	Notice *core.Signal[string]
	// ConnDetail narrates the connection: "Connecting…", "Connected",
	// "Connection lost — reconnecting…" ("" when there is nothing to say).
	ConnDetail *core.Signal[string]

	client *hc.Client
	// remoteLink is the phone link this app dials (a relay or LAN URL);
	// "" means a local herdr-core. remoteOpen is its opener, or nil.
	remoteLink string
	remoteOpen hc.Opener
	// remoteGen counts remote connection attempts, so a stale failure or
	// close never schedules a second reconnect.
	remoteGen int
	// remoteRetry is set while a reconnect is scheduled; remoteDelay is
	// the current backoff between attempts.
	remoteRetry bool
	remoteDelay time.Duration
	// atts are the live attaches by terminal address.
	atts map[string]*attachState
	// sizes remembers each pane's box in cols and rows.
	sizes map[string][2]int

	mu       sync.Mutex
	demo     bool
	lastRead string
	// screens is the last text read per address, the chat view's source.
	screens map[string]string
	// parsed is the parsed transcript per address, memoized on the screen
	// text: a poll that reads the same screen (or several views asking in
	// the same frame) parses it once, not once per view.
	parsed map[string]Transcript

	// seen remembers the status key of each agent the user has looked at.
	seen map[string]string
	// listsLoaded is set once the first terminal list arrived; prune waits
	// for it so the first snapshot never clears panes.
	listsLoaded bool
	// pendingPane is the pane that adopts the next new terminal.
	pendingPane   string
	pendingOpen   bool
	pendingExpiry int

	// prevWords remembers each agent's status word, for the notifications
	// on a change to blocked or done.
	prevWords map[string]string
	// notify, when set, replaces the scope's ShowNotification (tests).
	notify func(core.Notification)

	// Label ownership: addresses this app placed and the pane IDs its
	// launches used, so park/label updates only touch our terminals.
	owned      map[string]bool
	ownedPanes map[string]bool
	sentLabels map[string]string
	stopping   map[string]bool

	// The shared herdr-app layout document (see mirror.go).
	docLoaded  bool
	docBusy    bool
	docDirty   bool
	docReload  bool
	docForce   bool
	docVersion uint64
	docSpaces  []json.RawMessage
	docTabs    []docTabInfo
	docLastOur string

	// SavedTabs is a restored workspace waiting for the first terminal
	// list (see persist.go).
	SavedTabs   []*Tab
	SavedActive int

	pollMu  sync.Mutex
	polling string
	// pollWake is signalled by a core event about the polled terminal, to
	// cut the idle backoff short when there is output to read.
	pollWake chan struct{}
	cancel   chan struct{}

	readers *panereaders.Readers
	paneGen int
}

// NewStore builds the signals under cx.
func NewStore(cx *core.Scope) *Store {
	store := &Store{
		cx:          cx,
		Conn:        core.NewSignal(cx, ConnOff),
		Machines:    core.NewSignalFunc(cx, []Machine{}, sliceEqual[Machine]),
		Terminals:   core.NewSignalFunc(cx, []Terminal{}, sliceEqual[Terminal]),
		Selected:    core.NewSignal(cx, ""),
		Blocks:      core.NewSignalFunc(cx, []Block{}, sliceEqual[Block]),
		Age:         core.NewSignal(cx, 0),
		GridRev:     core.NewSignal(cx, 0),
		GridDimsRev: core.NewSignal(cx, 0),
		GridTermRev: core.NewSignal(cx, 0),
		Filter:      core.NewSignal(cx, ""),
		Peek:        core.NewSignal(cx, ""),
		SeenRev:     core.NewSignal(cx, 0),
		infos:       core.NewSignalFunc(cx, map[string]PaneInfo{}, infosEqual),
		Notice:      core.NewSignal(cx, ""),
		ConnDetail:  core.NewSignal(cx, ""),
		seen:        map[string]string{},
		owned:       map[string]bool{},
		ownedPanes:  map[string]bool{},
		sentLabels:  map[string]string{},
		stopping:    map[string]bool{},
		atts:        map[string]*attachState{},
		sizes:       map[string][2]int{},
	}
	store.Layout = NewLayout(cx)
	store.readers = store.paneReaders()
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

// Scope returns the store's root scope.
func (s *Store) Scope() *core.Scope { return s.cx }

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
	// Demo terminals are not the core's: the first real list prunes their
	// panes and adopts any saved workspace.
	s.listsLoaded = false
	s.Conn.Set(ConnDemo)
	if os.Getenv("HERDR_DEMO") == "1" {
		s.ConnDetail.Set("")
	} else {
		s.ConnDetail.Set("Demo — no desktop connected. Open Settings → Connect to a desktop.")
	}
	s.Machines.Set(demoMachines)
	s.Terminals.Set(demoTerminals)
	s.Layout.OpenAddress("t1")
	// The demo opens the agent's transcript, not the grid.
	if _, p := s.Layout.FocusedPane(); p != nil {
		p.Chat = true
	}
	s.syncPanes()
}

// ConnectVia makes the store reach a desktop through a phone link
// (wss://relay/c/<code>/nano or ws://lan:port/c/<code>/nano) instead of a
// local herdr-core, and connects. It returns an error for a link that is
// not a phone link.
func (s *Store) ConnectVia(link string) error {
	u, err := relay.PhoneLink(link)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.remoteLink = u
	s.remoteOpen = func() (hc.Link, error) { return relay.DialPhone(context.Background(), u) }
	s.remoteRetry = false
	s.mu.Unlock()
	s.Connect()
	return nil
}

// RemoteLink is the phone link the store dials, "" for a local core.
func (s *Store) RemoteLink() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remoteLink
}

// Disconnect drops the client and the attaches and forgets the phone
// link: the store is back to its local (or demo) state until the next
// Connect/ConnectVia.
func (s *Store) Disconnect() {
	s.mu.Lock()
	s.demo = false
	s.remoteLink = ""
	s.remoteOpen = nil
	s.remoteGen++
	s.remoteRetry = false
	c := s.client
	s.client = nil
	s.mu.Unlock()
	if c != nil {
		c.Stop()
	}
	for addr := range s.atts {
		s.detachNow(addr)
	}
	s.post(func() {
		s.Conn.Set(ConnOff)
		s.ConnDetail.Set("")
		s.Notice.Set("")
	})
}

// opener is the connection source for hc clients and attaches: the phone
// link when one is set, else the local core (nil without either).
func (s *Store) opener() hc.Opener {
	s.mu.Lock()
	remote := s.remoteOpen
	s.mu.Unlock()
	if remote != nil {
		return remote
	}
	return hc.LocalOpener(hc.SocketPath(), hc.FindHc())
}

// Connect dials herdr-core: the phone link when one is set, else the local
// socket, else `hc connect`; with none of them it stands in with the demo
// herd.
func (s *Store) Connect() {
	if os.Getenv("HERDR_DEMO") == "1" {
		s.showDemo()
		return
	}
	// Leaving the demo (a link was just configured): real attaches now.
	s.mu.Lock()
	s.demo = false
	remote := s.remoteOpen
	gen := s.remoteGen + 1
	s.remoteGen = gen
	s.remoteRetry = false
	s.mu.Unlock()
	if remote != nil {
		s.startClient(remote, true, gen)
		return
	}
	open := s.opener()
	if open == nil {
		s.showDemo()
		return
	}
	s.startClient(open, false, gen)
}

// startClient creates the hc client on open and starts it. remote selects
// the reconnect path on failure.
func (s *Store) startClient(open hc.Opener, remote bool, gen int) {
	s.post(func() {
		s.Conn.Set(ConnConnecting)
		if remote {
			s.ConnDetail.Set("Connecting to desktop…")
		} else {
			s.ConnDetail.Set("Connecting to herdr-core…")
		}
	})
	var c *hc.Client
	c = hc.NewClient(hc.Handler{
		Result: func(method string, result json.RawMessage, errText string) {
			s.handleResult(method, result, errText)
		},
		Event: func(params json.RawMessage) { s.onEvent(params) },
		StateChanged: func(state hc.State, why string) {
			s.post(func() {
				switch state {
				case hc.StateReady:
					s.Conn.Set(ConnReady)
					s.ConnDetail.Set("Connected")
					s.mu.Lock()
					if s.client == c {
						s.remoteRetry = false
						s.remoteDelay = 0
					}
					s.mu.Unlock()
					s.refreshLists(c)
					s.loadDoc()
				case hc.StateFailed:
					if remote {
						s.remoteLost(gen, "")
					} else {
						s.Conn.Set(ConnFailed)
						s.ConnDetail.Set("herdr-core is not reachable")
					}
				}
			})
		},
		Closed: func(why string) {
			s.post(func() {
				if remote {
					s.remoteLost(gen, "")
				} else {
					s.Conn.Set(ConnFailed)
					s.ConnDetail.Set("herdr-core went away")
				}
			})
		},
	})
	s.mu.Lock()
	if gen == s.remoteGen || !remote {
		s.client = c
	}
	s.mu.Unlock()
	if remote {
		// A phone link dials over the network: the two WebSocket dials
		// must not block the engine goroutine.
		go func() {
			if err := c.StartOpener(open); err != nil {
				s.post(func() { s.remoteLost(gen, err.Error()) })
			}
		}()
		return
	}
	if err := c.StartOpener(open); err != nil {
		s.post(func() {
			s.Conn.Set(ConnFailed)
			s.ConnDetail.Set("herdr-core is not listening")
		})
	}
}

// handleResult is the shared result handler for the hc client.
func (s *Store) handleResult(method string, result json.RawMessage, errText string) {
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
			s.post(func() { s.applyTerminals(reply.Terminals, reply.Machines) })
		}
	case "terminal.read":
		var reply struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(result, &reply) == nil {
			blocks := Parse(reply.Text)
			s.post(func() {
				// A read races a selection change; keep the agent the read
				// was for only.
				if s.lastRead != "" && s.Selected.Get() == s.lastRead {
					s.Blocks.Set(blocks)
					s.Age.Update(func(n int) int { return n + 1 })
				}
			})
		}
	}
}

// remoteLost handles a dropped or refused phone link: it drops the client
// and the attaches, says so, and retries in a moment while the link is
// still configured.
func (s *Store) remoteLost(gen int, why string) {
	s.mu.Lock()
	if gen != s.remoteGen || s.remoteOpen == nil || s.remoteRetry {
		s.mu.Unlock()
		return
	}
	s.remoteRetry = true
	// Back off between attempts: 1.5 s, 3 s, 6 s, then 10 s.
	delay := s.remoteDelay
	if delay == 0 {
		delay = 1500 * time.Millisecond
	}
	next := delay * 2
	if next > 10*time.Second {
		next = 10 * time.Second
	}
	s.remoteDelay = next
	c := s.client
	s.mu.Unlock()
	if c != nil {
		c.Stop()
	}
	for addr := range s.atts {
		s.detachNow(addr)
	}
	s.Conn.Set(ConnFailed)
	detail := "Connection lost — reconnecting…"
	if why != "" && why != "herdr-core is not reachable" {
		detail = strings.ToUpper(why[:1]) + why[1:] + " — reconnecting…"
	}
	s.ConnDetail.Set(detail)
	s.cx.AfterFunc(delay, func() {
		s.post(func() {
			if s.cx.Disposed() {
				return
			}
			s.mu.Lock()
			if gen != s.remoteGen || s.remoteOpen == nil {
				s.mu.Unlock()
				return
			}
			open := s.remoteOpen
			s.remoteGen++
			next := s.remoteGen
			s.remoteRetry = false
			old := s.client
			s.client = nil
			s.mu.Unlock()
			if old != nil {
				old.Stop()
			}
			s.startClient(open, true, next)
		})
	})
}

func (s *Store) refreshLists(c *hc.Client) {
	c.Call("terminal.list", map[string]any{"all": true})
	c.Call("machine.list", map[string]any{})
}

// onEvent refreshes what an event touches.
func (s *Store) onEvent(params json.RawMessage) {
	var ev struct {
		Type    string          `json:"type"`
		Address string          `json:"terminal"`
		Data    json.RawMessage `json:"data"`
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
		// Wake the open agent's poller: an event about it usually comes
		// with new output, and the idle backoff should not delay it.
		s.pollMu.Lock()
		wake, polling := s.pollWake, s.polling
		s.pollMu.Unlock()
		if wake != nil && ev.Address == polling {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	case "doc":
		s.post(func() { s.loadDoc() })
	case "size":
		// The core's terminal changed size (a viewer resized it): remember
		// it and, when this is a follower (a phone), resize the emulator
		// and the view to match instead of resizing the core back.
		var d struct {
			Cols int `json:"cols"`
			Rows int `json:"rows"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.Cols > 0 && d.Rows > 0 && ev.Address != "" {
			s.post(func() { s.applyCoreSize(ev.Address, d.Cols, d.Rows) })
		}
		return
	}
	// An event about the open agent reads its screen at once. The event's
	// data is a partial patch for some types, so only refresh with it when
	// it is a complete terminal record; otherwise the terminal.list above
	// brings the full one.
	s.pollMu.Lock()
	open := s.polling
	s.pollMu.Unlock()
	if ev.Address == "" || ev.Address != open || len(ev.Data) == 0 {
		return
	}
	var t Terminal
	if json.Unmarshal(ev.Data, &t) == nil && t.Address == ev.Address && t.State != "" {
		s.post(func() { s.refreshOne(t) })
	}
}

// Select opens an agent in the focused pane of the active tab.
// Called from UI handlers, on the engine goroutine.
func (s *Store) Select(address string) {
	s.markShownOwned()
	// A tab already showing this terminal is the one to focus. Stamping
	// the address into the focused pane instead shows one terminal in two
	// tabs, and the shared document then holds it twice.
	if i, p := s.Layout.FindAddress(address); i >= 0 {
		s.Layout.Active = i
		if tab := s.Layout.ActiveTab(); tab != nil {
			tab.Focus = p.ID
			if tab.Zoom != "" && tab.Zoom != p.ID {
				tab.Zoom = ""
			}
		}
		s.Layout.bump()
		s.syncPanes()
		s.layoutChanged(nil)
		return
	}
	s.Layout.OpenAddress(address)
	s.syncPanes()
	s.layoutChanged(nil)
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
	s.layoutChanged(nil)
}

// FocusPane gives a pane the focus and re-syncs attaches and the chat
// poller. Engine goroutine.
func (s *Store) FocusPane(paneID string) {
	s.Layout.FocusPane(paneID)
	s.syncPanes()
}

// OpenPaneAddress shows address in a specific pane.
func (s *Store) OpenPaneAddress(paneID, address string) {
	s.markShownOwned()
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
	s.layoutChanged(nil)
}

// SplitFocused splits the focused pane; vertical stacks (split down). The
// new pane takes the next free terminal, or is left empty.
func (s *Store) SplitFocused(vertical bool) {
	s.splitPane("", vertical)
}

// OpenInSplit splits the focused pane and shows address in the new pane.
func (s *Store) OpenInSplit(address string, vertical bool) {
	if address == "" {
		return
	}
	// If the address is already open in the active tab, focus it instead.
	if tab := s.Layout.ActiveTab(); tab != nil {
		if p := PaneByAddress(tab, address); p != nil {
			s.Layout.FocusPane(p.ID)
			s.syncPanes()
			return
		}
	}
	s.Layout.Split("", vertical, address)
	s.syncPanes()
	s.layoutChanged(nil)
}

// SplitPane splits a specific pane.
func (s *Store) SplitPane(paneID string, vertical bool) {
	s.splitPane(paneID, vertical)
}

// splitPane splits paneID (the focused pane when empty). The new pane takes
// the next terminal no pane shows, else a new shell starts in it, in the
// folder the split pane ran in.
func (s *Store) splitPane(paneID string, vertical bool) {
	tab := s.Layout.ActiveTab()
	if tab == nil {
		return
	}
	// Read the folder and the source pane's size before the split moves the
	// focus to the new, empty pane: after it there is nothing to inherit
	// either from.
	folder := s.folderFor()
	srcPane := paneID
	if srcPane == "" {
		srcPane = tab.Focus
	}
	cols, rows, sized := s.paneSize(srcPane)
	if !sized {
		cols, rows, sized = s.workspaceSize()
	}
	free := s.freeAddress(tab)
	child := s.Layout.Split(paneID, vertical, free)
	s.syncPanes()
	s.layoutChanged(nil)
	if child == nil || free != "" {
		return
	}
	s.spawnShellAtSize(child.ID, folder, cols, rows, sized)
}

// freeAddress picks the first live terminal no pane in any tab shows, so a
// split never pulls a terminal out from under another tab.
func (s *Store) freeAddress(t *Tab) string {
	shown := s.shownAddresses()
	for _, term := range s.Terminals.Get() {
		// A finished terminal is not a free terminal: handing one to a
		// new pane leaves it on "Attaching…" for good.
		if term.Live() && term.Address != "" && !shown[term.Address] {
			return term.Address
		}
	}
	return ""
}

// bindLaunch places a fresh terminal in the pane its herdr.launch label
// names, when that pane is still empty. Binding by label rather than by
// order of arrival means two splits started one after the other each land
// in their own pane.
func (s *Store) bindLaunch(addr string) bool {
	term, ok := s.findTerminal(addr)
	if !ok {
		return false
	}
	launch := labelValue(term.Labels, labelHerdrLaunch)
	if launch == "" {
		return false
	}
	for _, t := range s.Layout.Tabs {
		if _, p := FindPane(t, launch); p != nil {
			if p.Address != "" {
				return false
			}
			p.Address = addr
			p.Chat = false
			if t == s.Layout.ActiveTab() {
				t.Focus = p.ID
			}
			if s.pendingPane == launch {
				s.pendingPane = ""
			}
			s.Layout.Version.Update(func(n int) int { return n + 1 })
			return true
		}
	}
	return false
}

// shownAddresses is every terminal address any tab's panes display.
func (s *Store) shownAddresses() map[string]bool {
	shown := map[string]bool{}
	for _, t := range s.Layout.Tabs {
		for _, p := range AllPanes(t) {
			if p.Address != "" {
				shown[p.Address] = true
			}
		}
	}
	return shown
}

// shownPanes maps each displayed address to whether every pane showing it
// is a chat pane.
func (s *Store) shownPanes() map[string]bool {
	shown := map[string]bool{}
	for _, t := range s.Layout.Tabs {
		for _, p := range AllPanes(t) {
			if p.Address == "" {
				continue
			}
			if allChat, ok := shown[p.Address]; ok {
				shown[p.Address] = allChat && p.Chat
			} else {
				shown[p.Address] = p.Chat
			}
		}
	}
	return shown
}

// closeExited closes the panes whose terminal exited on its own and drops
// a tab left with no pane, as herdr-app does when a shell ends. A pane
// that is only a chat view of the terminal is left alone so its transcript
// stays readable. It returns the addresses whose panes it closed.
func (s *Store) closeExited(gone map[string]bool) map[string]bool {
	if len(gone) == 0 {
		return nil
	}
	closed := map[string]bool{}
	var kept []*Tab
	changed := false
	for _, t := range s.Layout.Tabs {
		if !tabShowsGone(t, gone) {
			kept = append(kept, t)
			continue
		}
		changed = true
		for _, p := range AllPanes(t) {
			if p.Address != "" && gone[p.Address] {
				closed[p.Address] = true
			}
		}
		root := dropGonePanes(t.Root, gone)
		if root == nil {
			continue // the tab's last pane went: the tab closes with it
		}
		t.Root = root
		if _, p := FindPane(t, t.Focus); p == nil {
			if rest := AllPanes(t); len(rest) > 0 {
				t.Focus = rest[0].ID
			}
		}
		if t.Zoom != "" {
			if _, p := FindPane(t, t.Zoom); p == nil {
				t.Zoom = ""
			}
		}
		kept = append(kept, t)
	}
	if !changed {
		return nil
	}
	s.Layout.Tabs = kept
	if s.Layout.Active >= len(s.Layout.Tabs) {
		s.Layout.Active = len(s.Layout.Tabs) - 1
	}
	if s.Layout.Active < 0 {
		s.Layout.Active = 0
	}
	s.Layout.bump()
	return closed
}

// exitedOnItsOwn reports whether a terminal's program ended by itself:
// the core reports reason "exited" with its exit code.
func exitedOnItsOwn(t Terminal) bool {
	return t.State == "finished" && (t.Reason == "exited" || t.ExitCode != nil)
}

// tabShowsGone reports whether the tab has a pane showing a gone terminal.
func tabShowsGone(t *Tab, gone map[string]bool) bool {
	for _, p := range AllPanes(t) {
		if p.Address != "" && gone[p.Address] && !p.Chat {
			return true
		}
	}
	return false
}

// dropGonePanes removes the leaves showing gone terminals from a pane
// tree, folding splits closed; nil when nothing is left.
func dropGonePanes(n *Node, gone map[string]bool) *Node {
	if n == nil {
		return nil
	}
	if n.Pane != nil {
		if n.Pane.Address != "" && gone[n.Pane.Address] && !n.Pane.Chat {
			return nil
		}
		return n
	}
	n.A = dropGonePanes(n.A, gone)
	n.B = dropGonePanes(n.B, gone)
	switch {
	case n.A == nil:
		return n.B
	case n.B == nil:
		return n.A
	}
	return n
}

// stopUnshown ends the terminals that were shown before a close and no tab
// or pane shows any more (herdr-app's close_terminals): a live terminal
// is killed and removed (Stop), a finished one is only removed, and a
// terminal closed only as a chat pane is left running.
func (s *Store) stopUnshown(before map[string]bool) map[string]bool {
	after := s.shownAddresses()
	stopped := map[string]bool{}
	for addr, allChat := range before {
		if after[addr] {
			continue
		}
		if t, ok := s.findTerminal(addr); ok && t.State == "finished" {
			s.removeTerminal(addr)
			stopped[addr] = true
			continue
		}
		if allChat {
			continue
		}
		s.Stop(addr)
		stopped[addr] = true
	}
	return stopped
}

// layoutChanged pushes label ownership and the shared layout document
// after a layout mutation.
func (s *Store) layoutChanged(exclude map[string]bool) {
	s.syncOwnership(exclude)
	s.requestDocSync()
}

// findTerminal returns the store's record for address.
func (s *Store) findTerminal(address string) (Terminal, bool) {
	for _, t := range s.Terminals.Get() {
		if t.Address == address {
			return t, true
		}
	}
	return Terminal{}, false
}

// ClosePane closes a pane, folds its split and re-syncs.
func (s *Store) ClosePane(paneID string) {
	s.markShownOwned()
	before := s.shownPanes()
	s.Layout.ClosePane(paneID)
	s.syncPanes()
	stopped := s.stopUnshown(before)
	s.layoutChanged(stopped)
}

// CloseTab closes tab i, then re-syncs.
func (s *Store) CloseTab(i int) {
	s.markShownOwned()
	before := s.shownPanes()
	s.Layout.CloseTab(i)
	s.syncPanes()
	stopped := s.stopUnshown(before)
	s.layoutChanged(stopped)
}

// NewTab opens a new tab. With a real core it starts a shell in the
// focused terminal's folder and shows it when it appears (herdr-app's
// behaviour); the demo picks the next free fake terminal instead.
func (s *Store) NewTab() {
	// Read the folder and space before the new tab's empty pane takes the
	// focus: after it, there is no terminal left to inherit them from.
	spaceID := ""
	if active := s.Layout.ActiveTab(); active != nil {
		spaceID = active.SpaceID
	}
	folder := s.folderFor()
	cols, rows, sized := s.workspaceSize()
	t := s.Layout.NewTab()
	if t == nil {
		return
	}
	t.SpaceID = spaceID
	panes := AllPanes(t)
	if len(panes) == 0 {
		return
	}
	s.mu.Lock()
	demo := s.demo
	s.mu.Unlock()
	if demo {
		if addr := s.freeAddress(t); addr != "" {
			panes[0].Address = addr
		}
		s.syncPanes()
		s.layoutChanged(nil)
		return
	}
	s.syncPanes()
	s.layoutChanged(nil)
	s.spawnShellAtSize(panes[0].ID, folder, cols, rows, sized)
}

// ApplyLayoutPreset rebuilds the active tab with a built-in layout
// ("single", "columns" or "grid"), filling it with the focused terminal
// first, then the other live ones.
func (s *Store) ApplyLayoutPreset(preset string) {
	s.markShownOwned()
	focus := ""
	if tab := s.Layout.ActiveTab(); tab != nil {
		if _, p := FindPane(tab, tab.Focus); p != nil {
			focus = p.Address
		}
	}
	var addrs []string
	if focus != "" {
		addrs = append(addrs, focus)
	}
	for _, t := range s.Terminals.Get() {
		if t.Address != focus {
			addrs = append(addrs, t.Address)
		}
	}
	s.Layout.ApplyPreset(preset, addrs)
	s.syncPanes()
	s.layoutChanged(nil)
}

// SetActiveTab switches tabs and re-syncs.
func (s *Store) SetActiveTab(i int) {
	// Tabs report their index when the tree was built; switching after a
	// close or move must clamp to the tab that exists now, and a repeat
	// switch to the same tab still re-syncs attaches.
	s.Layout.SetActive(i)
	if len(s.Layout.Tabs) > 0 {
		if i < 0 || i >= len(s.Layout.Tabs) {
			return
		}
	}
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
	s.layoutChanged(nil)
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
	s.pollWake = make(chan struct{}, 1)
	wake := s.pollWake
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
		s.setScreen(address, demoScreen(address))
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
			first := !s.ScreenLoaded(address)
			if text != last || first {
				// The first read counts even when it is empty: the chat
				// view waits for it before showing its empty state.
				last = text
				still = 0
				delay = 200 * time.Millisecond
				// The chat parses lazily through TranscriptOf, memoized on
				// the text; the poller only publishes the new screen and a
				// revision. Parsing here as well doubled the work on every
				// screen change.
				s.setScreen(address, text)
				s.post(func() {
					s.Age.Update(func(n int) int { return n + 1 })
				})
			} else {
				still++
				// Back off while the screen is still: an idle agent needs
				// no screen reads, but a slow one must not look stalled,
				// so the wait tops out rather than growing forever.
				delay = min(delay*2, 5*time.Second)
			}
			select {
			case <-stop:
				return
			case <-wake:
				// The core said something about this terminal (a status or
				// title change, often with output): read at once rather
				// than after the idle backoff.
				delay = 200 * time.Millisecond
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
	c.CallFunc("terminal.read", map[string]any{"terminal": address},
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

// applyCoreSize follows a size change the core reported for a terminal.
// The terminal record keeps the new size (a later attach uses it), and a
// follower's emulator (the phone's) is resized to it. Runs on the engine
// goroutine.
func (s *Store) applyCoreSize(address string, cols, rows int) {
	// Update the record.
	terms := s.Terminals.Get()
	changed := false
	for i := range terms {
		if terms[i].Address == address && (terms[i].Cols != cols || terms[i].Rows != rows) {
			terms[i].Cols = cols
			terms[i].Rows = rows
			changed = true
		}
	}
	if changed {
		s.Terminals.Set(terms)
	}
	if att := s.atts[address]; att != nil {
		if att.conn != nil {
			att.conn.expectCoreSize(cols, rows)
		}
		if att.term != nil {
			if c, r := att.term.Size(); c != cols || r != rows {
				att.term.Resize(cols, rows)
			}
		}
		s.GridDimsRev.Update(func(n int) int { return n + 1 })
		s.bumpGrid(att)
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

// AddMachine adds an SSH machine to the core (hc machine add).
func (s *Store) AddMachine(name, target string) {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil || target == "" {
		return
	}
	params := map[string]any{"target": target}
	if name != "" {
		params["name"] = name
	}
	c.CallFunc("machine.add", params, func(result json.RawMessage, errText string) {
		s.Refresh()
	})
}

// RemoveMachine forgets a machine.
func (s *Store) RemoveMachine(name string) {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil || name == "" {
		return
	}
	c.CallFunc("machine.rm", map[string]any{"machine": name}, func(_ json.RawMessage, _ string) {
		s.Refresh()
	})
}

// RenameMachine renames a machine.
func (s *Store) RenameMachine(from, to string) {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil || from == "" || to == "" {
		return
	}
	c.CallFunc("machine.rename", map[string]any{"machine": from, "new_name": to}, func(_ json.RawMessage, _ string) {
		s.Refresh()
	})
}

// PeekOpen shows an agent in the peek overlay (herdr-app: a worker without
// a pane opens in peek over the tab).
func (s *Store) PeekOpen(address string) {
	if address == "" {
		return
	}
	s.Peek.Set(address)
	s.MarkSeen(address)
	s.syncPanes()
}

// PeekClose hides the peek overlay.
func (s *Store) PeekClose() {
	s.Peek.Set("")
	s.syncPanes()
}

// PeekKeep turns the peeked agent into a tab of its own.
func (s *Store) PeekKeep() {
	addr := s.Peek.Get()
	if addr == "" {
		return
	}
	s.Peek.Set("")
	t := s.Layout.NewTab()
	if t != nil {
		if ps := AllPanes(t); len(ps) > 0 {
			ps[0].Address = addr
		}
	}
	s.syncPanes()
	s.layoutChanged(nil)
}

// seenKey identifies an agent's status moment, so "done" stays unseen
// until the user looks at it.
func seenKey(t Terminal) string {
	return t.Word() + "|" + itoa(int(t.StatusMs)) + "|" + itoa(int(t.Turn))
}

// MarkSeen notes that the user looked at an agent.
func (s *Store) MarkSeen(address string) {
	if address == "" {
		return
	}
	for _, t := range s.Terminals.Get() {
		if t.Address != address {
			continue
		}
		key := seenKey(t)
		if s.seen[address] != key {
			s.seen[address] = key
			s.SeenRev.Update(func(n int) int { return n + 1 })
		}
		return
	}
}

// UnseenDone reports whether an agent finished while the user was looking
// elsewhere (herdr-app's "Done": finished and not seen yet).
func (s *Store) UnseenDone(address string) bool {
	for _, t := range s.Terminals.Get() {
		if t.Address == address {
			return t.Word() == "done" && s.seen[address] != seenKey(t)
		}
	}
	return false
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
		address := s.Selected.Get()
		s.setScreen(address, s.ScreenOf(address)+"\n\n❯ "+text)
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
	if cwd == "" {
		cwd = s.folderFor()
	}
	cols, rows, sized := s.workspaceSize()
	// Where the new terminal shows up once the core reports it: the
	// focused pane when it is empty, else the focused pane takes it.
	if tab := s.Layout.ActiveTab(); tab != nil {
		if _, p := FindPane(tab, tab.Focus); p != nil {
			if p.Address == "" {
				s.pendingPane = p.ID
				s.pendingOpen = false
			} else {
				s.pendingPane = ""
				s.pendingOpen = true
			}
			s.armPendingExpiry()
		}
	}
	tabID, paneID := s.launchTarget("")
	if s.ownedPanes == nil {
		s.ownedPanes = map[string]bool{}
	}
	if paneID != "" {
		s.ownedPanes[paneID] = true
	}
	params := map[string]any{"labels": s.launchLabels(tabID, paneID)}
	if cwd != "" {
		params["cwd"] = cwd
	}
	addLaunchSize(params, cols, rows, sized)
	c.CallFuncKind("terminal.run", params, func(result json.RawMessage, errText, kind string) {
		if errText != "" || kind != "" {
			s.launchFailed(errText, kind)
			return
		}
		s.post(func() {
			if s.Notice.Get() != "" {
				s.Notice.Set("")
			}
		})
		// The new terminal's address comes with the list refresh.
		s.Refresh()
	})
}

// launchFailed clears the pending adoption and shows why terminal.run
// failed (the core's kind, such as name_taken, included).
func (s *Store) launchFailed(errText, kind string) {
	msg := strings.TrimSpace(errText)
	if kind != "" && !strings.Contains(msg, kind) {
		if msg == "" {
			msg = kind
		} else {
			msg += " (" + kind + ")"
		}
	}
	if msg == "" {
		msg = "terminal.run failed"
	}
	if !strings.HasPrefix(msg, "Could not start terminal:") {
		msg = "Could not start terminal: " + msg
	}
	s.post(func() {
		s.mu.Lock()
		s.pendingPane, s.pendingOpen = "", false
		s.mu.Unlock()
		s.Notice.Set(msg)
	})
}

// spawnShell starts a shell for a fresh tab pane in the focused folder.
func (s *Store) spawnShell(paneID string) {
	cols, rows, sized := s.workspaceSize()
	s.spawnShellAtSize(paneID, s.folderFor(), cols, rows, sized)
}

func (s *Store) spawnShellAt(paneID, cwd string) {
	cols, rows, sized := s.workspaceSize()
	s.spawnShellAtSize(paneID, cwd, cols, rows, sized)
}

func (s *Store) spawnShellAtSize(paneID, cwd string, cols, rows int, sized bool) {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c == nil {
		return
	}
	s.pendingPane = paneID
	s.pendingOpen = false
	s.armPendingExpiry()
	tabID, target := s.launchTarget(paneID)
	if s.ownedPanes == nil {
		s.ownedPanes = map[string]bool{}
	}
	if target != "" {
		s.ownedPanes[target] = true
	}
	params := map[string]any{"labels": s.launchLabels(tabID, target)}
	if cwd != "" {
		params["cwd"] = cwd
	}
	addLaunchSize(params, cols, rows, sized)
	c.CallFuncKind("terminal.run", params, func(result json.RawMessage, errText, kind string) {
		if errText != "" || kind != "" {
			s.launchFailed(errText, kind)
			return
		}
		s.post(func() {
			if s.Notice.Get() != "" {
				s.Notice.Set("")
			}
		})
		s.Refresh()
	})
}

// paneSize is the last cell box a pane was measured at, keyed through its
// terminal's address. False when no layout has measured it yet.
func (s *Store) paneSize(paneID string) (cols, rows int, ok bool) {
	tab := s.Layout.ActiveTab()
	if tab == nil {
		return 0, 0, false
	}
	if paneID == "" {
		paneID = tab.Focus
	}
	_, p := FindPane(tab, paneID)
	if p == nil || p.Address == "" {
		return 0, 0, false
	}
	sz, known := s.sizes[p.Address]
	if !known || sz[0] <= 0 || sz[1] <= 0 {
		return 0, 0, false
	}
	return sz[0], sz[1], true
}

// workspaceSize is the focused pane's measured box, else another pane's in
// the active tab. False when nothing in the tab has been measured yet.
func (s *Store) workspaceSize() (cols, rows int, ok bool) {
	tab := s.Layout.ActiveTab()
	if tab == nil {
		return 0, 0, false
	}
	if c, r, known := s.paneSize(tab.Focus); known {
		return c, r, true
	}
	for _, p := range AllPanes(tab) {
		if p.Address == "" {
			continue
		}
		sz, known := s.sizes[p.Address]
		if known && sz[0] > 0 && sz[1] > 0 {
			return sz[0], sz[1], true
		}
	}
	return 0, 0, false
}

// addLaunchSize puts the pane's real cell box on a terminal.run request so
// the program starts at the size it will be shown at, rather than the core's
// headless 200x120 default.
func addLaunchSize(params map[string]any, cols, rows int, ok bool) {
	if !ok {
		return
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if cols > 0xFFFF {
		cols = 0xFFFF
	}
	if rows > 0xFFFF {
		rows = 0xFFFF
	}
	params["size"] = map[string]any{"cols": uint16(cols), "rows": uint16(rows)}
}

// inheritCwd is the focused terminal's folder, which new terminals start
// in (herdr-app: "New tabs start in the focused terminal's folder").
func (s *Store) inheritCwd() string {
	addr := s.Selected.Get()
	if tab := s.Layout.ActiveTab(); tab != nil {
		if _, p := FindPane(tab, tab.Focus); p != nil && p.Address != "" {
			addr = p.Address
		}
	}
	// The live terminal's OSC 7 directory is fresher than the list's.
	if d := s.GridDir(addr); d != "" {
		return d
	}
	for _, t := range s.Terminals.Get() {
		if t.Address != addr {
			continue
		}
		if t.Cwd != "" {
			return t.Cwd
		}
		if t.Foreground != nil && t.Foreground.Cwd != "" {
			return t.Foreground.Cwd
		}
		if t.ForegroundCwd != "" {
			return t.ForegroundCwd
		}
	}
	return ""
}

// folderFor is the folder a new terminal starts in (herdr-app's
// prepare_tab chain): the active tab's focused pane's folder (OSC 7, then
// the terminal's cwd), else the current space's folder in the shared
// document, else home. It is never empty, so terminal.run never leaves the
// core to start the shell in its own working directory, "/".
func (s *Store) folderFor() string {
	if d := s.focusedPaneCwd(); d != "" {
		return d
	}
	if d := s.spaceDocFolder(s.activeSpaceID()); d != "" {
		return d
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	return "/"
}

// focusedPaneCwd is the active tab's focused pane's folder, "" when the
// pane is empty or its terminal has no folder yet.
func (s *Store) focusedPaneCwd() string {
	tab := s.Layout.ActiveTab()
	if tab == nil {
		return ""
	}
	_, p := FindPane(tab, tab.Focus)
	if p == nil || p.Address == "" {
		return ""
	}
	if d := s.GridDir(p.Address); d != "" {
		return d
	}
	if t, ok := s.findTerminal(p.Address); ok {
		return terminalCwd(t)
	}
	return ""
}

// activeSpaceID is the doc space of the active tab, "" for our own space.
func (s *Store) activeSpaceID() string {
	if tab := s.Layout.ActiveTab(); tab != nil {
		return tab.SpaceID
	}
	return ""
}

// spaceDocFolder is the folder of spaceID (or our own space when empty) in
// the shared document.
func (s *Store) spaceDocFolder(spaceID string) string {
	target := spaceID
	if s.isOwnSpaceID(target) {
		target = s.ownSpaceID()
	}
	for _, raw := range s.docSpaces {
		var sp docSpace
		if json.Unmarshal(raw, &sp) != nil {
			continue
		}
		if sp.ID == target && sp.Folder != "" {
			return sp.Folder
		}
	}
	return ""
}

// armPendingExpiry drops a pending adoption after a few seconds so a
// failed start never surprises later.
func (s *Store) armPendingExpiry() {
	s.pendingExpiry++
	token := s.pendingExpiry
	s.cx.AfterFunc(6*time.Second, func() {
		s.post(func() {
			if s.pendingExpiry == token {
				s.pendingPane, s.pendingOpen = "", false
			}
		})
	})
}

// applyTerminals stores a fresh snapshot, prunes panes whose terminals
// are gone, adopts a just-started terminal and re-syncs attaches.
func (s *Store) applyTerminals(terms []Terminal, machines []Machine) {
	s.markShownOwned()
	verBefore := 0
	if s.Layout != nil && s.Layout.Version != nil {
		verBefore = s.Layout.Version.Get()
	}
	prev := s.Terminals.Get()
	prevSet := map[string]bool{}
	prevWords := map[string]string{}
	for _, t := range prev {
		prevSet[t.Address] = true
		prevWords[t.Address] = t.Word()
	}
	if s.prevWords == nil {
		s.prevWords = map[string]string{}
	}
	// Keep the full snapshot: a terminal that just became finished still
	// reports the done status the user should hear about, and its pane
	// keeps its last screen instead of going blank.
	s.Terminals.Set(terms)
	if machines != nil {
		// An explicit empty list clears the demo machines; a reply that
		// omits the field leaves what is known.
		s.Machines.Set(machines)
	}
	known := map[string]bool{}
	live := map[string]bool{}
	var fresh []string
	for _, t := range terms {
		known[t.Address] = true
		if t.Live() {
			live[t.Address] = true
		}
		if s.listsLoaded && !prevSet[t.Address] {
			fresh = append(fresh, t.Address)
		}
	}
	// gone are the terminals that were live and ended on their own (the
	// user typed exit, or an agent quit): their panes close and a tab
	// left with no pane closes with them. A terminal that finished some
	// other way keeps its pane showing the last screen.
	gone := map[string]bool{}
	if s.listsLoaded {
		now := map[string]Terminal{}
		for _, t := range terms {
			now[t.Address] = t
		}
		for _, t := range prev {
			if !t.Live() || t.Address == "" || live[t.Address] {
				continue
			}
			if n, ok := now[t.Address]; !ok || exitedOnItsOwn(n) {
				gone[t.Address] = true
			}
		}
	}
	// First list after a restart (or after leaving the demo): bring the
	// saved workspace back and drop panes whose terminals are unknown.
	if !s.listsLoaded {
		if len(s.SavedTabs) > 0 {
			tabs := s.SavedTabs
			s.Layout.Restore(tabs, s.SavedActive)
			s.SavedTabs = nil
		}
		s.Layout.PruneAddress(known)
	}
	// Now that the live terminals are known, drop dead document tabs
	// adopted before the first list arrived (before pruning hides the
	// dead addresses as empty panes).
	if !s.listsLoaded {
		s.pruneDeadDocTabs(live)
	}
	if s.listsLoaded {
		// Close exited/vanished terminals before pruning clears their pane
		// addresses, so a tab left with no pane closes with it.
		if closed := s.closeExited(gone); len(closed) > 0 {
			for addr := range closed {
				s.removeTerminal(addr)
			}
			s.syncPanes()
		}
		s.Layout.PruneAddress(known)
		var rest []string
		for _, addr := range fresh {
			if !s.bindLaunch(addr) {
				rest = append(rest, addr)
			}
		}
		if len(rest) > 0 {
			addr := rest[0]
			switch {
			case s.pendingPane != "":
				pane := s.pendingPane
				s.pendingPane = ""
				s.OpenPaneAddress(pane, addr)
			case s.pendingOpen:
				s.pendingOpen = false
				s.Select(addr)
			}
		}
	}
	s.listsLoaded = true
	if s.adoptLabeled(terms) {
		s.syncPanes()
	}
	s.notifyTransitions(terms, prevWords)
	s.syncPanes()
	s.observePanes()
	s.syncOwnership(nil)
	if s.Layout.Version != nil && s.Layout.Version.Get() != verBefore {
		s.requestDocSync()
	} else if !s.docLoaded {
		s.requestDocSync()
	}
}

// notifyTransitions posts a system notification when an agent the user
// is not looking at becomes blocked or done (herdr-app notifies for work
// that needs you while you look elsewhere).
func (s *Store) notifyTransitions(terms []Terminal, prevWords map[string]string) {
	if os.Getenv("HERDR_NOTIFY") == "off" {
		return
	}
	peek := s.Peek.Get()
	focus := ""
	if tab := s.Layout.ActiveTab(); tab != nil {
		if _, p := FindPane(tab, tab.Focus); p != nil {
			focus = p.Address
		}
	}
	for _, t := range terms {
		word := t.Word()
		old := s.prevWords[t.Address]
		s.prevWords[t.Address] = word
		if old == "" || old == word || (word != "blocked" && word != "done") {
			continue
		}
		if t.Address == focus || t.Address == peek {
			continue
		}
		title := t.DisplayName()
		if title == "" {
			title = t.Address
		}
		body := word
		if p := s.PaneInfo(t.Address).Permission; word == "blocked" && p != nil && p.Question != "" {
			body = p.Question
		} else if t.Status != nil {
			if t.Status.Msg != "" {
				body = t.Status.Msg
			} else if t.Status.Title != "" {
				body = t.Status.Title
			}
		}
		body += " · " + t.Workspace()
		n := core.Notification{
			ID:    "herdrgo:" + t.Address + ":" + seenKey(t),
			Title: title,
			Body:  body,
		}
		if s.notify != nil {
			s.notify(n)
		} else {
			_ = s.cx.ShowNotification(n, nil)
		}
	}
}

// Stop ends an agent and removes its pane once it is gone (herdr-app's
// stop: kill, then rm retried for a few seconds while the program exits).
func (s *Store) Stop(address string) {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil || address == "" {
		return
	}
	if s.stopping == nil {
		s.stopping = map[string]bool{}
	}
	s.stopping[address] = true
	c.CallFunc("terminal.kill", map[string]any{"terminal": address}, func(_ json.RawMessage, _ string) {
		s.rmRetry(c, address, 0)
	})
}

// removeTerminal removes a finished terminal from the core without killing
// it.
func (s *Store) removeTerminal(address string) {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil || address == "" {
		return
	}
	if s.stopping == nil {
		s.stopping = map[string]bool{}
	}
	s.stopping[address] = true
	s.rmAttempt(c, address, 0)
}

// rmAttempt calls terminal.rm once, retrying on failure.
func (s *Store) rmAttempt(c *hc.Client, address string, attempt int) {
	c.CallFunc("terminal.rm", map[string]any{"terminal": address}, func(_ json.RawMessage, errText string) {
		if errText == "" {
			s.Refresh()
			return
		}
		s.rmRetry(c, address, attempt+1)
	})
}

// rmRetry tries terminal.rm until the core accepts it (the program has
// exited) or ~6 s pass.
func (s *Store) rmRetry(c *hc.Client, address string, attempt int) {
	if attempt >= 14 {
		s.Refresh()
		return
	}
	// (Called from the reader goroutine: switch to the engine before
	// arming a timer on the root scope.)
	s.post(func() {
		s.cx.AfterFunc(420*time.Millisecond, func() {
			s.rmAttempt(c, address, attempt)
		})
	})
}

// setScreen remembers the last text read for address.
func (s *Store) setScreen(address, text string) {
	s.mu.Lock()
	if s.screens == nil {
		s.screens = map[string]string{}
	}
	s.screens[address] = text
	s.mu.Unlock()
}

// ScreenOf is the last text read from address's terminal, "" when none.
func (s *Store) ScreenOf(address string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.screens[address]
}

// ScreenLoaded reports whether address's screen has been read yet, so the
// chat view can wait for it instead of flashing its empty state.
func (s *Store) ScreenLoaded(address string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.screens[address]
	return ok
}

// TranscriptOf parses address's screen into turns, cached on the screen
// text: a poll reads it once, and the chat's views and composer share the
// parse instead of each re-parsing the same text (a few thousand lines
// took tens of milliseconds per parse).
func (s *Store) TranscriptOf(address string) Transcript {
	s.mu.Lock()
	text := s.screens[address]
	prev, ok := s.parsed[address]
	s.mu.Unlock()
	if ok && prev.Source == text {
		return prev
	}
	// A screen that only grew at its end keeps the turns already parsed:
	// the incremental parse re-reads from the last turn's prompt.
	tr := ParseTranscriptIncremental(prev, text)
	tr.Source = text
	s.mu.Lock()
	if s.parsed == nil {
		s.parsed = map[string]Transcript{}
	}
	s.parsed[address] = tr
	s.mu.Unlock()
	return tr
}

// Terminal is address's terminal, zero when the core has not listed it.
func (s *Store) Terminal(address string) Terminal {
	for _, t := range s.Terminals.Get() {
		if t.Address == address {
			return t
		}
	}
	return Terminal{}
}

// SendTo types text into address's terminal as a line, as Send does for
// the selected one.
func (s *Store) SendTo(address, text string) {
	if text == "" || address == "" {
		return
	}
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil {
		s.setScreen(address, s.ScreenOf(address)+"\n\n❯ "+text)
		blocks := append(append([]Block{}, s.Blocks.Get()...), Block{Kind: User, Text: text})
		s.Blocks.Set(blocks)
		s.Age.Update(func(n int) int { return n + 1 })
		return
	}
	c.Call("terminal.send", map[string]any{"terminal": address, "text": text + "\n"})
}

// Interrupt sends the agent at address an Escape, which ends its current
// turn without ending the agent as Stop does.
func (s *Store) Interrupt(address string) {
	s.GridInput(address, "escape")
}

// ShowTerminal turns a pane showing address back to its terminal from the
// chat transcript.
func (s *Store) ShowTerminal(address string) {
	if i, p := s.Layout.FindAddress(address); i >= 0 && p != nil && p.Chat {
		s.TogglePaneChat(p.ID)
	}
}

// PopPaneToNewTab moves a pane out of a split into a tab of its own,
// without stopping its terminal: the pane leaves the split (which folds
// around it), and a new tab shows the same address. A tab with a single
// pane has nothing to pop.
func (s *Store) PopPaneToNewTab(paneID string) {
	s.markShownOwned()
	tab := s.Layout.ActiveTab()
	if tab == nil || len(AllPanes(tab)) < 2 {
		return
	}
	_, p := FindPane(tab, paneID)
	if p == nil || p.Address == "" {
		return
	}
	address, chat := p.Address, p.Chat
	removeLeaf(tab, paneID)
	if _, fp := FindPane(tab, tab.Focus); fp == nil {
		if rest := AllPanes(tab); len(rest) > 0 {
			tab.Focus = rest[0].ID
		}
	}
	if tab.Zoom == paneID {
		tab.Zoom = ""
	}
	nt := s.Layout.NewTab()
	panes := AllPanes(nt)
	if len(panes) == 0 {
		return
	}
	panes[0].Address = address
	panes[0].Chat = chat
	s.syncPanes()
	s.layoutChanged(nil)
}
