package herd

// Attaching terminals' live screens: each grid pane has a framed
// connection whose channel data feeds an NSGo terminal emulator. Attaches
// are keyed by terminal address so split panes each live independently.

import (
	"sync"
	"time"

	"sternelee/herdr-go/internal/hc"

	"github.com/nsgo-dev/nsgo/base/terminal"
)

// attachState is one live attach: the framed connection, its channel and
// the terminal emulator its bytes feed. The terminal's own API is safe from
// any goroutine; the engine goroutine updates activity, throttling and the
// grid revision.
type attachState struct {
	address string

	mu      sync.Mutex
	stream  *hc.Stream
	channel uint32
	closed  bool

	term *terminal.Terminal
	conn *attachConn
	// demo marks a demo screen: no core answers, so it reads as attached.
	demo bool
	// attachCols/Rows is the size the terminal.attach request carried
	// (from OnFramed): the channel opens at that size, and the terminal's
	// own later resize sends a Resize frame for the new size.
	attachCols, attachRows int
	// viewSized is set once the mounted terminal view has reported its own
	// grid size (GridResized); from then on GridSize must not override it.
	viewSized bool

	// Throttle: repaints go out at most every gridFrame.
	lastBump   time.Time
	timerArmed bool

	// Activity: printing while output arrives within the last printingFor.
	lastData      time.Time
	printing      bool
	activityArmed bool
}

// printingFor is how long after its last output a program still counts as
// printing (gorex's activeFor).
const printingFor = 1500 * time.Millisecond

const gridFrame = 16 * time.Millisecond

// syncPanes reconciles the attaches and the transcript poller with the
// active tab's panes. Runs on the engine goroutine.
func (s *Store) syncPanes() {
	if s.Layout == nil {
		return
	}
	tab := s.Layout.ActiveTab()
	want := map[string]bool{}
	focusedAddr := ""
	chatAddr := ""
	if tab != nil {
		if _, p := FindPane(tab, tab.Focus); p != nil {
			focusedAddr = p.Address
			if p.Chat {
				chatAddr = p.Address
			}
		}
		for _, p := range AllPanes(tab) {
			if p.Address != "" && !p.Chat {
				want[p.Address] = true
			}
		}
		// A pane in chat mode keeps its agent attached too, so a dialog
		// the agent puts up (/model, a permission prompt) can be answered
		// from the transcript with keys. It has no box of its own, so its
		// attach follows the core's size like a phone's does and never
		// resizes the program; when a terminal pane shows the same agent
		// they share that attach.
		for _, p := range AllPanes(tab) {
			if p.Address != "" && p.Chat && !want[p.Address] {
				want[p.Address] = true
				if s.atts[p.Address] == nil {
					// No box of its own yet: startAttach reads the empty
					// size as the core's current one.
					s.sizes[p.Address] = [2]int{}
				}
			}
		}
	}

	s.Selected.Set(focusedAddr)
	if focusedAddr != "" {
		s.MarkSeen(focusedAddr)
	}
	// The peek overlay attaches its own agent too.
	if peek := s.Peek.Get(); peek != "" {
		want[peek] = true
		s.MarkSeen(peek)
	}

	// Drop attaches no grid pane wants any more.
	for addr := range s.atts {
		if !want[addr] {
			s.detachNow(addr)
		}
	}
	// Start attaches for grid panes that have none.
	for addr := range want {
		if s.atts[addr] == nil {
			s.startAttach(addr)
		}
	}
	// The transcript follows the focused pane when it is in chat mode.
	if chatAddr != "" {
		s.selectChat(chatAddr)
	} else {
		s.cancelPolling()
	}
}

// selectChat (re)starts the poller for an address's transcript.
func (s *Store) selectChat(address string) {
	s.pollMu.Lock()
	same := s.polling == address && s.cancel != nil
	s.pollMu.Unlock()
	if same {
		return
	}
	s.Selected.Set(address)
	if address == "" {
		s.cancelPolling()
		return
	}
	s.Blocks.Set(nil)
	s.startPolling(address)
}

// Attach starts an attach for address if there is none. Engine goroutine.
func (s *Store) Attach(address string) {
	if address == "" || s.atts[address] != nil {
		return
	}
	s.startAttach(address)
}

// Detach closes an address's attach.
func (s *Store) Detach(address string) { s.detachNow(address) }

// GridTerminal returns an attached terminal's emulator, or nil.
func (s *Store) GridTerminal(address string) *terminal.Terminal {
	att := s.atts[address]
	if att == nil {
		return nil
	}
	return att.term
}

// GridStatus names an attach: "attached", "attaching" or "reconnecting".
func (s *Store) GridStatus(address string) string {
	if address == "" {
		return "" // a pane with no terminal is empty, not attaching
	}
	att := s.atts[address]
	if att == nil {
		return "attaching"
	}
	att.mu.Lock()
	defer att.mu.Unlock()
	switch {
	case att.demo:
		return "attached"
	case att.channel != 0 && !att.closed:
		return "attached"
	case att.closed:
		return "reconnecting"
	}
	return "attaching"
}

// GridTitle is the terminal's own title (OSC 0/2), when it set one.
func (s *Store) GridTitle(address string) string {
	if t := s.GridTerminal(address); t != nil {
		return t.Title()
	}
	return ""
}

// GridDir is the working directory the shell reported (OSC 7).
func (s *Store) GridDir(address string) string {
	if t := s.GridTerminal(address); t != nil {
		return t.Dir()
	}
	return ""
}

// GridModes is a snapshot of the terminal's active protocol and screen modes.
func (s *Store) GridModes(address string) terminal.Modes {
	if t := s.GridTerminal(address); t != nil {
		return t.Modes()
	}
	return terminal.Modes{}
}

// GridSize tells an attach the box it is drawn in, in points and the
// cell metrics to divide it by; it turns that into cols and rows for the
// core. Called from a view's OnLayout on the engine goroutine.
func (s *Store) GridSize(address string, width, height, cellW, cellH float32) {
	if s.RemoteLink() != "" {
		// A phone is a follower: its terminal keeps the desktop's grid size
		// whatever the phone's box is (the sidebar opening or closing must
		// not resize the program on the desktop).
		return
	}
	if width <= 0 || height <= 0 || cellW <= 0 || cellH <= 0 {
		return
	}
	cols := int(width / cellW)
	rows := int(height / cellH)
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if s.sizes == nil {
		s.sizes = map[string][2]int{}
	}
	att := s.atts[address]
	if att == nil {
		// The pane measured its box: attach at that size from the start.
		s.sizes[address] = [2]int{cols, rows}
		s.startAttach(address)
		return
	}
	att.mu.Lock()
	viewSized := att.viewSized
	att.mu.Unlock()
	if viewSized {
		// The mounted view owns the size and has reported it; a stale
		// layout box must not resize the screen back.
		return
	}
	if s.sizes[address] == [2]int{cols, rows} {
		return
	}
	s.sizes[address] = [2]int{cols, rows}
	if att.term == nil {
		return
	}
	if c, r := att.term.Size(); c == cols && r == rows {
		return
	}
	att.term.Resize(cols, rows)
	s.bumpGrid(att)
}

// GridResized records the grid size the mounted terminal view reported.
// The view has already resized the emulator and told the core, so this
// only keeps the store's remembered box current.
func (s *Store) GridResized(address string, cols, rows int) {
	if s.RemoteLink() != "" {
		return
	}
	if cols <= 0 || rows <= 0 {
		return
	}
	if s.sizes == nil {
		s.sizes = map[string][2]int{}
	}
	s.sizes[address] = [2]int{cols, rows}
	if att := s.atts[address]; att != nil {
		att.mu.Lock()
		att.viewSized = true
		att.mu.Unlock()
	}
}

// GridClaim forces the attached core to receive the current size again,
// e.g. when the view regains focus or mounts anew. Runs the claim on the
// engine goroutine; an address with no attach is ignored.
func (s *Store) GridClaim(address string) {
	s.post(func() {
		att := s.atts[address]
		if att == nil || att.conn == nil {
			return
		}
		att.conn.Claim()
	})
}

// GridInput sends a key to an attached program, named the way NSGo names
// keys ("ctrl+l", "left", "a"…). Keys herdr has names for go over
// terminal.keys so the core encodes them for the program's current modes;
// the rest go as xterm bytes on the attach channel.
func (s *Store) GridInput(address, key string) {
	att := s.atts[address]
	if att == nil {
		return
	}
	att.mu.Lock()
	ch, stream := att.channel, att.stream
	att.mu.Unlock()
	if ch == 0 || stream == nil {
		return
	}
	send := mapKeyName(key)
	if len(send.keys) > 0 {
		stream.Keys(address, send.keys)
	}
	if len(send.bytes) > 0 {
		stream.Write(ch, send.bytes)
	}
}

// GridTextInput sends typed text to an attached program as the UTF-8
// bytes a terminal writes (works for any keyboard layout and IME output).
func (s *Store) GridTextInput(address, text string) {
	if text == "" {
		return
	}
	att := s.atts[address]
	if att == nil || att.term == nil {
		return
	}
	att.term.Send([]byte(text))
}

// GridWrite sends raw bytes to an attached program: mouse and focus
// reports, or anything a terminal answers with.
func (s *Store) GridWrite(address string, data []byte) {
	att := s.atts[address]
	if att == nil || len(data) == 0 {
		return
	}
	att.mu.Lock()
	ch, stream := att.channel, att.stream
	att.mu.Unlock()
	if ch != 0 && stream != nil {
		stream.Write(ch, data)
	}
}

// GridPaste sends text to an attached program, bracketed when it asked.
func (s *Store) GridPaste(address, text string) {
	if text == "" {
		return
	}
	att := s.atts[address]
	if att == nil || att.term == nil {
		return
	}
	att.term.Paste(text)
}

// GridText is an attached terminal's screen and scrollback as plain text,
// with soft-wrapped lines joined.
func (s *Store) GridText(address string) string {
	if t := s.GridTerminal(address); t != nil {
		return t.Text()
	}
	return ""
}

func (s *Store) bumpGrid(att *attachState) {
	now := time.Now()
	att.mu.Lock()
	if now.Sub(att.lastBump) < gridFrame {
		arm := !att.timerArmed
		att.timerArmed = true
		att.mu.Unlock()
		if arm {
			s.cx.AfterFunc(gridFrame, func() {
				s.post(func() {
					att.mu.Lock()
					att.timerArmed = false
					att.mu.Unlock()
					if s.atts[att.address] != att {
						return
					}
					s.paint(att)
				})
			})
		}
		return
	}
	att.timerArmed = false
	att.lastBump = now
	att.mu.Unlock()
	s.paint(att)
}

func (s *Store) paint(att *attachState) {
	att.mu.Lock()
	att.lastBump = time.Now()
	att.mu.Unlock()
	s.GridRev.Update(func(n int) int { return n + 1 })
}

func (s *Store) cancelPolling() {
	s.pollMu.Lock()
	if s.cancel != nil {
		close(s.cancel)
		s.cancel = nil
	}
	s.polling = ""
	s.pollMu.Unlock()
}

func (s *Store) detachNow(address string) {
	att := s.atts[address]
	if att == nil {
		return
	}
	delete(s.atts, address)
	delete(s.sizes, address)
	att.mu.Lock()
	att.closed = true
	stream := att.stream
	att.mu.Unlock()
	if att.conn != nil {
		att.conn.clearChannel()
	}
	if stream != nil {
		stream.Close()
	}
	if att.term != nil {
		_ = att.term.Close()
	}
	s.GridTermRev.Update(func(n int) int { return n + 1 })
}

// startAttach dials a framed connection and attaches the terminal. Runs
// on the engine goroutine. Until the pane's first OnLayout measured its
// box, no attach is made: attaching at a guessed size makes a full-screen
// program paint at that size and repaint on the resize, leaving rows the
// redraw did not touch behind.
func (s *Store) startAttach(address string) {
	if s.atts == nil {
		s.atts = map[string]*attachState{}
	}
	follower := s.RemoteLink() != ""
	var cols, rows int
	if follower {
		// The phone attaches at the core's current size, so attaching
		// itself does not resize the program; it follows every size change
		// the desktop's viewer makes from then on.
		cols, rows = s.terminalColsRows(address)
		if cols <= 0 || rows <= 0 {
			cols, rows = 100, 30
		}
	} else {
		sz, known := s.sizes[address]
		if !known {
			// No box yet: GridSize will start the attach once it has one.
			return
		}
		if sz == [2]int{} {
			// A chat pane's attach: no box, so the core's current size,
			// as a follower's; it never asks the program to resize.
			cols, rows = s.terminalColsRows(address)
			if cols <= 0 || rows <= 0 {
				cols, rows = 100, 30
			}
			follower = true
		} else {
			cols, rows = sz[0], sz[1]
		}
	}
	att := &attachState{address: address, conn: newAttachConn()}
	att.conn.follower = follower
	opts := terminal.Options{
		Conn: att.conn,
		OnOutput: func([]byte) {
			s.post(func() {
				if s.atts[address] != att {
					return
				}
				s.noteActivity(att)
				s.bumpGrid(att)
			})
		},
	}
	if follower {
		// The screen keeps the core's size: a box change (the phone
		// rotating, the keyboard opening) must not resize it.
		opts.ResizeByConn = true
	}
	term, err := terminal.New(opts)
	if err != nil {
		return
	}
	att.term = term
	s.atts[address] = att
	s.GridTermRev.Update(func(n int) int { return n + 1 })
	s.bumpGrid(att)
	term.Resize(cols, rows)

	s.mu.Lock()
	demo := s.demo
	s.mu.Unlock()
	if demo {
		att.demo = true
		att.conn.push(demoOutput(address))
		s.paint(att)
		return
	}
	// The local core, or the phone link the store dials.
	open := s.opener()
	if open == nil {
		att.demo = true
		att.conn.push(demoOutput(""))
		s.paint(att)
		return
	}
	var stream *hc.Stream
	h := hc.StreamHandler{
		ManualCredit: true,
		OnFramed: func() {
			c, r := s.attachedSize(att)
			att.mu.Lock()
			att.attachCols, att.attachRows = c, r
			st := att.stream
			att.mu.Unlock()
			if st != nil {
				st.Attach(2, address, c, r)
			}
		},
		OnChannel: func(channel uint32, t hc.Terminal) {
			// Answers and credits need the channel before the engine runs this
			// closure; the attach reports "attached" once the engine applies
			// focus, resize and the grid bump together.
			att.conn.setChannel(channel)
			s.post(func() {
				if s.atts[address] != att {
					return
				}
				att.mu.Lock()
				if att.closed {
					att.mu.Unlock()
					return
				}
				att.channel = channel
				att.closed = false
				stream := att.stream
				att.mu.Unlock()
				if stream == nil {
					return
				}
				stream.Focus(channel, true)
				c, r := att.attachCols, att.attachRows
				if c <= 0 || r <= 0 {
					c, r = s.attachedSize(att)
				}
				// The channel opened at the size terminal.attach carried;
				// Open sends a different wanted size at once (a follower
				// only records it).
				att.conn.Open(c, r)
				// Adopt the core's size only when it differs from what
				// the emulator already holds; with the initial run carrying
				// the pane's size they match and nothing is sent.
				if t.Cols > 0 && t.Rows > 0 && att.term != nil {
					if c, r := att.term.Size(); c != t.Cols || r != t.Rows {
						att.term.Resize(t.Cols, t.Rows)
					}
					s.GridDimsRev.Update(func(n int) int { return n + 1 })
				}
				s.bumpGrid(att)
			})
		},
		OnData: func(_ uint32, data []byte) {
			// The payload aliases the stream's read buffer; push copies it.
			att.conn.push(data)
		},
		OnSize: func(cols, rows uint16, _ bool) {
			if cols == 0 || rows == 0 {
				return
			}
			s.post(func() {
				if s.atts[address] != att {
					return
				}
				if att.conn != nil {
					att.conn.expectCoreSize(int(cols), int(rows))
				}
				if att.term != nil {
					att.term.Resize(int(cols), int(rows))
				}
				s.GridDimsRev.Update(func(n int) int { return n + 1 })
				// Follow the size the core holds without echoing a Resize
				// back, whether the core says this viewer leads or another
				// does: the echo would feed back into size control.
				s.bumpGrid(att)
			})
		},
		OnClose: func(why string) {
			s.post(func() { s.attachLost(att) })
		},
	}
	if s.RemoteLink() != "" {
		// A phone link dials over the network: never block the engine
		// goroutine on it.
		go func() {
			st, derr := hc.DialStreamOpener(open, h)
			if derr != nil {
				s.post(func() { s.attachLost(att) })
				return
			}
			att.mu.Lock()
			att.stream = st
			att.mu.Unlock()
			att.conn.setStream(st)
			st.Hello()
		}()
		return
	}
	stream, err = hc.DialStreamOpener(open, h)
	if err != nil {
		att.conn.push(demoOutput(""))
		s.paint(att)
		return
	}
	att.mu.Lock()
	att.stream = stream
	att.mu.Unlock()
	att.conn.setStream(stream)
	stream.Hello()
}

// TerminalDims is the size the core reports for a terminal in its list
// (0, 0 when unknown): a phone's follower view uses it before its first
// attach reply arrives.
func (s *Store) TerminalDims(address string) (int, int) { return s.terminalColsRows(address) }

// terminalColsRows is the current size the core reports for a terminal.
func (s *Store) terminalColsRows(address string) (int, int) {
	for _, t := range s.Terminals.Get() {
		if t.Address == address {
			return t.Cols, t.Rows
		}
	}
	return 0, 0
}

// GridDims is an attached terminal's grid size (cols, rows): the core's
// size, which a phone follows. (0, 0) when nothing is attached.
func (s *Store) GridDims(address string) (int, int) {
	att := s.atts[address]
	if att == nil || att.term == nil {
		return 0, 0
	}
	return att.term.Size()
}

// attachedSize is the terminal's size at attach time.
// attachedSize is the terminal's size at attach time.
func (s *Store) attachedSize(att *attachState) (int, int) {
	if att != nil && att.term != nil {
		if c, r := att.term.Size(); c > 0 && r > 0 {
			return c, r
		}
	}
	return 100, 30
}

// attachLost handles a dropped stream: the grid keeps its last screen and
// re-attaches after a pause while the address is still shown as a grid in
// the active tab.
func (s *Store) attachLost(att *attachState) {
	if s.atts[att.address] != att {
		return
	}
	att.mu.Lock()
	att.closed = true
	att.channel = 0
	att.mu.Unlock()
	if att.conn != nil {
		att.conn.clearChannel()
	}
	s.GridRev.Update(func(n int) int { return n + 1 })
	address := att.address
	s.cx.AfterFunc(800*time.Millisecond, func() {
		s.post(func() {
			if s.atts[address] != att || s.cx.Disposed() {
				return
			}
			// Still wanted by a grid pane of the active tab?
			wanted := false
			if tab := s.Layout.ActiveTab(); tab != nil {
				for _, p := range AllPanes(tab) {
					if p.Address == address && !p.Chat {
						wanted = true
					}
				}
			}
			if !wanted {
				return
			}
			// The reconnect starts at the size the dead attach was showing,
			// since the pane's OnLayout need not run again.
			sz, ok := s.sizes[address]
			if !ok && att.term != nil {
				c, r := att.term.Size()
				if c > 0 && r > 0 {
					sz, ok = [2]int{c, r}, true
				}
			}
			s.detachNow(address)
			if ok {
				s.sizes[address] = sz
			}
			s.startAttach(address)
		})
	})
}

// noteActivity marks a program printing and schedules the moment it goes
// quiet. Engine goroutine.
func (s *Store) noteActivity(att *attachState) {
	att.mu.Lock()
	att.lastData = time.Now()
	started := !att.printing
	att.printing = true
	arm := !att.activityArmed
	if arm {
		att.activityArmed = true
	}
	att.mu.Unlock()
	if started {
		// The rows are about to repaint anyway; bump for the activity dot.
	}
	if arm {
		s.cx.AfterFunc(printingFor+50*time.Millisecond, func() {
			s.post(func() {
				att.mu.Lock()
				quiet := time.Since(att.lastData) >= printingFor
				if quiet {
					att.printing = false
					att.activityArmed = false
				}
				att.mu.Unlock()
				if quiet {
					s.GridRev.Update(func(n int) int { return n + 1 })
				} else {
					// More output came meanwhile: one more wait.
					s.noteActivityRearm(att)
				}
			})
		})
	}
}

// noteActivityRearm waits one more window before declaring quiet.
func (s *Store) noteActivityRearm(att *attachState) {
	s.cx.AfterFunc(printingFor+50*time.Millisecond, func() {
		s.post(func() {
			att.mu.Lock()
			quiet := time.Since(att.lastData) >= printingFor
			if quiet {
				att.printing = false
				att.activityArmed = false
			}
			att.mu.Unlock()
			if quiet {
				s.GridRev.Update(func(n int) int { return n + 1 })
			} else {
				s.noteActivityRearm(att)
			}
		})
	})
}

// Printing reports whether an attached program is still writing output.
func (s *Store) Printing(address string) bool {
	att := s.atts[address]
	if att == nil {
		return false
	}
	att.mu.Lock()
	defer att.mu.Unlock()
	return att.printing
}

// demoOutput is a plausible shell for a demo terminal, fed through the
// same Terminal and Conn path as the core's bytes.
func demoOutput(address string) []byte {
	title := "herdr — demo"
	if address != "" {
		title = "herdr — " + address
	}
	return []byte("\x1b]0;" + title + "\x07" +
		"\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ ls\r\n" +
		"README.md   app.go   dist   go.mod   internal   nsgo.yaml\r\n" +
		"\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ \x1b[7m \x1b[0m")
}
