package main

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// In auto mode agentglide chooses who does a part of the work. It asks no model for
// that. It goes by what each model is good at, what it uses, and how much is left of
// each tool's limits and until when.

// known is what is known about a family of models before anyone has used it here.
type known struct {
	family  string  // words in the model's name
	in, out float64 // list price of a million tokens, in dollars
	rungs   []rung  // the lowest first
	good    []string
}

// rung is what a model can do at one level of effort.
type rung struct {
	effort string
	index  float64 // of 100 hard coding tasks, about how many it solves
	price  float64 // of one of them, in dollars
}

// models as they were in December 2026. A new version of a family begins with the
// numbers of the one before.
//
// The index and the price of a task are Artificial Analysis' Coding Agent Index, for
// which each model works in its maker's own tool. List prices are the makers'. Haiku
// and Luna are measured only at their highest effort, so their lines for less are
// set by price and by what the makers say they are for: small, clear work. Astra is
// first on Arena's list for web pages, and first with Carbon on pictures.
var familiar = []known{
	// The ones before, which Antigravity has.
	{family: "opus 5 5", in: 4, out: 20, rungs: []rung{{"medium", 46.8, 1.88}, {"max", 58.2, 9}}, good: []string{checking}},
	{family: "sonnet 5 5", in: 2, out: 10, rungs: []rung{{"medium", 29.5, .63}, {"max", 56.3, 5}}},
	{family: "fable", in: 8, out: 40, rungs: []rung{{"medium", 53, 2.89}, {"high", 58.2, 7.51}}},
	{family: "opus", in: 4, out: 20, rungs: []rung{{"low", 57.5, 1.56}, {"high", 58.7, 2.06}, {"xhigh", 59.2, 4.7}, {"max", 59.8, 10.92}}, good: []string{checking}},
	{family: "sonnet", in: 2, out: 10, rungs: []rung{{"low", 48.5, .51}, {"medium", 50.2, .66}, {"high", 53.6, 1}, {"xhigh", 57.2, 1.68}}},
	{family: "haiku", in: .1, out: .5, rungs: []rung{{"medium", 26, .15}, {"high", 28, .4}, {"max", 29.6, 2.25}}, good: []string{reading}},
	{family: "astra", in: 8, out: 40, rungs: []rung{{"low", 34.4, .52}, {"medium", 50, 1.05}, {"high", 53.6, 2.15}, {"max", 55.3, 6.2}}, good: []string{design}},
	{family: "sol", in: 2, out: 10, rungs: []rung{{"low", 37.2, .33}, {"medium", 45.4, .57}, {"high", 47.5, .76}, {"xhigh", 49.8, .9}}},
	{family: "terra", in: 1, out: 5, rungs: []rung{{"max", 48.6, 1.53}}},
	{family: "luna", in: .1, out: .5, rungs: []rung{{"medium", 24, .08}, {"max", 25.9, .19}}},
	{family: "neon", in: 3, out: 15, rungs: []rung{{"high", 55.2, 4.1}, {"xhigh", 58.8, 9.96}}, good: []string{reading}},
	{family: "carbon", in: 4, out: 20, rungs: []rung{{"high", 55.5, 9.75}}, good: []string{design}},
	{family: "helium", in: 1.5, out: 7.5, rungs: []rung{{"medium", 33.8, .63}, {"high", 46.9, 1.27}, {"xhigh", 50.1, 1.72}}},
	{family: "hydrogen", in: 1.5, out: 7.5, rungs: []rung{{"high", 50.4, 2.25}, {"xhigh", 52.3, 4.42}}},
}

// knows finds a model by its name or by what the tool calls it.
func knows(names ...string) (known, bool) {
	for _, n := range names {
		n = strings.NewReplacer("-", " ", ".", " ").Replace(strings.ToLower(n))
		for _, k := range familiar {
			if strings.Contains(n, k.family) {
				return k, true
			}
		}
	}
	return known{}, false
}

// worth is what tokens cost at the maker's list price. What is read again costs a
// tenth.
func worth(model string, n tokens) float64 {
	k, _ := knows(model)
	return (float64(n.In)*k.in + float64(n.Old)*k.in/10 + float64(n.Out)*k.out) / 1e6
}

// sizes are how long a part of the work is, next to one of the hard tasks above.
var sizes = map[string]float64{"small": .1, "medium": .4, "large": 1}

// settling is what a helper reads before it begins, in tokens.
const settling = 25_000

// candidate is a model that could do some work, and what speaks for it.
type candidate struct {
	tool *Tool
	use  use
	name string
	cost float64 // the lower the better: what it uses, seen against what is left
	part float64 // of its shortest limit, in percent, about

	reason, room string // why it, and what is left of its limit
	price, left  float64
}

var older = regexp.MustCompile(`(?i)^(previous|legacy)`)

// rank lists who could do some work, the best first, without the tools that the user
// keeps for themselves. lead is the tool that has it now, not are those that have tried
// already.
func (h *Host) rank(k kind, size string, lead *Tool, not ...*Tool) []candidate {
	return slices.DeleteFunc(h.choices(k, size, lead, not...), func(c candidate) bool { return h.set.spares(c.tool) })
}

// choices is the same for the user to choose from: here those tools come last.
func (h *Host) choices(k kind, size string, lead *Tool, not ...*Tool) (out []candidate) {
	prefers := h.set.prefers(h.cwd, k.Name)
	for _, t := range tools {
		if slices.Contains(not, t) || t.path() == "" || h.signedOut[t] || t != antigravity && h.standing(t).state == spentState {
			continue
		}
		u := h.usage(t)
		var had []string // the first of a family is its newest
		for _, m := range loadOffer(t).Models {
			f, ok := knows(m.Name, m.ID)
			if !ok || m.More || older.MatchString(m.About) || slices.Contains(had, f.family) || h.modelOut(t, m) {
				continue
			}
			had = append(had, f.family)
			if t == antigravity { // its Gemini models and the others have limits of their own
				u.Active = agyGroup(m.ID)
			}
			scarce, left, room := scarce(u, t == lead)
			for _, r := range f.rungs {
				able := r.index + pick(slices.Contains(f.good, k.Skill), 5.0, 0)
				if able < k.Need || len(m.Levels) > 0 && !slices.Contains(m.Levels, r.effort) {
					continue
				}
				price := r.price*sizes[size] + settling*f.in/1e6
				c := candidate{tool: t, use: use{m.ID, pick(len(m.Levels) > 0, r.effort, "")}, name: m.Name, part: price * h.perDollar(t), price: price, left: left}
				if c.part > left-3 {
					break // it would run out in the middle
				}
				c.cost = price * scarce * math.Pow(.98, able-k.Need) * (1 + 2*h.fails(t, k.Name)) * pick(slices.Contains(f.good, k.Skill), .6, 1)
				c.room, c.reason = room, pick(slices.Contains(f.good, k.Skill), "good at this", "uses little")
				if prefers == t.ID {
					c.cost, c.reason = c.cost/1e6, "your choice"
				}
				out = append(out, c)
				break // more effort than it takes is no use
			}
		}
	}
	slices.SortStableFunc(out, func(a, b candidate) int {
		if kept := h.set.spares(a.tool); kept != h.set.spares(b.tool) {
			return pick(kept, 1, -1)
		}
		return int(math.Copysign(1, a.cost-b.cost))
	})
	return out
}

// scarce says how careful to be with a tool: 1 when all of its limit is there. What
// would be lost soon because the limit begins again may be used. The own limit of
// the tool that shares its work is what this is to save.
func scarce(u Usage, own bool) (times, left float64, room string) {
	now := time.Now()
	left, ok := u.left(now.Unix())
	if !ok {
		return pick(own, 1.5, 1.0), 100, ""
	}
	times, room = 100/max(left, 5), fmt.Sprintf("%.0f%% left", left)
	for _, w := range u.of(u.Active, now.Unix()) {
		rest := time.Until(time.Unix(w.ResetsAt, 0))
		whole := map[string]time.Duration{"week": 7 * 24 * time.Hour, "month": 30 * 24 * time.Hour}[w.Name]
		switch {
		case w.ResetsAt == 0:
		case whole == 0 && rest < time.Hour && w.Used < 80:
			times, room = times/2, room+" until "+time.Unix(w.ResetsAt, 0).Format("15:04")
		case whole > 0 && w.Used > 20 && w.Used/100 > 1.2*(1-rest.Hours()/whole.Hours()): // it goes faster than the days
			times *= 1.5
		}
	}
	if own {
		times *= 1.5
	}
	return times, left, room
}

// modelOut is whether a model has a limit of its own that is used up.
func (h *Host) modelOut(t *Tool, m model) bool { return strings.HasPrefix(h.modelLeft(t, m), "back") }

// learned is what the log says about a tool.
type learned struct {
	at        time.Time
	perDollar map[string]float64
	fails     map[string]float64
}

// learn looks at the last weeks: how much of a limit goes for how much work, and how
// often a kind of work has failed in a tool.
func (h *Host) learn() {
	if time.Since(h.learned.at) < 10*time.Minute {
		return
	}
	l := learned{at: time.Now(), perDollar: map[string]float64{}, fails: map[string]float64{}}
	percent, dollars, tried, failed := map[string]float64{}, map[string]float64{}, map[string]float64{}, map[string]float64{}
	for _, p := range loadWork(time.Now().AddDate(0, 0, -21), "") {
		if p.Limit != "" && p.Worth > 0 {
			percent[p.Tool] += p.Percent
			dollars[p.Tool] += p.Worth
		}
		if p.Need > 0 { // agentglide has given it to somebody
			tried[p.Tool+p.Kind]++
			if p.End == itsFailed || p.End == itsLimit {
				failed[p.Tool+p.Kind]++
			}
		}
	}
	for t, d := range dollars {
		if d > .5 && percent[t] >= 2 { // or it says nothing
			l.perDollar[t] = percent[t] / d
		}
	}
	for k, n := range tried {
		l.fails[k] = failed[k] / (n + 2) // one bad day is not a habit
	}
	h.learned = l
}

// perDollar is how much of its limit a tool uses for work of this price, in percent.
// Until there is something to go by it is that of a small plan.
func (h *Host) perDollar(t *Tool) float64 {
	h.learn()
	if n, ok := h.learned.perDollar[t.ID]; ok {
		return n
	}
	return 8
}

func (h *Host) fails(t *Tool, kind string) float64 { h.learn(); return h.learned.fails[t.ID+kind] }

// worthIt is whether giving the work away saves anything: whoever has it now has read
// everything already.
func (h *Host) worthIt(c candidate, size string, lead *Tool) bool {
	m, effort, ok := h.uses(lead)
	f, known := knows(m.Name, m.ID)
	if !ok || !known {
		return true
	}
	r := f.rungs[0]
	for _, x := range f.rungs {
		if slices.Index(efforts, x.effort) <= slices.Index(efforts, effort) {
			r = x
		}
	}
	own, _, _ := scarce(h.usage(lead), true)
	return c.cost < r.price*sizes[size]*own
}

// successor is who goes on at a limit: the most able of the models that the user has
// chosen for their tools, unless hardly anything is left of it or they keep it for
// themselves.
func (h *Host) successor(not *Tool) *Tool {
	var best *Tool
	most := 0.0
	for _, t := range tools {
		if t == not || t.path() == "" || h.signedOut[t] || h.set.spares(t) || h.standing(t).state == spentState {
			continue
		}
		able := 45.0
		if m, effort, ok := h.uses(t); ok {
			if f, ok := knows(m.Name, m.ID); ok {
				able = f.rungs[0].index
				for _, r := range f.rungs {
					if slices.Index(efforts, r.effort) <= slices.Index(efforts, effort) {
						able = r.index
					}
				}
			}
		}
		left, ok := h.usage(t).left(time.Now().Unix())
		if !ok {
			left = 50
		}
		if n := able + min(left, 60)/2; n > most {
			best, most = t, n
		}
	}
	return best
}
