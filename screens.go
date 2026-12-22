package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"time"
)

func (h *Host) show(m *menu) {
	m.opened = time.Now()
	m.items = m.make()
	if m.first == nil {
		m.first = firstReady
	}
	m.sel = m.first(m.items)
	h.menu = m
	h.refresh(time.Minute)
	h.draw()
}

func (h *Host) draw() {
	cols, rows := h.size()
	h.cover(h.menu.card(cols, rows, h.where()))
}

// freshen puts what has changed since into an open menu: new numbers, or a
// limit that has reset.
func (h *Host) freshen() {
	if h.menu == nil || h.menu.page != "" {
		return
	}
	h.menu.remake()
	cols, rows := h.size()
	if card := h.menu.card(cols, rows, h.where()); !slices.Equal(card, h.shown) {
		h.cover(card)
	}
}

// entry is the menu line for a tool: whether it can be used, and its limits.
func (h *Host) entry(t *Tool, label string) item {
	it := item{tool: t, label: label}
	now := time.Now().Unix()
	if t.path() == "" {
		it.off, it.badge = true, span{faint, "not installed"}
		it.lines = []string{paint(faint, "to add it: "+t.Install)}
		return it
	}
	u := h.usage(t)
	cols, _ := h.size()
	it.lines = u.lines(now, min(cols, 80)-8)
	s := stand(h.run, t, u, now)
	switch {
	case h.signedOut[t]:
		it.badge, it.lines = span{yellow, "sign in first"}, []string{paint(faint, "its own sign-in opens when you choose it")}
	case s.state == spentState:
		it.spent, it.badge = true, span{red, "used up" + back(s.until)}
	case s.state == backState:
		it.badge = span{green, "back again"}
	case len(it.lines) == 0 && h.asking[t]:
		it.badge = span{faint, "checking…"}
	default:
		it.badge = span{green, "ready"}
		if u.Active != "" && u.fullUntil(u.Active, now) > 0 {
			it.badge = span{yellow, "change its model"}
			it.lines = append(it.lines, paint(faint, "its current model has run out: type /model there"))
		}
	}
	return it
}

func back(until int64) string {
	if until == 0 {
		return ""
	}
	return " · back " + clock(until)
}

// mostRoom marks the tool with the most room, when there is a choice.
func mostRoom(items []item) []item {
	now := time.Now().Unix()
	best, least, known := -1, 0.0, 0
	for i, it := range items {
		if it.badge.text != "ready" {
			continue
		}
		if used, ok := loadUsage(it.tool).room(now); ok {
			if known++; best < 0 || used < least {
				best, least = i, used
			}
		}
	}
	if known > 1 {
		items[best].badge.text = "ready · most room"
	}
	return items
}

// recent is the newest session in this folder, in any tool, with or without
// modelbaton.
type recent struct {
	tool    *Tool
	ref     SessionRef
	title   string
	at      time.Time
	stopped bool // at a limit
}

// findRecent looks in all tools, or only in one, for a session in which
// something was said.
func findRecent(cwd string, only *Tool) *recent {
	var all []*recent
	for _, t := range tools {
		if only != nil && t != only {
			continue
		}
		for _, ref := range t.Latest(cwd) {
			if st, err := os.Stat(ref.Transcript); err == nil {
				all = append(all, &recent{tool: t, ref: ref, at: st.ModTime()})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b *recent) int { return b.at.Compare(a.at) })
	for _, r := range all {
		if r.title = r.tool.titleOf(r.ref.Transcript); r.title == "" {
			continue
		}
		if s, err := r.tool.ReadTail(r.ref.Transcript, period{}); err == nil && !s.Cut.IsZero() {
			u := loadUsage(r.tool)
			r.stopped = s.Refused || u.fullUntil(u.Active, time.Now().Unix()) > 0
		}
		return r
	}
	return nil
}

// titleOf names a session by the tool's title for it or its first request.
func (t *Tool) titleOf(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	s, _ := t.read(io.LimitReader(f, 512<<10), period{})
	if asked := unpack(s.User, true); s.Title == "" && len(asked) > 0 {
		s.Title = asked[0]
	}
	return short(clean(s.Title), 48)
}

// showHome is what the command shows when no tool is named.
func (h *Host) showHome() {
	last := findRecent(h.cwd, nil)
	m := &menu{head: "One tab for all your AI coding tools", leave: "quit", verb: "open", esc: func() { h.quit(0) }}
	if !exists(switchedPath()) {
		m.notes = []string{"",
			paint(bold, "1") + " Work in any of these tools as you do now. Your limits show at the bottom.",
			paint(bold, "2") + " When one runs out, or at any time with " + h.key.Name + ", choose another.",
			paint(bold, "3") + " It gets a handoff with your requests, what was done and what failed, and carries on from there."}
	}
	m.make = func() (items []item) {
		if last != nil {
			what := last.tool.Name + " · " + ago(last.at)
			if last.stopped {
				what += " · stopped at its limit"
			} else if time.Since(last.at) < 2*time.Minute {
				what += " · may still be open in another tab"
			}
			items = append(items, item{tool: last.tool, label: "Continue “" + last.title + "”", lines: []string{paint(faint, what)},
				pick: func(bool) { h.showContinue(last, h.showHome) }})
		}
		var missing, all []item
		for _, t := range tools {
			it := h.entry(t, "New session in "+t.Name)
			it.pick = func(bool) { h.enter(t, false) }
			if it.off {
				missing = append(missing, it)
			} else {
				all = append(all, it)
			}
		}
		return append(append(items, mostRoom(all)...), missing...)
	}
	m.first = func(items []item) int {
		if last != nil && last.stopped && time.Since(last.at) < 24*time.Hour {
			return 0
		}
		used := []string{""}
		readJSON(lastPath(), &used[0])
		if last != nil {
			used = append([]string{last.tool.ID}, used...)
		}
		news := 0
		if last != nil {
			news = 1
		}
		for _, id := range used {
			if i := slices.IndexFunc(items[news:], func(it item) bool { return it.tool.ID == id && !it.off && !it.spent }); i >= 0 {
				return news + i
			}
		}
		return news + firstReady(items[news:])
	}
	h.show(m)
}

// showContinue asks where to go on with an earlier session.
func (h *Host) showContinue(r *recent, esc func()) {
	h.legs = []leg{{tool: r.tool, ref: r.ref, when: period{until: time.Now()}}}
	m := &menu{head: "Continue “" + r.title + "” in", leave: "back", verb: "open"}
	m.esc = func() { h.legs = nil; esc() }
	m.make = func() (items []item) {
		order := append([]*Tool{r.tool}, slices.DeleteFunc(slices.Clone(tools), func(t *Tool) bool { return t == r.tool })...)
		for _, t := range order {
			it := h.entry(t, t.Name)
			it.pick = func(review bool) { h.enter(t, review) }
			if t == r.tool {
				it.lines = append(it.lines, paint(faint, "opens the same session again"))
			} else if !it.off {
				it.lines = append(it.lines, paint(faint, "gets a handoff from "+r.tool.Name))
				it.text = h.preview(t)
			}
			items = append(items, it)
		}
		return items
	}
	h.show(m)
}

// preview writes the handoff that t would get now.
func (h *Host) preview(t *Tool) func(bool) string {
	legs, cwd := h.record(), h.cwd
	return func(review bool) string {
		text, _ := handoff(legs, Snapshot(cwd), t, cwd, review)
		return text
	}
}

// showLimit opens the menu because the tool has refused to go on.
func (h *Host) showLimit() {
	t := h.cur.tool
	h.showSwitch(t.Name + " has reached its limit.")
	h.menu.own = true
	h.menu.reason = func() string {
		// The numbers can arrive a moment after the refusal.
		now, u := time.Now().Unix(), h.usage(t)
		l, _ := refusal(h.run, t, u)
		what, others := "its limit", false
		if u.Active != "" {
			_, all := u.out(now)
			what, others = "the limit for its "+u.Active+" models", !all
		} else if model := u.fullModel(now); model != "" {
			what, others = "its limit for "+model, true
		}
		reason := t.Name + " has reached " + what + "."
		if l.ResetsAt > now {
			reason += " It is back at " + clock(l.ResetsAt) + "."
		}
		if others {
			reason += " Its other models still work: press esc, then type /model."
		}
		return reason
	}
	h.freshen()
}

// showSwitch asks where to go next. reason says why it opened, unless the user
// pressed the key.
func (h *Host) showSwitch(reason string) {
	m := &menu{head: reason, verb: "switch"}
	if h.cur != nil && h.cur.login {
		h.stop()
		h.settle()
	}
	var here *Tool
	if h.running() {
		here = h.cur.tool
		m.leave, m.esc = "stay", h.uncover
		m.foot = "Switching stops what " + here.Name + " is doing right now."
		if reason == "" {
			m.head = "You are in " + here.Name
		}
	} else {
		m.leave, m.esc = "quit", func() { h.quit(0) }
		if reason == "" {
			m.head = "Where next?"
		}
	}
	m.make = func() (items []item) {
		now := time.Now().Unix()
		m.notes = nil
		if here != nil {
			cols, _ := h.size()
			m.notes = loadUsage(here).lines(now, min(cols, 80)-4)
			if h.text != "" && exists(h.waiting()) {
				text := h.text
				items = append(items, item{tool: here, label: "Send " + here.Name + " the handoff again", badge: span{yellow, "it has not arrived"},
					pick: func(bool) { h.uncover(); h.paste(text) }})
			}
		}
		legs := h.record()
		var first []item
		for _, t := range tools {
			if t == here {
				continue
			}
			been := lastLeg(legs, t) >= 0
			label := "Continue in " + t.Name
			if been {
				label = "Return to " + t.Name
			}
			it := h.entry(t, label)
			it.pick = func(review bool) { h.enter(t, review) }
			if !it.off {
				it.text, it.review = h.preview(t), been && len(legs) > 1
			}
			first = append(first, it)
		}
		slices.SortStableFunc(first, func(a, b item) int { return rank(a) - rank(b) })
		items = append(items, mostRoom(first)...)
		if !slices.ContainsFunc(items, func(i item) bool { return !i.off && !i.spent }) {
			m.notes = append(m.notes, "", paint(yellow, "None of your other tools can take over right now."))
		}
		return items
	}
	h.show(m)
}

func rank(it item) int {
	switch {
	case it.off:
		return 2
	case it.spent:
		return 1
	}
	return 0
}

// paste types a handoff into the tool that is open and sends it.
func (h *Host) paste(text string) {
	c := h.cur
	c.write([]byte(pasteStart + text + pasteEnd))
	time.AfterFunc(400*time.Millisecond, func() { c.write([]byte("\r")) })
	c.started = time.Now()
	os.Remove(h.waiting())
}

// progress is the card shown while one tool closes and the next one opens.
func progress(title string, done []string, doing string, t *Tool, cols, rows int, where string) []string {
	lines := []string{"", paint(bold, title), ""}
	for _, d := range done {
		lines = append(lines, paint(green, "✓")+" "+d)
	}
	lines = append(lines, t.dot()+" "+doing+"…", "")
	if out := frame(lines, min(cols, 80), where); len(out) <= rows {
		return out
	}
	return []string{fmt.Sprintf("%s: %s…", app, doing)}
}
