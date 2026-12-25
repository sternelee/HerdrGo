package herd

import (
	"testing"

	"sternelee/herdr-go/internal/hc"
)

// A new tab from the tab bar's + starts in a real folder, never left to the
// core's own working directory ("/").
func TestNewTabSendsAFolder(t *testing.T) {
	fc := newStoreFakeCore(t)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() { st.NewTab() })
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	p := decodeParams(t, fc.called("terminal.run", "")[0])
	cwd, _ := p["cwd"].(string)
	if cwd == "" || cwd == "/" {
		t.Fatalf("terminal.run cwd = %q, want a real folder", cwd)
	}
}

// The new tab inherits the focused terminal's folder, read before the tab
// switch leaves the pane empty.
func TestNewTabInheritsFocusedFolder(t *testing.T) {
	fc := newStoreFakeCore(t)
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
}
