package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// job is what an open tool is working on.
type job struct {
	kind  string    // empty for the user's own work, or a check or task for another tool
	since time.Time // from when its session belongs to this
	legs  []leg     // what was done on it before, in tools that have closed or are paused
	base  string    // the commit that the folder stood at when it began
	told  time.Time // up to when another tool knows what it has done
	home  *Tool     // the user has given it this from there, and in auto mode it goes back
}

const aCheck, aTask = "check", "task"

// mail is a message of agentglide's to a tool. The work itself is in a file, so
// that the message stays short.
type mail struct {
	text, file string
	due        bool      // it still has to be typed, once the tool can take it
	typed      bool      // it is in the tool's input line, and the user has to send it
	sent       time.Time // when it was given to the tool
}

func (h *Host) session(t *Tool) (ref SessionRef, ok bool) {
	ok = readJSON(sessionPath(h.run, t), &ref) && exists(ref.Transcript)
	return ref, ok
}

// record is all the work behind what c is doing, its own part last.
func (h *Host) record(c *child) []leg {
	legs := slices.Clone(c.legs)
	if ref, ok := h.session(c.tool); ok {
		legs = append(legs, leg{tool: c.tool, ref: ref, when: period{since: c.since}})
	}
	return legs
}

// about names what a tool is working on.
func (h *Host) about(c *child) string {
	ref, ok := h.session(c.tool)
	if !ok {
		return ""
	}
	if !c.since.IsZero() {
		if s, err := c.tool.ReadTail(ref.Transcript, period{since: c.since}); err == nil {
			if asked := unpack(s.User, false); len(asked) > 0 {
				return headline(asked[0], 60)
			}
		}
	}
	return c.tool.titleOf(ref.Transcript)
}

// launch is how a tool is opened.
type launch struct {
	resume string // an earlier session
	mail   mail   // the first message
	note   string // what it knows from the start, without a message
	job    job
	use    use      // the model to open it with, instead of the user's choice
	extra  []string // options from the command line that it had before
	named  bool     // it is told its model, even if that is its own
	reads  bool     // it must not change any file
}

// start opens a tool. It stays behind what is in view until visit.
func (h *Host) start(t *Tool, l launch) (*child, error) {
	os.Remove(limitPath(h.run, t))
	os.Remove(sessionPath(h.run, t))
	os.Remove(inUsePath(h.run, t))
	s := setup{self: h.self, run: h.run, id: t.ID, helper: t.of != nil, reads: l.reads, letters: lettersIn(h.cwd), note: l.note, tell: h.tells(t)}
	if !h.set.Apart {
		s.rules = sharedRules(t, h.cwd)
	}
	os.MkdirAll(s.letters, 0o700)
	args := t.Open(l.mail.text)
	if l.resume != "" {
		args = t.Resume(l.resume, l.mail.text)
	}
	extra, flags := append(l.extra, h.extra...), t.Flags(s)
	if l.use.Model != "" {
		flags = append(flags, t.Use(l.use, use{})...)
	} else if u, ok := h.set.chosen(t); (ok || l.named) && u.Model != "" && len(withoutModel(extra)) == len(extra) {
		own := loadOffer(t).Own
		if l.resume != "" { // a conversation can have kept another one
			own = use{}
		}
		flags = append(flags, t.Use(u, own)...)
	}
	c, err := h.spawn(t, append(append(flags, extra...), args...))
	if err != nil {
		return nil, err
	}
	h.extra = nil
	c.job, c.mail, c.note, c.extra = l.job, l.mail, l.note, extra
	c.mail.sent, c.auto = time.Now(), h.set.Auto
	if c.base == "" { // git can take its time
		h.work(func() string { return head(h.cwd) }, func(s string) { c.base = s })
	}
	if h.reviewed == "" {
		h.work(func() string { return Snapshot(h.cwd) }, func(s string) { h.reviewed = pick(h.reviewed == "", s, h.reviewed) })
	}
	if delete(h.back, t); t.of == nil {
		writeJSON(lastPath(), t.ID)
	}
	return c, nil
}

// head is the commit that the folder is at. In a new repository it is git's own
// name for an empty folder.
func head(cwd string) string {
	if git(cwd, "rev-parse", "--git-dir") == "" {
		return ""
	}
	if c := git(cwd, "rev-parse", "--verify", "-q", "HEAD"); c != "" {
		return c
	}
	return "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
}

// ready goes on once a tool can be opened: when it is installed, and the user is
// signed in to it.
func (h *Host) ready(t *Tool, then func()) {
	out, known := h.signedOut[t]
	switch {
	case h.kid(t) != nil:
		then()
	case t.path() == "":
		h.tell(t.Name+" is not installed", []string{"To add it, run this in a terminal:", strong(t.Install)}, h.menu)
	case known && !out:
		then()
	case known:
		h.signIn(t, then)
	default:
		h.wait("Opening "+t.Name, "Checking that you are signed in")
		h.work(func() string {
			yes, sure := t.signedIn(h.ctx)
			return pick(sure && !yes, "out", "")
		}, func(s string) {
			if h.signedOut[t] = s == "out"; h.signedOut[t] {
				h.signIn(t, then)
			} else {
				then()
			}
		})
	}
}

// signIn runs the tool's own sign-in command. agentglide does not look at what is
// typed there.
func (h *Host) signIn(t *Tool, then func()) {
	from := h.front
	c, err := h.spawn(t, t.Login)
	if err != nil {
		h.failed(t, err.Error())
		return
	}
	c.login = true
	c.signed = func(back bool) {
		if from != nil && !from.ended {
			h.visit(from)
		}
		if back {
			if h.front == nil {
				h.away()
			}
			return
		}
		h.wait("Opening "+t.Name, "Checking that you are signed in")
		h.work(func() string {
			yes, sure := t.signedIn(h.ctx)
			return pick(sure && !yes, "out", "")
		}, func(s string) {
			if h.signedOut[t] = s == "out"; h.signedOut[t] {
				h.tell("You are not signed in to "+t.Name+" yet", []string{"Choose it in the menu to try again."}, h.away)
			} else {
				then()
			}
		})
	}
	h.visit(c)
}

// away closes a card. Where there is nothing behind it, the start comes back.
func (h *Host) away() {
	if h.front != nil {
		h.shut()
	} else if c := h.latest(); c != nil {
		h.visit(c)
	} else {
		h.home()
	}
}

// wait says what agentglide is doing, unless that takes only a moment. The card
// goes when the tool appears.
func (h *Host) wait(title, doing string) {
	c := &card{title: title, body: []string{soft(doing + "…")}, wait: true, opened: time.Now()}
	if h.card != nil && h.card.wait {
		c.opened = h.card.opened
	}
	h.card = c
	h.after(time.Until(c.opened.Add(200*time.Millisecond)), func() {
		if h.card == c {
			h.draw()
		}
	})
}

func (h *Host) failed(t *Tool, why string) {
	h.tell(t.Name+" did not open", strings.Split(clean(why), "\n"), h.away)
}

// holder is the tool that goes on with the work of c: c itself, unless it is paused.
func (h *Host) holder(c *child) *child {
	for range tools {
		if c == nil || !c.paused || c.heir == nil || h.kid(c.heir) == nil {
			break
		}
		c = h.kid(c.heir)
	}
	return c
}

// pause stops what a tool is doing and leaves it open as it is, with its whole
// conversation. A question that it has asked stays there.
func (h *Host) pause(c *child, then func()) {
	h.clockOut(c, pick(c.refused != nil, itsLimit, itsStopped))
	h.spent[c.tool] = h.standing(c.tool).state == spentState
	c.cut = c.cut || c.state == "working" || c.refused != nil
	c.paused, c.heir, c.refused, c.back, c.news = true, nil, nil, false, false
	quiet := c.state != "" // or it does not say how it is doing
	began, moment := time.Now(), 50*time.Millisecond
	var look func()
	look = func() {
		took := time.Since(began)
		switch {
		case c.ended, quiet && c.state != "working", !quiet && took > time.Second:
			h.after(pick(c.halted.Before(began), 0, 300*time.Millisecond), then) // it writes down how it ended
		case took > 6*time.Second:
			c.wake()
			h.tell(c.tool.Name+" does not stop", []string{"It is still working, so nothing was handed over.", "Stop it there first, then choose again."}, h.away)
		default:
			h.halt(c)
			h.after(moment, look)
		}
	}
	look()
}

// halt presses esc in a tool, which stops what it does in all of them. Twice at once
// would mean something else.
func (h *Host) halt(c *child) {
	if time.Since(c.halted) < 1500*time.Millisecond {
		return
	}
	c.halted = time.Now()
	c.write([]byte(pick(c.vt.flags()&1 != 0, "\x1b[27u", "\x1b")))
}

// sameTalk is whether an open tool still has the conversation in which it did its
// part of this work, so that it only has to hear what came after.
func (h *Host) sameTalk(c *child, legs []leg) bool {
	i := lastLeg(legs, c.tool)
	ref, ok := h.session(c.tool)
	return i >= 0 && ok && ref.ID == legs[i].ref.ID
}

// takeOver lets t go on with the work of the tool in front. legs is that work when
// the tool that did it is not open.
func (h *Host) takeOver(t *Tool, legs []leg) {
	h.ready(t, func() { h.pass(pick(len(legs) > 0, nil, h.holder(h.front)), t, legs, false) })
}

// pass gives the work of f, which is paused, to t. When that happens by itself, the
// user is taken along only if they are in f.
func (h *Host) pass(f *child, t *Tool, legs []leg, byItself bool) {
	quiet := func() bool { return byItself && h.front != f }
	wait := func(title, doing string) {
		if !quiet() {
			h.wait(title, doing)
		}
	}
	title := "Opening " + t.Name
	if f != nil {
		title = t.Name + " takes over from " + f.tool.Name
	} else if n := len(legs); n > 0 && legs[n-1].tool != t {
		title = t.Name + " takes over from " + legs[n-1].tool.Name
	}
	pass := func(base string) {
		wait(title, "Writing down where the work stands")
		var m mail
		var resume string
		var home *Tool
		if f != nil {
			home = h.homeOf(f, t)
		}
		to, others, promise := h.kid(t), h.others(t, f), h.promise(home)
		fresh := to != nil && !h.sameTalk(to, legs)
		h.work(func() string {
			now := Snapshot(h.cwd)
			if n := len(legs); n > 0 && legs[n-1].tree == "" {
				legs[n-1].tree = now
				if legs[n-1].when.until.IsZero() {
					legs[n-1].when.until = time.Now()
				}
			}
			m, resume = handOver(legs, now, t, h.cwd, fresh, others, promise)
			return ""
		}, func(string) {
			j := job{legs: legs, base: base, home: home}
			if n := len(legs); n > 0 {
				j.since = legs[n-1].when.until
			}
			if f != nil {
				f.heir = t
			}
			if to = h.kid(t); to != nil {
				j.base = pick(base == "", to.base, base)
				to.job = j
				if m.text == "" && to.cut { // nothing has happened since
					m.text = "Go on."
				}
				to.wake()
				delete(h.back, t)
				os.Remove(limitPath(h.run, t)) // if it still holds, the tool says so again
				h.post(to, m)
				if !quiet() {
					h.visit(to)
				}
				return
			}
			if quiet() { // it has closed just now
				f.wake()
				return
			}
			wait(title, "Opening "+t.Name)
			c, err := h.start(t, launch{resume: resume, mail: m, job: j})
			if err != nil {
				if f != nil {
					f.wake()
				}
				h.failed(t, err.Error())
				return
			}
			h.visit(c)
		})
	}
	if f == nil {
		pass("")
		return
	}
	wait(title, "Pausing "+f.tool.Name)
	h.pause(f, func() {
		legs = h.record(f)
		pass(f.base)
	})
}

// besides lists the tools other than t in which something was done for the user. A
// check is not that, and another tool has the work of one that is paused.
func (h *Host) besides(t *Tool) (out []*child) {
	for _, c := range h.kids {
		if c.tool != t && c.kind != aCheck && !c.paused && !c.login && c.then == nil && len(h.record(c)) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// others says what the open tools other than t and f are doing, so that nobody does
// the same.
func (h *Host) others(t *Tool, f *child) (out []string) {
	for _, c := range h.besides(t) {
		if what := h.about(c); c != f && what != "" {
			out = append(out, fmt.Sprintf("%s is open in this folder as well, on “%s”. Leave that to it.", c.tool.Name, what))
		}
	}
	return out
}

// changes is what t is to look through when the user asks for it in f: the work in
// the other tools, and the commits that it began at.
func (h *Host) changes(f *child, t *Tool) (legs []leg, bases []string) {
	bases = []string{f.base}
	for _, c := range h.besides(t) {
		legs, bases = append(legs, h.record(c)...), append(bases, c.base)
	}
	return legs, bases
}

// check lets t look for mistakes in the changes while the user stays where they
// are.
func (h *Host) check(t *Tool) {
	f := h.front
	h.ready(t, func() {
		h.wait("Asking "+t.Name, "Looking at what has changed")
		legs, bases := h.changes(f, t)
		var m mail
		var tree string
		h.work(func() string {
			var why string
			tree = Snapshot(h.cwd)
			m, why = checkRequest(legs, bases, h.cwd, h.began)
			return why
		}, func(why string) {
			if why != "" {
				h.tell("Nothing to check yet", []string{why}, h.away)
				return
			}
			h.unchecked, h.reviewed, h.reviewedAt = 0, pick(tree == "", h.reviewed, tree), time.Now()
			h.away()
			if c := h.kid(t); c != nil {
				c.kind, c.told, c.home = aCheck, time.Now(), h.holder(f).tool
				c.wake()
				h.post(c, m)
				return
			}
			if _, err := h.start(t, launch{mail: m, job: job{kind: aCheck, base: bases[0], home: h.holder(f).tool}}); err != nil {
				h.failed(t, err.Error())
			}
		})
	})
}

// task opens t for something else. It knows about the work in the other tools from
// the start, but does nothing until the user says what, or has said it in m.
func (h *Host) task(t *Tool, m mail) {
	f := h.atWork()
	h.ready(t, func() {
		in := h.besides(t)
		if len(in) == 0 {
			in = []*child{f}
		}
		var legs []leg
		var names []string
		for _, c := range in {
			legs, names = append(legs, h.record(c)...), append(names, c.tool.Name)
		}
		next, about := strings.Join(names, " and "), h.about(in[0])
		h.wait("Opening "+t.Name, "Telling it about your work in "+next)
		h.work(func() string { return taskNote(legs, next, about, h.cwd) }, func(note string) {
			home := h.holder(f).tool
			if h.set.Auto {
				note += " When you are done, " + home.Name + " gets your answer by itself. End with a question only if you need the user's answer."
			}
			c, err := h.start(t, launch{note: note, mail: m, job: job{kind: aTask, home: home}})
			if err != nil {
				h.failed(t, err.Error())
				return
			}
			h.visit(c)
		})
	})
}

// answer is whether c has done something for another tool that nobody has been
// told yet.
func (h *Host) answer(c *child) bool {
	if c == nil || c.kind == "" || c.state == "working" || c.state == "blocked" {
		return false
	}
	ref, ok := h.session(c.tool)
	if !ok {
		return false
	}
	s, err := c.tool.ReadTail(ref.Transcript, period{since: c.untold()})
	return err == nil && len(s.Assistant) > 0
}

// untold is from when nobody else knows what the tool has done.
func (j job) untold() time.Time {
	if j.told.After(j.since) {
		return j.told
	}
	return j.since
}

// bring gives the answer of f to another open tool, and goes there if the user is in
// f.
func (h *Host) bring(f, to *child) {
	ref, ok := h.session(f.tool)
	if !ok {
		h.visit(to)
		return
	}
	from, when := f.untold(), period{since: f.untold()}
	if f == h.front {
		h.wait("Going to "+to.tool.Name, "Bringing "+f.tool.Name+"'s answer")
	}
	var m mail
	h.work(func() string {
		s, err := f.tool.Read(ref.Transcript, when)
		if err == nil {
			m = answerLetter(s, f.tool.Name, f.kind, h.cwd)
		}
		return ""
	}, func(string) {
		if m.text != "" && !to.ended {
			f.told = later(from, time.Now())
			h.post(to, m)
		}
		switch {
		case f != h.front:
		case to.ended:
			h.away()
		default:
			h.visit(to)
		}
	})
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// post gives a message to an open tool as soon as it can take one: not while it
// asks the user something, because the message would answer that.
func (h *Host) post(c *child, m mail) {
	if m.text == "" {
		return
	}
	if c.mail.due {
		m.text = c.mail.text + "\n\n" + m.text
	}
	m.due = true
	c.mail = m
	h.deliver(c)
}

func (h *Host) deliver(c *child) {
	least := pick(c.state == "", 5*time.Second, 1500*time.Millisecond) // it may not have said yet how it is doing
	if !c.mail.due || c.fresh || c.state != c.steady || c.state == "working" || c.state == "blocked" || time.Since(c.started) < least {
		return
	}
	c.mail.due, c.mail.sent = false, time.Now()
	h.put(c, pick(c.draft, "\n\n", "")+c.mail.text, !c.draft && c.state != "")
}

// put types a text into a tool and sends it. The user sends it when there is
// something of their own that they have not sent yet, and when the tool does not
// report its state, because enter could answer a question then.
func (h *Host) put(c *child, text string, send bool) {
	c.write([]byte(pasteStart + text + pasteEnd))
	leave := func() { c.draft, c.mail.typed = true, true }
	if !send {
		leave()
		return
	}
	h.after(400*time.Millisecond, func() {
		if c.draft || c.state == "blocked" {
			leave()
		} else {
			c.write([]byte("\r"))
		}
	})
}

// arrived looks for the last message in the tool's session.
func (h *Host) arrived(c *child) bool {
	ref, ok := h.session(c.tool)
	if !ok {
		return false
	}
	s, err := c.tool.ReadTail(ref.Transcript, period{since: c.mail.sent.Add(-time.Second)})
	return err == nil && slices.ContainsFunc(s.User, func(u string) bool { return strings.Contains(u, c.mail.file) })
}

// watch looks after an open tool: what it says about itself, its limits, and
// messages for it.
func (h *Host) watch(c *child) {
	now := time.Now()
	if c.paused {
		// It can begin again by itself: when its limit ends, or when something that it
		// had left running is done.
		if c.steady, c.worked, c.news = c.state, false, false; c.heir != nil && c.state == "working" {
			h.halt(c)
		}
		if l, ok := refusal(h.run, c.tool, h.usage(c.tool)); ok {
			h.told[c.tool] = l.At
		}
		return
	}
	if (c.state != c.steady || c.worked) && now.Sub(c.changed) >= 250*time.Millisecond {
		was := pick(c.worked, "working", c.steady)
		c.steady, c.worked = c.state, false
		if was == "working" && c.piece == nil { // a short turn, all of it since the last look
			h.clockIn(c)
		}
		if was == "working" && c.steady == "working" { // one has ended and the next has begun
			h.clockOut(c, itsDone)
		}
		if c.steady == "working" && c.piece == nil {
			h.clockIn(c)
		}
		if c.steady == "working" {
			if c.refused != nil && c.changed.UnixMilli() > c.refused.At+1000 {
				c.refused = nil // it goes on; right after a refusal this is only late news
			}
			if c.back = false; !c.mail.due && c.changed.After(c.mail.sent) {
				c.mail = mail{} // it has got its message
			}
		}
		c.news = !c.seen && !(h.inView(c) && h.focused) &&
			(c.steady == "done" || c.steady == "error" || was == "working" && c.steady == "idle")
		c.ends(was)
		if c.steady != "working" && c.steady != "blocked" {
			h.clockOut(c, pick(c.refused != nil, itsLimit, pick(c.broke, itsStopped, pick(c.steady == "error", itsFailed, itsDone))))
		}
		h.alert(c)
	}
	h.deliver(c)
	if c.mail.text != "" && !c.mail.due && h.ticks%4 == 0 && h.arrived(c) {
		c.mail = mail{}
	}
	t := c.tool
	if l, ok := refusal(h.run, t, h.usage(t)); ok && l.At != h.told[t] && l.At >= c.started.UnixMilli() && (c != h.front || h.card == nil && !c.fresh) {
		h.told[t], c.refused = l.At, &l
		if n := len(h.pieces); c.piece != nil {
			h.clockOut(c, itsLimit)
		} else if n > 0 && h.pieces[n-1].tool == t { // it said that it is done just before
			h.pieces[n-1].End = itsLimit
		}
		if c.state == "working" {
			c.steady = c.state // until now; if it does so again, it goes on
		}
		if c == h.front {
			h.limit(c)
		}
	}
	if at := time.UnixMilli(h.told[t]); c.refused != nil && h.ticks%80 == 0 && now.Sub(at) < 5*time.Minute {
		if l, _ := refusal(h.run, t, h.usage(t)); l.ResetsAt == 0 {
			h.ask(t, false) // its limits can take a moment to show it
		}
	}
	if c.refused != nil && h.ticks%4 == 0 && c.steady != "working" && c.steady != "blocked" {
		// Claude Code goes on by itself; this is for the others, and in case it does not.
		until, grace := time.UnixMilli(c.refused.At), 15*time.Second
		if c.refused.ResetsAt > 0 {
			until = time.Unix(c.refused.ResetsAt, 0)
		}
		if t.real() == claude && !h.tells(t) {
			grace = 2 * time.Minute
		}
		if now.Sub(until) > grace && h.standing(t).state != spentState {
			if c.refused, c.back = nil, h.tells(t) || c.draft; !c.back {
				h.put(c, "go on", true)
			} else if !h.focused {
				h.tty.add("\x1b]9;" + t.Name + " is back\x07")
			}
		}
	}
	if h.card != nil && h.card.over != nil && h.card.over() {
		h.card.close()
	}
}

// tells is whether a tool only tells the user when its limit has ended, and does not go
// on by itself.
func (h *Host) tells(t *Tool) bool { return h.set.Tell || h.set.spares(t) }

// alert tells the user about a tool that they do not see.
func (h *Host) alert(c *child) {
	what := map[string]string{"blocked": " needs you", "done": " is done", "error": " has stopped"}[c.steady]
	if what == "" || h.inView(c) && h.focused {
		return
	}
	if c.steady == "blocked" && h.set.Sound {
		h.tty.add("\a")
	}
	if !h.focused && c != h.front { // the one in front sends its own notes
		h.tty.add("\x1b]9;" + c.tool.Name + what + "\x07")
	}
}

// checkBack notes when a tool that had run out can be used again.
func (h *Host) checkBack() {
	for _, t := range tools {
		k := h.kid(t)
		if k != nil && !k.paused {
			delete(h.spent, t)
		} else if h.standing(t).state == spentState {
			h.spent[t] = true
			delete(h.back, t)
		} else if h.spent[t] {
			delete(h.spent, t)
			h.back[t] = true
			if k != nil {
				k.back = true
			}
			if !h.focused {
				h.tty.add("\x1b]9;" + t.Name + " is back\x07")
			}
		}
	}
}

// closed handles a tool that has ended without agentglide asking for it.
func (h *Host) closed(c *child, code int, front bool) {
	if c.login {
		c.signed(false)
		return
	}
	lost := c.mail.text != "" && !h.arrived(c)
	_, known := h.session(c.tool)
	atOnce := !known && time.Since(c.started) < 3*time.Second && code != 0
	if e := c.errand; e != nil {
		if c.errand = nil; atOnce && e.Told != nil {
			h.answers(e, nil, "", c.tool.Name+" closed right away. It may need an update: "+c.tool.Install)
		} else if atOnce { // it would do that every time
			e.tried, e.only = append(e.tried, c.tool.real()), nil
			h.give(e)
		} else {
			h.answers(e, nil, "", c.tool.Name+" was closed in the middle of “"+e.Title+"”. Some of it may be done. Ask the user before you go on with it.")
		}
		if !front {
			return
		}
	}
	next := h.latest()
	var gave *child // it is paused, and c went on with its work
	for _, k := range h.kids {
		if k.paused && k.heir == c.tool {
			k.wake()
			if gave == nil || k.visited > gave.visited {
				gave = k
			}
		}
	}
	var why []string
	if atOnce {
		if text := strings.Split(strings.TrimSpace(c.vt.text(mainScreen)), "\n"); text[0] != "" {
			for _, l := range last(text, 5) {
				why = append(why, soft(l))
			}
			why = append(why, "")
		}
		why = append(why, "It may need an update. To get one:", strong(c.tool.Install))
	}
	switch {
	case front && len(c.legs) > 0 && lost:
		h.where(c.tool.Name+" closed before it got your work", "Nothing is lost.", c.legs, h.away)
	case atOnce && (next != nil || h.front != nil):
		h.tell(c.tool.Name+" closed right away", why, h.away)
	case !front:
		h.say(yellow, "%s has closed", c.tool.Name)
	case gave != nil && known:
		h.visit(gave)
		h.fell = time.Now()
		h.leftWith(gave, c, code)
	case next != nil:
		h.visit(next)
		h.fell = time.Now()
	default:
		if h.last = c; atOnce {
			h.parting = append(h.parting, fmt.Sprintf("%s: %s closed at once. It may need an update: %s", app, c.tool.Name, c.tool.Install))
		} else if h.turn > 1 {
			h.parting = append(h.parting, carryOnLater)
		}
		h.quit(code)
	}
}

// lettersIn is the folder with the files that agentglide writes for the tools
// about the work in cwd. It is outside of the project, and only this user can
// read it.
func lettersIn(cwd string) string {
	name, sum := strings.Trim(notAlnum.ReplaceAllString(filepath.Base(cwd), "-"), "-"), sha256.Sum256([]byte(cwd))
	return filepath.Join(appHome(), "handoffs", fmt.Sprintf("%s-%x", name, sum[:3]))
}

const letterName = "[^`\\s]*/handoffs/[^/`\\s]*-[0-9a-f]{6}/\\d{4}-\\d{6}-(?:work|since|answer)\\.md"

var letterPath = regexp.MustCompile(letterName)

// message is all of a message of agentglide's, from its first words to its last.
var message = regexp.MustCompile(`(?s)(?:Carry on from |You are back\. |Check the changes in this folder |` +
	`(?:Claude Code|Codex|Antigravity) (?:checked the changes|did a task) in this folder).*?` + letterName +
	`.*?(?:do the next step\.(?: Go on until all of it is done: .*?need my answer\.)?|If all is well, say so\.|fix what is right\.(?: Then go on with your own work\.)?)`)

// letter keeps a text for a tool in a file and returns its path.
func letter(cwd, name, text string) string {
	dir := lettersIn(cwd)
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, time.Now().Format("0102-150405-")+name+".md")
	os.WriteFile(path, []byte(text), 0o600)
	return path
}

// dropOldLetters removes those that no session needs any more.
func dropOldLetters() {
	old, _ := filepath.Glob(filepath.Join(appHome(), "handoffs", "*", "*.md"))
	for _, f := range old {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > 30*24*time.Hour {
			os.Remove(f)
			os.Remove(filepath.Dir(f)) // only when it is empty
		}
	}
}
