package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// row is one line of a card that can be chosen.
type row struct {
	head, corner string // a line over it, such as "Start something new"
	gap          bool   // some space over it
	mark, tone   string // a sign in front of it, in this colour
	label        string
	note         string // what it means, or how the tool is doing
	hot          bool   // the note matters now
	gauge        []span
	right        string
	soft         bool  // the text at the right only explains
	off          bool  // cannot be chosen
	ready        bool  // a tool that can be used now
	tool         *Tool // its model can be changed from here
	pick         func()
	text         func() func() string // what the tool would get, to read before it is sent; the second part is slow
}

// card is a small window over the tool: one question, a few answers.
type card struct {
	title, corner string
	sub           []string
	body          []string // lines instead of answers; plain ones are wrapped
	long          int      // how many there are then
	rows          func() []row
	list          []row
	sel           int
	first         func([]row) int // where the cursor starts
	top, fits     int             // what is shown when there is no room for all of it
	enter, esc    string          // what these keys do
	close         func()
	jump          bool                                          // the menu key goes to the other tool
	raw           func(b []byte) (used bool)                    // sees what is typed before anything else
	scale         func() (name string, levels []string, at int) // something to set with ← and →
	side          func(by int)

	over   func() bool // what it is about has ended, and it closes by itself
	wait   bool        // it only says what agentglide is doing
	own    bool        // agentglide has opened it, not a key
	opened time.Time
	chose  bool      // the user has moved the cursor
	moved  time.Time // when agentglide last moved it
}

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
		if i := slices.IndexFunc(c.list, func(r row) bool { return r.label == old[min(c.sel, len(old)-1)].label }); i >= 0 {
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

func (c *card) move(by int) {
	if len(c.list) == 0 {
		c.top = max(0, min(c.top+by, c.long-c.fits))
		return
	}
	c.chose = true
	for i := c.sel; ; {
		i = (i + by + len(c.list)) % len(c.list)
		if !c.list[i].off || i == c.sel {
			c.sel = i
			return
		}
	}
}

const cardWidth = 82

// draw lays the card out for a terminal of this size. What matters least gives
// way first when there is little room.
func (c *card) draw(t theme, cols, rows int) (out []string, w int) {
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

func (c *card) lines(t theme, w, rows, tight int) (out []string) {
	paper, chosen, edge := t.ground(.035), t.ground(.13), t.shade(.36)
	add := func(ground string, spans ...span) {
		out = append(out, "\x1b[0"+edge+paper+"m│"+t.write(ground, spans, w-2)+"\x1b[0"+edge+paper+"m│")
	}
	gap := func() {
		if tight == 0 {
			add(paper)
		}
	}
	out = append(out, "\x1b[0"+edge+paper+"m╭"+strings.Repeat("─", w-2)+"╮")
	title := c.title
	if strings.HasPrefix(title, "/") || strings.HasPrefix(title, "~") {
		title = tail(title, w-6)
	}
	add(paper, apart(w-6, []span{{"", " "}, {bold, " " + title}}, []span{{faint, tail(c.corner, max(0, w-10-width(title)))}})...)
	for _, l := range c.sub {
		for _, l := range wrap(l, w-6) {
			add(paper, span{faint, "  " + l})
		}
	}
	gap()
	if len(c.list) == 0 {
		var body []string
		for _, l := range c.body {
			if strings.ContainsAny(l, "\x1b\x02") {
				body = append(body, l)
			} else {
				body = append(body, wrap(l, w-6)...)
			}
		}
		c.fits, c.long = max(1, rows-len(out)-4), len(body)
		c.top = max(0, min(c.top, c.long-c.fits))
		for _, l := range body[c.top:min(c.long, c.top+c.fits)] {
			if strings.HasPrefix(l, "\x02") { // a line that stands out
				add(chosen, append([]span{{bold, "▌ "}}, spansOf(l[1:])...)...)
			} else {
				add(paper, append([]span{{"", "  "}}, spansOf(l)...)...)
			}
		}
	} else {
		mark := ""
		if slices.ContainsFunc(c.list, func(r row) bool { return r.mark != "" }) {
			mark = "   "
		}
		// The rows under one line have their notes in one column.
		label, labels := 0, make([]int, len(c.list))
		for i, from := 0, 0; i < len(c.list); i++ {
			if c.list[i].head != "" {
				label, from = 0, i
			}
			label = max(label, min(width(c.list[i].label)+3, w-6-len(mark)))
			for j := from; j <= i; j++ {
				labels[j] = label
			}
		}
		c.fits = max(3, rows-len(out)-pick(c.scale == nil, 4, 6))
		c.top = max(min(c.top, c.sel), c.sel-c.fits+1)
		if len(c.list) <= c.fits {
			c.top = 0
		}
		for i, r := range c.list[c.top:min(len(c.list), c.top+c.fits)] {
			label := labels[c.top+i]
			if (r.gap || r.head != "") && tight < 2 && i > 0 {
				gap()
			}
			if r.head != "" && tight < 2 {
				add(paper, apart(w-6, []span{{"", "  "}, {faint, r.head}}, []span{{faint, r.corner}})...)
			}
			here := c.top+i == c.sel && !r.off
			ground, bar := paper, span{"", " "}
			if here {
				ground, bar = chosen, span{pick(r.tone == "", bold, r.tone), "▌"}
			}
			line := []span{bar, {"", " "}}
			if mark != "" {
				line = append(line, span{r.tone, fit(r.mark, 3)})
			}
			style := pick(here, bold, "")
			if r.off {
				style = faint
			}
			end := append(slices.Clone(r.gauge), span{pick(r.soft || r.off, faint, ""), r.right})
			if len(mark)+label+wide(end) > w-6 { // the number says enough
				end = []span{{end[len(end)-1].style, strings.TrimSpace(r.right)}}
			}
			room := w - 6 - len(mark) - label - pick(r.right == "", 0, wide(end)+2)
			note := r.note
			if room < width(note) { // the first part of it says the most
				note, _, _ = strings.Cut(note, " · ")
			}
			if room < width(note) {
				note = pick(room < 12, "", clipTo(note, room))
			}
			line = append(line, span{style, r.label}, span{"", strings.Repeat(" ", max(0, label-width(r.label)))})
			line = append(line, span{pick(r.hot, yellow, faint), note})
			add(ground, apart(w-6, line, end)...)
		}
		if c.scale != nil {
			name, levels, at := c.scale()
			if w-6-len(mark)-label < 31 { // the usual five levels take that much
				label = width(name) + 3
			}
			gap()
			add(paper, append([]span{{"", "  " + mark + fit(name, label)}}, scaled(levels, at, w-6-len(mark)-label)...)...)
		}
	}
	gap()
	if keys := c.keys(); keys != nil {
		if tight < 2 {
			out = append(out, "\x1b[0"+edge+paper+"m│\x1b[0"+t.shade(.17)+paper+"m"+strings.Repeat("─", w-2)+"\x1b[0"+edge+paper+"m│")
		}
		add(paper, append([]span{{"", "  "}}, keys...)...)
	}
	return append(out, "\x1b[0"+edge+paper+"m╰"+strings.Repeat("─", w-2)+"╯")
}

// keys says what the keys do, the same way on every card.
func (c *card) keys() (out []span) {
	add := func(key, does string) {
		if out != nil {
			out = append(out, span{"", "   "})
		}
		out = append(out, span{bold, key}, span{faint, " " + does})
	}
	if len(c.list) > 1 {
		add("↑ ↓", "move")
	} else if c.long > c.fits {
		add("↑ ↓", "scroll")
	}
	if c.scale != nil {
		if name, levels, _ := c.scale(); len(levels) > 1 {
			add("← →", strings.ToLower(name))
		}
	}
	if len(c.list) > 0 {
		add("enter", pick(c.enter == "", "choose", c.enter))
		if c.list[c.sel].tool != nil {
			add("m", "model")
		}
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
	h.drawn, h.stale = time.Now(), false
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
	// Someone may be typing when a card opens by itself. Those keys are for the
	// tool, until there is a pause.
	if c.own && h.front != nil && time.Since(c.opened) < 700*time.Millisecond {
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
			if o := h.other(); c.jump && o != nil {
				h.card = nil
				h.visit(o)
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
		case k == keyDown || k == 'j' || k == '\t':
			c.move(1)
		case k == ' ' && len(c.list) == 0:
			c.move(max(1, c.fits-2))
		case k == keyLeft || k == 'h' || k == keyRight || k == 'l':
			if c.side != nil {
				c.side(pick(k == keyRight || k == 'l', 1, -1))
			}
		case len(c.list) == 0 || c.list[c.sel].off:
		case k == 'm' && c.list[c.sel].tool != nil:
			h.models(c, c.list[c.sel].tool)
		case k == 'p' && c.list[c.sel].text != nil:
			h.read(c, c.list[c.sel].text())
		case k == keyEnter:
			if time.Since(c.moved) > 400*time.Millisecond { // or it was aimed at another line
				c.list[c.sel].pick()
			}
		}
		if h.card != c {
			if k == keyEnter && (h.card == nil || h.card.wait) {
				h.typedOn(b) // for the tool that they chose
			}
			return
		}
		if h.draw(); text {
			return
		}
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
