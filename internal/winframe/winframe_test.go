package winframe

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

var (
	mainDisplay = core.DisplayInfo{ID: "1", Main: true, VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 33}, Size: core.Size{Width: 1678, Height: 1084}}}
	sideDisplay = core.DisplayInfo{ID: "2", VisibleFrame: core.Bounds{Origin: core.Point{X: 1678, Y: 0}, Size: core.Size{Width: 1920, Height: 1050}}}
)

func TestWorkAreaPicksTheDisplayHoldingTheWindow(t *testing.T) {
	for _, tc := range []struct {
		name string
		cur  core.WindowFrame
		want core.Bounds
	}{
		{"an unplaced window takes the main display", core.WindowFrame{}, mainDisplay.VisibleFrame},
		{"a window mostly on the side display fills that", core.WindowFrame{X: 1700, Y: 10, Width: 1200, Height: 800}, sideDisplay.VisibleFrame},
		{"a window mostly on the main display fills that", core.WindowFrame{X: 400, Y: 200, Width: 1200, Height: 800}, mainDisplay.VisibleFrame},
	} {
		got, ok := workArea([]core.DisplayInfo{mainDisplay, sideDisplay}, tc.cur)
		if !ok {
			t.Fatalf("%s: no work area", tc.name)
		}
		if got.X != tc.want.Origin.X || got.Y != tc.want.Origin.Y || got.Width != tc.want.Size.Width || got.Height != tc.want.Size.Height || !got.Move {
			t.Fatalf("%s: got frame %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestWorkAreaWithoutDisplays(t *testing.T) {
	for _, tc := range []struct {
		name     string
		displays []core.DisplayInfo
	}{
		{"none", nil},
		{"a display without a visible frame", []core.DisplayInfo{{ID: "1", Main: true}}},
	} {
		if got, ok := workArea(tc.displays, core.WindowFrame{}); ok {
			t.Fatalf("%s: offered a frame %+v", tc.name, got)
		}
	}
}

func TestWorkAreaRefusesPhones(t *testing.T) {
	t.Setenv("HERDR_DEMO", "")
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		if _, ok := WorkArea(cx); ok {
			t.Error("a phone was offered a work area")
		}
		return core.Text{Content: "x"}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, Displays: []core.DisplayInfo{mainDisplay}}))
	app.Settle()
}

// Settle sets the frame at once and again on the next tick, so a frame
// set from a view's first render holds after the platform attaches the
// window and re-sizes it from its content.
func TestSettleSetsFrameTwice(t *testing.T) {
	clock := &core.ManualClock{}
	frame := core.WindowFrame{X: 10, Y: 33, Move: true, Width: 1200, Height: 800}
	var sets []core.WindowFrame
	set := func(f core.WindowFrame) { sets = append(sets, f) }
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		settle(frame, set, cx.AfterFunc)
		return core.Text{Content: "x"}
	}, nsgotest.Clock(clock))
	app.Settle()
	if len(sets) != 1 || sets[0] != frame {
		t.Fatalf("first set: got %+v", sets)
	}
	clock.Advance(settleDelay)
	app.Settle()
	if len(sets) != 2 || sets[1] != frame {
		t.Fatalf("after the delay: got %+v, want the frame set twice", sets)
	}
}
