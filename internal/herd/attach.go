package herd

// Attaching terminals' live screens: each grid pane has a framed
// connection whose channel data feeds a terminal emulator in
// internal/term. Attaches are keyed by terminal address so split panes
// each live independently.

import (
	"strings"
	"sync"
	"time"

	"sternelee/herdr-go/internal/hc"
	"sternelee/herdr-go/internal/term"
)

// attachState is one live attach: the framed connection, its channel and
// the screen the bytes paint into. The screen and parser are only touched
// on the engine goroutine; the reader goroutine hands bytes over.
type attachState struct {
	address string

	mu        sync.Mutex
	stream    *hc.Stream
	channel   uint32
	buf       []byte
	scheduled bool
	closed    bool

	screen *term.Screen
	parser *term.Parser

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

// GridScreen returns an attached terminal's screen, or nil.
func (s *Store) GridScreen(address string) *term.Screen {
	att := s.atts[address]
	if att == nil {
		return nil
	}
	return att.screen
}

// GridStatus names an attach: "attached", "attaching" or "reconnecting".
func (s *Store) GridStatus(address string) string {
	att := s.atts[address]
	if att == nil {
		return "attaching"
	}
	att.mu.Lock()
	defer att.mu.Unlock()
	switch {
	case att.channel != 0 && !att.closed:
		return "attached"
	case att.closed:
		return "reconnecting"
	}
	return "attaching"
}

// GridTitle is the terminal's own title (OSC 0/2), when it set one.
func (s *Store) GridTitle(address string) string {
	att := s.atts[address]
	if att == nil || att.screen == nil {
		return ""
	}
	return att.screen.Title
}

// GridSize tells an attach the box it is drawn in, in points and the
// cell metrics to divide it by; it turns that into cols and rows for the
// core. Called from a view's OnLayout on the engine goroutine.
func (s *Store) GridSize(address string, width, height, cellW, cellH float32) {
	if width <= 0 || height <= 0 || cellW <= 0 || cellH <= 0 {
		return
	}
	cols := int(width / cellW)
	rows := int(height / cellH)
	if cols < 20 {
		cols = 20
	}
	if rows < 5 {
		rows = 5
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
	if s.sizes[address] == [2]int{cols, rows} {
		return
	}
	s.sizes[address] = [2]int{cols, rows}
	if att.screen.Cols == cols && att.screen.Rows == rows {
		return
	}
	att.screen.Resize(cols, rows)
	att.mu.Lock()
	stream, ch := att.stream, att.channel
	att.mu.Unlock()
	if ch != 0 && stream != nil {
		stream.Resize(ch, uint16(cols), uint16(rows))
	}
	s.bumpGrid(att)
}

// GridInput sends a key to an attached program, as the bytes a terminal
// sends.
func (s *Store) GridInput(address, key string, mods term.Mods) {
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
	app := att.screen != nil && att.screen.AppCursor
	if b := term.KeyBytes(key, mods, app); len(b) > 0 {
		stream.Write(ch, b)
	}
}

// GridTextInput sends typed text to an attached program as the UTF-8
// bytes a terminal writes (works for any keyboard layout and IME output).
func (s *Store) GridTextInput(address, text string) {
	if text == "" {
		return
	}
	s.GridWrite(address, []byte(text))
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
	att := s.atts[address]
	if att == nil || text == "" {
		return
	}
	att.mu.Lock()
	ch, stream := att.channel, att.stream
	att.mu.Unlock()
	if ch == 0 || stream == nil {
		return
	}
	data := []byte(text)
	if att.screen != nil && att.screen.BracketedPaste {
		data = append([]byte("\x1b[200~"), data...)
		data = append(data, []byte("\x1b[201~")...)
	}
	stream.Write(ch, data)
}

// GridText is an attached terminal's visible screen as plain text.
func (s *Store) GridText(address string) string {
	att := s.atts[address]
	if att == nil || att.screen == nil {
		return ""
	}
	screen := att.screen
	var b strings.Builder
	for y := 0; y < screen.Rows; y++ {
		row := screen.Row(y)
		for _, c := range row {
			if c.Width == 0 {
				continue
			}
			b.WriteString(c.Text())
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), " \n") + "\n"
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
	if stream != nil {
		stream.Close()
	}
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
	sz, known := s.sizes[address]
	cols, rows := sz[0], sz[1]
	if !known {
		// No box yet: GridSize will start the attach once it has one.
		return
	}
	screen := term.NewScreen(cols, rows)
	att := &attachState{
		address: address,
		screen:  screen,
		parser:  term.NewParser(screen),
	}
	s.atts[address] = att
	s.bumpGrid(att)

	s.mu.Lock()
	demo := s.demo
	s.mu.Unlock()
	if demo {
		demoScreenFor(screen, address)
		s.paint(att)
		return
	}
	sock, exe := hc.SocketPath(), hc.FindHc()
	if sock == "" && exe == "" {
		demoScreen(screen)
		s.paint(att)
		return
	}
	var stream *hc.Stream
	var err error
	stream, err = hc.DialStream(sock, exe, hc.StreamHandler{
		OnFramed: func() {
			c, r := s.attachedSize(att)
			stream.Attach(2, address, c, r)
		},
		OnChannel: func(channel uint32, t hc.Terminal) {
			s.post(func() {
				if s.atts[address] != att {
					return
				}
				att.mu.Lock()
				att.channel = channel
				att.closed = false
				att.mu.Unlock()
				stream.Focus(channel, true)
				c, r := s.attachedSize(att)
				stream.Resize(channel, uint16(c), uint16(r))
				// Adopt the core's size as the pane's until layout says
				// otherwise.
				if t.Cols > 0 && t.Rows > 0 {
					att.screen.Resize(t.Cols, t.Rows)
				}
				s.bumpGrid(att)
			})
		},
		OnData: func(_ uint32, data []byte) {
			att.mu.Lock()
			if att.closed {
				att.mu.Unlock()
				return
			}
			att.buf = append(att.buf, data...)
			schedule := !att.scheduled
			att.scheduled = true
			att.mu.Unlock()
			if schedule {
				s.post(func() { s.drainAttach(att) })
			}
		},
		OnSize: func(cols, rows uint16, leads bool) {
			if cols == 0 || rows == 0 {
				return
			}
			s.post(func() {
				if s.atts[address] != att {
					return
				}
				att.screen.Resize(int(cols), int(rows))
				if leads && att.stream != nil && att.channel != 0 {
					att.stream.Resize(att.channel, cols, rows)
				}
				s.bumpGrid(att)
			})
		},
		OnClose: func(why string) {
			s.post(func() { s.attachLost(att) })
		},
	})
	if err != nil {
		demoScreen(screen)
		s.paint(att)
		return
	}
	att.mu.Lock()
	att.stream = stream
	att.mu.Unlock()
	stream.Hello()
}

// attachedSize is the screen's size at attach time.
func (s *Store) attachedSize(att *attachState) (int, int) {
	if att != nil && att.screen != nil {
		return att.screen.Cols, att.screen.Rows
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
			s.detachNow(address)
			s.startAttach(address)
		})
	})
}

// drainAttach feeds buffered bytes into the screen on the engine goroutine
// and posts any replies the program is owed.
func (s *Store) drainAttach(att *attachState) {
	att.mu.Lock()
	att.scheduled = false
	buf := att.buf
	att.buf = nil
	stream, ch := att.stream, att.channel
	closed := att.closed
	att.mu.Unlock()
	if closed || len(buf) == 0 {
		return
	}
	att.parser.Feed(buf)
	if reply := att.screen.TakeReplies(); len(reply) > 0 && stream != nil && ch != 0 {
		stream.Write(ch, reply)
	}
	s.noteActivity(att)
	s.bumpGrid(att)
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

// demoScreenFor paints a plausible shell onto a demo terminal, one per
// address so split panes differ.
func demoScreenFor(screen *term.Screen, address string) {
	p := term.NewParser(screen)
	title := "herdr — demo"
	if address != "" {
		title = "herdr — " + address
	}
	p.Feed([]byte("\x1b]0;" + title + "\x07"))
	p.Feed([]byte("\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ ls\r\n"))
	p.Feed([]byte("README.md   app.go   dist   go.mod   internal   nsgo.yaml\r\n"))
	p.Feed([]byte("\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ \x1b[7m \x1b[0m"))
}

// demoScreen paints a plausible shell onto a demo terminal.
func demoScreen(screen *term.Screen) {
	p := term.NewParser(screen)
	p.Feed([]byte("\x1b]0;herdr — demo\x07"))
	p.Feed([]byte("\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ ls\r\n"))
	p.Feed([]byte("README.md   app.go   dist   go.mod   internal   nsgo.yaml\r\n"))
	p.Feed([]byte("\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ \x1b[7m \x1b[0m"))
}
