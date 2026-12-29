package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"sternelee/herdr-go/internal/herd"
)

// Dragging the split divider moves the boundary: a pan that starts on the
// bar and travels well beyond it still resizes, as the platform tracks
// the gesture rather than the pointer staying on an 8pt bar.
func TestDragSplitDivider(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	simulated := true
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		simulated = cx.Env().Simulated()
		return Root(cx)
	}, nsgotest.Size(1200, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-t1") })
	app.Press("id:agent-t1")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:grid") || app.Exists("id:transcript") })
	app.Press("id:split-right")
	app.WaitUntil(5*time.Second, func() bool { return dividerID(app) != "" })
	app.Settle()
	id := dividerID(app)
	if id == "" {
		t.Fatal("no divider after the split")
	}
	bar := app.FindMounted("id:" + id)
	if bar == nil {
		t.Fatal("divider not mounted")
	}
	ratio := func() float32 {
		var r float32
		app.Post(func() {
			for _, tab := range lastRootStore.Layout.Tabs {
				for _, n := range splitNodes(tab) {
					if n.ID == strings.TrimPrefix(id, "divider-") {
						r = n.Ratio
					}
				}
			}
		})
		app.Settle()
		return r
	}
	before := ratio()
	// Press on the grip at the bar's centre and drag far to the right in
	// steps that leave the bar's few points at once: the bar keeps the
	// drag and the split follows the pointer to the end. (A target
	// platform reports the drag as the real mouse would, as a pan the
	// bar tracks; the headless model reports only the first pan step,
	// so there the drag is checked to have begun.)
	width := bar.Frame.Size.Width
	splitW := float32(0)
	if p := bar.Parent; p != nil {
		splitW = float32(p.Frame.Size.Width)
	}
	app.DragAt("id:"+id, core.Point{X: width / 2, Y: 200},
		core.Point{X: 40, Y: 0}, core.Point{X: 120, Y: 0}, core.Point{X: 200, Y: 0})
	app.Settle()
	after := ratio()
	if simulated {
		if after <= before {
			t.Fatalf("drag did not begin resizing the split: ratio %v -> %v", before, after)
		}
		return
	}
	// On the platform the whole drag reached the bar: 200 points of the
	// split's width moved the boundary.
	if want := before + 200/splitW; after < want-0.03 {
		t.Fatalf("drag moved the split to %v, want about %v", after, want)
	}
}

func dividerID(app *nsgotest.App) string {
	var id string
	app.Post(func() {
		if tab := lastRootStore.Layout.ActiveTab(); tab != nil {
			for _, n := range splitNodes(tab) {
				id = "divider-" + n.ID
				return
			}
		}
	})
	app.Settle()
	return id
}

func splitNodes(tab *herd.Tab) []*herd.Node {
	var out []*herd.Node
	var walk func(n *herd.Node)
	walk = func(n *herd.Node) {
		if n == nil || n.Pane != nil {
			return
		}
		out = append(out, n)
		walk(n.A)
		walk(n.B)
	}
	walk(tab.Root)
	return out
}
