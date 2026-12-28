package main

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
)

// display is the real terminal. All that the user sees goes through it, so it
// knows how the terminal stands: the tool in view prints on it directly, and
// agentglide puts its line under the tool and its cards over it.
type display struct {
	b          bytes.Buffer // still to be written
	cols, rows int
	on         int          // the main screen or the alternate one
	begun      [2]bool      // screens that have been used
	modes      map[int]bool // private modes that have been changed
	keys       [2]int       // kitty keyboard flags of each screen
	otherKeys  int
	shape      string
	title      string
	progress   string
	owner      *child // whose lines are on the main screen; nil for the shell's
	filled     int    // how many lines of the main screen the shell has filled
	foot       string // the line at the bottom, as it was drawn
	over       []string
	cardTop    int // where the card begins
	cardLeft   int
	theme
}

func (d *display) add(s string)        { d.b.WriteString(s) }
func (d *display) at(y, x int)         { fmt.Fprintf(&d.b, "\x1b[%d;%dH", y+1, x+1) }
func (d *display) region(top, end int) { fmt.Fprintf(&d.b, "\x1b[%d;%dr", top+1, end) }

func (d *display) flush() {
	if d.b.Len() > 0 {
		os.Stdout.Write(d.b.Bytes())
		d.b.Reset()
	}
}

// room is how many lines the tools get. The last one is agentglide's, except in
// a very small terminal.
func (d *display) room() int {
	if d.rows < 10 {
		return d.rows
	}
	return d.rows - 1
}

// turn changes to one of the terminal's two screens.
func (d *display) turn(to int) {
	if d.on != to {
		d.add("\x1b[?1049" + pick(to == altScreen, "h", "l") + "\x1b[?6l")
		d.on = to
	}
	if !d.begun[to] {
		d.begun[to] = true
		d.add("\x1b[>0u") // its own keyboard state; the shell's stays as it is
	}
}

func pick[T any](yes bool, a, b T) T {
	if yes {
		return a
	}
	return b
}

// usual is how a terminal stands before a program changes it.
func usual(mode int) bool { return mode == 7 || mode == 25 || mode == 1007 }

func (d *display) mode(m int, on bool) {
	if now, known := d.modes[m]; now == on && known || !known && on == usual(m) {
		return
	}
	d.modes[m] = on
	if m == 66 {
		d.add("\x1b" + pick(on, "=", ">"))
		return
	}
	d.add("\x1b[?" + strconv.Itoa(m) + pick(on, "h", "l"))
}

func (d *display) keyboard(flags, other int) {
	if d.keys[d.on] != flags {
		d.keys[d.on] = flags
		d.add("\x1b[=" + strconv.Itoa(flags) + ";1u")
	}
	if d.otherKeys != other {
		d.otherKeys = other
		d.add("\x1b[>4;" + strconv.Itoa(other) + "m")
	}
}

func (d *display) titled(title string) {
	if title != "" && d.title != title {
		d.title = title
		d.add("\x1b]0;" + title + "\x07")
	}
}

func (d *display) progressed(p string) {
	if p == "" {
		p = "4;0"
	}
	if d.progress != p && (d.progress != "" || p != "4;0") {
		d.progress = p
		d.add("\x1b]9;" + p + "\x07")
	}
}

// Modes that agentglide looks after itself: focus is always reported, and the
// others are set again with every picture.
func ownMode(m int) bool { return m == 6 || m == 25 || m == 1004 || m == 2026 }

// take puts the terminal into the state that the tool on this screen has asked
// for.
func (d *display) take(v *vt) {
	for m := range d.modes {
		if _, set := v.modes[m]; !set && !ownMode(m) {
			d.mode(m, usual(m))
		}
	}
	for m, on := range v.modes {
		if !ownMode(m) {
			d.mode(m, on)
		}
	}
	d.keyboard(v.flags(), v.otherKeys)
	if d.shape != v.shape {
		d.shape = v.shape
		d.add("\x1b[" + pick(v.shape == "", "0", v.shape) + " q")
	}
	d.titled(v.title)
	d.progressed(v.progress)
}

func (d *display) row(v *vt, y int, l []cell) {
	d.at(y, 0)
	n := lineEnd(l)
	v.line(&d.b, l, 0, n, nil)
	if n < d.cols {
		d.add("\x1b[K")
	}
}

const beginUpdate, endUpdate = "\x1b[?2026h", "\x1b[?2026l"

// show brings a tool into view as it stands now.
func (d *display) show(c *child, foot string) {
	v := c.vt
	d.add(endUpdate + beginUpdate + "\x1b[?25l\x1b]8;;\x1b\\\x1b[0m")
	lines := v.grid[v.on]
	if v.alt() {
		d.turn(altScreen) // before anything that moves the cursor: the shell's place is saved here
		d.add("\x1b[?6l")
		d.region(0, d.room())
	} else {
		d.turn(mainScreen)
		d.add("\x1b[?6l")
		if d.owner != c {
			d.settle()
			d.clearAway()
			d.owner = c
		}
		if v.wiped {
			d.add("\x1b[3J")
		}
		d.region(0, d.room())
		lines = append(slices.Clone(v.gone), lines...)
	}
	for i, l := range lines {
		if i >= d.room() { // one more line goes up, to where the user can scroll to
			d.at(d.room()-1, 0)
			d.add("\x1b[0m\n")
		}
		d.row(v, min(i, d.room()-1), l)
	}
	v.seen()
	d.over = nil
	d.take(v)
	d.region(v.top, v.end)
	d.add(pick(v.mode(6), "\x1b[?6h", ""))
	d.foot = ""
	d.under(v, foot)
	d.add(endUpdate)
}

// settle draws what the tool on the main screen has printed there out of view, so
// that nothing is missing when the user scrolls up.
func (d *display) settle() {
	if c := d.owner; c != nil && c.vt.out && c.vt.dirty && !c.vt.alt() {
		d.show(c, "")
	}
}

// clearAway moves what is on the main screen up, out of view but not lost.
func (d *display) clearAway() {
	n := d.filled
	if d.owner != nil {
		if d.room() < d.rows {
			d.at(d.rows-1, 0)
			d.add("\x1b[2K")
		}
		n = d.owner.vt.filled()
	}
	d.add("\x1b[r")
	d.at(d.rows-1, 0)
	d.add(strings.Repeat("\n", min(n, d.rows)))
}

// under draws agentglide's line if it has changed, and puts the cursor back to
// where the tool has it.
func (d *display) under(v *vt, foot string) {
	if d.room() < d.rows && foot != d.foot {
		d.foot = foot
		d.add("\x1b[?25l" + pick(v.mode(6), "\x1b[?6l", ""))
		d.at(d.rows-1, 0)
		d.add("\x1b]8;;\x1b\\\x1b[0m" + foot + "\x1b[0m\x1b[K" + pick(v.mode(6), "\x1b[?6h", ""))
	}
	d.cursor(v)
}

func (d *display) cursor(v *vt) {
	x := v.x
	if v.wrap {
		// Print the last character again, so that the next one starts a new line.
		l := v.grid[v.on][v.y]
		if x > 0 && l[x].wide == 0 {
			x--
		}
		d.place(v, v.y, x)
		v.line(&d.b, l, x, v.cols, nil)
	} else {
		d.place(v, v.y, x)
	}
	d.add(v.pen.code())
	if v.link > 0 {
		d.add("\x1b]8;;" + v.links[v.link] + "\x1b\\")
	}
	d.add(pick(v.mode(25), "\x1b[?25h", "\x1b[?25l"))
}

// back is for a tool that goes back to where it was before.
func (d *display) back(v *vt) {
	d.add("\x1b[?6" + pick(v.mode(6), "h", "l"))
	d.cursor(v)
}

func (d *display) place(v *vt, y, x int) { d.at(y-pick(v.mode(6), v.top, 0), x) }

// pass hands on one piece of what the tool in view prints. v has drawn it
// already. Whatever would touch agentglide's line is put in another way.
func (d *display) pass(v *vt, t token) {
	raw := string(t.raw)
	// In its last line, under a scroll region, a tool cannot go further down. Here
	// there is one more line.
	low := v.end < v.rows && v.y == v.rows-1
	if t.id == "b" && v.last != 0 { // again what was printed last, which here may be another character
		t.kind, raw = 0, strings.Repeat(string(v.last), min(t.num(1), v.cols*v.rows))
	}
	switch t.kind {
	case 0:
		if low {
			for y := v.end; y < v.rows; y++ {
				d.row(v, y, v.grid[v.on][y])
			}
			d.cursor(v)
			return
		}
	case 1, 'D', 'E':
		if low && raw != "\r" && raw != "\b" && raw != "\t" {
			d.place(v, v.y, v.x)
			return
		}
	case '7':
		return // the terminal's own memory does not survive a card or a jump
	case '8':
		d.back(v)
		return
	case ']':
		switch n, _, _ := strings.Cut(t.args, ";"); n {
		case "0", "2":
			d.title = v.title
		case "9":
			d.progress = v.progress
		}
	case '=', '>':
		d.mode(66, t.kind == '=')
		return
	case '[':
		switch t.id {
		case "?h", "?l":
			raw = ""
			for _, m := range t.nums() {
				switch m {
				case 3, 1004:
				case 47, 1047, 1048, 1049:
					d.back(v)
				case 6, 25, 2026:
					raw += "\x1b[?" + strconv.Itoa(m) + t.id[1:]
				default:
					d.mode(m, t.id == "?h")
				}
			}
		case "r":
			d.region(v.top, v.end)
			d.place(v, v.y, v.x)
			return
		case "J", "?J":
			if n := t.num(0); n == 0 || n == 2 {
				d.clear(v, n == 2)
				return
			}
		case "H", "f", "d":
			if t.num(1) >= v.rows {
				d.place(v, v.y, v.x)
				return
			}
		case "B", "E", "e":
			if v.end < v.rows {
				d.place(v, v.y, v.x)
				return
			}
		case ">u", "<u", "=u", ">m", ">n":
			d.keyboard(v.flags(), v.otherKeys)
			return
		case "s":
			return
		case "u":
			d.back(v)
			return
		case " q":
			d.shape = v.shape
		case "!p":
			d.add(raw)
			d.keys[d.on], d.otherKeys = -1, -1
			d.region(0, v.rows)
			d.take(v)
			d.cursor(v)
			return
		}
	}
	d.add(raw)
}

// clear erases a tool's screen from the cursor on, or all of it, but not the
// line under it.
func (d *display) clear(v *vt, all bool) {
	from := 0
	if !all {
		d.add("\x1b[K")
		from = v.y + 1
	}
	d.add("\x1b[?6l")
	for y := from; y < v.rows; y++ {
		d.at(y, 0)
		d.add("\x1b[2K")
	}
	d.add(pick(v.mode(6), "\x1b[?6h", ""))
	d.place(v, v.y, v.x)
}

// lay draws lines of a card over a tool, which stays visible behind it. v is nil
// when there is no tool.
func (d *display) lay(v *vt, card []string, w int, foot []span) {
	d.add(endUpdate + beginUpdate)
	if d.over == nil {
		d.turn(altScreen)
		d.add("\x1b[?25l\x1b]8;;\x1b\\\x1b[0m\x1b[?6l\x1b[r")
		d.over = make([]string, d.rows)
		for i := range d.over {
			d.over[i] = "?"
		}
	}
	if v == nil {
		v = newVT(d.cols, d.rows)
	}
	top, left := max(0, (d.rows-len(card))/2), max(0, (d.cols-w)/2)
	d.cardTop, d.cardLeft = top, left
	for y := range d.over {
		var l []cell
		if y < v.rows {
			l = v.grid[v.on][y]
		}
		var b strings.Builder
		in := y >= top && y < top+len(card)
		switch {
		case in:
			v.line(&b, l, 0, left, d.fade)
			b.WriteString(card[y-top])
			fmt.Fprintf(&b, "\x1b[0m\x1b[%dG", left+w+1)
			if left+w < d.cols {
				v.line(&b, l, left+w, d.cols, d.fade)
			}
		case y == d.rows-1 && d.room() < d.rows:
			for _, s := range foot {
				b.WriteString("\x1b[0" + pick(strings.HasPrefix(s.style, bold), ";1", "") + d.shade(.3) + "m" + s.text)
			}
			b.WriteString("\x1b[0m\x1b[K")
		default:
			v.line(&b, l, 0, d.cols, d.fade)
		}
		if s := b.String(); s != d.over[y] {
			d.over[y] = s
			d.at(y, 0)
			d.add(s)
		}
	}
	d.add(endUpdate)
}

// leave gives the terminal back to the shell. last is the tool that was open to
// the end.
func (d *display) leave(last *child) {
	d.settle()
	d.add(endUpdate + "\x1b]8;;\x1b\\\x1b[0m" + pick(d.on == altScreen || d.owner != nil, "\x1b[?6l", ""))
	for m := range d.modes {
		d.mode(m, usual(m))
	}
	d.keyboard(d.keys[d.on], 0)
	d.progressed("")
	if d.shape != "" {
		d.add("\x1b[0 q")
	}
	if d.on == altScreen {
		d.add("\x1b[r\x1b[<u\x1b[?1049l")
		d.on = mainScreen
	}
	if d.begun[mainScreen] {
		d.add("\x1b[<u")
	}
	d.add("\x1b7\x1b[r\x1b8")
	if d.owner != nil {
		v := d.owner.vt
		if d.room() < d.rows {
			d.at(d.rows-1, 0)
			d.add("\x1b[2K")
		}
		if d.owner == last && !v.alt() {
			d.at(v.y, v.x)
		} else if n := v.filled(); n < d.rows {
			d.at(n, 0)
		} else {
			d.at(d.rows-1, 0)
			d.add("\r\n")
		}
	}
	d.add("\x1b[?25h")
	d.flush()
}

// theme mixes the colours of agentglide's cards from the terminal's own text and
// background, so they fit dark and light ones.
type theme struct {
	fg, bg colour // 0 while they are not known
	deep   bool   // the terminal can show any colour, not only 256
}

func deepColour() bool {
	switch os.Getenv("COLORTERM") {
	case "truecolor", "24bit":
		return true
	}
	return false
}

func (t theme) known() bool { return t.fg != 0 && t.bg != 0 && !noColor }

func rgb(c colour) [3]float64 {
	return [3]float64{float64(c >> 16 & 0xff), float64(c >> 8 & 0xff), float64(c & 0xff)}
}

// dark is whether the background is known to be dark.
func (t theme) dark() bool {
	bg := rgb(t.bg)
	return t.bg != 0 && .3*bg[0]+.59*bg[1]+.11*bg[2] < 110
}

// blend is a colour that is this part of a, the rest of it b.
func (t theme) blend(a, b colour, part float64) colour {
	x, y, c := rgb(a), rgb(b), direct
	for i := range x {
		c |= colour(math.Round(x[i]*part+y[i]*(1-part))) << (16 - 8*i)
	}
	return t.shown(c)
}

// shown is a colour as the terminal can show it.
func (t theme) shown(c colour) colour {
	if !t.deep {
		return nearest(c)
	}
	return c
}

// after is the SGR code of a pen without its start, to follow other codes.
func after(p pen) string {
	return strings.TrimSuffix(strings.TrimPrefix(p.code(), "\x1b[0"), "m")
}

// style is the same for a span.
func (p pen) style() string { return strings.TrimPrefix(after(p), ";") }

// shade is the SGR code for text between the background and full strength, after
// other codes.
func (t theme) shade(part float64) string {
	if !t.known() {
		return pick(part < 1, ";2", "")
	}
	return after(pen{fg: t.blend(t.fg, t.bg, part)})
}

// ground is the same for a background. It is empty when the colours are not known.
func (t theme) ground(part float64) string {
	if !t.known() {
		return ""
	}
	return after(pen{bg: t.blend(t.fg, t.bg, part)})
}

// The colours of agentglide's name run from Antigravity's blue to Claude Code's
// orange. The deeper ones can be read on any ground, the brighter ones on a dark one.
var (
	bright = [...]colour{0x6aaeff, 0x86a6ff, 0x9d9dff, 0xb394fa, 0xce8de9, 0xe387d1, 0xf285b5, 0xf98699, 0xfb8a7c, 0xf69262}
	deeper = [...]colour{0x2b76df, 0x495ddb, 0x6554db, 0x7c4ad6, 0x9a41c0, 0xb13ca4, 0xc23a82, 0xc73a62, 0xc73e40, 0xc2410c}
)

// glide writes a word in colours that run into each other.
func (t theme) glide(word string) (out []span) {
	if noColor {
		return []span{{bold, word}}
	}
	run := pick(t.dark(), bright, deeper)
	for i, r := range word {
		c := t.shown(direct | run[i*len(run)/len(word)])
		out = append(out, span{bold + after(pen{fg: c}), string(r)})
	}
	return out
}

// fade is how the screen behind a card looks.
func (t theme) fade(p pen) pen {
	if !t.known() {
		return pen{bits: p.bits&(thick|italic|under) | dim}
	}
	fg, bg := pick(p.fg == 0, t.fg, full(p.fg)), pick(p.bg == 0, t.bg, full(p.bg))
	if p.bits&reverse != 0 {
		fg, bg = bg, fg
	}
	out := pen{fg: t.blend(fg, t.bg, pick(p.bits&dim != 0, .22, .32)), bits: p.bits & (thick | italic | under | strike)}
	if p.bits&hidden != 0 {
		out.fg = t.bg
	}
	if bg != t.bg {
		out.bg = t.blend(bg, t.bg, .28)
	}
	return out
}

// base are the first 16 colours as most terminals have them. Themes change them,
// which does not matter for something faded.
var base = [16]colour{0x000000, 0xcd3131, 0x0dbc79, 0xe5e510, 0x2472c8, 0xbc3fbc, 0x11a8cd, 0xe5e5e5,
	0x666666, 0xf14c4c, 0x23d18b, 0xf5f543, 0x3b8eea, 0xd670d6, 0x29b8db, 0xffffff}

// full is red, green and blue of any colour.
func full(c colour) colour {
	n := c & 0xffffff
	switch {
	case c >= direct:
		return c
	case n < 16:
		return direct | base[n]
	case n < 232:
		n -= 16
		step := func(i colour) colour { return pick(i == 0, 0, 55+40*i) }
		return direct | step(n/36)<<16 | step(n/6%6)<<8 | step(n%6)
	}
	g := 8 + 10*(n-232)
	return direct | g<<16 | g<<8 | g
}

func nearest(c colour) colour {
	best, least := colour(0), math.Inf(1)
	want := rgb(c)
	for n := colour(16); n < 256; n++ {
		d := 0.0
		for i, x := range rgb(full(indexed | n)) {
			d += (x - want[i]) * (x - want[i])
		}
		if d < least {
			best, least = indexed|n, d
		}
	}
	return best
}

// readColourReply reads "rgb:1616/1818/1d1d" as terminals send it.
func readColourReply(s string) colour {
	f := strings.Split(strings.TrimPrefix(strings.TrimPrefix(s, "rgba:"), "rgb:"), "/")
	if len(f) < 3 {
		return 0
	}
	c := direct
	for i := range 3 {
		n, err := strconv.ParseUint(f[i], 16, 32)
		if err != nil || len(f[i]) == 0 || len(f[i]) > 4 {
			return 0
		}
		c |= colour(n*255/(1<<(4*len(f[i]))-1)) << (16 - 8*i)
	}
	return c
}
