package herd

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sternelee/herdr-go/internal/hc"

	"github.com/nsgo-dev/nsgo/core"
)

// storeFakeCore answers the store's JSON-RPC calls over a newline unix
// socket and records the methods it was asked to run.
type storeFakeCore struct {
	ln   net.Listener
	path string

	mu      sync.Mutex
	methods []string
	params  []json.RawMessage
	// hook, when set, answers a call instead of the default reply:
	// result on success, errObj as the JSON-RPC error object, or ok false
	// to fall through. It must not call back into fc.
	hook func(method string, params json.RawMessage) (result any, errObj map[string]any, ok bool)
}

func newStoreFakeCore(t *testing.T) *storeFakeCore {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hgs")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "c.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		os.RemoveAll(dir)
		t.Fatal(err)
	}
	fc := &storeFakeCore{ln: ln, path: sock}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go fc.serve(c)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		os.RemoveAll(dir)
	})
	return fc
}

func (fc *storeFakeCore) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := bufio.NewWriter(c)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		if msg.Method == "hello" || msg.Method == "events.subscribe" {
			if len(msg.ID) > 0 && string(msg.ID) != "null" {
				json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": msg.ID,
					"result": map[string]any{"framed": false, "generation": 1},
				})
				w.Flush()
			}
			continue
		}
		fc.mu.Lock()
		fc.methods = append(fc.methods, msg.Method)
		fc.params = append(fc.params, msg.Params)
		hook := fc.hook
		fc.mu.Unlock()
		if len(msg.ID) > 0 && string(msg.ID) != "null" {
			result := any(map[string]any{})
			switch msg.Method {
			case "terminal.list":
				result = map[string]any{"terminals": []any{}, "machines": []any{}}
			case "doc.get":
				result = map[string]any{"version": 0, "value": nil}
			case "doc.set":
				result = map[string]any{"version": 0}
			}
			var errObj map[string]any
			if hook != nil {
				if r, e, ok := hook(msg.Method, msg.Params); ok {
					result, errObj = r, e
				}
			}
			out := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
			if errObj != nil {
				out["error"] = errObj
			} else {
				out["result"] = result
			}
			json.NewEncoder(w).Encode(out)
			w.Flush()
		}
	}
}

// called reports the params of every call to method, optionally filtered to
// one terminal address.
func (fc *storeFakeCore) called(method, address string) []json.RawMessage {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	var out []json.RawMessage
	for i, m := range fc.methods {
		if m != method {
			continue
		}
		if address != "" {
			var p struct {
				Terminal string `json:"terminal"`
			}
			if json.Unmarshal(fc.params[i], &p) != nil || p.Terminal != address {
				continue
			}
		}
		out = append(out, fc.params[i])
	}
	return out
}

func (fc *storeFakeCore) waitFor(t *testing.T, desc string, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !pred() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// CloseTab stops the terminals no tab shows any more and leaves the ones
// another tab still shows running.
func TestCloseTabStopsUnshownTerminals(t *testing.T) {
	fc := newStoreFakeCore(t)
	t.Setenv("HERDR_NOTIFY", "off")
	clk := core.NewManualClock(time.Now())
	eng := newAFEngine(t, clk)
	var st *Store
	eng.do(func() { st = NewStore(eng.cx) })
	c := hc.NewClient(hc.Handler{})
	if err := c.Start(fc.path, ""); err != nil {
		t.Fatalf("start client: %v", err)
	}
	eng.do(func() { st.client = c })
	t.Cleanup(func() {
		eng.do(func() { c.Stop() })
	})

	eng.do(func() {
		st.Terminals.Set([]Terminal{
			{Address: "t1", State: "live", Name: "t1"},
			{Address: "t2", State: "live", Name: "t2"},
		})
		// Tab 0 shows t1 and t2; tab 1 still shows t2.
		st.Layout.OpenAddress("t1")
		st.Layout.Split("", false, "t2")
		st.Layout.NewTab()
		st.Layout.OpenAddress("t2")
		st.CloseTab(0)
	})

	fc.waitFor(t, "kill of t1", func() bool { return len(fc.called("terminal.kill", "t1")) == 1 })
	deadline := time.Now().Add(3 * time.Second)
	for len(fc.called("terminal.rm", "t1")) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("t1 was never removed")
		}
		clk.Advance(500 * time.Millisecond)
		eng.idle()
		time.Sleep(5 * time.Millisecond)
	}
	if got := fc.called("terminal.kill", "t2"); len(got) != 0 {
		t.Fatalf("t2 is still shown in tab 1 but was killed: %s", got)
	}
	if got := fc.called("terminal.rm", "t2"); len(got) != 0 {
		t.Fatalf("t2 is still shown in tab 1 but was removed: %s", got)
	}
}

func newStoreTest(t *testing.T) (*Store, *afEngine, *core.ManualClock) {
	t.Helper()
	t.Setenv("HERDR_NOTIFY", "")
	clk := core.NewManualClock(time.Now())
	eng := newAFEngine(t, clk)
	var st *Store
	eng.do(func() { st = NewStore(eng.cx) })
	return st, eng, clk
}

func liveTerm(address, word string) Terminal {
	t := Terminal{Address: address, Name: address, State: "live"}
	if word != "" {
		t.Status = &hc.Status{State: word}
	}
	return t
}

// A finished terminal stays in the snapshot so its pane keeps its last
// screen, and the working->done notification still fires.
func TestFinishedTerminalKeptButNotifies(t *testing.T) {
	st, eng, _ := newStoreTest(t)
	var got []core.Notification
	eng.do(func() {
		st.notify = func(n core.Notification) { got = append(got, n) }
		st.Layout.ApplyPreset("columns", []string{"t2", "t1"})
		st.applyTerminals([]Terminal{liveTerm("t1", "working"), liveTerm("t2", "working")}, nil)
	})

	done := Terminal{Address: "t1", Name: "t1", State: "finished", Status: &hc.Status{State: "done"}}
	eng.do(func() {
		st.applyTerminals([]Terminal{done, liveTerm("t2", "working")}, nil)
	})

	eng.do(func() {
		terms := st.Terminals.Get()
		if len(terms) != 2 {
			t.Fatalf("terminals %+v, want t1 kept with t2", terms)
		}
		found := false
		for _, term := range terms {
			if term.Address == "t1" {
				found = !term.Live()
			}
		}
		if !found {
			t.Fatalf("terminals %+v, want finished t1", terms)
		}
		if p := PaneByAddress(st.Layout.Tabs[0], "t1"); p == nil {
			t.Fatal("finished t1's pane was cleared")
		}
		if st.prevWords["t1"] != "done" {
			t.Fatalf("prevWords[t1] = %q, want done", st.prevWords["t1"])
		}
	})
	if len(got) != 1 || !strings.HasPrefix(got[0].ID, "herdrgo:t1:") {
		t.Fatalf("notifications %+v, want one for t1", got)
	}
}

// testStoreWithFakeCore connects st to a fake core over its socket.
func testStoreWithFakeCore(t *testing.T, fc *storeFakeCore) (*Store, *afEngine, *core.ManualClock) {
	t.Helper()
	t.Setenv("HERDR_NOTIFY", "off")
	clk := core.NewManualClock(time.Now())
	eng := newAFEngine(t, clk)
	var st *Store
	eng.do(func() { st = NewStore(eng.cx) })
	c := hc.NewClient(hc.Handler{})
	if err := c.Start(fc.path, ""); err != nil {
		t.Fatalf("start client: %v", err)
	}
	eng.do(func() { st.client = c })
	t.Cleanup(func() {
		eng.do(func() { c.Stop() })
	})
	return st, eng, clk
}

// waitCalled waits for method to be called on address, advancing the manual
// clock as needed so rm retries fire.
func waitCalled(t *testing.T, fc *storeFakeCore, clk *core.ManualClock, eng *afEngine, method, address string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(fc.called(method, address)) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%s was never called on %s", method, address)
		}
		clk.Advance(500 * time.Millisecond)
		eng.idle()
		time.Sleep(5 * time.Millisecond)
	}
}

// Closing a tab ends every live pane in it: grid panes are killed and
// removed, a live chat pane is left running, and a finished terminal is
// removed without a kill.
func TestCloseTabStopsAllPanesAndSkipsChatAndFinished(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, clk := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]Terminal{
			{Address: "t1", State: "live", Name: "t1"},
			{Address: "t2", State: "live", Name: "t2"},
			{Address: "t3", State: "live", Name: "t3"},
			{Address: "t4", State: "finished", Name: "t4"},
		})
		st.Layout.ApplyPreset("grid", []string{"t1", "t2", "t3", "t4"})
		if p := PaneByAddress(st.Layout.ActiveTab(), "t3"); p != nil {
			st.Layout.ToggleChat(p.ID)
		}
		st.CloseTab(0)
	})

	for _, addr := range []string{"t1", "t2"} {
		fc.waitFor(t, "kill of "+addr, func() bool { return len(fc.called("terminal.kill", addr)) == 1 })
		waitCalled(t, fc, clk, eng, "terminal.rm", addr)
		if got := len(fc.called("terminal.kill", addr)); got != 1 {
			t.Fatalf("%s killed %d times, want 1", addr, got)
		}
	}
	if got := fc.called("terminal.kill", "t3"); len(got) != 0 {
		t.Fatalf("chat pane t3 was killed: %s", got)
	}
	if got := fc.called("terminal.rm", "t3"); len(got) != 0 {
		t.Fatalf("live chat pane t3 was removed: %s", got)
	}
	if got := fc.called("terminal.kill", "t4"); len(got) != 0 {
		t.Fatalf("finished t4 was killed: %s", got)
	}
	waitCalled(t, fc, clk, eng, "terminal.rm", "t4")
}

// Closing a grid pane kills its live terminal, but closing a pane in chat
// mode does not.
func TestClosePaneSkipsChatAndStopsGrid(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, clk := testStoreWithFakeCore(t, fc)
	var pane1, pane3 string
	eng.do(func() {
		st.Terminals.Set([]Terminal{
			{Address: "t1", State: "live"},
			{Address: "t2", State: "live"},
			{Address: "t3", State: "live"},
		})
		st.Layout.ApplyPreset("grid", []string{"t1", "t2", "t3"})
		pane1 = PaneByAddress(st.Layout.ActiveTab(), "t1").ID
		p3 := PaneByAddress(st.Layout.ActiveTab(), "t3")
		pane3 = p3.ID
		st.Layout.ToggleChat(p3.ID)
		st.ClosePane(pane1)
	})
	fc.waitFor(t, "kill of t1", func() bool { return len(fc.called("terminal.kill", "t1")) == 1 })
	waitCalled(t, fc, clk, eng, "terminal.rm", "t1")
	if got := fc.called("terminal.kill", "t2"); len(got) != 0 {
		t.Fatalf("still-shown t2 was killed: %s", got)
	}
	eng.do(func() { st.ClosePane(pane3) })
	if got := fc.called("terminal.kill", "t3"); len(got) != 0 {
		t.Fatalf("chat pane t3 was killed: %s", got)
	}
	if got := fc.called("terminal.rm", "t3"); len(got) != 0 {
		t.Fatalf("live chat pane t3 was removed: %s", got)
	}
}

// Closing a finished terminal's pane removes it from the core without a
// kill.
func TestCloseFinishedPaneRemovesWithoutKill(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, clk := testStoreWithFakeCore(t, fc)
	var pane string
	eng.do(func() {
		st.Terminals.Set([]Terminal{{Address: "t1", State: "finished", Name: "t1"}})
		st.Layout.ApplyPreset("single", []string{"t1"})
		pane = st.Layout.ActiveTab().Focus
		st.ClosePane(pane)
	})
	waitCalled(t, fc, clk, eng, "terminal.rm", "t1")
	if got := fc.called("terminal.kill", "t1"); len(got) != 0 {
		t.Fatalf("finished t1 was killed: %s", got)
	}
}

// ScreenLoaded reports whether a terminal's screen has been read, so the
// chat view can wait for the first read instead of flashing "No messages
// yet." while it is on its way.
func TestScreenLoaded(t *testing.T) {
	clk := core.NewManualClock(time.Now())
	eng := newAFEngine(t, clk)
	var st *Store
	eng.do(func() { st = NewStore(eng.cx) })
	if st.ScreenLoaded("t1") {
		t.Fatal("a new store reports a screen loaded")
	}
	eng.do(func() { st.setScreen("t1", "❯ hi") })
	if !st.ScreenLoaded("t1") || st.ScreenOf("t1") != "❯ hi" {
		t.Fatalf("loaded %v, screen %q", st.ScreenLoaded("t1"), st.ScreenOf("t1"))
	}
	if st.ScreenLoaded("t2") {
		t.Fatal("another terminal's screen leaked in")
	}
}

// A pane in a split moves to a tab of its own, keeping its terminal; the
// split it left folds back to the other pane.
func TestPopPaneToNewTab(t *testing.T) {
	fc := newStoreFakeCore(t)
	t.Setenv("HERDR_NOTIFY", "off")
	clk := core.NewManualClock(time.Now())
	eng := newAFEngine(t, clk)
	var st *Store
	eng.do(func() { st = NewStore(eng.cx) })
	c := hc.NewClient(hc.Handler{})
	if err := c.Start(fc.path, ""); err != nil {
		t.Fatalf("start client: %v", err)
	}
	eng.do(func() { st.client = c })
	t.Cleanup(func() { eng.do(func() { c.Stop() }) })

	eng.do(func() {
		st.Terminals.Set([]Terminal{{Address: "t1", State: "live"}, {Address: "t2", State: "live"}})
		st.Layout.OpenAddress("t1")
		st.Layout.Split("", false, "t2")
	})
	tabsBefore := 0
	eng.do(func() { tabsBefore = len(st.Layout.Tabs) })
	var second string
	eng.do(func() {
		for _, p := range AllPanes(st.Layout.ActiveTab()) {
			if p.Address == "t2" {
				second = p.ID
			}
		}
	})
	if second == "" {
		t.Fatal("no split pane")
	}
	eng.do(func() { st.PopPaneToNewTab(second) })
	eng.do(func() {
		if len(st.Layout.Tabs) != tabsBefore+1 {
			t.Fatalf("tabs %d -> %d, want one more", tabsBefore, len(st.Layout.Tabs))
		}
		nt := st.Layout.ActiveTab()
		if len(AllPanes(nt)) != 1 || AllPanes(nt)[0].Address != "t2" {
			t.Fatalf("new tab %+v", AllPanes(nt))
		}
		prev := st.Layout.Tabs[tabsBefore-1]
		if len(AllPanes(prev)) != 1 || AllPanes(prev)[0].Address != "t1" {
			t.Fatalf("the split did not fold back to t1: %+v", AllPanes(prev))
		}
	})
}
