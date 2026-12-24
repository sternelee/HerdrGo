package term

// A terminal screen: a cell grid the parser paints into, and the escapes
// an xterm takes. Enough of them for what herdr-core paints: cursor
// movement, erasing, scrolling regions, insert/delete, SGR colours and
// attributes, modes, the alternate screen, DEC line drawing and UTF-8.

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Color is an RGB colour; Set false is the theme's default.
type Color struct {
	RGB uint32
	Set bool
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

// Cell is one glyph of the grid.
type Cell struct {
	Rune        rune
	Fg, Bg      Color
	Attr        uint8
	Width       uint8 // 1 or 2; 0 is the second half of a wide glyph
	Placeholder bool
}

// Screen is a terminal's state.
type Screen struct {
	Cols, Rows int
	lines      [][]Cell
	Scrollback [][]Cell

	CursorX, CursorY int
	CursorVisible    bool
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

	replies []byte
}

type attr struct {
	fg, bg Color
	flags  uint8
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
	return s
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

// Resize reflows nothing: it keeps the top rows and resets the grid, as
// xterm does for a size the scrollback was not captured at.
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
	if s.CursorY < 0 {
		s.CursorY = 0
	}
	if s.CursorY >= s.Rows {
		s.CursorY = s.Rows - 1
	}
}

// --- printing ---

func (s *Screen) put(r rune) {
	w := 1
	if isWide(r) {
		w = 2
	}
	if s.pendingWrap {
		s.CursorX = 0
		s.lineFeed()
		s.pendingWrap = false
	}
	if w == 2 && s.CursorX == s.Cols-1 {
		if s.AutoWrap {
			s.lines[s.CursorY][s.CursorX] = s.blankCell()
			s.CursorX = 0
			s.lineFeed()
		} else {
			s.CursorX = s.Cols - 2
		}
	}
	line := s.lines[s.CursorY]
	// A wide glyph overwrites the second half it lands on, and vice versa.
	if line[s.CursorX].Width == 0 && s.CursorX > 0 {
		line[s.CursorX-1] = s.blankCell()
	}
	line[s.CursorX] = Cell{Rune: r, Width: uint8(w), Fg: s.attr.fg, Bg: s.attr.bg, Attr: s.attr.flags}
	if w == 2 && s.CursorX+1 < s.Cols {
		line[s.CursorX+1] = Cell{Rune: ' ', Width: 0, Placeholder: true, Bg: s.attr.bg}
	}
	s.CursorX += w
	if s.CursorX >= s.Cols {
		s.CursorX = s.Cols - 1
		s.pendingWrap = true
	}
}

func isWide(r rune) bool {
	return (r >= 0x1100 && r <= 0x115f) || (r >= 0x2e80 && r <= 0xa4cf) ||
		(r >= 0xac00 && r <= 0xd7a3) || (r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe30 && r <= 0xfe4f) || (r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) || (r >= 0x20000 && r <= 0x3fffd)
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
		for i := 0; i < n; i++ {
			if bottom-top+1 >= s.Rows {
				s.Scrollback = append(s.Scrollback, s.lines[top])
			}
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
	S      *Screen
	state  escState
	csi    []byte
	osc    []byte
	utf8   []byte
	sawEsc bool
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
			if b >= 0x40 && b <= 0x7e {
				p.csi = append(p.csi, b)
				p.csiDispatch()
				p.state = stGround
				p.csi = p.csi[:0]
			} else if b == 0x1b {
				p.state = stEsc
			} else if b >= 0x20 && b <= 0x3f {
				p.csi = append(p.csi, b)
			} else if b == '\n' || b == '\r' || b == 0x08 {
				// C0 inside CSI is executed, as xterm does.
				p.ground(b)
			}
		case stOSC:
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
			p.state = stGround
		}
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
		x := (p.S.CursorX/8 + 1) * 8
		if x >= p.S.Cols {
			x = p.S.Cols - 1
		}
		p.S.CursorX = x
	case 0x07:
		// bell: nothing
	default:
		if b >= 0x20 {
			p.S.put(rune(b))
		}
	}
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
	case '(', ')', '*', '+', '#':
		p.state = stCharSet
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
	case 'c':
		// RIS: reset to a blank screen.
		s := p.S
		cols, rows := s.Cols, s.Rows
		*s = *NewScreen(cols, rows)
	case '=':
		p.S.AppCursor = false
	case '>':
		p.S.AppCursor = true
	}
}

func (p *Parser) oscDispatch() {
	s := string(p.osc)
	// OSC 8 hyperlinks, 133/1337 markers, titles: not drawn yet.
	_ = s
}

func (s *Screen) saveCursor() {
	s.savedX, s.savedY, s.savedAttr = s.CursorX, s.CursorY, s.attr
}

func (s *Screen) restoreCursor() {
	s.CursorX, s.CursorY, s.attr = s.savedX, s.savedY, s.savedAttr
	s.cursorClamp()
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
	if len(body) > 0 && (body[0] == '?' || body[0] == '>' || body[0] == '!') {
		priv = body[0]
		body = body[1:]
	}
	// a param list "a;b;c", empty meaning its default.
	parts := strings.Split(body, ";")
	nums := make([]int, len(parts))
	for i, part := range parts {
		if part == "" {
			nums[i] = -1
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			n = 0
		}
		nums[i] = n
	}
	num := func(i, def int) int {
		if i < len(nums) && nums[i] > 0 {
			return nums[i]
		}
		return def
	}
	flag := func(i int) bool {
		return i < len(nums) && nums[i] > 0
	}
	_ = flag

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
		s.CursorY = num(0, 1) - 1
	case 'H', 'f':
		s.CursorY = num(0, 1) - 1
		if len(nums) > 1 {
			s.CursorX = num(1, 1) - 1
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
	case 'r':
		top := num(0, 1) - 1
		bottom := s.Rows - 1
		if len(nums) > 1 && nums[1] > 0 {
			bottom = nums[1] - 1
		}
		if top < 0 {
			top = 0
		}
		if bottom >= s.Rows {
			bottom = s.Rows - 1
		}
		if top < bottom {
			s.scrollTop, s.scrollBottom = top, bottom
			s.CursorX, s.CursorY = 0, top
		}
	case 's':
		s.saveCursor()
	case 'u':
		s.restoreCursor()
	case 'm':
		s.sgr(nums)
	case 'h':
		s.setModes(priv, nums, true)
	case 'l':
		s.setModes(priv, nums, false)
	case 'n':
		if num(0, 0) == 6 {
			s.reply("\x1b[" + strconv.Itoa(s.CursorY+1) + ";" + strconv.Itoa(s.CursorX+1) + "R")
		}
	case 'c':
		if priv == 0 {
			s.reply("\x1b[?62;22c")
		}
	}
	s.cursorClamp()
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
		for x := s.CursorX; x < s.Cols; x++ {
			line[x] = s.blankCell()
		}
	case 1:
		for x := 0; x <= s.CursorX && x < s.Cols; x++ {
			line[x] = s.blankCell()
		}
	case 2:
		for x := 0; x < s.Cols; x++ {
			line[x] = s.blankCell()
		}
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
	copy(line[s.CursorX+n:], line[s.CursorX:s.Cols-n])
	for x := s.CursorX; x < s.CursorX+n; x++ {
		line[x] = s.blankCell()
	}
}

func (s *Screen) deleteChars(n int) {
	line := s.lines[s.CursorY]
	if n > s.Cols-s.CursorX {
		n = s.Cols - s.CursorX
	}
	copy(line[s.CursorX:], line[s.CursorX+n:])
	for x := s.Cols - n; x < s.Cols; x++ {
		line[x] = s.blankCell()
	}
}

func (s *Screen) eraseChars(n int) {
	line := s.lines[s.CursorY]
	for x := s.CursorX; x < s.CursorX+n && x < s.Cols; x++ {
		line[x] = s.blankCell()
	}
}

func (s *Screen) setModes(priv byte, nums []int, on bool) {
	for _, n := range nums {
		if n <= 0 {
			continue
		}
		if priv == '?' {
			switch n {
			case 25:
				s.CursorVisible = on
			case 1:
				s.AppCursor = on
			case 7:
				s.AutoWrap = on
			case 2004:
				s.BracketedPaste = on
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
		}
	}
}

// sgr applies a Select Graphic Rendition list.
func (s *Screen) sgr(nums []int) {
	if len(nums) == 0 {
		nums = []int{0}
	}
	for i := 0; i < len(nums); i++ {
		n := nums[i]
		switch {
		case n == 0 || n == -1:
			s.attr = attr{}
		case n == 1:
			s.attr.flags |= Bold
		case n == 2:
			s.attr.flags |= Dim
		case n == 3:
			s.attr.flags |= Italic
		case n == 4 || n == 21:
			s.attr.flags |= Underline
		case n == 7:
			s.attr.flags |= Reverse
		case n == 9:
			s.attr.flags |= Strike
		case n == 22:
			s.attr.flags &^= Bold | Dim
		case n == 23:
			s.attr.flags &^= Italic
		case n == 24:
			s.attr.flags &^= Underline
		case n == 27:
			s.attr.flags &^= Reverse
		case n == 29:
			s.attr.flags &^= Strike
		case n >= 30 && n <= 37:
			s.attr.fg = Color{RGB: ansi16[n-30], Set: true}
		case n == 39:
			s.attr.fg = Color{}
		case n >= 40 && n <= 47:
			s.attr.bg = Color{RGB: ansi16[n-40], Set: true}
		case n == 49:
			s.attr.bg = Color{}
		case n >= 90 && n <= 97:
			s.attr.fg = Color{RGB: ansi16[n-90+8], Set: true}
		case n >= 100 && n <= 107:
			s.attr.bg = Color{RGB: ansi16[n-100+8], Set: true}
		case n == 38 || n == 48:
			isFg := n == 38
			if i+1 >= len(nums) {
				break
			}
			switch nums[i+1] {
			case 5:
				if i+2 < len(nums) {
					c := Color{RGB: color256(nums[i+2]), Set: true}
					if isFg {
						s.attr.fg = c
					} else {
						s.attr.bg = c
					}
				}
				i += 2
			case 2:
				if i+4 < len(nums) {
					rgb := uint32(clamp8(nums[i+2]))<<16 | uint32(clamp8(nums[i+3]))<<8 | uint32(clamp8(nums[i+4]))
					c := Color{RGB: rgb, Set: true}
					if isFg {
						s.attr.fg = c
					} else {
						s.attr.bg = c
					}
				}
				i += 4
			default:
				i++
			}
		}
	}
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

// color256 maps an indexed colour to its RGB.
func color256(n int) uint32 {
	if n < 0 {
		n = 0
	}
	if n < 16 {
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
