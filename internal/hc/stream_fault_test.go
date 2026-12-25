package hc

// Fault-injection tests for the framed connection: fragmented reads, abrupt
// disconnects, malformed frames, resize races and credit accounting.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- fake core helpers -------------------------------------------------

// faultServer listens on a unix socket in a temp dir and accepts one client.
func faultServer(t *testing.T) (string, func() net.Conn) {
	t.Helper()
	// t.TempDir can exceed the short macOS unix socket path limit when the
	// test name is long, so use a short base under /tmp.
	dir, err := os.MkdirTemp("/tmp", "hcs")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "c.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen %s: %v", path, err)
	}
	t.Cleanup(func() { ln.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			close(accepted)
			return
		}
		accepted <- c
	}()
	accept := func() net.Conn {
		select {
		case c := <-accepted:
			if c == nil {
				t.Fatal("accept failed")
			}
			t.Cleanup(func() { c.Close() })
			return c
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for the fake core to accept")
			return nil
		}
	}
	return path, accept
}

// faultChunkLink caps each Read so the stream sees fragmented reads even when
// the peer wrote a buffer in one call.
type faultChunkLink struct {
	net.Conn
	max int
}

func (l *faultChunkLink) Read(p []byte) (int, error) {
	if l.max > 0 && len(p) > l.max {
		p = p[:l.max]
	}
	return l.Conn.Read(p)
}

// faultPair dials a fresh fake core and wraps the stream handler h. maxRead
// > 0 limits each read to that many bytes.
func faultPair(t *testing.T, h StreamHandler, maxRead int) (*Stream, net.Conn) {
	t.Helper()
	path, accept := faultServer(t)
	cc, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { cc.Close() })
	srv := accept()
	var link Link = cc
	if maxRead > 0 {
		link = &faultChunkLink{Conn: cc, max: maxRead}
	}
	return NewStream(link, h), srv
}

func faultFrame(ch uint32, kind byte, payload []byte) []byte {
	b := make([]byte, 9+len(payload))
	binary.LittleEndian.PutUint32(b[0:4], ch)
	b[4] = kind
	binary.LittleEndian.PutUint32(b[5:9], uint32(len(payload)))
	copy(b[9:], payload)
	return b
}

func faultHelloReply(id int, framed bool) []byte {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{"framed": framed, "generation": 1},
	})
	return append(b, '\n')
}

func faultAttachReply(id int, channel uint32, address string, cols, rows int) []byte {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result": map[string]any{
			"channel": channel,
			"terminal": map[string]any{
				"address": address,
				"cols":    cols,
				"rows":    rows,
			},
		},
	})
	return b
}

func faultSizePayload(cols, rows uint16, flags byte) []byte {
	b := make([]byte, 5)
	binary.LittleEndian.PutUint16(b[0:2], cols)
	binary.LittleEndian.PutUint16(b[2:4], rows)
	b[4] = flags
	return b
}

func faultReadFrame(r io.Reader) (uint32, byte, []byte, error) {
	var h [9]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, 0, nil, err
	}
	n := binary.LittleEndian.Uint32(h[5:9])
	if n > 64*1024*1024 {
		return 0, 0, nil, errors.New("oversized frame from client")
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		return 0, 0, nil, err
	}
	return binary.LittleEndian.Uint32(h[0:4]), h[4], p, nil
}

// faultWriteParts writes each part as its own Write call.
func faultWriteParts(t *testing.T, w io.Writer, parts ...[]byte) {
	t.Helper()
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		if _, err := w.Write(p); err != nil {
			t.Fatalf("server write: %v", err)
		}
	}
}

// faultExpectNoBytes asserts the client sends nothing within a short window.
func faultExpectNoBytes(t *testing.T, c net.Conn, br *bufio.Reader, allowEOF bool) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}
	defer c.SetReadDeadline(time.Time{})
	b := make([]byte, 1)
	n, err := br.Read(b)
	if n > 0 {
		t.Fatalf("unexpected %d bytes from client: %q", n, b[:n])
	}
	if err == nil {
		t.Fatal("read returned 0 bytes and no error")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return
	}
	if allowEOF && errors.Is(err, io.EOF) {
		return
	}
	t.Fatalf("unexpected read error (allowEOF=%v): %v", allowEOF, err)
}

// --- recorder ----------------------------------------------------------

type faultChEvent struct {
	ch   uint32
	term Terminal
}

type faultSizeEvent struct {
	cols, rows uint16
	leads      bool
}

type faultDataEvent struct {
	ch   uint32
	data []byte
}

type faultSnap struct {
	framed   int
	json     [][]byte
	channels []faultChEvent
	data     []faultDataEvent
	sizes    []faultSizeEvent
	closes   []string
}

type faultRec struct {
	mu     sync.Mutex
	notify chan struct{}
	snap   faultSnap
}

func newFaultRec() *faultRec { return &faultRec{notify: make(chan struct{})} }

func (r *faultRec) pokeLocked() {
	close(r.notify)
	r.notify = make(chan struct{})
}

func (r *faultRec) handler() StreamHandler {
	return StreamHandler{
		OnJSON: func(line []byte) {
			cp := append([]byte(nil), line...)
			r.mu.Lock()
			r.snap.json = append(r.snap.json, cp)
			r.pokeLocked()
			r.mu.Unlock()
		},
		OnFramed: func() {
			r.mu.Lock()
			r.snap.framed++
			r.pokeLocked()
			r.mu.Unlock()
		},
		OnChannel: func(ch uint32, t Terminal) {
			r.mu.Lock()
			r.snap.channels = append(r.snap.channels, faultChEvent{ch: ch, term: t})
			r.pokeLocked()
			r.mu.Unlock()
		},
		OnData: func(ch uint32, b []byte) {
			cp := append([]byte(nil), b...)
			r.mu.Lock()
			r.snap.data = append(r.snap.data, faultDataEvent{ch: ch, data: cp})
			r.pokeLocked()
			r.mu.Unlock()
		},
		OnSize: func(cols, rows uint16, leads bool) {
			r.mu.Lock()
			r.snap.sizes = append(r.snap.sizes, faultSizeEvent{cols: cols, rows: rows, leads: leads})
			r.pokeLocked()
			r.mu.Unlock()
		},
		OnClose: func(why string) {
			r.mu.Lock()
			r.snap.closes = append(r.snap.closes, why)
			r.pokeLocked()
			r.mu.Unlock()
		},
	}
}

func (r *faultRec) snapshotLocked() faultSnap {
	s := r.snap
	s.json = append([][]byte(nil), r.snap.json...)
	s.channels = append([]faultChEvent(nil), r.snap.channels...)
	s.data = append([]faultDataEvent(nil), r.snap.data...)
	s.sizes = append([]faultSizeEvent(nil), r.snap.sizes...)
	s.closes = append([]string(nil), r.snap.closes...)
	return s
}

func (r *faultRec) snapshot() faultSnap {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotLocked()
}

func (r *faultRec) wait(t *testing.T, desc string, cond func(faultSnap) bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		r.mu.Lock()
		s := r.snapshotLocked()
		ok := cond(s)
		ch := r.notify
		r.mu.Unlock()
		if ok {
			return
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			t.Fatalf("timed out waiting for %s; got %+v", desc, r.snapshot())
		}
		timer := time.NewTimer(rem)
		select {
		case <-ch:
			timer.Stop()
		case <-timer.C:
			t.Fatalf("timed out waiting for %s; got %+v", desc, r.snapshot())
		}
	}
}

// --- A1: half packets --------------------------------------------------

func TestStreamHalfHelloLine(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 3)
	defer stream.Close()

	reply := faultHelloReply(1, true)
	mid := len(reply) / 2
	faultWriteParts(t, srv, reply[:mid], reply[mid:])

	rec.wait(t, "complete hello line", func(s faultSnap) bool {
		return len(s.json) == 1 && s.framed == 1
	})
	got := rec.snapshot()
	if string(got.json[0]) != string(bytes.TrimSpace(reply)) {
		t.Fatalf("json line %q, want %q", got.json[0], bytes.TrimSpace(reply))
	}
	time.Sleep(20 * time.Millisecond)
	if s := rec.snapshot(); len(s.json) != 1 || s.framed != 1 {
		t.Fatalf("hello line callback repeated: json=%d framed=%d", len(s.json), s.framed)
	}
}

func TestStreamHalfFrameHeader(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 4)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	frame := faultFrame(3, KindData, []byte("payload-across-a-split-header"))
	faultWriteParts(t, srv, frame[:4], frame[4:9], frame[9:])

	rec.wait(t, "one data frame", func(s faultSnap) bool {
		return len(s.data) == 1
	})
	got := rec.snapshot()
	if got.data[0].ch != 3 || string(got.data[0].data) != "payload-across-a-split-header" {
		t.Fatalf("data frame %d %q", got.data[0].ch, got.data[0].data)
	}
	time.Sleep(20 * time.Millisecond)
	if s := rec.snapshot(); len(s.data) != 1 {
		t.Fatalf("OnData fired %d times, want 1", len(s.data))
	}
}

func TestStreamHalfPayload(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 7)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	payload := make([]byte, 512)
	for i := range payload {
		payload[i] = byte(i * 7)
	}
	frame := faultFrame(4, KindData, payload)
	cut1 := 9 + 5
	cut2 := 9 + 200
	faultWriteParts(t, srv, frame[:cut1], frame[cut1:cut2], frame[cut2:])

	rec.wait(t, "one data frame", func(s faultSnap) bool { return len(s.data) == 1 })
	got := rec.snapshot()
	if got.data[0].ch != 4 {
		t.Fatalf("channel %d, want 4", got.data[0].ch)
	}
	if !bytes.Equal(got.data[0].data, payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d", len(got.data[0].data), len(payload))
	}
	time.Sleep(20 * time.Millisecond)
	if s := rec.snapshot(); len(s.data) != 1 {
		t.Fatalf("OnData fired %d times, want 1", len(s.data))
	}
}

func TestStreamHalfAttachReplyFrame(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 5)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	body := faultAttachReply(2, 9, "t7", 100, 30)
	frame := faultFrame(0, KindData, body)
	faultWriteParts(t, srv, frame[:6], frame[6:20], frame[20:])

	rec.wait(t, "attach channel", func(s faultSnap) bool { return len(s.channels) == 1 })
	got := rec.snapshot()
	if got.channels[0].ch != 9 {
		t.Fatalf("channel %d, want 9", got.channels[0].ch)
	}
	term := got.channels[0].term
	if term.Address != "t7" || term.Cols != 100 || term.Rows != 30 {
		t.Fatalf("terminal %+v", term)
	}
	time.Sleep(20 * time.Millisecond)
	if s := rec.snapshot(); len(s.channels) != 1 {
		t.Fatalf("OnChannel fired %d times, want 1", len(s.channels))
	}
}

func TestStreamAttachReplyJSONAcrossTwoFrames(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 0)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	body := faultAttachReply(2, 9, "t7", 100, 30)
	mid := len(body) / 2
	faultWriteParts(t, srv,
		faultFrame(0, KindData, body[:mid]),
		faultFrame(0, KindData, body[mid:]),
	)

	rec.wait(t, "both channel-0 chunks", func(s faultSnap) bool { return len(s.json) == 3 })
	got := rec.snapshot()
	// BUG?: a channel-0 JSON-RPC message split across two DATA frames is not
	// reassembled: OnChannel never fires and OnJSON sees two broken halves.
	// The protocol describes channel 0 as JSON-RPC on DATA frames; when the
	// core spans one reply over frames there is no buffer for it here.
	if len(got.channels) != 0 {
		t.Fatalf("OnChannel fired %d times (unexpected if the bug is still present)", len(got.channels))
	}
	if len(got.json) != 3 {
		t.Fatalf("OnJSON fired %d times, want hello plus 2 halves", len(got.json))
	}
	halves := got.json[1:]
	if !bytes.Equal(halves[0], body[:mid]) || !bytes.Equal(halves[1], body[mid:]) {
		t.Fatalf("channel-0 halves were not delivered as sent: %q / %q", halves[0], halves[1])
	}
	if string(append(append([]byte(nil), halves[0]...), halves[1]...)) != string(body) {
		t.Fatal("the two halves do not make up the whole reply")
	}
}

// --- A2: core disconnect ----------------------------------------------

func TestStreamCloseMidFrame(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 0)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	faultWriteParts(t, srv, faultFrame(2, KindData, []byte("ok")))
	rec.wait(t, "complete frame", func(s faultSnap) bool { return len(s.data) == 1 })

	// Promise 100 payload bytes but send only 5, then hang up.
	header := faultFrame(2, KindData, make([]byte, 100))[:9]
	faultWriteParts(t, srv, header, []byte("short"))
	srv.Close()

	rec.wait(t, "close", func(s faultSnap) bool { return len(s.closes) == 1 })
	got := rec.snapshot()
	if got.closes[0] != "stream ended" {
		t.Fatalf("close reason %q, want stream ended", got.closes[0])
	}
	if len(got.data) != 1 || string(got.data[0].data) != "ok" {
		t.Fatalf("partial payload reached OnData: %+v", got.data)
	}
	time.Sleep(30 * time.Millisecond)
	if s := rec.snapshot(); len(s.closes) != 1 || len(s.data) != 1 {
		t.Fatalf("after close: closes=%d data=%d", len(s.closes), len(s.data))
	}
}

func TestStreamCloseAfterAttach(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 0)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	stream.Attach(2, "t7", 80, 24)
	br := bufio.NewReader(srv)
	if err := srv.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ch, kind, payload, err := faultReadFrame(br)
	if err != nil {
		t.Fatalf("read attach frame: %v", err)
	}
	srv.SetReadDeadline(time.Time{})
	if ch != 0 || kind != KindData {
		t.Fatalf("attach frame ch=%d kind=%d", ch, kind)
	}
	var req struct {
		Method string `json:"method"`
		Params struct {
			Terminal string `json:"terminal"`
			Cols     int    `json:"cols"`
			Rows     int    `json:"rows"`
		} `json:"params"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		t.Fatalf("attach json %s: %v", payload, err)
	}
	if req.Method != "terminal.attach" || req.Params.Terminal != "t7" || req.Params.Cols != 80 || req.Params.Rows != 24 {
		t.Fatalf("attach request %+v", req)
	}

	faultWriteParts(t, srv, faultFrame(0, KindData, faultAttachReply(2, 5, "t7", 80, 24)))
	rec.wait(t, "channel", func(s faultSnap) bool { return len(s.channels) == 1 })
	if got := rec.snapshot(); got.channels[0].ch != 5 {
		t.Fatalf("channel %d, want 5", got.channels[0].ch)
	}

	srv.Close()
	rec.wait(t, "close after attach", func(s faultSnap) bool { return len(s.closes) == 1 })
	if got := rec.snapshot(); got.closes[0] != "stream ended" {
		t.Fatalf("close reason %q", got.closes[0])
	}
}

func TestStreamCloseFrameCarriesReason(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 0)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	faultWriteParts(t, srv, faultFrame(0, KindClose, []byte("kicked: maintenance")))
	rec.wait(t, "close frame", func(s faultSnap) bool { return len(s.closes) == 1 })
	if got := rec.snapshot(); got.closes[0] != "kicked: maintenance" {
		t.Fatalf("close reason %q", got.closes[0])
	}
	srv.Close()
	time.Sleep(30 * time.Millisecond)
	if s := rec.snapshot(); len(s.closes) != 1 {
		t.Fatalf("OnClose fired %d times, want 1", len(s.closes))
	}
}

func TestStreamWritesAfterCloseIgnored(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 0)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	stream.Write(4, []byte("pre-close"))
	br := bufio.NewReader(srv)
	if err := srv.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ch, kind, payload, err := faultReadFrame(br)
	if err != nil {
		t.Fatalf("read pre-close frame: %v", err)
	}
	srv.SetReadDeadline(time.Time{})
	if ch != 4 || kind != KindData || string(payload) != "pre-close" {
		t.Fatalf("pre-close frame ch=%d kind=%d %q", ch, kind, payload)
	}

	faultWriteParts(t, srv, faultFrame(0, KindClose, []byte("closed by core")))
	rec.wait(t, "close", func(s faultSnap) bool { return len(s.closes) == 1 })

	stream.Write(4, []byte("after"))
	stream.Resize(4, 100, 30)
	stream.Focus(4, true)
	stream.Credit(4, 123)
	stream.SendJSON(map[string]any{"jsonrpc": "2.0", "method": "terminal.send"})
	stream.Close()
	stream.Close()

	faultExpectNoBytes(t, srv, br, true)
	time.Sleep(30 * time.Millisecond)
	if s := rec.snapshot(); len(s.closes) != 1 || s.closes[0] != "closed by core" {
		t.Fatalf("OnClose after second Close: %+v", s.closes)
	}
}

// --- A3: unreasonable frame header ------------------------------------

func TestStreamOversizeFrameHeader(t *testing.T) {
	for _, size := range []uint32{64*1024*1024 + 1, 0xFFFFFFFF} {
		t.Run("len_"+itoaU(size), func(t *testing.T) {
			rec := newFaultRec()
			stream, srv := faultPair(t, rec.handler(), 0)
			defer stream.Close()

			faultWriteParts(t, srv, faultHelloReply(1, true))
			rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

			h := make([]byte, 9)
			binary.LittleEndian.PutUint32(h[0:4], 1)
			h[4] = KindData
			binary.LittleEndian.PutUint32(h[5:9], size)
			start := time.Now()
			faultWriteParts(t, srv, h)

			rec.wait(t, "close for insane frame", func(s faultSnap) bool { return len(s.closes) == 1 })
			if time.Since(start) > 2*time.Second {
				t.Fatalf("oversize header took %v to close", time.Since(start))
			}
			got := rec.snapshot()
			if !strings.Contains(got.closes[0], "not sane") {
				t.Fatalf("close reason %q, want not sane", got.closes[0])
			}
			if len(got.data) != 0 {
				t.Fatalf("OnData fired for an insane frame")
			}
		})
	}
}

func itoaU(n uint32) string {
	if n == 0 {
		return "0"
	}
	var b [10]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// --- A4: resize race ---------------------------------------------------

func TestStreamSizeControlOrderingAndFiltering(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 2)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	var buf bytes.Buffer
	// Before any channel or DATA exists.
	buf.Write(faultFrame(0, KindSizeControl, faultSizePayload(0, 24, 1)))
	buf.Write(faultFrame(3, KindData, []byte("aa")))
	buf.Write(faultFrame(0, KindSizeControl, faultSizePayload(80, 24, 1)))
	// A 4-byte payload is ignored.
	buf.Write(faultFrame(0, KindSizeControl, []byte{1, 2, 3, 4}))
	buf.Write(faultFrame(3, KindData, []byte("bb")))
	// The leads bit is bit 0; high bits are ignored.
	buf.Write(faultFrame(0, KindSizeControl, faultSizePayload(120, 40, 0xFE)))
	buf.Write(faultFrame(0, KindSizeControl, faultSizePayload(80, 0, 0)))
	buf.Write(faultFrame(0, KindSizeControl, faultSizePayload(90, 30, 1)))
	faultWriteParts(t, srv, buf.Bytes())

	rec.wait(t, "all callbacks", func(s faultSnap) bool {
		return len(s.sizes) == 5 && len(s.data) == 2
	})
	got := rec.snapshot()
	wantSizes := []faultSizeEvent{
		{0, 24, true},
		{80, 24, true},
		{120, 40, false},
		{80, 0, false},
		{90, 30, true},
	}
	if len(got.sizes) != len(wantSizes) {
		t.Fatalf("sizes %+v, want %+v", got.sizes, wantSizes)
	}
	for i := range wantSizes {
		if got.sizes[i] != wantSizes[i] {
			t.Fatalf("size[%d] = %+v, want %+v", i, got.sizes[i], wantSizes[i])
		}
	}
	if string(got.data[0].data) != "aa" || string(got.data[1].data) != "bb" {
		t.Fatalf("data %q %q", got.data[0].data, got.data[1].data)
	}
}

// --- A5: credit --------------------------------------------------------

func TestStreamCreditThreshold(t *testing.T) {
	rec := newFaultRec()
	stream, srv := faultPair(t, rec.handler(), 0)
	defer stream.Close()

	faultWriteParts(t, srv, faultHelloReply(1, true))
	rec.wait(t, "framed", func(s faultSnap) bool { return s.framed == 1 })

	br := bufio.NewReader(srv)
	const ch = uint32(9)
	total := func(s faultSnap) int {
		n := 0
		for _, d := range s.data {
			if d.ch == ch {
				n += len(d.data)
			}
		}
		return n
	}

	first := make([]byte, 16384)
	second := make([]byte, 16383)
	faultWriteParts(t, srv, faultFrame(ch, KindData, first), faultFrame(ch, KindData, second))
	rec.wait(t, "32767 bytes", func(s faultSnap) bool { return total(s) == 32767 })
	faultExpectNoBytes(t, srv, br, false)

	faultWriteParts(t, srv, faultFrame(ch, KindData, []byte("x")))
	rec.wait(t, "32768 bytes", func(s faultSnap) bool { return total(s) == 32768 })

	if err := srv.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	fch, kind, payload, err := faultReadFrame(br)
	if err != nil {
		t.Fatalf("credit frame: %v", err)
	}
	srv.SetReadDeadline(time.Time{})
	if fch != ch || kind != KindCredit || len(payload) != 4 {
		t.Fatalf("credit frame ch=%d kind=%d payload=%x", fch, kind, payload)
	}
	if n := binary.LittleEndian.Uint32(payload); n != 32768 {
		t.Fatalf("credit %d, want 32768", n)
	}
	// Exactly one credit: no second frame follows.
	faultExpectNoBytes(t, srv, br, false)
}
