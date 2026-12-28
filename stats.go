package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// agentglide keeps account of the work in all tools: what was asked, how long it
// took and what it has used. It reads that from the tools' own session files and
// limits. No model runs for it, and it stays on this computer.

// piece is one stretch of work: from a request until the tool is done with it.
type piece struct {
	Tool    string  `json:"tool"`
	Model   string  `json:"model,omitempty"`
	Effort  string  `json:"effort,omitempty"`
	What    string  `json:"what,omitempty"` // what was asked for
	Kind    string  `json:"kind,omitempty"` // check, task, prompt or, of a shared part, what kind of work it is
	Need    float64 `json:"need,omitempty"` // and how able a model has to be for it
	For     string  `json:"for,omitempty"`  // the tool that has shared this part of its work
	Began   int64   `json:"began"`
	Ended   int64   `json:"ended"`
	Tokens  tokens  `json:"tokens"`
	Worth   float64 `json:"worth,omitempty"`   // what the tokens cost at list prices, in dollars
	Percent float64 `json:"percent,omitempty"` // of the tool's shortest limit
	Limit   string  `json:"limit,omitempty"`   // which one that is
	Files   int     `json:"files,omitempty"`   // how many it has changed
	End     string  `json:"end,omitempty"`     // how it ended
	Said    string  `json:"said,omitempty"`    // the end of its answer
	Folder  string  `json:"folder"`

	from   int64            // where its part of the session file begins
	path   string           // that file
	meter  map[string]limit // what had been used when it began
	shared bool             // another one ran on the same limits meanwhile
	tool   *Tool
	ref    SessionRef
	once   *sync.Once // for counting and keeping it
	live   *piece     // of a copy, the piece itself: its numbers come later
}

const (
	itsDone, itsStopped, itsLimit, itsFailed, itsAsking = "done", "stopped", "limit reached", "failed", "asks you something"
)

func (p piece) took() time.Duration {
	end := p.Ended
	if end == 0 {
		end = time.Now().Unix()
	}
	return max(0, time.Duration(end-p.Began)*time.Second)
}

func workPath(month time.Time) string {
	return filepath.Join(appHome(), "work", month.Format("2006-01")+".jsonl")
}

// keep adds a piece of work to the log.
func (p piece) keep() {
	path := workPath(time.Unix(p.Ended, 0))
	os.MkdirAll(filepath.Dir(path), 0o700)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(encode(p) + "\n")
}

// loadWork reads what was done since then, in a folder or, without one, anywhere.
func loadWork(since time.Time, folder string) (out []piece) {
	for m := time.Date(since.Year(), since.Month(), 1, 0, 0, 0, 0, since.Location()); !m.After(time.Now()); m = m.AddDate(0, 1, 0) {
		b, _ := os.ReadFile(workPath(m))
		eachLine(bytes.NewReader(b), func(l []byte) {
			var p piece
			if json.Unmarshal(l, &p) == nil && p.Began >= since.Unix() && (folder == "" || p.Folder == folder) {
				out = append(out, p)
			}
		})
	}
	return out
}

// dropOldWork removes months that no view shows any more.
func dropOldWork() {
	old, _ := filepath.Glob(filepath.Join(appHome(), "work", "*.jsonl"))
	for _, f := range old {
		if filepath.Base(f) < filepath.Base(workPath(time.Now().AddDate(0, -3, 0))) {
			os.Remove(f)
		}
	}
}

// limit is how much of one limit has been used since agentglide was opened. It goes
// on over a reset.
type limit struct {
	used, sum float64
	resets    int64
}

// sample is a reading of a tool's shortest limit.
type sample struct {
	at   time.Time
	used float64
}

// measure looks at the limits again and adds up what has been used of them.
func (h *Host) measure() {
	now := time.Now()
	for _, t := range tools {
		u := h.usage(t)
		if h.used[t] == nil {
			h.used[t] = map[string]limit{}
		}
		for _, w := range u.live(now.Unix()) {
			l, known := h.used[t][w.Group+w.Name]
			switch {
			case !known:
			case w.ResetsAt-l.resets > 120: // it has begun again
				l.sum += w.Used
			case w.Used > l.used:
				l.sum += w.Used - l.used
			}
			l.used, l.resets = w.Used, w.ResetsAt
			h.used[t][w.Group+w.Name] = l
		}
		if w, ok := u.shortest(now.Unix()); ok {
			s := h.samples[t]
			if n := len(s); n > 0 && w.Used < s[n-1].used {
				s = nil
			}
			if n := len(s); n == 0 || w.Used != s[n-1].used {
				s = append(s, sample{now, w.Used})
			}
			for len(s) > 1 && now.Sub(s[1].at) > 40*time.Minute {
				s = s[1:]
			}
			h.samples[t] = s
		}
	}
}

// shortest is the limit that is felt first: that of five hours, where there is one.
func (u Usage) shortest(now int64) (Window, bool) {
	if l := u.of(u.Active, now); len(l) > 0 {
		return l[0], true
	}
	return Window{}, false
}

// emptyAt is when a tool will have used up its limit if it goes on like this, and 0
// if the limit begins again before that.
func (h *Host) emptyAt(t *Tool) int64 {
	t = t.real()
	w, ok := h.usage(t).shortest(time.Now().Unix())
	s := h.samples[t]
	if !ok || len(s) < 3 || w.Used >= fullAt {
		return 0
	}
	first := s[0]
	mins := time.Since(first.at).Minutes()
	if mins < 5 || w.Used-first.used < 3 {
		return 0 // too little to go by
	}
	end := time.Now().Add(time.Duration((fullAt - w.Used) / (w.Used - first.used) * mins * float64(time.Minute))).Unix()
	if end >= w.ResetsAt || time.Until(time.Unix(end, 0)) > 2*time.Hour {
		return 0
	}
	return end
}

// clockIn notes that a tool has started to work.
func (h *Host) clockIn(c *child) {
	h.measure()
	p := &piece{Tool: c.tool.real().ID, Began: c.began.Unix(), Folder: h.cwd, Kind: c.kind, meter: map[string]limit{}, tool: c.tool, once: &sync.Once{}}
	for k, l := range h.used[c.tool.real()] {
		p.meter[k] = l
	}
	if ref, ok := h.session(c.tool); ok {
		p.path = ref.Transcript
		p.from = c.read[p.path]
	}
	if e := c.errand; e != nil {
		p.What, p.Kind, p.Need, p.For = e.Title, e.kind.Name, e.kind.Need, e.From
	}
	for _, k := range h.kids {
		if k != c && k.piece != nil && k.tool.real() == c.tool.real() {
			p.shared, k.piece.shared = true, true
		}
	}
	if c.piece = p; p.What != "" {
		return
	}
	h.name(c, p, 1200*time.Millisecond)
}

// name finds out what a stretch of work is about. The request is in the session file
// only a moment later, and in some tools that takes longer.
func (h *Host) name(c *child, p *piece, wait time.Duration) {
	h.after(wait, func() {
		if c.piece != p || c.ended {
			return
		}
		var what string
		began := time.Unix(p.Began, 0).Add(-3 * time.Second)
		ref, ok := h.session(c.tool)
		h.work(func() string {
			if s, err := c.tool.ReadTail(ref.Transcript, period{since: began}); ok && err == nil {
				what = asked(s)
			}
			return ""
		}, func(string) {
			if p.What = pick(p.What == "", what, p.What); p.What == "" && wait < 20*time.Second {
				h.name(c, p, 2*wait)
			}
		})
	})
}

// asked is what a stretch of work is about.
func asked(s *Session) string {
	if own := unpack(s.User, false); len(own) > 0 {
		return headline(own[len(own)-1], 60)
	}
	for _, u := range s.User { // a message of agentglide's
		switch {
		case strings.HasPrefix(u, "Check the changes"):
			return "Check the changes"
		case strings.HasPrefix(u, "Carry on from"), strings.HasPrefix(u, "You are back"):
			return "Go on with the work"
		case letterPath.MatchString(u):
			return "Read an answer"
		}
	}
	return ""
}

// clockOut ends the account of a stretch of work. The numbers need a moment: a tool
// tells its limits only after its last word.
func (h *Host) clockOut(c *child, how string) {
	p := c.piece
	if p == nil {
		return
	}
	c.piece = nil
	p.Ended, p.End = time.Now().Unix(), how
	if m, effort, ok := h.uses(c.tool); ok {
		p.Model, p.Effort = m.Name, effort
	}
	p.ref, _ = h.session(c.tool)
	h.pieces = append(h.pieces, p)
	h.after(2500*time.Millisecond, func() {
		h.measure()
		p.percent(h.used[c.tool.real()], h.usage(c.tool))
		h.work(func() string { p.settle(); return "" }, func(string) {
			c.read[p.path] = max(c.read[p.path], p.from)
			h.freshen()
		})
	})
}

// settle counts what is in the session file and keeps the piece. It can be asked for
// twice: when agentglide closes, it does not wait for the usual moment.
func (p *piece) settle() {
	p.once.Do(func() {
		if p.ref.Transcript != "" {
			p.count(p.tool, p.ref)
		}
		p.keep()
	})
}

// percent is what the piece has used of the limit that is felt first.
func (p *piece) percent(now map[string]limit, u Usage) {
	w, ok := u.shortest(time.Now().Unix())
	if !ok || p.shared { // nobody can tell which of the two it was
		return
	}
	key := w.Group + w.Name
	if was, ok := p.meter[key]; ok {
		p.Percent, p.Limit = max(0, now[key].sum-was.sum), w.Name
	}
}

// count reads the piece's part of the session file.
func (p *piece) count(t *Tool, ref SessionRef) {
	if ref.Transcript != p.path {
		p.path, p.from = ref.Transcript, 0
	}
	when := period{since: time.Unix(p.Began, 0).Add(-3 * time.Second)}
	s, end := t.readFrom(p.path, p.from, when)
	if s == nil {
		return
	}
	p.from = end
	if t.real() == claude { // its own helpers write files of their own
		more, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(ref.Transcript, ".jsonl"), "subagents", "*.jsonl"))
		for _, f := range more {
			if st, err := os.Stat(f); err != nil || st.ModTime().Before(when.since) {
				continue
			}
			if b, err := os.ReadFile(f); err == nil {
				// To the reader these lines are not the conversation. The numbers are what counts.
				if sub, err := t.read(bytes.NewReader(b), when); err == nil {
					for m, n := range sub.Spent {
						s.spend(m, n, 1)
					}
				}
			}
		}
	}
	most := 0
	for m, n := range s.Spent {
		p.Tokens = p.Tokens.plus(n, 1)
		p.Worth += worth(m, n)
		if n.Out > most && p.Model == "" {
			most, p.Model = n.Out, m
		}
	}
	p.Files = len(s.Files)
	if p.What == "" {
		p.What = asked(s)
	}
	if n := len(s.Assistant); n > 0 {
		p.Said = Redact(clean(clipMiddle(s.Assistant[n-1], 300, 1200)))
	}
}

// readFrom reads a session file from there on, and says where it ends now.
func (t *Tool) readFrom(path string, from int64, when period) (*Session, int64) {
	f, err := os.Open(path)
	if err != nil {
		return nil, from
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, from
	}
	if from > st.Size() {
		from = 0
	}
	f.Seek(from, 0)
	s, err := t.read(f, when)
	if err != nil {
		return nil, from
	}
	return s, st.Size()
}

// The summary.

// clock is how long something takes, as short as it can be said.
func clock(d time.Duration) string {
	switch m := int(d.Minutes()); {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	default:
		return fmt.Sprintf("%d h %d min", m/60, m%60)
	}
}

func thousands(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1e6)
}

func count(n int, one, more string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, more)
}

// cost says what a piece has used: of the limit if that is known, or else the
// tokens.
func (p piece) cost() string {
	switch {
	case p.Ended == 0:
		return "at work"
	case p.Limit != "" && p.Percent < .5:
		return "under 1%"
	case p.Limit != "":
		return fmt.Sprintf("%.0f%%", p.Percent)
	case p.Tokens.In+p.Tokens.Out > 0:
		return thousands(p.Tokens.In+p.Tokens.Out) + " tokens"
	}
	return ""
}

// total is what was done in one tool.
type total struct {
	tool    *Tool
	list    []piece
	n       int
	took    time.Duration
	percent float64
	limit   string
	tokens  tokens
	models  []string
}

func totals(list []piece) (out []total) {
	for _, t := range tools {
		sum := total{tool: t}
		for _, p := range list {
			if p.Tool != t.ID {
				continue
			}
			sum.n++
			sum.list = append(sum.list, p)
			sum.took += p.took()
			sum.percent += p.Percent
			sum.tokens = sum.tokens.plus(p.Tokens, 1)
			if p.Limit != "" {
				sum.limit = p.Limit
			}
			if p.Model != "" {
				sum.models = addNew(sum.models, p.Model)
			}
		}
		if sum.n > 0 {
			out = append(out, sum)
		}
	}
	return out
}

// spans are the stretches of time that the summary can be about.
var spans = []string{"now", "today", "7 days"}

func (h *Host) worked(span int) (list []piece) {
	switch now := time.Now(); span {
	case 0:
		for _, p := range h.pieces {
			list = append(list, *p)
			list[len(list)-1].live = p
		}
	case 1:
		list = loadWork(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()), "")
	default:
		list = loadWork(now.AddDate(0, 0, -7), "")
	}
	for _, c := range h.kids {
		if c.piece != nil {
			list = append(list, *c.piece)
			list[len(list)-1].live = c.piece
		}
	}
	slices.SortStableFunc(list, func(a, b piece) int { return int(a.Began - b.Began) })
	return list
}

// summary shows what was done, and what it has used.
func (h *Host) summary(back func()) {
	stretch := 0
	list := h.worked(stretch)
	c := &card{title: "Summary", esc: "back", close: back, enter: "read more"}
	c.rows = func() (out []row) {
		if stretch == 0 || h.ticks%20 == 0 {
			list = h.worked(stretch)
		}
		c.corner = []string{"in this folder", "in all folders", "in all folders"}[stretch]
		from, to := time.Now().Unix(), time.Now().Unix()
		for _, p := range list {
			from = min(from, p.Began)
		}
		for i, t := range totals(list) {
			r := row{mark: "●", tone: t.tool.Colour, label: t.tool.Name, off: true, plain: true, note: count(t.n, "request", "requests"),
				right: fmt.Sprintf("%10s  %8s", clock(t.took), t.used())}
			r.line = func(theme theme, w int) []span { return strokes(t.list, from, to, w, t.tool.Colour, theme) }
			if i == 0 {
				began := time.Unix(from, 0)
				r.head, r.corner = "Since "+began.Format(pick(stretch == 2, "Mon 15:04", "15:04")), "time and limit used"
			}
			out = append(out, r)
		}
		for i, p := range slices.Backward(list) {
			t := toolByID(p.Tool)
			if t == nil {
				continue
			}
			r := row{mark: "●", tone: t.Colour, label: short(pick(p.What == "", "Work without a request", p.What), 40), note: pick(p.End == itsDone || p.Ended == 0, p.Model, p.End),
				right: fmt.Sprintf("%s  %8s", clock(p.took()), p.cost()), soft: true, hot: p.End != itsDone && p.Ended != 0, pick: func() { h.detail(c, p) }}
			if i == len(list)-1 {
				r.head = "What was done, the newest first"
			}
			out = append(out, r)
		}
		if len(list) == 0 {
			out = []row{{label: "Nothing yet", note: "it fills as your tools work", off: true}}
		}
		return out
	}
	c.first = func(rows []row) int { return max(0, slices.IndexFunc(rows, func(r row) bool { return !r.off })) }
	c.scale = func() (string, []string, int) { return "Time", spans, stretch }
	c.side = func(by int) {
		stretch = min(max(stretch+by, 0), len(spans)-1)
		list, c.chose = h.worked(stretch), false
		c.remake()
	}
	h.open(c)
}

func (t total) used() string {
	if t.limit == "" {
		return piece{Ended: 1, Tokens: t.tokens}.cost()
	}
	return piece{Ended: 1, Percent: t.percent, Limit: t.limit}.cost()
}

// detail shows one stretch of work.
func (h *Host) detail(from *card, p piece) {
	c := &card{esc: "back", close: func() { h.card = from; from.remake(); h.draw() }}
	c.rows = func() []row {
		if p.live != nil {
			live := p.live
			p, p.live = *live, live
		}
		c.title, c.body = pick(p.What == "", "Work without a request", p.What), p.lines()
		return nil
	}
	h.open(c)
}

// given is whether it was a part of a tool's work that auto mode has given away.
func (p piece) given() bool {
	return p.Need > 0 && p.Kind != writing.Name && p.Kind != proving.Name
}

func (p piece) lines() []string {
	name := func(id string) string {
		if t := toolByID(id); t != nil {
			return t.Name
		}
		return id
	}
	line := func(label, text string) string { return soft(fit(label, 12)) + text }
	with := p.Model + pick(p.Effort == "", "", " · "+p.Effort)
	out := []string{line("Tool", name(p.Tool)+pick(with == "", "", ", "+with))}
	if p.For != "" {
		out = append(out, line("For", name(p.For)+pick(p.given(), ", auto mode has shared this part", "")))
	}
	when := time.Unix(p.Began, 0).Format("Mon 15:04")
	out = append(out, line("Time", when+", "+clock(p.took())+pick(p.End == itsDone || p.End == "", "", ", "+p.End)))
	if p.Limit != "" {
		out = append(out, line("Limit used", p.cost()+" of its "+map[string]string{"week": "weekly", "month": "monthly"}[p.Limit]+pick(p.Limit == "week" || p.Limit == "month", "", strings.TrimSuffix(p.Limit, "h")+"-hour")+" limit"))
	}
	if n := p.Tokens; n.In+n.Out > 0 {
		out = append(out, line("Tokens", fmt.Sprintf("%s read, %s written, %s read again", thousands(n.In), thousands(n.Out), thousands(n.Old))))
	}
	if p.Worth >= .005 {
		out = append(out, line("Worth", fmt.Sprintf("about $%.2f at list prices; your plan covers it", p.Worth)))
	}
	if p.Files > 0 {
		out = append(out, line("Changed", count(p.Files, "file", "files")))
	}
	if p.Said != "" {
		out = append(out, "", soft("Its answer"), p.Said)
	}
	return out
}

// printSummary is the summary for a shell.
func printSummary(cwd string, all bool) string {
	now := time.Now()
	since, title := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()), "Today in "+tilde(cwd)
	if all {
		since, title, cwd = now.AddDate(0, 0, -7), "The last 7 days, in all folders", ""
	}
	list := loadWork(since, cwd)
	if len(list) == 0 {
		return title + ": nothing yet.\n"
	}
	var b strings.Builder
	b.WriteString(paint(bold, title) + "\n\n")
	for _, t := range totals(list) {
		fmt.Fprintf(&b, "%s %s %-14s %-12s %-11s %s\n", t.tool.dot(), fit(t.tool.Name, 12), count(t.n, "request", "requests"), clock(t.took), t.used(), strings.Join(t.models, ", "))
	}
	b.WriteString("\n")
	for _, p := range list {
		t := toolByID(p.Tool)
		if t == nil {
			continue
		}
		fmt.Fprintf(&b, "%s %s  %s %-12s %-11s %s\n", t.dot(), time.Unix(p.Began, 0).Format("Mon 15:04"), fit(short(p.What, 44), 45), clock(p.took()), p.cost(), pick(p.End == itsDone, "", p.End))
	}
	return b.String()
}
