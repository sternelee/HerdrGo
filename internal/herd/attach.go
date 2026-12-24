package herd

// Attaching the open agent's live screen: a framed connection whose
// channel data feeds the terminal emulator in internal/term.

import (
	"sync"

	"sternelee/herdr-go/internal/hc"
	"sternelee/herdr-go/internal/term"
)

// attachState is one live attach: the framed connection, its channel and
// the screen the bytes paint into. Screen and parser are only touched on
// the engine goroutine; the reader goroutine hands bytes over.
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
	cols   int
	rows   int

	// ScreenChanged is bumped when new bytes have been painted.
	onPaint func()
}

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

// GridSize tells the attach the box it is drawn in, in points; it turns
// that into cols and rows for the core. Called from the view's OnLayout
// on the engine goroutine.
func (s *Store) GridSize(width, height float32) {
	if width <= 0 || height <= 0 {
		return
	}
	cols := int(width / 8.2)
	rows := int(height / 17.5)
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
	if att.channel != 0 && att.stream != nil {
		att.stream.Resize(att.channel, uint16(cols), uint16(rows))
	}
	s.bumpGrid()
}

// GridInput sends a key to the attached program, as the bytes a terminal
// sends.
func (s *Store) GridInput(key string, mods term.Mods) {
	att := s.att
	if att == nil || att.channel == 0 || att.stream == nil {
		return
	}
	app := false
	if att.screen != nil {
		app = att.screen.AppCursor
	}
	if b := term.KeyBytes(key, mods, app); len(b) > 0 {
		att.stream.Write(att.channel, b)
	}
}

// GridPaste sends text to the attached program, bracketed when it asked.
func (s *Store) GridPaste(text string) {
	att := s.att
	if att == nil || att.channel == 0 || att.stream == nil || text == "" {
		return
	}
	data := []byte(text)
	if att.screen != nil && att.screen.BracketedPaste {
		data = append([]byte("\x1b[200~"), data...)
		data = append(data, []byte("\x1b[201~")...)
	}
	att.stream.Write(att.channel, data)
}

func (s *Store) bumpGrid() {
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
		cols:    cols,
		rows:    rows,
	}
	s.att = att
	if demo {
		demoScreen(screen)
		s.bumpGrid()
		return
	}
	sock, exe := hc.SocketPath(), hc.FindHc()
	if sock == "" && exe == "" {
		demoScreen(screen)
		s.bumpGrid()
		return
	}
	var stream *hc.Stream
	var err error
	stream, err = hc.DialStream(sock, exe, hc.StreamHandler{
		OnFramed: func() {
			cols, rows := s.gridSize()
			stream.Attach(2, address, cols, rows)
		},
		OnChannel: func(channel uint32, t hc.Terminal) {
			s.post(func() {
				if s.att != att {
					return
				}
				att.mu.Lock()
				att.channel = channel
				att.mu.Unlock()
				stream.Focus(channel, true)
				cols, rows := s.gridSize()
				stream.Resize(channel, uint16(cols), uint16(rows))
				s.bumpGrid()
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
				s.bumpGrid()
			})
		},
		OnClose: func(why string) {
			s.post(func() {
				if s.att == att {
					s.bumpGrid()
				}
			})
		},
	})
	if err != nil {
		demoScreen(screen)
		s.bumpGrid()
		return
	}
	att.mu.Lock()
	att.stream = stream
	att.mu.Unlock()
	// The attach goes out on OnFramed, once hello's answer switched the
	// pipe to frames.
	stream.Hello()
	s.bumpGrid()
}

func (s *Store) gridSize() (int, int) {
	if s.att != nil {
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
	s.bumpGrid()
}

// demoScreen paints a plausible shell onto a demo terminal.
func demoScreen(screen *term.Screen) {
	p := term.NewParser(screen)
	p.Feed([]byte("\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ ls\r\n"))
	p.Feed([]byte("README.md   app.go   dist   go.mod   internal   nsgo.yaml\r\n"))
	p.Feed([]byte("\x1b[32m➜\x1b[0m  \x1b[36mherdr\x1b[0m git:(\x1b[31mmain\x1b[0m) ✗ \x1b[7m \x1b[0m"))
}
