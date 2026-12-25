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
