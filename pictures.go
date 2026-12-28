package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// The pictures on agentglide's cards. Each tool has its colour, a thick line is what
// it does, and a battery is what it has left.

// tint is the colour of a tool, to be mixed with others.
func (t *Tool) tint() colour {
	n, _ := strconv.ParseUint(strings.TrimPrefix(t.Hex, "#"), 16, 32)
	return direct | colour(n)
}

// trim cuts spans to w columns.
func trim(spans []span, w int) (out []span) {
	for _, s := range spans {
		if n := width(s.text); n > w {
			if w > 0 {
				out = append(out, span{s.style, clipTo(s.text, w)})
			}
			return out
		} else {
			w -= n
		}
		out = append(out, s)
	}
	return out
}

// tones is a style for text between the background and full strength.
func (t theme) tones(part float64) string { return strings.TrimPrefix(t.shade(part), ";") }

// box draws a row as a box of w columns: a tool, how it is doing, its model and what is
// left of its limits.
func (r row) box(t theme, w int, here, states bool) (out []string) {
	ground, edge, line := t.ground(.035), t.tones(.3), []string{"╭", "─", "╮", "│", "╰", "╯"}
	if here {
		ground, edge, line = t.ground(.11), r.tone, []string{"┏", "━", "┓", "┃", "┗", "┛"}
	}
	add := func(left []span, right ...span) {
		in := w - 4
		left = trim(left, in-wide(right))
		all := append([]span{{edge, line[3]}, {"", " "}}, left...)
		all = append(append(all, span{"", strings.Repeat(" ", max(0, in-wide(left)-wide(right)))}), right...)
		out = append(out, t.write(ground, append(all, span{"", " "}, span{edge, line[3]}), w))
	}
	bar := strings.Repeat(line[1], w-2)
	out = append(out, t.write(ground, []span{{edge, line[0] + bar + line[2]}}, w))
	dead := r.off || !r.bar && !r.ready
	add([]span{{pick(dead, t.tones(.4), r.tone), r.mark}, {pick(dead, faint, bold), " " + r.label}})
	if states {
		add([]span{{pick(r.hot, yellow, faint), r.note}}, span{faint, pick(r.clock == "", "", " "+r.clock)})
	}
	model := r.under
	if width(model) > w-4 {
		model, _, _ = strings.Cut(model, " · ")
	}
	add([]span{{faint, model}})
	if r.bar {
		add(t.battery(r.left, fmt.Sprintf("%.0f%%%s", r.left, r.right), w-4))
	} else {
		add([]span{{pick(r.ready, "", faint), r.right}})
	}
	return append(out, t.write(ground, []span{{edge, line[4] + bar + line[5]}}, w))
}

// charge is the colour that fills a battery. It says how much is left, as on a phone, and
// never which tool that is: the dots are for that.
func (t theme) charge(left float64) colour {
	return t.shown(direct | level[colour](left, 0x34c759, 0xffcc00, 0xff453a))
}

// rest is the colour of the empty part of a battery, or 0 when the ground is not known.
// Black words can be read on it as well as on the full part.
func (t theme) rest() colour {
	switch {
	case !t.known():
		return 0
	case t.dark():
		return t.blend(direct|0xffffff, t.bg, .5)
	}
	return t.blend(direct, t.bg, .2)
}

// battery draws on w columns how much of a limit is left, with the number in it. Without
// colours the full part of it is reversed.
func (t theme) battery(left float64, text string, w int) (out []span) {
	w-- // for its tip
	text = clipTo(text, w)
	c, rest, black := t.charge(left), t.rest(), t.shown(direct)
	full := pick(noColor, reversed, pen{fg: black, bg: c, bits: thick}.style())
	edge, empty := pen{fg: c, bg: rest}.style(), pen{fg: pick(rest == 0, 0, black), bg: rest, bits: thick}.style()
	eighths := max(int(math.Round(left/100*float64(w)*8)), 4) // of a column: also the last percent can be seen
	from := (w - width(text)) / 2
	for i, r := range []rune(fit(strings.Repeat(" ", from)+text, w)) {
		style, part, words := empty, eighths-8*i, i >= from && i < from+width(text)
		switch {
		case part >= 8 || part >= 4 && words:
			style = full
		case part > 0 && !words:
			style, r = edge, []rune("▏▎▍▌▋▊▉")[part-1]
		}
		if n := len(out); n > 0 && out[n-1].style == style {
			out[n-1].text += string(r)
		} else {
			out = append(out, span{style, string(r)})
		}
	}
	return append(out, span{t.shell(), "╸"})
}

// shell is the style of what is drawn in the colour of the empty part.
func (t theme) shell() string { return pick(t.known(), pen{fg: t.rest()}.style(), faint) }

// smallBattery is one for a list, with room for w columns. It is a little lower than a
// line, so that it does not touch the next one.
func (t theme) smallBattery(left float64, w int) []span {
	n := min(max(int(math.Round(left/100*float64(w))), 1), w)
	return []span{{pen{fg: t.charge(left)}.style(), strings.Repeat("▇", n)}, {t.shell(), strings.Repeat(pick(t.known(), "▇", "▁"), w-n) + "╸"}}
}

// stop is one who does something with a piece of work, on the line that it goes along.
type stop struct {
	name string
	tool *Tool    // nil for the user
	does []string // what they do, and more about it
	act  string   // what they do right now, in place of the second of these
	at   int      // where the work is, seen from here
	off  bool     // nobody does this
	way  string   // how the line goes on from here, if it is not simply done or ahead
}

const (
	ahead = iota // the work comes here later
	now
	past
)

// The ways that a line can go: to the next stop, back from it, or not at all.
const goesOn, comesBack, apartNow = "on", "back", "apart"

// tint is the colour of a stop. The user has that of the text.
func (s stop) tint(t theme) colour {
	if s.tool != nil {
		return s.tool.tint()
	}
	return pick(t.fg != 0, t.fg, direct|0xc8ccd4)
}

// tone is the same as a style.
func (s stop) tone() string {
	if s.tool != nil {
		return s.tool.Colour
	}
	return bold
}

// run draws n columns of a line that goes from one colour to another. bright is where
// something moves along it, or -1.
func (t theme) run(from, to colour, n, bright int) (out []span) {
	if noColor {
		return []span{{"", strings.Repeat("━", max(0, n))}}
	}
	for i := range n {
		c := t.blend(to, from, float64(i)/float64(max(1, n-1)))
		if d := i - bright; bright >= 0 && d >= -2 && d <= 0 && t.known() {
			c = t.blend(t.fg, c, 1+float64(d)*.3)
		}
		out = append(out, span{pen{fg: c}.style(), "━"})
	}
	return out
}

// track draws the line that a piece of work goes along, with everyone who does something
// for it. What is done of it runs from colour to colour.
func track(t theme, w int, stops []stop) (out [][]span) {
	col := w / len(stops)
	most, end := 0, 0 // how wide the texts are, and those of the last one
	for i, s := range stops {
		for _, text := range append([]string{s.name}, s.does...) {
			if i < len(stops)-1 {
				most = max(most, width(text))
			} else {
				end = max(end, width(text))
			}
		}
	}
	if most+2 > col && len(stops) > 1 {
		col = max(col, min(most+2, (w-end)/(len(stops)-1)))
	}
	quiet := t.tones(.3)
	var line []span
	high := 0
	for i, s := range stops {
		switch {
		case s.off:
			line = append(line, span{quiet, "○"})
		case s.at == ahead:
			line = append(line, span{pick(s.tool == nil, quiet, s.tone()), "○"})
		default:
			line = append(line, span{s.tone(), "●"})
		}
		high = max(high, len(s.does))
		if i == len(stops)-1 {
			break
		}
		next := stops[i+1]
		for j := i + 1; next.off && j < len(stops); j++ {
			next = stops[j]
		}
		n := col - 1
		switch {
		case s.way == apartNow:
			line = append(line, span{"", strings.Repeat(" ", n)})
		case s.way == goesOn:
			line = append(append(line, t.run(s.tint(t), next.tint(t), n-1, -1)...), span{next.tone(), "▸"})
		case s.way == comesBack:
			line = append(append(line, span{s.tone(), "◂"}), t.run(s.tint(t), next.tint(t), n-1, -1)...)
		case next.at != ahead:
			bright := -1
			if next.at == now { // the work comes in
				bright = int(time.Now().UnixMilli()/60) % (n + 12)
			}
			line = append(line, t.run(s.tint(t), next.tint(t), n, bright)...)
		default:
			line = append(line, span{quiet, strings.Repeat("─", n)})
		}
	}
	out = append(out, line)
	for i := -1; i < high; i++ {
		var l []span
		for j, s := range stops {
			text, style := s.name, pick(s.off || s.at == ahead && s.way == "", "", bold)
			if s.off {
				style = faint
			}
			if i >= 0 {
				text, style = "", faint
				if i < len(s.does) {
					text = s.does[i]
				}
				if i == 1 && s.act != "" {
					text = clipTo(s.act, col-2)
				}
			}
			room := pick(j == len(stops)-1, w-col*j, col)
			text = clipTo(text, room-1)
			l = append(l, span{style, text}, span{"", strings.Repeat(" ", room-width(text))})
		}
		out = append(out, l)
	}
	return out
}

// strokes shows on w columns when a tool has worked between two moments.
func strokes(list []piece, from, to int64, w int, tone string, t theme) (out []span) {
	each := max(1, float64(to-from)) / float64(w)
	for i := range w {
		a, b := float64(from)+float64(i)*each, float64(from)+float64(i+1)*each
		on := false
		for _, p := range list {
			end := pick(p.Ended == 0, to+1, max(p.Ended, p.Began+1))
			on = on || float64(p.Began) < b && float64(end) > a
		}
		s := pick(on, span{tone, "━"}, span{t.tones(.22), "─"})
		if n := len(out); n > 0 && out[n-1].style == s.style {
			out[n-1].text += s.text
		} else {
			out = append(out, s)
		}
	}
	return out
}

// turned is a switch, on or off.
func turned(on bool) []span {
	if on {
		return []span{{green, "━━●"}, {"", " on "}}
	}
	return []span{{faint, "●──"}, {"", " off"}}
}
