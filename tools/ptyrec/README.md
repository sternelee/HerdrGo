# Recorded pty streams, and the screen they should leave

A redraw has to be judged against something. Alma's `.ansi` fixtures cannot
do it: they are static screens of SGR and line breaks, with no cursor
addressing and no erase in them, so fed to an emulator they say nothing about
a pending wrap or a resize. Alma's `herdr_*.golden` files cannot either: they
are its server's HTTP contract, not herdr-core's protocol. So the baseline is
recorded here, from a real pseudo-terminal, and it is cell by cell.

A recording is what a program wrote to a pty — the bytes as a read returned
them, so an escape sequence or a UTF-8 character can arrive split — with the
resizes and the keys around it, and at each checkpoint the screen an
independent emulator showed for those bytes, plus the lines of text a real
terminal (tmux) showed for them. A herdr-core attach paints a terminal with
exactly such bytes, so a recording replays the same road the app's own screen
goes down: `internal/redrawparity` feeds one to the emulator the app ships and
holds its screen against the oracle's.

## What is in a recording

`internal/ptyrec/testdata/*.ptyrec.json`, format `herdrgo-ptyrec/1`:

| recording | what it holds |
|---|---|
| `pendingwrap` | a line written to its last column: the next glyph wraps, a colour change does not make it wrap, a cursor move cancels the wait, autowrap off, and a line feed at the wait |
| `widecjk` | CJK, kana, hangul and fullwidth forms; a wide glyph that does not fit the rest of a line; half of one overwritten; a line of them erased; a combining mark joining one; emoji, where the emulators disagree about width |
| `resize` | a program that repaints itself: the screen as each resize left it, and what the repaint then shows, at 30×8 → 20×8 → 19×8 → 40×12 → 10×4 |
| `redraw` | a keyboard-driven redraw: a prompt and a suggestion list repainted per key, backspace included, a scroll region, the cursor hidden and shown |
| `sgr` | the attributes a cell carries, and the three ways a program names a colour |

Each checkpoint is either **strict** — compared cell for cell, with the cursor —
or **not**, and held to what no screen can be instead: a wide glyph cut by the
right edge, a continuation slot with no wide glyph before it, a cursor off the
screen. The moment after a resize, before the program repaints, is not strict,
because an emulator may reflow, pad or drop there and each can be right.

A cell is its glyph (with its combining marks), its width (2 for a wide glyph,
a continuation slot after it), its colours as a program asked for them
(`a0`..`a15` for the ANSI colours, `#rrggbb` for the rest), and the attributes
the oracle can see: bold, italic, underline, strike, reverse. Dim, blink and
which underline a cell has are out of the comparison, because one side or the
other cannot show them; a checkpoint that uses them is not strict and says so.
The alternate screen is not recorded at all: the oracle does not implement it.

## Recording again

```sh
python3 -m venv /tmp/pyte-venv && /tmp/pyte-venv/bin/pip install pyte
/tmp/pyte-venv/bin/python tools/ptyrec/record.py \
    --out internal/ptyrec/testdata --tmux
```

`driver.py` is the program that runs on the pty; each scenario there writes
frames with a pause between them, answers keys, and repaints on resize, as a
program that draws does. `record.py` forks it on a fresh pty of the scenario's
size, drives it, and writes the chunks down. `--tmux` runs the same scenario
under tmux as well and records what tmux showed at each checkpoint: that is
what arbitrates a difference between the oracle and an emulator, so it is
worth having. `--only NAME` records one.

The oracle is pyte, with what it gets wrong about a terminal patched in
`record.py`'s `Oracle` — each patch says what and why:

* a wide glyph that does not fit goes to the next line; pyte writes it into
  the last column and puts its cursor one past it;
* a zero-width mark joins the glyph before the cursor, two slots back when the
  cursor sits after a wide glyph; pyte joins it to the continuation slot;
* writing over a wide glyph's first slot clears the slot after it, and over
  its second slot clears the glyph; pyte leaves the other half behind;
* a line feed, a carriage return or a cursor move clears a pending wrap, and
  resetting the scrolling region homes the cursor; pyte does neither, so a
  line feed at the edge becomes two and a screen scrolls that should not.

## Comparing an emulator with them

```sh
go test ./internal/redrawparity/                     # replays, and checks the size at each checkpoint
PTYREC_PYTHON=/tmp/pyte-venv/bin/python \
    go test ./internal/redrawparity/ -run TestRecordingsMatchTheOracle -v
```

The emulator the app ships is base/terminal, which is libghostty's, and it
keeps its cells behind an internal package. Its screen is read as the VT
sequences `Terminal.VT()` gives — the sequences that restore that screen and
its modes in a terminal of the same size — and `check.py` decodes those with
the same oracle that gave the recordings their cells, then compares. A colour
is compared as the VT sequences name it, so an ANSI colour and its palette
slot are one colour here: the distinction is a theme's to resolve, not the
screen's to show.

## What the recordings found

* tmux keeps its cursor one past the last column where xterm and libghostty
  keep it on the column with the wrap pending, so from that state a cursor
  back and a line feed land one column apart. The cells are what an emulator
  is held to; what tmux showed is written down with them (`note` on the
  checkpoint).
* The hand-written emulator this replaced gave emoji one slot where wcwidth
  and libghostty give two; `widecjk/emoji-width` keeps that difference, not
  strict, so it shows without failing.
