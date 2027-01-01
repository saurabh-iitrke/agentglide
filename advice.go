package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The menu looks at how things stand and offers what makes sense now, so that the user
// has to look for it less. These are plain rules: no model runs for them.

const mostAdvice = 2

// advice lists that, what matters most first. A row that is hot is something that waits
// for the user.
func (h *Host) advice() (out []row) {
	f := h.front
	add := func(t *Tool, hot bool, label, note string, do func()) {
		if len(out) < mostAdvice {
			out = append(out, row{mark: "●", tone: t.Colour, label: label, note: note, hot: hot, advice: true, pick: do})
		}
	}
	for _, c := range h.kids {
		if c == f || c.login || c.then != nil || !c.asksNow() {
			continue
		}
		about := "it has a question for you"
		if h.wish.has(c) {
			about = "about your prompt “" + short(h.wish.rough, 26) + "”"
		} else if c.piece != nil && c.piece.What != "" {
			about = "about “" + short(c.piece.What, 26) + "”"
		}
		add(c.tool, true, "Answer "+c.tool.Name, about, func() { h.glance(c, h.away) })
	}
	if w := h.wish; w.waits() {
		add(w.face(), true, pick(w.stage == wishAsks, "Answer for your prompt", "Your prompt is ready"), "“"+short(w.rough, 34)+"”", h.wished)
	} else if w != nil && w.stage == wishWords {
		add(w.face(), true, "Your prompt is not ready", short(w.why, 38), h.wished)
	}
	if f == nil || f.login {
		return out
	}
	if m := f.mail; m.text != "" && !m.due && !m.typed && f.how() == needsYou {
		add(f.tool, true, "Send "+f.tool.Name+" your work again", "it has not arrived", func() { h.shut(); h.post(f, m) })
	}
	for _, k := range h.kids {
		if k.paused && k.back && k != f {
			add(k.tool, true, "Continue in "+k.tool.Name, "its limit has ended", func() { h.takeOver(k.tool, nil) })
		}
	}
	if f.kind != "" && h.answer(f) {
		if to := h.holder(h.kid(pick(f.home == nil, f.tool, f.home))); to != nil && to != f {
			add(to.tool, true, "Bring "+f.tool.Name+"'s answer", to.tool.Name+" goes on from it", func() { h.bring(f, to) })
		}
	}
	lead := h.holder(f)
	if t := h.successor(lead.tool.real()); !h.set.Auto && t != nil && lead == f && f.kind == "" && len(h.record(f)) > 0 {
		left, known := h.usage(f.tool).left(time.Now().Unix())
		until := h.emptyAt(f.tool)
		if known && (left <= 10 || until > 0) {
			note := fmt.Sprintf("%s has %.0f%% left", f.tool.Name, left)
			if until > 0 {
				note = f.tool.Name + " is empty about " + time.Unix(until, 0).Format("15:04")
			}
			add(t, true, "Continue in "+t.Name, note, func() { h.takeOver(t, nil) })
		}
	}
	if t := h.clearer(f); t != nil {
		text := f.typed.String()
		add(t, true, "Improve what you typed", "“"+short(text, 34)+"”", func() { h.improve(text) })
	}
	if n := h.unchecked; n > 0 && f.state != "working" && f.kind == "" {
		if t := h.reviewer(lead.tool.real()); t != nil {
			add(t, false, "Check the changes", "in "+count(n, "file", "files")+", by "+t.Name, func() { h.check(t) })
		}
	}
	return out
}

// reviewer is the tool that looks best through what another one has done.
func (h *Host) reviewer(not *Tool) *Tool {
	for _, c := range h.rank(kind{"check", needs[checking][1], checking}, "medium", not) {
		if k := h.kid(c.tool); c.tool != not && (k == nil || !k.paused && k.state != "working") {
			return c.tool
		}
	}
	return nil
}

// lookAround finds out how many files have changed since somebody looked for mistakes.
func (h *Host) lookAround() {
	f := h.front
	if f == nil || f.login || f.tool.of != nil || time.Since(h.looked) < 3*time.Second || len(h.record(f)) == 0 {
		return
	}
	h.looked = time.Now()
	base, at, n := h.reviewed, h.reviewedAt, 0
	h.work(func() string {
		if now := Snapshot(h.cwd); now != "" && base != "" {
			if out := git(h.cwd, "diff", "--name-only", base, now); out != "" {
				n = strings.Count(out, "\n") + 1
			}
		} else if now == "" {
			n = len(written(h.cwd, later(h.began, at)))
		}
		return ""
	}, func(string) {
		if h.reviewedAt == at { // or somebody has looked meanwhile
			h.unchecked = n
			h.freshen()
		}
	})
}

// begun is what the user has typed in the tool in front, and not sent yet.
func (h *Host) begun() string {
	c := h.front
	if c == nil || c.login || c.typed.lost || c.state == "blocked" {
		return ""
	}
	if s := c.typed.String(); s != "" && !strings.ContainsAny(s[:1], "/!#") {
		return s
	}
	return ""
}

// clearer is the tool that could make that clearer, if it needs it.
func (h *Host) clearer(c *child) *Tool {
	if h.wish != nil || c.login || c.state == "working" || c.state == "blocked" || c.typed.lost || !rough(c.typed.String()) {
		return nil
	}
	lead := h.leads()
	chosen, _ := h.chose(writing, lead)
	if t := h.writer(lead); t != nil && (t != lead || t == chosen) { // it can do that itself, but there is no need to suggest it
		return t
	}
	return nil
}

var fileName = regexp.MustCompile(`\w\.\w{1,5}\b|\w\(\)`)

// rough is whether a text looks like a request that another tool could make clearer:
// some words, and nothing that says where or how.
func rough(text string) bool {
	words := strings.Fields(text)
	if len(words) < 4 || len(words) > 80 || strings.ContainsAny(text[:1], "/!#@&$") || strings.HasSuffix(text, "?") || strings.Contains(text, "\n\n") {
		return false
	}
	return !slices.ContainsFunc(words, func(w string) bool {
		return strings.ContainsAny(w, "`@") || strings.Contains(strings.Trim(w, "/"), "/") || strings.Contains(w, "://") || fileName.MatchString(w)
	})
}
