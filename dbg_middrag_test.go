package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDbgMidDrag(t *testing.T) {
	t.Setenv("HERDR_DEMO", "1")
	t.Setenv("HERDR_RELAY", "off")
	t.Setenv("HERDR_LAN", "off")
	app := nsgotest.Start(t, Root, nsgotest.Size(1200, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:agent-t1") })
	app.Press("id:agent-t1")
	app.Settle()
	app.Press("id:split-right")
	app.Settle()
	time.Sleep(400 * time.Millisecond)
	app.Settle()
	id := dividerID(app)
	bar := app.FindMounted("id:" + id)
	startX := bar.Frame.Origin.X + bar.Frame.Size.Width/2
	logPanes(t, app, "before")
	app.MouseDownAt("id:"+id, core.Point{X: bar.Frame.Size.Width / 2, Y: 200}, core.MouseButtonLeft)
	app.Settle()
	// Move in small steps like a real drag; the pan tracks the pointer.
	for _, dx := range []core.Points{20, 60, 120, 200, 300} {
		app.HoverAt("id:workspace-area", core.Point{X: startX + dx, Y: 200})
		app.Settle()
	}
	time.Sleep(200 * time.Millisecond)
	app.Settle()
	logPanes(t, app, "mid-drag")
	app.Screenshot("desktop/dbg-middrag")
	app.MouseUpAt("id:workspace-area", core.Point{X: startX + 300, Y: 200}, core.MouseButtonLeft)
	app.Settle()
	time.Sleep(300 * time.Millisecond)
	app.Settle()
	logPanes(t, app, "after lift")
}

func logPanes(t *testing.T, app *nsgotest.App, when string) {
	for _, v := range app.QueryMounted("id:pane-*") {
		t.Logf("%s: pane %s x=%v w=%v", when, v.Props.TestID, v.Frame.Origin.X, v.Frame.Size.Width)
	}
	for _, v := range app.QueryMounted("id:divider-*") {
		t.Logf("%s: divider x=%v", when, v.Frame.Origin.X)
	}
}
