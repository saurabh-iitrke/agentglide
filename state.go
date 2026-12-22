package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Window is one usage limit as the tool itself reports it.
type Window struct {
	Group    string  `json:"group,omitempty"` // the models it covers; empty for all of them
	Name     string  `json:"name"`            // 5h, week, month
	Used     float64 `json:"used"`            // percent
	ResetsAt int64   `json:"resets_at"`
}

// Usage is the last known state of a tool's limits.
type Usage struct {
	Active  string   `json:"active,omitempty"` // the group the current model draws on
	Windows []Window `json:"windows"`
	Updated int64    `json:"updated"`
	Trail   []Point  `json:"trail,omitempty"` // recent readings of the shortest window
}

type Point struct {
	At   int64   `json:"at"`
	Used float64 `json:"used"`
}

// SessionRef is a tool's own id for a session, and the file it is kept in.
type SessionRef struct {
	ID         string `json:"id"`
	Transcript string `json:"transcript"`
}

// Limit says that a tool refused to go on. At tells one refusal from the next.
type Limit struct {
	Message  string `json:"message"`
	ResetsAt int64  `json:"resets_at"`
	At       int64  `json:"at"`
	Seen     bool   `json:"seen"` // the tool's limits showed it as well
}

const nearAt, warnAt, fullAt = 70.0, 90.0, 99.5

var windowOrder = []string{"5h", "week", "month"}

// live drops windows that have reset since they were read.
func (u Usage) live(now int64) (out []Window) {
	for _, w := range u.Windows {
		if w.ResetsAt > now || w.ResetsAt == 0 && now-u.Updated < 5*3600 {
			out = append(out, w)
		}
	}
	return out
}

// of lists a group's windows, shortest first.
func (u Usage) of(group string, now int64) (out []Window) {
	for _, w := range u.live(now) {
		if w.Group == group {
			out = append(out, w)
		}
	}
	slices.SortStableFunc(out, func(a, b Window) int {
		return slices.Index(windowOrder, a.Name) - slices.Index(windowOrder, b.Name)
	})
	return out
}

// groups lists the groups that decide whether the tool can be used. Limits on a
// single model do not, unless there is nothing else to go by.
func (u Usage) groups(now int64) (out []string) {
	if len(u.of("", now)) > 0 {
		return []string{""}
	}
	for _, w := range u.live(now) {
		if !slices.Contains(out, w.Group) {
			out = append(out, w.Group)
		}
	}
	return out
}

// worst is the fullest window of a group.
func (u Usage) worst(group string, now int64) (best Window, ok bool) {
	for _, w := range u.of(group, now) {
		if !ok || w.Used > best.Used {
			best, ok = w, true
		}
	}
	return best, ok
}

// fullUntil is when the last used-up window of a group resets, or 0.
func (u Usage) fullUntil(group string, now int64) (t int64) {
	for _, w := range u.of(group, now) {
		if w.Used >= fullAt {
			t = max(t, w.ResetsAt)
		}
	}
	return t
}

// fullModel names a single model whose own limit is used up while the tool can
// still be used, if there is one.
func (u Usage) fullModel(now int64) string {
	if _, out := u.out(now); out || len(u.of("", now)) == 0 {
		return ""
	}
	for _, w := range u.live(now) {
		if w.Group != "" && w.Used >= fullAt {
			return w.Group
		}
	}
	return ""
}

// out reports whether every group is used up, and when the first one is back.
func (u Usage) out(now int64) (until int64, out bool) {
	for _, g := range u.groups(now) {
		t := u.fullUntil(g, now)
		if t == 0 {
			return 0, false
		}
		if until == 0 || t < until {
			until = t
		}
	}
	return until, until > 0
}

// room is the usage of the group with the most left.
func (u Usage) room(now int64) (used float64, ok bool) {
	for _, g := range u.groups(now) {
		if w, has := u.worst(g, now); has && (!ok || w.Used < used) {
			used, ok = w.Used, true
		}
	}
	return used, ok
}

// add puts a newer reading over an older one. Windows that the newer source
// does not mention are kept until they reset.
func (u Usage) add(n Usage) Usage {
	for _, w := range u.live(n.Updated) {
		if !slices.ContainsFunc(n.Windows, func(x Window) bool { return x.Group == w.Group && x.Name == w.Name }) {
			n.Windows = append(n.Windows, w)
		}
	}
	n.Trail = nil
	if ws := n.of(n.Active, n.Updated); len(ws) > 0 && n.Active == u.Active {
		for _, p := range u.Trail {
			if p.Used <= ws[0].Used && n.Updated-p.At < 3600 {
				n.Trail = append(n.Trail, p)
			} else {
				n.Trail = nil // it has reset, or this is too long ago
			}
		}
	}
	if ws := n.of(n.Active, n.Updated); len(ws) > 0 {
		if k := len(n.Trail); k == 0 || n.Trail[k-1].Used != ws[0].Used {
			n.Trail = append(n.Trail, Point{n.Updated, ws[0].Used})
		}
	}
	return n
}

// lasts estimates how long the shortest window holds at the pace of the last
// hour. It is 0 without a clear pace, or if the window resets before that.
func (u Usage) lasts(now int64) time.Duration {
	ws := u.of(u.Active, now)
	if len(ws) == 0 || len(u.Trail) < 2 {
		return 0
	}
	spent, took := ws[0].Used-u.Trail[0].Used, now-u.Trail[0].At
	if spent < 3 || took < 600 || ws[0].Used >= fullAt {
		return 0
	}
	left := int64((100 - ws[0].Used) / spent * float64(took))
	if ws[0].ResetsAt > 0 && now+left >= ws[0].ResetsAt {
		return 0
	}
	return time.Duration(left) * time.Second
}

func appHome() string {
	if d := setting("HOME"); d != "" {
		return d
	}
	return filepath.Join(userHome(), "."+app)
}

func userHome() string { h, _ := os.UserHomeDir(); return h }

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func readJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, v) == nil
}

// Limits belong to the account, so they are kept for all runs. Sessions and
// refusals belong to one run.
func usagePath(t *Tool) string { return filepath.Join(appHome(), "usage-"+t.ID+".json") }

func loadUsage(t *Tool) (u Usage) { readJSON(usagePath(t), &u); return u }

// saveUsage records a reading and returns it combined with what was known.
func saveUsage(t *Tool, n Usage) Usage {
	n = loadUsage(t).add(n)
	writeJSON(usagePath(t), n)
	return n
}

func sessionPath(run string, t *Tool) string { return filepath.Join(run, "session-"+t.ID+".json") }
func limitPath(run string, t *Tool) string   { return filepath.Join(run, "limit-"+t.ID+".json") }

func saveSession(run string, t *Tool, ref SessionRef) {
	var old SessionRef
	if ref.ID == "" || ref.Transcript == "" || (readJSON(sessionPath(run, t), &old) && old == ref) {
		return
	}
	writeJSON(sessionPath(run, t), ref)
}
