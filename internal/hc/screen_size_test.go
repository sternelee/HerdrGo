package hc

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

type sizeSend struct{ cols, rows int }

type sizeRecorder struct {
	mu    sync.Mutex
	sends []sizeSend
}

func (r *sizeRecorder) send(cols, rows int) {
	r.mu.Lock()
	r.sends = append(r.sends, sizeSend{cols, rows})
	r.mu.Unlock()
}

func (r *sizeRecorder) take() []sizeSend {
	r.mu.Lock()
	out := append([]sizeSend(nil), r.sends...)
	r.sends = nil
	r.mu.Unlock()
	return out
}

type fakeTimer struct {
	mu      sync.Mutex
	pending []fakeFire
}

type fakeFire struct {
	d  time.Duration
	fn func()
}

func (f *fakeTimer) after(d time.Duration, fn func()) {
	f.mu.Lock()
	f.pending = append(f.pending, fakeFire{d: d, fn: fn})
	f.mu.Unlock()
}

func (f *fakeTimer) run() {
	f.mu.Lock()
	list := f.pending
	f.pending = nil
	f.mu.Unlock()
	for _, p := range list {
		p.fn()
	}
}

func (f *fakeTimer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.pending)
}

func newSizeTest(t *testing.T) (*ScreenSize, *sizeRecorder, *fakeTimer) {
	t.Helper()
	rec, timer := &sizeRecorder{}, &fakeTimer{}
	return NewScreenSize(rec.send, timer.after), rec, timer
}

func wantSends(t *testing.T, rec *sizeRecorder, want ...[2]int) {
	t.Helper()
	got := rec.take()
	wantList := make([]sizeSend, 0, len(want))
	for _, w := range want {
		wantList = append(wantList, sizeSend{cols: w[0], rows: w[1]})
	}
	if len(got) == 0 && len(wantList) == 0 {
		return
	}
	if !reflect.DeepEqual(got, wantList) {
		t.Fatalf("sends = %+v, want %+v", got, wantList)
	}
}

func TestScreenSizeOpenSameSizeDoesNotSend(t *testing.T) {
	s, rec, timer := newSizeTest(t)
	s.Open(80, 24)
	timer.run()
	wantSends(t, rec)

	// A set size that matches what the socket opened with sends nothing.
	s2, rec2, timer2 := newSizeTest(t)
	s2.Set(80, 24)
	s2.Open(80, 24)
	timer2.run()
	wantSends(t, rec2)
}

func TestScreenSizeOpenDifferentSizeSendsImmediately(t *testing.T) {
	s, rec, timer := newSizeTest(t)
	s.Set(100, 30) // wanted before the channel opens; settle not elapsed
	s.Open(80, 24) // attach opened at 80x24
	wantSends(t, rec, [2]int{100, 30})
	if timer.count() != 1 {
		t.Fatalf("pending timers = %d, want 1 (stale, ignored)", timer.count())
	}
	timer.run()
	wantSends(t, rec) // the superseded timer does not send again
}

func TestScreenSizeDragCoalesces(t *testing.T) {
	s, rec, timer := newSizeTest(t)
	s.Open(80, 24)
	s.Set(112, 42)
	s.Set(113, 43)
	s.Set(120, 44)
	wantSends(t, rec) // nothing before the settle delay
	timer.run()
	wantSends(t, rec, [2]int{120, 44})
}

func TestScreenSizeSameSizeAndNonPositiveIgnored(t *testing.T) {
	s, rec, timer := newSizeTest(t)
	s.Open(80, 24)
	s.Set(80, 24)
	s.Set(0, 24)
	s.Set(80, 0)
	s.Set(-1, 24)
	s.Set(80, -5)
	timer.run()
	wantSends(t, rec)

	s.Set(100, 30)
	timer.run()
	wantSends(t, rec, [2]int{100, 30})

	// Repeating the size already wanted does nothing, even with a timer.
	s.Set(100, 30)
	if timer.count() != 0 {
		t.Fatalf("repeated Set scheduled %d timers, want 0", timer.count())
	}
	timer.run()
	wantSends(t, rec)
}

func TestScreenSizeClaimResendsSameSize(t *testing.T) {
	s, rec, timer := newSizeTest(t)
	s.Open(80, 24)
	s.Claim()
	wantSends(t, rec)
	timer.run()
	wantSends(t, rec, [2]int{80, 24})

	s.Claim()
	timer.run()
	wantSends(t, rec, [2]int{80, 24})
}

func TestScreenSizeFollow(t *testing.T) {
	s, rec, timer := newSizeTest(t)
	s.Open(80, 24)
	s.Set(100, 30) // pending settle
	s.Follow(90, 25)
	timer.run()
	wantSends(t, rec) // Follow sends nothing and drops the pending change

	// The next Claim sends the followed size, not the dropped one.
	s.Claim()
	timer.run()
	wantSends(t, rec, [2]int{90, 25})

	// A new Set after Follow sends its own size.
	s.Follow(70, 20)
	s.Set(81, 24)
	timer.run()
	wantSends(t, rec, [2]int{81, 24})

	// Follow also cancels a pending claim.
	s.Claim()
	s.Follow(60, 20)
	timer.run()
	wantSends(t, rec)
	s.Claim()
	timer.run()
	wantSends(t, rec, [2]int{60, 20})
}
