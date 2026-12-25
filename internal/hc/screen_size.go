package hc

// Screen size negotiation for an attached terminal: the view's box may
// change on every frame of a drag, so changes settle for ScreenSizeSettle
// before one KindResize goes to the core. Follow records a size the core
// already holds (KindSizeControl with leads=false), and Claim forces the
// current size out again (a view regaining focus or remounting).

import (
	"sync"
	"time"
)

// ScreenSizeSettle is how long size changes settle before one KindResize
// is sent.
var ScreenSizeSettle = 60 * time.Millisecond

// ScreenSize is the size state machine for one attached channel. Send
// writes the final size to the wire; After schedules settle timers (nil
// uses time.AfterFunc). Both are called outside the state machine's lock.
type ScreenSize struct {
	Send  func(cols, rows int)
	After func(d time.Duration, fn func())

	mu       sync.Mutex
	want     [2]int
	sent     [2]int
	view     [2]int
	haveWant bool
	haveView bool
	claim    bool
	gen      uint64
}

// NewScreenSize builds a size state machine sending through send and
// scheduling through after (nil uses time.AfterFunc).
func NewScreenSize(send func(cols, rows int), after func(time.Duration, func())) *ScreenSize {
	return &ScreenSize{Send: send, After: after}
}

// Open records the size the socket opened at (the attach already carried
// it); if a different size is wanted or a claim is pending, it is sent at
// once. It also replaces any pending settle timer.
func (s *ScreenSize) Open(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	s.mu.Lock()
	s.gen++
	s.sent = [2]int{cols, rows}
	if !s.haveView {
		s.view = s.sent
		s.haveView = true
	}
	if !s.haveWant {
		s.want = s.sent
		s.haveWant = true
	}
	sendCols, sendRows, send := s.takeSendLocked()
	fn := s.Send
	s.mu.Unlock()
	if send && fn != nil {
		fn(sendCols, sendRows)
	}
}

// Set records the view's new box. Non-positive sizes are ignored, a size
// equal to the view's existing box does nothing, and a change sends once
// after ScreenSizeSettle from the last change.
func (s *ScreenSize) Set(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	target := [2]int{cols, rows}
	s.mu.Lock()
	if s.haveView && s.view == target {
		s.mu.Unlock()
		return
	}
	s.view = target
	s.haveView = true
	s.want = target
	s.haveWant = true
	if s.want == s.sent && !s.claim {
		s.gen++ // a pending send of the old size is no longer wanted
		s.mu.Unlock()
		return
	}
	fn, gen := s.scheduleLocked()
	s.mu.Unlock()
	fn(ScreenSizeSettle, func() { s.fire(gen) })
}

// Claim forces the view's own size to be sent again once after
// ScreenSizeSettle, even when it has not changed and even after Follow
// recorded a size the core leads. With no view size yet it re-sends the
// current wanted size instead.
func (s *ScreenSize) Claim() {
	s.mu.Lock()
	if s.haveView {
		s.want = s.view
		s.haveWant = true
	} else if !s.haveWant {
		s.mu.Unlock()
		return
	}
	s.claim = true
	fn, gen := s.scheduleLocked()
	s.mu.Unlock()
	fn(ScreenSizeSettle, func() { s.fire(gen) })
}

// Follow records the size the core's KindSizeControl (leads=false) set.
// The wanted and sent sizes become that size without sending anything, and
// any pending timer or claim is dropped. The view's own box is kept so a
// later Claim can send it again.
func (s *ScreenSize) Follow(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	target := [2]int{cols, rows}
	s.mu.Lock()
	s.want = target
	s.sent = target
	s.haveWant = true
	s.claim = false
	s.gen++
	s.mu.Unlock()
}

// scheduleLocked bumps the generation and returns the scheduler and
// generation to use outside the lock. s.mu is held.
func (s *ScreenSize) scheduleLocked() (func(time.Duration, func()), uint64) {
	s.gen++
	fn := s.After
	if fn == nil {
		fn = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	return fn, s.gen
}

// fire sends the wanted size if it differs from the sent size or a claim
// is pending, and records it as sent. Timers from superseded changes are
// ignored.
func (s *ScreenSize) fire(gen uint64) {
	s.mu.Lock()
	if gen != s.gen {
		s.mu.Unlock()
		return
	}
	cols, rows, send := s.takeSendLocked()
	fn := s.Send
	s.mu.Unlock()
	if send && fn != nil {
		fn(cols, rows)
	}
}

// takeSendLocked applies the send condition: (want != sent || claim). It
// updates sent and clears claim. s.mu is held.
func (s *ScreenSize) takeSendLocked() (cols, rows int, send bool) {
	if !s.haveWant || (s.want == s.sent && !s.claim) {
		return 0, 0, false
	}
	s.sent = s.want
	s.claim = false
	return s.want[0], s.want[1], true
}
