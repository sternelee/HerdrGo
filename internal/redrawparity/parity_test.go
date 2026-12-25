package redrawparity

// The recordings in internal/ptyrec/testdata are what a program wrote to a
// real pseudo-terminal, with the resizes and the keys around it, and the
// screen an independent emulator showed for the same bytes at each
// checkpoint. This replays them into the emulator the app ships —
// base/terminal, which is libghostty's — and holds its screen against that
// one.
//
// libghostty keeps its cells behind base/terminal's internal package, so its
// screen is read as the VT sequences Terminal.VT gives, which restore the
// screen and its modes in another terminal of the same size. Those are
// decoded by the oracle that gave the recordings their cells (pyte, in
// tools/ptyrec/check.py), which is the same road the app's own screen goes
// down: a herdr-core attach paints a terminal with sequences another
// terminal wrote.
//
// The decoding needs pyte, so the cell-level comparison runs when
// PTYREC_PYTHON names a python that has it; the replay itself, and the size
// the screen takes at each checkpoint, run always.

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/base/terminal"

	"sternelee/herdr-go/internal/ptyrec"
)

// recordings is where the fixtures are, and where the emulator's screens are
// written for the checker.
const (
	recordings = "../ptyrec/testdata"
	checker    = "../../tools/ptyrec/check.py"
)

// deadConn is a session that says nothing: the emulator is fed by hand.
type deadConn struct{ closed chan struct{} }

func (d *deadConn) Read(p []byte) (int, error) {
	<-d.closed
	return 0, os.ErrClosed
}

func (d *deadConn) Write(p []byte) (int, error) { return len(p), nil }

func (d *deadConn) Close() error {
	select {
	case <-d.closed:
	default:
		close(d.closed)
	}
	return nil
}

// shipped is the emulator as ptyrec drives it.
type shipped struct {
	term *terminal.Terminal
}

func newShipped(t *testing.T) *shipped {
	t.Helper()
	term, err := terminal.New(terminal.Options{
		Conn:       &deadConn{closed: make(chan struct{})},
		Scrollback: -1,
	})
	if err != nil {
		t.Skipf("no emulator on this machine: %v", err)
	}
	t.Cleanup(func() { term.Close() })
	return &shipped{term: term}
}

func (s *shipped) Feed(p []byte) { s.term.Feed(p) }

func (s *shipped) Resize(cols, rows int) { s.term.Resize(cols, rows) }

func (s *shipped) Size() (int, int) { return s.term.Size() }

// Screen is the screen as VT sequences that restore it in a terminal of the
// same size.
func (s *shipped) Screen() []byte { return s.term.VT() }

// A recording replays into the emulator without complaint, and the screen
// takes the size each checkpoint was taken at: the resize path is where a
// remote session's screen is lost.
func TestRecordingsReplayIntoTheShippedEmulator(t *testing.T) {
	names := recordingNames(t)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			r := load(t, name)
			target := newShipped(t)
			checkpoints := 0
			r.ReplayInto(target, func(ev ptyrec.Event) {
				checkpoints++
				if ev.Snap == nil {
					t.Errorf("%s: no screen recorded", ev.Name)
					return
				}
				cols, rows := target.Size()
				if cols != ev.Snap.Cols || rows != ev.Snap.Rows {
					t.Errorf("%s: the screen is %d×%d, want %d×%d",
						ev.Name, cols, rows, ev.Snap.Cols, ev.Snap.Rows)
				}
				if len(target.Screen()) == 0 {
					t.Errorf("%s: the emulator gave no screen", ev.Name)
				}
			})
			if checkpoints == 0 {
				t.Fatal("the recording has no checkpoints")
			}
		})
	}
}

// The screen the emulator shows for a recording is the screen the oracle
// showed for it, cell for cell, with the cursor where the oracle had it.
func TestRecordingsMatchTheOracle(t *testing.T) {
	python := os.Getenv("PTYREC_PYTHON")
	if python == "" {
		t.Skip("set PTYREC_PYTHON to a python with pyte to compare cells; " +
			"tools/ptyrec/README.md says how")
	}
	names := recordingNames(t)
	dir := t.TempDir()
	var manifest []screen
	for _, name := range names {
		t.Run(name+"/screens", func(t *testing.T) {
			r := load(t, name)
			target := newShipped(t)
			r.ReplayInto(target, func(ev ptyrec.Event) {
				if ev.Snap == nil {
					return
				}
				path := filepath.Join(dir, name+"--"+ev.Name+".vt")
				if err := os.WriteFile(path, target.Screen(), 0o644); err != nil {
					t.Fatal(err)
				}
				manifest = append(manifest, screen{
					Recording: name, Checkpoint: ev.Name,
					Cols: ev.Snap.Cols, Rows: ev.Snap.Rows,
					VT: path,
				})
			})
		})
	}
	if len(manifest) == 0 {
		t.Fatal("no screens to compare")
	}
	sortScreens(manifest)
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, "screens.json")
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, python, checker, "--recordings", recordings, "--screens", manifestPath)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Log(string(out))
}

// screen is one checkpoint's screen as the emulator gave it.
type screen struct {
	Recording  string `json:"recording"`
	Checkpoint string `json:"checkpoint"`
	Cols       int    `json:"cols"`
	Rows       int    `json:"rows"`
	VT         string `json:"vt"`
}

func recordingNames(t *testing.T) []string {
	t.Helper()
	names, err := ptyrec.Names(recordings)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no recordings in internal/ptyrec/testdata")
	}
	return names
}

func load(t *testing.T, name string) *ptyrec.Recording {
	t.Helper()
	r, err := ptyrec.Load(filepath.Join(recordings, name+".ptyrec.json"))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func sortScreens(screens []screen) {
	for i := 1; i < len(screens); i++ {
		for j := i; j > 0 && screens[j].Recording+screens[j].Checkpoint <
			screens[j-1].Recording+screens[j-1].Checkpoint; j-- {
			screens[j], screens[j-1] = screens[j-1], screens[j]
		}
	}
}

// run runs the checker and returns what it wrote.
func run(t *testing.T, python, script string, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command(python, append([]string{script}, args...)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.Bytes(), err
}
