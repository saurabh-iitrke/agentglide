package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"
)

const needsYou, isDone, isBack, isWorking, isOpen, isPaused, atLimit = "needs you", "is done", "is back", "is working", "is open", "is paused", "has reached its limit"

// how says how an open tool is doing.
func (c *child) how() string {
	switch {
	case c.paused:
		return pick(c.back, isBack, isPaused)
	case c.steady == "blocked" || c.puzzled || c.mail.typed || c.mail.text != "" && !c.mail.due && c.steady != "working" && time.Since(c.mail.sent) > 15*time.Second:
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
	urgent := []string{needsYou, atLimit, isDone, isBack, isWorking, isOpen, isPaused}
	for _, c := range h.kids {
		if c == h.front || c.login || c.then != nil {
			continue
		}
		if best == nil {
			best = c
			continue
		}
		how, was := c.how(), best.how()
		later := best.errand != nil && c.errand == nil || c.visited > best.visited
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

// beside says in the line at the bottom how the other tools are doing, the one that
// matters most first. The first way to say it tells the most, the last one the least.
func (h *Host) beside(first *child, how string) (ways [][]span) {
	say := func(c *child, long bool) []span {
		how := c.how()
		if c == first && how == isPaused {
			how = h.pausedHow(first)
		}
		text := " " + c.tool.Name + " " + how
		if how == isWorking && c.piece != nil {
			if h.wish.has(c) {
				text = " " + c.tool.Name + " is on your prompt"
			} else if c.errand != nil { // it can be the same tool as the one in front
				text = " " + c.tool.Name + pick(long && c.piece.What != "", ": "+short(c.piece.What, 26), " helps")
			}
			text += " " + stopwatch(c.piece.took())
		}
		if how == isDone && h.wish.has(c) && h.wish.waits() {
			text = " " + h.wish.says()
		}
		quiet := how == isWorking || how == isOpen || strings.HasPrefix(how, isPaused) || strings.HasPrefix(how, "goes on")
		return []span{{c.tool.Colour, "●"}, {pick(quiet, faint, yellow), text}}
	}
	// The others only when they do something, or need something.
	var more []*child
	for _, c := range h.kids {
		if how := c.how(); c != first && c != h.front && !c.login && c.then == nil && how != isOpen && how != isPaused {
			more = append(more, c)
		}
	}
	for _, long := range []bool{true, false} {
		way := say(first, long)
		for _, c := range more {
			way = append(append(way, span{"", "   "}), say(c, long)...)
		}
		ways = append(ways, way)
	}
	if len(more) > 0 {
		ways = append(ways, append(say(first, false), span{faint, fmt.Sprintf("   and %d more", len(more))}))
	}
	return ways
}

// pausedHow is how a paused tool that has the user's work in another one is doing.
func (h *Host) pausedHow(o *child) string {
	if c := h.front; c != nil && o == h.owed(c) && (c.finished || c.steady == "working") {
		return "goes on " + h.whenBack(o.tool)
	}
	return isPaused
}

// stopwatch is a time that is running.
func stopwatch(d time.Duration) string {
	if d >= time.Hour {
		return fmt.Sprintf("%d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

// foot is agentglide's line at the bottom: what is left here, how the other tools are
// doing, and the key to press.
func (h *Host) foot() []span {
	c := h.front
	if c == nil {
		return nil
	}
	name, usage, sides := h.tty.glide(app), []span(nil), [][]span(nil)
	if h.set.Auto {
		name = append(name, span{faint, " auto"})
	}
	one := func(s ...span) { sides = [][]span{s} }
	key, does := h.key.Name, " menu"
	if c.login {
		one(span{c.tool.Colour, "●"}, span{faint, " " + c.tool.Name + " asks you to sign in"})
		does = " to go back"
	} else {
		if left, ok := h.usage(c.tool).left(time.Now().Unix()); c.paused {
			usage = []span{{yellow, "paused"}}
		} else if c.refused != nil || h.standing(c.tool).state == spentState {
			usage = []span{{yellow, "limit reached"}}
		} else if ok {
			usage = []span{{level(left, "", yellow, red), fmt.Sprintf("%.0f%% usage left", left)}}
			if end := h.emptyAt(c.tool); end > 0 {
				usage = append(usage, span{yellow, ", until about " + time.Unix(end, 0).Format("15:04")})
			}
		}
		if o := h.other(); c.mail.typed {
			one(span{yellow, "press enter to send the message"})
		} else if c.back && (o == nil || o.how() != needsYou) {
			one(span{c.tool.Colour, "●"}, span{yellow, " " + c.tool.Name + " " + isBack})
		} else if h.pending(o) {
			one(span{yellow, h.wish.says()})
			key, does = h.key.Twice, " to look"
		} else if o != nil {
			how := o.how()
			sides = h.beside(o, how)
			if how != isWorking {
				key = h.key.Twice
				does = map[string]string{needsYou: " to answer", isDone: " to look", atLimit: " to look", isBack: " to go on"}[how]
				if how == isOpen || how == isPaused {
					does = pick(h.from(o), " to go back", " to go there")
				}
			}
		} else if t := h.returned(); t != nil {
			one(span{t.Colour, "●"}, span{yellow, " " + t.Name + " " + isBack})
		}
	}
	if o := h.other(); h.clearer(c) != nil && (o == nil || slices.Contains([]string{isWorking, isOpen, isPaused}, o.how())) {
		key, does = h.key.Name, " improve this prompt"
	}
	if o := h.other(); time.Now().Before(h.until) && (o == nil || o.how() != needsYou) {
		sides = append([][]span{h.notice}, sides...)
	}
	if left := time.Until(c.leaves); !c.leaves.IsZero() {
		if to := h.owed(c); to != nil {
			one(span{c.tool.Colour, "●"}, span{yellow, fmt.Sprintf(" %s is done. Back to %s in %.0f s", c.tool.Name, to.tool.Name, max(1, math.Ceil(left.Seconds())))})
			key, does = "esc", " to stay"
		}
	} else if c.puzzled && h.set.Auto && c.home != nil {
		one(span{c.tool.Colour, "●"}, span{yellow, " " + c.tool.Name + " has a question for you"})
	}
	keys := []span{{bold, key}, {faint, does}}
	for {
		var beside []span
		if len(sides) > 0 {
			beside = sides[0]
		}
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
		case len(sides) > 1:
			sides = sides[1:]
		case name != nil:
			name = nil
		case len(usage) > 1:
			usage = usage[:1]
		case usage != nil && beside != nil:
			usage = nil
		case len(keys) > 1:
			keys = keys[:1]
		case beside != nil:
			sides = nil
		default:
			return nil
		}
	}
}

// whenBack is when a tool goes on that another one has the work of, in auto mode.
func (h *Host) whenBack(t *Tool) string {
	switch s := h.standing(t); {
	case s.state != spentState:
		return "when this is done"
	case s.until > 0:
		return at(s.until)
	}
	return "when its limit ends"
}

func (h *Host) line() string { return paintAll(h.foot()) }

// remains says how much of its limits a tool has left, or why there is no number.
func (h *Host) remains(t *Tool) (left float64, known bool, why string, usable bool) {
	if t.path() == "" {
		return 0, false, "not installed", false
	}
	if h.signedOut[t] {
		return 0, false, "sign in first", true
	}
	if s := h.standing(t); s.state == spentState {
		return 0, false, pick(s.until > 0, "back "+at(s.until), "limit reached"), false
	}
	left, known = h.usage(t).left(time.Now().Unix())
	return left, known, pick(!known && h.asking[t], "checking…", ""), true
}

// toolRow is a tool as an answer on a card.
func (h *Host) toolRow(t *Tool, label string) row {
	r := row{mark: "●", tone: t.Colour, label: label}
	if r.left, r.bar, r.right, r.ready = h.remains(t); r.bar {
		r.right = " left"
	}
	if r.soft = !r.bar; t.path() != "" && !h.signedOut[t] {
		if r.under = h.with(t); len(loadOffer(t).Models) > 0 {
			r.tool = t
		}
	}
	return r
}

// toolBox is a tool as a box, with how it is doing.
func (h *Host) toolBox(t *Tool) row {
	r, k := h.toolRow(t, t.Name), h.kid(t)
	r.boxed, r.pick = true, func() { h.choose(t) }
	switch {
	case k != nil && k == h.front:
		r.note = pick(k.paused, "you are here, paused", "you are here")
	case k != nil:
		switch how := k.how(); how {
		case isWorking:
			if r.note = "working"; k.piece != nil {
				r.note, r.clock = pick(k.piece.What == "", r.note, "“"+short(k.piece.What, 13)+"”"), stopwatch(k.piece.took())
			}
		case needsYou:
			r.note, r.hot = how, true
		case isBack:
			r.note, r.hot = "its limit has ended", true
		case atLimit:
			r.note, r.hot = "limit reached", true
		default:
			r.note, r.hot = how, how == isDone
		}
	case h.back[t]:
		r.note, r.hot = "its limit has ended", true
	case r.bar:
		r.note = pick(h.set.spares(t), "for you only", "free")
	}
	if c := h.kid(helpers[t]); k == nil && c != nil && c.errand != nil {
		if c.errand.then == nil {
			r.note = "helps " + toolByID(c.errand.From).Name
		} else if r.note = "on your prompt"; c.piece != nil {
			r.clock = stopwatch(c.piece.took())
		}
	}
	return r
}

// helping lists the parts of the work that other models have now.
func (h *Host) helping() (out []row) {
	for _, k := range h.kids {
		e := k.errand
		if e == nil || e.then != nil || k.then != nil {
			continue
		}
		m, _, _ := h.uses(k.tool)
		r := row{mark: "●", tone: k.tool.Colour, label: e.Title, note: k.tool.Name + pick(m.Name == "", "", ", "+m.Name), pick: func() { h.jump(k) }}
		if k.piece != nil {
			r.right, r.soft = stopwatch(k.piece.took()), true
		}
		if h.follow(k); len(k.steps) > 0 {
			r.end = append(progress(k.steps), span{faint, "  " + r.right})
		}
		if k.how() == needsYou {
			r.note, r.hot = k.tool.Name+" "+needsYou, true
		} else if e.asks != "" {
			r.note = "waits for a decision of " + toolByID(e.From).Name
		}
		if len(out) == 0 {
			r.head = "Working for " + toolByID(e.From).Name
		}
		out = append(out, r)
	}
	return out
}

// below is the line with all that has a card of its own.
func (h *Host) below(back func()) []row {
	list := []row{{brief: true, gap: true, label: "Improve a prompt", pick: func() { h.improve(h.begun()) }},
		{brief: true, label: "Auto mode", note: pick(h.set.Auto, "on", "off"), hot: h.set.Auto, pick: func() { h.autoMode(back) }}}
	if w := h.wish; w != nil && w.stage == wishWorks {
		list[0].note = w.way[w.at].Name + " is at it"
	}
	if len(h.worked(0)) > 0 {
		list = append(list, row{brief: true, label: "Summary", pick: func() { h.summary(back) }})
	}
	return append(list, row{brief: true, label: "Settings", pick: func() { h.settings(back) }})
}

// menu shows how all tools are doing, what makes sense now, and the way to everything
// else.
func (h *Host) menu() {
	f := h.front
	if f != nil && f.login {
		h.stop(f, func() { f.signed(true) })
		return
	}
	h.refresh(time.Minute)
	h.lookAround()
	c := &card{title: app, corner: tilde(h.cwd), esc: "close", close: h.away, jump: true}
	c.rows = func() (out []row) {
		for _, t := range tools {
			out = append(out, h.toolBox(t))
		}
		out = append(out, h.helping()...)
		if more := h.advice(); len(more) > 0 {
			more[0].head = "Suggested now"
			out = append(out, more...)
		}
		return append(out, h.below(h.menu)...)
	}
	c.first = func(list []row) int {
		if i := slices.IndexFunc(list, func(r row) bool { return r.advice && r.hot }); i >= 0 {
			return i
		}
		want := ""
		if o := h.other(); o != nil && o.errand != nil && o.errand.then == nil && o.how() == needsYou {
			want = o.errand.Title
		} else if o != nil && o.errand == nil {
			want = o.tool.Name
		} else if t := h.returned(); t != nil {
			want = t.Name
		} else {
			for _, t := range slices.Backward(tools) {
				if _, _, _, usable := h.remains(t); usable && !h.set.spares(t) && (f == nil || t != f.tool) {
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
	if f != nil && f.tool.of != nil { // a helper has no work of its own that could go on elsewhere
		if f = h.latest(); f != nil {
			h.visit(f)
		}
	}
	switch {
	case k != nil && k.paused && f != nil:
		h.what(t, h.menu)
	case f != nil && k == f:
		h.shut()
	case f == nil:
		h.begins(t)
	case f.paused && k == h.holder(f):
		h.visit(k)
	case k != nil && h.answer(f):
		h.goBack(k)
	case k != nil && (k.how() != isOpen || f.kind != "" && k.kind == ""): // from a helper back to the work
		h.visit(k)
	case t.path() == "":
		h.ready(t, nil)
	case k == nil && len(h.record(f)) == 0 && len(h.besides(t)) == 0 && h.kid(helpers[t]) == nil:
		h.begins(t)
	default:
		h.what(t, h.menu)
	}
}

// doing says how an open tool is doing, and what it is at.
func (c *child) doing() string {
	how := c.how()
	if p := c.piece; how == isWorking && p != nil {
		if p.What != "" {
			return "on “" + short(p.What, 24) + "”, " + clock(p.took())
		}
		return how + ", " + clock(p.took())
	}
	return how
}

// jump goes to the other tool at once. If that one asks something, it can be answered
// from here. One that is paused is not simply shown: who types there takes the work
// back, and it would not know what has been done.
func (h *Host) jump(to *child) {
	if h.card = nil; h.wish.has(to) && !to.asksNow() {
		h.wished()
	} else if to.paused {
		h.what(to.tool, h.shut)
	} else if to.asksNow() && h.front != nil {
		h.glance(to, h.away)
	} else {
		h.visit(to)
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

// what asks what another tool should do. Each answer says what happens to the one
// that has the work now, and the picture over them shows it.
func (h *Host) what(t *Tool, back func()) {
	f := h.holder(h.front)
	me := f.tool.Name
	c := &card{esc: "back", close: back}
	pair := func(way, mine, its string) []stop {
		return []stop{{name: me, tool: f.tool.real(), at: now, way: way, does: []string{mine}}, {name: t.Name, tool: t, at: pick(way == apartNow, now, ahead), does: []string{its}}}
	}
	carryOn := row{label: "Continue my work", note: "it takes over, " + me + " is paused", pick: func() { h.takeOver(t, nil) }, text: func() func() string {
		legs, k, others := h.record(f), h.kid(t), h.others(t, f)
		fresh, promise := k != nil && !h.sameTalk(k, legs), h.promise(h.homeOf(f, t))
		return func() string {
			m, _ := handOver(legs, Snapshot(h.cwd), t, h.cwd, fresh, others, promise)
			return m.whole()
		}
	}, stops: pair(goesOn, "paused, stays open", "has your work")}
	check := row{label: "Check my changes", note: "it looks for mistakes, you stay here", pick: func() { h.check(t) }, text: func() func() string {
		legs, bases := h.changes(f, t)
		return func() string {
			m, why := checkRequest(legs, bases, h.cwd, h.began)
			return pick(why != "", why, m.whole())
		}
	}, stops: pair(goesOn, "you stay here", "changes nothing")}
	other := row{label: "Do another task", note: "something new, " + me + " goes on", pick: func() { h.task(t, mail{}) }, stops: pair(apartNow, "goes on", "waits for your words")}
	some := len(h.record(f)) > 0 // or there is nothing to go on with
	c.rows = func() []row {
		list := []row{carryOn, check, other}
		c.title, c.sub = "What should "+t.Name+" do?", nil
		if k := h.kid(t); k != nil && k.paused {
			c.title, c.sub = t.Name+" is paused", []string{me + " has your work."}
			if k.back {
				c.sub[0] = "Its limit has ended. " + c.sub[0]
			}
			look := row{label: "Just go there", note: me + " goes on with your work", pick: func() { h.visit(k) }, stops: pair(apartNow, "has your work", "stays paused")}
			if k == h.front {
				look.label, look.pick = "Just stay here", h.shut
			}
			list = []row{carryOn, check, look}
		} else if k != nil {
			c.title = t.Name + " is open"
			list = []row{{label: "Go there", note: "you tell it what to do", pick: func() { h.visit(k) }, stops: pair(apartNow, "goes on", "waits for your words")}, check, carryOn}
		}
		if !some {
			list = []row{pick(h.kid(t) == nil, list[2], list[0]), check}
		}
		if k := h.kid(helpers[t]); k != nil && k.errand != nil && h.kid(t) == nil { // this is what its box says
			list = slices.Insert(list, 0, row{label: "Look at its work", note: "“" + short(pick(k.errand.then == nil, k.errand.Title, "make a prompt clear"), 26) + "”",
				pick: func() { h.visit(k) }, stops: pair(apartNow, "goes on", "works for "+me)})
		}
		if len(loadOffer(t).Models) > 0 {
			with := h.with(t)
			with = pick(with == "", "as set in "+t.Name, with+pick(strings.Contains(with, " · "), " effort", ""))
			list = append(list, row{gap: true, label: "Model", note: with, pick: func() { c.sel = 0; h.models(c, t, nil) }})
		}
		if home := h.homeOf(f, t); h.regains(home) && c.sub == nil { // not on the way back
			c.sub = []string{"Auto mode: " + home.Name + " goes on when it is done."}
		}
		return list
	}
	shown := carryOn.stops
	c.art = func(theme theme, in int) [][]span {
		if s := c.list[c.sel].stops; s != nil {
			shown = s
		}
		return track(theme, in, shown)
	}
	// What is more likely is where the cursor is: while one works, another can only do
	// something else, and when it is done, somebody can look through it.
	c.first = func(list []row) int {
		want := "Continue my work"
		if list[0].label == "Look at its work" {
			return 0
		}
		if left, ok := h.usage(f.tool).left(time.Now().Unix()); f.refused == nil && h.kid(t) == nil && (!ok || left > 10) {
			if f.state == "working" {
				want = other.label
			} else if h.unchecked > 0 {
				want = check.label
			}
		} else if h.kid(t) != nil {
			return 0
		}
		return max(0, slices.IndexFunc(list, func(r row) bool { return r.label == want }))
	}
	h.open(c)
}

const carryOnLater = "To carry on later, in any of your tools: " + app

// leftWith asks how to go on when the tool that had the work has closed, and the one
// before it is still there.
func (h *Host) leftWith(k, closed *child, code int) {
	name := k.tool.Name
	legs := h.record(closed)
	h.open(&card{title: closed.tool.Name + " has closed", sub: []string{name + " is still open."}, esc: "close", close: h.shut, own: true, rows: func() []row {
		return []row{
			{label: "Continue my work", note: name + " goes on from here", pick: func() { h.takeOver(k.tool, slices.Clone(legs)) }},
			{label: "Just go there", note: "it is not told what has changed", pick: h.shut},
			{label: "Close " + app, note: "your conversations are kept", pick: func() {
				h.last, h.parting = closed, append(h.parting, carryOnLater)
				h.stopAll(code)
			}},
		}
	}})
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
			{label: "Bring " + me + "'s answer", note: there + " goes on from it", pick: func() { h.bring(f, to) }},
			{label: pick(again, "Just go back", "Just go there"), note: there + " is not told", pick: func() { h.visit(to) }},
		}
	}})
}

// carriers are the tools that could go on with some work, the best first. One that the
// user keeps for themselves comes after the others that can be used now.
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
		r := h.toolRow(t, "Continue in "+t.Name)
		r.pick = func() { h.takeOver(t, legs) }
		left, _ := h.usage(t).left(time.Now().Unix())
		rank := 0
		switch {
		case t.path() == "":
			rank = 4
		case h.standing(t).state == spentState:
			rank = 3
		case h.signedOut[t]:
			rank = 2
		case h.set.spares(t):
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
		if c.rank < 4 || all[0].rank == 4 { // one that is not installed only when there is no other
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
	var heir *Tool // who goes on by itself, in auto mode
	c.rows = func() []row {
		// The numbers can arrive a moment after the refusal.
		now, u := time.Now().Unix(), h.usage(t)
		l, _ := refusal(h.run, t, u)
		c.title, c.sub = t.Name+" has reached its limit", []string{"Nothing is lost."}
		if l.ResetsAt > now {
			c.sub[0] = "It is back " + at(l.ResetsAt) + pick(h.regains(t) && k.home == nil, " and gets the work back then", "") + ". " + c.sub[0]
		}
		others := u.fullModel(now)
		if _, all := u.out(now); u.Active != "" && !all {
			others = u.Active
		}
		if others != "" {
			c.title += " for " + others
		}
		when := pick(h.tells(t) || k.draft && t.real() != claude, "tells you", "goes on by itself")
		if l.ResetsAt > now {
			when += " " + at(l.ResetsAt)
		}
		list := h.carriers(t, nil)
		if others != "" && len(loadOffer(t).Models) > 1 {
			list = slices.Insert(list, 0, row{mark: "●", tone: t.Colour, label: "Stay in " + t.Name, note: "with another model", ready: true, pick: func() { h.models(c, t, nil) }})
		}
		list = append(list, row{mark: "◷", tone: yellow, label: "Wait for " + t.Name, right: when, soft: true, pick: h.shut})
		if heir != nil && !c.due.IsZero() {
			c.sub = append(c.sub[:1:1], fmt.Sprintf("Auto mode: %s takes over in %.0f s. Any key stops that.", heir.Name, max(1, math.Ceil(time.Until(c.due).Seconds()))))
		}
		return list
	}
	if h.set.Auto && k.kind == "" && !k.draft && len(h.record(k)) > 0 {
		if heir = h.successor(t); heir != nil {
			c.due, c.then = time.Now().Add(linger), func() { h.takeOver(heir, nil) }
			c.first = func(rows []row) int {
				return max(0, slices.IndexFunc(rows, func(r row) bool { return strings.HasSuffix(r.label, heir.Name) }))
			}
		}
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

// autoMode turns it on and off. It shows who has what now, and who would get which kind
// of work in this project.
func (h *Host) autoMode(back func()) {
	h.learnKinds()
	c := &card{title: "Auto mode", corner: tilde(h.cwd), esc: "back", close: back}
	c.rows = func() (out []row) {
		lead := h.leads()
		c.sub = []string{"Your tool decides, and hands clear parts to models that use less. Their answers come back by themselves."}
		if f := h.front; f != nil && h.set.Auto {
			// Only Claude Code asks again what tools there are.
			if k := h.holder(f); k.tool != claude && k.tool.of == nil && !k.auto {
				c.sub = append(c.sub, k.tool.Name+" starts to give work away when you open it again.")
			}
		}
		out = append(out, row{label: "Auto mode", end: turned(h.set.Auto), pick: func() {
			h.setAuto(!h.set.Auto)
			c.chose = true
			c.remake()
		}}, h.inUse(c))
		if parts := h.helping(); len(parts) > 0 {
			if k := h.kid(lead); k != nil && k.piece != nil {
				h.follow(k)
				r := row{mark: "●", tone: lead.Colour, label: pick(k.piece.What == "", "Your work", "“"+short(k.piece.What, 34)+"”"), note: lead.Name, off: true, plain: true, end: append(progress(k.steps), span{faint, "  " + stopwatch(k.piece.took())})}
				parts = append([]row{r}, parts...)
				for i := range parts[1:] {
					parts[i+1].branch, parts[i+1].head = pick(i == len(parts)-2, "└ ", "├ "), ""
				}
			}
			parts[0].head = "Now"
			out = append(out, parts...)
		}
		for i, k := range h.scope() {
			r := h.whoDoes(k, lead)
			r.pick = func() { h.prefer(c, k) }
			if i == 0 {
				r.head, r.corner = "Kinds of work in this project", "enter to change"
			}
			out = append(out, r)
		}
		return append(out, row{gap: len(h.scope()) == 0, label: "Anything else", note: "goes by what your tool says", off: true, plain: true})
	}
	h.open(c)
}

const forThem = "only when you choose it"

// inUse is the row that shows which tools agentglide uses by itself.
func (h *Host) inUse(from *card) row {
	var names []span
	var kept []string
	for _, t := range tools {
		if t.path() == "" {
			continue
		}
		if names != nil {
			names = append(names, span{"", "   "})
		}
		if h.set.spares(t) {
			names, kept = append(names, span{faint, "○ " + t.Name}), append(kept, t.Name)
		} else {
			names = append(names, span{t.Colour, "●"}, span{"", " " + t.Name})
		}
	}
	short := pick(kept == nil, "all of them", "not "+strings.Join(kept, ", "))
	return row{label: "Tools", note: short, pick: func() { h.mayUse(from) }, line: func(_ theme, w int) []span {
		if wide(names) > w {
			return []span{{faint, clipTo(short, w)}}
		}
		return names
	}}
}

// mayUse lets the user say which those are.
func (h *Host) mayUse(from *card) {
	from.chose = true
	c := &card{title: "Which tools may " + app + " use by itself?", sub: []string{"One that is off gets work only when you choose it, so its limit stays yours."},
		enter: "change", esc: "back", close: func() { h.card = from; from.remake(); h.draw() }}
	c.rows = func() (out []row) {
		for _, t := range tools {
			if t.path() == "" {
				continue
			}
			left, known, why, _ := h.remains(t)
			out = append(out, row{mark: "●", tone: t.Colour, label: t.Name, end: turned(!h.set.spares(t)),
				note: pick(h.set.spares(t), forThem, pick(known, fmt.Sprintf("%.0f%% left", left), why)), pick: func() {
					h.spare(t)
					c.chose = true
					c.remake()
				}})
		}
		return out
	}
	h.open(c)
}

// whoDoes says who would get a kind of work now.
func (h *Host) whoDoes(k kind, lead *Tool) row {
	stays, tone := "stays in your tool", ""
	if lead != nil {
		stays, tone = "stays in "+lead.Name, lead.Colour
	}
	if h.set.prefers(h.cwd, k.Name) == keeps {
		return row{mark: "●", tone: tone, label: k.Name, note: "your choice", right: stays}
	}
	list := h.rank(k, "medium", lead)
	if len(list) == 0 {
		none := len(h.choices(k, "medium", lead)) == 0
		return row{label: k.Name, right: pick(none, "nobody has room now", stays), soft: true}
	}
	b := list[0]
	return row{mark: "●", tone: b.tool.Colour, label: k.Name, note: b.reason, under: b.room, right: b.name}
}

// progress draws the steps of a plan.
func progress(steps []Step) (out []span) {
	if len(steps) == 0 || len(steps) > 12 {
		return nil
	}
	for _, s := range steps {
		switch s.Status {
		case "completed":
			out = append(out, span{green, "✓"})
		case "in_progress":
			out = append(out, span{bold, "●"})
		default:
			out = append(out, span{faint, "○"})
		}
	}
	return out
}

// prefer lets the user choose the tool for a kind of work.
func (h *Host) prefer(from *card, k kind) {
	from.chose = true
	back := func() { h.card = from; from.remake(); h.draw() }
	tone := ""
	if lead := h.leads(); lead != nil {
		tone = lead.Colour
	}
	h.open(&card{title: "Who does “" + k.Name + "”?", sub: []string{"For this project."}, esc: "back", close: back, first: func(list []row) int {
		return max(0, slices.IndexFunc(list, func(r row) bool { return r.right != "" }))
	}, rows: func() (out []row) {
		now := h.set.prefers(h.cwd, k.Name)
		add := func(who, mark, tone, label, note string) {
			out = append(out, row{mark: mark, tone: tone, label: label, note: note, right: pick(now == who, "✓", ""), pick: func() { h.set.choose(h.cwd, k.Name, who); back() }})
		}
		add("", "✦", green, app+" chooses", "the best one with room")
		for _, t := range tools {
			if t.path() != "" {
				add(t.ID, "●", t.Colour, "Always "+t.Name, pick(h.set.spares(t), forThem, "as long as it has room"))
				out[len(out)-1].off = h.set.spares(t)
			}
		}
		add(keeps, "●", tone, "Nobody else", "it stays where you work")
		return out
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
	c := &card{title: app, corner: tilde(h.cwd), esc: "quit", close: func() { h.quit(0) }}
	c.rows = func() (out []row) {
		out = h.advice() // a prompt can be on its way from here
		if len(past) > 0 {
			p := past[0]
			out = append(out, row{mark: "●", tone: p.tool.Colour, label: "Continue “" + p.title + "”", right: ago(p.at), soft: true, pick: func() { h.resume(p) }})
		}
		for i, t := range tools {
			r := h.toolRow(t, t.Name)
			if r.boxed = true; i == 0 {
				r.head = "Start something new"
			}
			r.pick = func() { h.begins(t) }
			out = append(out, r)
		}
		more := h.below(h.home)
		if len(past) > 1 {
			more = slices.Insert(more, len(more)-1, row{brief: true, label: "Older sessions", pick: h.older})
		}
		return append(out, more...)
	}
	c.first = func(list []row) int {
		if len(past) > 0 || list[0].advice {
			return 0
		}
		return h.lastUsed(list)
	}
	h.open(c)
}

// lastUsed is where a list has the tool that the user has opened last, or the first one
// that can be used now.
func (h *Host) lastUsed(list []row) int {
	used := ""
	readJSON(lastPath(), &used)
	t := toolByID(used)
	if i := slices.IndexFunc(list, func(r row) bool { return t != nil && r.label == t.Name && r.ready && !r.off }); i >= 0 {
		return i
	}
	return firstUsable(list)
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
	if len(s.User) > 0 && strings.HasPrefix(s.User[0], helperStart) {
		return "" // a helper's, which is a part of another one
	}
	if asked := unpack(s.User, true); s.Title == "" && len(asked) > 0 {
		s.Title = asked[0]
	}
	return headline(s.Title, 48)
}
