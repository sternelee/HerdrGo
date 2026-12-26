package hc

// A framed connection: `hello {framed:true}` answers as one JSON line, and
// from there the pipe carries frames rather than lines:
//
//	[channel u32][kind u8][len u32][payload]   little endian
//
// Channel 0 stays JSON-RPC (DATA); terminal.attach answers with a channel
// of its own, whose DATA frames are the program's bytes.

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"sync"
)

// Frame kinds, the core's own in crates/herdr-core/src/wire.rs.
const (
	KindData           = 0 // JSON-RPC on channel 0; the program's bytes on a stream
	KindCredit         = 1 // u32 bytes the viewer consumed
	KindClose          = 2 // a reason from the core, empty from the client
	KindResize         = 3 // u16 cols, u16 rows
	KindFocus          = 4 // 1 gained, 0 lost
	KindFacts          = 5 // JSON display facts (colours, cell size)
	KindAutomaticInput = 6 // the terminal's own answers, not typing
	KindSizeControl    = 7 // core → viewer: cols, rows, flags (bit 0: this viewer leads)
)

// StreamHandler receives a framed connection's outcomes.
type StreamHandler struct {
	// A JSON-RPC line: replies before framing, or DATA on channel 0 after.
	OnJSON func(line []byte)
	// The hello answer switched the pipe to frames; what to send on the
	// framed connection starts here.
	OnFramed func()
	// An attach reply opened a channel for a terminal.
	OnChannel func(channel uint32, t Terminal)
	// The program's bytes on an attached channel.
	OnData func(channel uint32, bytes []byte)
	// The core's resize control: cols, rows and whether this viewer leads.
	OnSize func(cols, rows uint16, leads bool)
	// The stream closed.
	OnClose func(why string)
	// ManualCredit leaves crediting to the handler, which credits what it
	// consumed rather than what arrived (see TermConn).
	ManualCredit bool
}

// Stream is one framed connection. Reads run on the reader goroutine;
// writes are serialized.
type Stream struct {
	h StreamHandler

	mu     sync.Mutex
	w      io.Writer
	framed bool
	buf    []byte
	alive  bool
	// Bytes handed to the caller since the last credit frame.
	readPending int
}

// NewStream wraps a link.
func NewStream(l Link, h StreamHandler) *Stream {
	s := &Stream{h: h, w: l, alive: true}
	go func() {
		r := bufio.NewReaderSize(l, 64*1024)
		var head []byte
		var scratch [65536]byte
		for {
			n, err := r.Read(scratch[:])
			if n > 0 {
				head = append(head, scratch[:n]...)
				head = s.consumeAll(head)
			}
			if err != nil {
				s.close("stream ended")
				l.Close()
				return
			}
			if s.dead() {
				l.Close()
				return
			}
		}
	}()
	return s
}

func (s *Stream) dead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.alive
}

func (s *Stream) close(why string) {
	s.mu.Lock()
	if !s.alive {
		s.mu.Unlock()
		return
	}
	s.alive = false
	s.mu.Unlock()
	if s.h.OnClose != nil {
		go s.h.OnClose(why)
	}
}

// consumeAll splits head into whole lines (before framing) or whole frames
// (after), leaving a half one in place for the next read.
func (s *Stream) consumeAll(head []byte) []byte {
	s.mu.Lock()
	framed := s.framed
	s.mu.Unlock()
	if framed {
		return s.consumeFrames(head)
	}
	for {
		i := -1
		for j, b := range head {
			if b == '\n' {
				i = j
				break
			}
		}
		if i < 0 {
			break
		}
		line := trimSpace(head[:i])
		head = head[i+1:]
		if len(line) > 0 {
			s.line(line)
		}
		s.mu.Lock()
		framed = s.framed
		s.mu.Unlock()
		if framed {
			// From here the rest of the buffer carries frames.
			return s.consumeFrames(head)
		}
	}
	return head
}

func (s *Stream) line(line []byte) {
	// hello's answer frames us.
	var probe struct {
		Result *struct {
			Framed bool `json:"framed"`
		} `json:"result"`
	}
	framedNow := false
	if json.Unmarshal(line, &probe) == nil && probe.Result != nil {
		s.mu.Lock()
		if !s.framed {
			s.framed = true
			framedNow = true
		}
		s.mu.Unlock()
	}
	if s.h.OnJSON != nil {
		s.h.OnJSON(line)
	}
	if framedNow && s.h.OnFramed != nil {
		s.h.OnFramed()
	}
}

func (s *Stream) consumeFrames(head []byte) []byte {
	for {
		if len(head) < 9 {
			return head
		}
		ch := binary.LittleEndian.Uint32(head[0:4])
		kind := head[4]
		n := binary.LittleEndian.Uint32(head[5:9])
		if n > 64*1024*1024 {
			s.close(fmt.Sprintf("frame of %d bytes is not sane", n))
			return nil
		}
		if len(head) < 9+int(n) {
			return head
		}
		payload := head[9 : 9+int(n)]
		head = head[9+int(n):]
		s.frame(ch, kind, payload)
	}
}

func (s *Stream) frame(ch uint32, kind byte, payload []byte) {
	switch kind {
	case KindData:
		if ch == 0 {
			if s.h.OnJSON != nil {
				s.h.OnJSON(payload)
			}
			if s.h.OnChannel != nil {
				var reply struct {
					Result *struct {
						Channel  uint32   `json:"channel"`
						Terminal Terminal `json:"terminal"`
					} `json:"result"`
				}
				if json.Unmarshal(payload, &reply) == nil && reply.Result != nil && reply.Result.Channel != 0 {
					s.h.OnChannel(reply.Result.Channel, reply.Result.Terminal)
				}
			}
			return
		}
		s.readPending += len(payload)
		if s.h.OnData != nil {
			s.h.OnData(ch, payload)
		}
		if !s.h.ManualCredit {
			s.maybeCredit(ch)
		}
	case KindSizeControl:
		if len(payload) >= 5 {
			cols := binary.LittleEndian.Uint16(payload[0:2])
			rows := binary.LittleEndian.Uint16(payload[2:4])
			leads := payload[4]&1 != 0
			if s.h.OnSize != nil {
				s.h.OnSize(cols, rows, leads)
			}
		}
	case KindClose:
		why := string(payload)
		s.close(why)
	case KindCredit, KindFocus, KindFacts, KindAutomaticInput:
		// The core tells us these; nothing to do yet.
	}
}

// maybeCredit returns what has been read back to the core at 32 KiB, so a
// burst costs one frame rather than one per data frame.
func (s *Stream) maybeCredit(ch uint32) {
	s.mu.Lock()
	fed := s.readPending
	send := fed >= 32*1024
	if send {
		s.readPending = 0
	}
	s.mu.Unlock()
	if send {
		s.Credit(ch, fed)
	}
}

// SendJSON writes a JSON-RPC message: a raw line before framing, a DATA
// frame on channel 0 after.
func (s *Stream) SendJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.Lock()
	framed, alive := s.framed, s.alive
	s.mu.Unlock()
	if !alive {
		return
	}
	if framed {
		s.writeFrame(0, KindData, b)
	} else {
		s.writeRaw(append(b, '\n'))
	}
}

// Attach sends terminal.attach for a terminal at cols by rows; the reply
// (OnChannel) opens a channel whose DATA frames are the program's bytes.
func (s *Stream) Attach(id int64, terminal string, cols, rows int) {
	s.SendJSON(map[string]any{"jsonrpc": "2.0", "id": id, "method": "terminal.attach",
		"params": map[string]any{"terminal": terminal, "cols": cols, "rows": rows}})
}

// Hello sends the framed hello that switches the pipe to frames.
func (s *Stream) Hello() {
	s.SendJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "hello",
		"params": map[string]any{"framed": true, "generation": 1, "features": []any{}}})
}

// DialStream opens a framed connection to the core: the socket when there
// is one, else an `hc connect` child.
func DialStream(sock, exe string, h StreamHandler) (*Stream, error) {
	open := LocalOpener(sock, exe)
	if open == nil {
		return nil, fmt.Errorf("no core")
	}
	return DialStreamOpener(open, h)
}

// DialStreamOpener opens a framed connection through open: the local core
// or a phone's relay link.
func DialStreamOpener(open Opener, h StreamHandler) (*Stream, error) {
	if open == nil {
		return nil, fmt.Errorf("no core")
	}
	link, err := open()
	if err != nil {
		return nil, err
	}
	return NewStream(link, h), nil
}

// Credit tells the core the viewer consumed n bytes on a channel.
func (s *Stream) Credit(ch uint32, n int) {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, uint32(n))
	s.writeFrame(ch, KindCredit, b)
}

// Resize tells the core the viewer's box, cols by rows.
func (s *Stream) Resize(ch uint32, cols, rows uint16) {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint16(b[0:2], cols)
	binary.LittleEndian.PutUint16(b[2:4], rows)
	s.writeFrame(ch, KindResize, b)
}

// Focus tells the core whether the grid gained or lost focus.
func (s *Stream) Focus(ch uint32, gained bool) {
	f := byte(0)
	if gained {
		f = 1
	}
	s.writeFrame(ch, KindFocus, []byte{f})
}

// Write sends bytes to the program: what you typed.
func (s *Stream) Write(ch uint32, data []byte) {
	s.writeFrame(ch, KindData, data)
}

// Close closes the stream (and its channel) and the connection.
func (s *Stream) Close() {
	s.close("")
}

func (s *Stream) writeFrame(ch uint32, kind byte, payload []byte) {
	h := make([]byte, 9)
	binary.LittleEndian.PutUint32(h[0:4], ch)
	h[4] = kind
	binary.LittleEndian.PutUint32(h[5:9], uint32(len(payload)))
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive {
		return
	}
	s.w.Write(h)
	if len(payload) > 0 {
		s.w.Write(payload)
	}
}

func (s *Stream) writeRaw(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive {
		return
	}
	s.w.Write(b)
}
