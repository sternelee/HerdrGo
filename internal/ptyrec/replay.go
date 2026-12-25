package ptyrec

// Sink is what a recording feeds: the bytes a program wrote, and the size
// its screen took.
type Sink interface {
	// Feed gives the emulator bytes a program wrote.
	Feed(p []byte)
	// Resize gives the screen another size, as a view's box changing does.
	Resize(cols, rows int)
}

// Target is a Sink whose screen can be read as a Snapshot.
type Target interface {
	Sink
	// Snapshot is the screen as the emulator holds it now.
	Snapshot() Snapshot
}

// Replay feeds a recording to a target in order, calling visit at each
// checkpoint with the event and the screen the target shows. It returns how
// many checkpoints it visited.
//
// A checkpoint whose Snap is nil (a capture that has no oracle yet) is
// still visited, with a zero Snapshot: the caller decides what to do about
// a checkpoint with nothing to compare against.
func (r *Recording) Replay(t Target, visit func(ev Event, got Snapshot)) int {
	return r.ReplayInto(t, func(ev Event) {
		if visit != nil {
			visit(ev, t.Snapshot())
		}
	})
}

// ReplayInto feeds a recording to a sink, calling visit at each checkpoint
// with the event: for an emulator whose cells cannot be read as a Snapshot,
// which reads its screen another way.
func (r *Recording) ReplayInto(s Sink, visit func(ev Event)) int {
	seen := 0
	for _, ev := range r.Events {
		switch ev.Kind {
		case KindResize:
			s.Resize(ev.Cols, ev.Rows)
		case KindOut:
			s.Feed(ev.Data)
		case KindSnap:
			seen++
			if visit != nil {
				visit(ev)
			}
		}
	}
	return seen
}
