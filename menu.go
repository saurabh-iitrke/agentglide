package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"time"
)

// row is something on a card that can be chosen: a line, or a box next to others.
type row struct {
	head, corner string // a line over it, such as "Start something new"
	gap          bool   // some space over it
	branch       string // it belongs to the row above
	mark, tone   string // a sign in front of it, in this colour
	label        string
	note         string // what it means, or how the tool is doing
	needs        int    // the columns that the note takes: a long label gives way to it, down to half of the line
	under        string // more of that, which gives way first: the model of a tool
	clock        string // and since when, as a time that is running
	hot          bool   // the note matters now
	bar          bool   // there is a limit, and this much of it is left, in percent
	left         float64
	right        string
	line         func(t theme, w int) []span // a picture instead of the note, where there is room
	end          []span                      // instead of the text at the right
	soft         bool                        // the text at the right only explains
	off          bool                        // cannot be chosen
	plain        bool                        // and still not faint: it only says something
	ready        bool                        // a tool that can be used now
	boxed, brief bool                        // where there is room, next to the others like it: in a box, or only as words
	goesOn       bool                        // and from this box to the next one
	wraps        bool                        // there is no more room there: it begins another line
	advice       bool                        // agentglide suggests it
	stops        []stop                      // the picture while the cursor is on it
	tool         *Tool                       // its model can be changed from here
	pick         func()
	text         func() func() string // what the tool would get, to read before it is sent; the second part is slow
}

// card is a small window over the tool: one question, a few answers.
type card struct {
	title, corner string
	sub           []string
	art           func(t theme, w int) [][]span // a picture
	live          bool                          // which moves
	field         *field                        // a text to write
	under         bool                          // the cursor is not in it but on the answers under it
	below         string                        // what those are for
	body          []string                      // a text to read, over the answers or without any; plain lines are wrapped
	page          func(w int) []string          // the same, laid out for this width
	long          int                           // how many lines that has
	rows          func() []row
	list          []row
	sel           int
	first         func([]row) int // where the cursor starts
	top, fits     int             // what is shown when there is no room for all of it
	wide          bool            // there is room for boxes
	col           float64         // where the cursor was last between things next to each other
	enter, esc    string          // what these keys do
	done          func()          // the text is written
	close         func()
	stop          func()                                        // ends what is being done
	jump          bool                                          // the menu key goes to the other tool
	raw           func(b []byte) (used bool)                    // sees what is typed before anything else
	scale         func() (name string, levels []string, at int) // something to set with ← and →
	arrows, goes  string                                        // or which of them go where
	side          func(by int)

	peek   *child      // it shows what this tool asks, and the keys go there
	due    time.Time   // when agentglide goes on by itself, unless the user does something
	then   func()      // with this
	spots  []area      // where its answers are, for the mouse
	over   func() bool // what it is about has ended, and it closes by itself
	wait   bool        // it only says what agentglide is doing
	own    bool        // agentglide has opened it, not a key
	opened time.Time
	chose  bool      // the user has moved the cursor
	moved  time.Time // when agentglide last moved it
}

// area is where on a card a row is drawn.
type area struct{ x, y, w, h, row int }

// remake makes the answers again from what is known now. They keep their places.
// The cursor goes to the best one until the user moves it.
func (c *card) remake() {
	if c.rows == nil {
		return
	}
	old, had := c.list, len(c.list) > 0
	c.list = c.rows()
	at := c.sel
	if had && c.chose {
		was := old[min(c.sel, len(old)-1)]
		if i := slices.IndexFunc(c.list, func(r row) bool { return r.label == was.label && r.boxed == was.boxed }); i >= 0 {
			at = i
		}
	} else if c.first != nil {
		at = c.first(c.list)
	}
	for range c.list {
		if at = min(at, len(c.list)-1); !c.list[at].off {
			break
		}
		at = (at + 1) % len(c.list)
	}
	if had && at != c.sel && !c.chose {
		c.moved = time.Now()
	}
	c.sel = at
}

// group is where the things that share a line with this one begin and end.
func (c *card) group(i int) (from, to int) {
	from, to = i, i+1
	next := func(i int) bool { // to the one before it
		a, b := c.list[i], c.list[i-1]
		return c.wide && a.head == "" && !a.wraps && (a.boxed || a.brief) && a.boxed == b.boxed && a.brief == b.brief
	}
	for from > 0 && next(from) {
		from--
	}
	for to < len(c.list) && next(to) {
		to++
	}
	return from, to
}

// words are what a brief row shows.
func (r row) words(here bool) []span {
	return []span{{pick(here, bold, ""), pick(here, "▌", " ") + r.label}, {pick(r.hot, green, faint), pick(r.note == "", "", " "+r.note)}, {"", " "}}
}

// beside finds out which brief rows have room next to each other on w columns, and how
// far apart: closer if that saves a line.
func (c *card) beside(w int) (between int) {
	for _, between = range []int{2, 1, 2} {
		x, fits := 0, true
		for i := range c.list {
			r := &c.list[i]
			if r.wraps = false; !r.brief {
				x = 0
				continue
			}
			n := wide(r.words(false))
			if r.wraps = x > 0 && x+n > w; r.wraps {
				x, fits = 0, false
			}
			x += n + between
		}
		if fits {
			break
		}
	}
	return between
}

// move takes the cursor to the line over or under it. Where things are next to each
// other it takes the closest.
func (c *card) move(by int) {
	n := len(c.list)
	if n == 0 {
		c.scroll(by)
		return
	}
	c.chose = true
	from, to := c.group(c.sel)
	if to-from > 1 {
		c.col = (float64(c.sel-from) + .5) / float64(to-from)
	}
	for i, tries := pick(by < 0, from-1, to), 0; tries < n; tries++ {
		a, b := c.group((i + n) % n)
		best, least := -1, 2.0
		for j := a; j < b; j++ {
			if d := (float64(j-a)+.5)/float64(b-a) - c.col; !c.list[j].off && max(d, -d) < least {
				best, least = j, max(d, -d)
			}
		}
		if best >= 0 {
			c.sel = best
			return
		}
		i = pick(by < 0, a-1, b)
	}
}

// here is whether the cursor is on this answer.
func (c *card) here(i int) bool { return i == c.sel && (c.field == nil || c.under) }

// along takes it to what is next to it on the same line, and says whether there is
// such a line.
func (c *card) along(by int) bool {
	if len(c.list) == 0 {
		return false
	}
	from, to := c.group(c.sel)
	for i := c.sel + by; i >= from && i < to; i += by {
		if !c.list[i].off {
			c.sel, c.chose = i, true
			break
		}
	}
	return to-from > 1
}

// next goes through all of them.
func (c *card) next() {
	for range c.list {
		if c.sel, c.chose = (c.sel+1)%len(c.list), true; !c.list[c.sel].off {
			return
		}
	}
}

func (c *card) scroll(by int) { c.top = max(0, min(c.top+by, c.long-c.fits)) }

const cardWidth = 82

// draw lays the card out for a terminal of this size. What matters least gives
// way first when there is little room.
func (c *card) draw(t theme, cols, rows int) (out []string, w int) {
	if c.peek != nil {
		out = c.window(t, cols, rows)
		return out[:min(len(out), rows)], cols
	}
	w = min(cardWidth, cols-2)
	if cols < 44 {
		w = max(2, cols)
	}
	for tight := 0; tight < 3; tight++ {
		if out = c.lines(t, w, rows, tight); len(out) <= rows {
			break
		}
	}
	return out[:min(len(out), rows)], w
}

// words is what there is to read, at this width.
func (c *card) words(w int) (out []string) {
	if c.page != nil {
		return c.page(w)
	}
	for _, l := range c.body {
		in, quiet := strings.CutPrefix(l, "\x03")
		switch {
		case strings.ContainsAny(l, "\x1b\x02"):
			out = append(out, l)
		case quiet && strings.Count(l, "\x03") == 2 && strings.HasSuffix(l, "\x03"):
			for _, l := range wrap(strings.TrimSuffix(in, "\x03"), w) {
				out = append(out, soft(l))
			}
		default:
			out = append(out, wrap(l, w)...)
		}
	}
	return out
}

func (c *card) lines(t theme, w, rows, tight int) (out []string) {
	paper, chosen, edge := t.ground(.035), t.ground(.13), t.shade(.36)
	side := "\x1b[0" + edge + paper + "m│"
	raw := func(s string) { out = append(out, side+s+side) }
	add := func(ground string, spans ...span) { raw(t.write(ground, spans, w-2)) }
	gap := func() {
		if tight == 0 {
			add(paper)
		}
	}
	in := w - 6 // between the margins
	c.spots, c.wide = nil, tight == 0 && w >= 74
	between := c.beside(w - 4)

	out = append(out, "\x1b[0"+edge+paper+"m╭"+strings.Repeat("─", w-2)+"╮")
	title := []span{{"", "  "}, {bold, c.title}}
	if c.title == app {
		title = append(title[:1], t.glide(app)...)
	} else if strings.HasPrefix(c.title, "/") || strings.HasPrefix(c.title, "~") {
		title[1].text = tail(c.title, in)
	}
	add(paper, apart(in, title, []span{{faint, tail(c.corner, max(0, in-2-wide(title)))}})...)
	for _, l := range c.sub {
		for _, l := range wrap(l, in) {
			add(paper, span{faint, "  " + l})
		}
	}
	gap()
	if c.art != nil && tight < 2 && w >= 50 {
		for _, l := range c.art(t, in) {
			add(paper, append([]span{{"", "  "}}, l...)...)
		}
		gap()
	} else if c.live {
		add(paper, append([]span{{"", "  "}}, t.flow(stop{}.tint(t), stop{}.tint(t), in)...)...)
		gap()
	}
	if f := c.field; f != nil && in >= 8 {
		ground, line, below := t.ground(.08), t.tones(.3), 0
		if len(c.list) > 0 {
			below = c.high(tight) + 1
		}
		put := func(spans ...span) { // a line of the box
			raw(t.write(paper, []span{{"", "  "}}, 2) + t.write(ground, spans, in) + t.write(paper, nil, w-4-in))
		}
		high := min(max(3, len(f.rows(in-5))), max(1, min(8, rows-len(out)-7-below)))
		put(span{line, "╭" + strings.Repeat("─", in-2) + "╮"})
		text := f.draw(in-4, high)
		for i := range high {
			var l []span
			if i < len(text) {
				l = trim(text[i], in-4)
			}
			for j := range l {
				if c.under && l[j].style == "7" { // the cursor is somewhere else
					l[j].style = pick(len(f.text) == 0, faint, "")
				}
			}
			put(append(append([]span{{line, "│ "}}, l...), span{"", strings.Repeat(" ", max(0, in-4-wide(l)))}, span{line, " │"})...)
		}
		put(span{line, "╰" + strings.Repeat("─", in-2) + "╯"})
		if len(c.list) > 0 {
			gap()
		}
	}

	end := pick(c.keys() == nil, 1, pick(tight < 2, 3, 2)) + pick(tight == 0 && c.keys() != nil, 1, 0) + pick(c.scale == nil, 0, pick(tight == 0, 2, 1))
	if body := c.words(in); len(body) > 0 {
		c.fits, c.long = max(1, rows-len(out)-end), len(body)
		if len(c.list) > 0 {
			c.fits = max(2, c.fits-c.high(tight)-pick(tight == 0, 1, 0))
		}
		c.top = max(0, min(c.top, c.long-c.fits))
		for _, l := range body[c.top:min(c.long, c.top+c.fits)] {
			if strings.HasPrefix(l, "\x02") { // a line that stands out
				add(chosen, append([]span{{bold, "▌ "}}, spansOf(l[1:])...)...)
			} else {
				add(paper, append([]span{{"", "  "}}, spansOf(l)...)...)
			}
		}
		if len(c.list) > 0 {
			gap()
		}
	}
	from, to := 0, len(c.list)
	if c.long == 0 && to > 0 { // a long list
		c.fits = max(3, rows-len(out)-end)
		if c.top = max(min(c.top, c.sel), c.sel-c.fits+1); to <= c.fits || c.wide && c.list[0].boxed {
			c.top = 0
		}
		from, to = c.top, min(to, c.top+pick(c.wide && c.list[0].boxed, to, c.fits))
	}
	marks, labels := c.columns(in)
	for i := from; i < to; {
		r := c.list[i]
		if (r.gap || r.head != "") && tight < 2 && i > 0 {
			gap()
		}
		if r.head != "" && tight < 2 {
			add(paper, apart(in, []span{{"", "  "}, {faint, r.head}}, []span{{faint, r.corner}})...)
		}
		a, b := c.group(i)
		switch group := c.list[a:b]; {
		case c.wide && r.boxed:
			c.boxes(t, group, a, in, len(out), func(s string) {
				raw(t.write(paper, []span{{"", "  "}}, 2) + s + t.write(paper, nil, w-4-in))
			})
		case c.wide && r.brief:
			line, x := t.write(paper, nil, 1), 1
			for j, r := range group {
				if j > 0 {
					line += t.write(paper, nil, between)
					x += between
				}
				here := c.here(a + j)
				words := r.words(here)
				n := wide(words)
				line += t.write(pick(here, chosen, paper), words, n)
				c.spots = append(c.spots, area{x + 1, len(out), n, 1, a + j})
				x += n
			}
			raw(line + t.write(paper, nil, w-2-x))
		default:
			if !r.off {
				c.spots = append(c.spots, area{0, len(out), w, 1, i})
			}
			here := c.here(i) && !r.off
			add(pick(here, chosen, paper), r.spans(t, in, marks[i], labels[i], here)...)
		}
		i = b
	}
	if c.scale != nil {
		name, levels, at := c.scale()
		mark, label := 0, 0
		if n := len(labels); n > 0 {
			mark, label = marks[n-1], labels[n-1]
		}
		if in-mark-label < 31 { // the usual five levels take that much
			label = width(name) + 3
		}
		gap()
		add(paper, append([]span{{"", "  " + strings.Repeat(" ", mark) + fit(name, label)}}, scaled(levels, at, in-mark-label)...)...)
	}
	gap()
	if keys := c.keys(); keys != nil {
		if tight < 2 {
			out = append(out, "\x1b[0"+edge+paper+"m│\x1b[0"+t.shade(.17)+paper+"m"+strings.Repeat("─", w-2)+"\x1b[0"+edge+paper+"m│")
		}
		for len(keys) > 2 && wide(keys) > in { // the way out is the last one, and has to be readable
			keys = keys[3:]
		}
		add(paper, append([]span{{"", "  "}}, trim(keys, in)...)...)
	}
	return append(out, "\x1b[0"+edge+paper+"m╰"+strings.Repeat("─", w-2)+"╯")
}

// high is how many lines the answers take.
func (c *card) high(tight int) (n int) {
	for i := 0; i < len(c.list); {
		r := c.list[i]
		if (r.gap || r.head != "") && tight == 0 && i > 0 {
			n++
		}
		if r.head != "" && tight < 2 {
			n++
		}
		_, to := c.group(i)
		n += pick(c.wide && r.boxed, 6, 1)
		i = to
	}
	return n
}

// columns are the widths of the signs and the labels for each row. The rows under one
// line have the same.
func (c *card) columns(in int) (marks, labels []int) {
	marks, labels = make([]int, len(c.list)), make([]int, len(c.list))
	from := 0
	for i, r := range c.list {
		if r.head != "" || c.wide && (r.boxed || r.brief) || i > 0 && r.brief != c.list[i-1].brief {
			from = i
		}
		if c.wide && (r.boxed || r.brief) {
			continue
		}
		marks[i] = pick(r.mark == "", 0, width(r.branch+r.mark)+2)
		labels[i] = width(r.name(in-marks[i])) + 3
		if i > from {
			marks[i], labels[i] = max(marks[i], marks[i-1]), max(labels[i], labels[i-1])
		}
		for j := from; j <= i; j++ {
			marks[j], labels[j] = marks[i], min(labels[i], in-marks[i])
		}
	}
	return marks, labels
}

// name is the label, as much of it as there is room for on w columns next to the note.
func (r row) name(w int) string {
	if r.needs == 0 {
		return r.label
	}
	return short(r.label, max(w-r.needs, w/2, 4)-3)
}

// spans draws a row as one line.
func (r row) spans(t theme, in, mark, label int, here bool) []span {
	line := []span{{"", " "}, {"", " "}}
	if here {
		line[0] = span{pick(r.tone == "" || r.tone == faint, bold, r.tone), "▌"}
	}
	if mark > 0 {
		line = append(line, span{faint, r.branch}, span{r.tone, fit(r.mark, mark-width(r.branch))})
	}
	style := pick(here, bold, "")
	if r.off && !r.plain {
		style = faint
	}
	end := r.end
	if end == nil {
		if text := r.right; r.bar {
			end = append(t.gauge(r.left, pick(in < 52, 6, 8)), span{"", fmt.Sprintf("%5.0f%%%s", r.left, text)})
		} else {
			end = []span{{pick(r.soft || r.off && !r.plain, faint, ""), text}}
		}
	}
	if mark+label+wide(end) > in { // the number says enough
		end = []span{{end[len(end)-1].style, strings.TrimSpace(end[len(end)-1].text)}}
	}
	name := clipTo(r.name(in-mark), label)
	line = append(line, span{style, name}, span{"", strings.Repeat(" ", max(0, label-width(name)))})
	room := in - mark - label - pick(wide(end) == 0, 0, wide(end)+2)
	if r.line != nil && room >= 16 {
		return apart(in, append(line, r.line(t, room)...), end)
	}
	note := strings.TrimSpace(r.note + " " + r.clock)
	note += pick(note != "" && r.under != "", " · ", "") + r.under
	if room < width(note) { // the first part of it says the most
		note, _, _ = strings.Cut(note, " · ")
	}
	if room < width(note) {
		note = pick(room < 12, "", clipTo(note, room))
	}
	return apart(in, append(line, span{pick(r.hot, pick(r.brief, green, yellow), faint), note}), end)
}

// boxes draws rows as boxes next to each other.
func (c *card) boxes(t theme, list []row, from, in, y int, add func(string)) {
	const between = 2
	w := (in - between*(len(list)-1)) / len(list)
	states := slices.ContainsFunc(list, func(r row) bool { return r.note != "" })
	var lines []string
	for i, r := range list {
		for j, l := range r.box(t, w, c.here(from+i) && !r.off, states) {
			var gap []span
			if i == 0 {
				lines = append(lines, "")
			} else if list[i-1].goesOn && j == 2 {
				gap = []span{{t.tones(.45), "─▸"}}
			}
			lines[j] += t.write(t.ground(.035), gap, pick(i == 0, 0, between)) + l
		}
		if !r.off {
			c.spots = append(c.spots, area{3 + i*(w+between), y, w, len(lines), from + i})
		}
	}
	for _, l := range lines {
		add(l + t.write(t.ground(.035), nil, in-len(list)*w-between*(len(list)-1)))
	}
}

// keys says what the keys do, the same way on every card.
func (c *card) keys() (out []span) {
	add := func(key, does string) {
		if out != nil {
			out = append(out, span{"", "   "})
		}
		out = append(out, span{bold, key}, span{faint, " " + does})
	}
	switch {
	case c.under:
		add(pick(c.wide, "← →", "↑ ↓"), "move")
		add("enter", "change")
		add("esc", "back to your text")
		return out
	case c.field != nil:
		add("enter", c.enter)
		if len(c.list) > 0 {
			add("↓", c.below)
		}
		add("esc", c.esc)
		return out
	}
	if c.wide && slices.ContainsFunc(c.list, func(r row) bool { return r.boxed || r.brief }) {
		add("← → ↑ ↓", "move")
	} else if len(c.list) > 1 {
		add("↑ ↓", "move")
	} else if len(c.list) == 0 && c.long > c.fits {
		add("↑ ↓", "scroll")
	}
	if len(c.list) > 0 && c.long > c.fits {
		add("space", "read on")
	}
	if c.scale != nil {
		if name, levels, _ := c.scale(); len(levels) > 1 {
			add("← →", strings.ToLower(name))
		}
	}
	if c.arrows != "" {
		add(c.arrows, c.goes)
	}
	if len(c.list) > 0 {
		add("enter", pick(c.enter == "", "choose", c.enter))
		if c.list[c.sel].tool != nil {
			add("m", "model")
		}
	}
	if c.stop != nil {
		add(ctrlC.Name, "stop")
	}
	if c.close != nil {
		add("esc", c.esc)
	}
	return out
}

// scaled shows the levels of something, and which one it is.
func scaled(levels []string, at, room int) (out []span) {
	between := "  "
	if len(strings.Join(levels, "    "))+2 > room {
		between = ""
	}
	for i, l := range levels {
		if i > 0 {
			out = append(out, span{"", between})
		}
		out = append(out, span{pick(i == at, bold+";7", faint), " " + l + " "})
	}
	if len(levels) == 0 {
		out = []span{{faint, " cannot be changed"}}
	}
	return out
}

// apart puts one text at the left and the other at the right of w columns, after
// a margin of two.
func apart(w int, left, right []span) []span {
	n := max(1, w+2-wide(left)-wide(right))
	return append(append(slices.Clone(left), span{"", strings.Repeat(" ", n)}), right...)
}

func wide(spans []span) (n int) {
	for _, s := range spans {
		n += width(s.text)
	}
	return n
}

// clipTo shortens plain text to w columns.
func clipTo(s string, w int) string {
	if width(s) <= w {
		return s
	}
	return strings.TrimRight(sgr.ReplaceAllString(fit(s, w), ""), " ")
}

// write draws spans on a background, exactly w columns wide.
func (t theme) write(ground string, spans []span, w int) string {
	var b strings.Builder
	n := 0
	for _, s := range spans {
		text := s.text
		if n+width(text) > w {
			if text = clipTo(text, w-n); n >= w {
				break
			}
		}
		style := pick(s.style == "", "", ";"+s.style)
		if s.style == faint {
			style = t.shade(.62)
		} else if noColor && s.style != bold {
			style = ""
		}
		fmt.Fprintf(&b, "\x1b[0%s%sm%s", style, ground, text)
		n += width(text)
	}
	fmt.Fprintf(&b, "\x1b[0%sm%s", ground, strings.Repeat(" ", max(0, w-n)))
	return b.String()
}

// spansOf reads the few marks that texts of cards use: *bold* and _faint_.
func spansOf(s string) (out []span) {
	for s != "" {
		i := strings.IndexAny(s, "\x01\x03")
		if i < 0 {
			return append(out, span{"", s})
		}
		out = append(out, span{"", s[:i]})
		mark := s[i : i+1]
		text, rest, _ := strings.Cut(s[i+1:], mark)
		out = append(out, span{pick(mark == "\x01", bold, faint), text})
		s = rest
	}
	return out
}

func strong(s string) string { return "\x01" + s + "\x01" }
func soft(s string) string   { return "\x03" + s + "\x03" }

// open puts a card up. The one before it, if there is one, comes back only if
// this card's close shows it again.
func (h *Host) open(c *card) {
	if h.card != nil && h.card.wait { // the tool that it was typed for does not come
		h.early = nil
	}
	c.opened = time.Now()
	c.remake()
	h.card = c
	h.draw()
}

func (h *Host) draw() {
	if h.card == nil {
		return
	}
	lines, w := h.tty.fit(h.card)
	var v *vt
	if h.front != nil {
		v = h.front.vt
		v.hide()
	}
	h.tty.lay(v, lines, w, h.foot())
	if h.card.field != nil { // pasted text is marked, and shift + enter is not the same as enter
		h.tty.mode(2004, true)
		h.tty.keyboard(1, 0)
	}
	h.drawn, h.stale = time.Now(), false
	if h.card.live && !h.moves {
		h.moves = true
		h.after(frame, func() {
			if h.moves = false; h.card != nil && h.card.live {
				h.draw()
			}
		})
	}
}

func (d *display) fit(c *card) ([]string, int) { return c.draw(d.theme, d.cols, d.rows) }

// freshen puts what has changed since into an open card: new numbers, or a tool
// that needs the user.
func (h *Host) freshen() {
	if h.card != nil {
		h.card.remake()
		h.draw()
	}
}

// shut takes the card away and lets the tool in view go on.
func (h *Host) shut() {
	h.card = nil
	h.look()
	h.catchUp()
}

// catchUp gives the tool in view what was typed while a card said that it comes.
func (h *Host) catchUp() {
	if c := h.front; c != nil && len(h.early) > 0 && !c.login {
		c.draft = true
		c.typed.put(unmarked(h.early))
		c.typed.lost = c.typed.lost || bytes.IndexByte(h.early, 0x7f) >= 0
		c.write(h.early)
	}
	h.early = nil
}

// plain is the text in what the user has typed, without the keys that do
// something.
func plain(b []byte) (out []byte) {
	for len(b) > 0 {
		t, rest, ok := next(b)
		if !ok {
			break
		}
		if t.kind == 0 || t.raw[0] == 0x7f {
			out = append(out, t.raw...)
		}
		b = rest
	}
	return out
}

// typed handles what the user types while a card is open.
func (h *Host) typed(b []byte) {
	c := h.card
	if c.raw != nil && c.raw(b) {
		return
	}
	if c.peek != nil {
		h.peeked(c, b)
		return
	}
	if !c.due.IsZero() { // they decide themselves
		c.due = time.Time{}
		c.remake()
		h.draw()
	}
	// Someone may be typing when a card opens by itself. Those keys are for the
	// tool, until there is a pause.
	if c.own && h.front != nil && time.Since(c.opened) < 700*time.Millisecond {
		if time.Since(h.fell) < 700*time.Millisecond { // for one that has just closed
			h.fell, c.opened = time.Now(), time.Now()
			return
		}
		if _, _, _, ok := h.key.Find(b); !ok { // the key asks for the card that is open already
			c.opened = time.Now()
			h.front.send(b)
		}
		return
	}
	if start, end, press, ok := h.key.Find(b); ok && start > 0 {
		h.typedOn(b[:start])
		h.typedOn(b[start:])
		return
	} else if ok {
		if press {
			if o := h.other(); c.jump && h.pending(o) {
				h.wished()
			} else if c.jump && o != nil {
				h.jump(o)
			} else if c.close != nil {
				c.close()
			}
		}
		if end < len(b) {
			h.typedOn(b[end:])
		}
		return
	}
	if c.wait {
		h.early = append(h.early, plain(b)...)
		return
	}
	if c.under {
		h.under(c, b)
		return
	} else if c.field != nil {
		h.written(c, b)
		return
	}
	if c.stop != nil && ctrlC.press(b) {
		c.stop()
		return
	}
	text := len(readKeys(b)) > 8 // not keys for a card, but it can come after a choice
	for len(b) > 0 {
		var k rune
		if k, b = oneKey(b); text && k != keyEnter {
			return
		}
		switch {
		case k == keyEsc || k == 'q':
			if c.close != nil {
				c.close()
			}
		case k == keyUp || k == 'k':
			c.move(-1)
		case k == keyDown || k == 'j':
			c.move(1)
		case k == '\t':
			c.next()
		case k == ' ' && c.long > c.fits:
			if c.top >= c.long-c.fits && len(c.list) > 0 { // from the start again
				c.top = 0
			} else {
				c.scroll(max(1, c.fits-2))
			}
		case k == keyLeft || k == 'h' || k == keyRight || k == 'l':
			by := pick(k == keyRight || k == 'l', 1, -1)
			if !c.along(by) && c.side != nil {
				c.side(by)
			}
		case len(c.list) == 0 || c.list[c.sel].off:
		case k == 'm' && c.list[c.sel].tool != nil:
			h.models(c, c.list[c.sel].tool, nil)
		case k == 'p' && c.list[c.sel].text != nil:
			h.read(c, c.list[c.sel].text())
		case k == keyEnter:
			if time.Since(c.moved) > 400*time.Millisecond { // or it was aimed at another line
				c.list[c.sel].pick()
			}
		}
		if h.card != c {
			if k == keyEnter && (h.card == nil || h.card.wait || h.card.field != nil) {
				h.typedOn(b) // for what they chose
			}
			return
		}
		if h.draw(); text {
			return
		}
	}
}

// written is what the user types on a card with a text.
func (h *Host) written(c *card, b []byte) {
	f := c.field
	for len(b) > 0 && h.card == c {
		k := keyToken.Find(b)
		b = b[len(k):]
		switch raw := plainKey(k); {
		case raw == "\x1b":
			c.close()
		case raw == "\t" && len(c.list) > 0:
			c.under = true
			h.under(c, b)
			return
		case raw == "\r" && f.at > 0 && f.text[f.at-1] == '\\': // as in the tools
			f.cut(f.at-1, f.at)
			f.put("\n")
		case raw == "\r":
			if f.String() != "" {
				c.done()
			}
		case !f.key(k):
			does := editing[raw]
			if does != "up" && does != "down" || f.step(pick(does == "up", -1, 1), min(cardWidth, h.tty.cols-2)-11) {
				continue
			}
			if does == "down" && len(c.list) > 0 { // there is no other line in the text
				c.under = true
				h.under(c, b)
				return
			}
		}
	}
	if h.card == c {
		h.draw()
	}
}

// under is what the user types while the cursor is on the answers under a text. What
// belongs to the text goes there.
func (h *Host) under(c *card, b []byte) {
	for len(b) > 0 && h.card == c {
		k := keyToken.Find(b)
		raw := plainKey(k)
		from, to := c.group(c.sel)
		switch does := editing[raw]; {
		case raw == "\x1b" || does == "up" && from == 0 || raw == "\t" && c.sel == len(c.list)-1:
			c.under = false
			h.written(c, b[len(k):])
			return
		case does == "up":
			c.move(-1)
		case does == "down":
			if to < len(c.list) {
				c.move(1)
			}
		case does == "left" || does == "right":
			c.along(pick(does == "left", -1, 1))
		case raw == "\t":
			c.next()
		case raw == "\r":
			c.list[c.sel].pick()
		case does != "" || raw != "" && raw[0] >= ' ' && raw[0] != 0x7f:
			c.under = false
			h.written(c, b)
			return
		}
		b = b[len(k):]
	}
	if h.card == c {
		h.draw()
	}
}

// typedOn goes on with what came after the menu key in one read.
func (h *Host) typedOn(b []byte) {
	if h.card != nil {
		h.typed(b)
	} else {
		h.forward(b)
	}
}

// read shows what a tool would get.
func (h *Host) read(from *card, text func() string) {
	back := func() { h.card = from; from.remake(); h.draw() }
	page := &card{title: "What it gets", body: []string{soft("One moment…")}, esc: "back", close: back}
	h.open(page)
	h.work(text, func(s string) {
		if h.card == page {
			if page.body = []string{s}; s == "" {
				page.body = []string{"Nothing yet: there is no conversation to hand over."}
			}
			h.draw()
		}
	})
}

// tell shows a message.
func (h *Host) tell(title string, body []string, close func()) {
	h.open(&card{title: title, body: body, esc: "close", close: close})
}
