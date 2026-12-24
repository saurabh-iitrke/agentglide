package main

import (
	"bytes"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// vt is a small terminal of modelbaton's own. Every tool draws on one, in view
// or not. So modelbaton can show a tool again at any time, and put a menu over
// it without disturbing it.
type vt struct {
	cols, rows int
	grid       [2][][]cell // the main screen and the alternate one
	on         int         // which of them is in use
	x, y       int
	wrap       bool // the next character starts a new line
	pen        pen
	top, end   int // the lines that scroll: from top up to, not including, end
	saved      [2]spot
	modes      map[int]bool // DEC private modes that the tool has set or reset
	keys       [2][]int     // kitty keyboard flags, a stack for each screen
	otherKeys  int          // xterm's modifyOtherKeys
	shape      string       // of the cursor
	title      string
	progress   string // the last OSC 9;4
	links      []string
	link       int
	last       rune // for repeating it
	join       bool // the next character belongs to the last one
	rest       []byte

	out   bool     // the user does not see this: note what changes
	dirty bool     // something has changed since
	gone  [][]cell // lines that have left the main screen at the top since
	wiped bool     // the tool has cleared all that was above the main screen
}

type spot struct {
	x, y   int
	pen    pen
	origin bool
}

// cell is one character with all that combines with it. A wide one is followed
// by a cell of width 0.
type cell struct {
	text string // empty for a blank
	pen  pen
	link int32
	wide int8
}

func (c cell) blank() bool {
	return c.text == "" && c.wide > 0 && c.pen.bg == 0 && c.pen.bits&(reverse|under) == 0
}

// half is what stays of a wide character that has lost its other half.
func (c cell) half() cell { return cell{pen: pen{bg: c.pen.bg}, wide: 1} }

const mainScreen, altScreen = 0, 1

func newVT(cols, rows int) *vt {
	v := &vt{links: []string{""}}
	v.reset(cols, rows)
	return v
}

func (v *vt) reset(cols, rows int) {
	*v = vt{cols: cols, rows: rows, end: rows, modes: map[int]bool{}, links: v.links, rest: v.rest, out: v.out, gone: v.gone, wiped: v.wiped, dirty: true}
	for i := range v.grid {
		for range rows {
			v.grid[i] = append(v.grid[i], v.empty())
		}
	}
}

func (v *vt) alt() bool { return v.on == altScreen }

// mode is how a private mode stands. Line wrap and the cursor are on by default.
func (v *vt) mode(n int) bool {
	on, set := v.modes[n]
	return on || !set && (n == 7 || n == 25)
}

func (v *vt) flags() int {
	if k := v.keys[v.on]; len(k) > 0 {
		return k[len(k)-1]
	}
	return 0
}

func (v *vt) blankCell() cell { return cell{pen: pen{bg: v.pen.bg}, wide: 1} }

func (v *vt) empty() []cell {
	l := make([]cell, v.cols)
	for i := range l {
		l[i] = v.blankCell()
	}
	return l
}

func (v *vt) resize(cols, rows int) {
	if cols == v.cols && rows == v.rows {
		return
	}
	v.cols, v.rows, v.top, v.end, v.wrap, v.dirty = cols, rows, 0, rows, false, true
	bg := v.pen
	v.pen = pen{}
	for i, g := range v.grid {
		// The end of a long main screen matters more than its start.
		if cut := v.y + 1 - rows; i == mainScreen && v.on == i && cut > 0 {
			v.leave(g[:cut])
			g, v.y = g[cut:], v.y-cut
		}
		for len(g) < rows {
			g = append(g, v.empty())
		}
		g = g[:rows]
		for y, l := range g {
			if len(l) < cols {
				l = append(slices.Clone(l), v.empty()[:cols-len(l)]...)
			}
			g[y] = l[:cols]
			mend(g[y])
		}
		v.grid[i] = g
	}
	v.pen = bg
	v.x, v.y = min(v.x, cols-1), min(v.y, rows-1)
}

const mostGone = 3000

// leave keeps lines that scroll off the main screen while nobody sees them.
func (v *vt) leave(lines [][]cell) {
	if !v.out {
		return
	}
	for _, l := range lines {
		v.gone = append(v.gone, slices.Clone(l[:lineEnd(l)]))
	}
	if n := len(v.gone) - mostGone; n > 0 {
		v.gone = slices.Clone(v.gone[n:])
	}
}

func lineEnd(l []cell) int {
	n := len(l)
	for n > 0 && l[n-1].blank() {
		n--
	}
	return n
}

// filled is how many lines of the main screen are in use.
func (v *vt) filled() int {
	n := v.rows
	for n > 0 && lineEnd(v.grid[mainScreen][n-1]) == 0 {
		n--
	}
	return n
}

// farewell is what stands on the main screen, for a tool that has been there
// only to say goodbye.
func (v *vt) farewell() string {
	lines := append(slices.Clone(v.gone), v.grid[mainScreen][:v.filled()]...)
	for len(lines) > 0 && lineEnd(lines[0]) == 0 {
		lines = lines[1:]
	}
	var b strings.Builder
	for _, l := range lines {
		v.line(&b, l, 0, lineEnd(l), nil)
		b.WriteString("\r\n")
	}
	return b.String()
}

// hide and seen say when the user stops and starts to see this screen.
func (v *vt) hide() {
	if !v.out {
		v.out, v.dirty, v.wiped, v.gone = true, false, false, nil
	}
}
func (v *vt) seen() { v.out, v.dirty, v.wiped, v.gone = false, false, false, nil }

// drawn is whether there is anything to see.
func (v *vt) drawn() bool {
	return slices.ContainsFunc(v.grid[v.on], func(l []cell) bool { return lineEnd(l) > 0 })
}

// text is what stands on one of the screens, without empty lines at the end.
func (v *vt) text(screen int) string {
	var out []string
	for _, l := range v.grid[screen] {
		var b strings.Builder
		for _, c := range l[:lineEnd(l)] {
			if c.text == "" && c.wide > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(c.text)
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// token is one piece of what a program sends to its terminal: some text, or one
// control sequence.
type token struct {
	raw  []byte
	kind byte   // 0 for text, 1 for a control character, or the second byte of a sequence
	id   string // of a CSI sequence: its last byte with what marks it, such as "J" or "?h"
	args string // of a CSI sequence, or the text in an OSC
}

func (t token) nums() (out []int) {
	for _, f := range strings.Split(t.args, ";") {
		f, _, _ = strings.Cut(f, ":")
		n, _ := strconv.Atoi(f)
		out = append(out, n)
	}
	return out
}

// num is the first number, or what stands for it when it is missing or 0.
func (t token) num(missing int) int {
	if n := t.nums()[0]; n > 0 {
		return n
	}
	return missing
}

const maxSequence = 1 << 20

// next takes one token off b. ok is false when its end has not arrived yet.
func next(b []byte) (t token, rest []byte, ok bool) {
	done := func(n int, t token) (token, []byte, bool) { t.raw = b[:n]; return t, b[n:], true }
	if b[0] != 0x1b {
		if b[0] < 0x20 || b[0] == 0x7f {
			return done(1, token{kind: 1})
		}
		n := bytes.IndexFunc(b, func(r rune) bool { return r < 0x20 || r == 0x7f })
		if n < 0 {
			n = len(b)
			// Leave a character that has been cut in two for the next time.
			for i := 1; i <= 3 && i <= n; i++ {
				if c := b[n-i]; utf8.RuneStart(c) {
					if c >= 0xc0 && !utf8.FullRune(b[n-i:]) {
						n -= i
					}
					break
				}
			}
			if n == 0 {
				return t, b, false
			}
		}
		return done(n, token{})
	}
	if len(b) < 2 {
		return t, b, false
	}
	switch k := b[1]; {
	case k == '[':
		i := 2
		for i < len(b) && b[i] >= 0x30 && b[i] <= 0x3f {
			i++
		}
		args, j := string(b[2:i]), i
		for i < len(b) && b[i] >= 0x20 && b[i] <= 0x2f {
			i++
		}
		if i == len(b) {
			return t, b, i > 256
		}
		if b[i] < 0x40 || b[i] > 0x7e {
			return done(i, token{kind: 2}) // broken: a real terminal shows nothing of it
		}
		id := string(b[j : i+1])
		if args != "" && args[0] >= '<' {
			id, args = args[:1]+id, args[1:]
		}
		return done(i+1, token{kind: k, id: id, args: args})
	case k == ']' || k == 'P' || k == '_' || k == '^' || k == 'X':
		for i := 2; i < len(b); i++ {
			switch {
			case b[i] == 7 && k == ']':
				return done(i+1, token{kind: k, args: string(b[2:i])})
			case b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\':
				return done(i+2, token{kind: k, args: string(b[2:i])})
			case b[i] == 0x1b && i+1 < len(b):
				return done(i, token{kind: 2})
			}
		}
		return t, b, len(b) > maxSequence
	case k >= 0x20 && k <= 0x2f: // character sets and the like
		if len(b) < 3 {
			return t, b, false
		}
		return done(3, token{kind: 2})
	case k == 0x1b:
		return done(1, token{kind: 2})
	default:
		return done(2, token{kind: k})
	}
}

// write draws what a tool prints. each gets every token once it is drawn, with
// where the cursor was before it.
func (v *vt) write(b []byte, each func(token)) {
	b = append(v.rest, b...)
	v.rest = nil
	for len(b) > 0 {
		t, rest, ok := next(b)
		if !ok {
			v.rest = slices.Clone(b)
			return
		}
		if t.raw == nil { // far too long: give up on it
			return
		}
		b = rest
		v.do(t)
		if each != nil {
			each(t)
		}
	}
}

func (v *vt) do(t token) {
	switch t.kind {
	case 0:
		v.dirty = true
		for _, r := range string(t.raw) {
			v.put(r)
		}
	case 1:
		v.control(t.raw[0])
	case '[':
		v.csi(t)
	case ']':
		n, rest, _ := strings.Cut(t.args, ";")
		switch n {
		case "0", "2":
			v.title = clean(rest)
		case "8":
			_, uri, _ := strings.Cut(rest, ";")
			if v.link = slices.Index(v.links, uri); v.link < 0 {
				v.link = len(v.links)
				v.links = append(v.links, uri)
			}
		case "9":
			if strings.HasPrefix(rest, "4;") {
				v.progress = rest
			}
		}
	case '7':
		v.saved[v.on] = spot{v.x, v.y, v.pen, v.mode(6)}
	case '8':
		v.back()
	case 'D':
		v.down()
	case 'E':
		v.x = 0
		v.down()
	case 'M':
		if v.wrap = false; v.y == v.top {
			v.scroll(-1, v.top)
		} else {
			v.y = max(v.y-1, 0)
		}
	case 'c':
		v.reset(v.cols, v.rows)
	case '=', '>':
		v.modes[66] = t.kind == '='
	}
}

func (v *vt) back() {
	s := v.saved[v.on]
	v.x, v.y, v.pen, v.wrap, v.modes[6] = min(s.x, v.cols-1), min(s.y, v.rows-1), s.pen, false, s.origin
	if s.origin {
		v.y = min(max(v.y, v.top), v.end-1)
	}
}

func (v *vt) control(c byte) {
	switch c {
	case '\b':
		v.x, v.wrap = max(v.x-1, 0), false
	case '\t':
		v.x, v.wrap = min((v.x/8+1)*8, v.cols-1), false
	case '\n', 0x0b, 0x0c:
		v.down()
	case '\r':
		v.x, v.wrap = 0, false
	}
}

func (v *vt) down() {
	if v.wrap = false; v.y == v.end-1 {
		v.scroll(1, v.top)
	} else {
		v.y = min(v.y+1, v.rows-1)
	}
}

// scroll moves the lines from the given one to the end of the region up by n, or
// down when n is negative.
func (v *vt) scroll(n, from int) {
	v.dirty = true
	g := v.grid[v.on][from:v.end]
	n = max(-len(g), min(n, len(g)))
	if n > 0 {
		if v.on == mainScreen && from == 0 {
			v.leave(g[:n])
		}
		copy(g, g[n:])
		for i := len(g) - n; i < len(g); i++ {
			g[i] = v.empty()
		}
	} else if n < 0 {
		copy(g[-n:], g)
		for i := range -n {
			g[i] = v.empty()
		}
	}
}

// set puts a cell in place. Half of a wide character does not stay.
func (v *vt) set(x int, c cell) {
	l := v.grid[v.on][v.y]
	if l[x].wide == 0 && x > 0 {
		l[x-1] = l[x-1].half()
	}
	if l[x].wide == 2 && x+1 < len(l) {
		l[x+1] = l[x+1].half()
	}
	l[x] = c
}

func (v *vt) put(r rune) {
	w := runeWidth(r)
	if w == 0 || v.join || r >= 0x1f3fb && r <= 0x1f3ff {
		// It joins the character before it.
		at := v.x - 1
		if v.wrap {
			at = v.x
		}
		l := v.grid[v.on][v.y]
		if at > 0 && l[at].wide == 0 {
			at--
		}
		if at >= 0 && l[at].text != "" {
			l[at].text += string(r)
			if v.join = r == 0x200d; r == 0xfe0f && l[at].wide == 1 && at+1 < v.cols && !v.wrap {
				l[at].wide = 2 // shown as a picture
				v.set(at+1, cell{pen: l[at].pen})
				v.x = min(at+2, v.cols-1)
			}
			return
		}
		if v.join = false; w == 0 {
			return
		}
	}
	if v.wrap && v.mode(7) || w == 2 && v.x == v.cols-1 {
		v.x = 0
		v.down()
	}
	v.wrap, v.last = false, r
	v.set(v.x, cell{text: string(r), pen: v.pen, link: int32(v.link), wide: int8(w)})
	if w == 2 && v.x+1 < v.cols {
		v.set(v.x+1, cell{pen: v.pen})
	}
	if v.x += w; v.x >= v.cols {
		v.x, v.wrap = v.cols-1, true
	}
}

// mend blanks what is left of wide characters that have lost their other half.
func mend(l []cell) {
	for x, c := range l {
		if c.wide == 2 && (x+1 == len(l) || l[x+1].wide != 0) || c.wide == 0 && (x == 0 || l[x-1].wide != 2) {
			l[x] = c.half()
		}
	}
}

// erase blanks cells of the line the cursor is in.
func (v *vt) erase(from, to int) {
	for x := max(from, 0); x < min(to, v.cols); x++ {
		v.set(x, v.blankCell())
	}
}

func (v *vt) csi(t token) {
	n := t.num(1)
	line := v.grid[v.on][v.y]
	low, high := 0, v.rows-1 // how far up and down the cursor can go
	if v.y >= v.top {
		low = v.top
	}
	if v.y < v.end {
		high = v.end - 1
	}
	x, y := v.x, v.y
	switch t.id {
	case "A":
		y = max(y-n, low)
	case "B", "e":
		y = min(y+n, high)
	case "C", "a":
		x += n
	case "D":
		x -= n
	case "E":
		x, y = 0, min(y+n, high)
	case "F":
		x, y = 0, max(y-n, low)
	case "G", "`":
		x = n - 1
	case "d", "H", "f":
		if y = n - 1; t.id != "d" {
			x = max(append(t.nums(), 0)[1], 1) - 1
		}
		if v.mode(6) {
			y = min(y+v.top, v.end-1)
		}
	case "I":
		x = (x/8 + n) * 8
	case "Z":
		x = ((x+7)/8 - n) * 8
	default:
		v.change(t, n, line)
		return
	}
	v.x, v.y, v.wrap = max(0, min(x, v.cols-1)), max(0, min(y, v.rows-1)), false
}

func (v *vt) change(t token, n int, line []cell) {
	switch t.id {
	case "J", "?J", "K", "?K", "X", "@", "P", "L", "M", "S", "T", "b":
		v.dirty = true
	}
	switch t.id {
	case "m":
		v.pen.sgr(t.args)
	case "J", "?J":
		y := v.y
		from, to := y+1, v.rows
		switch t.num(0) {
		case 0:
			v.erase(v.x, v.cols)
		case 1:
			v.erase(0, v.x+1)
			from, to = 0, y
		case 2:
			from = 0
		default:
			if v.out && v.on == mainScreen {
				v.wiped, v.gone = true, nil
			}
			return
		}
		for v.y = from; v.y < to; v.y++ {
			v.erase(0, v.cols)
		}
		v.y, v.wrap = y, false
	case "K", "?K":
		switch t.num(0) {
		case 0:
			v.erase(v.x, v.cols)
		case 1:
			v.erase(0, v.x+1)
		case 2:
			v.erase(0, v.cols)
		}
		v.wrap = false
	case "X":
		v.erase(v.x, v.x+n)
	case "@":
		n = min(n, v.cols-v.x)
		copy(line[v.x+n:], line[v.x:])
		v.erase(v.x, v.x+n)
		mend(line)
	case "P":
		n = min(n, v.cols-v.x)
		copy(line[v.x:], line[v.x+n:])
		v.erase(v.cols-n, v.cols)
		mend(line)
	case "L", "M":
		if v.y >= v.top && v.y < v.end {
			if t.id == "L" {
				n = -n
			}
			// Deleted lines are not history, even those at the top.
			out := v.out
			v.out = false
			v.scroll(n, v.y)
			v.x, v.wrap, v.out = 0, false, out
		}
	case "S":
		v.scroll(n, v.top)
	case "T":
		v.scroll(-n, v.top)
	case "b":
		if v.last != 0 {
			for range min(n, v.cols*v.rows) {
				v.put(v.last)
			}
		}
	case "r":
		p := append(t.nums(), 0)
		top, end := max(p[0], 1)-1, p[1]
		if end == 0 || end > v.rows {
			end = v.rows
		}
		if end-top >= 2 {
			v.top, v.end, v.x, v.y, v.wrap = top, end, 0, 0, false
			if v.mode(6) {
				v.y = top
			}
		}
	case "s":
		v.saved[v.on] = spot{v.x, v.y, v.pen, v.mode(6)}
	case "u":
		v.back()
	case ">u":
		v.keys[v.on] = append(v.keys[v.on], t.num(0))
	case "<u":
		k := v.keys[v.on]
		v.keys[v.on] = k[:max(0, len(k)-n)]
	case "=u":
		p, k := append(t.nums(), 0), v.keys[v.on]
		if len(k) == 0 {
			k = []int{0}
		}
		switch f := &k[len(k)-1]; p[1] {
		case 2:
			*f |= p[0]
		case 3:
			*f &^= p[0]
		default:
			*f = p[0]
		}
		v.keys[v.on] = k
	case ">m":
		if p := append(t.nums(), 0); p[0] == 4 {
			v.otherKeys = p[1]
		}
	case ">n":
		if t.num(0) == 4 {
			v.otherKeys = 0
		}
	case " q":
		v.shape = t.args
	case "!p":
		v.top, v.end, v.pen, v.wrap = 0, v.rows, pen{}, false
		v.keys, v.otherKeys = [2][]int{}, 0
		for _, m := range []int{1, 6, 7, 25, 66} {
			delete(v.modes, m)
		}
	case "?h", "?l":
		for _, m := range t.nums() {
			v.modeSet(m, t.id == "?h")
		}
	}
}

func (v *vt) modeSet(m int, on bool) {
	switch m {
	case 47, 1047, 1049:
		to := mainScreen
		if on {
			to = altScreen
		}
		if m == 1049 && on && v.on != to {
			v.saved[v.on] = spot{v.x, v.y, v.pen, v.mode(6)}
		}
		if v.on != to {
			v.dirty, v.wrap = true, false
			v.on, v.top, v.end = to, 0, v.rows
			if on {
				bg := v.pen
				v.pen = pen{}
				for i := range v.grid[to] {
					v.grid[to][i] = v.empty()
				}
				v.pen = bg
			}
		}
		if m == 1049 && !on {
			v.back()
		}
	case 1048:
		if on {
			v.saved[v.on] = spot{v.x, v.y, v.pen, v.mode(6)}
		} else {
			v.back()
		}
	default:
		if v.modes[m] = on; m == 6 {
			v.x, v.y, v.wrap = 0, pick(on, v.top, 0), false
		}
	}
}

// writer is a buffer of either kind.
type writer interface {
	io.StringWriter
	io.ByteWriter
}

// line draws the cells of a line from one column up to another. look changes
// how they look, for a screen that stands behind a menu.
func (v *vt) line(b writer, cells []cell, from, to int, look func(pen) pen) {
	last, link := pen{}, int32(0)
	b.WriteString(pick(v.link > 0, "\x1b]8;;\x1b\\", "") + "\x1b[0m")
	for x := from; x < to; x++ {
		c := cell{wide: 1}
		if x < len(cells) {
			c = cells[x]
		}
		if c.wide == 0 && x > from {
			continue
		}
		p := c.pen
		if look != nil {
			p, c.link = look(p), 0
		}
		if p != last {
			b.WriteString(p.code())
			last = p
		}
		if c.link != link {
			b.WriteString("\x1b]8;;" + v.links[c.link] + "\x1b\\")
			link = c.link
		}
		if c.text == "" || c.wide == 2 && x+1 >= to {
			b.WriteByte(' ')
			continue
		}
		b.WriteString(c.text)
		// Terminals do not agree on how wide all of these are.
		if (c.wide == 2 || len(c.text) > utf8.UTFMax) && x+int(c.wide) < to {
			b.WriteString("\x1b[" + strconv.Itoa(x+int(c.wide)+1) + "G")
		}
	}
	if link != 0 {
		b.WriteString("\x1b]8;;\x1b\\")
	}
	b.WriteString("\x1b[0m")
}

// colour is the terminal's own (0), one of its 256, or red, green and blue.
type colour uint32

const indexed, direct colour = 1 << 24, 2 << 24

type pen struct {
	fg, bg, line colour
	bits         uint16
}

// The bits of a pen, in the order of their SGR codes. The kind of underline is
// kept above them.
const (
	thick uint16 = 1 << iota
	dim
	italic
	blink
	reverse
	hidden
	strike
	over
	under uint16 = 7 << 8
)

var bitCodes = []string{";1", ";2", ";3", ";5", ";7", ";8", ";9", ";53"}

func (p *pen) sgr(args string) {
	f := strings.Split(args, ";")
	for i := 0; i < len(f); i++ {
		sub := strings.Split(f[i], ":")
		n, _ := strconv.Atoi(sub[0])
		set := func(bit uint16) { p.bits |= bit }
		off := func(bits uint16) { p.bits &^= bits }
		switch {
		case n == 0:
			*p = pen{}
		case n == 1:
			set(thick)
		case n == 2:
			set(dim)
		case n == 3:
			set(italic)
		case n == 4 || n == 21:
			kind := 1
			if n == 21 {
				kind = 2
			} else if len(sub) > 1 {
				kind, _ = strconv.Atoi(sub[1])
			}
			off(under)
			set(uint16(kind) << 8 & under)
		case n == 5 || n == 6:
			set(blink)
		case n == 7:
			set(reverse)
		case n == 8:
			set(hidden)
		case n == 9:
			set(strike)
		case n == 22:
			off(thick | dim)
		case n == 23:
			off(italic)
		case n == 24:
			off(under)
		case n == 25:
			off(blink)
		case n == 27:
			off(reverse)
		case n == 28:
			off(hidden)
		case n == 29:
			off(strike)
		case n == 53:
			set(over)
		case n == 55:
			off(over)
		case n >= 30 && n < 38:
			p.fg = indexed | colour(n-30)
		case n >= 40 && n < 48:
			p.bg = indexed | colour(n-40)
		case n >= 90 && n < 98:
			p.fg = indexed | colour(n-82)
		case n >= 100 && n < 108:
			p.bg = indexed | colour(n-92)
		case n == 39:
			p.fg = 0
		case n == 49:
			p.bg = 0
		case n == 59:
			p.line = 0
		case n == 38 || n == 48 || n == 58:
			from := sub[1:]
			if len(sub) == 1 {
				from = f[i+1:]
			}
			c, used := readColour(from, len(sub) > 1)
			if len(sub) == 1 {
				i += used
			}
			switch n {
			case 38:
				p.fg = c
			case 48:
				p.bg = c
			default:
				p.line = c
			}
		}
	}
}

func readColour(f []string, colons bool) (c colour, used int) {
	at := func(i int) colour {
		if i >= len(f) {
			return 0
		}
		n, _ := strconv.Atoi(f[i])
		return colour(n & 0xff)
	}
	if len(f) == 0 {
		return 0, 0
	}
	switch f[0] {
	case "5":
		return indexed | at(1), 2
	case "2":
		i := 1
		if colons && len(f) > 4 { // with a colour space, usually left empty
			i = 2
		}
		return direct | at(i)<<16 | at(i+1)<<8 | at(i+2), 4
	}
	return 0, 1
}

// code is the SGR sequence that sets exactly this pen.
func (p pen) code() string {
	var b strings.Builder
	b.WriteString("\x1b[0")
	for i, s := range bitCodes {
		if p.bits&(1<<i) != 0 {
			b.WriteString(s)
		}
	}
	if k := p.bits & under >> 8; k == 1 {
		b.WriteString(";4")
	} else if k > 1 {
		b.WriteString(";4:" + strconv.Itoa(int(k)))
	}
	for _, c := range []struct {
		colour
		base int
	}{{p.fg, 30}, {p.bg, 40}, {p.line, 50}} {
		n := int(c.colour & 0xff)
		switch {
		case c.colour == 0:
		case c.colour >= direct:
			b.WriteString(";" + strconv.Itoa(c.base+8) + ";2;" + strconv.Itoa(int(c.colour>>16&0xff)) + ";" + strconv.Itoa(int(c.colour>>8&0xff)) + ";" + strconv.Itoa(n))
		case n < 8 && c.base < 50:
			b.WriteString(";" + strconv.Itoa(c.base+n))
		case n < 16 && c.base < 50:
			b.WriteString(";" + strconv.Itoa(c.base+52+n))
		default:
			b.WriteString(";" + strconv.Itoa(c.base+8) + ";5;" + strconv.Itoa(n))
		}
	}
	b.WriteByte('m')
	return b.String()
}
