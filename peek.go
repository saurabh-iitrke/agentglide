package main

import (
	"strings"
	"time"
)

// A tool that the user does not see can ask them something. The line at the bottom
// says so, and a click or the menu key pressed twice opens the question over the tool
// that they are in: a window onto the other one, which gets the keys until it goes on.

// glance opens that window. then is what comes after it.
func (h *Host) glance(c *child, then func()) {
	if c.ended || c == h.front {
		return
	}
	h.open(&card{peek: c, enter: h.key.Name, close: then, over: func() bool {
		if c.ended {
			return true
		}
		// It can ask several things one after the other.
		return time.Since(c.changed) > 600*time.Millisecond && c.state != "blocked" && (!c.puzzled || c.state == "working")
	}})
}

// asksNow is whether a tool waits for an answer that can be given in such a window.
func (c *child) asksNow() bool { return !c.paused && !c.fresh && (c.state == "blocked" || c.puzzled) }

const windowLines = 18

// window draws the end of a tool's screen, where all of them ask.
func (c *card) window(t theme, cols, rows int) (out []string) {
	k, v := c.peek, c.peek.vt
	paper, edge := t.ground(.035), t.shade(.36)
	grid := v.grid[v.on]
	end := len(grid)
	for end > 0 && lineEnd(grid[end-1]) == 0 {
		end--
	}
	from := max(0, end-max(1, min(windowLines, rows-7)))
	for from < end && lineEnd(grid[from]) == 0 {
		from++
	}
	bar := func(left, right []span) {
		out = append(out, t.write(paper, apart(cols-4, append([]span{{"", "  "}}, left...), right), cols))
	}
	line := "\x1b[0" + edge + "m" + strings.Repeat("─", cols)
	what := ""
	if k.errand != nil {
		what = "  " + k.errand.Title
	} else if k.piece != nil && k.piece.What != "" {
		what = "  " + k.piece.What
	}
	out = append(out, line)
	bar([]span{{k.tool.Colour, "●"}, {bold, " " + k.tool.Name + " asks"}, {faint, what}}, nil)
	out = append(out, line)
	for _, l := range grid[from:end] {
		var b strings.Builder
		v.line(&b, l, 0, cols, nil)
		out = append(out, b.String())
	}
	out = append(out, line)
	bar([]span{{faint, "Your keys go to " + k.tool.Name + ".   "}, {bold, "esc"}, {faint, " later   "}, {bold, c.enter}, {faint, " go there"}}, nil)
	return append(out, line)
}

// peeked passes keys on to the tool in the window.
func (h *Host) peeked(c *card, b []byte) {
	k := c.peek
	if start, end, press, ok := h.key.Find(b); ok {
		if start > 0 {
			k.send(b[:start])
		}
		if press {
			h.visit(k)
		}
		if end < len(b) {
			h.typedOn(b[end:])
		}
		return
	}
	if readKey(b) == keyEsc {
		h.away()
		return
	}
	if b = suspendKey.without(ctrlC.without(b)); len(b) > 0 {
		k.send(b)
	}
}

// cardTick is for cards that change or go by themselves.
func (h *Host) cardTick() {
	c := h.card
	switch {
	case c == nil:
	case !c.due.IsZero() && time.Now().After(c.due):
		c.due = time.Time{}
		c.then()
	}
}

// clicked is for the mouse on a card or on agentglide's own line. The tools ask the
// terminal for the mouse, so it works while one of them is open.
func (h *Host) clicked(t token) {
	p, c := t.nums(), h.card
	if t.id == "<M" && len(p) == 3 && c != nil && c.long > 0 && (p[0] == 64 || p[0] == 65) { // the wheel
		c.scroll(pick(p[0] == 64, -3, 3))
		h.draw()
		return
	}
	if t.id != "<M" || len(p) != 3 || p[0] != 0 { // only the left button, when it goes down
		return
	}
	if c == nil {
		if o := h.other(); o != nil && o.asksNow() {
			h.glance(o, h.away)
		} else {
			h.menu()
		}
		return
	}
	if c.peek != nil || c.wait {
		return
	}
	x, y := p[1]-1-h.tty.cardLeft, p[2]-1-h.tty.cardTop
	for _, s := range c.spots {
		if x >= s.x && x < s.x+s.w && y >= s.y && y < s.y+s.h && s.row < len(c.list) {
			c.sel, c.chose, c.under, c.due = s.row, true, c.field != nil, time.Time{}
			h.draw()
			c.list[s.row].pick()
			return
		}
	}
	if c.under { // back to the text
		c.under = false
		h.draw()
	}
}
