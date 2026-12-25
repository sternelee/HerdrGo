package herd

import (
	"testing"

	"sternelee/herdr-go/internal/hc"
)

// A split with a finished terminal in the list must not bind that dead
// address: it starts a shell instead, and the new terminal lands in the
// new pane.
func TestSplitIgnoresFinishedTerminal(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.listsLoaded = true
		st.Terminals.Set([]hc.Terminal{
			{Address: "t1", State: "live", Cwd: "/work/proj"},
			{Address: "t2", State: "finished", Cwd: "/work/old"},
		})
		st.Layout.ApplyPreset("single", []string{"t1"})
		st.SplitPane(st.Layout.ActiveTab().Focus, false)
	})
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	calls := fc.called("terminal.run", "")
	if len(calls) != 1 {
		t.Fatalf("terminal.run called %d times, want 1", len(calls))
	}
	p := decodeParams(t, calls[0])
	labels, _ := p["labels"].(map[string]any)
	launch, _ := labels[labelHerdrLaunch].(string)
	if launch == "" {
		t.Fatalf("terminal.run labels = %v, want herdr.launch", labels)
	}
	eng.do(func() {
		tab := st.Layout.ActiveTab()
		if p := PaneByAddress(tab, "t2"); p != nil {
			t.Fatalf("split bound the finished terminal t2: %+v", p)
		}
		_, pane := FindPane(tab, launch)
		if pane == nil {
			t.Fatalf("new pane %q is missing", launch)
		}
		if pane.Address != "" {
			t.Fatalf("new pane already shows %q before its shell appeared", pane.Address)
		}
		// The shell's terminal arrives in the next list refresh.
		st.applyTerminals([]hc.Terminal{
			{Address: "t1", State: "live", Cwd: "/work/proj"},
			{Address: "t2", State: "finished", Cwd: "/work/old"},
			{Address: "t3", State: "live", Cwd: "/work/proj", Labels: []hc.Label{
				{Key: labelHerdrLaunch, Value: launch},
			}},
		}, nil)
		if p := PaneByAddress(tab, "t3"); p == nil || p.ID != launch {
			t.Fatalf("new terminal t3 landed in %+v, want pane %s", p, launch)
		}
	})
	if got := len(fc.called("terminal.run", "")); got != 1 {
		t.Fatalf("terminal.run called %d times, want exactly 1", got)
	}
}

// Two splits started back to back each bind their own shell to the pane
// named by that shell's herdr.launch label, even when the shells arrive one
// at a time and out of pane order.
func TestTwoSplitsBindOwnLaunches(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.listsLoaded = true
		st.Terminals.Set([]hc.Terminal{{Address: "t1", State: "live", Cwd: "/work/proj"}})
		st.Layout.ApplyPreset("single", []string{"t1"})
		st.SplitPane(st.Layout.ActiveTab().Focus, false)
		st.SplitPane(st.Layout.ActiveTab().Focus, false)
	})
	fc.waitFor(t, "two terminal.run calls", func() bool { return len(fc.called("terminal.run", "")) == 2 })
	calls := fc.called("terminal.run", "")
	launches := make([]string, 0, len(calls))
	for _, raw := range calls {
		p := decodeParams(t, raw)
		labels, _ := p["labels"].(map[string]any)
		launch, _ := labels[labelHerdrLaunch].(string)
		if launch == "" {
			t.Fatalf("terminal.run labels = %v, want herdr.launch", labels)
		}
		launches = append(launches, launch)
	}
	if len(launches) != 2 || launches[0] == launches[1] {
		t.Fatalf("launch panes = %v, want two distinct panes", launches)
	}
	p1, p2 := launches[0], launches[1]
	eng.do(func() {
		tab := st.Layout.ActiveTab()
		for _, id := range []string{p1, p2} {
			if _, pane := FindPane(tab, id); pane == nil {
				t.Fatalf("pane %q is missing after two splits", id)
			}
		}
		// The first shell to appear belongs to the first pane (p1), while
		// the most recent pending launch is p2: binding by order would put
		// it in the wrong pane.
		st.applyTerminals([]hc.Terminal{
			{Address: "t1", State: "live", Cwd: "/work/proj"},
			{Address: "t3", State: "live", Cwd: "/work/proj", Labels: []hc.Label{
				{Key: labelHerdrLaunch, Value: p1},
			}},
		}, nil)
		if p := PaneByAddress(tab, "t3"); p == nil || p.ID != p1 {
			t.Fatalf("t3 (launch %s) landed in %+v, want pane %s", p1, p, p1)
		}
		if _, pane := FindPane(tab, p2); pane == nil || pane.Address != "" {
			t.Fatalf("pane %s should still be empty, got %+v", p2, pane)
		}
		// The second shell arrives later and takes p2.
		st.applyTerminals([]hc.Terminal{
			{Address: "t1", State: "live", Cwd: "/work/proj"},
			{Address: "t3", State: "live", Cwd: "/work/proj", Labels: []hc.Label{
				{Key: labelHerdrLaunch, Value: p1},
			}},
			{Address: "t4", State: "live", Cwd: "/work/proj", Labels: []hc.Label{
				{Key: labelHerdrLaunch, Value: p2},
			}},
		}, nil)
		if p := PaneByAddress(tab, "t4"); p == nil || p.ID != p2 {
			t.Fatalf("t4 (launch %s) landed in %+v, want pane %s", p2, p, p2)
		}
		shown := 0
		for _, id := range []string{p1, p2} {
			if _, pane := FindPane(tab, id); pane != nil && pane.Address != "" {
				shown++
			}
		}
		if shown != 2 {
			t.Fatalf("only %d of 2 split panes got a terminal", shown)
		}
	})
	if got := len(fc.called("terminal.run", "")); got != 2 {
		t.Fatalf("terminal.run called %d times, want exactly 2", got)
	}
}
