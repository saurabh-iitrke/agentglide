package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

const needsYou, isDone, isBack, isWorking, isOpen, atLimit = "needs you", "is done", "is back", "is working", "is open", "has reached its limit"

// how says how an open tool is doing.
func (c *child) how() string {
	switch {
	case c.steady == "blocked" || c.mail.typed || c.mail.text != "" && !c.mail.due && c.steady != "working" && time.Since(c.mail.sent) > 15*time.Second:
		return needsYou // or something keeps it from taking its message, such as a question at the start
	case c.refused != nil:
		return atLimit
	case c.steady == "working" || c.mail.text != "":
		return isWorking
	case c.news:
		return isDone
	case c.back:
		return isBack
	}
	return isOpen
}

// other is the open tool that the menu key jumps to: one that needs the user, or
// is done, before the one they come from. Of two that are done it is the last.
func (h *Host) other() (best *child) {
	urgent := []string{needsYou, atLimit, isDone, isBack, isWorking, isOpen}
	for _, c := range h.kids {
		if c == h.front || c.login || c.then != nil {
			continue
		}
		if best == nil {
			best = c
			continue
		}
		how, was := c.how(), best.how()
		later := c.visited > best.visited
		if how == needsYou || how == isDone {
			later = c.changed.After(best.changed)
		}
		if a, b := slices.Index(urgent, how), slices.Index(urgent, was); a < b || a == b && later {
			best = c
		}
	}
	return best
}

// from is whether the user was in c before they came here.
func (h *Host) from(c *child) bool { return c.visited > 0 && c == h.latest() }

func (h *Host) returned() *Tool {
	for _, t := range tools {
		if h.back[t] {
			return t
		}
	}
	return nil
}

// foot is agentglide's line at the bottom: what is left here, how another tool is
// doing, and the key to press.
func (h *Host) foot() []span {
	c := h.front
	if c == nil {
		return nil
	}
	name, usage, beside := []span{{bold, app}}, []span(nil), []span(nil)
	key, does := h.key.Name, " menu"
	if c.login {
		beside, does = []span{{c.tool.Colour, "●"}, {faint, " " + c.tool.Name + " asks you to sign in"}}, " to go back"
	} else {
		if left, ok := h.usage(c.tool).left(time.Now().Unix()); c.refused != nil || h.standing(c.tool).state == spentState {
			usage = []span{{yellow, "limit reached"}}
		} else if ok {
			usage = []span{{level(left, ""), fmt.Sprintf("%.0f%% usage left", left)}}
		}
		if o := h.other(); c.mail.typed {
			beside = []span{{yellow, "press enter to send the message"}}
		} else if c.back && (o == nil || o.how() != needsYou) {
			beside = []span{{c.tool.Colour, "●"}, {yellow, " " + c.tool.Name + " " + isBack}}
		} else if o != nil {
			how := o.how()
			beside = []span{{o.tool.Colour, "●"}, {pick(how == isWorking || how == isOpen, faint, yellow), " " + o.tool.Name + " " + how}}
			if how != isWorking {
				key = h.key.Twice
				does = map[string]string{needsYou: " to answer", isDone: " to look", atLimit: " to look", isBack: " to go on"}[how]
				if how == isOpen {
					does = pick(h.from(o), " to go back", " to go there")
				}
			}
		} else if t := h.returned(); t != nil {
			beside = []span{{t.Colour, "●"}, {yellow, " " + t.Name + " " + isBack}}
		}
	}
	if time.Now().Before(h.until) {
		beside = h.notice
	}
	keys := []span{{bold, key}, {faint, does}}
	for {
		line := []span{{"", "  "}}
		for i, part := range [][]span{name, usage, beside, keys} {
			if len(part) == 0 {
				continue
			}
			if len(line) > 1 {
				line = append(line, pick(i == 1, span{"", "  "}, span{faint, "  │  "}))
			}
			line = append(line, part...)
		}
		switch {
		case wide(line) < h.tty.cols:
			return line
		case name != nil:
			name = nil
		case usage != nil && beside != nil:
			usage = nil
		case len(keys) > 1:
			keys = keys[:1]
		case beside != nil:
			beside = nil
		default:
			return nil
		}
	}
}

func (h *Host) line() string { return paintAll(h.foot()) }

// remains shows how much of its limits a tool has left, or why it cannot be used.
func (h *Host) remains(t *Tool, word string) (bar []span, text string, usable bool) {
	now := time.Now().Unix()
	if t.path() == "" {
		return nil, "not installed", false
	}
	if h.signedOut[t] {
		return nil, "sign in first", true
	}
	if s := h.standing(t); s.state == spentState {
		return nil, pick(s.until > 0, "back "+at(s.until), "limit reached"), false
	}
	left, ok := h.usage(t).left(now)
	if !ok {
		return nil, pick(h.asking[t], "checking…", ""), true
	}
	return gauge(left, 10), fmt.Sprintf("%6.0f%%%s", left, word), true
}

// toolRow is a tool as an answer on a card.
func (h *Host) toolRow(t *Tool, label, word string) row {
	r := row{mark: "●", tone: t.Colour, label: label}
	r.gauge, r.right, r.ready = h.remains(t, word)
	r.soft = r.gauge == nil
	if t.path() != "" && !h.signedOut[t] {
		if r.note = h.with(t); len(loadOffer(t).Models) > 0 {
			r.tool = t
		}
	}
	return r
}

// menu asks which tool to go to.
func (h *Host) menu() {
	f := h.front
	if f != nil && f.login {
		h.stop(f, func() { f.signed(true) })
		return
	}
	h.refresh(time.Minute)
	c := &card{title: "Choose a tool", corner: "usage left", esc: "close", close: h.away, jump: true}
	c.rows = func() (out []row) {
		if f != nil && f.mail.text != "" && !f.mail.due && !f.mail.typed && f.how() == needsYou {
			m := f.mail
			out = append(out, row{mark: "●", tone: f.tool.Colour, label: "Send " + f.tool.Name + " your work again", note: "it has not arrived", hot: true,
				pick: func() { h.shut(); h.post(f, m) }})
		}
		for _, t := range tools {
			r := h.toolRow(t, t.Name, "")
			if k := h.kid(t); k != nil && k == h.front {
				r.note = "you are here"
			} else if k != nil {
				r.note = k.how()
				r.hot = r.note != isOpen && r.note != isWorking
			} else if h.back[t] {
				r.note, r.hot = isBack, true
			}
			r.pick = func() { h.choose(t) }
			out = append(out, r)
		}
		return append(out, row{gap: true, label: "Settings", pick: func() { h.settings(h.menu) }})
	}
	c.first = func(list []row) int {
		want := ""
		if o := h.other(); o != nil {
			want = o.tool.Name
		} else if t := h.returned(); t != nil {
			want = t.Name
		} else {
			for _, t := range slices.Backward(tools) {
				if _, _, usable := h.remains(t, ""); usable && (f == nil || t != f.tool) {
					want = t.Name
				}
			}
		}
		return max(0, slices.IndexFunc(list, func(r row) bool { return r.label == want }))
	}
	h.open(c)
}

// choose goes to a tool, or asks first what it should do there.
func (h *Host) choose(t *Tool) {
	f, k := h.front, h.kid(t)
	switch {
	case f != nil && k == f:
		h.shut()
	case f == nil:
		h.begins(t)
	case k != nil && h.answer(f):
		h.goBack(k)
	case k != nil && (k.how() != isOpen || f.kind != "" && k.kind == ""): // from a helper back to the work
		h.visit(k)
	case t.path() == "":
		h.ready(t, nil)
	case k == nil && len(h.record(f)) == 0 && len(h.besides(t)) == 0:
		h.begins(t)
	default:
		h.what(t)
	}
}

// begins opens a tool for new work.
func (h *Host) begins(t *Tool) {
	h.ready(t, func() {
		c, err := h.start(t, launch{})
		if err != nil {
			h.failed(t, err.Error())
			return
		}
		h.visit(c)
	})
}

// what asks what another tool should do.
func (h *Host) what(t *Tool) {
	f := h.front
	me := f.tool.Name
	c := &card{esc: "back", close: h.menu}
	carryOn := row{label: "Continue my work", note: "it takes over from " + me, pick: func() { h.takeOver(t, nil) }, text: func() func() string {
		legs, isOpen, others := h.record(f), h.kid(t) != nil, h.others(t)
		return func() string {
			m, _ := handOver(legs, Snapshot(h.cwd), t, h.cwd, isOpen, others)
			return m.whole()
		}
	}}
	check := row{label: "Check my changes", note: "it looks for mistakes, you stay here", pick: func() { h.check(t) }, text: func() func() string {
		legs, bases := h.changes(f, t)
		return func() string {
			m, why := checkRequest(legs, bases, h.cwd, h.began)
			return pick(why != "", why, m.whole())
		}
	}}
	some := len(h.record(f)) > 0 // or there is nothing to go on with
	if f.draft && some {
		c.sub = []string{"Text that you have not sent in " + me + " is lost if " + t.Name + " continues."}
	}
	c.rows = func() []row {
		list := []row{carryOn, check, {label: "Do another task", note: "it opens, you tell it what to do", pick: func() { h.task(t) }}}
		c.title = "What should " + t.Name + " do?"
		if k := h.kid(t); k != nil {
			c.title = t.Name + " is open"
			list = []row{{label: "Go there", note: "you tell it what to do", pick: func() { h.visit(k) }}, check, carryOn}
		}
		if !some {
			list = []row{pick(h.kid(t) == nil, list[2], list[0]), check}
		}
		if len(loadOffer(t).Models) > 0 {
			with := h.with(t)
			with = pick(with == "", "as set in "+t.Name, with+pick(strings.Contains(with, " · "), " effort", ""))
			list = append(list, row{gap: true, label: "Model", note: with, pick: func() { c.sel = 0; h.models(c, t) }})
		}
		return list
	}
	h.open(c)
}

// whole is a message together with the file that it names.
func (m mail) whole() string {
	b, _ := os.ReadFile(m.file)
	return strings.TrimSpace(m.text + "\n\n" + strings.Repeat("─", 30) + "\n\n" + string(b))
}

// goBack asks whether the other tool should learn what this one has done.
func (h *Host) goBack(to *child) {
	f := h.front
	me, there, again := f.tool.Name, to.tool.Name, h.from(to)
	h.open(&card{title: pick(again, "Go back to ", "Go to ") + there, esc: "back", close: h.menu, rows: func() []row {
		return []row{
			{label: "Bring " + me + "'s answer", note: there + " goes on from it", pick: func() { h.bring(to) }},
			{label: pick(again, "Just go back", "Just go there"), note: there + " is not told", pick: func() { h.visit(to) }},
		}
	}})
}

// carriers are the tools that could go on with some work, the best first.
func (h *Host) carriers(not *Tool, legs []leg) (out []row) {
	type choice struct {
		row
		rank int
		left float64
	}
	var all []choice
	for _, t := range tools {
		if t == not {
			continue
		}
		r := h.toolRow(t, "Continue in "+t.Name, " left")
		r.pick = func() { h.takeOver(t, legs) }
		left, _ := h.usage(t).left(time.Now().Unix())
		rank := 0
		switch {
		case t.path() == "":
			rank = 3
		case h.standing(t).state == spentState:
			rank = 2
		case h.signedOut[t]:
			rank = 1
		}
		all = append(all, choice{r, rank, left})
	}
	slices.SortStableFunc(all, func(a, b choice) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return int(b.left) - int(a.left)
	})
	for _, c := range all {
		if c.rank < 3 || all[0].rank == 3 { // one that is not installed only when there is no other
			out = append(out, c.row)
		}
	}
	return out
}

func firstUsable(list []row) int {
	return max(0, slices.IndexFunc(list, func(r row) bool { return r.ready }))
}

// limit opens by itself when the tool in view has reached its limit.
func (h *Host) limit(k *child) {
	t := k.tool
	h.refresh(0) // it may be the limit of a single model, which only this tells
	c := &card{esc: "close", close: h.shut, own: true, first: firstUsable, over: func() bool { return k.refused == nil }}
	c.rows = func() []row {
		// The numbers can arrive a moment after the refusal.
		now, u := time.Now().Unix(), h.usage(t)
		l, _ := refusal(h.run, t, u)
		c.title, c.sub = t.Name+" has reached its limit", []string{"Nothing is lost."}
		if k.draft {
			c.sub[0] = "Only text that you have not sent is lost if another tool continues."
		}
		if l.ResetsAt > now {
			c.sub[0] = "It is back " + at(l.ResetsAt) + ". " + c.sub[0]
		}
		others := u.fullModel(now)
		if _, all := u.out(now); u.Active != "" && !all {
			others = u.Active
		}
		if others != "" {
			c.title += " for " + others
		}
		when := pick(h.set.Tell || k.draft && t != claude, "tells you", "goes on by itself")
		if l.ResetsAt > now {
			when += " " + at(l.ResetsAt)
		}
		list := h.carriers(t, nil)
		if others != "" && len(loadOffer(t).Models) > 1 {
			list = slices.Insert(list, 0, row{mark: "●", tone: t.Colour, label: "Stay in " + t.Name, note: "with another model", ready: true, pick: func() { h.models(c, t) }})
		}
		return append(list, row{mark: "◷", tone: yellow, label: "Wait for " + t.Name, right: when, soft: true, pick: h.shut})
	}
	h.open(c)
	if h.set.Sound {
		h.tty.add("\a")
	}
}

// where asks in which tool to go on with work that is not open.
func (h *Host) where(title, sub string, legs []leg, close func()) {
	h.refresh(time.Minute)
	h.open(&card{title: title, sub: []string{sub}, esc: "back", close: close, first: firstUsable, rows: func() []row {
		return h.carriers(nil, slices.Clone(legs))
	}})
}

// settings shows the user's choices. back shows what was there before.
func (h *Host) settings(back func()) {
	c := &card{title: "Settings", enter: "change", esc: "back", close: back}
	c.rows = func() []row {
		list := h.set.rows()
		for i, r := range list {
			list[i].pick = func() {
				r.pick()
				h.key, _ = h.set.hotkey()
				c.chose = true
				c.remake()
			}
		}
		return list
	}
	h.open(c)
}

// welcome shows the menu key once, and lets the user try it. Not every terminal
// passes it on, so any other one can be chosen here.
func (h *Host) welcome(then func()) {
	c := &card{title: "Welcome. All your coding tools in one tab.", esc: "skip"}
	leave := func() {
		h.set.Greeted = true
		h.set.save()
		h.card = nil
		then()
	}
	c.close = leave
	body := func(first, second string) {
		c.body = []string{
			strong(fit(h.key.Name, 24)) + "opens the menu",
			strong(fit(h.key.Twice, 24)) + "jumps to your other tool",
			"", "\x02" + strong(first), "\x02" + second, ""}
	}
	last := strings.TrimPrefix(h.key.Name, "ctrl + ")
	body("Try it now: hold ctrl and press "+last+".", "To jump, keep holding ctrl and press "+last+" twice.")
	c.body = append(c.body, soft("Nothing happens? Hold ctrl and press "+pick(h.key.Name == otherKey, "space", "]")+" or another key."),
		soft(app+" then uses that one."))
	c.raw = func(b []byte) bool {
		k, ok := anyCtrl(b[:min(len(b), pick(b[0] == 0, 1, len(b)))])
		if !ok {
			return false
		}
		if k.Name != h.key.Name {
			h.set.Key, h.key = k.Name, k
		}
		body("✓ It works.", "This key opens the menu from now on.")
		c.body = append(c.body, "", "") // the card stays as large as it was
		c.raw = func([]byte) bool { return true }
		h.draw()
		h.after(1100*time.Millisecond, func() {
			if h.card == c {
				leave()
			}
		})
		return true
	}
	h.open(c)
}

// home is what the command shows when no tool is named.
func (h *Host) home() {
	h.refresh(time.Minute)
	past := earlier(h.cwd, nil, 2)
	c := &card{title: tilde(h.cwd), esc: "quit", close: func() { h.quit(0) }}
	c.rows = func() (out []row) {
		if len(past) > 0 {
			p := past[0]
			out = append(out, row{mark: "●", tone: p.tool.Colour, label: "Continue “" + p.title + "”", right: ago(p.at), soft: true, pick: func() { h.resume(p) }})
		}
		for i, t := range tools {
			r := h.toolRow(t, t.Name, "")
			if i == 0 {
				r.head, r.corner = "Start something new", "usage left"
			}
			r.pick = func() { h.begins(t) }
			out = append(out, r)
		}
		if len(past) > 1 {
			out = append(out, row{gap: true, label: "Older sessions", pick: h.older})
		}
		return append(out, row{gap: len(past) < 2, label: "Settings", pick: func() { h.settings(h.home) }})
	}
	c.first = func(list []row) int {
		if len(past) > 0 {
			return 0
		}
		used := ""
		readJSON(lastPath(), &used)
		for i, t := range tools {
			if _, _, usable := h.remains(t, ""); t.ID == used && usable {
				return i
			}
		}
		return firstUsable(list)
	}
	h.open(c)
}

func (h *Host) older() {
	past := earlier(h.cwd, nil, 13)
	h.open(&card{title: "Older sessions", corner: tilde(h.cwd), esc: "back", close: h.home, rows: func() (out []row) {
		for _, p := range past[min(1, len(past)):] {
			out = append(out, row{mark: "●", tone: p.tool.Colour, label: p.title, right: ago(p.at), soft: true, pick: func() { h.resume(p) }})
		}
		return out
	}})
}

// resume opens an earlier session again. When its tool has reached its limit,
// the user can go on with it in another one.
func (h *Host) resume(p *recent) {
	t := p.tool
	legs := []leg{{tool: t, ref: p.ref, when: period{until: time.Now()}}}
	if s := h.standing(t); s.state == spentState {
		h.where(t.Name+" has reached its limit", pick(s.until > 0, "It is back "+at(s.until)+". ", "")+"Nothing is lost.", legs, h.home)
		return
	}
	h.ready(t, func() {
		c, err := h.start(t, launch{resume: p.ref.ID})
		if err != nil {
			h.failed(t, err.Error())
			return
		}
		h.visit(c)
	})
}

// recent is an earlier session in this folder, in any tool, with or without
// agentglide.
type recent struct {
	tool  *Tool
	ref   SessionRef
	title string
	at    time.Time
}

// earlier finds the newest sessions in which something was said, in all tools or
// only in one.
func earlier(cwd string, only *Tool, most int) (out []*recent) {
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
		if r.title = r.tool.titleOf(r.ref.Transcript); r.title != "" {
			if out = append(out, r); len(out) == most {
				break
			}
		}
	}
	return out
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
	return short(Redact(clean(s.Title)), 48)
}
