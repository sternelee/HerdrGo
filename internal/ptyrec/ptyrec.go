// Package ptyrec records what a program wrote to a real pseudo-terminal —
// the bytes as they came, the resizes around them, the keys that drove
// them — and replays that into a terminal emulator to compare its screen,
// cell for cell, with the screen an independent emulator showed for the
// same bytes.
//
// A recording is a JSON file of format herdrgo-ptyrec/1: the size it
// starts at, then events in order, each with the milliseconds since the
// recording began:
//
//	resize  cols, rows            the screen took another size
//	out     data                  bytes the program wrote, as one chunk
//	in      data                  keys sent to the program (not replayed:
//	                               the screen sees them as the program's
//	                               own echo and repaint)
//	snap    name, snap, strict    a checkpoint: the oracle's screen
//
// The chunks are the ones a read from the pseudo-terminal returned, so an
// emulator under test meets an escape sequence or a UTF-8 character split
// across chunks the way it would on a live attach.
//
// A snapshot holds the grid (see Cell) and the cursor, from an oracle that
// is neither of the emulators being compared, and, when one was at hand,
// the lines of text a real terminal showed for the same bytes, which is
// what arbitrates a cell-level difference. Checkpoints that no emulator
// can be held to — the moment after a resize, before the program repaints,
// where reflowing, padding and dropping are all defensible — are marked
// not strict and held to Check instead.
package ptyrec

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Format is the recording format this package reads and writes.
const Format = "herdrgo-ptyrec/1"

// The kinds of event a recording holds.
const (
	KindResize = "resize"
	KindOut    = "out"
	KindIn     = "in"
	KindSnap   = "snap"
)

// Event is one thing that happened while recording.
type Event struct {
	TMs int64 `json:"t"`
	// Kind is resize, out, in or snap.
	Kind string `json:"kind"`
	// Data is the bytes of an out or in event.
	Data []byte `json:"data,omitempty"`
	// Cols and Rows are the size of a resize.
	Cols int `json:"cols,omitempty"`
	Rows int `json:"rows,omitempty"`
	// Name is a checkpoint's name.
	Name string `json:"name,omitempty"`
	// Strict is whether a checkpoint is compared cell for cell; unset
	// means it is.
	Strict *bool `json:"strict,omitempty"`
	// Note says why a checkpoint is not strict.
	Note string `json:"note,omitempty"`
	// Snap is the oracle's screen at a checkpoint.
	Snap *Snapshot `json:"snap,omitempty"`
}

// IsStrict reports whether a checkpoint is compared cell for cell.
func (e Event) IsStrict() bool { return e.Strict == nil || *e.Strict }

// Recording is a recorded stream and its checkpoints.
type Recording struct {
	Format string `json:"format"`
	Name   string `json:"name"`
	// Source is where the bytes came from: a local pseudo-terminal, or a
	// herdr-core attach.
	Source string `json:"source,omitempty"`
	// Oracle is the emulator that gave the snapshots.
	Oracle string `json:"oracle,omitempty"`
	// Cols and Rows are the size the recording starts at.
	Cols int `json:"cols"`
	Rows int `json:"rows"`

	Events []Event `json:"events"`
}

// Checkpoints are the recording's snap events, in order.
func (r *Recording) Checkpoints() []Event {
	var out []Event
	for _, ev := range r.Events {
		if ev.Kind == KindSnap {
			out = append(out, ev)
		}
	}
	return out
}

// Load reads a recording.
func Load(path string) (*Recording, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Recording
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if r.Format != Format {
		return nil, fmt.Errorf("%s: format %q, want %q", filepath.Base(path), r.Format, Format)
	}
	if len(r.Events) == 0 || r.Events[0].Kind != KindResize {
		return nil, fmt.Errorf("%s: a recording starts with a resize", filepath.Base(path))
	}
	for i := range r.Events {
		ev := &r.Events[i]
		if ev.Kind == KindSnap && ev.Snap != nil {
			// Rows is part of the size in a resize event and of the
			// snapshot in a checkpoint; keep the JSON flat and the
			// structs honest.
			ev.Cols, ev.Rows = ev.Snap.Cols, ev.Snap.Rows
		}
	}
	return &r, nil
}

// Save writes a recording.
func (r *Recording) Save(path string) error {
	r.Format = Format
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// Names lists the recordings in a directory, by the name of their file
// without the extension, sorted.
func Names(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ptyrec.json") {
			continue
		}
		out = append(out, strings.TrimSuffix(e.Name(), ".ptyrec.json"))
	}
	sort.Strings(out)
	return out, nil
}

// LoadDir reads every recording in a directory, by name.
func LoadDir(dir string) (map[string]*Recording, error) {
	names, err := Names(dir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*Recording, len(names))
	for _, n := range names {
		r, err := Load(filepath.Join(dir, n+".ptyrec.json"))
		if err != nil {
			return nil, err
		}
		out[n] = r
	}
	return out, nil
}
