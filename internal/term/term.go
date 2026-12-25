package term

// A terminal screen: a cell grid the parser paints into, and the escapes
// an xterm takes: cursor movement, erasing, scrolling regions,
// insert/delete, SGR colours and attributes (colon and semicolon forms),
// modes, the alternate screen, charsets, UTF-8 and wide characters.

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ColorKind says what a colour names: the theme's default, one of the 16
// ANSI colours (so a theme can remap them), an indexed 256-colour slot or
// a true RGB value.
type ColorKind uint8

const (
	ColorDefault ColorKind = iota
	ColorANSI              // Val 0-15
	ColorIndexed           // Val 0-255
	ColorRGB               // Val 0xRRGGBB
)

// Color is a terminal colour, kept semantic until a theme resolves it.
type Color struct {
	Kind ColorKind
	Val  uint32
}

// IsSet reports whether the colour names something, not the default.
func (c Color) IsSet() bool { return c.Kind != ColorDefault }

// Resolve turns a colour into RGB: palette is the theme's 16 ANSI colours,
// used for the named ones and the first 16 indexed slots. A default
// colour resolves to 0; the caller picks the theme's default.
func (c Color) Resolve(palette *[16]uint32) uint32 {
	switch c.Kind {
	case ColorANSI:
		if palette != nil {
			return palette[c.Val&15]
		}
		return ansi16[c.Val&15]
	case ColorIndexed:
		return IndexedRGB(int(c.Val), palette)
	case ColorRGB:
		return c.Val
	}
	return 0
}

// Mouse reporting: what a mouse event is, and the bytes a program that
// asked for mouse reports receives.
const (
	MousePress   = iota // a button going down
	MouseRelease        // a button coming up
	MouseMove           // motion while a button is held (1002), or any (1003)
)

// Mouse buttons as xterm numbers; wheel buttons are MouseWheelUp and
// MouseWheelDown.
const (
	MouseLeft      = 0
	MouseMiddle    = 1
	MouseRight     = 2
	MouseWheelUp   = 64
	MouseWheelDown = 65
)

// MouseOn reports whether the program asked for mouse reports.
func (s *Screen) MouseOn() bool {
	return s.MouseMode != 0 || s.MouseX10
}

// MouseReport encodes a mouse event at a screen cell (0-based) into the
// bytes the program expects, in SGR (1006), urxvt (1015) or the original
// X10 form. mods is the xterm modifier mask (shift 4, alt 8, ctrl 16).
func (s *Screen) MouseReport(kind, button, col, row, mods int) []byte {
	if !s.MouseOn() {
		return nil
	}
	cb := button + mods
	release := kind == MouseRelease && button <= 2
	switch {
	case kind == MouseMove:
		// Motion: bit 32. A held button adds its number; none is 3 (35
		// with no modifiers), as xterm's 1003 any-motion reports.
		if button >= 0 && button <= 2 {
			cb = button + 32 + mods
		} else {
			cb = 3 + 32 + mods
		}
	case (s.MouseMode == 1002 || s.MouseMode == 1003) && kind == MouseRelease:
		cb = 3 // legacy release marker; SGR keeps the button below
	}
	legacyCB := cb
	if kind == MouseRelease && s.MouseMode != 1002 && s.MouseMode != 1003 {
		legacyCB = 3 // X10/urxvt release carries no button
	}
	x, y := col+1, row+1
	if x < 1 {
		x = 1
	}
	if y < 1 {
		y = 1
	}
	switch {
	case s.MouseSGR:
		final := byte('M')
		if release {
			final = 'm'
		}
		// SGR keeps the button's number on release; motion carries bit 32
		// like the other encodings.
		scb := button + mods
		if kind == MouseMove {
			scb = cb
		}
		return []byte("\x1b[<" + itoaInt(scb) + ";" + itoaInt(x) + ";" + itoaInt(y) + string(final))
	case s.MouseUrxvt:
		return []byte("\x1b[" + itoaInt(legacyCB+32) + ";" + itoaInt(x) + ";" + itoaInt(y) + "M")
	default: // X10
		cx, cy := 32+x, 32+y
		if cx > 255 {
			cx = 255
		}
		if cy > 255 {
			cy = 255
		}
		return []byte{0x1b, '[', 'M', byte(32 + legacyCB), byte(cx), byte(cy)}
	}
}

func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// IndexedRGB maps an indexed colour to its RGB, the 16 named ones from
// palette when given.
func IndexedRGB(n int, palette *[16]uint32) uint32 {
	if n < 0 {
		n = 0
	}
	if n < 16 {
		if palette != nil {
			return palette[n]
		}
		return ansi16[n]
	}
	if n < 232 {
		n -= 16
		levels := [6]uint32{0, 95, 135, 175, 215, 255}
		r := levels[n/36]
		g := levels[(n/6)%6]
		b := levels[n%6]
		return r<<16 | g<<8 | b
	}
	if n > 255 {
		n = 255
	}
	g := uint32(8 + (n-232)*10)
	return g<<16 | g<<8 | g
}

// Cell attribute bits.
const (
	Bold uint8 = 1 << iota
	Dim
	Italic
	Underline
	Reverse
	Strike
)

// Underline styles an SGR 4:x names.
const (
	UnderlineNone uint8 = iota
	UnderlineSingle
	UnderlineDouble
	UnderlineCurly
	UnderlineDotted
	UnderlineDashed
)

// Cell is one glyph of the grid.
type Cell struct {
	Rune           rune
	Combining      []rune // zero-width marks printed after the glyph
	Fg, Bg         Color
	UnderlineColor Color // SGR 58; unset means the text's color
	Attr           uint8 // Bold, Dim, Italic, Reverse, Strike; Underline means any underline
	UnderlineStyle uint8 // UnderlineNone..UnderlineDashed
	Link           int32 // 1-based index into Screen.Links (OSC 8), 0 for none
	Width          uint8 // 1 or 2; 0 is the second half of a wide glyph
	Placeholder    bool
}

// Text is the cell's glyph with its combining marks.
func (c Cell) Text() string {
	if c.Rune == 0 {
		c.Rune = ' '
	}
	if len(c.Combining) == 0 {
		return string(c.Rune)
	}
	var b strings.Builder
	b.WriteRune(c.Rune)
	for _, r := range c.Combining {
		b.WriteRune(r)
	}
	return b.String()
}

// CursorStyle is the shape the cursor shows as.
type CursorStyle uint8

const (
	CursorBlock CursorStyle = iota
	CursorUnderline
	CursorBar
)

// Screen is a terminal's state.
type Screen struct {
	Cols, Rows int
	lines      [][]Cell
	Scrollback [][]Cell

	CursorX, CursorY int
	CursorVisible    bool
	CursorStyle      CursorStyle
	savedX, savedY   int
	savedAttr        attr

	attr         attr
	scrollTop    int
	scrollBottom int
	pendingWrap  bool

	Alt       bool
	mainLines [][]Cell
	mainX     int
	mainY     int

	AppCursor      bool
	BracketedPaste bool
	AutoWrap       bool

	insertMode bool
	originMode bool
	decCharset bool // G0 is DEC special graphics (ESC ( 0)
	tabStops   []bool
	lastRune   rune // for REP

	Title string
	// Cwd is the working directory the program reported with OSC 7.
	Cwd string
	// Resume is the program's OSC 7577 resume command/marker, when it set one.
	Resume string

	// Links are the OSC 8 hyperlink targets; Cell.Link is 1-based into it.
	Links   []string
	curLink int32

	// Mouse reporting modes (DECSET): 1000 clicks, 1002 drag, 1003 any
	// motion; encoding SGR (1006), urxvt (1015) or X10 (9).
	MouseMode      int
	MouseSGR       bool
	MouseUrxvt     bool
	MouseX10       bool
	FocusReporting bool
	// SyncUpdates is ?2026: the program brackets a redraw in BSU/ESU so
	// the view can repaint once, not per intermediate frame.
	SyncUpdates bool

	replies []byte
}

type attr struct {
	fg, bg  Color
	ulStyle uint8
	ulColor Color
	flags   uint8
}

// NewScreen makes a cols by rows screen with a blank cursor.
func NewScreen(cols, rows int) *Screen {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	s := &Screen{
		Cols: cols, Rows: rows,
		CursorVisible: true,
		AutoWrap:      true,
	}
	s.lines = blankLines(cols, rows)
	s.scrollTop, s.scrollBottom = 0, rows-1
	s.resetTabs()
	return s
}

func (s *Screen) resetTabs() {
	s.tabStops = make([]bool, s.Cols)
	for x := 8; x < s.Cols; x += 8 {
		s.tabStops[x] = true
	}
}

func blankLines(cols, rows int) [][]Cell {
	lines := make([][]Cell, rows)
	for y := range lines {
		lines[y] = blankLine(cols)
	}
	return lines
}

func blankLine(cols int) []Cell {
	line := make([]Cell, cols)
	for i := range line {
		line[i] = Cell{Rune: ' ', Width: 1}
	}
	return line
}

// blankCell is a cell with the current background, for erased areas.
func (s *Screen) blankCell() Cell {
	return Cell{Rune: ' ', Width: 1, Bg: s.attr.bg}
}

// Resize keeps the top rows and resets the grid; the core repaints after
// the resize frame, so nothing needs reflowing.
func (s *Screen) Resize(cols, rows int) {
	if cols <= 0 {
		cols = 1
	}
	if rows <= 0 {
		rows = 1
	}
	if cols == s.Cols && rows == s.Rows {
		return
	}
	lines := blankLines(cols, rows)
	for y := 0; y < rows && y < len(s.lines); y++ {
		for x := 0; x < cols && x < len(s.lines[y]); x++ {
			lines[y][x] = s.lines[y][x]
		}
	}
	s.lines = lines
	s.Cols, s.Rows = cols, rows
	s.scrollTop, s.scrollBottom = 0, rows-1
	// The kept rows were captured at another width; keeping them shows
	// stale wrapped text above a redraw. xterm reflows; we drop them and
	// let the program's own redraw rebuild the screen.
	s.Scrollback = nil
	s.resetTabs()
	s.cursorClamp()
	s.pendingWrap = false
}

// Row returns row y of the visible grid.
func (s *Screen) Row(y int) []Cell {
	if y < 0 || y >= len(s.lines) {
		return nil
	}
	return s.lines[y]
}

// Visible returns the visible grid.
func (s *Screen) Visible() [][]Cell { return s.lines }

// TakeReplies drains the bytes the screen owes the program (cursor
// position reports, device attributes).
func (s *Screen) TakeReplies() []byte {
	if len(s.replies) == 0 {
		return nil
	}
	b := s.replies
	s.replies = nil
	return b
}

func (s *Screen) reply(text string) {
	s.replies = append(s.replies, text...)
}

func (s *Screen) cursorClamp() {
	if s.CursorX < 0 {
		s.CursorX = 0
	}
	if s.CursorX >= s.Cols {
		s.CursorX = s.Cols - 1
	}
	lo, hi := 0, s.Rows-1
	if s.originMode {
		lo, hi = s.scrollTop, s.scrollBottom
	}
	if s.CursorY < lo {
		s.CursorY = lo
	}
	if s.CursorY > hi {
		s.CursorY = hi
	}
}

// --- printing ---

func (s *Screen) put(r rune) {
	if isCombining(r) {
		// A zero-width mark joins the cell before the cursor.
		x := s.CursorX - 1
		if s.pendingWrap {
			x = s.CursorX
		}
		if x >= 0 && s.CursorY < len(s.lines) && x < len(s.lines[s.CursorY]) {
			line := s.lines[s.CursorY]
			if line[x].Width == 0 && x > 0 {
				x--
			}
			line[x].Combining = append(line[x].Combining, r)
		}
		return
	}
	if s.decCharset {
		if mapped, ok := decGraphics[r]; ok {
			r = mapped
		}
	}
	s.lastRune = r
	w := 1
	if isWide(r) {
		w = 2
	}
	if s.pendingWrap {
		if s.AutoWrap {
			s.CursorX = 0
			s.lineFeed()
		}
		s.pendingWrap = false
	}
	if w == 2 && s.CursorX == s.Cols-1 {
		if s.AutoWrap {
			s.clearCell(s.lines[s.CursorY], s.CursorX)
			s.CursorX = 0
			s.lineFeed()
		} else {
			s.CursorX = s.Cols - 2
		}
	}
	line := s.lines[s.CursorY]
	if s.insertMode {
		w2 := w
		if w2 > s.Cols-s.CursorX {
			w2 = s.Cols - s.CursorX
		}
		copy(line[s.CursorX+w2:], line[s.CursorX:s.Cols-w2])
		for x := s.CursorX; x < s.CursorX+w2; x++ {
			line[x] = s.blankCell()
		}
	}
	// Clear any wide pair the new glyph overlaps, both halves.
	s.clearCell(line, s.CursorX)
	if w == 2 && s.CursorX+1 < s.Cols {
		s.clearCell(line, s.CursorX+1)
	}
	line[s.CursorX] = Cell{Rune: r, Width: uint8(w), Fg: s.attr.fg, Bg: s.attr.bg, Attr: s.attr.flags,
		UnderlineStyle: s.attr.ulStyle, UnderlineColor: s.attr.ulColor, Link: s.curLink}
	if w == 2 && s.CursorX+1 < s.Cols {
		line[s.CursorX+1] = Cell{Rune: ' ', Width: 0, Placeholder: true, Bg: s.attr.bg}
	}
	s.CursorX += w
	if s.CursorX >= s.Cols {
		s.CursorX = s.Cols - 1
		s.pendingWrap = true
	}
}

// clearCell blanks one cell and the other half of any wide glyph it is
// part of, so no orphaned placeholder is left behind.
func (s *Screen) clearCell(line []Cell, x int) {
	if x < 0 || x >= len(line) {
		return
	}
	c := line[x]
	if c.Width == 0 && x > 0 {
		line[x-1] = Cell{Rune: ' ', Width: 1, Bg: s.attr.bg}
	}
	if c.Width == 2 && x+1 < len(line) && line[x+1].Width == 0 {
		line[x+1] = s.blankCell()
	}
	line[x] = s.blankCell()
}

// blankRange clears cells [x0, x1) with the current background, keeping
// wide pairs whole.
func (s *Screen) blankRange(line []Cell, x0, x1 int) {
	if x0 < 0 {
		x0 = 0
	}
	if x1 > len(line) {
		x1 = len(line)
	}
	for x := x0; x < x1; x++ {
		s.clearCell(line, x)
	}
}

func isWide(r rune) bool {
	return (r >= 0x1100 && r <= 0x115f) || (r >= 0x2e80 && r <= 0xa4cf) ||
		(r >= 0xac00 && r <= 0xd7a3) || (r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe30 && r <= 0xfe4f) || (r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) || (r >= 0x20000 && r <= 0x3fffd)
}

func isCombining(r rune) bool {
	if r == 0x200d || r == 0xfe0f || r == 0xfe0e {
		return true
	}
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r)
}

// decGraphics maps the DEC special graphics set (ESC ( 0) to box drawing.
var decGraphics = map[rune]rune{
	'`': '◆', 'a': '▒', 'b': '␉', 'c': '␌', 'd': '␍', 'e': '␊', 'f': '°',
	'g': '±', 'h': '␤', 'i': '␋', 'j': '┘', 'k': '┐', 'l': '┌', 'm': '└',
	'n': '┼', 'o': '⎺', 'p': '⎻', 'q': '─', 'r': '⎼', 's': '⎽', 't': '├',
	'u': '┤', 'v': '┴', 'w': '┬', 'x': '│', 'y': '≤', 'z': '≥', '{': 'π',
	'|': '≠', '}': '£', '~': '·',
}

func (s *Screen) lineFeed() {
	if s.CursorY == s.scrollBottom {
		s.scrollUp(1)
	} else if s.CursorY < s.Rows-1 {
		s.CursorY++
	}
	s.pendingWrap = false
}

func (s *Screen) reverseLineFeed() {
	if s.CursorY == s.scrollTop {
		s.scrollDown(1)
	} else if s.CursorY > 0 {
		s.CursorY--
	}
}

func (s *Screen) scrollUp(n int) {
	if n <= 0 {
		return
	}
	top, bottom := s.scrollTop, s.scrollBottom
	if top == 0 && !s.Alt {
		for i := 0; i < n && i < bottom-top+1; i++ {
			s.Scrollback = append(s.Scrollback, s.lines[top])
		}
		if len(s.Scrollback) > 2000 {
			s.Scrollback = s.Scrollback[len(s.Scrollback)-2000:]
		}
	}
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	copy(s.lines[top:bottom+1-n], s.lines[top+n:bottom+1])
	for y := bottom - n + 1; y <= bottom; y++ {
		if y >= 0 && y < len(s.lines) {
			s.lines[y] = blankLine(s.Cols)
		}
	}
}

func (s *Screen) scrollDown(n int) {
	if n <= 0 {
		return
	}
	top, bottom := s.scrollTop, s.scrollBottom
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	copy(s.lines[top+n:bottom+1], s.lines[top:bottom+1-n])
	for y := top; y < top+n; y++ {
		s.lines[y] = blankLine(s.Cols)
	}
}

// --- escape sequences ---

type escState uint8

const (
	stGround escState = iota
	stEsc
	stCSI
	stOSC
	stOSCEsc
	stCharSet
)

// Parser feeds bytes into a Screen.
type Parser struct {
	S     *Screen
	state escState
	csi   []byte
	osc   []byte
	utf8  []byte
	// charset is the G0 designation byte being read (ESC ( x).
	charset string
}

// NewParser makes a parser on a screen.
func NewParser(s *Screen) *Parser { return &Parser{S: s} }

// Feed parses the bytes a program wrote.
func (p *Parser) Feed(data []byte) {
	for i := 0; i < len(data); i++ {
		b := data[i]
		switch p.state {
		case stGround:
			p.ground(b)
		case stEsc:
			p.esc(b)
		case stCSI:
			if b == 0x18 || b == 0x1a {
				// CAN/SUB abort the sequence.
				p.state = stGround
				p.csi = p.csi[:0]
			} else if b >= 0x40 && b <= 0x7e {
				p.csi = append(p.csi, b)
				p.csiDispatch()
				p.state = stGround
				p.csi = p.csi[:0]
			} else if b == 0x1b {
				p.state = stEsc
			} else if b >= 0x20 && b <= 0x3f {
				p.csi = append(p.csi, b)
			} else if b == '\n' || b == '\r' || b == 0x08 {
				p.ground(b)
			}
		case stOSC:
			if b == 0x18 || b == 0x1a {
				p.state = stGround
				p.osc = p.osc[:0]
				continue
			}
			p.osc = append(p.osc, b)
			if b == 0x07 {
				p.oscDispatch()
				p.state = stGround
				p.osc = p.osc[:0]
			} else if b == 0x1b {
				p.state = stOSCEsc
			} else if len(p.osc) > 1<<20 {
				p.osc = p.osc[:0]
				p.state = stGround
			}
		case stOSCEsc:
			if b == '\\' {
				p.oscDispatch()
				p.state = stGround
				p.osc = p.osc[:0]
			} else {
				p.osc = append(p.osc, 0x1b, b)
				p.state = stOSC
			}
		case stCharSet:
			p.charsetSelect(b)
			p.state = stGround
		}
	}
}

func (p *Parser) charsetSelect(b byte) {
	switch p.charset {
	case "(":
		p.S.decCharset = b == '0'
	}
}

func (p *Parser) ground(b byte) {
	if len(p.utf8) > 0 || b >= 0x80 {
		p.utf8 = append(p.utf8, b)
		if !utf8.FullRune(p.utf8) {
			if len(p.utf8) > 4 {
				p.utf8 = p.utf8[:0]
			}
			return
		}
		r, _ := utf8.DecodeRune(p.utf8)
		p.utf8 = p.utf8[:0]
		p.S.put(r)
		return
	}
	switch b {
	case 0x1b:
		p.state = stEsc
	case '\r':
		p.S.CursorX = 0
		p.S.pendingWrap = false
	case '\n', 0x0b, 0x0c:
		p.S.lineFeed()
	case '\b':
		if p.S.CursorX > 0 {
			p.S.CursorX--
			p.S.pendingWrap = false
		}
	case '\t':
		p.S.tabForward(1)
	case 0x07:
		// bell: nothing
	case 0x0e: // SO: shift out, G1 — not used
	case 0x0f: // SI: shift in, G0
	default:
		if b >= 0x20 {
			p.S.put(rune(b))
		}
	}
}

func (s *Screen) tabForward(n int) {
	for i := 0; i < n; i++ {
		x := s.CursorX + 1
		for x < s.Cols && !s.tabStops[x] {
			x++
		}
		if x >= s.Cols {
			x = s.Cols - 1
		}
		s.CursorX = x
	}
	s.pendingWrap = false
}

func (s *Screen) tabBackward(n int) {
	for i := 0; i < n; i++ {
		x := s.CursorX - 1
		for x > 0 && !s.tabStops[x] {
			x--
		}
		if x < 0 {
			x = 0
		}
		s.CursorX = x
	}
	s.pendingWrap = false
}

func (p *Parser) esc(b byte) {
	p.state = stGround
	switch b {
	case '[':
		p.state = stCSI
		p.csi = p.csi[:0]
	case ']':
		p.state = stOSC
		p.osc = p.osc[:0]
	case '(', ')', '*', '+':
		p.charset = string(b)
		p.state = stCharSet
	case '#':
		// DEC line attributes (DECALN etc): ignored
		p.state = stCharSet
		p.charset = "#"
	case '7':
		p.S.saveCursor()
	case '8':
		p.S.restoreCursor()
	case 'D':
		p.S.lineFeed()
	case 'E':
		p.S.CursorX = 0
		p.S.lineFeed()
	case 'M':
		p.S.reverseLineFeed()
	case 'H':
		if p.S.CursorX < len(p.S.tabStops) {
			p.S.tabStops[p.S.CursorX] = true
		}
	case 'c':
		s := p.S
		cols, rows := s.Cols, s.Rows
		title := s.Title
		*s = *NewScreen(cols, rows)
		s.Title = title
	case '=':
		p.S.AppCursor = false
	case '>':
		p.S.AppCursor = true
	}
}

func (p *Parser) oscDispatch() {
	// The terminator was collected with the payload (BEL or ESC \).
	osc := strings.TrimRight(string(p.osc), "\x07\x1b\\")
	cmd, rest, has := strings.Cut(osc, ";")
	if !has {
		return
	}
	switch cmd {
	case "0", "2":
		p.S.Title = sanitizeTitle(rest)
	case "1":
		// icon name: nothing
	case "7":
		// OSC 7: the current working directory as a file:// URL.
		if cwd := fileURLPath(rest); cwd != "" {
			p.S.Cwd = cwd
		}
	case "7577":
		// OSC 7577: how to resume the program running here.
		if r := strings.TrimSpace(sanitizeTitle(rest)); r != "" {
			p.S.Resume = r
		}
	case "8":
		// OSC 8: hyperlinks. "params;uri"; an empty uri ends the link.
		_, uri, ok := strings.Cut(rest, ";")
		if !ok {
			return
		}
		uri = strings.TrimSpace(uri)
		if uri == "" {
			p.S.curLink = 0
			return
		}
		if len(p.S.Links) > 4096 {
			p.S.Links = p.S.Links[:0]
		}
		p.S.Links = append(p.S.Links, uri)
		p.S.curLink = int32(len(p.S.Links))
	case "52":
		// clipboard: not wired
	}
}

// fileURLPath turns an OSC 7 file://host/path value into the path,
// percent-decoded.
func fileURLPath(v string) string {
	v = strings.TrimSpace(v)
	const scheme = "file://"
	if !strings.HasPrefix(v, scheme) {
		return ""
	}
	rest := v[len(scheme):]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[i:]
	} else {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(rest); i++ {
		if rest[i] == '%' && i+2 < len(rest) {
			hi, ok1 := hexVal(rest[i+1])
			lo, ok2 := hexVal(rest[i+2])
			if ok1 && ok2 {
				b.WriteByte(hi<<4 | lo)
				i += 2
				continue
			}
		}
		b.WriteByte(rest[i])
	}
	p := b.String()
	if p == "/" {
		return "/"
	}
	return strings.TrimRight(p, "/")
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func sanitizeTitle(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x20 && r != 0x7f {
			b.WriteRune(r)
		}
	}
	if len(b.String()) > 200 {
		return b.String()[:200]
	}
	return b.String()
}

func (s *Screen) saveCursor() {
	s.savedX, s.savedY, s.savedAttr = s.CursorX, s.CursorY, s.attr
}

func (s *Screen) restoreCursor() {
	s.CursorX, s.CursorY, s.attr = s.savedX, s.savedY, s.savedAttr
	s.cursorClamp()
}

// param is one SGR/CSI parameter: its leading number and the colon
// sub-parameters, such as 38:2::255:0:0 or 4:3.
type param struct {
	main int
	sub  []int
}

func parseParams(body string) []param {
	if body == "" {
		return nil
	}
	groups := strings.Split(body, ";")
	out := make([]param, 0, len(groups))
	for _, g := range groups {
		parts := strings.Split(g, ":")
		parse := func(s string) int {
			if s == "" {
				return -1
			}
			n, err := strconv.Atoi(s)
			if err != nil {
				return 0
			}
			return n
		}
		pr := param{main: parse(parts[0])}
		if len(parts) > 1 {
			pr.sub = make([]int, 0, len(parts)-1)
			for _, part := range parts[1:] {
				pr.sub = append(pr.sub, parse(part))
			}
		}
		out = append(out, pr)
	}
	return out
}

func pnum(ps []param, i, def int) int {
	if i < len(ps) && ps[i].main > 0 {
		return ps[i].main
	}
	return def
}

// csiDispatch runs one CSI sequence.
func (p *Parser) csiDispatch() {
	s := p.S
	seq := string(p.csi)
	if seq == "" {
		return
	}
	final := seq[len(seq)-1]
	body := seq[:len(seq)-1]
	priv := byte(0)
	if len(body) > 0 && (body[0] == '?' || body[0] == '>' || body[0] == '!' || body[0] == '=') {
		priv = body[0]
		body = body[1:]
	}
	// A DECSCUSR is "Ps SP q": keep the space marker.
	sp := strings.HasSuffix(body, " ")
	if sp {
		body = strings.TrimSuffix(body, " ")
	}
	ps := parseParams(body)
	num := func(i, def int) int { return pnum(ps, i, def) }

	switch final {
	case 'A':
		s.CursorY -= num(0, 1)
	case 'B', 'e':
		s.CursorY += num(0, 1)
	case 'C', 'a':
		s.CursorX += num(0, 1)
	case 'D':
		s.CursorX -= num(0, 1)
	case 'E':
		s.CursorX = 0
		s.CursorY += num(0, 1)
	case 'F':
		s.CursorX = 0
		s.CursorY -= num(0, 1)
	case 'G', '`':
		s.CursorX = num(0, 1) - 1
	case 'd':
		row := num(0, 1) - 1
		if s.originMode {
			row += s.scrollTop
		}
		s.CursorY = row
	case 'H', 'f':
		row := num(0, 1) - 1
		if s.originMode {
			row += s.scrollTop
		}
		s.CursorY = row
		if len(ps) > 1 {
			s.CursorX = pnum(ps, 1, 1) - 1
		} else {
			s.CursorX = 0
		}
	case 'J':
		s.eraseDisplay(num(0, 0))
	case 'K':
		s.eraseLine(num(0, 0))
	case 'L':
		s.insertLines(num(0, 1))
	case 'M':
		s.deleteLines(num(0, 1))
	case 'P':
		s.deleteChars(num(0, 1))
	case '@':
		s.insertChars(num(0, 1))
	case 'X':
		s.eraseChars(num(0, 1))
	case 'S':
		s.scrollUp(num(0, 1))
	case 'T':
		s.scrollDown(num(0, 1))
	case 'I':
		s.tabForward(num(0, 1))
	case 'Z':
		s.tabBackward(num(0, 1))
	case 'b':
		// REP: repeat the last printed glyph n times.
		if s.lastRune != 0 {
			for i := 0; i < num(0, 1); i++ {
				s.put(s.lastRune)
			}
		}
	case 'g':
		switch num(0, 0) {
		case 0:
			if s.CursorX < len(s.tabStops) {
				s.tabStops[s.CursorX] = false
			}
		case 3:
			for i := range s.tabStops {
				s.tabStops[i] = false
			}
		}
	case 'r':
		top := num(0, 1) - 1
		bottom := s.Rows - 1
		if len(ps) > 1 && ps[1].main > 0 {
			bottom = ps[1].main - 1
		}
		if top < 0 {
			top = 0
		}
		if bottom >= s.Rows {
			bottom = s.Rows - 1
		}
		if top < bottom {
			s.scrollTop, s.scrollBottom = top, bottom
			if s.originMode {
				s.CursorX, s.CursorY = 0, s.scrollTop
			} else {
				s.CursorX, s.CursorY = 0, 0
			}
			s.pendingWrap = false
		}
	case 's':
		s.saveCursor()
	case 'u':
		if priv == 0 {
			s.restoreCursor()
		}
		// CSI = ... u (kitty keyboard protocol) and CSI ? u are queries
		// the emulator does not answer; nothing to restore.
	case 'm':
		s.sgr(ps)
	case 'h':
		s.setModes(priv, ps, true)
	case 'l':
		s.setModes(priv, ps, false)
	case 'p':
		if priv == '!' {
			s.softReset()
		}
	case 'n':
		if num(0, 0) == 6 {
			s.reply("\x1b[" + strconv.Itoa(s.CursorY+1) + ";" + strconv.Itoa(s.CursorX+1) + "R")
		}
	case 'c':
		if priv == '>' {
			s.reply("\x1b[>0;1;0c")
		} else if priv == 0 {
			s.reply("\x1b[?62;22c")
		}
	case 'q':
		if sp {
			s.setCursorStyle(num(0, 0))
		}
	}
	s.cursorClamp()
	// xterm wraps on the next printable character when the cursor rests
	// past the last column. Only cursor movements and CR/LF clear that
	// pending state; an SGR, a scroll or an erase at the same position
	// must keep it, or a redraw lands one row off (duplicated lines).
	switch final {
	case 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'f', '`', 'd', 'a', 'e', 'b':
		s.pendingWrap = false
	}
}

func (s *Screen) setCursorStyle(n int) {
	switch n {
	case 0, 1:
		s.CursorStyle = CursorBlock
		if n == 1 {
			s.CursorVisible = true
		}
	case 2:
		s.CursorStyle = CursorBlock
	case 3, 4:
		s.CursorStyle = CursorUnderline
	case 5, 6:
		s.CursorStyle = CursorBar
	}
}

// softReset is DECSTR (CSI ! p): modes and attributes back to defaults.
func (s *Screen) softReset() {
	s.attr = attr{}
	s.insertMode, s.originMode = false, false
	s.AutoWrap = true
	s.AppCursor = false
	s.scrollTop, s.scrollBottom = 0, s.Rows-1
	s.CursorVisible = true
	s.CursorStyle = CursorBlock
	s.decCharset = false
	s.pendingWrap = false
}

func (s *Screen) eraseDisplay(mode int) {
	switch mode {
	case 0: // cursor to end
		s.eraseLine(0)
		for y := s.CursorY + 1; y < s.Rows; y++ {
			s.lines[y] = blankLine(s.Cols)
		}
	case 1: // start to cursor
		for y := 0; y < s.CursorY; y++ {
			s.lines[y] = blankLine(s.Cols)
		}
		s.eraseLine(1)
	case 2, 3: // whole screen
		for y := 0; y < s.Rows; y++ {
			s.lines[y] = blankLine(s.Cols)
		}
		if mode == 3 {
			s.Scrollback = nil
		}
	}
}

func (s *Screen) eraseLine(mode int) {
	line := s.lines[s.CursorY]
	switch mode {
	case 0:
		s.blankRange(line, s.CursorX, s.Cols)
	case 1:
		s.blankRange(line, 0, s.CursorX+1)
	case 2:
		s.blankRange(line, 0, s.Cols)
	}
}

func (s *Screen) insertLines(n int) {
	if s.CursorY < s.scrollTop || s.CursorY > s.scrollBottom {
		return
	}
	top, bottom := s.CursorY, s.scrollBottom
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	copy(s.lines[top+n:bottom+1], s.lines[top:bottom+1-n])
	for y := top; y < top+n; y++ {
		s.lines[y] = blankLine(s.Cols)
	}
}

func (s *Screen) deleteLines(n int) {
	if s.CursorY < s.scrollTop || s.CursorY > s.scrollBottom {
		return
	}
	top, bottom := s.CursorY, s.scrollBottom
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	copy(s.lines[top:bottom+1-n], s.lines[top+n:bottom+1])
	for y := bottom - n + 1; y <= bottom; y++ {
		s.lines[y] = blankLine(s.Cols)
	}
}

func (s *Screen) insertChars(n int) {
	line := s.lines[s.CursorY]
	if n > s.Cols-s.CursorX {
		n = s.Cols - s.CursorX
	}
	// Keep a wide glyph from being split at the insertion point.
	if s.CursorX > 0 && line[s.CursorX].Width == 0 {
		s.clearCell(line, s.CursorX)
	}
	copy(line[s.CursorX+n:], line[s.CursorX:s.Cols-n])
	for x := s.CursorX; x < s.CursorX+n; x++ {
		line[x] = s.blankCell()
	}
	// A wide glyph pushed off the end loses both halves.
	if line[s.Cols-1].Width == 2 {
		line[s.Cols-1] = s.blankCell()
	}
}

func (s *Screen) deleteChars(n int) {
	line := s.lines[s.CursorY]
	if n > s.Cols-s.CursorX {
		n = s.Cols - s.CursorX
	}
	if s.CursorX > 0 && line[s.CursorX].Width == 0 {
		s.clearCell(line, s.CursorX)
	}
	copy(line[s.CursorX:], line[s.CursorX+n:])
	for x := s.Cols - n; x < s.Cols; x++ {
		line[x] = s.blankCell()
	}
}

func (s *Screen) eraseChars(n int) {
	line := s.lines[s.CursorY]
	s.blankRange(line, s.CursorX, s.CursorX+n)
}

func (s *Screen) setModes(priv byte, ps []param, on bool) {
	for _, pr := range ps {
		n := pr.main
		if n <= 0 {
			continue
		}
		if priv == '?' {
			switch n {
			case 25:
				s.CursorVisible = on
			case 1:
				s.AppCursor = on
			case 6:
				s.originMode = on
				s.CursorX, s.CursorY = 0, s.scrollTop
			case 7:
				s.AutoWrap = on
			case 2004:
				s.BracketedPaste = on
			case 1000, 1002, 1003:
				if on {
					s.MouseMode = n
				} else if s.MouseMode == n {
					s.MouseMode = 0
				}
			case 9:
				s.MouseX10 = on
				if !on && s.MouseMode == 0 {
					s.MouseX10 = false
				}
			case 1006:
				s.MouseSGR = on
			case 1015:
				s.MouseUrxvt = on
			case 1004:
				s.FocusReporting = on
			case 2026:
				s.SyncUpdates = on
			case 1049, 1047, 47:
				if on && !s.Alt {
					s.mainLines, s.mainX, s.mainY = s.lines, s.CursorX, s.CursorY
					s.lines = blankLines(s.Cols, s.Rows)
					s.Alt = true
					s.CursorX, s.CursorY = 0, 0
					s.scrollTop, s.scrollBottom = 0, s.Rows-1
				} else if !on && s.Alt {
					s.lines, s.CursorX, s.CursorY = s.mainLines, s.mainX, s.mainY
					s.Alt = false
					s.scrollTop, s.scrollBottom = 0, s.Rows-1
					s.cursorClamp()
				}
			}
		} else if priv == 0 {
			switch n {
			case 4:
				s.insertMode = on
			}
		}
	}
}

// sgr applies a Select Graphic Rendition list, in the semicolon and colon
// forms xterm accepts.
func (s *Screen) sgr(ps []param) {
	if len(ps) == 0 {
		s.attr = attr{}
		return
	}
	setFg := func(c Color) { s.attr.fg = c }
	setBg := func(c Color) { s.attr.bg = c }
	for i := 0; i < len(ps); i++ {
		pr := ps[i]
		n := pr.main
		if n <= 0 {
			s.attr = attr{}
			continue
		}
		switch {
		case n == 1:
			s.attr.flags |= Bold
		case n == 2:
			s.attr.flags |= Dim
		case n == 3:
			s.attr.flags |= Italic
		case n == 4:
			// 4:0 off; 4:1 single, 4:2 double, 4:3 curly, 4:4 dotted, 4:5 dashed.
			style := uint8(UnderlineSingle)
			if len(pr.sub) > 0 {
				style = uint8(clampSub(pr.sub[0]))
			}
			if style == 0 {
				s.attr.flags &^= Underline
				s.attr.ulStyle = UnderlineNone
			} else {
				if style > UnderlineDashed {
					style = UnderlineSingle
				}
				s.attr.flags |= Underline
				s.attr.ulStyle = style
			}
		case n == 7:
			s.attr.flags |= Reverse
		case n == 9:
			s.attr.flags |= Strike
		case n == 21:
			s.attr.flags |= Underline
			s.attr.ulStyle = UnderlineDouble
		case n == 22:
			s.attr.flags &^= Bold | Dim
		case n == 23:
			s.attr.flags &^= Italic
		case n == 24:
			s.attr.flags &^= Underline
			s.attr.ulStyle = UnderlineNone
			s.attr.ulColor = Color{}
		case n == 27:
			s.attr.flags &^= Reverse
		case n == 29:
			s.attr.flags &^= Strike
		case n >= 30 && n <= 37:
			setFg(Color{Kind: ColorANSI, Val: uint32(n - 30)})
		case n == 39:
			setFg(Color{})
		case n >= 40 && n <= 47:
			setBg(Color{Kind: ColorANSI, Val: uint32(n - 40)})
		case n == 49:
			setBg(Color{})
		case n >= 90 && n <= 97:
			setFg(Color{Kind: ColorANSI, Val: uint32(n - 90 + 8)})
		case n >= 100 && n <= 107:
			setBg(Color{Kind: ColorANSI, Val: uint32(n - 100 + 8)})
		case n == 58 || n == 59:
			// Underline colour: 58;5;n, 58;2;r;g;b and the colon forms.
			if n == 59 {
				s.attr.ulColor = Color{}
				continue
			}
			if pr := ps[i]; len(pr.sub) > 0 {
				if c, ok := sgrColorSub(pr.sub); ok {
					s.attr.ulColor = c
				}
			} else if i+1 < len(ps) {
				switch ps[i+1].main {
				case 5:
					if i+2 < len(ps) {
						s.attr.ulColor = Color{Kind: ColorIndexed, Val: uint32(clamp8(ps[i+2].main))}
					}
					i += 2
				case 2:
					if i+4 < len(ps) {
						s.attr.ulColor = Color{Kind: ColorRGB, Val: packRGB(ps[i+2].main, ps[i+3].main, ps[i+4].main)}
					}
					i += 4
				}
			}
		case n == 38 || n == 48:
			isFg := n == 38
			var c Color
			var ok bool
			// Colon form: 38:5:n or 38:2[:cs]:r:g:b.
			if len(pr.sub) > 0 {
				switch pr.sub[0] {
				case 5:
					if len(pr.sub) >= 2 {
						c, ok = Color{Kind: ColorIndexed, Val: uint32(clamp8(pr.sub[1]))}, true
					}
				case 2:
					// The colours are the last three values: an optional
					// colour-space field sits between 2 and them.
					if len(pr.sub) >= 4 {
						vals := pr.sub[len(pr.sub)-3:]
						c, ok = Color{Kind: ColorRGB, Val: packRGB(vals[0], vals[1], vals[2])}, true
					}
				}
			} else if i+1 < len(ps) {
				switch ps[i+1].main {
				case 5:
					if i+2 < len(ps) {
						c, ok = Color{Kind: ColorIndexed, Val: uint32(clamp8(ps[i+2].main))}, true
					}
					i += 2
				case 2:
					if i+4 < len(ps) {
						c, ok = Color{Kind: ColorRGB, Val: packRGB(ps[i+2].main, ps[i+3].main, ps[i+4].main)}, true
					}
					i += 4
				default:
					i++
				}
			}
			if ok {
				if isFg {
					setFg(c)
				} else {
					setBg(c)
				}
			}
		}
	}
}

// sgrColorSub decodes a colon colour selector tail: [5, n] or [2, ...r,g,b].
func sgrColorSub(sub []int) (Color, bool) {
	if len(sub) == 0 {
		return Color{}, false
	}
	switch sub[0] {
	case 5:
		if len(sub) >= 2 {
			return Color{Kind: ColorIndexed, Val: uint32(clamp8(sub[1]))}, true
		}
	case 2:
		if len(sub) >= 5 {
			// 2:cs:r:g:b (empty cs reads as -1).
			vals := sub[len(sub)-3:]
			return Color{Kind: ColorRGB, Val: packRGB(vals[0], vals[1], vals[2])}, true
		}
		if len(sub) == 4 {
			vals := sub[1:]
			return Color{Kind: ColorRGB, Val: packRGB(vals[0], vals[1], vals[2])}, true
		}
	}
	return Color{}, false
}

func clampSub(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

func packRGB(r, g, b int) uint32 {
	return uint32(clamp8(r))<<16 | uint32(clamp8(g))<<8 | uint32(clamp8(b))
}

func clamp8(n int) int {
	if n < 0 {
		return 0
	}
	if n > 255 {
		return 255
	}
	return n
}

// ansi16 is the xterm palette for the 16 named colours.
var ansi16 = [16]uint32{
	0x000000, 0xcd3131, 0x0dbc79, 0xe5e510, 0x2472c8, 0xbc3fbc, 0x11a8cd, 0xe5e5e5,
	0x666666, 0xf14c4c, 0x23d18b, 0xf5f543, 0x3b8eea, 0xd670d6, 0x29b8db, 0xffffff,
}
