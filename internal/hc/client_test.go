package hc

// A fake herdr-core over a unix socket, for the client's tests.

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type fakeCore struct {
	t    *testing.T
	ln   net.Listener
	mu   sync.Mutex
	subs map[net.Conn]*bufio.Writer

	OnCall func(method string, params json.RawMessage, reply func(result any))
}

func startFakeCore(t *testing.T) (*fakeCore, string) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	fc := &fakeCore{t: t, ln: ln, subs: map[net.Conn]*bufio.Writer{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go fc.serve(c)
		}
	}()
	return fc, path
}

func (fc *fakeCore) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := bufio.NewWriter(c)
	fc.mu.Lock()
	fc.subs[c] = w
	fc.mu.Unlock()
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			fc.mu.Lock()
			delete(fc.subs, c)
			fc.mu.Unlock()
			return
		}
		fc.handle(c, w, trimSpace(line))
	}
}

func (fc *fakeCore) handle(c net.Conn, w *bufio.Writer, line []byte) {
	var msg struct {
		ID     int64           `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	json.Unmarshal(line, &msg)
	switch msg.Method {
	case "hello":
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": msg.ID,
			"result": map[string]any{"framed": false, "generation": 1},
		})
		w.Flush()
	case "events.subscribe":
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{},
		})
		w.Flush()
	default:
		if fc.OnCall != nil {
			fc.OnCall(msg.Method, msg.Params, func(result any) {
				json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
				w.Flush()
			})
		}
	}
}

// emit sends an event notification to every subscribed connection.
func (fc *fakeCore) emit(method string, params any) {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	fc.mu.Lock()
	defer fc.mu.Unlock()
	for _, w := range fc.subs {
		w.Write(append(b, '\n'))
		w.Flush()
	}
}

func (fc *fakeCore) stop() { fc.ln.Close() }

// --- the client's side ---

type recorder struct {
	mu        sync.Mutex
	results   map[string][]json.RawMessage
	events    []json.RawMessage
	states    []State
	callsDone chan struct{}
	n         int
}

func newRecorder() *recorder {
	return &recorder{results: map[string][]json.RawMessage{}, callsDone: make(chan struct{})}
}

func (r *recorder) client() *Client {
	return NewClient(Handler{
		Result: func(method string, result json.RawMessage, errText string) {
			r.mu.Lock()
			r.results[method] = append(r.results[method], result)
			d := r.callsDone
			want := r.n
			got := len(r.results["terminal.list"])
			r.mu.Unlock()
			if want > 0 && got >= want {
				select {
				case d <- struct{}{}:
				default:
				}
			}
		},
		Event: func(params json.RawMessage) {
			r.mu.Lock()
			r.events = append(r.events, params)
			r.mu.Unlock()
		},
		StateChanged: func(s State, why string) {
			r.mu.Lock()
			r.states = append(r.states, s)
			r.mu.Unlock()
		},
	})
}

func (r *recorder) expect() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.n
}

func (r *recorder) expectCalls(n int) {
	r.mu.Lock()
	r.n = n
	r.mu.Unlock()
}

func (r *recorder) resultOf(method string) []json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]json.RawMessage{}, r.results[method]...)
}

func (r *recorder) lastState() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.states) == 0 {
		return StateOff
	}
	return r.states[len(r.states)-1]
}

// --- tests ---

func TestClientHelloAndList(t *testing.T) {
	fc, path := startFakeCore(t)
	defer fc.stop()
	fc.OnCall = func(method string, params json.RawMessage, reply func(result any)) {
		if method == "terminal.list" {
			reply(map[string]any{"terminals": []any{
				map[string]any{
					"address": "t7", "name": "claude", "cwd": "/Users/sternelee/www/github/herdr-app",
					"state": "live", "cols": 80, "rows": 24,
					"status": map[string]any{"state": "blocked", "msg": "needs you", "kind": "permission"},
				},
			}})
		}
	}

	rec := newRecorder()
	rec.expectCalls(1)
	c := rec.client()
	if err := c.Start(path, ""); err != nil {
		t.Fatal(err)
	}
	c.Call("terminal.list", map[string]any{"all": true})
	select {
	case <-rec.callsDone:
	case <-time.After(2 * time.Second):
		t.Fatal("the reply never came")
	}

	if rec.lastState() != StateReady {
		t.Fatalf("state %v, want ready", rec.lastState())
	}
	replies := rec.resultOf("terminal.list")
	if len(replies) != 1 {
		t.Fatalf("got %d terminal.list replies, want 1", len(replies))
	}
	var list struct {
		Terminals []Terminal `json:"terminals"`
	}
	if json.Unmarshal(replies[0], &list) != nil {
		t.Fatalf("parsing %s", replies[0])
	}
	if len(list.Terminals) != 1 || list.Terminals[0].Address != "t7" {
		t.Fatalf("got %+v", list)
	}
	term := list.Terminals[0]
	if term.Word() != "blocked" || !term.Live() {
		t.Fatalf("word %q live %v", term.Word(), term.Live())
	}
	if term.DisplayName() != "claude" || term.Workspace() != "herdr-app" {
		t.Fatalf("name %q space %q", term.DisplayName(), term.Workspace())
	}
	c.Stop()
}

func TestClientEvents(t *testing.T) {
	fc, path := startFakeCore(t)
	defer fc.stop()
	rec := newRecorder()
	rec.expectCalls(0)
	c := rec.client()
	if err := c.Start(path, ""); err != nil {
		t.Fatal(err)
	}
	waitReady(t, rec)

	fc.emit("event", map[string]any{"type": "status", "address": "t7", "status": map[string]any{"state": "working"}})
	deadline := time.Now().Add(2 * time.Second)
	for {
		rec.mu.Lock()
		n := len(rec.events)
		rec.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the event never came")
		}
	}
	rec.mu.Lock()
	params := string(rec.events[0])
	rec.mu.Unlock()
	var ev map[string]any
	if json.Unmarshal([]byte(params), &ev) != nil || ev["type"] != "status" {
		t.Fatalf("event %s", params)
	}
	c.Stop()
}

func TestClientMissedRefreshes(t *testing.T) {
	fc, path := startFakeCore(t)
	defer fc.stop()
	called := make(chan struct{}, 4)
	fc.OnCall = func(method string, params json.RawMessage, reply func(result any)) {
		if method == "terminal.list" {
			reply(map[string]any{"terminals": []any{}})
			called <- struct{}{}
		}
	}
	rec := newRecorder()
	rec.expectCalls(1)
	c := rec.client()
	if err := c.Start(path, ""); err != nil {
		t.Fatal(err)
	}
	waitReady(t, rec)
	fc.emit("missed", map[string]any{})
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatal("missed did not trigger terminal.list")
	}
}

func TestStreamFrames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stream.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	jsonGot := make(chan []byte, 8)
	dataGot := make(chan []byte, 8)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		// hello reply, then frames.
		r := bufio.NewReader(c)
		line, _ := r.ReadBytes('\n')
		var msg struct {
			ID int64 `json:"id"`
		}
		json.Unmarshal(trimSpace(line), &msg)
		json.NewEncoder(c).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"framed": true}})
		// terminal.attach reply: channel 1 exists.
		writeFrame(c, 1, KindData, []byte("first paint"))
		writeFrame(c, 0, KindData, []byte("{\"jsonrpc\":\"2.0\",\"id\":9,\"result\":{}}"))
		writeFrame(c, 1, KindData, []byte("more"))
		// the client's writes: DATA from SendJSON, CREDIT at 32 KiB.
		buf := make([]byte, 9+40*1024)
		c.Read(buf)
	}()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStream(c, StreamHandler{
		OnJSON: func(line []byte) { jsonGot <- line },
		OnData: func(_ uint32, b []byte) { dataGot <- b },
	})
	// Before framing: hello as a raw line.
	s.SendJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "hello", "params": map[string]any{"framed": true}})
	s.Attach(2, "t7", 80, 24)
	select {
	case got := <-jsonGot:
		var m map[string]any
		if json.Unmarshal(got, &m) != nil {
			t.Fatalf("line %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hello never arrived")
	}
	// After framing: attach's DATA bytes (two on the channel).
	for i := 0; i < 2; i++ {
		select {
		case <-dataGot:
		case <-time.After(2 * time.Second):
			t.Fatalf("data frame %d never arrived", i)
		}
	}
	select {
	case got := <-jsonGot:
		if string(got) != `{"jsonrpc":"2.0","id":9,"result":{}}` {
			t.Fatalf("channel-0 line %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("channel-0 JSON never came")
	}
	s.Close()
}

func writeFrame(w interface{ Write([]byte) (int, error) }, ch uint32, kind byte, payload []byte) {
	h := make([]byte, 9)
	binary.LittleEndian.PutUint32(h[0:4], ch)
	h[4] = kind
	binary.LittleEndian.PutUint32(h[5:9], uint32(len(payload)))
	w.Write(h)
	w.Write(payload)
}

func waitReady(t *testing.T, rec *recorder) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if rec.lastState() == StateReady {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("state %v, want ready", rec.lastState())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
