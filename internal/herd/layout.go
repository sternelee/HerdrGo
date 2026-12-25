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
	ID      string
	Title   string // "" means the focused pane's name
	SpaceID string // doc space; "" or SpaceID is this app's own space
	Root    *Node
	Focus   string // focused pane's ID
	Zoom    string // pane ID shown alone, "" for the whole tree

	fromDoc bool // adopted from the shared document, not saved locally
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

// FindAddress finds the tab and pane already showing address, if any.
func (l *Layout) FindAddress(address string) (int, *Pane) {
	if l == nil || address == "" {
		return -1, nil
	}
	for i, t := range l.Tabs {
		if p := PaneByAddress(t, address); p != nil {
			return i, p
		}
	}
	return -1, nil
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

// MoveTab moves tab i by delta (-1 left, +1 right), keeping the active tab
// active.
func (l *Layout) MoveTab(i, delta int) {
	j := i + delta
	if i < 0 || i >= len(l.Tabs) || j < 0 || j >= len(l.Tabs) {
		return
	}
	active := l.ActiveTab()
	l.Tabs[i], l.Tabs[j] = l.Tabs[j], l.Tabs[i]
	for idx, t := range l.Tabs {
		if t == active {
			l.Active = idx
			break
		}
	}
	l.bump()
}

// rect is a pane's normalized box in its tab (0..1 on both axes).
type rect struct{ x, y, w, h float32 }

func (r rect) cx() float32 { return r.x + r.w/2 }
func (r rect) cy() float32 { return r.y + r.h/2 }

// paneRects lays the tree out in unit space, the way the view does.
func (l *Layout) paneRects(t *Tab) map[string]rect {
	out := map[string]rect{}
	var walkRect func(n *Node, r rect)
	walkRect = func(n *Node, r rect) {
		if n == nil {
			return
		}
		if n.Pane != nil {
			out[n.Pane.ID] = r
			return
		}
		ratio := n.Ratio
		if ratio <= 0 || ratio >= 1 {
			ratio = 0.5
		}
		if n.Vertical {
			walkRect(n.A, rect{r.x, r.y, r.w, r.h * ratio})
			walkRect(n.B, rect{r.x, r.y + r.h*ratio, r.w, r.h * (1 - ratio)})
		} else {
			walkRect(n.A, rect{r.x, r.y, r.w * ratio, r.h})
			walkRect(n.B, rect{r.x + r.w*ratio, r.y, r.w * (1 - ratio), r.h})
		}
	}
	if t != nil && t.Root != nil {
		walkRect(t.Root, rect{0, 0, 1, 1})
	}
	return out
}

// FocusDirection moves the focus to the nearest pane in dir ("left",
// "right", "up", "down"). Returns true when it moved.
func (l *Layout) FocusDirection(dir string) bool {
	t := l.ActiveTab()
	if t == nil || t.Zoom != "" {
		return false
	}
	rects := l.paneRects(t)
	cur, ok := rects[t.Focus]
	if !ok {
		return false
	}
	best := ""
	bestScore := float32(1e9)
	for id, r := range rects {
		if id == t.Focus {
			continue
		}
		var away, ortho float32
		switch dir {
		case "left":
			if !(r.cx() < cur.cx()-0.001) {
				continue
			}
			away, ortho = cur.cx()-r.cx(), absF(r.cy()-cur.cy())
		case "right":
			if !(r.cx() > cur.cx()+0.001) {
				continue
			}
			away, ortho = r.cx()-cur.cx(), absF(r.cy()-cur.cy())
		case "up":
			if !(r.cy() < cur.cy()-0.001) {
				continue
			}
			away, ortho = cur.cy()-r.cy(), absF(r.cx()-cur.cx())
		case "down":
			if !(r.cy() > cur.cy()+0.001) {
				continue
			}
			away, ortho = r.cy()-cur.cy(), absF(r.cx()-cur.cx())
		default:
			continue
		}
		score := away + 2*ortho
		if score < bestScore {
			bestScore = score
			best = id
		}
	}
	if best == "" {
		return false
	}
	t.Focus = best
	l.bump()
	return true
}

func absF(f float32) float32 {
	if f < 0 {
		return -f
	}
	return f
}

// Restore replaces the workspace with saved tabs (see persist.go).
func (l *Layout) Restore(tabs []*Tab, active int) {
	if len(tabs) == 0 {
		return
	}
	l.Tabs = tabs
	if active >= 0 && active < len(tabs) {
		l.Active = active
	} else {
		l.Active = 0
	}
	// Saved trees bring their own node IDs; new ones start well clear.
	l.nextID = 6000
	l.bump()
}

// ApplyPreset rebuilds the active tab's tree with a built-in layout
// (herdr-app's Herdr / Terminals layouts): "single", "columns" or "grid",
// filling it with the given addresses in order.
func (l *Layout) ApplyPreset(preset string, addresses []string) {
	t := l.ActiveTab()
	if t == nil {
		t = l.newTab()
		l.Active = len(l.Tabs) - 1
	}
	// Drop duplicate addresses, keeping order.
	var addrs []string
	seen := map[string]bool{}
	for _, a := range addresses {
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		addrs = append(addrs, a)
	}
	if len(addrs) == 0 {
		addrs = []string{""}
	}
	leaf := func(addr string) *Node {
		return &Node{ID: l.id("n"), Pane: &Pane{ID: l.id("p"), Address: addr}}
	}
	var root *Node
	switch preset {
	case "columns":
		if len(addrs) >= 2 {
			root = &Node{ID: l.id("n"), Vertical: false, Ratio: 0.5, A: leaf(addrs[0]), B: leaf(addrs[1])}
		} else {
			root = leaf(addrs[0])
		}
	case "grid":
		top := leaf(addrs[0])
		if len(addrs) >= 2 {
			top = &Node{ID: l.id("n"), Vertical: false, Ratio: 0.5, A: leaf(addrs[0]), B: leaf(addrs[1])}
		}
		if len(addrs) >= 3 {
			bottom := leaf(addrs[2])
			if len(addrs) >= 4 {
				bottom = &Node{ID: l.id("n"), Vertical: false, Ratio: 0.5, A: leaf(addrs[2]), B: leaf(addrs[3])}
			}
			root = &Node{ID: l.id("n"), Vertical: true, Ratio: 0.5, A: top, B: bottom}
		} else {
			root = top
		}
	default: // "single"
		root = leaf(addrs[0])
	}
	t.Root = root
	t.Zoom = ""
	t.Focus = firstPaneID(root)
	l.bump()
}

func firstPaneID(n *Node) string {
	if n == nil {
		return ""
	}
	if n.Pane != nil {
		return n.Pane.ID
	}
	if id := firstPaneID(n.A); id != "" {
		return id
	}
	return firstPaneID(n.B)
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
