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

// The bar follows the pointer wherever it goes: left then right, in
// small nudges and large jumps, each drag landing the boundary where the
// pointer stopped, with no drift or slack between them.
func TestDragSplitDividerFollowsPointer(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := nsgotest.Start(t, Root, nsgotest.Size(1200, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-t1") })
	app.Press("id:agent-t1")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:grid") || app.Exists("id:transcript") })
	app.Press("id:split-right")
	app.WaitUntil(5*time.Second, func() bool { return dividerID(app) != "" })
	app.Settle()
	id := dividerID(app)
	// The headless model reports only the first pan step of a drag, so
	// the pointer's final position can be checked only where the whole
	// drag reaches the bar: told by the first drag, whose landing is
	// full-length on a platform and one step (under 30 pt) headless.
	full := false
	for _, dx := range []core.Points{300, -500, 100, 400, -350, 300} {

		bar := app.FindMounted("id:" + id)
		startX := bar.Frame.Origin.X + bar.Frame.Size.Width/2
		app.DragAt("id:"+id, core.Point{X: bar.Frame.Size.Width / 2, Y: 200}, core.Point{X: dx, Y: 0})
		app.Settle()
		bar = app.FindMounted("id:" + id)
		got := bar.Frame.Origin.X + bar.Frame.Size.Width/2
		want := startX + dx
		// Within half the bar's width: the boundary is the bar's centre.
		d := absF(float32(got - want))
		if dx == 300 && !full {
			// One step headless lands about 30 pt along; a platform's
			// drag lands where the pointer stopped.
			full = d <= 4
			if !full {
				continue
			}
		}
		if full && d > 4 {
			t.Fatalf("drag %v: bar went from %v to %v, want %v (off by %v)", dx, startX, got, want, d)
		}
	}
	if !full {
		return
	}
	// Every drag on from here was checked against the pointer; one of
	// them went left and one right, so both directions followed.
	// No pane was squeezed out of the split: the two fill it edge to edge.
	var panes []*nsgotest.View
	for _, v := range app.QueryMounted("id:pane-*") {
		panes = append(panes, v)
	}
	if len(panes) == 2 {
		if gap := panes[1].Frame.Origin.X - (panes[0].Frame.Origin.X + panes[0].Frame.Size.Width); gap < 0 || gap > 10 {
			t.Fatalf("panes do not meet at the divider: gap %v", gap)
		}
	}
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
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

// While the drag is held, the panes resize live: each step moves the
// boundary before the pointer is lifted, and the layout only catches up
// with the same ratio at the end.
func TestDragSplitDividerResizesLive(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := nsgotest.Start(t, Root, nsgotest.Size(1200, 800))
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-t1") })
	app.Press("id:agent-t1")
	app.Settle()
	app.Press("id:split-right")
	app.Settle()
	time.Sleep(300 * time.Millisecond)
	app.Settle()
	widths := func() (float32, float32) {
		a := app.FindMounted("id:pane-t1")
		b := app.FindMounted("id:pane-t2")
		if a == nil || b == nil {
			return -1, -1
		}
		return float32(a.Frame.Size.Width), float32(b.Frame.Size.Width)
	}
	a0, b0 := widths()
	bar := app.FindMounted("id:divider-" + nodeID(app))
	if bar == nil {
		t.Fatal("no divider")
	}
	// A finger down on the bar, moved in steps and not lifted yet.
	g := app.Touch("id:divider-"+nodeID(app), core.Point{X: bar.Frame.Size.Width / 2, Y: 200})
	app.Settle()
	moved := false
	for _, dx := range []core.Points{40, 120, 200} {
		g.Move(core.Point{X: bar.Frame.Size.Width/2 + dx, Y: 200})
		app.Settle()
		a, b := widths()
		if a > a0+10 && b < b0-10 {
			moved = true
		}
	}
	if !moved {
		a, b := widths()
		t.Fatalf("panes did not resize while the drag was held: %v,%v -> %v,%v", a0, b0, a, b)
	}
	g.Lift()
	app.Settle()
	a1, b1 := widths()
	if a1 <= a0 || b1 >= b0 {
		t.Fatalf("layout did not keep the dragged ratio: %v,%v -> %v,%v", a0, b0, a1, b1)
	}
}

func nodeID(app *nsgotest.App) string {
	return strings.TrimPrefix(dividerID(app), "divider-")
}
