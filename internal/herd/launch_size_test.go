package herd

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"sternelee/herdr-go/internal/hc"
)

// The outer box a pane is given, the terminal view padding (6x4 points) and
// the JetBrains Mono 12 pt cell (7.8x17 points) give the cell grid below.
const (
	testOuterW = 812
	testOuterH = 428
	testCellW  = 7.8
	testCellH  = 17.0
	testCols   = 102 // (812 - 2*6) / 7.8
	testRows   = 24  // (428 - 2*4) / 17
)

type launchSize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

type launchParams struct {
	Size *launchSize `json:"size"`
}

// hookCoreRunDefault makes terminal.run mimic the real core: an omitted
// size starts headless at 200x120. It records the effective size of each
// run.
func hookCoreRunDefault(fc *storeFakeCore) func() [][2]int {
	var mu sync.Mutex
	var effective [][2]int
	fc.hook = func(method string, params json.RawMessage) (any, map[string]any, bool) {
		if method != "terminal.run" {
			return nil, nil, false
		}
		var p launchParams
		_ = json.Unmarshal(params, &p)
		cols, rows := 200, 120 // the core's headless default
		if p.Size != nil {
			cols, rows = int(p.Size.Cols), int(p.Size.Rows)
		}
		mu.Lock()
		effective = append(effective, [2]int{cols, rows})
		mu.Unlock()
		return map[string]any{}, nil, true
	}
	return func() [][2]int {
		mu.Lock()
		defer mu.Unlock()
		return append([][2]int(nil), effective...)
	}
}

func setupSizedPane(t *testing.T, fc *storeFakeCore) (*Store, *afEngine) {
	t.Helper()
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.listsLoaded = true
		st.Terminals.Set([]hc.Terminal{{Address: "t1", State: "live", Cwd: "/work/proj"}})
		st.Layout.ApplyPreset("single", []string{"t1"})
		// What the view's OnLayout reports after subtracting its padding.
		st.sizes["t1"] = [2]int{testCols, testRows}
	})
	return st, eng
}

// NewTab, Split and NewAgent all carry the source pane's measured cell box
// as size, so the core does not start the program at its 200x120 default.
func TestLaunchesCarryPaneSize(t *testing.T) {
	cases := []struct {
		name string
		run  func(st *Store)
	}{
		{"NewTab", func(st *Store) { st.NewTab() }},
		{"Split", func(st *Store) {
			st.SplitPane(st.Layout.ActiveTab().Focus, false)
		}},
		{"NewAgent", func(st *Store) { st.NewAgent("claude", "/work/proj") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fc := newStoreFakeCore(t)
			effective := hookCoreRunDefault(fc)
			st, eng := setupSizedPane(t, fc)
			eng.do(func() { tc.run(st) })
			fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
			raw := fc.called("terminal.run", "")[0]
			var p launchParams
			if err := json.Unmarshal(raw, &p); err != nil {
				t.Fatalf("terminal.run params %s: %v", raw, err)
			}
			if p.Size == nil {
				t.Fatalf("terminal.run omitted size (core would start 200x120): %s", raw)
			}
			if int(p.Size.Cols) != testCols || int(p.Size.Rows) != testRows {
				t.Fatalf("size = %dx%d, want %dx%d (view formula with padding)", p.Size.Cols, p.Size.Rows, testCols, testRows)
			}
			got := effective()
			if len(got) != 1 || got[0] != [2]int{testCols, testRows} {
				t.Fatalf("core-effective size = %v, want [%d %d], not 200x120", got, testCols, testRows)
			}
		})
	}
}

// With no measured pane the size is omitted rather than inventing 200x120.
func TestLaunchOmitsUnknownSize(t *testing.T) {
	fc := newStoreFakeCore(t)
	effective := hookCoreRunDefault(fc)
	st, eng, _ := testStoreWithFakeCore(t, fc)
	eng.do(func() {
		st.Terminals.Set([]hc.Terminal{{Address: "t1", State: "live", Cwd: "/work/proj"}})
		st.Layout.ApplyPreset("single", []string{"t1"})
		st.NewTab()
	})
	fc.waitFor(t, "terminal.run", func() bool { return len(fc.called("terminal.run", "")) == 1 })
	var p launchParams
	_ = json.Unmarshal(fc.called("terminal.run", "")[0], &p)
	if p.Size != nil {
		t.Fatalf("unknown pane size sent %+v, want omitted", p.Size)
	}
	if got := effective(); len(got) != 1 || got[0] != [2]int{200, 120} {
		t.Fatalf("fake core effective size = %v, want its 200x120 default", got)
	}
}

// The attach request carries the same measured size and, once the view has
// reported its OnSizeChange (GridResized), a stale GridSize cannot resize
// the screen back or send another Resize frame.
func TestAttachUsesMeasuredSizeAndViewOwnsSize(t *testing.T) {
	h := newAFHarness(t)
	h.show("t7")
	// 800x420 points of content at 10x20-point cells -> 80x21.
	h.do(func() { h.store.GridSize("t7", 800, 420, 10, 20) })
	req := h.waitAttachN("t7", 1)
	if req.Cols != 80 || req.Rows != 21 {
		t.Fatalf("initial attach %+v, want 80x21 (content box without padding)", req)
	}
	conn := req.Conn
	if err := h.fc.replyAttach(conn, 1, "t7", 80, 21); err != nil {
		t.Fatalf("reply attach: %v", err)
	}
	h.waitStore("attached t7", func() bool { return h.store.GridStatus("t7") == "attached" })
	h.fc.wait(t, "initial focus", func() bool { return len(focusVals(h.fc.framesFor(conn))) == 1 })

	// Mount: the view reports the same cell grid.
	h.do(func() { h.store.GridResized("t7", 80, 21) })
	// A stale outer-box measurement arrives later; it must be ignored.
	h.do(func() { h.store.GridSize("t7", 812, 428, 10, 20) })
	h.do(func() { h.store.GridSize("t7", 90, 22, 10, 20) })
	time.Sleep(120 * time.Millisecond)
	h.idle()
	if got := h.dims("t7"); got != [2]int{80, 21} {
		t.Fatalf("screen dims after mount = %v, want [80 21]", got)
	}
	if rs := resizeDims(h.fc.framesFor(conn)); len(rs) != 0 {
		t.Fatalf("Resize frames after matching attach = %v, want none", rs)
	}
}
