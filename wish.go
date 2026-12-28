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
	lead   *Tool     // who does it in the end
	way    [2]*Tool  // who makes it clear, and who checks that; nil is nobody
	models [2]string // with what
	stage  int
	at     int       // which of the two is at work, or was last
	kids   [2]*child // they stay open until it is sent, for changes
	done   [2]bool
	doing  *errand
	text   string     // the prompt, as it is now
	fixes  string     // what the check has changed
	asks   []question // what only the user can say
	said   []string   // and what they have said
	loose  bool       // which is not in the prompt yet
	own    bool       // they have changed the prompt since
	why    string     // the last step did not work, and this is the reason
	quiet  bool       // whoever has asked for a step shows what comes of it
	card   *card      // where it is shown
}

type question struct {
	text    string
	answers []string
}

const (
	wishWords = iota // the user writes
	wishWorks
	wishAsks
	wishReady
)

// What it takes to write such a prompt, and to find what is wrong with one.
var writing, proving = kind{Name: "prompt", Need: 45}, kind{Name: "prompt check", Need: 53, Skill: checking}

// waits is whether it is the user's turn.
func (w *wish) waits() bool { return w != nil && (w.stage == wishAsks || w.stage == wishReady) }

// says tells them so in a few words.
func (w *wish) says() string {
	if w.stage == wishAsks {
		return w.way[0].Name + " has a question for your prompt"
	}
	return "Your prompt is ready"
}

func (w *wish) has(c *child) bool { return w != nil && c != nil && slices.Contains(w.kids[:], c) }

// pending is whether a prompt waits for the user, with no open tool that stands for it.
// Something that o asks comes first.
func (h *Host) pending(o *child) bool {
	return h.wish.waits() && (o == nil || o.how() != needsYou) && !slices.ContainsFunc(h.kids, func(k *child) bool { return h.wish.has(k) && k.then == nil })
}

// leads is the tool that has the user's work, or would get it.
func (h *Host) leads() *Tool {
	c := h.front
	if c != nil && c.tool.of != nil {
		c = h.latest()
	}
	if c != nil {
		return h.holder(c).tool.real()
	}
	used := ""
	readJSON(lastPath(), &used)
	for _, kept := range []bool{false, true} { // what the user keeps for themselves only if there is nothing else
		for _, t := range append([]*Tool{toolByID(used)}, tools...) {
			if t != nil && h.set.spares(t) == kept {
				if _, _, _, usable := h.remains(t); usable {
					return t
				}
			}
		}
	}
	return claude
}

// plan is a way for a prompt: who makes it clear and who checks that, with their models.
type plan struct {
	way    [2]*Tool
	models [2]string
}

func (p plan) String() string {
	var names []string
	for _, t := range p.way {
		if t != nil {
			names = append(names, t.ID)
		}
	}
	return strings.Join(names, "+")
}

// kept counts the tools in it that the user keeps for themselves.
func (h *Host) kept(p plan) (n int) {
	for _, t := range p.way {
		if t != nil && h.set.spares(t) {
			n++
		}
	}
	return n
}

// plans lists the ways that there are now, the best first. It is another tool than the
// one that does the work. Where there is none, that one does it, in a session of its own.
// Tools that the user keeps for themselves are there to choose, and come last.
func (h *Host) plans(lead *Tool) (out []plan) {
	free := func(k kind, own bool) (list []candidate) {
		for _, c := range h.choices(k, "small", lead) {
			if (c.tool == lead) == own && !h.busy(c.tool) && !slices.ContainsFunc(list, func(o candidate) bool { return o.tool == c.tool }) {
				list = append(list, c)
			}
		}
		return list
	}
	writers, checkers := free(writing, false), free(proving, false)
	if len(writers) == 0 || h.set.spares(writers[0].tool) {
		writers = append(free(writing, true), writers...)
	}
	for _, w := range writers {
		out = append(out, plan{[2]*Tool{w.tool}, [2]string{w.name}})
		for _, c := range checkers {
			if c.tool != w.tool {
				out = append(out, plan{[2]*Tool{w.tool, c.tool}, [2]string{w.name, c.name}})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b plan) int { return h.kept(a) - h.kept(b) })
	return out
}

// usual is which of these ways to begin with: the one that the user has chosen the last
// time, if it is there and has no tool that they keep for themselves, or the best one.
func (h *Host) usual(ways []plan) int {
	return max(0, slices.IndexFunc(ways, func(p plan) bool { return p.String() == h.set.Way && h.kept(p) == 0 }))
}

// writer is the tool that makes a prompt clear for lead.
func (h *Host) writer(lead *Tool) *Tool {
	if ways := h.plans(lead); len(ways) > 0 {
		return ways[h.usual(ways)].way[0]
	}
	return nil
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
	ways := h.plans(w.lead)
	if len(ways) == 0 {
		c := &card{title: "No tool is free for this now", esc: "close", close: back,
			sub: []string{"It takes one that is signed in, has some of its limit left and is not busy with a part of your work."}}
		if w.rough != "" { // what they have written is not lost
			c.page = quoted(w.rough)
			c.rows = func() []row {
				return []row{{label: pick(h.kid(w.lead) == nil, "Start "+w.lead.Name+" with your own words", "Send your own words to "+w.lead.Name), pick: func() {
					w.text, w.own, h.wish = w.rough, true, w
					h.fulfil(w.lead)
				}}}
			}
		}
		h.open(c)
		return
	}
	i := h.usual(ways)
	f := &field{hint: "Say in your own words what you want"}
	f.put(w.rough)
	c := &card{title: "Improve a prompt", field: f, enter: "make it clear", esc: "back", close: back,
		sub: []string{pick(w.why == "", "Another tool looks at your project and makes your request clear, before any work begins.", w.why)}}
	take := func() { w.way, w.models = ways[i].way, ways[i].models }
	take()
	c.art = func(t theme, in int) [][]span { return track(t, in, w.stops(h)) }
	if len(ways) > 1 {
		c.tabs = "who does it"
		c.tab = func() {
			i = (i + 1) % len(ways)
			take()
		}
	}
	c.done = func() {
		if way := ways[i].String(); way != h.set.Way && h.kept(ways[i]) == 0 { // one that they keep they choose each time
			h.set.Way = pick(i == 0, "", way)
			h.set.save()
		}
		w.rough, w.why = f.String(), ""
		h.wish = w
		h.hire(w, 0, w.letter(h))
		h.wished()
	}
	h.open(c)
}

// stops are the places on its way, for the picture.
func (w *wish) stops(h *Host) []stop {
	out := []stop{{name: "You", at: past, does: []string{pick(w.stage == wishWords, "in your words", "your words")}}}
	if w.stage == wishWords {
		out[0].at = now
	} else if w.stage == wishAsks {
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
			s.at = now
			if k != nil && k.piece != nil {
				s.act = strings.TrimSpace(stopwatch(k.piece.took()) + "  " + k.act)
			}
		}
		out = append(out, s)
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
		whole = w.task("change a prompt for "+w.lead.Name+" that was made from a rough request of the user's.") + letter
	}
	if k := w.kids[i]; k != nil && !k.ended && k.then == nil && k.errand != nil {
		k.errand.Task = whole // in case another one has to finish this
		w.doing = k.errand
		h.post(k, mail{text: letter})
		return
	}
	e := &errand{ID: fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid()), From: w.lead.ID, Title: "prompt “" + short(w.rough, 34) + "”",
		Size: "small", Task: whole, kind: pick(i == 0, writing, proving), only: w.way[i]}
	e.then = func(c *child, said string) { h.heard(w, i, c, said) }
	w.doing, w.quiet = e, true
	h.give(e)
	w.kids[i], w.quiet = h.doer(e), false
}

// takes notes who has it: it can be another one than was asked at first.
func (h *Host) takes(w *wish, i int, k *child) {
	w.kids[i], w.way[i] = k, k.tool.real()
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
func questions(s string) (out []question) {
	for _, l := range strings.Split(inside(asksIn, s), "\n") {
		if m := asksLine.FindStringSubmatch(l); m != nil {
			out = append(out, question{text: strings.Trim(number.ReplaceAllString(m[1], ""), "*")})
		} else if m := itemLine.FindStringSubmatch(l); m != nil && len(out) > 0 && len(out[len(out)-1].answers) < 4 {
			q := &out[len(out)-1]
			q.answers = append(q.answers, short(strings.Trim(m[1], "*"), 60))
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
		w.loose = false
		if w.asks, w.said, w.fixes = questions(clean(said)), nil, ""; len(w.asks) > 0 {
			w.stage = wishAsks
		} else {
			w.forward(h)
		}
	case c == nil: // said is the reason
		w.why = pick(said == "", who+" did not finish.", said)
	default:
		w.why = who + " did not give an answer that can be used."
	}
	if text == "" {
		if w.stage = wishWords; w.text != "" {
			w.stage, w.done[0] = wishReady, true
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
	if h.set.Sound && !shown {
		h.tty.add("\a")
	}
}

// forward gives a clear prompt to the one who checks it, if the user wants that.
func (w *wish) forward(h *Host) {
	if w.way[1] != nil && !w.done[1] {
		h.hire(w, 1, w.checkLetter())
	}
}

// forget closes the tools that have worked on it.
func (h *Host) forget() {
	w := h.wish
	h.wish = nil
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
	c := &card{esc: "later", close: h.away, live: w.stage == wishWorks}
	c.art = func(t theme, in int) [][]span { return track(t, in, w.stops(h)) }
	switch w.card = c; w.stage {
	case wishWords: // from the start, with a tool that has not heard of it
		h.forget()
		h.words(w)
		return
	case wishWorks:
		h.beingDone(w, c)
	case wishAsks:
		h.toAnswer(w, c)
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

// beingDone is while somebody works on it.
func (h *Host) beingDone(w *wish, c *card) {
	c.esc = "close"
	c.page = quoted(w.rough)
	c.rows = func() (out []row) {
		k := h.doer(w.doing)
		if k != nil {
			h.takes(w, w.at, k)
			h.follow(k)
		}
		c.title = w.way[w.at].Name + pick(w.at == 0, " makes your prompt clear", " checks your prompt")
		if k != nil && k.asksNow() {
			out = append(out, row{mark: "●", tone: k.tool.Colour, label: "Answer " + k.tool.Name, note: "it asks you something", hot: true, pick: func() { h.glance(k) }})
		}
		return append(out, row{label: pick(h.front == nil, "Back to the start", "Go on working"), note: "you hear when it is ready", pick: h.away},
			row{label: "Stop it", note: "nothing is sent", pick: func() {
				h.forget()
				h.away()
			}})
	}
}

// toAnswer is one question for the user.
func (h *Host) toAnswer(w *wish, c *card) {
	i := len(w.said)
	q, who := w.asks[i], w.way[0].Name
	next := func(answer string) {
		if w.said = append(w.said, answer); len(w.said) < len(w.asks) {
			h.wished()
			return
		}
		// What the writer has taken already needs no second round.
		w.stage = wishReady
		if other := func() bool {
			for i, q := range w.asks {
				if len(q.answers) == 0 || q.answers[0] != w.said[i] {
					return true
				}
			}
			return false
		}(); other {
			w.loose = true
			h.hire(w, 0, w.answersLetter())
		} else {
			w.forward(h)
		}
		h.wished()
	}
	c.title, c.corner = who+" asks you", pick(len(w.asks) > 1, fmt.Sprintf("%d of %d", i+1, len(w.asks)), "")
	c.page = func(in int) (out []string) {
		for _, l := range wrap(q.text, in) {
			out = append(out, strong(l))
		}
		return out
	}
	c.rows = func() (out []row) {
		for j, a := range q.answers {
			out = append(out, row{label: a, note: pick(j == 0, "suggested", ""), pick: func() { next(a) }})
		}
		return append(out, row{label: pick(len(q.answers) == 0, "Write your answer", "Something else"), note: "in your own words", pick: func() {
			h.write(q.text, "Your answer", "answer", next, h.wished)
		}})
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
	if w.why != "" {
		c.sub = []string{w.why}
	}
	c.rows = func() (out []row) {
		to := h.holder(h.kid(w.lead))
		if to != nil {
			busy := to.state == "working"
			out = append(out, row{mark: "●", tone: to.tool.Colour, label: "Send it to " + to.tool.Name, note: pick(busy, "as soon as it is done with its work", "it begins at once"), pick: func() { h.fulfil(to.tool) }})
		} else {
			out = append(out, row{mark: "●", tone: w.lead.Colour, label: "Start " + w.lead.Name + " with it", pick: func() { h.fulfil(w.lead) }},
				row{label: "Start another tool with it", pick: func() { h.otherTool(w) }})
		}
		if t := w.way[1]; t == nil || !w.done[1] {
			for _, p := range h.checksBy(w) {
				out = append(out, row{mark: "●", tone: p.tool.Colour, label: "Let " + p.tool.Name + " check it", note: "against your words and the project", pick: func() {
					w.way[1], w.models[1] = p.tool, p.name
					h.hire(w, 1, w.checkLetter())
					h.wished()
				}})
				break
			}
		}
		return append(out,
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
	}
}

// checksBy lists who could check the prompt: not the one who wrote it, nor the one who
// is to follow it.
func (h *Host) checksBy(w *wish) (out []candidate) {
	for _, c := range h.choices(proving, "small", w.lead) {
		if c.tool != w.way[0] && c.tool != w.lead {
			out = append(out, c)
		}
	}
	return out
}

func (h *Host) otherTool(w *wish) {
	h.open(&card{title: "Start which tool with it?", esc: "back", close: h.wished, first: firstUsable, rows: func() (out []row) {
		for _, t := range tools {
			if t != w.lead {
				r := h.toolRow(t, t.Name)
				r.pick = func() { h.fulfil(t) }
				out = append(out, r)
			}
		}
		return out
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
	if w.loose {
		m.text += "\n"
		for i, a := range w.said {
			m.text += "\nAsked “" + w.asks[i].text + "”, I say: “" + a + "”"
		}
	}
	h.ready(t, func() {
		h.forget()
		to := h.kid(t)
		if to == nil {
			c, err := h.start(t, launch{mail: m})
			if err != nil {
				h.failed(t, err.Error())
				return
			}
			h.visit(c)
			return
		}
		h.visit(to)
		if to.typed.String() == w.typed && w.typed != "" && !to.typed.lost { // it is still there from before
			h.erase(to, func() { h.post(to, m) })
		} else {
			h.post(to, m)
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

func (w *wish) task(does string) string {
	return helperStart + w.lead.Name + ", which works in this folder: you " + does + " You do not do the work itself, and you change no file.\n\n" +
		"The request, in the user's own words:\n\n“" + w.rough + "”\n\n"
}

func (w *wish) letter(h *Host) string {
	s := w.task("turn a rough request of the user's into a prompt that " + w.lead.Name + " can follow without guessing.")
	if c := h.holder(h.kid(w.lead)); c != nil {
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
		s += fmt.Sprintf("\n%d. %s\n%s\n", i+1, q.text, w.said[i])
	}
	return s + "\nWrite the whole prompt again with that, in the same form between <prompt> and </prompt>. Ask nothing more."
}

func (w *wish) changeLetter(s string) string {
	return "The prompt is now:\n\n<prompt>\n" + w.text + "\n</prompt>\n\nThe user wants this to be different: “" + s + "”\n\n" +
		"Write the whole prompt again with that, in the same form between <prompt> and </prompt>. Ask only if you cannot go on without it."
}

func (w *wish) checkLetter() string {
	s := w.task("check a prompt before " + w.lead.Name + " follows it.")
	for i, a := range w.said {
		s += "Asked “" + w.asks[i].text + "”, the user said: “" + a + "”\n\n"
	}
	return s + "The prompt that " + w.way[0].Name + " has written from it:\n\n<prompt>\n" + w.text + "\n</prompt>\n\n" +
		"Compare it with the project and with the user's words. Are the files and the commands there, and is what it says about them right? " +
		"Is a wish of the user's missing, or one in it that they do not have? Would the check at the end show that it is done? " +
		"Correct only what is wrong or missing, and keep it as short as it is.\n\n" +
		"End with the whole prompt as it should be, in the same form, and with what you have changed, one line for each. If all is right, repeat the prompt and leave the second part empty:\n\n" +
		"<prompt>\n…\n</prompt>\n<changes>\n- …\n</changes>"
}
