package herd

// Attaching the open agent's live screen: a framed connection whose
// channel data feeds the terminal emulator in internal/term.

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
	gen     int

	mu        sync.Mutex
	stream    *hc.Stream
	channel   uint32
	buf       []byte
	scheduled bool
	closed    bool

	screen *term.Screen
	parser *term.Parser

	// Throttle: bumps go out at most every gridFrame.
	lastBump   time.Time
	timerArmed bool
}

const gridFrame = 16 * time.Millisecond

// ToggleGrid flips the open agent between transcript and terminal grid.
func (s *Store) ToggleGrid() {
	s.setGrid(!s.Grid.Get())
}

// SetGrid chooses the grid or the transcript.
func (s *Store) SetGrid(on bool) { s.setGrid(on) }

func (s *Store) setGrid(on bool) {
	s.mu.Lock()
	s.gridTouched = true
	s.mu.Unlock()
	s.Grid.Set(on)
	addr := s.Selected.Get()
	if addr == "" {
		return
	}
	s.stopAttach()
	s.cancelPolling()
	if on {
		s.startAttach(addr)
	} else {
		s.startPolling(addr)
	}
}

// GridScreen returns the attached terminal's screen, or nil.
func (s *Store) GridScreen() *term.Screen {
	if s.att == nil {
		return nil
	}
	return s.att.screen
}

// GridStatus names the attach: "attached", "attaching" or "reconnecting".
func (s *Store) GridStatus() string {
	att := s.att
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
func (s *Store) GridTitle() string {
	if s.att == nil || s.att.screen == nil {
		return ""
	}
	return s.att.screen.Title
}

// GridSize tells the attach the box it is drawn in, in points; it turns
// that into cols and rows for the core. Called from the view's OnLayout
// on the engine goroutine.
func (s *Store) GridSize(width, height float32) {
	if width <= 0 || height <= 0 {
		return
	}
	cols := int(width / 7.8)
	rows := int(height / 17.0)
	if cols < 20 {
		cols = 20
	}
	if rows < 5 {
		rows = 5
	}
	if cols == s.gridCols && rows == s.gridRows {
		return
	}
	s.gridCols, s.gridRows = cols, rows
	if s.att == nil {
		return
	}
	att := s.att
	att.screen.Resize(cols, rows)
	att.mu.Lock()
	stream, ch := att.stream, att.channel
	att.mu.Unlock()
	if ch != 0 && stream != nil {
		stream.Resize(ch, uint16(cols), uint16(rows))
	}
	s.bumpGrid(att)
}

// GridInput sends a key to the attached program, as the bytes a terminal
// sends.
func (s *Store) GridInput(key string, mods term.Mods) {
	att := s.att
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

// GridPaste sends text to the attached program, bracketed when it asked.
func (s *Store) GridPaste(text string) {
	att := s.att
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

// GridText is the visible screen as plain text, for copying.
func (s *Store) GridText() string {
	if s.att == nil || s.att.screen == nil {
		return ""
	}
	screen := s.att.screen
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
	// At most one repaint per gridFrame; a trailing one if output keeps
	// coming.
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
					if s.att != att {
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

func (s *Store) stopAttach() {
	if s.att == nil {
		return
	}
	att := s.att
	s.att = nil
	att.mu.Lock()
	att.closed = true
	stream := att.stream
	att.mu.Unlock()
	if stream != nil {
		stream.Close()
	}
}

// startAttach dials a framed connection and attaches the terminal. It
// runs on the engine goroutine.
func (s *Store) startAttach(address string) {
	s.mu.Lock()
	demo := s.demo
	s.mu.Unlock()
	cols, rows := s.gridCols, s.gridRows
	if cols == 0 || rows == 0 {
		cols, rows = 100, 30
	}
	screen := term.NewScreen(cols, rows)
	att := &attachState{
		address: address,
		screen:  screen,
		parser:  term.NewParser(screen),
	}
	s.att = att
	s.bumpGrid(att)
	if demo {
		demoScreen(screen)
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
				if s.att != att {
					return
				}
				att.mu.Lock()
				att.channel = channel
				att.closed = false
				att.mu.Unlock()
				stream.Focus(channel, true)
				c, r := s.gridSize()
				stream.Resize(channel, uint16(c), uint16(r))
				s.bumpGrid(att)
			})
		},
		OnData: func(_ uint32, data []byte) {
			// Buffer on the reader goroutine; one post drains the burst.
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
				if s.att != att {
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
	// The attach goes out on OnFramed, once hello's answer switched the
	// pipe to frames.
	stream.Hello()
}

// attachedSize is the screen's size at attach time.
func (s *Store) attachedSize(att *attachState) (int, int) {
	if att != nil && att.screen != nil {
		return att.screen.Cols, att.screen.Rows
	}
	return s.gridSize()
}

// attachLost handles a dropped stream: the grid keeps its last screen and
// re-attaches after a pause, while the agent is still the open one.
func (s *Store) attachLost(att *attachState) {
	if s.att != att {
		return
	}
	att.mu.Lock()
	att.closed = true
	att.channel = 0
	att.mu.Unlock()
	if !s.Grid.Get() {
		return
	}
	s.GridRev.Update(func(n int) int { return n + 1 })
	address := att.address
	s.cx.AfterFunc(800*time.Millisecond, func() {
		s.post(func() {
			if s.att != att || !s.Grid.Get() || s.Selected.Get() != address || s.cx.Disposed() {
				return
			}
			s.startAttachRetry(address)
		})
	})
}

// startAttachRetry re-attaches in place, keeping the screen's size.
func (s *Store) startAttachRetry(address string) {
	if s.att != nil && s.att.screen != nil {
		s.gridCols, s.gridRows = s.att.screen.Cols, s.att.screen.Rows
	}
	// stopAttach clears s.att; startAttach installs the new one.
	s.att = nil
	s.startAttach(address)
}

func (s *Store) gridSize() (int, int) {
	if s.att != nil && s.att.screen != nil {
		return s.att.screen.Cols, s.att.screen.Rows
	}
	return 100, 30
}

// drainAttach feeds the buffered bytes into the screen on the engine
// goroutine and posts any replies the program is owed.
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
	s.bumpGrid(att)
}

// demoScreen paints a plausible shell onto a demo terminal.
func demoScreen(screen *term.Screen) {
	p := term.NewParser(screen)
	p.Feed([]byte("\x1b]0;herdr — demo\x07"))
	p.Feed([]byte("\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ ls\r\n"))
	p.Feed([]byte("README.md   app.go   dist   go.mod   internal   nsgo.yaml\r\n"))
	p.Feed([]byte("\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ \x1b[7m \x1b[0m"))
}
