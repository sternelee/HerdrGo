package herd

import (
	"encoding/json"
	"sync"
	"testing"

	"sternelee/herdr-go/internal/hc"
)

// fakeCoreDefaultCwd hooks terminal.run the way the real core behaves: a
// missing cwd falls back to "/", and records the effective folder.
func fakeCoreDefaultCwd(fc *storeFakeCore) func() []string {
	var mu sync.Mutex
	var effective []string
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		if method != "terminal.run" {
			return nil, nil, false
		}
		var p struct {
			Cwd string `json:"cwd"`
		}
		_ = json.Unmarshal(params, &p)
		cwd := p.Cwd
		if cwd == "" {
			cwd = "/"
		}
		mu.Lock()
		effective = append(effective, cwd)
		mu.Unlock()
		return map[string]any{}, nil, true
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), effective...)
	}
}

// A new tab from the tab bar's + starts in a real folder, never left to the
// core's own working directory ("/").
func TestNewTabSendsAFolder(t *testing.T) {
	fc := newStoreFakeCore(t)
	effective := fakeCoreDefaultCwd(fc)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() { st.NewTab() })
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	p := decodeParams(t, fc.called("terminal.run", "")[0])
	cwd, _ := p["cwd"].(string)
	if cwd == "" || cwd == "/" {
		t.Fatalf("terminal.run cwd = %q, want a real folder", cwd)
	}
	if got := effective(); len(got) != 1 || got[0] == "" || got[0] == "/" {
		t.Fatalf("core-effective cwd = %v, want a real folder, not /", got)
	}
}

// The new tab inherits the focused terminal's folder, read before the tab
// switch leaves the pane empty.
func TestNewTabInheritsFocusedFolder(t *testing.T) {
	fc := newStoreFakeCore(t)
	effective := fakeCoreDefaultCwd(fc)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Layout.Tabs = []*Tab{
			{ID: "tabA", Root: &Node{ID: "n1", Pane: &Pane{ID: "p1", Address: "t1"}}, Focus: "p1"},
		}
		st.Layout.Active = 0
		st.Terminals.Set([]hc.Terminal{{Address: "t1", State: "live", Cwd: "/work/proj"}})
		st.NewTab()
	})
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	p := decodeParams(t, fc.called("terminal.run", "")[0])
	if got, _ := p["cwd"].(string); got != "/work/proj" {
		t.Fatalf("terminal.run cwd = %q, want /work/proj", got)
	}
	if got := effective(); len(got) != 1 || got[0] != "/work/proj" {
		t.Fatalf("core-effective cwd = %v, want /work/proj", got)
	}
}

// The + button on a tab whose focused pane is still empty falls back to the
// current space's folder in the shared document, and the new tab inherits
// that space rather than being forced into herdrgo.
func TestNewTabInheritsSpaceFolderAndSpaceID(t *testing.T) {
	const (
		spaceID  = "sp9879b8e222a0e6d770a048992bf199d6"
		spaceDir = "/Users/sternelee/pinpon"
	)
	fc := newStoreFakeCore(t)
	var mu sync.Mutex
	var effective []string
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		switch method {
		case "doc.get":
			return map[string]any{
				"version": 661,
				"value": map[string]any{"spaces": []any{
					map[string]any{"id": spaceID, "name": "sternelee", "folder": spaceDir, "tabs": []any{}},
				}},
			}, nil, true
		case "terminal.run":
			var p struct {
				Cwd string `json:"cwd"`
			}
			_ = json.Unmarshal(params, &p)
			cwd := p.Cwd
			if cwd == "" {
				cwd = "/"
			}
			mu.Lock()
			effective = append(effective, cwd)
			mu.Unlock()
			return map[string]any{}, nil, true
		}
		return nil, nil, false
	}
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.listsLoaded = true
		st.loadDoc()
	})
	waitEngine(t, eng, "doc loaded", func() bool {
		return afValue(eng, func() bool { return st.docLoaded && !st.docBusy })
	})
	var newTabID string
	eng.do(func() {
		st.Layout.Tabs = []*Tab{
			{ID: "tabA", SpaceID: spaceID, Root: &Node{ID: "n1", Pane: &Pane{ID: "p1"}}, Focus: "p1"},
		}
		st.Layout.Active = 0
		st.NewTab()
		newTabID = st.Layout.Tabs[len(st.Layout.Tabs)-1].ID
	})
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	raw := fc.called("terminal.run", "")[0]
	p := decodeParams(t, raw)
	cwd, _ := p["cwd"].(string)
	if cwd != spaceDir {
		t.Fatalf("terminal.run cwd = %q, want space folder %q", cwd, spaceDir)
	}
	mu.Lock()
	gotEffective := append([]string(nil), effective...)
	mu.Unlock()
	if len(gotEffective) != 1 || gotEffective[0] != spaceDir {
		t.Fatalf("core-effective cwd = %v, want %q (not /)", gotEffective, spaceDir)
	}
	labels, _ := p["labels"].(map[string]any)
	if labels[labelHerdrSpace] != spaceID || labels[labelHerdrTab] != newTabID {
		t.Fatalf("terminal.run labels = %v, want herdr.space=%s tab=%s", labels, spaceID, newTabID)
	}
	eng.do(func() {
		tab := st.Layout.ActiveTab()
		if tab == nil || tab.ID != newTabID || tab.SpaceID != spaceID {
			t.Fatalf("new tab = %+v, want SpaceID inherited as %s", tab, spaceID)
		}
	})
}
