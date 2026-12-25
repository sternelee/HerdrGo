package herd

// Sharing the workspace with Herdr.app: terminals carry herdr.space,
// herdr.tab, herdr.seen, herdr.launch and where labels, and the layout
// lives in the "herdr-app" document shared with every Herdr client.

import (
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"

	"sternelee/herdr-go/internal/hc"
)

const (
	// HerdrDocName is Herdr.app's shared layout document.
	HerdrDocName = "herdr-app"
	// HerdrSpaceID and HerdrSpaceName are HerdrGo's fixed space: its
	// layout has tabs, not spaces, so everything it shows lives here.
	HerdrSpaceID   = "herdrgo"
	HerdrSpaceName = "HerdrGo"

	labelHerdrSpace  = "herdr.space"
	labelHerdrTab    = "herdr.tab"
	labelHerdrSeen   = "herdr.seen"
	labelHerdrLaunch = "herdr.launch"
	labelWhere       = "where"
)

type docNode struct {
	ID       string      `json:"id"`
	Type     string      `json:"type"`
	Content  *docContent `json:"content,omitempty"`
	Children []docNode   `json:"children,omitempty"`
	Active   string      `json:"active,omitempty"`
}

type docContent struct {
	Terminal *string `json:"terminal,omitempty"`
}

type docTab struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Root docNode `json:"root"`
}

type docSpace struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Folder string   `json:"folder"`
	Tabs   []docTab `json:"tabs"`
}

func labelValue(labels hc.Labels, key string) string {
	for _, l := range labels {
		if l.Key == key {
			return l.Value
		}
	}
	return ""
}

func labelsMap(labels hc.Labels) map[string]string {
	m := make(map[string]string, len(labels))
	for _, l := range labels {
		m[l.Key] = l.Value
	}
	return m
}

func labelsFromMap(m map[string]string) hc.Labels {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(hc.Labels, 0, len(keys))
	for _, k := range keys {
		out = append(out, hc.Label{Key: k, Value: m[k]})
	}
	return out
}

func labelSet(labels hc.Labels, updates map[string]string) bool {
	seen := map[string]bool{}
	for _, l := range labels {
		if want, ok := updates[l.Key]; ok {
			if l.Value != want {
				return false
			}
			seen[l.Key] = true
		}
	}
	return len(seen) == len(updates)
}

func canonicalLabels(m map[string]string) string {
	b, _ := json.Marshal(m)
	return string(b)
}

// setTerminalLabels keeps the store's record in step with the labels sent
// to the core.
func (s *Store) setTerminalLabels(address string, labels map[string]string) {
	list := s.Terminals.Get()
	changed := false
	for i := range list {
		if list[i].Address != address {
			continue
		}
		next := labelsFromMap(labels)
		if string(mustLabelsJSON(list[i].Labels)) != string(mustLabelsJSON(next)) {
			list[i].Labels = next
			changed = true
		}
		break
	}
	if changed {
		s.Terminals.Set(list)
	}
}

func mustLabelsJSON(labels hc.Labels) []byte {
	b, _ := json.Marshal(labels)
	return b
}

func (s *Store) tabDocName(tab *Tab, index int) string {
	if tab.Title != "" {
		return tab.Title
	}
	return strconv.Itoa(index + 1)
}

// spaceFolder is the focused pane's folder, else a live terminal's
// folder, else home. Only this app's own terminals count: another
// client's terminal is not ours to follow.
func (s *Store) spaceFolder() string {
	addr := s.Selected.Get()
	if tab := s.Layout.ActiveTab(); tab != nil {
		if _, p := FindPane(tab, tab.Focus); p != nil && p.Address != "" {
			addr = p.Address
		}
	}
	if addr != "" && !s.isForeignTerminal(addr) {
		if d := s.GridDir(addr); d != "" {
			return d
		}
		if t, ok := s.findTerminal(addr); ok {
			if cwd := terminalCwd(t); cwd != "" {
				return cwd
			}
		}
	}
	for _, t := range s.Terminals.Get() {
		if !t.Live() || !s.isOwnSpaceID(labelValue(t.Labels, labelHerdrSpace)) {
			continue
		}
		if cwd := terminalCwd(t); cwd != "" {
			return cwd
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return ""
}

func terminalCwd(t Terminal) string {
	if t.Cwd != "" {
		return t.Cwd
	}
	if t.Foreground != nil && t.Foreground.Cwd != "" {
		return t.Foreground.Cwd
	}
	return t.ForegroundCwd
}

// isForeignTerminal reports whether the known terminal at addr carries
// another space's herdr.space label.
func (s *Store) isForeignTerminal(addr string) bool {
	if t, ok := s.findTerminal(addr); ok {
		sp := labelValue(t.Labels, labelHerdrSpace)
		return sp != "" && !s.isOwnSpaceID(sp)
	}
	return false
}

// launchLabels are the labels a terminal.run call carries so Herdr.app can
// group the terminal before the layout document catches up.
func (s *Store) launchLabels(tabID, paneID string) map[string]any {
	space := s.ownSpaceID()
	for _, t := range s.Layout.Tabs {
		if t.ID == tabID {
			if t.SpaceID != "" {
				space = t.SpaceID
			}
			break
		}
	}
	return map[string]any{
		labelHerdrSpace:  space,
		labelHerdrTab:    tabID,
		labelHerdrSeen:   "0",
		labelHerdrLaunch: paneID,
	}
}

// ownSpaceID resolves HerdrGo's space in the shared document: reuse the
// existing space named HerdrGo (as Herdr.app created it) instead of
// writing a second tree under the bare legacy id. The legacy id is the
// fallback before the document is known.
func (s *Store) ownSpaceID() string {
	for _, raw := range s.docSpaces {
		var sp struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &sp) != nil {
			continue
		}
		if sp.ID == "" || sp.ID == HerdrSpaceID || sp.Name != HerdrSpaceName {
			continue
		}
		return sp.ID
	}
	return HerdrSpaceID
}

// isOwnSpaceID reports whether id names HerdrGo's own space (empty means
// the local layout's own space).
func (s *Store) isOwnSpaceID(id string) bool {
	return id == "" || id == HerdrSpaceID || id == s.ownSpaceID()
}

// launchTarget picks the tab and pane a new terminal will show in.
func (s *Store) launchTarget(paneID string) (tabID, pane string) {
	tab := s.Layout.ActiveTab()
	pane = paneID
	if tab == nil {
		return "", pane
	}
	if pane == "" {
		if _, p := FindPane(tab, tab.Focus); p != nil {
			pane = p.ID
		} else {
			pane = tab.Focus
		}
	}
	for _, t := range s.Layout.Tabs {
		if paneID != "" {
			if _, p := FindPane(t, paneID); p != nil {
				return t.ID, pane
			}
			continue
		}
		if t == tab {
			return t.ID, pane
		}
	}
	return tab.ID, pane
}

// markShownOwned remembers terminals this app is showing before a layout
// change can hide them, so they are parked rather than left mislabeled.
func (s *Store) markShownOwned() {
	terms := s.Terminals.Get()
	if len(terms) == 0 {
		return
	}
	for _, tab := range s.Layout.Tabs {
		if !s.isOwnSpaceID(tab.SpaceID) {
			continue
		}
		for _, p := range AllPanes(tab) {
			if p.Address == "" {
				continue
			}
			for _, t := range terms {
				if t.Address != p.Address || !t.Live() {
					continue
				}
				sp := labelValue(t.Labels, labelHerdrSpace)
				if s.isOwnSpaceID(sp) {
					if s.owned == nil {
						s.owned = map[string]bool{}
					}
					s.owned[t.Address] = true
				}
				break
			}
		}
	}
}

type ownedPlace struct {
	tabID   string
	tabName string
}

// syncOwnership pushes the placement labels for live terminals: shown
// terminals get herdr.space/herdr.tab/where, and a kept-alive terminal no
// pane shows is parked with empty space and tab values.
func (s *Store) syncOwnership(exclude map[string]bool) {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil {
		return
	}
	if s.owned == nil {
		s.owned = map[string]bool{}
	}
	if s.sentLabels == nil {
		s.sentLabels = map[string]string{}
	}
	ownID := s.ownSpaceID()
	placement := map[string]ownedPlace{}
	ownIndex := 0 // position within our own space, not among external tabs
	for _, tab := range s.Layout.Tabs {
		if !s.isOwnSpaceID(tab.SpaceID) {
			continue
		}
		name := s.tabDocName(tab, ownIndex)
		ownIndex++
		for _, p := range AllPanes(tab) {
			if p.Address == "" {
				continue
			}
			if _, ok := placement[p.Address]; !ok {
				placement[p.Address] = ownedPlace{tabID: tab.ID, tabName: name}
			}
		}
	}
	terms := s.Terminals.Get()
	live := map[string]bool{}
	for _, term := range terms {
		if !term.Live() {
			continue
		}
		live[term.Address] = true
		if exclude[term.Address] || s.stopping[term.Address] {
			continue
		}
		sp := labelValue(term.Labels, labelHerdrSpace)
		if sp != "" && sp != HerdrSpaceID && sp != ownID {
			continue // another client's terminal
		}
		place, shown := placement[term.Address]
		if !s.owned[term.Address] {
			switch {
			case shown:
				s.owned[term.Address] = true
			case sp != "" && (sp == HerdrSpaceID || sp == ownID):
				s.owned[term.Address] = true
			case labelValue(term.Labels, labelHerdrLaunch) != "" && s.ownedPanes[labelValue(term.Labels, labelHerdrLaunch)]:
				s.owned[term.Address] = true
			default:
				continue // an unlabeled background worker stays hidden
			}
		}
		var updates map[string]string
		if shown {
			updates = map[string]string{
				labelHerdrSpace: ownID,
				labelHerdrTab:   place.tabID,
				labelWhere:      HerdrSpaceName + " / " + place.tabName,
			}
		} else {
			updates = map[string]string{
				labelHerdrSpace: "",
				labelHerdrTab:   "",
			}
		}
		key := canonicalLabels(updates)
		if s.sentLabels[term.Address] == key {
			continue
		}
		if labelSet(term.Labels, updates) {
			s.sentLabels[term.Address] = key
			continue
		}
		merged := labelsMap(term.Labels)
		for k, v := range updates {
			merged[k] = v
		}
		c.CallFunc("terminal.label", map[string]any{"terminal": term.Address, "labels": merged}, func(json.RawMessage, string) {})
		s.sentLabels[term.Address] = key
		s.setTerminalLabels(term.Address, merged)
	}
	// Keep only live addresses in the bookkeeping maps.
	for addr := range s.sentLabels {
		if !live[addr] {
			delete(s.sentLabels, addr)
		}
	}
	for addr := range s.stopping {
		if !live[addr] {
			delete(s.stopping, addr)
		}
	}
}

// --- shared layout document ---

func (s *Store) ownSpace() docSpace {
	sp := docSpace{ID: s.ownSpaceID(), Name: HerdrSpaceName, Folder: s.spaceFolder(), Tabs: []docTab{}}
	live := s.liveAddresses()
	for _, tab := range s.Layout.Tabs {
		if !s.isOwnSpaceID(tab.SpaceID) {
			continue
		}
		// An empty tab ID or a tab whose terminals are all dead would
		// duplicate stale entries in the shared document.
		if tab.ID == "" || tab.Root == nil {
			continue
		}
		if s.listsLoaded && !tabHasLivePane(tab, live) {
			continue
		}
		// A tab showing a terminal another space owns would be written
		// into ours and then appear in both places: the terminal belongs
		// to its own space's tab, not to a second one of ours.
		if s.tabShowsForeignTerminal(tab) {
			continue
		}
		sp.Tabs = append(sp.Tabs, docTab{ID: tab.ID, Name: tab.Title, Root: docNodeFromLayout(tab.Root)})
	}
	return sp
}

// tabShowsForeignTerminal reports whether any pane of a tab shows a
// terminal another space owns: such a tab is a view of that space's
// terminal, not a tab of ours to write into the shared document.
func (s *Store) tabShowsForeignTerminal(tab *Tab) bool {
	for _, p := range AllPanes(tab) {
		if p.Address == "" {
			continue
		}
		sp := s.terminalSpace(p.Address)
		if sp != "" && !s.isOwnSpaceID(sp) {
			return true
		}
	}
	return false
}

// terminalSpace is the herdr.space label of the terminal at addr.
func (s *Store) terminalSpace(addr string) string {
	for _, t := range s.Terminals.Get() {
		if t.Address == addr {
			return labelValue(t.Labels, labelHerdrSpace)
		}
	}
	return ""
}

// liveAddresses is the set of terminal addresses currently live.
func (s *Store) liveAddresses() map[string]bool {
	live := map[string]bool{}
	for _, t := range s.Terminals.Get() {
		if t.Live() && t.Address != "" {
			live[t.Address] = true
		}
	}
	return live
}

// tabHasLivePane reports whether a tab still shows a live terminal.
func tabHasLivePane(tab *Tab, live map[string]bool) bool {
	for _, p := range AllPanes(tab) {
		if p.Address != "" && live[p.Address] {
			return true
		}
	}
	return false
}

// pruneDeadDocTabs drops tabs adopted from the document once the first
// terminal list shows all their addresses are dead.
func (s *Store) pruneDeadDocTabs(live map[string]bool) bool {
	changed := false
	kept := make([]*Tab, 0, len(s.Layout.Tabs))
	for _, t := range s.Layout.Tabs {
		if t.fromDoc && !tabHasLivePane(t, live) {
			changed = true
			continue
		}
		kept = append(kept, t)
	}
	if !changed {
		return false
	}
	s.Layout.Tabs = kept
	if s.Layout.Active >= len(kept) {
		s.Layout.Active = 0
	}
	s.Layout.bump()
	return true
}

func docNodeFromLayout(n *Node) docNode {
	if n == nil {
		return docNode{Type: "block", Content: &docContent{Terminal: stringPtr("")}}
	}
	if n.Pane != nil {
		id := n.Pane.ID
		if id == "" {
			id = n.ID
		}
		return docNode{ID: id, Type: "block", Content: &docContent{Terminal: stringPtr(n.Pane.Address)}}
	}
	typ := "row"
	if n.Vertical {
		typ = "column"
	}
	children := make([]docNode, 0, 2)
	if n.A != nil {
		children = append(children, docNodeFromLayout(n.A))
	}
	if n.B != nil {
		children = append(children, docNodeFromLayout(n.B))
	}
	return docNode{ID: n.ID, Type: typ, Children: children}
}

func stringPtr(s string) *string { return &s }

func (s *Store) layoutNodeFromDoc(n docNode) *Node {
	switch n.Type {
	case "block":
		if n.Content != nil && n.Content.Terminal != nil {
			id := n.ID
			if id == "" {
				id = s.Layout.id("p")
			}
			return &Node{ID: id, Pane: &Pane{ID: id, Address: *n.Content.Terminal}}
		}
	case "row", "column":
		var kids []*Node
		for _, child := range n.Children {
			if c := s.layoutNodeFromDoc(child); c != nil {
				kids = append(kids, c)
			}
		}
		return s.combineNodes(kids, n.Type == "column", n.ID)
	case "stack":
		var chosen *docNode
		for i := range n.Children {
			if n.Active != "" && n.Children[i].ID == n.Active {
				chosen = &n.Children[i]
				break
			}
		}
		if chosen == nil && len(n.Children) > 0 {
			chosen = &n.Children[0]
		}
		if chosen != nil {
			return s.layoutNodeFromDoc(*chosen)
		}
	}
	return nil
}

func (s *Store) combineNodes(kids []*Node, vertical bool, id string) *Node {
	if len(kids) == 0 {
		if id == "" {
			id = s.Layout.id("n")
		}
		return &Node{ID: id, Pane: &Pane{ID: s.Layout.id("p")}}
	}
	root := kids[0]
	for i := 1; i < len(kids); i++ {
		root = &Node{ID: s.Layout.id("n"), Vertical: vertical, Ratio: 0.5, A: root, B: kids[i]}
	}
	return root
}

func collectPaneAddresses(n *Node, out *[]string) {
	if n == nil {
		return
	}
	if n.Pane != nil {
		if n.Pane.Address != "" {
			*out = append(*out, n.Pane.Address)
		}
		return
	}
	collectPaneAddresses(n.A, out)
	collectPaneAddresses(n.B, out)
}

type docTabInfo struct {
	SpaceID   string
	SpaceName string
	ID        string
	Name      string
	Root      *Node
	Addresses []string
}

func rawSpaceID(raw json.RawMessage) string {
	var sp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &sp)
	return sp.ID
}

func parseDocSpaces(value json.RawMessage) []json.RawMessage {
	if len(value) == 0 || strings.TrimSpace(string(value)) == "null" {
		return nil
	}
	var doc struct {
		Spaces []json.RawMessage `json:"spaces"`
	}
	if json.Unmarshal(value, &doc) != nil {
		return nil
	}
	return doc.Spaces
}

func (s *Store) parseDocTabs(spacesRaw []json.RawMessage) []docTabInfo {
	var out []docTabInfo
	for _, raw := range spacesRaw {
		var sp docSpace
		if json.Unmarshal(raw, &sp) != nil || sp.ID == "" {
			continue
		}
		for _, tab := range sp.Tabs {
			root := s.layoutNodeFromDoc(tab.Root)
			if root == nil {
				continue
			}
			var addrs []string
			collectPaneAddresses(root, &addrs)
			// Keep an empty ID empty: applyDocTabs skips such entries
			// rather than adopting a stale document tab.
			out = append(out, docTabInfo{SpaceID: sp.ID, SpaceName: sp.Name, ID: tab.ID, Name: tab.Name, Root: root, Addresses: addrs})
		}
	}
	return out
}

func (s *Store) tabFromDoc(dt docTabInfo) *Tab {
	space := dt.SpaceID
	if s.isOwnSpaceID(space) {
		space = ""
	}
	tab := &Tab{ID: dt.ID, Title: dt.Name, SpaceID: space, Root: dt.Root, fromDoc: true}
	if tab.ID == "" {
		tab.ID = s.Layout.id("tab")
	}
	var panes []*Pane
	var walkPanes func(n *Node)
	walkPanes = func(n *Node) {
		if n == nil {
			return
		}
		if n.Pane != nil {
			panes = append(panes, n.Pane)
			return
		}
		walkPanes(n.A)
		walkPanes(n.B)
	}
	walkPanes(tab.Root)
	if len(panes) > 0 {
		tab.Focus = panes[0].ID
	}
	return tab
}

// docTabHasForeignTerminal reports whether a document tab shows a live
// terminal whose herdr.space label names a different space than the tab's.
func (s *Store) docTabHasForeignTerminal(dt docTabInfo) bool {
	for _, a := range dt.Addresses {
		if a == "" {
			continue
		}
		t, ok := s.findTerminal(a)
		if !ok {
			continue
		}
		sp := labelValue(t.Labels, labelHerdrSpace)
		if sp == "" {
			continue
		}
		same := sp == dt.SpaceID || (s.isOwnSpaceID(sp) && s.isOwnSpaceID(dt.SpaceID))
		if !same {
			return true
		}
	}
	return false
}

// applyDocTabs brings Herdr.app's layout into the local workspace. A fresh
// workspace adopts the document's tabs; otherwise missing external tabs are
// added without disturbing local ones. Returns whether the layout changed.
func (s *Store) applyDocTabs(tabs []docTabInfo) bool {
	if len(tabs) == 0 {
		return false
	}
	shown := s.shownAddresses()
	fresh := len(shown) == 0
	changed := false
	live := s.liveAddresses()
	docLive := func(dt docTabInfo) []string {
		if dt.ID == "" {
			return nil
		}
		var out []string
		for _, a := range dt.Addresses {
			if a == "" {
				continue
			}
			if s.listsLoaded && !live[a] {
				continue
			}
			out = append(out, a)
		}
		return out
	}
	existingID := map[string]bool{}
	for _, t := range s.Layout.Tabs {
		existingID[t.ID] = true
	}
	if fresh {
		var restored []*Tab
		for _, dt := range tabs {
			addrs := docLive(dt)
			if len(addrs) == 0 {
				continue
			}
			// Never adopt a tab for an address another tab already shows,
			// whatever space either tab comes from.
			dup := false
			for _, a := range addrs {
				if shown[a] {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			// A terminal labeled with another space must not be pulled
			// into this tab's space; skip the stray copy.
			if s.docTabHasForeignTerminal(dt) {
				continue
			}
			tab := s.tabFromDoc(dt)
			if existingID[tab.ID] && len(restored) > 0 {
				tab.ID = s.Layout.id("tab")
			}
			restored = append(restored, tab)
			existingID[tab.ID] = true
			for _, a := range addrs {
				shown[a] = true
			}
		}
		if len(restored) > 0 {
			s.Layout.Tabs = restored
			s.Layout.Active = 0
			s.Layout.bump()
			return true
		}
	}
	for _, dt := range tabs {
		if s.isOwnSpaceID(dt.SpaceID) {
			continue // our own space is the local layout
		}
		addrs := docLive(dt)
		if len(addrs) == 0 || existingID[dt.ID] || s.docTabHasForeignTerminal(dt) {
			continue
		}
		// Any address already shown in any tab means adopting this tab
		// would duplicate a terminal.
		dup := false
		for _, a := range addrs {
			if shown[a] {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		tab := s.tabFromDoc(dt)
		s.Layout.Tabs = append(s.Layout.Tabs, tab)
		existingID[tab.ID] = true
		for _, a := range addrs {
			shown[a] = true
		}
		changed = true
	}
	if changed {
		s.Layout.bump()
	}
	return changed
}

func (s *Store) tabIDTaken(id string) bool {
	for _, t := range s.Layout.Tabs {
		if t.ID == id {
			return true
		}
	}
	return false
}

// adoptLabeled adds live terminals labeled with herdr.space that neither
// the local layout nor the document shows (Herdr.app's reconcile).
func (s *Store) adoptLabeled(terms []Terminal) bool {
	shown := s.shownAddresses()
	changed := false
	for _, term := range terms {
		if !term.Live() || term.Address == "" || shown[term.Address] {
			continue
		}
		space := labelValue(term.Labels, labelHerdrSpace)
		if s.isOwnSpaceID(space) {
			continue // parked, hidden worker, or our own parked layout
		}
		labelTab := labelValue(term.Labels, labelHerdrTab)
		var existing *Tab
		if labelTab != "" {
			for _, t := range s.Layout.Tabs {
				if t.ID == labelTab {
					existing = t
					break
				}
			}
		}
		// An external label only joins a tab it owns; a colliding local
		// tab gets a fresh tab instead of stealing its pane.
		if existing != nil && existing.SpaceID != space {
			existing = nil
		}
		paneID := s.Layout.id("p")
		if existing == nil {
			// Leave the title empty so the UI names the tab after its
			// terminal; the "where" label's sequence number is not a name.
			tabID := labelTab
			if tabID == "" || s.tabIDTaken(tabID) {
				tabID = s.Layout.id("tab")
			}
			tab := &Tab{
				ID: tabID, SpaceID: space,
				Root:  &Node{ID: s.Layout.id("n"), Pane: &Pane{ID: paneID, Address: term.Address}},
				Focus: paneID,
			}
			s.Layout.Tabs = append(s.Layout.Tabs, tab)
		} else {
			// Same tab: use an empty pane, else split beside the tree.
			var empty *Pane
			for _, p := range AllPanes(existing) {
				if p.Address == "" {
					empty = p
					break
				}
			}
			if empty != nil {
				empty.Address = term.Address
				empty.Chat = false
				existing.Focus = empty.ID
			} else {
				leaf := &Node{ID: s.Layout.id("n"), Pane: &Pane{ID: paneID, Address: term.Address}}
				existing.Root = &Node{ID: s.Layout.id("n"), Ratio: 0.5, A: existing.Root, B: leaf}
				existing.Focus = paneID
			}
		}
		shown[term.Address] = true
		changed = true
	}
	if changed {
		s.Layout.bump()
	}
	return changed
}

func (s *Store) docOurCanonical() string {
	ownID := s.ownSpaceID()
	legacy := ""
	for _, raw := range s.docSpaces {
		id := rawSpaceID(raw)
		if id != ownID && id != HerdrSpaceID {
			continue
		}
		canon := string(raw)
		var sp docSpace
		if json.Unmarshal(raw, &sp) == nil {
			if b, err := json.Marshal(sp); err == nil {
				canon = string(b)
			}
		}
		if id == ownID {
			return canon
		}
		if legacy == "" {
			legacy = canon
		}
	}
	return legacy
}

func (s *Store) mergeOwnSpace(our json.RawMessage) []json.RawMessage {
	ownID := s.ownSpaceID()
	out := make([]json.RawMessage, 0, len(s.docSpaces)+1)
	replaced := false
	for _, raw := range s.docSpaces {
		id := rawSpaceID(raw)
		if id == ownID || id == HerdrSpaceID {
			if !replaced {
				out = append(out, our)
				replaced = true
			}
			continue
		}
		out = append(out, raw)
	}
	if !replaced {
		out = append(out, our)
	}
	return out
}

// loadDoc reads the shared document (without writing local changes back).
func (s *Store) loadDoc() {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil {
		return
	}
	if s.docBusy {
		s.docReload = true
		return
	}
	s.docBusy = true
	s.getDoc(c, 0)
}

// requestDocSync reads the document if needed, then writes HerdrGo's space.
func (s *Store) requestDocSync() {
	s.mu.Lock()
	c, demo := s.client, s.demo
	s.mu.Unlock()
	if demo || c == nil {
		return
	}
	s.docDirty = true
	if s.docBusy {
		return
	}
	s.docBusy = true
	if !s.docLoaded {
		s.getDoc(c, 0)
		return
	}
	s.writeDoc(c, 0)
}

func (s *Store) finishDoc() {
	s.docBusy = false
	s.docForce = false
	if s.docDirty || s.docReload {
		s.docReload = false
		s.mu.Lock()
		c, demo := s.client, s.demo
		s.mu.Unlock()
		if !demo && c != nil {
			s.docBusy = true
			if !s.docLoaded {
				s.getDoc(c, 0)
			} else {
				s.writeDoc(c, 0)
			}
		}
	}
}

func (s *Store) getDoc(c *hc.Client, attempt int) {
	err := c.CallFuncKind("doc.get", map[string]any{"name": HerdrDocName, "on": nil}, func(raw json.RawMessage, errText, errKind string) {
		s.post(func() {
			if errText != "" {
				s.docBusy = false
				return
			}
			var reply struct {
				Version uint64          `json:"version"`
				Value   json.RawMessage `json:"value"`
			}
			_ = json.Unmarshal(raw, &reply)
			s.docVersion = reply.Version
			s.docSpaces = parseDocSpaces(reply.Value)
			s.docLastOur = s.docOurCanonical()
			s.docLoaded = true
			s.docTabs = s.parseDocTabs(s.docSpaces)
			if s.applyDocTabs(s.docTabs) {
				s.syncPanes()
			}
			s.syncOwnership(nil)
			if s.docDirty {
				s.writeDoc(c, attempt)
				return
			}
			s.finishDoc()
		})
	})
	if err != nil {
		s.docBusy = false
	}
}

func (s *Store) writeDoc(c *hc.Client, attempt int) {
	s.docDirty = false
	ourSpace := s.ownSpace()
	our, _ := json.Marshal(ourSpace)
	if !s.docForce && string(our) == s.docLastOur {
		s.finishDoc()
		return
	}
	spaces := s.mergeOwnSpace(our)
	params := map[string]any{
		"name":    HerdrDocName,
		"on":      nil,
		"version": s.docVersion,
		"value":   map[string]any{"spaces": spaces},
	}
	err := c.CallFuncKind("doc.set", params, func(raw json.RawMessage, errText, errKind string) {
		s.post(func() {
			if errText == "" {
				var reply struct {
					Version *uint64 `json:"version"`
				}
				_ = json.Unmarshal(raw, &reply)
				if reply.Version != nil {
					s.docVersion = *reply.Version
				}
				s.docSpaces = spaces
				s.docLastOur = string(our)
				s.docForce = false
				if s.docDirty {
					s.writeDoc(c, attempt)
					return
				}
				s.finishDoc()
				return
			}
			if errKind == "conflict" || strings.Contains(strings.ToLower(errText), "conflict") {
				if attempt >= 5 {
					s.docDirty = false
					s.finishDoc()
					return
				}
				s.docDirty = true
				s.docForce = true
				s.getDoc(c, attempt+1)
				return
			}
			s.finishDoc()
		})
	})
	if err != nil {
		s.docBusy = false
	}
}
