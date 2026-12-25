package herd

import (
	"encoding/json"
	"testing"
	"time"
)

// Typing exit in a shell ends its program on its own (reason "exited"):
// the pane closes and a tab left with no pane closes with it.
func TestExitClosesItsTab(t *testing.T) {
	st, eng, _ := newStoreTest(t)
	eng.do(func() {
		st.applyTerminals([]Terminal{liveTerm("t1", "")}, nil)
		st.Layout.ApplyPreset("single", []string{"t1"})
	})
	eng.do(func() {
		st.applyTerminals([]Terminal{{Address: "t1", Name: "t1", State: "finished", Reason: "exited"}}, nil)
	})
	eng.do(func() {
		if len(st.Layout.Tabs) != 0 {
			t.Fatalf("tab still open after its shell exited: %+v", st.Layout.Tabs)
		}
	})
}

// A split loses only the pane whose shell exited; the other stays.
func TestExitClosesOnlyItsPane(t *testing.T) {
	st, eng, _ := newStoreTest(t)
	eng.do(func() {
		st.applyTerminals([]Terminal{liveTerm("t1", "working"), liveTerm("t2", "working")}, nil)
		st.Layout.ApplyPreset("columns", []string{"t1", "t2"})
	})
	eng.do(func() {
		st.applyTerminals([]Terminal{
			{Address: "t1", Name: "t1", State: "finished", Reason: "exited"},
			liveTerm("t2", "working"),
		}, nil)
	})
	eng.do(func() {
		if len(st.Layout.Tabs) != 1 {
			t.Fatalf("tabs = %d, want 1", len(st.Layout.Tabs))
		}
		if p := PaneByAddress(st.Layout.Tabs[0], "t1"); p != nil {
			t.Fatal("exited t1's pane is still open")
		}
		if p := PaneByAddress(st.Layout.Tabs[0], "t2"); p == nil {
			t.Fatal("t2's pane was closed with t1")
		}
	})
}

// The core's raw finished event names the terminal as a string and carries
// only a patch in data. onEvent must parse it and request a terminal.list
// refresh (not corrupt the store with the patch), and the refreshed list
// then closes the exited terminal's tab.
func TestFinishedEventRefreshesAndClosesTab(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, clk := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.applyTerminals([]Terminal{liveTerm("t1", "")}, nil)
		st.Layout.ApplyPreset("single", []string{"t1"})
		st.pollMu.Lock()
		st.polling = "t1"
		st.pollMu.Unlock()
	})
	raw := json.RawMessage(`{"type":"finished","terminal":"t1","seq":3117,"data":{"exit_code":0,"finished_ms":123,"reason":"exited","signal":null}}`)
	eng.do(func() { st.onEvent(raw) })
	fc.waitFor(t, "terminal.list refresh after finished event", func() bool {
		return len(fc.called("terminal.list", "")) >= 1
	})
	eng.idle()
	eng.do(func() {
		// The patch has no address/state: it must not have replaced the record.
		terms := st.Terminals.Get()
		if len(terms) != 1 || terms[0].Address != "t1" || terms[0].State != "live" {
			t.Fatalf("terminals after event patch = %+v, want live t1 intact", terms)
		}
		st.applyTerminals([]Terminal{{Address: "t1", Name: "t1", State: "finished", Reason: "exited"}}, nil)
		if len(st.Layout.Tabs) != 0 {
			t.Fatalf("tab still open after finished refresh: %+v", st.Layout.Tabs)
		}
	})
	waitCalled(t, fc, clk, eng, "terminal.rm", "t1")
	if got := fc.called("terminal.kill", "t1"); len(got) != 0 {
		t.Fatalf("exited t1 was killed: %s", got)
	}
}

// A terminal that was live and disappears from terminal.list entirely
// (removed by another client) closes its pane and tab, without a kill.
func TestVanishedTerminalClosesItsTab(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, clk := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.applyTerminals([]Terminal{liveTerm("t1", "")}, nil)
		st.Layout.ApplyPreset("single", []string{"t1"})
	})
	eng.do(func() {
		st.applyTerminals([]Terminal{}, nil)
	})
	eng.do(func() {
		if len(st.Layout.Tabs) != 0 {
			t.Fatalf("tab still open after its terminal vanished: %+v", st.Layout.Tabs)
		}
	})
	waitCalled(t, fc, clk, eng, "terminal.rm", "t1")
	if got := len(fc.called("terminal.rm", "t1")); got != 1 {
		t.Fatalf("terminal.rm called %d times, want 1", got)
	}
	if got := fc.called("terminal.kill", "t1"); len(got) != 0 {
		t.Fatalf("vanished t1 was killed: %s", got)
	}
}

// Replaying the same finished event with a list refresh in between must not
// remove the terminal twice.
func TestFinishedEventReplayIsIdempotent(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, clk := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.applyTerminals([]Terminal{liveTerm("t1", "")}, nil)
		st.Layout.ApplyPreset("single", []string{"t1"})
	})
	raw := json.RawMessage(`{"type":"finished","terminal":"t1","seq":3117,"data":{"exit_code":0,"finished_ms":123,"reason":"exited","signal":null}}`)
	finished := []Terminal{{Address: "t1", Name: "t1", State: "finished", Reason: "exited"}}
	eng.do(func() { st.onEvent(raw) })
	fc.waitFor(t, "first terminal.list refresh", func() bool {
		return len(fc.called("terminal.list", "")) >= 1
	})
	eng.do(func() { st.applyTerminals(finished, nil) })
	waitCalled(t, fc, clk, eng, "terminal.rm", "t1")
	eng.do(func() { st.onEvent(raw) })
	fc.waitFor(t, "second terminal.list refresh", func() bool {
		return len(fc.called("terminal.list", "")) >= 2
	})
	eng.do(func() { st.applyTerminals(finished, nil) })
	eng.idle()
	clk.Advance(500 * time.Millisecond)
	eng.idle()
	if got := len(fc.called("terminal.rm", "t1")); got != 1 {
		t.Fatalf("terminal.rm called %d times after replay, want 1", got)
	}
	if got := len(fc.called("terminal.kill", "t1")); got != 0 {
		t.Fatalf("replayed finished t1 was killed: %d kills", got)
	}
}
