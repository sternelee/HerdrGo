#!/usr/bin/env python3
"""Record a real pseudo-terminal's output stream, with checkpoints.

    python3 tools/ptyrec/record.py --out internal/ptyrec/testdata [--only NAME] [--tmux]

Each recording runs tools/ptyrec/driver.py on a fresh pty of a given size,
feeds it keys and resizes the terminal under it, and writes down every chunk
a read returned — so an emulator under test meets a split escape sequence or
a split UTF-8 character the way it would on a live attach. At each checkpoint
the screen is taken from an emulator that is neither of the ones being
compared, and, with --tmux, the lines of text a real terminal showed for the
same bytes are written down with it, which is what arbitrates a difference.

Requires pyte (the oracle):

    python3 -m venv /tmp/pyte-venv && /tmp/pyte-venv/bin/pip install pyte
    /tmp/pyte-venv/bin/python tools/ptyrec/record.py --out internal/ptyrec/testdata --tmux
"""

import argparse
import base64
import fcntl
import importlib.metadata
import json
import os
import platform
import select
import struct
import subprocess
import sys
import termios
import time
import unicodedata

import pyte
import pyte.modes

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import driver  # for FRAME_GAP, the program's own frame gap

HERE = os.path.dirname(os.path.abspath(__file__))
DRIVER = os.path.join(HERE, "driver.py")

# This long without bytes means the program finished painting.
QUIET = 0.18
# How long a resize gets before its pre-repaint checkpoint. The driver
# repaints REPAINT_DELAY after a resize, which is longer.
SETTLE = 0.10
# The margin a checkpoint waits past the driver's own frame gap, in the tmux
# pass, where there is no byte stream to watch.
MARGIN = 0.22

# A checkpoint's step: ("snap", name, strict, note) waits for the program to
# finish painting, then takes the screen; ("snap_now", …) takes it as the
# resize left it, before the program's repaint.
SCRIPTS = {
    "pendingwrap": [
        ("snap", "blank", True, ""),
        ("snap", "fill-exact", True, ""),
        ("snap", "wrap", True, ""),
        ("snap", "cr-el", True, ""),
        ("snap", "sgr-at-edge", True, ""),
        ("snap", "sgr-then-wrap", True, ""),
        ("snap", "cub", True, ""),
        ("snap", "cub-write", True, ""),
        ("snap", "decawm-off", True, ""),
        ("snap", "row-full", True, ""),
        ("snap", "lf-at-edge", True, ""),
        ("snap", "lf-then-write", True, ""),
    ],
    "widecjk": [
        ("snap", "blank", True, ""),
        ("snap", "cjk", True, ""),
        ("snap", "cjk-wraps", True, ""),
        ("snap", "wide-at-edge", True, ""),
        ("snap", "overwrite-half", True, ""),
        ("snap", "el-wide", True, ""),
        ("snap", "combining", True, ""),
        ("snap", "fullwidth-halfwidth", True, ""),
        ("snap", "emoji-width", False,
         "wcwidth and libghostty give U+1F600 two slots; the hand-written "
         "emulator's wide-glyph table does not, so the cells and the cursor "
         "differ here. Kept to show the difference, not to fail on it."),
    ],
    "resize": [
        ("snap", "blank", True, ""),
        ("snap", "initial", True, ""),
        ("resize", 20, 8),
        ("snap_now", "shrunk", False,
         "The screen as the resize left it, before the program repaints: an "
         "emulator may reflow, pad or drop, and each can be right. Held to "
         "Check, not to cells."),
        ("snap_wait", "shrunk-repaint", True, ""),
        ("resize", 19, 8),
        ("snap_now", "odd-width", False,
         "As the resize left it, with a wide glyph that sat in the last two "
         "columns of the wider screen: it is cut by the new edge here, which "
         "no emulator should leave standing."),
        ("snap_wait", "odd-repaint", True, ""),
        ("resize", 40, 12),
        ("snap_now", "grown", False, "As the resize left it, before repaint."),
        ("snap_wait", "grown-repaint", True, ""),
        ("resize", 10, 4),
        ("snap_now", "tiny", False, "As the resize left it, before repaint."),
        ("snap_wait", "tiny-repaint", True, ""),
    ],
    "redraw": [
        ("snap", "blank", True, ""),
        ("snap", "lines", True, ""),
        ("snap", "cursor-hidden", True, ""),
        ("snap", "region", True, ""),
        ("snap", "region-scroll", True, ""),
        ("snap", "region-reset", True, ""),
        ("snap", "cursor-shown", True, ""),
        ("snap", "picker", True, ""),
        ("keys", b"m"), ("snap", "typed-m", True, ""),
        ("keys", b"o"), ("snap", "typed-mo", True, ""),
        ("keys", b"d"), ("snap", "typed-mod", True, ""),
        ("keys", b"\x7f"), ("snap", "backspace", True, ""),
        ("keys", b"\x7f"), ("snap", "backspace-twice", True, ""),
        ("keys", b"cl"), ("snap", "typed-cl", True, ""),
    ],
    "sgr": [
        ("snap", "blank", True, ""),
        ("snap", "styles", True, ""),
        ("snap", "ansi", True, ""),
        ("snap", "indexed", True, ""),
        ("snap", "truecolor", True, ""),
        ("snap", "exotic", False,
         "Dim and blink: the oracle shows one and the hand-written emulator "
         "the other. The 256-colour palette's ANSI slots: they resolve to "
         "different RGB per emulator. Kept to show the cells, not to fail on "
         "them."),
    ],
}

SIZES = {
    "pendingwrap": (10, 4),
    "widecjk": (12, 6),
    "resize": (30, 8),
    "redraw": (40, 10),
    "sgr": (24, 4),
}

# The attribute bits of internal/ptyrec's Cell.
BOLD, ITALIC, UNDERLINE, STRIKE, REVERSE, DIM, BLINK = 1, 2, 4, 8, 16, 32, 64


def colour_names():
    """What the oracle calls the 16 ANSI colours, by asking it."""
    fg, bg = {}, {}
    for n in range(8):
        for table, code in ((fg, 30 + n), (bg, 40 + n)):
            screen = pyte.Screen(4, 1)
            pyte.ByteStream(screen).feed(("\x1b[%dm." % code).encode())
            table[screen.buffer[0][0].fg] = n
            table[screen.buffer[0][0].bg] = n
        for table, code in ((fg, 90 + n), (bg, 100 + n)):
            screen = pyte.Screen(4, 1)
            pyte.ByteStream(screen).feed(("\x1b[%dm." % code).encode())
            table[screen.buffer[0][0].fg] = 8 + n
            table[screen.buffer[0][0].bg] = 8 + n
    return fg, bg


FG_NAMES, BG_NAMES = colour_names()


class Oracle(pyte.Screen):
    """pyte's screen, with what it gets wrong about wide glyphs and about a
    line written to its last column. xterm, tmux and libghostty do these the
    way this does, and the emulator under test is asked to as well:

    * A wide glyph that does not fit in what is left of the line goes to the
      next line, leaving the last column blank; pyte writes it into the last
      column and puts its cursor one past it.
    * A zero-width mark joins the glyph before the cursor, which is the wide
      glyph two slots back when the cursor sits after one; pyte joins it to
      the continuation slot instead.
    * Writing over a wide glyph's first slot clears the slot after it, and
      writing over its second slot clears the glyph; pyte leaves the other
      half behind.
    * A line feed, a carriage return or a cursor move clears the deferred
      wrap; pyte leaves its cursor one past the column, so a line feed at the
      edge becomes two line feeds and a screen scrolls that should not.
    * Resetting the scrolling region homes the cursor, as setting one does;
      pyte leaves the cursor where it was.
    """

    def __init__(self, columns, lines):
        super().__init__(columns, lines)
        screen = self

        def clearing(bound):
            def patched(*args, **kwargs):
                out = bound(*args, **kwargs)
                if screen.cursor.x >= screen.columns:
                    screen.cursor.x = screen.columns - 1
                return out
            return patched

        for name in ("index", "reverse_index", "carriage_return", "cursor_up",
                     "cursor_down", "cursor_forward", "cursor_back",
                     "cursor_position", "cursor_to_column"):
            setattr(screen, name, clearing(getattr(screen, name)))

    def set_margins(self, top=None, bottom=None):
        super().set_margins(top, bottom)
        # Any change to the scrolling region homes the cursor, and resetting
        # it with no arguments is a change; pyte homes it only when a region
        # is set.
        if (top is None or top == 0) and bottom is None:
            self.cursor_position()

    def join_mark(self, mark):
        """Join a zero-width mark to the glyph before the cursor."""
        line = self.buffer[self.cursor.y]
        x = self.cursor.x - 1
        if x > 0 and line[x].data == "":
            x -= 1  # the slot after a wide glyph
        if x < 0:
            super().draw(mark)
            return
        line[x] = line[x]._replace(data=line[x].data + mark)

    def draw(self, data):
        for char in data:
            width = wcwidth(char)
            if width == 0 and unicodedata.combining(char):
                self.join_mark(char)
                continue
            # pyte wraps at the start of draw when its cursor is one past the
            # last column; a wide glyph that does not fit is wrapped here.
            if (width == 2 and self.cursor.x < self.columns
                    and self.cursor.x + 1 >= self.columns):
                if pyte.modes.DECAWM in self.mode:
                    self.carriage_return()
                    self.linefeed()
                else:
                    self.cursor.x = self.columns - 2
            line = self.buffer[self.cursor.y]
            x, y = self.cursor.x, self.cursor.y
            if (x > 0 and line[x].data == ""
                    and line[x - 1].data
                    and wcwidth(line[x - 1].data[0]) == 2):
                line[x - 1] = self.default_char
            super().draw(char)
            if self.cursor.y == y and width == 1 and x + 1 < self.columns:
                after = self.buffer[y][x + 1]
                if after.data == "":
                    self.buffer[y][x + 1] = self.default_char


def canonical_colour(name, table):
    if name in (None, "", "default"):
        return ""
    if name in table:
        return "a%d" % table[name]
    return "#" + name.lower()


def oracle_snapshot(screen):
    """The screen as the oracle holds it: the grid, cell for cell, and where
    its cursor is, with the deferred wrap of a line written to its last
    column kept out of the column the cursor is on."""
    cols, rows = screen.columns, screen.lines
    grid = []
    for y in range(rows):
        row = []
        for x in range(cols):
            char = screen.buffer[y][x]
            if char.data == "":
                row.append({"c": True})
            elif wcwidth(char.data[0]) == 2:
                row.append(cell(char, wide=True))
            else:
                row.append(cell(char))
        grid.append(row)
    return {"cols": cols, "rows": rows, "cells": grid,
            "cur": {"x": min(screen.cursor.x, cols - 1), "y": screen.cursor.y,
                    "wp": screen.cursor.x >= cols}}


def cell(char, wide=False):
    out = {}
    if char.data != " " or wide:
        out["t"] = char.data
    if wide:
        out["w"] = 2
    fg, bg = canonical_colour(char.fg, FG_NAMES), canonical_colour(char.bg, BG_NAMES)
    if fg:
        out["fg"] = fg
    if bg:
        out["bg"] = bg
    attrs = 0
    for bit, on in ((BOLD, char.bold), (ITALIC, char.italics),
                    (UNDERLINE, char.underscore), (STRIKE, char.strikethrough),
                    (REVERSE, char.reverse), (DIM, False), (BLINK, char.blink)):
        if on:
            attrs |= bit
    if attrs:
        out["a"] = attrs
    return out


def wcwidth(char):
    return pyte.screens.wcwidth(char)


def lines_of(snapshot):
    """A snapshot as the lines of text a terminal shows: wide glyphs as one
    character, trailing blanks cut, empty trailing lines dropped."""
    out = []
    for row in snapshot["cells"]:
        line = "".join(c.get("t", "") for c in row if not c.get("c"))
        out.append(line.rstrip())
    while out and not out[-1]:
        out.pop()
    return out


# --- recording ---------------------------------------------------------------

def record(name, cols, rows, steps):
    master, slave = os.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
    pid = os.fork()
    if pid == 0:
        os.login_tty(slave)
        os.execv(sys.executable, [sys.executable, DRIVER, name])
    os.close(slave)

    start = time.monotonic()
    events = [{"t": 0, "kind": "resize", "cols": cols, "rows": rows}]
    screen = Oracle(cols, rows)
    stream = pyte.ByteStream(screen)
    dead = [False]

    def now():
        return int((time.monotonic() - start) * 1000)

    def read_some(timeout):
        if dead[0]:
            return None
        ready, _, _ = select.select([master], [], [], timeout)
        if not ready:
            return None
        try:
            data = os.read(master, 65536)
        except OSError:
            dead[0] = True
            return None
        if not data:
            dead[0] = True
            return None
        return data

    def take(data):
        if not data:
            return
        events.append({"t": now(), "kind": "out",
                       "data": base64.b64encode(data).decode()})
        stream.feed(data)

    def drain(quiet, need=0):
        """Read until the program has answered need chunks and then been
        quiet this long."""
        last = time.monotonic()
        deadline = last + 10.0
        seen = 0
        while time.monotonic() < deadline:
            data = read_some(quiet)
            if data is None:
                if seen >= need and time.monotonic() - last >= quiet:
                    return
                continue
            take(data)
            seen += 1
            last = time.monotonic()

    def resize(c, r):
        fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", r, c, 0, 0))
        events.append({"t": now(), "kind": "resize", "cols": c, "rows": r})
        screen.resize(lines=r, columns=c)

    def snap(name_, strict, note, wait, need=0):
        if wait:
            drain(QUIET, need)
        else:
            time.sleep(SETTLE)
            while True:
                data = read_some(0)
                if data is None:
                    break
                take(data)
        event = {"t": now(), "kind": "snap", "name": name_,
                 "snap": oracle_snapshot(screen)}
        if not strict:
            event["strict"] = False
        if note:
            event["note"] = note
        events.append(event)
        return event

    for step in steps:
        if step[0] == "snap":
            snap(step[1], step[2], step[3], True)
        elif step[0] == "snap_now":
            snap(step[1], step[2], step[3], False)
        elif step[0] == "snap_wait":
            snap(step[1], step[2], step[3], True, need=1)
        elif step[0] == "resize":
            resize(step[1], step[2])
        elif step[0] == "sleep":
            time.sleep(step[1])
        elif step[0] == "keys":
            os.write(master, step[1])
            events.append({"t": now(), "kind": "in",
                           "data": base64.b64encode(step[1]).decode()})
            # The program repaints in answer to the key; the checkpoint after
            # this step is the screen the key produced.
            drain(QUIET, need=1)
        else:
            raise SystemExit("unknown step %r" % (step,))

    try:
        os.kill(pid, 15)
        os.waitpid(pid, 0)
    except OSError:
        pass
    os.close(master)
    return events


# --- the text a real terminal showed ----------------------------------------

def tmux_lines(name, cols, rows, steps):
    """Run the same script under tmux and capture what it showed at each
    checkpoint, as lines of text. tmux is a terminal emulator that is neither
    of the ones being compared, and one that lays wide glyphs, pending wraps
    and resizes out correctly, so its text arbitrates a cell-level
    difference — provided the driver is deterministic, which it is.

    There is no byte stream to watch here, so the program announces each
    frame in the terminal's title and a checkpoint waits for the count: the
    screen can stay the same from one frame to the next, so what is on it is
    not what a checkpoint can wait for."""
    socket = "ptyrec-%s" % name
    tmux = ["tmux", "-L", socket, "-f", "/dev/null"]
    subprocess.run(tmux + ["kill-server"], capture_output=True)
    subprocess.run(tmux + ["new-session", "-d", "-s", "main", "-x", str(cols),
                           "-y", str(rows), sys.executable, DRIVER, name],
                   check=True, capture_output=True)
    out = {}

    def capture():
        r = subprocess.run(tmux + ["capture-pane", "-p", "-t", "main"],
                           check=True, capture_output=True, text=True)
        lines = [line.rstrip() for line in r.stdout.split("\n")]
        while lines and not lines[-1]:
            lines.pop()
        return lines

    def still(seen):
        """Once the screen has been the same for a moment."""
        stable, since = seen, time.monotonic()
        while time.monotonic() - since < 0.15:
            time.sleep(0.03)
            now = capture()
            if now != stable:
                stable, since = now, time.monotonic()
        return stable

    def send(data):
        for byte in data:
            if byte == 0x7f:
                subprocess.run(tmux + ["send-keys", "-t", "main", "BSpace"],
                               check=True, capture_output=True)
            else:
                subprocess.run(tmux + ["send-keys", "-t", "main", "-l",
                                       chr(byte)], check=True, capture_output=True)
            time.sleep(0.06)

    def frame_number():
        """How many frames the program has written, from its title."""
        r = subprocess.run(tmux + ["display-message", "-p", "-t", "main",
                                   "#{pane_title}"], capture_output=True, text=True)
        title = r.stdout.strip()
        if not title.startswith("ptyrec frame "):
            return 0
        try:
            return int(title.split()[-1])
        except ValueError:
            return 0

    def at_frame(number):
        """Once the program has written frame number, and the screen has
        settled after it."""
        deadline = time.monotonic() + 10.0
        while time.monotonic() < deadline:
            if frame_number() >= number:
                return still(capture())
            time.sleep(0.02)
        return capture()

    # The first checkpoint is the screen before the program wrote anything;
    # every later one is the screen after a frame, which the program's title
    # counts down. A resize writes no frame: the checkpoint after it is taken
    # as the resize left the screen, and the one after that waits for the
    # program's repaint.
    frames, checkpoint = 0, 0
    try:
        for step in steps:
            if step[0] == "snap":
                checkpoint += 1
                if checkpoint > 1:
                    frames += 1
                    out[step[1]] = at_frame(frames)
                else:
                    out[step[1]] = capture()
            elif step[0] == "snap_now":
                time.sleep(SETTLE)
                out[step[1]] = capture()
            elif step[0] == "snap_wait":
                frames += 1
                out[step[1]] = at_frame(frames)
            elif step[0] == "resize":
                subprocess.run(tmux + ["resize-window", "-t", "main", "-x",
                                       str(step[1]), "-y", str(step[2])],
                               check=True, capture_output=True)
            elif step[0] == "sleep":
                time.sleep(step[1])
            elif step[0] == "keys":
                frames += 1
                send(step[1])
                at_frame(frames)
    finally:
        subprocess.run(tmux + ["kill-server"], capture_output=True)
    return out


def tmux_version():
    try:
        r = subprocess.run(["tmux", "-V"], capture_output=True, text=True)
        return r.stdout.strip() or None
    except OSError:
        return None


# --- main --------------------------------------------------------------------

def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--out", default=os.path.join(HERE, "..", "..", "internal",
                                                  "ptyrec", "testdata"))
    ap.add_argument("--only")
    ap.add_argument("--tmux", action="store_true",
                    help="also record what tmux showed at each checkpoint")
    args = ap.parse_args()

    try:
        pyte_version = importlib.metadata.version("pyte")
    except importlib.metadata.PackageNotFoundError:
        pyte_version = "unknown"
    oracle = "pyte %s (%s %s)" % (pyte_version, platform.python_implementation(),
                                  platform.python_version())
    if args.tmux:
        version = tmux_version()
        if not version:
            raise SystemExit("--tmux needs tmux on PATH")
        oracle += "; %s text" % version

    os.makedirs(args.out, exist_ok=True)
    names = [args.only] if args.only else sorted(SCRIPTS)
    for name in names:
        cols, rows = SIZES[name]
        steps = SCRIPTS[name]
        events = record(name, cols, rows, steps)
        text = tmux_lines(name, cols, rows, steps) if args.tmux else {}
        for event in events:
            if event["kind"] != "snap":
                continue
            cells = lines_of(event["snap"])
            shown = text.get(event["name"])
            event["snap"]["text"] = cells if shown is None else shown
            if shown is not None and shown != cells:
                # Another emulator showed another screen for the same bytes.
                # The cells are what an emulator is held to, so they stay;
                # what it showed is written down with them.
                event["snap"]["text"] = cells
                event["note"] = " ".join(filter(None, [
                    event.get("note", ""),
                    "tmux showed %s for the same bytes; the cells are what "
                    "the emulator under test is held to." % json.dumps(shown, ensure_ascii=False)]))
        recording = {
            "format": "herdrgo-ptyrec/1",
            "name": name,
            "source": "local-pty",
            "oracle": oracle,
            "cols": cols,
            "rows": rows,
            "events": events,
        }
        path = os.path.join(args.out, name + ".ptyrec.json")
        with open(path, "w") as fh:
            json.dump(recording, fh, ensure_ascii=False, indent=1)
            fh.write("\n")
        checkpoints = sum(1 for e in events if e["kind"] == "snap")
        print("%s: %d events, %d checkpoints, %d bytes -> %s"
              % (name, len(events), checkpoints,
                 sum(len(base64.b64decode(e["data"])) for e in events
                     if e["kind"] == "out"), os.path.relpath(path)))
    return 0


if __name__ == "__main__":
    sys.exit(main())
