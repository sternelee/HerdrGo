package herd

// The client-side workspace layout: tabs, each a tree of split panes, each
// pane showing one terminal (as a grid or a transcript). The layout is
// mutated on the engine goroutine; Version bumps so the view rebuilds.

import (
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// Pane is one leaf of a tab's tree.
type Pane struct {
	ID      string
	Address string // the terminal's address; "" is an empty pane
	Chat    bool   // transcript instead of the terminal grid
}

// Node is a node of a tab's split tree: a leaf (Pane) or a split with two
// children (A and B). Vertical splits stack (split down); horizontal ones
// sit side by side (split right).
type Node struct {
	ID       string
	Pane     *Pane
	Vertical bool
	A, B     *Node
	Ratio    float32 // A's share of the space, 0..1
}

// Tab is one tab of the workspace: a tree and the pane that has focus.
type Tab struct {
	ID    string
	Title string // "" means the focused pane's name
	Root  *Node
	Focus string // focused pane's ID
	Zoom  string // pane ID shown alone, "" for the whole tree
}

// Layout is the whole workspace: the tabs and which is active.
type Layout struct {
	Tabs    []*Tab
	Active  int
	Version *core.Signal[int]

	nextID int
}

// NewLayout makes a layout with one empty tab.
func NewLayout(cx *core.Scope) *Layout {
	l := &Layout{Version: core.NewSignal(cx, 0)}
	l.Tabs = []*Tab{l.newTab()}
	l.Version.Set(1)
	return l
}

func (l *Layout) bump() {
	if l.Version != nil {
		l.Version.Update(func(n int) int { return n + 1 })
	}
}

func (l *Layout) id(prefix string) string {
	l.nextID++
	return prefix + itoa(l.nextID)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func (l *Layout) newTab() *Tab {
	t := &Tab{ID: l.id("tab")}
	p := &Pane{ID: l.id("p")}
	t.Root = &Node{ID: l.id("n"), Pane: p}
	t.Focus = p.ID
	l.Tabs = append(l.Tabs, t)
	return t
}

// ActiveTab returns the active tab, or nil.
func (l *Layout) ActiveTab() *Tab {
	if l == nil || l.Active < 0 || l.Active >= len(l.Tabs) {
		return nil
	}
	return l.Tabs[l.Active]
}

// Empty reports whether the layout has no tabs.
func (l *Layout) Empty() bool { return l == nil || len(l.Tabs) == 0 }

// FindPane finds a pane by ID in a tab.
func FindPane(t *Tab, id string) (*Node, *Pane) {
	if t == nil {
		return nil, nil
	}
	return findPane(t.Root, id)
}

func findPane(n *Node, id string) (*Node, *Pane) {
	if n == nil {
		return nil, nil
	}
	if n.Pane != nil {
		if n.Pane.ID == id {
			return n, n.Pane
		}
		return nil, nil
	}
	if node, p := findPane(n.A, id); p != nil {
		return node, p
	}
	return findPane(n.B, id)
}

// PaneByAddress finds an open pane showing address in a tab.
func PaneByAddress(t *Tab, address string) *Pane {
	if t == nil {
		return nil
	}
	return paneByAddress(t.Root, address)
}

func paneByAddress(n *Node, address string) *Pane {
	if n == nil {
		return nil
	}
	if n.Pane != nil {
		if n.Pane.Address == address {
			return n.Pane
		}
		return nil
	}
	if p := paneByAddress(n.A, address); p != nil {
		return p
	}
	return paneByAddress(n.B, address)
}

// AllPanes lists every pane of a tab in tree order.
func AllPanes(t *Tab) []*Pane {
	if t == nil {
		return nil
	}
	var out []*Pane
	walk(t.Root, func(n *Node) bool {
		if n.Pane != nil {
			out = append(out, n.Pane)
		}
		return true
	})
	return out
}

// walk visits nodes depth-first; f returns false to skip a subtree.
func walk(n *Node, f func(*Node) bool) {
	if n == nil || !f(n) {
		return
	}
	if n.Pane == nil {
		walk(n.A, f)
		walk(n.B, f)
	}
}

func (l *Layout) focus(t *Tab, paneID string) {
	t.Focus = paneID
	l.bump()
}

// --- mutations, on the engine goroutine ---

// OpenAddress shows a terminal: the focused pane if it is empty or shows
// an agent, else it focuses the pane that already has it; when the tab has
// no pane for it and the focused one is occupied, the active pane adopts
// it only when asked. Returns the pane that shows it.
func (l *Layout) OpenAddress(address string) *Pane {
	t := l.ActiveTab()
	if t == nil {
		t = l.newTab()
		l.Active = len(l.Tabs) - 1
	}
	if p := PaneByAddress(t, address); p != nil {
		t.Focus = p.ID
		if t.Zoom != "" && t.Zoom != p.ID {
			t.Zoom = ""
		}
		l.bump()
		return p
	}
	_, pane := FindPane(t, t.Focus)
	if pane == nil {
		if p := AllPanes(t); len(p) > 0 {
			pane = p[0]
			t.Focus = pane.ID
		}
	}
	if pane == nil {
		// A tab with no panes at all.
		t.Root = &Node{ID: l.id("n"), Pane: &Pane{ID: l.id("p"), Address: address}}
		t.Focus = t.Root.Pane.ID
		t.Zoom = ""
		l.bump()
		return t.Root.Pane
	}
	// Replace what the focused pane shows, unless it is empty already.
	pane.Address = address
	pane.Chat = false
	l.bump()
	return pane
}

// Split splits the focused pane (or paneID when given) and puts the next
// free terminal into the new pane, or an empty pane when none is free.
// Vertical stacks the children (split down).
func (l *Layout) Split(paneID string, vertical bool, freeAddress string) *Pane {
	t := l.ActiveTab()
	if t == nil {
		return nil
	}
	target := paneID
	if target == "" {
		target = t.Focus
	}
	node, pane := FindPane(t, target)
	if pane == nil {
		return nil
	}
	child := &Pane{ID: l.id("p"), Address: freeAddress}
	leaf := &Node{ID: l.id("n"), Pane: child}
	// Replace the leaf with a split whose A is the old leaf.
	split := &Node{ID: l.id("n"), Vertical: vertical, Ratio: 0.5, A: node, B: leaf}
	if t.Root == node {
		t.Root = split
	} else {
		replaceNode(t.Root, node, split)
	}
	t.Focus = child.ID
	if t.Zoom == pane.ID {
		t.Zoom = ""
	}
	l.bump()
	return child
}

func replaceNode(root, old, repl *Node) bool {
	if root == old {
		// Caller handles the root case by rebuilding the tree.
		return false
	}
	if root == nil {
		return false
	}
	if root.A == old {
		root.A = repl
		return true
	}
	if root.B == old {
		root.B = repl
		return true
	}
	return replaceNode(root.A, old, repl) || replaceNode(root.B, old, repl)
}

// ClosePane closes a pane and folds its parent split; closing the last
// pane closes the tab.
func (l *Layout) ClosePane(paneID string) {
	t := l.ActiveTab()
	if t == nil {
		return
	}
	panes := AllPanes(t)
	if len(panes) == 1 {
		l.CloseTab(l.Active)
		return
	}
	if !removeLeaf(t, paneID) {
		return
	}
	if _, p := FindPane(t, t.Focus); p == nil {
		if rest := AllPanes(t); len(rest) > 0 {
			t.Focus = rest[0].ID
		}
	}
	if t.Zoom == paneID {
		t.Zoom = ""
	}
	l.bump()
}

func removeLeaf(t *Tab, paneID string) bool {
	if _, p := FindPane(t, paneID); p == nil {
		return false
	}
	// Fold: a split whose child is the pane returns its other child.
	var fold func(n *Node) *Node
	fold = func(n *Node) *Node {
		if n == nil || n.Pane != nil {
			return n
		}
		if n.A != nil && n.A.Pane != nil && n.A.Pane.ID == paneID {
			return n.B
		}
		if n.B != nil && n.B.Pane != nil && n.B.Pane.ID == paneID {
			return n.A
		}
		n.A = fold(n.A)
		n.B = fold(n.B)
		return n
	}
	t.Root = fold(t.Root)
	return true
}

// CloseTab closes tab i; closing the last tab leaves the workspace empty
// and OpenAddress opens a fresh one.
func (l *Layout) CloseTab(i int) {
	if i < 0 || i >= len(l.Tabs) {
		return
	}
	l.Tabs = append(l.Tabs[:i], l.Tabs[i+1:]...)
	if l.Active >= len(l.Tabs) {
		l.Active = len(l.Tabs) - 1
	}
	if l.Active < 0 {
		l.Active = 0
	}
	l.bump()
}

// NewTab opens a tab and returns it.
func (l *Layout) NewTab() *Tab {
	t := l.newTab()
	l.Active = len(l.Tabs) - 1
	l.bump()
	return t
}

// SetActive switches to tab i.
func (l *Layout) SetActive(i int) {
	if i < 0 || i >= len(l.Tabs) {
		return
	}
	l.Active = i
	l.bump()
}

// FocusPane gives a pane the focus.
func (l *Layout) FocusPane(paneID string) {
	t := l.ActiveTab()
	if t == nil {
		return
	}
	if _, p := FindPane(t, paneID); p == nil {
		return
	}
	t.Focus = paneID
	l.bump()
}

// ToggleZoom shows the pane alone or the whole tree.
func (l *Layout) ToggleZoom(paneID string) {
	t := l.ActiveTab()
	if t == nil {
		return
	}
	if paneID == "" {
		paneID = t.Focus
	}
	if t.Zoom == paneID {
		t.Zoom = ""
	} else {
		if _, p := FindPane(t, paneID); p == nil {
			return
		}
		t.Zoom = paneID
		t.Focus = paneID
	}
	l.bump()
}

// SetRatio sets a split's ratio.
func (l *Layout) SetRatio(nodeID string, ratio float32) {
	t := l.ActiveTab()
	if t == nil {
		return
	}
	var found *Node
	walk(t.Root, func(n *Node) bool {
		if n.ID == nodeID && n.Pane == nil {
			found = n
			return false
		}
		return true
	})
	if found == nil {
		return
	}
	found.Ratio = float32(math.Min(math.Max(float64(ratio), 0.08), 0.92))
	l.bump()
}

// RenameTab names a tab; empty returns to the focused pane's name.
func (l *Layout) RenameTab(i int, title string) {
	if i < 0 || i >= len(l.Tabs) {
		return
	}
	l.Tabs[i].Title = strings.TrimSpace(title)
	l.bump()
}

// ToggleChat flips a pane between the transcript and the terminal grid.
func (l *Layout) ToggleChat(paneID string) {
	t := l.ActiveTab()
	if t == nil {
		return
	}
	if paneID == "" {
		paneID = t.Focus
	}
	_, p := FindPane(t, paneID)
	if p == nil {
		return
	}
	p.Chat = !p.Chat
	l.bump()
}

// FocusedPane returns the active tab's focused pane.
func (l *Layout) FocusedPane() (*Tab, *Pane) {
	t := l.ActiveTab()
	if t == nil {
		return nil, nil
	}
	_, p := FindPane(t, t.Focus)
	return t, p
}

// PruneAddress drops panes whose terminal is gone (not in known).
func (l *Layout) PruneAddress(known map[string]bool) {
	changed := false
	for _, t := range l.Tabs {
		for _, p := range AllPanes(t) {
			if p.Address != "" && !known[p.Address] {
				p.Address = ""
				changed = true
			}
		}
	}
	if changed {
		l.bump()
	}
}
