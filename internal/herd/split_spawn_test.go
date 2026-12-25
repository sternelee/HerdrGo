package herd

import (
	"testing"

	"sternelee/herdr-go/internal/hc"
)

// A split with no free terminal starts a shell in the new pane, in the
// folder the split pane ran in — it is not left showing "Attaching…".
func TestSplitStartsAShell(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]hc.Terminal{{Address: "t1", State: "live", Cwd: "/work/proj"}})
		st.Layout.ApplyPreset("single", []string{"t1"})
	})
	eng.do(func() { st.SplitPane(st.Layout.ActiveTab().Focus, false) })
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	calls := fc.called("terminal.run", "")
	if len(calls) != 1 {
		t.Fatalf("terminal.run called %d times, want 1", len(calls))
	}
	p := decodeParams(t, calls[0])
	if got, _ := p["cwd"].(string); got != "/work/proj" {
		t.Fatalf("terminal.run cwd = %q, want the split pane's folder /work/proj", got)
	}
	labels, _ := p["labels"].(map[string]any)
	launch, _ := labels[labelHerdrLaunch].(string)
	if launch == "" {
		t.Fatalf("terminal.run labels = %v, want herdr.launch", labels)
	}
	eng.do(func() {
		if _, pane := FindPane(st.Layout.ActiveTab(), launch); pane == nil {
			t.Fatalf("no pane %q for the launch", launch)
		}
		if p := PaneByAddress(st.Layout.ActiveTab(), "t1"); p == nil {
			t.Fatal("the split pane lost its terminal")
		}
	})
}

// A split takes a terminal no pane shows instead of starting another.
func TestSplitTakesAFreeTerminal(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]hc.Terminal{
			{Address: "t1", State: "live", Cwd: "/work/proj"},
			{Address: "t2", State: "live", Cwd: "/work/other"},
		})
		st.Layout.ApplyPreset("single", []string{"t1"})
	})
	eng.do(func() { st.SplitPane(st.Layout.ActiveTab().Focus, false) })
	eng.idle()
	if got := fc.called("terminal.run", ""); len(got) != 0 {
		t.Fatalf("terminal.run called with a free terminal available: %s", got)
	}
	eng.do(func() {
		if p := PaneByAddress(st.Layout.ActiveTab(), "t2"); p == nil {
			t.Fatal("the free terminal t2 was not taken")
		}
	})
}

// A finished terminal is not a free one: split starts a shell instead of
// binding a dead address that would sit on "Attaching…".
func TestSplitSkipsFinishedTerminals(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]hc.Terminal{
			{Address: "t1", State: "live", Cwd: "/work/proj"},
			{Address: "dead", State: "finished", Cwd: "/work/old"},
		})
		st.Layout.ApplyPreset("single", []string{"t1"})
	})
	eng.do(func() { st.SplitPane(st.Layout.ActiveTab().Focus, false) })
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	eng.do(func() {
		if p := PaneByAddress(st.Layout.ActiveTab(), "dead"); p != nil {
			t.Fatal("the split bound a finished terminal")
		}
	})
}

// Two splits started one after the other bind each terminal to the pane
// its herdr.launch label names, not to whichever pane was last pending.
func TestBindLaunchByLabel(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Layout.Tabs = []*Tab{{
			ID: "tabA", Focus: "pA",
			Root: &Node{ID: "n1", A: &Node{ID: "n2", Pane: &Pane{ID: "pA"}}, B: &Node{ID: "n3", Pane: &Pane{ID: "pB"}}},
		}}
		st.Layout.Active = 0
		st.Terminals.Set([]hc.Terminal{
			{Address: "t2", State: "live", Labels: []hc.Label{{Key: labelHerdrLaunch, Value: "pB"}}},
			{Address: "t3", State: "live", Labels: []hc.Label{{Key: labelHerdrLaunch, Value: "pA"}}},
		})
	})
	eng.do(func() {
		if !st.bindLaunch("t2") || !st.bindLaunch("t3") {
			t.Fatal("bindLaunch did not bind")
		}
	})
	eng.do(func() {
		tab := st.Layout.ActiveTab()
		if p := PaneByAddress(tab, "t2"); p == nil || p.ID != "pB" {
			t.Fatalf("t2 (launch pB) landed in %+v, want pB", p)
		}
		if p := PaneByAddress(tab, "t3"); p == nil || p.ID != "pA" {
			t.Fatalf("t3 (launch pA) landed in %+v, want pA", p)
		}
	})
}
