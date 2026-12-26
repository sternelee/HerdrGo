package herd

// The io.ReadWriteCloser an NSGo terminal uses for Options.Conn on one
// attached channel: program bytes arrive from the hc stream and block on
// Read until there are some, the terminal's own answers and typed input
// leave through Write, and the screen's fit reaches the core through
// ResizePixels.

import (
	"io"
	"sync"

	"sternelee/herdr-go/internal/hc"
)

// creditGranule is how many bytes are read from the core before a credit
// frame goes back. The stream handler runs with ManualCredit so the conn,
// not the stream reader, credits what the terminal actually consumed.
const creditGranule = 32 * 1024

type attachConn struct {
	mu   sync.Mutex
	cond *sync.Cond

	buf        []byte
	uncredited int

	stream  *hc.Stream
	channel uint32
	closed  bool

	// follower is a viewer that must not resize the program (the phone
	// over a relay): the core's size is followed, never dictated, so a
	// smaller window on the phone does not change the desktop's terminal.
	follower bool

	// suppress is a size the core just told us (OnSize): the Terminal's
	// resize that applies it must not echo another Resize back unless this
	// viewer leads.
	suppress [2]int

	// size coalesces view box changes into KindResize frames.
	size *hc.ScreenSize
}

func newAttachConn() *attachConn {
	c := &attachConn{}
	c.cond = sync.NewCond(&c.mu)
	c.size = hc.NewScreenSize(c.writeResize, nil)
	return c
}

// writeResize is the one place a KindResize frame goes on the wire. The
// ScreenSize state machine calls it outside its lock.
func (c *attachConn) writeResize(cols, rows int) {
	c.mu.Lock()
	stream, channel, closed, follower := c.stream, c.channel, c.closed, c.follower
	c.mu.Unlock()
	if follower || stream == nil || channel == 0 || closed {
		return
	}
	stream.Resize(channel, uint16(cols), uint16(rows))
}

// Open records the size terminal.attach opened the channel at.
func (c *attachConn) Open(cols, rows int) {
	c.mu.Lock()
	follower := c.follower
	c.mu.Unlock()
	if follower {
		// The channel opened at the core's own size: follow it, send
		// nothing.
		c.size.Follow(cols, rows)
		return
	}
	c.size.Open(cols, rows)
}

// Claim forces the current size to be re-sent after the settle delay.
func (c *attachConn) Claim() {
	c.mu.Lock()
	follower := c.follower
	c.mu.Unlock()
	if follower {
		return
	}
	c.size.Claim()
}

// setStream binds the framed stream and channel once terminal.attach has
// answered.
func (c *attachConn) setStream(s *hc.Stream) {
	c.mu.Lock()
	c.stream = s
	c.mu.Unlock()
}

func (c *attachConn) setChannel(channel uint32) {
	c.mu.Lock()
	c.channel = channel
	c.mu.Unlock()
}

func (c *attachConn) clearChannel() {
	c.mu.Lock()
	c.channel = 0
	c.mu.Unlock()
}

// push queues the program's bytes. The payload aliases a buffer the stream
// reuses, so append copies it here. It never blocks: the stream's reader
// must keep running so automatic crediting and control frames flow.
func (c *attachConn) push(data []byte) {
	if len(data) == 0 {
		return
	}
	c.mu.Lock()
	if !c.closed {
		c.buf = append(c.buf, data...)
		c.cond.Broadcast()
	}
	c.mu.Unlock()
}

// Read hands the terminal the program's bytes, blocking until there are
// some; io.EOF once closed and nothing is left.
func (c *attachConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.mu.Lock()
	for len(c.buf) == 0 && !c.closed {
		c.cond.Wait()
	}
	if len(c.buf) == 0 {
		c.mu.Unlock()
		return 0, io.EOF
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	if len(c.buf) == 0 {
		c.buf = nil
	}
	c.uncredited += n
	credit, channel, stream := 0, c.channel, c.stream
	// Credit at the granule, and whatever is left once the queue drained:
	// the core counts what it sent against a window and waits for credit
	// before it sends more, so a tail under the granule would stall it.
	if c.uncredited >= creditGranule || (len(c.buf) == 0 && c.uncredited > 0) {
		credit, c.uncredited = c.uncredited, 0
	}
	c.mu.Unlock()
	if credit > 0 && channel != 0 && stream != nil {
		stream.Credit(channel, credit)
	}
	return n, nil
}

// Write sends typed input and the screen's own answers (device attributes,
// cursor reports, focus and mouse reports) to the program.
func (c *attachConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.mu.Lock()
	stream, channel, closed := c.stream, c.channel, c.closed
	c.mu.Unlock()
	if closed {
		return 0, io.ErrClosedPipe
	}
	if stream == nil || channel == 0 {
		return len(p), nil
	}
	stream.Write(channel, p)
	return len(p), nil
}

// ResizePixels tells the core the box the view fits, in cells. The wire
// carries no cell size (KindResize is two u16s), so the pixel arguments are
// dropped.
func (c *attachConn) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	return c.Resize(cols, rows)
}

// Resize is ResizePixels for a terminal that asks for cells alone.
func (c *attachConn) Resize(cols, rows int) error {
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
	c.mu.Lock()
	follower := c.follower
	suppressed := c.suppress == [2]int{cols, rows}
	c.suppress = [2]int{}
	c.mu.Unlock()
	if follower || suppressed {
		return nil
	}
	c.size.Set(cols, rows)
	return nil
}

// expectCoreSize records a size the core's size-control frame just set:
// the wanted and sent sizes follow it without sending, and the Terminal
// resize that applies it does not echo another Resize frame.
func (c *attachConn) expectCoreSize(cols, rows int) {
	c.mu.Lock()
	c.suppress = [2]int{cols, rows}
	c.mu.Unlock()
	c.size.Follow(cols, rows)
}

// Close unblocks a waiting Read with io.EOF. The stream itself is closed
// by the attach, not here.
func (c *attachConn) Close() error {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		c.buf = nil
		c.uncredited = 0
		c.cond.Broadcast()
	}
	c.mu.Unlock()
	return nil
}
