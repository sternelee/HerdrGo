package herd

import "testing"

func newTestLayout() *Layout {
	l := &Layout{}
	l.Tabs = []*Tab{l.newTab()}
	l.Active = 0
	return l
}

func TestLayoutOpenAndReplace(t *testing.T) {
	l := newTestLayout()
	p := l.OpenAddress("t1")
	if p.Address != "t1" || l.ActiveTab().Focus != p.ID {
		t.Fatalf("open: %+v", p)
	}
	// Opening the same address focuses it instead of duplicating.
	if got := l.OpenAddress("t1"); got.ID != p.ID {
		t.Fatalf("reopen made a new pane")
	}
	if n := len(AllPanes(l.ActiveTab())); n != 1 {
		t.Fatalf("%d panes, want 1", n)
	}
	// A second agent replaces what the focused pane shows.
	l.OpenAddress("t2")
	if n := len(AllPanes(l.ActiveTab())); n != 1 {
		t.Fatalf("%d panes after replace, want 1", n)
	}
	if got := AllPanes(l.ActiveTab())[0].Address; got != "t2" {
		t.Fatalf("address %q, want t2", got)
	}
}

func TestLayoutSplitFocusClose(t *testing.T) {
	l := newTestLayout()
	first := l.OpenAddress("t1")
	second := l.Split("", false, "t2")
	if second == nil || second.Address != "t2" {
		t.Fatalf("split pane %+v", second)
	}
	if l.ActiveTab().Focus != second.ID {
		t.Fatal("the new pane should have focus")
	}
	root := l.ActiveTab().Root
	if root.Pane != nil || root.Vertical || root.Ratio != 0.5 {
		t.Fatalf("root split %+v", root)
	}
	if a := AllPanes(l.ActiveTab()); len(a) != 2 {
		t.Fatalf("%d panes, want 2", len(a))
	}
	// Split down nests a vertical split under the new focused pane.
	third := l.Split("", true, "t3")
	if third == nil || third.Address != "t3" {
		t.Fatalf("split down %+v", third)
	}
	if n := len(AllPanes(l.ActiveTab())); n != 3 {
		t.Fatalf("%d panes, want 3", n)
	}
	// Closing the focused pane folds its split; focus moves to a survivor.
	l.ClosePane(third.ID)
	if n := len(AllPanes(l.ActiveTab())); n != 2 {
		t.Fatalf("%d panes after close, want 2", n)
	}
	if _, p := FindPane(l.ActiveTab(), l.ActiveTab().Focus); p == nil {
		t.Fatal("focus dangles after close")
	}
	// Closing all panes closes the tab, then the workspace is empty.
	l.ClosePane(second.ID)
	l.ClosePane(first.ID)
	if !l.Empty() {
		t.Fatalf("tabs left: %d", len(l.Tabs))
	}
}

func TestLayoutTabsZoomRatioChat(t *testing.T) {
	l := newTestLayout()
	p1 := l.OpenAddress("t1")
	l.NewTab()
	if len(l.Tabs) != 2 || l.Active != 1 {
		t.Fatalf("new tab state %d/%d", len(l.Tabs), l.Active)
	}
	p2 := l.OpenAddress("t2")
	l.SetActive(0)
	if _, p := FindPane(l.ActiveTab(), l.ActiveTab().Focus); p == nil || p.Address != p1.Address {
		t.Fatalf("tab 0 pane %+v", p)
	}
	_ = p2
	l.ToggleZoom(p1.ID)
	if l.ActiveTab().Zoom != p1.ID {
		t.Fatalf("zoom %q", l.ActiveTab().Zoom)
	}
	l.ToggleZoom(p1.ID)
	if l.ActiveTab().Zoom != "" {
		t.Fatal("zoom did not clear")
	}
	// Ratio clamps.
	l.Split("", false, "t9")
	node := l.ActiveTab().Root
	l.SetRatio(node.ID, 0.01)
	if got := l.ActiveTab().Root.Ratio; got < 0.08 || got > 0.92 {
		t.Fatalf("ratio %v not clamped", got)
	}
	// Chat flips on the pane.
	l.ToggleChat(p1.ID)
	if _, p := FindPane(l.ActiveTab(), p1.ID); !p.Chat {
		t.Fatal("chat did not toggle")
	}
	// Rename and prune.
	l.RenameTab(0, "work")
	if l.Tabs[0].Title != "work" {
		t.Fatalf("title %q", l.Tabs[0].Title)
	}
	l.PruneAddress(map[string]bool{"t9": true})
	if _, p := FindPane(l.ActiveTab(), p1.ID); p.Address != "" {
		t.Fatalf("prune left %q", p.Address)
	}
	l.CloseTab(0)
	if len(l.Tabs) != 1 {
		t.Fatalf("close tab left %d", len(l.Tabs))
	}
}

func TestLayoutFocusDirection(t *testing.T) {
	l := newTestLayout()
	left := l.OpenAddress("t1")
	right := l.Split("", false, "t2")
	// Focus is on right; left of it is t1.
	if !l.FocusDirection("left") {
		t.Fatal("focus left did not move")
	}
	if _, p := FindPane(l.ActiveTab(), l.ActiveTab().Focus); p.ID != left.ID {
		t.Fatalf("focus %q, want left", p.ID)
	}
	if !l.FocusDirection("right") {
		t.Fatal("focus right did not move")
	}
	if l.ActiveTab().Focus != right.ID {
		t.Fatalf("focus %q, want right", l.ActiveTab().Focus)
	}
	// No pane further right: no move.
	if l.FocusDirection("right") {
		t.Fatal("focus right should not move past the edge")
	}
	// Split down: up/down walk the vertical split.
	down := l.Split("", true, "t3")
	if !l.FocusDirection("up") {
		t.Fatal("focus up did not move")
	}
	if l.ActiveTab().Focus != right.ID {
		t.Fatalf("focus up = %q, want %q", l.ActiveTab().Focus, right.ID)
	}
	if !l.FocusDirection("down") {
		t.Fatal("focus down did not move")
	}
	if l.ActiveTab().Focus != down.ID {
		t.Fatalf("focus down = %q, want %q", l.ActiveTab().Focus, down.ID)
	}
	_ = left
}

func TestLayoutMoveTab(t *testing.T) {
	l := newTestLayout()
	l.OpenAddress("t1")
	l.NewTab()
	l.OpenAddress("t2")
	l.MoveTab(1, -1)
	if l.Tabs[0].Root.Pane.Address != "t2" || l.Tabs[1].Root.Pane.Address != "t1" {
		t.Fatalf("order after move: %q, %q", l.Tabs[0].Root.Pane.Address, l.Tabs[1].Root.Pane.Address)
	}
	// The active tab stays the moved one.
	if l.ActiveTab().Root.Pane.Address != "t2" {
		t.Fatal("active tab did not follow the move")
	}
}
