#!/usr/bin/env python3
"""The program a recording runs on its pseudo-terminal.

tools/ptyrec/record.py forks this on a real pty, feeds it keys, resizes the
terminal under it, and records what it writes. Every scenario here is
deterministic: the same keys and the same resizes write the same bytes, so
a recording can be taken again, and so the screen a second emulator shows
for the same bytes can be captured alongside it (see record.py --tmux).

Each scenario writes frames with frame(), which sleeps briefly between them
so the recorder reads them as separate chunks — the way a program painting
a screen reaches a terminal on a live attach. A frame that ends a step is
followed by a checkpoint in the recorder's script.

The terminal is put in raw mode, as a program that draws does, so a frame's
bytes are the bytes recorded: no echo, no NL-to-CRNL translation.
"""

import fcntl
import os
import select
import signal
import struct
import sys
import termios
import time

# The pause before each frame: long enough that the recorder sees the
# program go quiet between frames, so it can checkpoint each one, and so
# each frame reaches it as its own chunk.
FRAME_GAP = 0.3
# How long a resize waits before the program repaints: a program that
# repaints on a timer, which leaves the recorder a moment to capture the
# screen as the resize left it, before the program's own redraw.
REPAINT_DELAY = 0.4


def size():
    """The terminal's size as (cols, rows)."""
    packed = fcntl.ioctl(1, termios.TIOCGWINSZ, b"\0" * 8)
    rows, cols = struct.unpack("HHHH", packed)[:2]
    return cols, rows


def raw():
    attrs = termios.tcgetattr(0)
    attrs[0] &= ~(termios.IGNBRK | termios.BRKINT | termios.PARMRK
                  | termios.ISTRIP | termios.INLCR | termios.IGNCR
                  | termios.ICRNL | termios.IXON)
    attrs[1] &= ~termios.OPOST
    attrs[3] &= ~(termios.ECHO | termios.ECHONL | termios.ICANON
                  | termios.ISIG | termios.IEXTEN)
    attrs[6][termios.VMIN] = 1
    attrs[6][termios.VTIME] = 0
    termios.tcsetattr(0, termios.TCSANOW, attrs)


class Driver:
    """A scenario's hands: write frames, answer keys, repaint on resize."""

    def __init__(self):
        self.on_key = None        # called with each key's bytes
        self.on_resize = None     # called once the size changed
        self.resized = False
        self.frames = 0           # frames written, announced in the title

    def frame(self, data):
        time.sleep(FRAME_GAP)
        # Announce the frame in the title, where a second emulator's capture
        # waits for it: the screen itself can stay the same from one frame to
        # the next (a colour, a line rewritten with the same text), so what is
        # on it is not what a checkpoint can wait for.
        self.frames += 1
        os.write(1, b"\x1b]2;ptyrec frame %d\x07" % self.frames)
        os.write(1, data)

    def size(self):
        return size()

    def run(self):
        """Answer keys and resizes until the recorder hangs up."""
        while True:
            if self.resized:
                self.resized = False
                if self.on_resize:
                    # A program that repaints on a timer, not at once.
                    time.sleep(REPAINT_DELAY)
                    self.on_resize()
            ready, _, _ = select.select([0], [], [], 0.02)
            if not ready:
                continue
            key = os.read(0, 64)
            if not key:
                return
            if self.on_key:
                self.on_key(key)


SCENARIOS = {}


def scenario(name):
    def register(fn):
        SCENARIOS[name] = fn
        return fn
    return register


# --- pendingWrap -------------------------------------------------------------

@scenario("pendingwrap")
def pendingwrap(d):
    """Writing to a line's last column leaves the cursor waiting there: the
    next glyph wraps, a colour change does not make it wrap, moving the
    cursor cancels the wait, and a line feed at the wait moves down one
    line without scrolling."""
    d.frame(b"0123456789")                                  # fill-exact
    d.frame(b"A")                                           # wrap
    d.frame(b"\r\x1b[KXYZ")                                 # cr-el
    d.frame(b"\x1b[0m\x1b[1;1H\x1b[K0123456789\x1b[31m")    # sgr-at-edge
    d.frame(b"B")                                           # sgr-then-wrap
    d.frame(b"\x1b[0m\x1b[2;1H0123456789\x1b[1D")            # cub
    d.frame(b"Z")                                           # cub-write
    d.frame(b"\x1b[?7l\x1b[4;1H0123456789ABCDEF\x1b[?7h")    # decawm-off
    d.frame(b"\x1b[3;1H0123456789")                          # row-full
    d.frame(b"\n")                                          # lf-at-edge
    d.frame(b"Q")                                           # lf-then-write


# --- wide glyphs and CJK -----------------------------------------------------

@scenario("widecjk")
def widecjk(d):
    """Wide glyphs: two slots each, wrapping at the edge without being cut,
    a half overwritten taking its other half with it, a whole line erased,
    a combining mark joining a wide glyph, and the narrow halfwidth forms."""
    d.frame("中文测试".encode())                             # cjk
    d.frame("日本語".encode())                               # cjk-wraps
    d.frame(b"\x1b[3;1H" + "あいうえお".encode() + b"X"
            + "か".encode())                                 # wide-at-edge
    d.frame(b"\x1b[1;1HA")                                  # overwrite-half
    d.frame(b"\x1b[2;1H\x1b[K")                              # el-wide
    d.frame(b"\x1b[5;1H" + "中\u0301".encode())               # combining
    d.frame(b"\x1b[6;1H" + "ＡＢｱｲ".encode())                # fullwidth-halfwidth
    # Emoji: wcwidth and libghostty give these two slots; the hand-written
    # emulator's table does not, so this checkpoint is not compared
    # strictly (see the recording's note).
    d.frame(b"\x1b[4;1H" + "\U0001f600".encode())             # emoji-width


# --- resize ------------------------------------------------------------------

def repaint(d):
    """Paint a whole screen at the terminal's current size: a title, a line
    long enough to wrap at any of the sizes the recording uses, and wide
    glyphs. A program that redraws itself on resize does this."""
    cols, rows = d.size()
    d.frame(b"\x1b[H\x1b[2J"
            + ("resize probe %dx%d" % (cols, rows)).encode() + b"\r\n"
            + b"0123456789" * 3 + b"\r\n"
            + "中文测试".encode() + b"\r\n"
            + b"-" * 18 + "界".encode() + b"\r\n"
            + b"ready> ")


@scenario("resize")
def resize(d):
    """The screen takes other sizes under a program that repaints itself:
    what the resize alone leaves (not strict — emulators reflow, pad or
    drop, and each can be right) and what the repaint then shows (strict,
    as any emulator that got the bytes right shows the same screen)."""
    repaint(d)
    d.on_resize = lambda: repaint(d)


# --- a keyboard-driven redraw ----------------------------------------------

@scenario("redraw")
def redraw(d):
    """The incremental stream a redraw-heavy program writes: the cursor
    hidden and shown, a scroll region, and a prompt with a suggestion list
    repainted as keys arrive one at a time — the shape of stream the
    slash-command picker in a herdr session writes, where a repaint that
    leaves a row behind shows.

    The alternate screen is not here: the oracle does not implement it, so a
    recording could not say what the screen should be after it."""
    d.frame(b"line one\r\nline two\r\nline three\r\nline four\r\nline five\r\n")
    d.frame(b"\x1b[?25l")                                   # cursor-hidden
    d.frame(b"\x1b[2;4r")                                   # region
    d.frame(b"\x1b[4;1H\r\n")                               # region-scroll
    d.frame(b"\x1b[r")                                      # region-reset
    d.frame(b"\x1b[?25h")                                   # cursor-shown

    # A prompt on row 6 with a two-row suggestion list under it, repainted
    # per key: erase each row and write it again, cursor back after the
    # prompt's text.
    typed = []
    words = ["model", "mode", "clear", "compact"]

    def paint():
        prefix = "".join(typed)
        hits = [w for w in words if w.startswith(prefix)]
        out = b"\x1b[6;1H\x1b[K> " + prefix.encode()
        for i in range(2):
            line = "  " + hits[i] if i < len(hits) else ""
            out += b"\x1b[%d;1H\x1b[K" % (7 + i) + line.encode()
        out += b"\x1b[6;%dH" % (3 + len(prefix))
        d.frame(out)

    def key(k):
        for byte in k:
            if byte == 0x7f:
                if typed:
                    typed.pop()
            elif 0x20 <= byte < 0x7f:
                typed.append(chr(byte))
        paint()

    d.on_key = key
    paint()


# --- colours and styles ------------------------------------------------------

@scenario("sgr")
def sgr(d):
    """The cell attributes a screen carries: the styles and the three ways
    a program names a colour. The last checkpoint uses what one side or the
    other cannot show — dim, blink, an underline style, and the 256-colour
    palette's ANSI slots, which resolve to different RGB per emulator — so
    it is not compared strictly."""
    d.frame(b"\x1b[1mB\x1b[3mI\x1b[4mU\x1b[9mS\x1b[7mR\x1b[0m")          # styles
    d.frame(b"\x1b[2;1H\x1b[31mred \x1b[1;44mbold on blue\x1b[0m")       # ansi
    d.frame(b"\x1b[3;1H\x1b[38;5;196midx196 \x1b[48;5;21midx21\x1b[0m")  # indexed
    d.frame(b"\x1b[4;1H\x1b[38;2;255;128;0mtruecolour\x1b[0m")           # truecolor
    d.frame(b"\x1b[2;12H\x1b[2mdim \x1b[5mblink "
            b"\x1b[38;5;1mpalette1\x1b[0m")                              # exotic


def main():
    if len(sys.argv) != 2 or sys.argv[1] not in SCENARIOS:
        sys.stderr.write("usage: driver.py <%s>\n" % "|".join(sorted(SCENARIOS)))
        return 2
    raw()
    d = Driver()

    def on_winch(_signum, _frame):
        d.resized = True

    signal.signal(signal.SIGWINCH, on_winch)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
    SCENARIOS[sys.argv[1]](d)
    d.run()
    return 0


if __name__ == "__main__":
    sys.exit(main())
