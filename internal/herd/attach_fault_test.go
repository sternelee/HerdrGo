package herd

// Fault-injection tests for the Store attach lifecycle: a fake herdr-core
// on a unix socket speaks the framed protocol and injects fragmented
// frames, disconnects, size control and data. Store methods run on a
// single test engine goroutine, matching the real app's discipline.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"sternelee/herdr-go/internal/hc"

	"github.com/nsgo-dev/nsgo/core"
)

// --- fake herdr-core ---------------------------------------------------

type afFrame struct {
	Conn int
	Ch   uint32
	Kind byte
	Data []byte
}

type afAttachReq struct {
	Conn     int
	ID       int64
	Terminal string
	Cols     int
	Rows     int
}

type afConn struct {
	fc  *afCore
	idx int
	nc  net.Conn
	wmu sync.Mutex
}

func (c *afConn) writeRaw(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.nc.Write(b)
	return err
}

type afCore struct {
	t    *testing.T
	path string
	ln   net.Listener

	mu          sync.Mutex
	notify      chan struct{}
	conns       []*afConn
	frames      []afFrame
	attaches    []afAttachReq
	closedConns map[int]bool
}

func newAFCore(t *testing.T) *afCore {
	t.Helper()
	// Use /tmp: the macOS unix socket path limit is short and t.TempDir
	// carries the test name.
	dir, err := os.MkdirTemp("/tmp", "hgf")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	path := filepath.Join(dir, "c.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		os.RemoveAll(dir)
		t.Fatalf("listen: %v", err)
	}
	fc := &afCore{
		t:           t,
		path:        path,
		ln:          ln,
		notify:      make(chan struct{}),
		closedConns: map[int]bool{},
	}
	go fc.acceptLoop()
	t.Cleanup(func() {
		ln.Close()
		fc.mu.Lock()
		conns := append([]*afConn(nil), fc.conns...)
		fc.mu.Unlock()
		for _, c := range conns {
			c.nc.Close()
		}
		os.RemoveAll(dir)
	})
	return fc
}

func (fc *afCore) broadcastLocked() {
	close(fc.notify)
	fc.notify = make(chan struct{})
}

func (fc *afCore) acceptLoop() {
	for {
		nc, err := fc.ln.Accept()
		if err != nil {
			return
		}
		fc.mu.Lock()
		c := &afConn{fc: fc, idx: len(fc.conns), nc: nc}
		fc.conns = append(fc.conns, c)
		fc.broadcastLocked()
		fc.mu.Unlock()
		go fc.serve(c)
	}
}

func (fc *afCore) serve(c *afConn) {
	defer func() {
		c.nc.Close()
		fc.mu.Lock()
		fc.closedConns[c.idx] = true
		fc.broadcastLocked()
		fc.mu.Unlock()
	}()
	r := bufio.NewReader(c.nc)
	// Before framing the client speaks newline-delimited JSON.
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(bytes.TrimSpace(line), &msg) != nil {
			continue
		}
		if msg.Method == "hello" {
			id := []byte("1")
			if len(msg.ID) > 0 {
				id = msg.ID
			}
			reply := append(append([]byte(`{"jsonrpc":"2.0","id":`), id...),
				[]byte(`,"result":{"framed":true,"generation":1}}`+"\n")...)
			if err := c.writeRaw(reply); err != nil {
				return
			}
			break
		}
	}
	// Frames: [channel u32][kind u8][len u32][payload].
	for {
		var h [9]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return
		}
		ch := binary.LittleEndian.Uint32(h[0:4])
		kind := h[4]
		n := binary.LittleEndian.Uint32(h[5:9])
		if n > 64*1024*1024 {
			return
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return
		}
		cp := append([]byte(nil), payload...)
		fc.mu.Lock()
		fc.frames = append(fc.frames, afFrame{Conn: c.idx, Ch: ch, Kind: kind, Data: cp})
		if ch == 0 && kind == hc.KindData {
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params struct {
					Terminal string `json:"terminal"`
					Cols     int    `json:"cols"`
					Rows     int    `json:"rows"`
				} `json:"params"`
			}
			if json.Unmarshal(cp, &msg) == nil && msg.Method == "terminal.attach" {
				var id int64
				_ = json.Unmarshal(msg.ID, &id)
				fc.attaches = append(fc.attaches, afAttachReq{
					Conn: c.idx, ID: id, Terminal: msg.Params.Terminal, Cols: msg.Params.Cols, Rows: msg.Params.Rows,
				})
			}
		}
		fc.broadcastLocked()
		fc.mu.Unlock()
	}
}

func afEncodeFrame(ch uint32, kind byte, payload []byte) []byte {
	b := make([]byte, 9+len(payload))
	binary.LittleEndian.PutUint32(b[0:4], ch)
	b[4] = kind
	binary.LittleEndian.PutUint32(b[5:9], uint32(len(payload)))
	copy(b[9:], payload)
	return b
}

func (fc *afCore) connAt(i int) *afConn {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if i < 0 || i >= len(fc.conns) {
		return nil
	}
	return fc.conns[i]
}

func (fc *afCore) send(i int, ch uint32, kind byte, payload []byte) error {
	c := fc.connAt(i)
	if c == nil {
		return fmt.Errorf("no connection %d", i)
	}
	return c.writeRaw(afEncodeFrame(ch, kind, payload))
}

func (fc *afCore) sendData(i int, ch uint32, data []byte) error {
	return fc.send(i, ch, hc.KindData, data)
}

func (fc *afCore) sendSizeControl(i int, ch uint32, cols, rows uint16, leads bool) error {
	p := make([]byte, 5)
	binary.LittleEndian.PutUint16(p[0:2], cols)
	binary.LittleEndian.PutUint16(p[2:4], rows)
	if leads {
		p[4] = 1
	}
	return fc.send(i, ch, hc.KindSizeControl, p)
}

func (fc *afCore) sendCloseFrame(i int, ch uint32, reason string) error {
	return fc.send(i, ch, hc.KindClose, []byte(reason))
}

func (fc *afCore) closeConn(i int) {
	if c := fc.connAt(i); c != nil {
		c.nc.Close()
	}
}

func (fc *afCore) replyAttach(conn int, channel uint32, address string, cols, rows int) error {
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"result": map[string]any{
			"channel": channel,
			"terminal": map[string]any{
				"address": address,
				"cols":    cols,
				"rows":    rows,
			},
		},
	})
	return fc.send(conn, 0, hc.KindData, body)
}

func (fc *afCore) connCount() int {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return len(fc.conns)
}

func (fc *afCore) connClosed(i int) bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.closedConns[i]
}

func (fc *afCore) framesFor(conn int) []afFrame {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	var out []afFrame
	for _, f := range fc.frames {
		if f.Conn == conn {
			out = append(out, f)
		}
	}
	return out
}

func (fc *afCore) attachList() []afAttachReq {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return append([]afAttachReq(nil), fc.attaches...)
}

func (fc *afCore) attachesFor(address string) []afAttachReq {
	var out []afAttachReq
	for _, r := range fc.attachList() {
		if r.Terminal == address {
			out = append(out, r)
		}
	}
	return out
}

func (fc *afCore) summary() string {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	var b bytes.Buffer
	fmt.Fprintf(&b, "conns=%d attaches=%+v", len(fc.conns), fc.attaches)
	for _, f := range fc.frames {
		fmt.Fprintf(&b, " [c%d ch%d k%d n%d]", f.Conn, f.Ch, f.Kind, len(f.Data))
	}
	return b.String()
}

func (fc *afCore) waitFor(timeout time.Duration, pred func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if pred() {
			return true
		}
		fc.mu.Lock()
		ch := fc.notify
		fc.mu.Unlock()
		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		timer := time.NewTimer(rem)
		select {
		case <-ch:
			timer.Stop()
		case <-timer.C:
			return pred()
		}
	}
}

func (fc *afCore) wait(t *testing.T, desc string, pred func() bool) {
	t.Helper()
	if !fc.waitFor(3*time.Second, pred) {
		t.Fatalf("timed out waiting for %s; %s", desc, fc.summary())
	}
}

// resizeDims returns the (cols, rows) of every Resize frame in frames.
func resizeDims(frames []afFrame) [][2]uint16 {
	var out [][2]uint16
	for _, f := range frames {
		if f.Kind == hc.KindResize && len(f.Data) == 4 {
			out = append(out, [2]uint16{
				binary.LittleEndian.Uint16(f.Data[0:2]),
				binary.LittleEndian.Uint16(f.Data[2:4]),
			})
		}
	}
	return out
}

// focusVals returns the gained flag of every Focus frame in frames.
func focusVals(frames []afFrame) []bool {
	var out []bool
	for _, f := range frames {
		if f.Kind == hc.KindFocus && len(f.Data) == 1 {
			out = append(out, f.Data[0] != 0)
		}
	}
	return out
}

// --- engine goroutine driver -------------------------------------------

type afEngine struct {
	t    *testing.T
	mu   sync.Mutex
	q    []func()
	wake chan struct{}
	stop chan struct{}
	done chan struct{}
	busy bool
	cx   *core.Scope
}

func newAFEngine(t *testing.T, clk core.Clock) *afEngine {
	e := &afEngine{
		t:    t,
		wake: make(chan struct{}, 1),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go e.loop()
	e.do(func() {
		e.cx = core.NewRoot(core.RootOptions{Post: e.enqueue, Clock: clk})
	})
	t.Cleanup(func() {
		e.do(func() { e.cx.Dispose() })
		close(e.stop)
		select {
		case <-e.done:
		case <-time.After(3 * time.Second):
			t.Fatal("engine did not stop")
		}
	})
	return e
}

func (e *afEngine) enqueue(fn func()) {
	e.mu.Lock()
	e.q = append(e.q, fn)
	e.mu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *afEngine) loop() {
	defer close(e.done)
	for {
		select {
		case <-e.stop:
			return
		case <-e.wake:
		}
		for {
			e.mu.Lock()
			if len(e.q) == 0 {
				e.busy = false
				e.mu.Unlock()
				break
			}
			fn := e.q[0]
			e.q = e.q[1:]
			e.busy = true
			e.mu.Unlock()
			fn()
		}
	}
}

func (e *afEngine) do(fn func()) {
	done := make(chan any, 1)
	e.enqueue(func() {
		defer func() { done <- recover() }()
		fn()
	})
	select {
	case v := <-done:
		if v != nil {
			panic(v)
		}
	case <-time.After(5 * time.Second):
		panic("engine task timed out")
	}
}

func afValue[T any](e *afEngine, fn func() T) T {
	var v T
	e.do(func() { v = fn() })
	return v
}

// idle waits until no engine task is queued or running.
func (e *afEngine) idle() {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		e.do(func() {})
		e.mu.Lock()
		empty := len(e.q) == 0 && !e.busy
		e.mu.Unlock()
		if empty {
			return
		}
		if time.Now().After(deadline) {
			panic("engine did not idle")
		}
		time.Sleep(time.Millisecond)
	}
}

// --- harness -----------------------------------------------------------

type afHarness struct {
	t     *testing.T
	fc    *afCore
	clk   *core.ManualClock
	eng   *afEngine
	store *Store
}

func newAFHarness(t *testing.T) *afHarness {
	t.Helper()
	fc := newAFCore(t)
	t.Setenv("HC_SOCKET", fc.path)
	t.Setenv("HERDR_HC", "")
	clk := core.NewManualClock(time.Now())
	eng := newAFEngine(t, clk)
	var st *Store
	eng.do(func() { st = NewStore(eng.cx) })
	// Close every terminal and attachConn before the engine is disposed so
	// no emulator reader goroutine is left blocked on a pipe.
	t.Cleanup(func() {
		eng.do(func() {
			for _, att := range st.atts {
				if att.conn != nil {
					_ = att.conn.Close()
				}
				if att.term != nil {
					_ = att.term.Close()
				}
			}
		})
	})
	return &afHarness{t: t, fc: fc, clk: clk, eng: eng, store: st}
}

func (h *afHarness) do(fn func()) { h.eng.do(fn) }

func (h *afHarness) idle() { h.eng.idle() }

func (h *afHarness) advance(d time.Duration) {
	h.clk.Advance(d)
	h.eng.idle()
}

// show lays out addresses as non-chat grid panes in the active tab.
func (h *afHarness) show(addresses ...string) {
	h.do(func() {
		terms := make([]Terminal, 0, len(addresses))
		for _, a := range addresses {
			terms = append(terms, Terminal{Address: a})
		}
		h.store.Terminals.Set(terms)
		h.store.ApplyLayoutPreset("grid")
	})
}

// gridSize gives address a box of cols x rows cells (10x20 points each).
func (h *afHarness) gridSize(address string, cols, rows int) {
	h.do(func() {
		h.store.GridSize(address, float32(cols*10), float32(rows*20), 10, 20)
	})
}

func (h *afHarness) waitStore(desc string, pred func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if afValue(h.eng, pred) {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (h *afHarness) status(address string) string {
	return afValue(h.eng, func() string { return h.store.GridStatus(address) })
}

func (h *afHarness) text(address string) string {
	return afValue(h.eng, func() string { return h.store.GridText(address) })
}

func (h *afHarness) dims(address string) [2]int {
	return afValue(h.eng, func() [2]int { return afDims(h.store, address) })
}

// afDims reads a terminal's size; callers on the engine goroutine use it
// directly rather than through h.dims (which posts another engine task).
func afDims(s *Store, address string) [2]int {
	t := s.GridTerminal(address)
	if t == nil {
		return [2]int{}
	}
	c, r := t.Size()
	return [2]int{c, r}
}

func (h *afHarness) waitAttachN(address string, n int) afAttachReq {
	h.t.Helper()
	h.fc.wait(h.t, fmt.Sprintf("attach %d for %s", n, address), func() bool {
		return len(h.fc.attachesFor(address)) >= n
	})
	return h.fc.attachesFor(address)[n-1]
}

// attachLive starts an attach at boxCols x boxRows and answers it with
// replyCols x replyRows on channel.
func (h *afHarness) attachLive(address string, boxCols, boxRows, replyCols, replyRows int, channel uint32) (int, afAttachReq) {
	h.t.Helper()
	h.gridSize(address, boxCols, boxRows)
	req := h.waitAttachN(address, 1)
	if err := h.fc.replyAttach(req.Conn, channel, address, replyCols, replyRows); err != nil {
		h.t.Fatalf("reply attach: %v", err)
	}
	h.waitStore("attached "+address, func() bool {
		return h.store.GridStatus(address) == "attached" && h.store.GridTerminal(address) != nil
	})
	return req.Conn, req
}

func (h *afHarness) feed(conn int, ch uint32, data string) {
	h.t.Helper()
	if err := h.fc.sendData(conn, ch, []byte(data)); err != nil {
		h.t.Fatalf("send data: %v", err)
	}
}

func (h *afHarness) waitText(address, want string) {
	h.t.Helper()
	h.waitStore(fmt.Sprintf("%s to contain %q", address, want), func() bool {
		return bytes.Contains([]byte(h.store.GridText(address)), []byte(want))
	})
}

func (h *afHarness) vt(address string) string {
	return afValue(h.eng, func() string {
		t := h.store.GridTerminal(address)
		if t == nil {
			return ""
		}
		return string(t.VT())
	})
}

// syncScreen feeds marker and waits until it is painted, which also means
// every frame sent before it has been processed by the stream reader and
// its engine closures have run.
func (h *afHarness) syncScreen(conn int, ch uint32, address, marker string) {
	h.t.Helper()
	h.feed(conn, ch, marker)
	h.waitText(address, marker)
}

// --- B6: happy path ----------------------------------------------------

func TestAttachHappyPath(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	h.gridSize("t7", 80, 24)

	if got := h.status("t7"); got != "attaching" {
		t.Fatalf("status before reply = %q, want attaching", got)
	}
	req := h.waitAttachN("t7", 1)
	if req.Terminal != "t7" || req.Cols != 80 || req.Rows != 24 {
		t.Fatalf("attach request %+v, want t7 80x24", req)
	}
	if got := h.status("t7"); got != "attaching" {
		t.Fatalf("status after attach before reply = %q, want attaching", got)
	}

	if err := h.fc.replyAttach(req.Conn, 7, "t7", 100, 30); err != nil {
		t.Fatalf("reply attach: %v", err)
	}
	h.waitStore("attached", func() bool { return h.store.GridStatus("t7") == "attached" })

	h.fc.wait(t, "focus frame", func() bool {
		frames := h.fc.framesFor(req.Conn)
		return len(focusVals(frames)) >= 1
	})
	h.waitStore("screen adopts reply size", func() bool {
		term := h.store.GridTerminal("t7")
		if term == nil {
			return false
		}
		c, r := term.Size()
		return c == 100 && r == 30
	})

	// The attach request already carried 80x24, so Open sends no duplicate
	// Resize for it; adopting the reply's 100x30 terminal size settles into
	// a Resize(100x30).
	h.fc.wait(t, "resize after adopting reply size", func() bool {
		rs := resizeDims(h.fc.framesFor(req.Conn))
		return len(rs) >= 1 && rs[0] == [2]uint16{100, 30}
	})
	frames := h.fc.framesFor(req.Conn)
	focus := focusVals(frames)
	resizes := resizeDims(frames)
	if len(focus) < 1 || !focus[0] {
		t.Fatalf("focus frames %v, want first gained", focus)
	}
	for _, rs := range resizes {
		if rs == [2]uint16{80, 24} {
			t.Fatalf("resize frames %v repeated the attach size", resizes)
		}
	}
	if h.fc.framesFor(req.Conn)[0].Kind == hc.KindResize {
		t.Fatal("resize frame came before the attach request")
	}
	if got := h.dims("t7"); got != [2]int{100, 30} {
		t.Fatalf("screen dims %v, want [100 30]", got)
	}
}

// --- B7: attachLost / reconnect ---------------------------------------

func TestAttachLostReconnect(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
	h.feed(conn, 1, "hello")
	h.waitText("t7", "hello")
	before := h.text("t7")

	// Hang up mid-frame: promise 64 payload bytes, send five, close.
	c := h.fc.connAt(conn)
	header := afEncodeFrame(1, hc.KindData, make([]byte, 64))[:9]
	if err := c.writeRaw(header); err != nil {
		t.Fatalf("write partial header: %v", err)
	}
	if err := c.writeRaw([]byte("short")); err != nil {
		t.Fatalf("write partial payload: %v", err)
	}
	h.fc.closeConn(conn)

	h.waitStore("reconnecting", func() bool { return h.store.GridStatus("t7") == "reconnecting" })
	if got := h.text("t7"); got != before {
		t.Fatalf("screen changed on disconnect:\n got %q\nwant %q", got, before)
	}

	// The reconnect timer is about 800 ms: not before, then it opens a
	// second connection to the core.
	h.advance(700 * time.Millisecond)
	if n := h.fc.connCount(); n != 1 {
		t.Fatalf("reconnected too early: %d connections after 700ms", n)
	}
	h.advance(150 * time.Millisecond)
	h.fc.wait(t, "second connection", func() bool { return h.fc.connCount() >= 2 })
	req2 := h.waitAttachN("t7", 2)
	if req2.Terminal != "t7" || req2.Cols != 80 || req2.Rows != 24 {
		t.Fatalf("reattach request %+v, want t7 80x24", req2)
	}
	if err := h.fc.replyAttach(req2.Conn, 2, "t7", 80, 24); err != nil {
		t.Fatalf("reply reattach: %v", err)
	}
	h.waitStore("attached after reattach", func() bool { return h.store.GridStatus("t7") == "attached" })
}

func TestAttachLostNoReattachWhenUnwanted(t *testing.T) {
	h := newAFHarness(t)
	// Tab 0 holds t1, t2 and t3; tab 1 is an empty tab to switch to.
	h.do(func() {
		h.store.Layout.NewTab()
		h.store.Terminals.Set([]Terminal{{Address: "t1"}, {Address: "t2"}, {Address: "t3"}})
		h.store.Layout.SetActive(0)
		h.store.ApplyLayoutPreset("grid")
	})
	for _, a := range []string{"t1", "t2", "t3"} {
		h.gridSize(a, 80, 24)
	}
	h.fc.wait(t, "three attach requests", func() bool { return len(h.fc.attachList()) == 3 })
	for _, req := range h.fc.attachList() {
		if err := h.fc.replyAttach(req.Conn, uint32(req.Conn+1), req.Terminal, 80, 24); err != nil {
			t.Fatalf("reply %s: %v", req.Terminal, err)
		}
	}
	h.waitStore("all attached", func() bool {
		return h.store.GridStatus("t1") == "attached" &&
			h.store.GridStatus("t2") == "attached" &&
			h.store.GridStatus("t3") == "attached"
	})

	// Drop all three streams so each attach arms its attachLost timer.
	for i := 0; i < 3; i++ {
		h.fc.closeConn(i)
	}
	h.waitStore("all reconnecting", func() bool {
		return h.store.GridStatus("t1") == "reconnecting" &&
			h.store.GridStatus("t2") == "reconnecting" &&
			h.store.GridStatus("t3") == "reconnecting"
	})

	// Before the timer fires: detach t1, close t2's pane, switch away from
	// the tab holding t3.
	pane2 := afValue(h.eng, func() string {
		tab := h.store.Layout.ActiveTab()
		if p := PaneByAddress(tab, "t2"); p != nil {
			return p.ID
		}
		return ""
	})
	if pane2 == "" {
		t.Fatal("t2 pane not found")
	}
	h.do(func() { h.store.Detach("t1") })
	h.do(func() { h.store.ClosePane(pane2) })
	h.do(func() { h.store.SetActiveTab(1) })

	h.advance(2 * time.Second)
	h.idle()

	if got := h.fc.connCount(); got != 3 {
		t.Fatalf("unwanted attaches reconnected: %d connections, want 3", got)
	}
	if got := len(h.fc.attachList()); got != 3 {
		t.Fatalf("unwanted attach requests: %d, want 3", got)
	}
	for _, a := range []string{"t1", "t2", "t3"} {
		if got := h.status(a); got != "attaching" {
			t.Fatalf("status(%s) = %q, want attaching (no attach)", a, got)
		}
	}
}

func TestAttachBytesAfterCloseFrame(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
	h.feed(conn, 1, "hello")
	h.waitText("t7", "hello")
	before := h.text("t7")

	// A Close frame followed in the same frame stream by DATA: bytes that
	// arrive after the close must be dropped.
	payload := append(afEncodeFrame(1, hc.KindClose, []byte("server closing")),
		afEncodeFrame(1, hc.KindData, []byte("LATE-BYTES"))...)
	if err := h.fc.connAt(conn).writeRaw(payload); err != nil {
		t.Fatalf("write close+data: %v", err)
	}
	h.waitStore("reconnecting after close frame", func() bool {
		return h.store.GridStatus("t7") == "reconnecting"
	})
	h.idle()
	time.Sleep(60 * time.Millisecond)
	h.idle()
	got := h.text("t7")
	t.Logf("text after close+data: %q (before %q)", got, before)
	// BUG?: Stream.consumeFrames keeps parsing frames after a KindClose and
	// Store's OnData pushes them into the still-open attachConn, so bytes
	// after the close frame paint onto the "frozen" screen. The expected
	// behaviour is got == before.
	if got != before {
		if !bytes.Contains([]byte(got), []byte("LATE-BYTES")) {
			t.Fatalf("screen changed on disconnect:\n got %q\nwant %q", got, before)
		}
		// Current (buggy) behaviour: the trailing bytes painted.
	} else {
		t.Fatal("trailing bytes after close were dropped; bug appears fixed (update this assertion)")
	}
}

// --- B8: Detach --------------------------------------------------------

func TestDetachLiveAttach(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
	h.feed(conn, 1, "hello")
	h.waitText("t7", "hello")

	att := afValue(h.eng, func() *attachState { return h.store.atts["t7"] })
	if att == nil {
		t.Fatal("no attach state before Detach")
	}
	oldStream := afValue(h.eng, func() *hc.Stream {
		att.mu.Lock()
		defer att.mu.Unlock()
		return att.stream
	})
	if oldStream == nil {
		t.Fatal("no stream before Detach")
	}

	h.do(func() { h.store.Detach("t7") })
	h.idle()

	if got := h.status("t7"); got != "attaching" {
		t.Fatalf("status after Detach = %q, want attaching", got)
	}
	if got := h.text("t7"); got != "" {
		t.Fatalf("GridText after Detach = %q, want empty", got)
	}
	if has := afValue(h.eng, func() bool { return h.store.atts["t7"] != nil }); has {
		t.Fatal("attach still in store after Detach")
	}

	// BUG?: detachNow calls Stream.Close, whose comment says it closes the
	// connection, but Stream keeps only an io.Writer and never closes the
	// link. No bytes arrive here, so the blocked reader never wakes to close
	// it either: the fake core sees no EOF at Detach. (Sending a frame below
	// wakes the reader, which then notices the dead stream and closes the
	// socket after processing that frame.)
	if h.fc.waitFor(150*time.Millisecond, func() bool { return h.fc.connClosed(conn) }) {
		t.Fatal("underlying connection closed at Detach; bug appears fixed (update this assertion)")
	}

	// Writes on the closed stream go nowhere.
	framesBefore := len(h.fc.framesFor(conn))
	oldStream.Write(1, []byte("typed-after-detach"))
	oldStream.Resize(1, 100, 30)
	oldStream.Focus(1, true)
	oldStream.SendJSON(map[string]any{"jsonrpc": "2.0", "method": "x"})
	time.Sleep(40 * time.Millisecond)
	h.idle()
	if got := len(h.fc.framesFor(conn)); got != framesBefore {
		t.Fatalf("closed stream wrote %d frames after Detach", got-framesBefore)
	}

	// The attachConn is closed, so in-flight DATA frames are ignored.
	if closed := afValue(h.eng, func() bool {
		att.conn.mu.Lock()
		defer att.conn.mu.Unlock()
		return att.conn.closed
	}); !closed {
		t.Fatal("attach conn not closed after Detach")
	}
	_ = h.fc.sendData(conn, 1, []byte("LATE-FRAME"))
	h.do(func() { att.conn.push([]byte("LATE-PUSH")) })
	time.Sleep(50 * time.Millisecond)
	h.idle()
	if n := afValue(h.eng, func() int {
		att.conn.mu.Lock()
		defer att.conn.mu.Unlock()
		return len(att.conn.buf)
	}); n != 0 {
		t.Fatalf("closed attach conn buffered %d bytes", n)
	}
	if oldText := afValue(h.eng, func() string {
		att.mu.Lock()
		t := att.term
		att.mu.Unlock()
		if t == nil {
			return ""
		}
		return t.Text()
	}); bytes.Contains([]byte(oldText), []byte("LATE")) {
		t.Fatalf("bytes painted onto a detached screen: %q", oldText)
	}

	// No timer armed by the close may resurrect the detached attach.
	h.advance(2 * time.Second)
	h.idle()
	if got := h.fc.connCount(); got != 1 {
		t.Fatalf("Detach resurrected the attach: %d connections", got)
	}
	if got := len(h.fc.attachList()); got != 1 {
		t.Fatalf("Detach resurrected the attach: %d attach requests", got)
	}
}

func TestDetachCancelsPendingAttachLostTimer(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
	h.feed(conn, 1, "hello")
	h.waitText("t7", "hello")

	h.fc.closeConn(conn)
	h.waitStore("reconnecting", func() bool { return h.store.GridStatus("t7") == "reconnecting" })
	// Detach while attachLost's timer is pending.
	h.do(func() { h.store.Detach("t7") })
	h.advance(2 * time.Second)
	h.idle()

	if got := h.fc.connCount(); got != 1 {
		t.Fatalf("pending attachLost timer resurrected attach: %d connections", got)
	}
	if got := len(h.fc.attachList()); got != 1 {
		t.Fatalf("pending timer sent another attach: %d requests", got)
	}
	if got := h.status("t7"); got != "attaching" {
		t.Fatalf("status after Detach = %q, want attaching", got)
	}
	if has := afValue(h.eng, func() bool { return h.store.atts["t7"] != nil }); has {
		t.Fatal("attach resurrected by timer")
	}
}

// --- B9: half packets and closed buffers -------------------------------

func TestAttachHalfPacketsMatchOneShot(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7", "t8", "t9")
	for _, a := range []string{"t7", "t8", "t9"} {
		h.gridSize(a, 80, 24)
	}
	h.fc.wait(t, "three attaches", func() bool { return len(h.fc.attachList()) == 3 })
	reqs := map[string]afAttachReq{}
	for _, req := range h.fc.attachList() {
		reqs[req.Terminal] = req
		if err := h.fc.replyAttach(req.Conn, uint32(req.Conn+1), req.Terminal, 80, 24); err != nil {
			t.Fatalf("reply %s: %v", req.Terminal, err)
		}
	}
	h.waitStore("all attached", func() bool {
		for _, a := range []string{"t7", "t8", "t9"} {
			if h.store.GridStatus(a) != "attached" {
				return false
			}
			if t := h.store.GridTerminal(a); t == nil {
				return false
			}
		}
		return true
	})
	for _, a := range []string{"t7", "t8", "t9"} {
		if got := h.dims(a); got != [2]int{80, 24} {
			t.Fatalf("dims(%s) = %v, want [80 24]", a, got)
		}
	}

	whole := []byte("split \x1b[31mRED\x1b[0m \x1b[2;5H中文é end\r\n")
	idxEsc := bytes.Index(whole, []byte("\x1b[31m")) + 2 // inside ESC [ 3
	idxUTF := bytes.Index(whole, []byte("中")) + 1        // inside the 3-byte rune
	if idxEsc <= 0 || idxUTF <= 0 || idxEsc >= len(whole) || idxUTF >= len(whole) {
		t.Fatalf("bad split points esc=%d utf=%d len=%d", idxEsc, idxUTF, len(whole))
	}

	// t7: escape sequence split across two DATA frames.
	ch7 := uint32(reqs["t7"].Conn + 1)
	h.feed(reqs["t7"].Conn, ch7, string(whole[:idxEsc]))
	h.waitText("t7", "split")
	h.feed(reqs["t7"].Conn, ch7, string(whole[idxEsc:]))

	// t8: multi-byte UTF-8 rune split across two DATA frames.
	ch8 := uint32(reqs["t8"].Conn + 1)
	h.feed(reqs["t8"].Conn, ch8, string(whole[:idxUTF]))
	h.waitText("t8", "RED")
	h.feed(reqs["t8"].Conn, ch8, string(whole[idxUTF:]))

	// t9: the whole write in one DATA frame.
	ch9 := uint32(reqs["t9"].Conn + 1)
	h.feed(reqs["t9"].Conn, ch9, string(whole))

	for _, a := range []string{"t7", "t8", "t9"} {
		h.waitText(a, "end")
	}
	wantText := h.text("t9")
	wantVT := h.vt("t9")
	if wantText == "" || !bytes.Contains([]byte(wantText), []byte("中文é")) {
		t.Fatalf("one-shot text missing content: %q", wantText)
	}
	for _, a := range []string{"t7", "t8"} {
		if got := h.text(a); got != wantText {
			t.Fatalf("%s text differs from one-shot:\n got %q\nwant %q", a, got, wantText)
		}
		if got := h.vt(a); got != wantVT {
			t.Fatalf("%s VT state differs from one-shot:\n got %q\nwant %q", a, got, wantVT)
		}
	}
}

func TestAttachClosedAndEmptyBuffers(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
	h.advance(50 * time.Millisecond)
	h.idle()

	att := afValue(h.eng, func() *attachState { return h.store.atts["t7"] })
	if att == nil {
		t.Fatal("no attach")
	}
	rev := func() int {
		return afValue(h.eng, func() int { return h.store.GridRev.Get() })
	}
	revBefore := rev()
	textBefore := h.text("t7")

	// An empty buffer read/schedule must not paint or bump GridRev.
	h.do(func() { att.conn.push(nil) })
	h.advance(50 * time.Millisecond)
	h.idle()
	if got := rev(); got != revBefore {
		t.Fatalf("empty buffer bumped GridRev: %d -> %d", revBefore, got)
	}
	if got := h.text("t7"); got != textBefore {
		t.Fatalf("empty buffer changed text: %q -> %q", textBefore, got)
	}

	// Detach closes the attach conn; bytes pushed or framed afterwards must
	// not buffer or paint onto the closed screen.
	h.do(func() { h.store.Detach("t7") })
	h.idle()
	if !afValue(h.eng, func() bool {
		att.conn.mu.Lock()
		defer att.conn.mu.Unlock()
		return att.conn.closed
	}) {
		t.Fatal("attach conn not closed after Detach")
	}
	revDetached := rev()
	h.do(func() { att.conn.push([]byte("LATE-PUSH")) })
	_ = h.fc.sendData(conn, 1, []byte("LATE-FRAME"))
	h.advance(50 * time.Millisecond)
	h.idle()
	if n := afValue(h.eng, func() int {
		att.conn.mu.Lock()
		defer att.conn.mu.Unlock()
		return len(att.conn.buf)
	}); n != 0 {
		t.Fatalf("closed attach conn buffered %d bytes", n)
	}
	if got := h.text("t7"); got != "" {
		t.Fatalf("closed attach still reports text: %q", got)
	}
	if oldText := afValue(h.eng, func() string {
		att.mu.Lock()
		t := att.term
		att.mu.Unlock()
		if t == nil {
			return ""
		}
		return t.Text()
	}); bytes.Contains([]byte(oldText), []byte("LATE")) {
		t.Fatalf("closed attach painted bytes: %q", oldText)
	}
	if got := rev(); got != revDetached {
		t.Fatalf("closed push bumped GridRev: %d -> %d", revDetached, got)
	}
}

// --- B10: resize races and clamping -----------------------------------

func TestGridSizeBeforeAndAfterChannel(t *testing.T) {
	t.Run("before channel", func(t *testing.T) {
		h := newAFHarness(t)
		h.show("t7")
		h.gridSize("t7", 80, 24)
		req := h.waitAttachN("t7", 1)

		// Layout changes before terminal.attach answers: resize the screen
		// only, no Resize frame because there is no channel yet.
		h.gridSize("t7", 100, 30)
		if got := h.dims("t7"); got != [2]int{100, 30} {
			t.Fatalf("screen dims %v, want [100 30]", got)
		}
		time.Sleep(40 * time.Millisecond)
		h.idle()
		if rs := resizeDims(h.fc.framesFor(req.Conn)); len(rs) != 0 {
			t.Fatalf("Resize frames before channel: %v, want none", rs)
		}

		if err := h.fc.replyAttach(req.Conn, 3, "t7", 100, 30); err != nil {
			t.Fatalf("reply attach: %v", err)
		}
		h.fc.wait(t, "one resize after channel", func() bool {
			rs := resizeDims(h.fc.framesFor(req.Conn))
			return len(rs) == 1 && rs[0] == [2]uint16{100, 30}
		})
		h.fc.wait(t, "focus after channel", func() bool {
			return len(focusVals(h.fc.framesFor(req.Conn))) == 1
		})
		h.waitStore("attached", func() bool { return h.store.GridStatus("t7") == "attached" })
		if got := h.dims("t7"); got != [2]int{100, 30} {
			t.Fatalf("screen dims after attach %v, want [100 30]", got)
		}
	})

	t.Run("after channel", func(t *testing.T) {
		h := newAFHarness(t)
		h.show("t7")
		conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
		h.fc.wait(t, "initial focus without a duplicate resize", func() bool {
			frames := h.fc.framesFor(conn)
			return len(focusVals(frames)) == 1 && len(resizeDims(frames)) == 0
		})

		h.gridSize("t7", 100, 30)
		h.fc.wait(t, "exactly one Resize(100,30)", func() bool {
			rs := resizeDims(h.fc.framesFor(conn))
			return len(rs) == 1 && rs[0] == [2]uint16{100, 30}
		})
		if got := h.dims("t7"); got != [2]int{100, 30} {
			t.Fatalf("screen dims %v, want [100 30]", got)
		}

		// A repeat at the same size sends nothing.
		h.gridSize("t7", 100, 30)
		time.Sleep(120 * time.Millisecond)
		h.idle()
		if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != 1 {
			t.Fatalf("repeat GridSize wrote resize frames: %v", rs)
		}
	})
}

func TestSizeControl(t *testing.T) {
	t.Run("zero ignored and echo rules", func(t *testing.T) {
		h := newAFHarness(t)
		h.show("t7")
		conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
		h.fc.wait(t, "initial focus", func() bool {
			return len(focusVals(h.fc.framesFor(conn))) == 1
		})
		base := len(resizeDims(h.fc.framesFor(conn)))

		// Zero cols or rows is ignored.
		_ = h.fc.sendSizeControl(conn, 1, 0, 24, true)
		_ = h.fc.sendSizeControl(conn, 1, 80, 0, true)
		_ = h.fc.sendSizeControl(conn, 1, 0, 0, false)
		h.syncScreen(conn, 1, "t7", "ZERO-OK")
		time.Sleep(30 * time.Millisecond)
		h.idle()
		if got := h.dims("t7"); got != [2]int{80, 24} {
			t.Fatalf("zero SizeControl changed dims: %v", got)
		}
		if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != base {
			t.Fatalf("zero SizeControl wrote frames: %v", rs)
		}

		// leads=false: screen follows the core, no Resize echo back.
		_ = h.fc.sendSizeControl(conn, 1, 70, 25, false)
		h.waitStore("dims 70x25", func() bool { return afDims(h.store, "t7") == [2]int{70, 25} })
		h.syncScreen(conn, 1, "t7", "NOLEAD-OK")
		time.Sleep(40 * time.Millisecond)
		h.idle()
		if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != base {
			t.Fatalf("leads=false echoed Resize: %v", rs)
		}

		// leads=true: screen follows and exactly one Resize goes back.
		_ = h.fc.sendSizeControl(conn, 1, 60, 20, true)
		h.waitStore("dims 60x20", func() bool { return afDims(h.store, "t7") == [2]int{60, 20} })
		h.syncScreen(conn, 1, "t7", "LEAD-OK")
		h.fc.wait(t, "one Resize(60,20)", func() bool {
			rs := resizeDims(h.fc.framesFor(conn))
			return len(rs) == base+1 && rs[base] == [2]uint16{60, 20}
		})
		time.Sleep(40 * time.Millisecond)
		h.idle()
		if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != base+1 {
			t.Fatalf("leads=true wrote extra Resize: %v", rs)
		}
		if got := h.dims("t7"); got != [2]int{60, 20} {
			t.Fatalf("final dims %v, want [60 20]", got)
		}

		// SizeControl racing a GridSize resize: final screen size must match
		// the last Resize frame the core received.
		h.gridSize("t7", 110, 33)
		_ = h.fc.sendSizeControl(conn, 1, 125, 44, true)
		h.waitStore("dims 125x44", func() bool { return afDims(h.store, "t7") == [2]int{125, 44} })
		h.fc.wait(t, "last resize 125x44", func() bool {
			rs := resizeDims(h.fc.framesFor(conn))
			return len(rs) > 0 && rs[len(rs)-1] == [2]uint16{125, 44}
		})
		time.Sleep(60 * time.Millisecond)
		h.idle()
		finalDims := h.dims("t7")
		rs := resizeDims(h.fc.framesFor(conn))
		last := rs[len(rs)-1]
		if [2]int{int(last[0]), int(last[1])} != finalDims {
			t.Fatalf("final screen %v does not match last core Resize %v", finalDims, last)
		}
	})

	t.Run("right after detach", func(t *testing.T) {
		h := newAFHarness(t)
		h.show("t7")
		conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
		h.fc.wait(t, "initial focus", func() bool {
			return len(focusVals(h.fc.framesFor(conn))) == 1
		})
		before := len(resizeDims(h.fc.framesFor(conn)))
		h.do(func() { h.store.Detach("t7") })
		h.idle()
		_ = h.fc.sendSizeControl(conn, 1, 140, 50, true)
		h.idle()
		time.Sleep(60 * time.Millisecond)
		h.idle()
		if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != before {
			t.Fatalf("SizeControl after Detach wrote frames: %v (had %d)", rs, before)
		}
		if got := h.status("t7"); got != "attaching" {
			t.Fatalf("status after Detach = %q, want attaching", got)
		}
	})
}

func TestGridSizeClamping(t *testing.T) {
	t.Run("fresh attach", func(t *testing.T) {
		h := newAFHarness(t)
		h.show("t9")
		h.do(func() {
			h.store.GridSize("t9", 0, 100, 10, 10)
			h.store.GridSize("t9", 100, 0, 10, 10)
			h.store.GridSize("t9", 100, 100, 0, 10)
			h.store.GridSize("t9", 100, 100, 10, 0)
			h.store.GridSize("t9", -100, -100, -10, -10)
		})
		h.idle()
		time.Sleep(50 * time.Millisecond)
		if n := h.fc.connCount(); n != 0 {
			t.Fatalf("non-positive box started %d connections", n)
		}
		if len(h.fc.attachList()) != 0 {
			t.Fatalf("non-positive box sent attach: %+v", h.fc.attachList())
		}
		if afValue(h.eng, func() bool { return h.store.GridTerminal("t9") != nil }) {
			t.Fatal("non-positive box created a terminal")
		}

		// 5x3 cells clamps to 20x5.
		h.gridSize("t9", 5, 3)
		req := h.waitAttachN("t9", 1)
		if req.Cols != 20 || req.Rows != 5 {
			t.Fatalf("clamped attach %+v, want 20x5", req)
		}
		if err := h.fc.replyAttach(req.Conn, 1, "t9", 20, 5); err != nil {
			t.Fatalf("reply attach: %v", err)
		}
		h.waitStore("attached 20x5", func() bool {
			return h.store.GridStatus("t9") == "attached" && afDims(h.store, "t9") == [2]int{20, 5}
		})
	})

	t.Run("existing attach", func(t *testing.T) {
		h := newAFHarness(t)
		h.show("t7")
		conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
		h.fc.wait(t, "initial focus", func() bool {
			return len(focusVals(h.fc.framesFor(conn))) == 1
		})
		base := len(resizeDims(h.fc.framesFor(conn)))
		h.do(func() {
			h.store.GridSize("t7", 0, 100, 10, 10)
			h.store.GridSize("t7", -10, 50, 10, 10)
			h.store.GridSize("t7", 100, 100, 0, 10)
		})
		time.Sleep(120 * time.Millisecond)
		h.idle()
		if got := h.dims("t7"); got != [2]int{80, 24} {
			t.Fatalf("non-positive box changed dims: %v", got)
		}
		if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != base {
			t.Fatalf("non-positive box wrote Resize: %v", rs)
		}
	})
}

func TestGridSizeHammerWithSizeControlAndData(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	conn, _ := h.attachLive("t7", 80, 24, 80, 24, 1)
	h.fc.wait(t, "initial focus", func() bool {
		return len(focusVals(h.fc.framesFor(conn))) == 1
	})

	const pushes = 120
	pusherDone := make(chan struct{})
	go func() {
		defer close(pusherDone)
		for i := 0; i < pushes; i++ {
			cols := uint16(60 + i%40)
			rows := uint16(20 + i%20)
			_ = h.fc.sendSizeControl(conn, 1, cols, rows, true)
			if i%5 == 0 {
				_ = h.fc.sendData(conn, 1, []byte(fmt.Sprintf("row-%d 中\x1b[0m\r\n", i)))
			}
		}
		_ = h.fc.sendData(conn, 1, []byte("HAMMER-END"))
	}()

	for i := 0; i < pushes; i++ {
		h.gridSize("t7", 80+i%30, 24+i%10)
	}
	<-pusherDone
	h.waitText("t7", "HAMMER-END")
	h.idle()

	// Wait for the wire to settle, then assert the final screen size is the
	// last size the core was told.
	deadline := time.Now().Add(3 * time.Second)
	lastLen := -1
	stableSince := time.Now()
	for {
		h.idle()
		frames := h.fc.framesFor(conn)
		if len(frames) != lastLen {
			lastLen = len(frames)
			stableSince = time.Now()
		}
		dims := h.dims("t7")
		rs := resizeDims(frames)
		if len(rs) > 0 && time.Since(stableSince) >= 100*time.Millisecond {
			last := rs[len(rs)-1]
			if [2]int{int(last[0]), int(last[1])} == dims {
				return
			}
		}
		if time.Now().After(deadline) {
			var last [2]uint16
			if len(rs) > 0 {
				last = rs[len(rs)-1]
			}
			t.Fatalf("timed out: screen dims %v, last core Resize %v, frames %d", dims, last, len(frames))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
