package herd

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"sternelee/herdr-go/internal/hc"
)

func waitEngine(t *testing.T, eng *afEngine, desc string, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !pred() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		eng.idle()
		time.Sleep(4 * time.Millisecond)
	}
	eng.idle()
}

func decodeParams(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("params %s: %v", raw, err)
	}
	return m
}

// A terminal.run call carries the four ownership labels with the launch's
// tab and pane.
func TestRunLabelsPlaceTerminal(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	var tabID, paneID string
	eng.do(func() {
		tab := st.Layout.ActiveTab()
		tabID = tab.ID
		paneID = tab.Focus
		st.NewAgent("claude", "/tmp/work")
	})
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	calls := fc.called("terminal.run", "")
	p := decodeParams(t, calls[0])
	if _, hasName := p["name"]; hasName {
		t.Fatalf("terminal.run sent a fixed name: %s", calls[0])
	}
	labels, _ := p["labels"].(map[string]any)
	if labels == nil {
		t.Fatalf("terminal.run labels missing: %s", calls[0])
	}
	if labels[labelHerdrSpace] != HerdrSpaceID || labels[labelHerdrTab] != tabID ||
		labels[labelHerdrSeen] != "0" || labels[labelHerdrLaunch] != paneID {
		t.Fatalf("terminal.run labels = %v, want space=%s tab=%s seen=0 launch=%s", labels, HerdrSpaceID, tabID, paneID)
	}
	if labels[labelHerdrSpace] == "" || labels[labelHerdrTab] == "" || labels[labelHerdrLaunch] == "" {
		t.Fatalf("empty ownership label in %v", labels)
	}

	// A new tab's shell gets the new tab and pane IDs too.
	eng.do(func() { st.NewTab() })
	fc.waitFor(t, "second terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 2 })
	calls = fc.called("terminal.run", "")
	p = decodeParams(t, calls[1])
	if _, hasName := p["name"]; hasName {
		t.Fatalf("spawnShell sent a fixed name: %s", calls[1])
	}
	labels, _ = p["labels"].(map[string]any)
	if labels[labelHerdrSpace] != HerdrSpaceID || labels[labelHerdrTab] == "" || labels[labelHerdrTab] == tabID {
		t.Fatalf("new tab run labels = %v, want a fresh tab id", labels)
	}
}

// Updating a terminal's labels merges them with labels other clients
// wrote (claude.*, alma.session), rather than replacing the whole map.
func TestLabelUpdateMergesExistingLabels(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	var tabID string
	eng.do(func() {
		st.Terminals.Set([]Terminal{{
			Address: "t1", State: "live", Name: "t1",
			Labels: []hc.Label{
				{Key: "claude.session", Value: "abc"},
				{Key: "alma.session", Value: "s1"},
			},
		}})
		st.Layout.ApplyPreset("single", []string{"t1"})
		tabID = st.Layout.ActiveTab().ID
		st.RenameTab(0, "work")
	})
	fc.waitFor(t, "terminal.label", func() bool { return len(fc.called("terminal.label", "t1")) >= 1 })
	raw := fc.called("terminal.label", "t1")[0]
	p := decodeParams(t, raw)
	labels, _ := p["labels"].(map[string]any)
	if labels["claude.session"] != "abc" || labels["alma.session"] != "s1" {
		t.Fatalf("labels lost other clients' keys: %v", labels)
	}
	if labels[labelHerdrSpace] != HerdrSpaceID || labels[labelHerdrTab] != tabID || labels[labelWhere] != HerdrSpaceName+" / work" {
		t.Fatalf("labels = %v, want space=%s tab=%s where=%s / work", labels, HerdrSpaceID, tabID, HerdrSpaceName)
	}
}

// Parking a kept-alive terminal that no pane shows writes empty strings
// for the space and tab keys and keeps its other labels.
func TestParkWritesEmptyLabels(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]Terminal{
			{Address: "t1", State: "live", Name: "t1", Labels: []hc.Label{
				{Key: "claude.session", Value: "abc"},
				{Key: labelHerdrSpace, Value: HerdrSpaceID},
				{Key: labelHerdrTab, Value: "tab1"},
			}},
			{Address: "t2", State: "live", Name: "t2"},
		})
		st.Layout.ApplyPreset("single", []string{"t1"})
		st.Select("t2") // replaces t1's pane; t1 stays running
	})
	fc.waitFor(t, "park label of t1", func() bool { return len(fc.called("terminal.label", "t1")) >= 1 })
	// Select may have updated t2's labels too; t1 has only the park write.
	raw := fc.called("terminal.label", "t1")[0]
	p := decodeParams(t, raw)
	labels, _ := p["labels"].(map[string]any)
	sp, hasSpace := labels[labelHerdrSpace]
	tb, hasTab := labels[labelHerdrTab]
	if !hasSpace || !hasTab || sp != "" || tb != "" {
		t.Fatalf("park labels = %v, want herdr.space/tab present and empty", labels)
	}
	if labels["claude.session"] != "abc" {
		t.Fatalf("park dropped claude.session: %v", labels)
	}
	if got := fc.called("terminal.kill", "t1"); len(got) != 0 {
		t.Fatalf("park killed t1: %s", got)
	}
}

// A doc.set conflict re-reads the document (getting its new version and
// other clients' spaces) and retries with those spaces preserved.
func TestDocSetConflictRereadsAndRetries(t *testing.T) {
	fc := newStoreFakeCore(t)
	var mu sync.Mutex
	gets, sets := 0, 0
	versions := []uint64{}
	lastSpaces := []string{}
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		switch method {
		case "doc.get":
			mu.Lock()
			gets++
			n := gets
			mu.Unlock()
			other := map[string]any{
				"id": "other", "name": "Other", "folder": "/o",
				"tabs": []any{map[string]any{
					"id": "ot", "name": "",
					"root": map[string]any{"id": "op", "type": "block", "content": map[string]any{"terminal": "ext"}},
				}},
			}
			spaces := []any{other}
			if n >= 2 {
				spaces = append(spaces, map[string]any{"id": "newer", "name": "Newer", "folder": "/n", "tabs": []any{}})
			}
			return map[string]any{"version": n, "value": map[string]any{"spaces": spaces}}, nil, true
		case "doc.set":
			mu.Lock()
			sets++
			mu.Unlock()
			var p struct {
				Version uint64 `json:"version"`
				Value   struct {
					Spaces []json.RawMessage `json:"spaces"`
				} `json:"value"`
			}
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			versions = append(versions, p.Version)
			lastSpaces = lastSpaces[:0]
			for _, raw := range p.Value.Spaces {
				lastSpaces = append(lastSpaces, rawSpaceID(raw))
			}
			mu.Unlock()
			if p.Version == 1 {
				return nil, map[string]any{
					"code": -32000, "message": "version conflict",
					"data": map[string]any{"kind": "conflict"},
				}, true
			}
			return map[string]any{"version": p.Version + 1}, nil, true
		}
		return nil, nil, false
	}
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]Terminal{{Address: "t1", State: "live", Name: "t1"}})
		st.Layout.ApplyPreset("single", []string{"t1"})
		st.RenameTab(0, "work")
	})
	waitEngine(t, eng, "doc conflict retry", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return gets >= 2 && sets >= 2
	})
	mu.Lock()
	defer mu.Unlock()
	if gets < 2 || sets != 2 {
		t.Fatalf("doc.get %d doc.set %d, want reread and retry", gets, sets)
	}
	if versions[0] != 1 || versions[1] != 2 {
		t.Fatalf("doc.set versions = %v, want [1 2]", versions)
	}
	foundOur, foundOther, foundNewer := false, false, false
	for _, id := range lastSpaces {
		switch id {
		case HerdrSpaceID:
			foundOur = true
		case "other":
			foundOther = true
		case "newer":
			foundNewer = true
		}
	}
	if !foundOur || !foundOther || !foundNewer {
		t.Fatalf("retried spaces = %v, want herdrgo + rebased other spaces", lastSpaces)
	}
}

// The shared document maps HerdrGo's panes to terminal blocks, horizontal
// splits to rows and vertical splits to columns, with the focused folder.
func TestDocLayoutMapsNodes(t *testing.T) {
	fc := newStoreFakeCore(t)
	var mu sync.Mutex
	var setValue json.RawMessage
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		if method == "doc.set" {
			var p struct {
				Value json.RawMessage `json:"value"`
			}
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			setValue = p.Value
			mu.Unlock()
			return map[string]any{"version": 1}, nil, true
		}
		return nil, nil, false
	}
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]Terminal{
			{Address: "t1", State: "live", Name: "t1", Cwd: "/work/proj"},
			{Address: "t2", State: "live", Name: "t2"},
			{Address: "t3", State: "live", Name: "t3"},
			{Address: "t4", State: "live", Name: "t4"},
		})
		st.Layout.ApplyPreset("grid", []string{"t1", "t2", "t3", "t4"})
		st.MoveTab(0, 0) // no-op move still publishes (or use RenameTab)
		st.RenameTab(0, "main")
	})
	waitEngine(t, eng, "layout doc.set", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(setValue) > 0
	})
	mu.Lock()
	raw := append(json.RawMessage(nil), setValue...)
	mu.Unlock()
	var doc struct {
		Spaces []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Folder string `json:"folder"`
			Tabs   []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Root struct {
					Type     string `json:"type"`
					Children []struct {
						Type    string `json:"type"`
						Content *struct {
							Terminal string `json:"terminal"`
						} `json:"content"`
						Children []struct {
							Type    string `json:"type"`
							Content *struct {
								Terminal string `json:"terminal"`
							} `json:"content"`
						} `json:"children"`
					} `json:"children"`
				} `json:"root"`
			} `json:"tabs"`
		} `json:"spaces"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("doc value %s: %v", raw, err)
	}
	var ours *int
	for i := range doc.Spaces {
		if doc.Spaces[i].ID == HerdrSpaceID {
			ours = &i
			break
		}
	}
	if ours == nil {
		t.Fatalf("doc has no herdrgo space: %s", raw)
	}
	sp := doc.Spaces[*ours]
	if sp.Name != HerdrSpaceName || sp.Folder != "/work/proj" {
		t.Fatalf("space = %+v, want name %s folder /work/proj", sp, HerdrSpaceName)
	}
	if len(sp.Tabs) != 1 || sp.Tabs[0].Name != "main" {
		t.Fatalf("tabs = %+v, want one tab named main", sp.Tabs)
	}
	root := sp.Tabs[0].Root
	if root.Type != "column" || len(root.Children) != 2 {
		t.Fatalf("root = %+v, want column with two rows", root)
	}
	top := root.Children[0]
	if top.Type != "row" || len(top.Children) != 2 ||
		top.Children[0].Content == nil || top.Children[0].Content.Terminal != "t1" ||
		top.Children[1].Content == nil || top.Children[1].Content.Terminal != "t2" {
		t.Fatalf("top row = %+v, want t1 and t2 blocks", top)
	}
}

// Reading the shared document brings Herdr.app's layout into the local
// workspace; terminals labeled by another client but absent from the
// document are adopted from their labels (and where text names the tab).
func TestReadsHerdrAppLayoutAndLabeledTerminals(t *testing.T) {
	fc := newStoreFakeCore(t)
	extDoc := map[string]any{
		"version": 7,
		"value": map[string]any{"spaces": []any{map[string]any{
			"id": "herdr", "name": "Herdr", "folder": "/h",
			"tabs": []any{map[string]any{
				"id": "tb-ext", "name": "main",
				"root": map[string]any{
					"id": "tb-ext", "type": "row",
					"children": []any{map[string]any{
						"id": "pext", "type": "block",
						"content": map[string]any{"terminal": "ext1"},
					}},
				},
			}},
		}}},
	}
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		if method == "doc.get" {
			return extDoc, nil, true
		}
		return nil, nil, false
	}
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() { st.loadDoc() })
	waitEngine(t, eng, "doc layout adopted", func() bool {
		return afValue(eng, func() bool {
			for _, tab := range st.Layout.Tabs {
				if PaneByAddress(tab, "ext1") != nil {
					return true
				}
			}
			return false
		})
	})
	eng.do(func() {
		// A labeled terminal absent from the document is adopted too.
		terms := []Terminal{
			liveTerm("ext1", ""),
			{Address: "ext2", Name: "ext2", State: "live", Labels: []hc.Label{
				{Key: labelHerdrSpace, Value: "herdr"},
				{Key: labelHerdrTab, Value: "tb-label"},
				{Key: labelWhere, Value: "Herdr / notes"},
			}},
		}
		st.applyTerminals(terms, nil)
	})
	eng.idle()
	eng.do(func() {
		var found1, found2 bool
		for _, tab := range st.Layout.Tabs {
			if PaneByAddress(tab, "ext1") != nil {
				found1 = true
			}
			if p := PaneByAddress(tab, "ext2"); p != nil {
				found2 = tab.ID == "tb-label" && tab.Title == ""
			}
		}
		if !found1 || !found2 {
			t.Fatalf("layout tabs %+v, want ext1 and ext2 (notes)", st.Layout.Tabs)
		}
	})
	if got := fc.called("terminal.label", "ext1"); len(got) != 0 {
		t.Fatalf("external terminal ext1 was relabeled: %s", got)
	}
}

// A name_taken failure from terminal.run is not swallowed: the params omit
// the fixed "shell" name, the pending launch is cleared, and the error
// (including the core's kind) is visible in Notice.
func TestLaunchErrorIsVisible(t *testing.T) {
	fc := newStoreFakeCore(t)
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		if method == "terminal.run" {
			return nil, map[string]any{
				"code": -32000, "message": "name already taken",
				"data": map[string]any{"kind": "name_taken"},
			}, true
		}
		return nil, nil, false
	}
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() { st.NewAgent("shell", "/tmp/work") })
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	waitEngine(t, eng, "launch error notice", func() bool {
		return afValue(eng, func() bool { return st.Notice.Get() != "" })
	})
	p := decodeParams(t, fc.called("terminal.run", "")[0])
	if _, hasName := p["name"]; hasName {
		t.Fatalf("NewAgent sent a name: %v", p)
	}
	notice := afValue(eng, func() string { return st.Notice.Get() })
	if !strings.Contains(notice, "name_taken") {
		t.Fatalf("notice = %q, want name_taken visible", notice)
	}
	if pending := afValue(eng, func() bool { return st.pendingPane != "" || st.pendingOpen }); pending {
		t.Fatal("failed launch left pending adoption armed")
	}

	// NewTab's spawnShell path omits the name too and reports failure.
	eng.do(func() { st.NewTab() })
	fc.waitFor(t, "second terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 2 })
	p = decodeParams(t, fc.called("terminal.run", "")[1])
	if _, hasName := p["name"]; hasName {
		t.Fatalf("spawnShell sent a name: %v", p)
	}
	waitEngine(t, eng, "second launch error", func() bool {
		return afValue(eng, func() bool {
			return strings.Contains(st.Notice.Get(), "name_taken") && st.pendingPane == ""
		})
	})
}

// applyDocTabs skips document tabs with an empty ID or whose addresses are
// all dead, adopting only the live one.
func TestApplyDocTabsSkipsEmptyIDAndDeadTabs(t *testing.T) {
	fc := newStoreFakeCore(t)
	doc := map[string]any{
		"version": 3,
		"value": map[string]any{"spaces": []any{map[string]any{
			"id": "ext", "name": "External", "folder": "/e",
			"tabs": []any{
				map[string]any{"id": "", "name": "no-id", "root": map[string]any{
					"id": "n1", "type": "block", "content": map[string]any{"terminal": "t1"}}},
				map[string]any{"id": "dead", "name": "dead", "root": map[string]any{
					"id": "n2", "type": "block", "content": map[string]any{"terminal": "t10p"}}},
				map[string]any{"id": "ok", "name": "ok", "root": map[string]any{
					"id": "n3", "type": "block", "content": map[string]any{"terminal": "t1"}}},
			},
		}}},
	}
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		if method == "doc.get" {
			return doc, nil, true
		}
		return nil, nil, false
	}
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]Terminal{{Address: "t1", State: "live", Name: "t1"}})
		st.listsLoaded = true
		st.loadDoc()
	})
	waitEngine(t, eng, "doc adopted", func() bool {
		return afValue(eng, func() bool { return st.docLoaded })
	})
	eng.do(func() {
		if len(st.Layout.Tabs) != 1 || st.Layout.Tabs[0].ID != "ok" {
			t.Fatalf("adopted tabs = %+v, want only the live id=ok tab", st.Layout.Tabs)
		}
		if PaneByAddress(st.Layout.Tabs[0], "t10p") != nil {
			t.Fatal("dead t10p tab was adopted")
		}
	})
}

// Restarting twice keeps one tab in HerdrGo's space in the shared
// document, reuses the existing HerdrGo space ID, and writes its real cwd
// rather than the legacy "herdrgo" space with a dead duplicate tab.
func TestDocRestartReusesOwnSpaceAndKeepsOneTab(t *testing.T) {
	fc := newStoreFakeCore(t)
	const officialID = "sp211b956837d9b24b1ff6fcbf3ea65242"
	var mu sync.Mutex
	version := uint64(7)
	initSpace, _ := json.Marshal(map[string]any{
		"id": officialID, "name": HerdrSpaceName, "folder": "/",
		"tabs": []any{
			map[string]any{"id": "", "name": "", "root": map[string]any{
				"id": "n5002", "type": "block", "content": map[string]any{"terminal": "t10p"}}},
			map[string]any{"id": "tabold", "name": "old", "root": map[string]any{
				"id": "t11b", "type": "block", "content": map[string]any{"terminal": "t11b"}}},
		},
	})
	spaces := []json.RawMessage{initSpace}
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		switch method {
		case "doc.get":
			mu.Lock()
			defer mu.Unlock()
			vals := make([]any, 0, len(spaces))
			for _, raw := range spaces {
				vals = append(vals, raw)
			}
			return map[string]any{"version": version, "value": map[string]any{"spaces": vals}}, nil, true
		case "doc.set":
			var p struct {
				Version uint64 `json:"version"`
				Value   struct {
					Spaces []json.RawMessage `json:"spaces"`
				} `json:"value"`
			}
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			defer mu.Unlock()
			spaces = append([]json.RawMessage(nil), p.Value.Spaces...)
			version++
			return map[string]any{"version": version}, nil, true
		}
		return nil, nil, false
	}

	cloneTabs := func(tabs []*Tab) []*Tab {
		var cloneNode func(*Node) *Node
		cloneNode = func(n *Node) *Node {
			if n == nil {
				return nil
			}
			out := &Node{ID: n.ID, Vertical: n.Vertical, Ratio: n.Ratio}
			if n.Pane != nil {
				p := *n.Pane
				out.Pane = &p
				return out
			}
			out.A, out.B = cloneNode(n.A), cloneNode(n.B)
			return out
		}
		out := make([]*Tab, 0, len(tabs))
		for _, tb := range tabs {
			out = append(out, &Tab{ID: tb.ID, Title: tb.Title, SpaceID: tb.SpaceID,
				Root: cloneNode(tb.Root), Focus: tb.Focus, Zoom: tb.Zoom})
		}
		return out
	}
	ourTab := func() *Tab {
		return &Tab{ID: "tabA", Title: "work", Focus: "p1",
			Root: &Node{ID: "n1", Pane: &Pane{ID: "p1", Address: "t1"}}}
	}
	persisted := []*Tab{ourTab(), {ID: "tabDead", Title: "dead", Focus: "p2",
		Root: &Node{ID: "n2", Pane: &Pane{ID: "p2", Address: "t9"}}}}

	for restart := 0; restart < 3; restart++ {
		st, eng, _ := testStoreWithFakeCore(t, fc)
		before := cloneTabs(persisted)
		eng.do(func() {
			st.Terminals.Set([]Terminal{{Address: "t1", State: "live", Name: "t1", Cwd: "/work/proj"}})
			st.Layout.Restore(before, 0)
			st.listsLoaded = true
			st.requestDocSync()
		})
		waitEngine(t, eng, "restart doc sync", func() bool {
			return afValue(eng, func() bool { return st.docLoaded && !st.docBusy })
		})
		eng.do(func() { persisted = cloneTabs(st.Layout.Tabs) })

		mu.Lock()
		if len(spaces) != 1 {
			mu.Unlock()
			t.Fatalf("restart %d doc spaces = %d, want 1 (%s)", restart, len(spaces), spaces)
		}
		var sp docSpace
		if err := json.Unmarshal(spaces[0], &sp); err != nil {
			mu.Unlock()
			t.Fatal(err)
		}
		mu.Unlock()
		if sp.ID != officialID {
			t.Fatalf("restart %d space id = %q, want reused %s", restart, sp.ID, officialID)
		}
		if sp.Name != HerdrSpaceName || sp.Folder != "/work/proj" {
			t.Fatalf("restart %d space = %+v, want name %s folder /work/proj", restart, sp, HerdrSpaceName)
		}
		if len(sp.Tabs) != 1 {
			t.Fatalf("restart %d space tabs = %+v, want 1 live tab", restart, sp.Tabs)
		}
		if sp.Tabs[0].ID != "tabA" {
			t.Fatalf("restart %d tab id = %q, want tabA", restart, sp.Tabs[0].ID)
		}
		var terminals []string
		var walkDocTabs func(docNode)
		walkDocTabs = func(n docNode) {
			if n.Content != nil && n.Content.Terminal != nil && *n.Content.Terminal != "" {
				terminals = append(terminals, *n.Content.Terminal)
			}
			for _, c := range n.Children {
				walkDocTabs(c)
			}
		}
		walkDocTabs(sp.Tabs[0].Root)
		if len(terminals) != 1 || terminals[0] != "t1" {
			t.Fatalf("restart %d tab terminals = %v, want only t1", restart, terminals)
		}
	}

	// Terminal labels carry the reused space ID, not the legacy bare one.
	foundLabel := false
	for _, raw := range fc.called("terminal.label", "t1") {
		p := decodeParams(t, raw)
		labels, _ := p["labels"].(map[string]any)
		if labels[labelHerdrSpace] == officialID {
			foundLabel = true
		}
	}
	if !foundLabel {
		t.Fatal("terminal.label never used the reused HerdrGo space id")
	}
}

// A terminal present in two document spaces (Herdr.app's and a polluted
// HerdrGo copy) is adopted once, from its own space, with no "where"
// sequence number as title, and is not written back into ownSpace().
func TestDocDedupesTerminalAcrossSpaces(t *testing.T) {
	fc := newStoreFakeCore(t)
	blockDoc := func(terminal string) map[string]any {
		return map[string]any{
			"id": "n-" + terminal, "type": "block",
			"content": map[string]any{"terminal": terminal},
		}
	}
	doc := map[string]any{
		"version": 661,
		"value": map[string]any{"spaces": []any{
			map[string]any{
				"id": "sp6f9117", "name": HerdrSpaceName, "folder": "/Users/sternelee",
				"tabs": []any{map[string]any{"id": "tab5003", "name": "1", "root": blockDoc("t10r")}},
			},
			map[string]any{
				"id": "sp9879", "name": "", "folder": "/Users/sternelee",
				"tabs": []any{map[string]any{"id": "tb1861495", "name": "", "root": blockDoc("t10r")}},
			},
		}},
	}
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		if method == "doc.get" {
			return doc, nil, true
		}
		return nil, nil, false
	}
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]Terminal{{
			Address: "t10r", State: "live", Name: "t10r", Cwd: "/tmp/foreign",
			Labels: []hc.Label{
				{Key: labelHerdrSpace, Value: "sp9879"},
				{Key: labelHerdrTab, Value: "tb1861495"},
				{Key: labelWhere, Value: "PinPon / 1"},
			},
		}})
		st.listsLoaded = true
		st.loadDoc()
	})
	waitEngine(t, eng, "doc layout adopted", func() bool {
		return afValue(eng, func() bool { return st.docLoaded && !st.docBusy })
	})
	eng.do(func() {
		count := 0
		var adopted *Tab
		for _, tab := range st.Layout.Tabs {
			if PaneByAddress(tab, "t10r") != nil {
				count++
				adopted = tab
			}
		}
		if count != 1 {
			t.Fatalf("layout has %d tabs showing t10r, want 1: %+v", count, st.Layout.Tabs)
		}
		if adopted.ID != "tb1861495" || adopted.Title != "" {
			t.Fatalf("adopted tab = %+v, want Herdr.app's tb1861495 with empty title", adopted)
		}
		sp := st.ownSpace()
		if len(sp.Tabs) != 0 {
			t.Fatalf("ownSpace tabs = %+v, want t10r not claimed", sp.Tabs)
		}
		home, _ := os.UserHomeDir()
		if sp.Folder != home {
			t.Fatalf("ownSpace folder = %q, want home %q (not foreign terminal cwd)", sp.Folder, home)
		}
		// Even a local own-space tab showing the foreign terminal is not
		// written into the shared document.
		st.Layout.Tabs = append(st.Layout.Tabs, &Tab{
			ID: "ownbad", SpaceID: "", Focus: "pown",
			Root: &Node{ID: "nown", Pane: &Pane{ID: "pown", Address: "t10r"}},
		})
		if sp := st.ownSpace(); len(sp.Tabs) != 0 {
			t.Fatalf("ownSpace tabs = %+v, want foreign-terminal tab discarded", sp.Tabs)
		}
	})
}
