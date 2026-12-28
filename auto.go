package main

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// The way back in auto mode: when a tool is done with what the user gave it from
// another one, that other one gets the work back by itself, or the answer. It never
// goes further from there, so two tools cannot keep each other busy.

// linger is how long a tool that is done stays in view, for the user to say no.
var linger = 10 * time.Second

// ends notes how a turn of a tool has ended. One that the user has stopped is not
// done.
func (c *child) ends(was string) {
	switch {
	case c.steady == "working":
		c.finished, c.puzzled = false, false
	case c.steady != "done" && c.steady != "idle":
		c.finished = false
	case was == "working":
		c.finished, c.checked, c.stopped, c.broke, c.refusing = !c.broke, false, c.broke, false, false
	case was == "blocked" && c.piece != nil:
		// It has not gone on after its question: the user has said no, or it was only
		// about something else. A helper is over with that; other work stays here.
		c.finished, c.checked, c.refusing = c.errand != nil, false, true
	}
}

// homeOf is the tool that gets the work back from t when it goes there from f: the
// one that it began in, if that is still open.
func (h *Host) homeOf(f *child, t *Tool) *Tool {
	home := f.tool
	if f.kind == "" && f.home != nil && h.kid(f.home) != nil {
		home = f.home
	}
	return pick(home == t, nil, home)
}

// regains is whether a tool gets work back by itself. One that the user keeps for
// themselves waits until they choose it.
func (h *Host) regains(t *Tool) bool { return h.set.Auto && t != nil && !h.set.spares(t) }

// promise tells t that it does not keep the work, if that is so.
func (h *Host) promise(home *Tool) string {
	if !h.regains(home) {
		return ""
	}
	return " Go on until all of it is done: then " + home.Name + " gets the work back by itself. End with a question only if you need my answer."
}

// owed is the open tool that has to get back what c is done with, if any.
func (h *Host) owed(c *child) *child {
	if c.home == nil || c.paused || c.login || c.then != nil || c.errand != nil {
		return nil
	}
	to := h.kid(c.home)
	if c.kind != "" {
		to = h.holder(to) // an answer is for whoever has the work now
	}
	if to == nil || to == c || !h.regains(to.tool) {
		return nil
	}
	return to
}

// rested is whether a tool can go on: it has room, and if it had none before, that
// is not only since this moment.
func (h *Host) rested(c *child) bool {
	s := h.standing(c.tool)
	if s.state == spentState || c.refused != nil {
		return false
	}
	l, ok := refusal(h.run, c.tool, h.usage(c.tool))
	if !ok || l.ResetsAt == 0 {
		return true
	}
	since := time.Since(time.Unix(l.ResetsAt, 0))
	return since > 5*time.Second || s.state == backState && since < 0 // it was reset early
}

// giveBack looks for a tool that is done, and lets the other one go on.
func (h *Host) giveBack() {
	for _, c := range slices.Clone(h.kids) {
		to := h.owed(c)
		if to == nil || !c.finished || h.given(c) || c.draft || c.mail.text != "" || c.state == "working" || c.state == "blocked" || time.Since(c.changed) < time.Second {
			c.leaves, c.puzzled = time.Time{}, c.puzzled && h.set.Auto
			continue
		}
		if !c.checked {
			said := h.lastWords(c)
			if c.checked = said != "" || time.Since(c.changed) > 5*time.Second; !c.checked {
				continue // it can take a moment to write it down
			}
			c.puzzled = c.kind != aCheck && endsAsking(said) // a check only says what it has found
			c.finished = said != "" && !c.puzzled
		}
		if !c.finished || h.card != nil || !h.rested(to) {
			c.leaves = time.Time{}
			continue
		}
		seen := c == h.front
		if seen && c.leaves.IsZero() {
			c.leaves = time.Now().Add(linger)
		}
		if time.Now().Before(c.leaves) {
			continue
		}
		c.finished, c.news, c.leaves = false, false, time.Time{}
		what := " gets its answer"
		if c.kind != "" {
			h.bring(c, to)
		} else {
			what = " goes on"
			h.pass(c, to.tool, nil, true)
		}
		if !seen {
			h.say(to.tool.Colour, "%s is done, %s%s", c.tool.Name, to.tool.Name, what)
		}
		return // one at a time
	}
}

// stays is for the user who wants to remain in a tool that is done. Any key says so,
// and esc does nothing else then.
func (c *child) stays(b []byte) (used bool) {
	if c.leaves.IsZero() {
		return false
	}
	for rest, ok := b, true; ok && len(rest) > 0; {
		var t token
		t, rest, ok = next(rest)
		if moved := ok && t.kind == '[' && (t.id == "<M" || t.id == "<m") && t.num(0)&32 != 0; !moved { // only the mouse, on its way
			c.finished, c.leaves = false, time.Time{}
		}
	}
	return readKey(b) == keyEsc
}

// lastWords is the last thing that a tool has said in its part of the work.
func (h *Host) lastWords(c *child) string {
	ref, ok := h.session(c.tool)
	if !ok {
		return ""
	}
	s, err := c.tool.ReadTail(ref.Transcript, period{since: c.untold()})
	if err != nil || !s.Cut.IsZero() || len(s.Assistant) == 0 {
		return ""
	}
	return s.Assistant[len(s.Assistant)-1]
}

var listed = regexp.MustCompile(`^(?:\s{2,}|\s*(?:[-*•]|\*{0,2}(?:\d{1,2}|[A-Za-z])[.):])\s)`)

// endsAsking is whether a message ends with a question. The answers to choose from
// can come after it.
func endsAsking(said string) bool {
	for _, l := range slices.Backward(strings.Split(said, "\n")) {
		text := strings.TrimRight(strings.TrimSpace(l), "*_`\"”’') ")
		switch {
		case strings.HasSuffix(text, "?"), strings.HasSuffix(text, "？"):
			return true
		case text != "" && !listed.MatchString(l):
			return false
		}
	}
	return false
}
