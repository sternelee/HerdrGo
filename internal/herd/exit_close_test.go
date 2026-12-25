package herd

import "testing"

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
