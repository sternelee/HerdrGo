package herd

import (
	"testing"

	"sternelee/herdr-go/internal/hc"
)

// Select focuses a tab already showing the terminal instead of stamping the
// address into the focused pane, which showed one terminal in two tabs.
func TestSelectFocusesExistingTab(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Layout.Tabs = []*Tab{
			{ID: "tabA", Root: &Node{ID: "n1", Pane: &Pane{ID: "p1", Address: "t1"}}, Focus: "p1"},
			{ID: "tabB", Root: &Node{ID: "n2", Pane: &Pane{ID: "p2", Address: "t2"}}, Focus: "p2"},
		}
		st.Layout.Active = 1
	})
	for i := 0; i < 3; i++ {
		// Switch away between selections so each Select has to find t1 again.
		eng.do(func() { st.Layout.Active = 1 })
		eng.do(func() { st.Select("t1") })
		eng.idle()
		if len(st.Layout.Tabs) != 2 {
			t.Fatalf("Select %d added a tab: %d tabs", i+1, len(st.Layout.Tabs))
		}
		if st.Layout.Active != 0 {
			t.Fatalf("Select %d: Active = %d, want 0 (the tab showing t1)", i+1, st.Layout.Active)
		}
		hits := 0
		for _, tab := range st.Layout.Tabs {
			if PaneByAddress(tab, "t1") != nil {
				hits++
			}
		}
		if hits != 1 {
			t.Fatalf("Select %d: t1 shown in %d tabs, want 1", i+1, hits)
		}
		if got := st.Layout.Tabs[1].Root.Pane.Address; got != "t2" {
			t.Fatalf("Select %d: tabB now shows %q, want t2 (untouched)", i+1, got)
		}
	}
}

// A tab showing a terminal another space owns is not written into ours.
func TestOwnSpaceSkipsForeignTab(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	foreign := []hc.Label{{Key: labelHerdrSpace, Value: "sp9879b8e222a0e6d770a048992bf199d6"}}
	eng.do(func() {
		st.listsLoaded = true
		st.Layout.Tabs = []*Tab{
			{ID: "tabA", Root: &Node{ID: "n1", Pane: &Pane{ID: "p1", Address: "t1"}}, Focus: "p1"},
		}
		st.Terminals.Set([]Terminal{{Address: "t1", State: "live", Labels: foreign}})
	})
	var got docSpace
	eng.do(func() { got = st.ownSpace() })
	if len(got.Tabs) != 0 {
		t.Fatalf("ownSpace wrote a foreign-owned terminal: %+v", got.Tabs)
	}
	// Our own terminal is still written.
	eng.do(func() {
		st.Terminals.Set([]Terminal{{Address: "t1", State: "live", Labels: []hc.Label{{Key: labelHerdrSpace, Value: HerdrSpaceID}}}})
		got = st.ownSpace()
	})
	if len(got.Tabs) != 1 {
		t.Fatalf("ownSpace dropped our own tab: %+v", got.Tabs)
	}
}
