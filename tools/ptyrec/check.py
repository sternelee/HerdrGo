#!/usr/bin/env python3
"""Compare an emulator's screens with the recordings' cells.

    python3 tools/ptyrec/check.py --recordings internal/ptyrec/testdata \\
        --screens dir/screens.json

internal/redrawparity replays each recording into the emulator the app ships
and writes down the screen it shows at every checkpoint, as the VT sequences
that restore that screen in a terminal of the same size. This decodes those
with the oracle that gave the recordings their cells, and compares: the grid
cell for cell, and the cursor.

A checkpoint that is not compared strictly (the moment after a resize, before
the program repaints) is held to what no screen can be instead — a wide glyph
cut by the edge, a continuation slot with no wide glyph before it, a cursor
off the screen.
"""

import argparse
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import record  # the oracle: the emulator that gave the recordings their cells


def problems(snapshot):
    """What no screen can be, as internal/ptyrec's Check says it."""
    out = []
    cols, rows = snapshot["cols"], snapshot["rows"]
    if len(snapshot["cells"]) != rows:
        out.append("%d rows of cells for %d rows" % (len(snapshot["cells"]), rows))
    for y, row in enumerate(snapshot["cells"]):
        if len(row) != cols:
            out.append("row %d has %d cells for %d columns" % (y, len(row), cols))
            continue
        for x, cell in enumerate(row):
            if cell.get("c"):
                if x == 0:
                    out.append("%d,%d: continuation slot at the start of a row" % (x, y))
                elif snapshot["cells"][y][x - 1].get("w") != 2:
                    out.append("%d,%d: continuation slot follows %r" % (x, y, snapshot["cells"][y][x - 1]))
            elif cell.get("w") == 2:
                if x + 1 >= cols:
                    out.append("%d,%d: wide glyph %r cut by the right edge" % (x, y, cell.get("t")))
                elif not snapshot["cells"][y][x + 1].get("c"):
                    out.append("%d,%d: wide glyph %r without its continuation slot" % (x, y, cell.get("t")))
    cur = snapshot["cur"]
    if not (0 <= cur["x"] < cols and 0 <= cur["y"] < rows):
        out.append("cursor at %d,%d off the %d×%d screen" % (cur["x"], cur["y"], cols, rows))
    return out


def resolve(colour):
    """A colour as the VT sequences name it. An emulator's screen is read as
    the sequences that restore it, and those name one of the 16 ANSI colours
    by its slot in the 256-colour palette, so that is what both sides are
    compared as: the colour a theme would resolve, not how it was asked for."""
    if colour.startswith("a") and colour[1:].isdigit():
        return "#" + record.pyte.graphics.FG_BG_256[int(colour[1:])]
    return colour


def normalise(cell):
    out = dict(cell)
    for key in ("fg", "bg"):
        if key in out:
            out[key] = resolve(out[key])
    return out


def cell_diffs(want, got):
    """The cells where two screens differ."""
    out = []
    height = min(len(want["cells"]), len(got["cells"]))
    for y in range(height):
        width = min(len(want["cells"][y]), len(got["cells"][y]))
        for x in range(width):
            w, g = normalise(want["cells"][y][x]), normalise(got["cells"][y][x])
            if w != g:
                out.append("%d,%d want %r, got %r" % (x, y, w, g))
    if len(want["cells"]) != len(got["cells"]):
        out.append("%d rows, want %d" % (len(got["cells"]), len(want["cells"])))
    return out


def lines_of(snapshot):
    out = ["".join(c.get("t", "") for c in row if not c.get("c")).rstrip()
           for row in snapshot["cells"]]
    while out and not out[-1]:
        out.pop()
    return out


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--recordings", required=True)
    ap.add_argument("--screens", required=True)
    ap.add_argument("--verbose", action="store_true")
    args = ap.parse_args()

    with open(args.screens) as fh:
        screens = json.load(fh)
    recordings = {}
    failures, checked = 0, 0
    for screen in screens:
        name = screen["recording"]
        if name not in recordings:
            path = os.path.join(args.recordings, name + ".ptyrec.json")
            with open(path) as fh:
                recordings[name] = json.load(fh)
        recording = recordings[name]
        checkpoint = None
        for event in recording["events"]:
            if event["kind"] == "snap" and event["name"] == screen["checkpoint"]:
                checkpoint = event
        if checkpoint is None:
            print("%s/%s: the recording has no such checkpoint" % (name, screen["checkpoint"]))
            failures += 1
            continue
        if checkpoint.get("snap") is None:
            continue

        with open(screen["vt"], "rb") as fh:
            vt = fh.read()
        emulator = record.Oracle(screen["cols"], screen["rows"])
        record.pyte.ByteStream(emulator).feed(vt)
        got = record.oracle_snapshot(emulator)
        want = checkpoint["snap"]
        checked += 1
        label = "%s/%s" % (name, screen["checkpoint"])

        if not checkpoint.get("strict", True):
            bad = problems(got)
            if bad:
                failures += 1
                print("%s: a screen no emulator should show:" % label)
                for problem in bad:
                    print("   %s" % problem)
                print("   got: %s" % lines_of(got))
            elif args.verbose:
                print("%s: holds to what no screen can be" % label)
            continue

        diffs = cell_diffs(want, got)
        if want["cur"] != got["cur"]:
            diffs.append("cursor at %r, want %r" % (got["cur"], want["cur"]))
        if diffs:
            failures += 1
            print("%s: %d differences from the oracle:" % (label, len(diffs)))
            for diff in diffs[:40]:
                print("   %s" % diff)
            print("   want: %s" % lines_of(want))
            print("   got:  %s" % lines_of(got))
        elif args.verbose:
            print("%s: matches" % label)

    print("%d screens compared, %d with differences" % (checked, failures))
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
