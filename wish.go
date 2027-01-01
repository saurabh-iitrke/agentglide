package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// People write what they want as it comes to mind. A tool that begins with that guesses
// the rest, and a wrong guess shows only when it has cost time and tokens. So another
// tool can look at the project first and make a clear prompt of it: what is wanted,
// where, what must stay as it is, and how to see that it is done. It asks the user what
// only they can know. If they like, a third tool checks the prompt. Only then their own
// tool begins, and their own words go with it.

// wish is such a request on its way.
type wish struct {
	rough  string    // in the user's words
	typed  string    // the same as they had begun it in a tool, where it still is
	lead   *Tool     // who does it in the end, or nil while the user has not said
	way    [2]*Tool  // who makes it clear, and who checks that; nil is nobody
	with   [2]use    // with what
	models [2]string // and how that is called
	stage  int
	at     int       // which of the two is at work, or was last
	kids   [2]*child // they stay open until it is sent, for changes
	done   [2]bool
	doing  *errand
	text   string      // the prompt, as it is now
	fixes  string      // what the check has changed
	asks   []*question // what only the user can say
	own    bool        // they have changed the prompt since
	why    string      // the last step did not work, and this is the reason
	quiet  bool        // whoever has asked for a step shows what comes of it
	card   *card       // where it is shown
}

// question is one for the user. They can answer it again as long as the prompt is not
// sent.
type question struct {
	text    string
	answers []string // to choose from
	said    string   // what they have answered
	told    string   // what the writer has heard of that
	used    string   // and what the prompt goes by now
}

// loose is whether the prompt does not go by the user's answer yet.
func (q *question) loose() bool { return q.said != "" && q.said != q.used }

const (
	wishWords = iota // the user writes
	wishWorks
	wishAsks
	wishReady
)

// What it takes to write such a prompt, and to find what is wrong with one.
var writing, proving = kind{Name: "prompt", Need: 45}, kind{Name: "prompt check", Need: 53, Skill: checking}
var prompts = [2]kind{writing, proving}

// waits is whether it is the user's turn.
func (w *wish) waits() bool { return w != nil && (w.stage == wishAsks || w.stage == wishReady) }

// says tells them so in a few words.
func (w *wish) says() string {
	if w.stage == wishAsks {
		return w.way[0].Name + " has a question for your prompt"
	}
	return "Your prompt is ready"
}

// face is the tool whose colour stands for it.
func (w *wish) face() *Tool { return pick(w.lead == nil, w.way[0], w.lead) }

func (w *wish) has(c *child) bool { return w != nil && c != nil && slices.Contains(w.kids[:], c) }

// open is the first question without an answer, or how many there are.
func (w *wish) open() int {
	if i := slices.IndexFunc(w.asks, func(q *question) bool { return q.said == "" }); i >= 0 {
		return i
	}
	return len(w.asks)
}

func (w *wish) loose() bool { return slices.ContainsFunc(w.asks, (*question).loose) }

// pending is whether a prompt waits for the user, with no open tool that stands for it.
// Something that o asks comes first.
func (h *Host) pending(o *child) bool {
	return h.wish.waits() && (o == nil || o.how() != needsYou) && !slices.ContainsFunc(h.kids, func(k *child) bool { return h.wish.has(k) && k.then == nil })
}

// atWork is the open tool that has the user's work now, if there is one.
func (h *Host) atWork() *child {
	c := h.front
	if c != nil && c.tool.of != nil { // a helper only does a part of it
		c = h.latest()
	}
	return h.holder(c)
}

// leads is the same as a tool. When none is open it is nil: which one they will take,
// only they know.
func (h *Host) leads() *Tool {
	if c := h.atWork(); c != nil {
		return c.tool.real()
	}
	return nil
}

// hand is who does one of the two for a prompt, and with what.
type hand struct {
	Tool string `json:"tool"`
	use
}

// cannot says why a tool can do nothing for a prompt now, if so.
func (h *Host) cannot(t *Tool, u use) string {
	m, _ := loadOffer(t).find(u.Model)
	switch {
	case t.path() == "":
		return "is not installed"
	case h.signedOut[t]:
		return "is not signed in"
	case h.modelOut(t, m) || (t != antigravity || m.ID == "") && h.standing(t).state == spentState:
		return "has reached its limit"
	case h.busy(t):
		return "is busy with a part of your work"
	}
	return ""
}

// fitting is what a tool does something for a prompt with when the user has not chosen
// that: of its models that are good enough the one that uses the least, or else the one
// that it has anyway.
func (h *Host) fitting(k kind, t, lead *Tool) use {
	for _, c := range h.choices(k, "small", lead) {
		if c.tool == t {
			return c.use
		}
	}
	m, effort, _ := h.uses(t)
	return use{m.ID, effort}
}

// chose is what the user has chosen for one of the two.
func (h *Host) chose(k kind, lead *Tool) (t *Tool, u use) {
	c := h.set.Hands[k.Name]
	if t = toolByID(c.Tool); t == nil {
		return nil, u
	}
	if _, there := loadOffer(t).find(c.Model); !there {
		return t, h.fitting(k, t, lead)
	}
	return t, c.use
}

// best is who makes a prompt clear when the user has not chosen anyone: another tool than
// the one that does the work, if there is one with room. A tool that they keep for
// themselves it never is.
func (h *Host) best(lead, not *Tool) (c candidate, ok bool) {
	list := slices.DeleteFunc(h.rank(writing, "small", lead), func(c candidate) bool { return c.tool == not || h.busy(c.tool) })
	if len(list) == 0 {
		return c, false
	}
	return list[max(0, slices.IndexFunc(list, func(c candidate) bool { return c.tool != lead }))], true
}

// whyBest says in a few words why agentglide takes that one and not the next best.
func (h *Host) whyBest(c candidate, w *wish) string {
	for _, o := range h.rank(writing, "small", w.lead) {
		if o.tool == c.tool || o.tool == w.lead || o.tool == w.way[1] || h.busy(o.tool) {
			continue
		}
		why := "it does this better"
		if o.price > c.price {
			why = "it uses less"
		} else if o.left < c.left {
			why = "it has more left"
		}
		return why + " than " + o.tool.Name
	}
	for _, t := range tools {
		if h.set.spares(t) && t != c.tool && t != w.lead && t != w.way[1] {
			return t.Name + " is for you only"
		}
	}
	return "nobody else can"
}

// put gives one of the two to a tool, or to nobody.
func (w *wish) put(i int, t *Tool, u use) {
	w.way[i], w.with[i], w.models[i] = t, u, ""
	if t != nil {
		m, _ := loadOffer(t).find(u.Model)
		w.models[i] = m.Name
	}
}

// hands says who makes the prompt clear and who checks it: whom the user has chosen, as
// long as that one can do it. If one cannot, it returns why.
func (h *Host) hands(w *wish) (missing []string) {
	for i, k := range prompts {
		w.put(i, nil, use{})
		if t, u := h.chose(k, w.lead); t == nil {
			continue
		} else if why := h.cannot(t, u); why == "" {
			w.put(i, t, u)
		} else {
			missing = append(missing, t.Name+" "+why+", so it does not "+pick(i == 0, "make this one clear.", "check this one."))
		}
	}
	if c, ok := h.best(w.lead, w.way[1]); ok && w.way[0] == nil {
		w.put(0, c.tool, c.use)
	}
	return missing
}

// writer is the tool that makes a prompt clear for lead.
func (h *Host) writer(lead *Tool) *Tool {
	w := wish{lead: lead}
	h.hands(&w)
	return w.way[0]
}

// improve lets the user write what they want, or begins with what they have typed
// already.
func (h *Host) improve(text string) {
	if h.wish != nil { // one at a time
		h.wished()
		return
	}
	h.words(&wish{lead: h.leads(), rough: text, typed: text})
}

func (h *Host) words(w *wish) {
	back := pick(h.front == nil, h.home, h.menu)
	missing := h.hands(w)
	if w.way[0] == nil && !slices.ContainsFunc(h.choices(writing, "small", w.lead), func(c candidate) bool { return !h.busy(c.tool) }) {
		c := &card{title: "No tool is free for this now", esc: "close", close: back,
			sub: []string{"It takes one that is signed in, has some of its limit left and is not busy with a part of your work."}}
		if w.rough != "" { // what they have written is not lost
			c.page = quoted(w.rough)
			send := func(t *Tool) {
				w.text, w.own, h.wish = w.rough, true, w
				h.fulfil(t)
			}
			c.rows = func() []row {
				if w.lead == nil {
					return h.workers("Start with your own words", send)
				}
				return []row{{label: pick(h.kid(w.lead) == nil, "Start "+w.lead.Name+" with your own words", "Send your own words to "+w.lead.Name), pick: func() { send(w.lead) }}}
			}
		}
		h.open(c)
		return
	}
	f := &field{hint: "Say in your own words what you want"}
	f.put(w.rough)
	c := &card{title: "Improve a prompt", field: f, enter: "make it clear", below: "choose tools", esc: "back", close: back}
	about := pick(w.why == "", "Your request becomes a clear prompt before any work begins.", w.why)
	c.rows = func() []row {
		c.sub = append([]string{about}, missing...)
		return h.places(w, func(i int) {
			h.who(c, w, i, func() {
				missing, c.under = h.hands(w), false
				h.card = c
				c.remake()
				h.draw()
			})
		})
	}
	c.done = func() {
		if w.way[0] == nil { // there are only tools that they keep for themselves
			c.list[0].pick()
			return
		}
		w.rough, w.why = f.String(), ""
		h.wish = w
		h.hire(w, 0, w.letter(h))
		h.wished()
	}
	h.open(c)
}

// places shows who does what for a prompt, as boxes next to each other.
func (h *Host) places(w *wish, change func(i int)) []row {
	out := []row{{label: "Choose a tool", note: "to make it clear"}, {label: "Nobody", note: "checks it"}, {label: "You choose", note: "who does the work", under: "when it is ready"}}
	for i, t := range []*Tool{w.way[0], w.way[1], w.lead} {
		if t != nil {
			u := use{}
			if i < 2 {
				u = w.with[i]
			}
			out[i] = h.handRow(t, u)
			out[i].note = []string{"makes it clear", "checks it", "does the work"}[i]
		} else {
			out[i].mark, out[i].tone = "○", bold
		}
		out[i].boxed, out[i].goesOn, out[i].pick = true, i < 2, func() { change(i) }
	}
	return out
}

// handRow is a tool with the model that it uses for something, and what is left for that.
func (h *Host) handRow(t *Tool, u use) row {
	r := h.toolRow(t, t.Name)
	if r.tool = nil; u.Model == "" {
		return r
	}
	r.under = h.called(t, u)
	if m, _ := loadOffer(t).find(u.Model); t == antigravity && !h.signedOut[t] { // its Gemini models and the others have limits of their own
		usage := h.usage(t)
		usage.Active = agyGroup(m.ID)
		if left, known := usage.left(time.Now().Unix()); known && !h.modelOut(t, m) {
			r.left, r.bar, r.right, r.ready, r.soft = left, true, " left", true, false
		}
	}
	return r
}

// who lets the user choose a tool for one of the three places, and its model. then shows
// what comes of it.
func (h *Host) who(from *card, w *wish, i int, then func()) {
	back := func() { h.card = from; from.remake(); h.draw() }
	if i == 2 {
		h.whoWorks(w, back, then)
		return
	}
	k := prompts[i]
	c := &card{title: pick(i == 0, "Who makes your prompt clear?", "Who checks your prompt?"), esc: "back", close: back,
		sub: []string{pick(i == 0, "It reads your project and writes the prompt.", "It compares the prompt with your words and your project.") + " Your choice stays."}}
	keep := func(who hand) {
		if h.set.Hands == nil {
			h.set.Hands = map[string]hand{}
		}
		if h.set.Hands[k.Name] = who; who.Tool == "" {
			delete(h.set.Hands, k.Name)
		}
		if other := prompts[1-i].Name; who.Tool != "" && h.set.Hands[other].Tool == who.Tool { // nobody checks their own prompt
			delete(h.set.Hands, other)
		}
		h.set.save()
		then()
	}
	c.rows = func() (out []row) {
		now, with := h.chose(k, w.lead)
		first := row{mark: "○", label: "Nobody", note: "you read it yourself"}
		if i == 0 {
			first = row{mark: "✦", label: app + " chooses", note: "nobody has room now"}
			if b, ok := h.best(w.lead, w.way[1]); ok {
				first.note = b.tool.Name + " now, " + h.whyBest(b, w)
			}
		}
		if first.tone, first.pick = green, func() { keep(hand{}) }; now == nil {
			first.mark = "✓"
		}
		out = append(out, first)
		for _, t := range tools {
			u := with
			if t != now {
				u = h.fitting(k, t, w.lead)
			}
			r := h.handRow(t, u)
			if t == now {
				r.mark = "✓"
			}
			if h.set.spares(t) {
				r.note = "for you only"
			}
			if why := h.cannot(t, u); why != "" {
				r.off, r.under = true, ""
				if h.busy(t) {
					r.note = strings.TrimPrefix(why, "is ")
				}
			} else if i == 1 && h.set.Hands[writing.Name].Tool == t.ID {
				r.off, r.note, r.under = true, "makes it clear", ""
			} else if i == 1 && t == w.way[0] { // if they take it, somebody else makes it clear
				r.note = "makes it clear now"
			}
			r.pick = func() {
				if len(loadOffer(t).Models) == 0 {
					keep(hand{Tool: t.ID})
					return
				}
				c.chose = true
				h.modelCard(t, pick(i == 0, "Only to make prompts clear.", "Only to check prompts."), u, func() { h.card = c; c.remake(); h.draw() }, func(u use) { keep(hand{t.ID, u}) })
			}
			out = append(out, r)
		}
		return out
	}
	c.first = func(list []row) int {
		return max(0, slices.IndexFunc(list, func(r row) bool { return r.mark == "✓" && !r.off }))
	}
	h.open(c)
}

// whoWorks lets them say who does the work in the end. That is for this prompt only.
func (h *Host) whoWorks(w *wish, back, then func()) {
	c := &card{title: "Who does the work?", sub: []string{"It gets the prompt when it is ready."}, esc: "back", close: back}
	c.rows = func() []row {
		list := h.workers("", func(t *Tool) {
			take := func() { w.lead = t; then() }
			if h.kid(t) != nil || len(loadOffer(t).Models) == 0 || t.path() == "" {
				take()
				return
			}
			h.models(c, t, take)
		})
		for i, t := range tools {
			if t == w.lead {
				list[i].mark = "✓"
			}
			list[i].off = list[i].off || t.path() == ""
		}
		if h.atWork() == nil {
			list = append([]row{{mark: pick(w.lead == nil, "✓", "○"), tone: green, label: "Decide later", note: "when your prompt is ready", pick: func() { w.lead = nil; then() }}}, list...)
		}
		return list
	}
	c.first = func(list []row) int {
		return max(0, slices.IndexFunc(list, func(r row) bool { return r.mark == "✓" }))
	}
	h.open(c)
}

// workers are the tools that could do the work, as answers on a card.
func (h *Host) workers(head string, do func(*Tool)) (out []row) {
	here := h.atWork()
	for i, t := range tools {
		r, k := h.toolRow(t, t.Name), h.kid(t)
		switch {
		case k != nil && k.paused:
			r.note, r.off = "paused", true
		case k != nil:
			r.note = pick(k == here, "you are here", k.how())
		}
		if r.pick = func() { do(t) }; i == 0 {
			r.head = head
		}
		out = append(out, r)
	}
	return out
}

// stops are the places on its way, for the picture.
func (w *wish) stops(h *Host) []stop {
	out := []stop{{name: "You", at: past, does: []string{"your words"}}}
	idle := w.stage == wishWorks && w.kids[w.at] != nil && w.kids[w.at].asksNow()
	if idle || w.stage == wishAsks {
		out[0].at, out[0].way, out[0].does = now, comesBack, []string{"your turn"}
	}
	for i, t := range w.way {
		if t == nil {
			continue
		}
		s := stop{name: t.Name, tool: t, does: []string{pick(i == 0, "makes it clear", "checks it"), w.models[i]}}
		if w.done[i] {
			s.at, s.does[0] = past, pick(i == 0, "made it clear", "checked it")
		} else if k := w.kids[i]; w.stage == wishWorks && w.at == i {
			if s.at, s.idle = now, idle; idle {
				s.act = "asks you"
			} else if k != nil && k.piece != nil {
				s.act = strings.TrimSpace(stopwatch(k.piece.took()) + "  " + k.act)
			}
		}
		out = append(out, s)
	}
	if w.lead == nil {
		return append(out, stop{name: "You choose", does: []string{"who does it"}})
	}
	last := stop{name: w.lead.Name, tool: w.lead, does: []string{"does it"}}
	if m, _, ok := h.uses(w.lead); ok {
		last.does = append(last.does, m.Name)
	}
	return append(out, last)
}

// hire lets one of the two do something for the prompt. One that is still open has
// everything else in mind.
func (h *Host) hire(w *wish, i int, letter string) {
	w.stage, w.at, w.why, w.done[i] = wishWorks, i, "", false
	whole := letter
	if i == 0 && w.text != "" {
		whole = w.task("change a prompt for "+w.who()+" that was made from a rough request of the user's.") + letter
		for _, q := range w.asks {
			q.told = q.said
		}
	}
	if k := w.kids[i]; k != nil && !k.ended && k.then == nil && k.errand != nil {
		k.errand.Task = whole // in case another one has to finish this
		w.doing = k.errand
		h.post(k, mail{text: letter})
		return
	}
	e := &errand{ID: fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid()), Title: "prompt “" + short(w.rough, 34) + "”",
		Size: "small", Task: whole, kind: prompts[i], only: w.way[i], with: w.with[i]}
	if w.lead != nil {
		e.From = w.lead.ID
	}
	e.then = func(c *child, said string) { h.heard(w, i, c, said) }
	w.doing, w.quiet = e, true
	h.give(e)
	w.kids[i], w.quiet = h.doer(e), false
}

// takes notes who has it: it can be another one than was asked at first.
func (h *Host) takes(w *wish, i int, k *child) {
	w.kids[i], w.way[i] = k, k.tool.real()
	if k.errand != nil {
		w.with[i] = k.errand.with
	}
	if m, _, ok := h.uses(k.tool); ok {
		w.models[i] = m.Name
	}
}

func (h *Host) doer(e *errand) *child {
	for _, k := range h.kids {
		if e != nil && k.errand == e {
			return k
		}
	}
	return nil
}

var (
	promptIn  = regexp.MustCompile(`(?s)^.*<prompt>\s*(.*?)\s*(?:</prompt>|<questions>|<changes>|$)`)
	asksIn    = regexp.MustCompile(`(?s)^.*<questions>\s*(.*?)\s*(?:</questions>|$)`)
	changesIn = regexp.MustCompile(`(?s)^.*<changes>\s*(.*?)\s*(?:</changes>|$)`)
	asksLine  = regexp.MustCompile(`^\s*(\d+[.)]\s*.+|[^-*•\s].*[?？]\**)\s*$`)
	number    = regexp.MustCompile(`^\d+[.)]\s*`)
	itemLine  = regexp.MustCompile(`^\s*[-*•]\s+(.+?)\s*$`)
)

func inside(part *regexp.Regexp, s string) string {
	if m := part.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// questions reads what the writer wants to know. More than three help nobody.
func questions(s string) (out []*question) {
	for _, l := range strings.Split(inside(asksIn, s), "\n") {
		if m := asksLine.FindStringSubmatch(l); m != nil {
			out = append(out, &question{text: strings.Trim(number.ReplaceAllString(m[1], ""), "*")})
		} else if m := itemLine.FindStringSubmatch(l); m != nil && len(out) > 0 && len(out[len(out)-1].answers) < 4 {
			q := out[len(out)-1]
			q.answers = append(q.answers, short(strings.Trim(m[1], "*"), 60))
			q.used = q.answers[0]
		}
	}
	return out[:min(3, len(out))]
}

// heard takes in what has come of a step.
func (h *Host) heard(w *wish, i int, c *child, said string) {
	if h.wish != w {
		if c != nil {
			h.drop(c)
		}
		return
	}
	shown := h.card != nil && h.card == w.card
	who := w.way[i].Name
	if c != nil {
		h.takes(w, i, c)
		who = c.tool.Name
	}
	text := Redact(clean(inside(promptIn, said)))
	switch {
	case text != "":
		w.done[i] = true
		if w.text, w.stage = text, wishReady; i == 1 {
			w.fixes = Redact(clean(inside(changesIn, said)))
			break
		}
		w.fixes = ""
		w.asks = slices.DeleteFunc(w.asks, func(q *question) bool { return q.said == "" }) // they were about the prompt before
		for _, q := range w.asks {
			q.used = pick(q.told == "", q.used, q.told)
		}
		for _, q := range questions(clean(said)) {
			if !slices.ContainsFunc(w.asks, func(o *question) bool { return o.text == q.text }) { // nobody has to answer twice
				w.asks = append(w.asks, q)
			}
		}
		w.goOn(h)
	case c == nil: // said is the reason
		w.why = pick(said == "", who+" did not finish.", said)
	default:
		w.why = who + " did not give an answer that can be used."
	}
	if text == "" {
		if w.stage = wishWords; w.text != "" {
			w.stage, w.done[0] = pick(w.open() < len(w.asks), wishAsks, wishReady), true
			w.why += pick(i == 0, " This is the prompt from before.", " So the prompt is not checked.")
		}
	}
	if w.quiet {
		return
	}
	if shown {
		h.wished()
	} else if w.stage == wishWorks { // the next one has it now
	} else if w.waits() {
		w.kids[i].news = c != nil
	} else {
		h.say(yellow, "Your prompt is not ready: %s", w.why)
	}
	if h.set.Sound && !shown && w.stage != wishWorks {
		h.tty.add("\a")
	}
}

// goOn takes the next step: a question for the user, or their answers for the writer if
// the prompt does not go by them yet, or the check if they want one.
func (w *wish) goOn(h *Host) {
	switch w.stage = wishReady; {
	case w.open() < len(w.asks):
		w.stage = wishAsks
	case w.loose():
		w.done[1] = false
		h.hire(w, 0, w.answersLetter())
	case w.way[1] != nil && !w.done[1]:
		h.hire(w, 1, w.checkLetter())
	}
}

// reply takes in what the user says to a question, also when they have answered it
// before.
func (h *Host) reply(w *wish, q *question, answer string) {
	if answer != q.said {
		q.said = answer
		switch {
		case w.stage != wishWorks:
			w.goOn(h)
		case w.at == 1: // a check that goes by the answer before helps nobody any more
			h.cancel(w.doing)
			w.kids[1] = nil
			w.goOn(h)
		} // the writer gets it as soon as it is done with what it has
	}
	h.wished()
}

// forget closes the tools that have worked on it.
func (h *Host) forget() {
	w := h.wish
	h.wish = nil
	h.cancel(w.doing)
	for _, k := range w.kids {
		if k != nil && !k.ended && k.then == nil {
			h.drop(k)
		}
	}
}

// wished shows how far it is.
func (h *Host) wished() {
	w := h.wish
	if w == nil {
		h.away()
		return
	}
	for i, k := range w.kids {
		if k != nil { // it says so until the prompt is sent
			k.news = i == w.at && w.waits()
		}
	}
	c := &card{esc: "later", close: h.away}
	c.art = func(t theme, in int) [][]span { return track(t, in, w.stops(h)) }
	switch w.card = c; w.stage {
	case wishWords: // from the start, with a tool that has not heard of it
		h.forget()
		h.words(w)
		return
	case wishWorks:
		h.beingDone(w, c)
	case wishAsks:
		c.title = w.way[0].Name + " asks you"
		h.toAnswer(w, c, w.open())
	default:
		h.toSend(w, c)
	}
	h.open(c)
}

// quoted shows the user's own words, or how they begin.
func quoted(words string) func(in int) []string {
	return func(in int) (out []string) {
		for _, l := range wrap("“"+words+"”", in) {
			out = append(out, soft(l))
		}
		if len(out) > 4 {
			out = append(out[:3], soft("…"))
		}
		return out
	}
}

// beingDone is while somebody works on it. The user has nothing to choose then, unless
// that one asks something.
func (h *Host) beingDone(w *wish, c *card) {
	c.esc = "close"
	c.page = func(in int) []string {
		out := quoted(w.rough)(in)
		if c.live {
			out = append(out, "")
			for _, l := range wrap("You can close this. You hear when it is ready.", in) {
				out = append(out, soft(l))
			}
		}
		return out
	}
	if n := len(w.asks); n > 0 {
		c.arrows, c.goes = "←", pick(n == 1, "change your answer", "change an answer")
	}
	c.side = w.back(h)
	c.stop = func() { // what was there before comes back: their words, or the prompt
		h.cancel(w.doing)
		w.kids[w.at] = nil
		h.heard(w, w.at, nil, "You have stopped it.")
	}
	c.rows = func() []row {
		if c.sub = nil; w.at == 0 && slices.ContainsFunc(w.asks, func(q *question) bool { return q.said != q.told }) {
			c.sub = []string{"Your new answer goes in next."}
		}
		k := h.doer(w.doing)
		if k != nil {
			h.takes(w, w.at, k)
			h.follow(k)
		}
		c.title = w.way[w.at].Name + pick(w.at == 0, " makes your prompt clear", " checks your prompt")
		if c.live = k == nil || !k.asksNow(); c.live {
			return nil
		}
		return []row{{mark: "●", tone: k.tool.Colour, label: "Answer " + k.tool.Name, note: "it asks you something", hot: true, pick: func() { h.glance(k, h.wished) }}}
	}
}

// toAnswer is question i for the user, to answer it or to answer it again.
func (h *Host) toAnswer(w *wish, c *card, i int) {
	q, from := w.asks[i], h.wished
	if q.said != "" {
		from = c.close
		c.first = func(list []row) int {
			return max(0, slices.IndexFunc(list, func(r row) bool { return r.mark == "✓" }))
		}
	}
	c.corner = pick(len(w.asks) > 1, fmt.Sprintf("%d of %d", i+1, len(w.asks)), "")
	c.page = func(in int) (out []string) {
		for _, l := range wrap(q.text, in) {
			out = append(out, strong(l))
		}
		return out
	}
	c.rows = func() (out []row) {
		own := q.said // if it is none of these
		for j, a := range q.answers {
			r := row{label: a, note: pick(j == 0, "suggested", ""), pick: func() { h.reply(w, q, a) }}
			if a == q.said {
				r.mark, r.tone, own = "✓", green, ""
			}
			out = append(out, r)
		}
		r := row{label: pick(len(q.answers) == 0, "Write your answer", "Something else"), note: "in your own words", pick: func() {
			h.write(q.text, "Your answer", "answer", func(s string) { h.reply(w, q, s) }, func() { h.show(w, i, from) }).put(own)
			h.draw()
		}}
		if own != "" {
			r.mark, r.tone, r.note = "✓", green, "“"+short(own, 40)+"”"
		}
		if out = append(out, r); q.said == "" {
			list := w.given(h, from)
			if len(list) > 0 {
				list[0].head, list[0].corner = "Your answers", "enter to change"
			}
			out = append(out, list...)
		}
		return out
	}
	switch before, after := i > 0, q.said != "" && i+1 < len(w.asks); {
	case before && after:
		c.arrows, c.goes = "← →", "questions"
	case before:
		c.arrows, c.goes = "←", fmt.Sprintf("question %d", i)
	case after:
		c.arrows, c.goes = "→", fmt.Sprintf("question %d", i+2)
	}
	c.side = func(by int) {
		if i+by >= 0 && i+by <= w.open() {
			h.show(w, i+by, from)
		}
	}
}

// show goes to question i. One that has an answer can be answered again. After the last
// one comes what is done with the answers.
func (h *Host) show(w *wish, i int, from func()) {
	if i == w.open() {
		h.wished()
		return
	}
	c := &card{title: "Change your answer", esc: "back", close: from}
	h.toAnswer(w, c, i)
	h.open(c)
}

// given lists what the user has answered, with the way back to each question.
func (w *wish) given(h *Host, from func()) (out []row) {
	most := 0
	for i, q := range w.asks {
		if q.said != "" {
			out = append(out, row{mark: fmt.Sprint(i + 1), tone: faint, label: q.text, note: short(q.said, 60), pick: func() { h.show(w, i, from) }})
			most = max(most, width(out[len(out)-1].note))
		}
	}
	for i := range out { // what they have said matters more here than what they were asked
		out[i].needs = most
	}
	return out
}

// answers is the same as a card. If there is only one, it is the question itself.
func (w *wish) answers(h *Host) {
	if len(w.asks) == 1 {
		h.show(w, 0, h.wished)
		return
	}
	h.open(&card{title: "Your answers", enter: "change", esc: "back", close: h.wished, rows: func() []row {
		return w.given(h, func() { w.answers(h) })
	}})
}

// back is the way there from what comes after the questions.
func (w *wish) back(h *Host) func(by int) {
	return func(by int) {
		if by < 0 && len(w.asks) > 0 {
			w.answers(h)
		}
	}
}

// write lets the user write something, and goes on with it.
func (h *Host) write(title, hint, enter string, then func(string), back func()) *field {
	f := &field{hint: hint}
	h.open(&card{title: title, field: f, enter: enter, esc: "back", close: back, done: func() { then(f.String()) }})
	return f
}

// toSend shows the prompt.
func (h *Host) toSend(w *wish, c *card) {
	c.title = "Your prompt is ready"
	c.page = w.page
	c.side = w.back(h)
	c.first = h.lastUsed
	if w.why != "" {
		c.sub = []string{w.why}
	}
	c.rows = func() (out []row) {
		if w.lead == nil {
			out = h.workers("Who does the work?", h.fulfil)
		} else {
			r := row{mark: "●", tone: w.lead.Colour, label: "Start " + w.lead.Name + " with it", pick: func() { h.fulfil(w.lead) }}
			if to := h.holder(h.kid(w.lead)); to != nil {
				r = row{mark: "●", tone: to.tool.Colour, label: "Send it to " + to.tool.Name, note: pick(to.state == "working", "as soon as it is done with its work", "it begins at once"), pick: func() { h.fulfil(to.tool) }}
			}
			out = []row{r, {label: "Give it to another tool", pick: func() { h.otherTool(w) }}}
		}
		then := len(out)
		if t, u := h.checksBy(w); t != nil && !w.done[1] {
			out = append(out, row{mark: "●", tone: t.Colour, label: "Let " + t.Name + " check it", note: "against your words and the project", pick: func() {
				w.put(1, t, u)
				h.hire(w, 1, w.checkLetter())
				h.wished()
			}})
		}
		if n := len(w.asks); n > 0 {
			r := row{label: "Change an answer", note: fmt.Sprintf("you gave %d", n), pick: func() { w.answers(h) }}
			if n == 1 {
				r.label, r.note = "Change your answer", "“"+short(w.asks[0].said, 40)+"”"
			}
			out = append(out, r)
		}
		out = append(out,
			row{label: "Change something", note: "say it in your own words", pick: func() {
				h.write("What should be different?", "Say it in your own words", "tell "+w.way[0].Name, func(s string) {
					w.own, w.done[1] = true, false
					h.hire(w, 0, w.changeLetter(s))
					h.wished()
				}, h.wished)
			}},
			row{label: "Edit the text", note: "by hand", pick: func() {
				h.write("Edit the prompt", "", "done", func(s string) {
					w.text, w.own = s, true
					h.wished()
				}, h.wished).put(w.text)
				h.draw()
			}},
			row{label: "Throw it away", pick: func() { h.forget(); h.away() }})
		out[then].gap = true
		return out
	}
}

// checksBy is who could check the prompt: the one that the user has chosen for that, or
// the best one. It is not the one who wrote it, nor the one who is to follow it.
func (h *Host) checksBy(w *wish) (*Tool, use) {
	if t, u := h.chose(proving, w.lead); t != nil && t != w.way[0] && h.cannot(t, u) == "" {
		return t, u
	}
	for _, c := range h.choices(proving, "small", w.lead) {
		if c.tool != w.way[0] && c.tool != w.lead && !h.busy(c.tool) {
			return c.tool, c.use
		}
	}
	return nil, use{}
}

func (h *Host) otherTool(w *wish) {
	h.open(&card{title: "Who does the work?", esc: "back", close: h.wished, first: firstUsable, rows: func() []row {
		return slices.DeleteFunc(h.workers("", h.fulfil), func(r row) bool { return r.label == w.lead.Name })
	}})
}

// The user's own words go with a prompt, and stay its name in the menus.
const ownStart, ownEnd = "In my own words: “", "” Where the two differ, my own words count."

var ownWords = regexp.MustCompile(`(?s)\n\n` + ownStart + `(.*)` + regexp.QuoteMeta(ownEnd))

// fulfil sends the prompt to the tool that does the work.
func (h *Host) fulfil(t *Tool) {
	w := h.wish
	m := mail{text: w.text}
	if !w.own { // or their words are older than the prompt
		m.text += "\n\n" + ownStart + w.rough + ownEnd
	}
	if w.loose() {
		m.text += "\n"
		for _, q := range w.asks {
			if q.loose() {
				m.text += "\nAsked “" + q.text + "”, I say: “" + q.said + "”"
			}
		}
	}
	h.ready(t, func() {
		h.forget()
		to := h.kid(t)
		if to != nil {
			h.visit(to)
		}
		for _, k := range h.kids { // what they had begun to type there is in it now
			if w.typed == "" || k.typed.lost || k.typed.String() != w.typed || k != to && k.state == "blocked" {
				continue
			}
			if k == to {
				h.erase(k, func() { h.post(to, m) })
				return
			}
			h.erase(k, func() {})
		}
		switch {
		case to != nil:
			h.post(to, m)
		case h.atWork() != nil: // the one that is open keeps its own work
			h.task(t, m)
		default:
			c, err := h.start(t, launch{mail: m})
			if err != nil {
				h.failed(t, err.Error())
				return
			}
			h.visit(c)
		}
	})
}

// erase takes what the user has typed out of a tool's input line again.
func (h *Host) erase(c *child, then func()) {
	n := len(c.typed.text) // wherever the cursor is, what is after it goes first and then the rest
	c.write([]byte(strings.Repeat("\x1b[3~", n) + strings.Repeat("\x7f", n)))
	c.typed.clear()
	c.draft = false
	h.after(300*time.Millisecond, then)
}

var partLine = regexp.MustCompile(`^(?:#+\s*|\*\*)?(\p{L}[\p{L} ]{2,15}?)(?:\*\*)?:(?:\*\*)?(?:\s+(.*)|)$`)

// page lays the prompt out: its parts in one column, what they say in another.
func (w *wish) page(in int) (out []string) {
	const names = 13
	name := ""
	in = max(in, names+20)
	put := func(l string) {
		hang := ""
		if itemLine.MatchString(l) {
			hang = "  "
		}
		for i, l := range wrap(strings.TrimSpace(l), in-names-len(hang)) {
			out = append(out, strong(fit(name, names))+pick(i > 0, hang, "")+l)
			name = ""
		}
	}
	for _, l := range strings.Split(w.text, "\n") {
		if m := partLine.FindStringSubmatch(l); m != nil && len(strings.Fields(m[1])) <= 3 {
			if name != "" {
				out = append(out, strong(name))
			}
			if name = m[1]; m[2] != "" {
				put(m[2])
			}
		} else if strings.TrimSpace(l) != "" {
			put(l)
		}
	}
	if w.done[1] {
		out = append(out, "", soft(w.way[1].Name+pick(w.fixes == "", " has checked it. Nothing had to be changed.", " has checked it and changed this:")))
		for _, l := range strings.Split(w.fixes, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				for _, l := range wrap(l, in) {
					out = append(out, soft(l))
				}
			}
		}
	}
	return out
}

// What the others get to read.

const promptForm = `<prompt>
Goal: what is wanted, and what it is for
Context: the files that it is about, with their paths, and an example in the project to follow
Constraints: what has to stay as it is, and what not to do
Done when: what has to be true then, and the commands that show it
</prompt>`

// who is to follow the prompt.
func (w *wish) who() string {
	if w.lead == nil {
		return "another tool"
	}
	return w.lead.Name
}

func (w *wish) task(does string) string {
	return helperStart + w.who() + ", which works in this folder: you " + does + " You do not do the work itself, and you change no file.\n\n" +
		"The request, in the user's own words:\n\n“" + w.rough + "”\n\n"
}

func (w *wish) letter(h *Host) string {
	s := w.task("turn a rough request of the user's into a prompt that " + w.who() + " can follow without guessing.")
	if c := h.atWork(); c != nil {
		if past, from := gather(h.record(c), 0); !past.Empty() {
			s += "What was done here before is in `" + letter(h.cwd, "work", Brief(past, from, h.cwd, nil, false)) + "`. Read it if the request builds on that. Do not name this file in the prompt.\n\n"
		}
	}
	return s + "First look at the project: find the files that the request is about, how similar things are done here, and how the result can be checked. " +
		"Compare what the user says with the code. Look on the web only if it depends on something outside of this project, such as the current version of a library.\n\n" +
		"Then write the prompt, in the user's language and in at most 250 words, for somebody who knows nothing of this conversation:\n\n" + promptForm + "\n\n" +
		"Keep to what the user wants. If you think that something more would be good, such as another order or a new option, do not put it into the prompt: ask, or leave it out. " +
		"State nothing as a fact that you have not seen. A small request needs a short prompt.\n\n" +
		"If something is open that changes the result, and only the user can say it, add up to three questions, each with two to four answers of at most six words. " +
		"First comes the answer that you have used in the prompt. If nothing is open, leave this out:\n\n" +
		"<questions>\n1. The question?\n- first answer\n- second answer\n</questions>\n\nEnd with these parts, and write nothing after them."
}

func (w *wish) answersLetter() string {
	s := "The prompt so far:\n\n<prompt>\n" + w.text + "\n</prompt>\n\nYour questions, and what the user has answered:\n"
	for i, q := range w.asks {
		s += fmt.Sprintf("\n%d. %s\n%s", i+1, q.text, q.said) +
			pick(q.told == "" || q.told == q.said, "", " (the user has changed this, before it was “"+q.told+"”)") + "\n"
	}
	return s + "\nWrite the whole prompt again with that, in the same form between <prompt> and </prompt>. Ask nothing more."
}

// asked tells what the user has answered, all of it or only what the prompt does not go
// by yet.
func (w *wish) asked(all bool) (s string) {
	for _, q := range w.asks {
		if q.loose() || all && q.said != "" {
			s += "Asked “" + q.text + "”, the user said: “" + q.said + "”\n\n"
		}
	}
	return s
}

func (w *wish) changeLetter(s string) string {
	return "The prompt is now:\n\n<prompt>\n" + w.text + "\n</prompt>\n\n" + w.asked(false) + "The user wants this to be different: “" + s + "”\n\n" +
		"Write the whole prompt again with that, in the same form between <prompt> and </prompt>. Ask only if you cannot go on without it."
}

func (w *wish) checkLetter() string {
	s := w.task("check a prompt before "+w.who()+" follows it.") + w.asked(true)
	return s + "The prompt that " + w.way[0].Name + " has written from it:\n\n<prompt>\n" + w.text + "\n</prompt>\n\n" +
		"Compare it with the project and with the user's words. Are the files and the commands there, and is what it says about them right? " +
		"Is a wish of the user's missing, or one in it that they do not have? Would the check at the end show that it is done? " +
		"Correct only what is wrong or missing, and keep it as short as it is.\n\n" +
		"End with the whole prompt as it should be, in the same form, and with what you have changed, one line for each. If all is right, repeat the prompt and leave the second part empty:\n\n" +
		"<prompt>\n…\n</prompt>\n<changes>\n- …\n</changes>"
}
