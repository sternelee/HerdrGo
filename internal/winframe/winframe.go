// Package winframe places desktop windows reliably.
//
// A window's frame set from a view's first render does not always hold:
// the platform sizes a window from its content when it first attaches
// (AppKit does), which undoes the frame and leaves the window short or
// displaced. Settle sets a frame again once the window is up, so it holds.
package winframe

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// settleDelay is how long Settle waits before setting the frame again:
// past the platform's first attach, soon enough that the window never
// shows at the wrong size for long.
const settleDelay = 50 * time.Millisecond

// Settle places cx's window at frame and sets the frame again on the next
// tick, after the platform has attached the window. Call it from a view's
// render (the scope's AfterFunc is bound to it) or from a startup effect.
func Settle(cx *core.Scope, frame core.WindowFrame) {
	settle(frame, func(f core.WindowFrame) { desktop.SetWindowFrame(cx, f) }, cx.AfterFunc)
}

// settle is Settle over a given setter and timer.
func settle(frame core.WindowFrame, set func(core.WindowFrame), after func(time.Duration, func()) (stop func() bool)) {
	set(frame)
	after(settleDelay, func() { set(frame) })
}

// WorkArea is the visible frame of the display a window should fill: the
// one holding most of the window's current frame, or the main display
// when the window is not placed yet. It returns false on a phone, in
// full screen (where the platform owns the frame), or where no display
// reports a visible frame (Wayland, a headless test host).
func WorkArea(cx *core.Scope) (core.WindowFrame, bool) {
	env := cx.Env()
	if env.Idiom() == core.IdiomPhone || env.FullScreen() {
		return core.WindowFrame{}, false
	}
	return workArea(env.Displays(), env.WindowFrame())
}

// workArea is WorkArea over given displays and a current frame.
func workArea(displays []core.DisplayInfo, cur core.WindowFrame) (core.WindowFrame, bool) {
	best, bestOverlap := -1, core.Points(0)
	for i, d := range displays {
		v := d.VisibleFrame
		if v.Size.Height <= 0 {
			continue
		}
		ox := overlap(cur.X, cur.Width, v.Origin.X, v.Size.Width)
		oy := overlap(cur.Y, cur.Height, v.Origin.Y, v.Size.Height)
		if ox*oy > bestOverlap {
			best, bestOverlap = i, ox*oy
		}
	}
	if best < 0 {
		for i, d := range displays {
			if d.Main && d.VisibleFrame.Size.Height > 0 {
				best = i
				break
			}
		}
		if best < 0 {
			return core.WindowFrame{}, false
		}
	}
	v := displays[best].VisibleFrame
	return core.WindowFrame{X: v.Origin.X, Y: v.Origin.Y, Move: true, Width: v.Size.Width, Height: v.Size.Height}, true
}

// overlap is how much of a span of the given start and length lies in
// another, 0 when either has no length.
func overlap(a core.Points, alen core.Points, b core.Points, blen core.Points) core.Points {
	if alen <= 0 || blen <= 0 {
		return 0
	}
	return max(0, min(a+alen, b+blen)-max(a, b))
}

// FillWorkArea places cx's window over the whole work area of its screen,
// the menu bar and Dock (or their equivalents) keeping theirs, and settles
// it. WindowMaximized alone zooms a macOS window only to its standard
// state, whose height is the content's own, so a window opened that way
// comes up short of the screen's bottom; the display's visible frame is
// exact. It does nothing where WorkArea has no display to offer.
func FillWorkArea(cx *core.Scope) {
	frame, ok := WorkArea(cx)
	if !ok {
		return
	}
	Settle(cx, frame)
}
