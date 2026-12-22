package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// item is one line of a menu, with details under it.
type item struct {
	tool   *Tool
	label  string
	badge  span // at the right: whether it can be used now
	lines  []string
	off    bool // cannot be chosen
	spent  bool // can be chosen, but has nothing left
	review bool // offers to have the work reviewed first
	pick   func(review bool)
	text   func(review bool) string // the handoff it would send, if any
}

// menu is one full-screen card: the start screen, or where to go next.
type menu struct {
	head   string
	reason func() string // the head, where it can still change
	notes  []string
	ask    string
	foot   string
	make   func() []item
	items  []item
	sel    int
	first  func([]item) int // where the cursor starts

	leave string // what esc does
	esc   func()
	verb  string // what enter does

	review bool
	page   string   // "" for the list, or the title of the page over it
	lines  []string // of that page
	top    int
	view   int // how many lines of the page fit

	own    bool // modelbaton opened it, not a key
	opened time.Time
	chose  bool      // the user has moved the cursor
	moved  time.Time // when modelbaton last moved it
}

// remake reads the limits again. Items keep their places. The cursor goes to the
// best choice until the user moves it.
func (m *menu) remake() {
	old := m.items
	m.items = m.make()
	if m.reason != nil {
		m.head = m.reason()
	}
	place := func(i item) int {
		if n := slices.IndexFunc(old, func(o item) bool { return o.label == i.label }); n >= 0 {
			return n
		}
		return len(old)
	}
	slices.SortStableFunc(m.items, func(a, b item) int { return place(a) - place(b) })
	if best := m.first(m.items); !m.chose && best != m.sel {
		m.sel, m.moved = best, time.Now()
	}
}

// firstReady is the first item that can be used now.
func firstReady(items []item) int {
	best := -1
	for i, it := range items {
		if it.off {
			continue
		}
		if !it.spent {
			return i
		}
		if best < 0 {
			best = i
		}
	}
	return max(best, 0)
}

func (m *menu) move(by int) {
	m.chose = true
	for i := m.sel + by; i >= 0 && i < len(m.items); i += by {
		if !m.items[i].off {
			m.sel = i
			return
		}
	}
}

func (m *menu) open(title string, lines []string) { m.page, m.lines, m.top = title, lines, 0 }

// key handles one key. It reports whether to draw the menu again.
func (m *menu) key(k rune, h *Host) bool {
	if m.page != "" {
		switch k {
		case keyUp, 'k':
			m.top--
		case keyDown, 'j':
			m.top++
		case ' ':
			m.top += max(1, m.view-2)
		case keyEsc, 'q', '?', 'p', keyEnter:
			m.page = ""
		}
		return true
	}
	var it *item
	if m.sel < len(m.items) && !m.items[m.sel].off {
		it = &m.items[m.sel]
	}
	switch {
	case k == keyEsc || k == 'q':
		m.esc()
		return false
	case k == keyUp || k == 'k':
		m.move(-1)
	case k == keyDown || k == 'j' || k == '\t':
		m.move(1)
	case k == '?':
		m.open("Help", helpText())
	case it == nil:
	case k == 'r' && it.review:
		m.review, m.chose = !m.review, true
	case k == 'p' && it.text != nil:
		m.chose = true
		m.open("What "+it.tool.Name+" will get", []string{"Preparing…"})
		text, review := it.text, m.review && it.review
		go func() {
			body := text(review)
			h.later <- func() {
				if h.menu == m && m.page != "" {
					if body == "" {
						body = "Nothing yet: there is no conversation to hand over."
					}
					m.lines = strings.Split(body, "\n")
					h.draw()
				}
			}
		}()
	case k == keyEnter:
		if time.Since(m.moved) < 400*time.Millisecond {
			return false // aimed at the item that was under the cursor before
		}
		it.pick(m.review && it.review)
		return false
	}
	return true
}

// card lays the menu out for a terminal of this size. Details give way first
// when there is little room.
func (m *menu) card(cols, rows int, where string) (out []string) {
	w := min(cols, 80)
	for tight := 0; tight < 3; tight++ {
		out = append(frame(m.body(w-4, rows-5, tight), w, where), m.footer(w, tight)...)
		if len(out) <= rows {
			return out
		}
	}
	return out[:max(rows, 0)]
}

func (m *menu) body(w, rows, tight int) (out []string) {
	if m.page != "" {
		out = append(out, "", paint(bold, m.page), "")
		var lines []string
		for _, l := range m.lines {
			if strings.Contains(l, "\x1b") {
				lines = append(lines, l) // modelbaton's own, already short
			} else {
				lines = append(lines, wrap(l, w)...)
			}
		}
		m.view = max(3, rows-len(out)-1)
		m.top = max(0, min(m.top, len(lines)-m.view))
		out = append(out, lines[m.top:min(len(lines), m.top+m.view)]...)
		if more := len(lines) - m.top - m.view; more > 0 {
			return append(out, paint(faint, fmt.Sprintf("↓ %d more lines", more)))
		}
		return append(out, "")
	}
	gap := func() {
		if tight == 0 {
			out = append(out, "")
		}
	}
	gap()
	for _, l := range wrap(m.head, w) {
		out = append(out, paint(bold, l))
	}
	if tight < 2 {
		for _, n := range m.notes {
			out = append(out, wrapStyled(n, w)...)
		}
	}
	gap()
	if m.ask != "" {
		out = append(out, paint(faint, m.ask))
		gap()
	}
	for i, it := range m.items {
		here := i == m.sel && !it.off
		mark, label := "  ", it.label
		if here {
			mark, label = paint(it.tool.Colour, "❯ "), paint(bold, label)
		} else if it.off {
			label = paint(faint, label)
		}
		badge := it.badge.text
		if room := w - 5 - width(it.label); width(badge) > room { // the name matters more
			if badge, _, _ = strings.Cut(badge, " · "); width(badge) > room {
				badge = ""
			}
		}
		badge = paint(it.badge.style, badge)
		out = append(out, fit(mark+it.tool.dot()+" "+label, w-width(badge)-1)+" "+badge)
		if tight == 0 || tight == 1 && here {
			for _, l := range it.lines {
				out = append(out, "    "+l)
			}
		}
		if it.review && here {
			box := "[ ]"
			if m.review {
				box = paint(green, "[x]")
			}
			out = append(out, "    "+box+" Have it review the changes first "+paint(faint, "(r)"))
		}
		gap()
	}
	return out
}

func (m *menu) footer(w, tight int) (out []string) {
	keys := [][2]string{{"↑↓", "choose"}, {"enter", m.verb}, {"p", "read the handoff"}, {"?", "help"}, {"esc", m.leave}}
	switch {
	case m.page != "":
		keys = [][2]string{{"↑↓", "scroll"}, {"esc", "back"}}
	case !slices.ContainsFunc(m.items, func(i item) bool { return i.text != nil }):
		keys = slices.Delete(keys, 2, 3)
	}
	line := ""
	for {
		line = " "
		for _, k := range keys {
			line += " " + k[0] + " " + paint(faint, k[1]) + "  "
		}
		if line = strings.TrimRight(line, " "); width(line) <= w || len(keys) < 4 {
			break
		}
		keys = slices.Delete(keys, len(keys)-2, len(keys)-1) // help first, then the handoff
	}
	out = append(out, fit(line, w))
	if m.foot != "" && m.page == "" && tight == 0 {
		out = append(out, "  "+paint(faint, clip(m.foot, w-4)))
	}
	return out
}

// wrapStyled wraps a line that may have a styled start, such as a number.
func wrapStyled(s string, w int) []string {
	if width(s) <= w {
		return []string{s}
	}
	if !strings.Contains(s, "\x1b") {
		return wrap(s, w)
	}
	i := strings.LastIndex(s, "\x1b[0m") + 4
	head := s[:i]
	pad := width(head) + 1
	var out []string
	for n, l := range wrap(strings.TrimSpace(s[i:]), w-pad) {
		if n == 0 {
			out = append(out, head+" "+l)
		} else {
			out = append(out, strings.Repeat(" ", pad)+l)
		}
	}
	return out
}

// frame puts a border around lines. The folder goes at the top right.
func frame(lines []string, w int, where string) []string {
	edge := func(s string) string { return paint(faint, s) }
	if room := w - len(app) - 9; width(where) > room {
		where = "…" + string([]rune(where)[max(0, len([]rune(where))-max(room-1, 0)):])
	}
	rule := strings.Repeat("─", max(0, w-width(app)-width(where)-8))
	out := []string{edge("╭─ ") + paint(bold, app) + edge(" "+rule+" "+where+" ─╮")}
	for _, l := range lines {
		out = append(out, edge("│ ")+fit(l, w-4)+edge(" │"))
	}
	return append(out, edge("╰"+strings.Repeat("─", max(0, w-2))+"╯"))
}

// lines draws a tool's limits, one line for each set of models. When there is
// little room the gauges get shorter, so that the numbers stay.
func (u Usage) lines(now int64, room int) (out []string) {
	groups := u.groups(now)
	for _, w := range u.live(now) { // a limit on one model matters once it is close
		if !slices.Contains(groups, w.Group) && w.Used >= nearAt {
			groups = append(groups, w.Group)
		}
	}
	// What stands after each gauge, and how wide that column is.
	column := map[string]int{}
	after := func(w Window) string {
		switch {
		case w.Used < fullAt:
			return fmt.Sprintf(" %3.0f%%", w.Used)
		case len(groups) > 1 && w.ResetsAt > 0 && room >= 50: // each set has its own time
			return " until " + clock(w.ResetsAt)
		}
		return " full"
	}
	for _, g := range groups {
		for _, w := range u.of(g, now) {
			column[w.Name] = max(column[w.Name], len(after(w)))
		}
	}
	for size := 10; size >= 3; size-- {
		out = nil
		widest := 0
		for _, g := range groups {
			var l []span
			if len(groups) > 1 {
				l = append(l, span{faint, fit(oneLine(g, 14), 16)})
			}
			for i, w := range u.of(g, now) {
				if i > 0 {
					l = append(l, span{"", "   "})
				}
				l = append(l, span{faint, w.Name + " "})
				l = append(l, gauge(w.Used, size)...)
				l = append(l, span{level(w.Used, ""), fmt.Sprintf("%-*s", column[w.Name], after(w))})
			}
			out = append(out, paintAll(l))
			widest = max(widest, width(out[len(out)-1]))
		}
		if widest <= room {
			break
		}
	}
	if len(out) > 0 && now-u.Updated > 1800 {
		out[len(out)-1] += paint(faint, "   "+ago(time.Unix(u.Updated, 0)))
	}
	return out
}

func helpText() []string {
	key, _ := hotkey()
	row := func(k, what string) string { return "  " + fit(k, 24) + paint(faint, what) }
	title := func(s string) string { return paint(bold, s) }
	return []string{
		title("While you work"),
		row(key.Name, "limits of all your tools, and where to go next"),
		row("!"+app+" switch", "the same, typed inside Claude Code"),
		"",
		title("In the menu"),
		row("↑ ↓ and enter", "choose"),
		row("p", "read the handoff before it is sent"),
		row("r", "have the tool you return to review the changes"),
		row("esc", "go back to where you were"),
		"",
		title("Commands"),
		row(app, "limits, a new session, or your last one"),
		row(app+" claude", "open a tool directly; also agy and codex"),
		row(app+" from claude", "carry on a session started without "+app),
		row(app+" brief", "print the handoff for your last session here"),
		"",
		title("The line at the bottom"),
		"  " + paintAll(gauge(42, 10)) + " 42%          " + paint(faint, "used so far: yellow from 70%, red from 90%"),
		row("~40 min left", "at the pace of the last hour"),
		"",
		paint(faint, "Limits come from the tools themselves. A handoff goes only"),
		paint(faint, "to the tool you choose, and only when you choose it."),
	}
}
