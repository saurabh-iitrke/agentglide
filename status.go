package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ownStatusLine finds the status line command the user has set for a tool, so
// modelbaton can add to it instead of hiding it.
func ownStatusLine(t *Tool, cwd string) string {
	files := []string{filepath.Join(agyConfig(), "settings.json")}
	if t == claude {
		files = []string{filepath.Join(cwd, ".claude", "settings.local.json"),
			filepath.Join(cwd, ".claude", "settings.json"), filepath.Join(claudeConfig(), "settings.json")}
	}
	for _, f := range files {
		var s struct {
			StatusLine struct {
				Command string `json:"command"`
			} `json:"statusLine"`
		}
		if readJSON(f, &s) && s.StatusLine.Command != "" {
			return s.StatusLine.Command
		}
	}
	return ""
}

// statusInput is what Claude Code and Antigravity send their status line.
type statusInput struct {
	SessionID  string `json:"session_id"`
	Transcript string `json:"transcript_path"`
	Cwd        string `json:"cwd"`
	State      string `json:"agent_state"`
	Model      struct {
		ID string `json:"id"`
	} `json:"model"`
	RateLimits map[string]struct {
		Used     float64 `json:"used_percentage"`
		ResetsAt float64 `json:"resets_at"`
	} `json:"rate_limits"`
	Quota map[string]struct {
		Remaining *float64  `json:"remaining_fraction"`
		ResetTime time.Time `json:"reset_time"`
		Disabled  bool      `json:"disabled"`
	} `json:"quota"`
}

func (in statusInput) usage(t *Tool) Usage {
	u := Usage{Updated: time.Now().Unix()}
	if t == claude {
		for _, w := range []struct{ key, name string }{{"five_hour", "5h"}, {"seven_day", "week"}} {
			if r, has := in.RateLimits[w.key]; has {
				u.Windows = append(u.Windows, Window{Name: w.name, Used: r.Used, ResetsAt: int64(r.ResetsAt)})
			}
		}
		return u
	}
	u.Active = agyGroup(in.Model.ID)
	for _, g := range []struct{ key, name string }{{"gemini", agyGemini}, {"3p", agyOther}} {
		for _, w := range []struct{ key, name string }{{"5h", "5h"}, {"weekly", "week"}} {
			if q, has := in.Quota[g.key+"-"+w.key]; has && q.Remaining != nil && !q.Disabled {
				u.Windows = append(u.Windows, Window{g.name, w.name, 100 * (1 - *q.Remaining), q.ResetTime.Unix()})
			}
		}
	}
	return u
}

// runStatus is the status line command modelbaton gives Claude Code and
// Antigravity. It records what the tool reports and prints modelbaton's line
// under the user's.
func runStatus(t *Tool, run string) {
	raw, _ := io.ReadAll(os.Stdin)
	var in statusInput
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	if own := ownStatusLine(t, in.Cwd); own != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		c := exec.CommandContext(ctx, "sh", "-c", own)
		c.Stdin = bytes.NewReader(raw)
		if out, _ := c.Output(); len(bytes.TrimSpace(out)) > 0 {
			fmt.Println(strings.TrimRight(string(out), "\n"))
		}
		cancel()
	}
	if _, err := os.Stat(run); err != nil {
		return // this modelbaton has ended
	}
	saveSession(run, t, SessionRef{in.SessionID, in.Transcript})
	u := reported(run, t, in.usage(t))
	fmt.Println(paintAll(statusLine(t, run, u, runWidth(run))))
	if t == antigravity && (in.State == "idle" || in.State == "error") && in.SessionID != "" {
		noteRefusal(run, t, in.Transcript, u)
	}
}

func reportedPath(run string, t *Tool) string {
	return filepath.Join(run, "reported-"+t.ID+".json")
}

// reported takes in the limits that a running tool shows. It shows the same
// numbers until its next reply, while another tab may have used more since, so
// only a change is news.
func reported(run string, t *Tool, u Usage) Usage {
	var old Usage
	readJSON(reportedPath(run, t), &old)
	news := len(u.Windows) > 0 && !slices.Equal(old.Windows, u.Windows)
	if news {
		old.Windows = u.Windows
		saveUsage(t, u)
	}
	if news || u.Active != old.Active {
		old.Active = u.Active
		writeJSON(reportedPath(run, t), old)
	}
	return usageIn(run, t)
}

// usageIn is a tool's usage as this run sees it: the model in use here decides
// which of its limits count, not the one in the tool's settings.
func usageIn(run string, t *Tool) Usage {
	var own Usage
	u := loadUsage(t)
	if readJSON(reportedPath(run, t), &own) && own.Active != "" && own.Active != u.Active {
		u.Active, u.Trail = own.Active, nil // the trail is that of the other models
	}
	return u
}

// noteRefusal looks at how a session stopped and records a refusal for the host
// to show. Claude Code has a hook for this; the others leave it in their file.
func noteRefusal(run string, t *Tool, path string, u Usage) {
	now := time.Now().Unix()
	until := u.fullUntil(u.Active, now)
	for try := 0; ; try++ {
		s, err := t.ReadTail(path, period{})
		if err != nil || s.Cut.IsZero() || !s.Refused && until == 0 {
			return
		}
		var old Limit
		if at := s.Cut.UnixMilli(); !readJSON(limitPath(run, t), &old) || old.At < at {
			// An unanswered request with nothing left means it was refused, once
			// a last answer has had time to reach the file.
			if !s.Refused && try == 0 {
				time.Sleep(500 * time.Millisecond)
				continue
			}
			msg := "Its usage limit is reached"
			if u.Active != "" {
				msg = "The limit for " + u.Active + " models is reached"
			}
			writeJSON(limitPath(run, t), Limit{msg, until, at, until > 0})
		}
		return
	}
}

// runHook handles Claude Code's SessionStart and StopFailure events. It prints
// nothing: a SessionStart hook's output would be added to the conversation.
func runHook(t *Tool, run string) {
	var in struct {
		Event      string `json:"hook_event_name"`
		SessionID  string `json:"session_id"`
		Transcript string `json:"transcript_path"`
		Error      string `json:"error"`
		Message    string `json:"last_assistant_message"`
	}
	raw, _ := io.ReadAll(os.Stdin)
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	if _, err := os.Stat(run); err != nil {
		return
	}
	saveSession(run, t, SessionRef{in.SessionID, in.Transcript})
	if in.Event == "StopFailure" && in.Error == "rate_limit" {
		now := time.Now()
		until := loadUsage(t).fullUntil("", now.Unix())
		seen := until > 0
		if !seen {
			until = resetTime(in.Message, now)
		}
		if in.Message == "" {
			in.Message = "Its usage limit is reached"
		}
		writeJSON(limitPath(run, t), Limit{oneLine(clean(in.Message), 200), until, now.UnixMilli(), seen})
	}
}

// standing is whether a tool can take over now, and if not, when.
type standing struct {
	state string
	until int64 // 0 when it is not known
}

const readyState, spentState, backState = "ready", "spent", "back"

// refusal is the last time the tool refused to go on in this run. When it did
// not say how long that lasts, its limits do.
func refusal(run string, t *Tool, u Usage) (l Limit, ok bool) {
	if !readJSON(limitPath(run, t), &l) {
		return l, false
	}
	if l.ResetsAt == 0 {
		if l.ResetsAt = u.fullUntil(u.Active, l.At/1000); l.ResetsAt > 0 {
			l.Seen = true
			writeJSON(limitPath(run, t), l)
		}
	}
	return l, true
}

func stand(run string, t *Tool, u Usage, now int64) standing {
	if until, out := u.out(now); out {
		return standing{spentState, until}
	}
	l, refused := refusal(run, t, u)
	if !refused {
		return standing{readyState, 0}
	}
	if _, more := u.room(now); more && len(u.groups(now)) > 1 {
		return standing{readyState, 0} // only some of its models had run out
	}
	// The limits have been read again since, and have room. That ends a refusal
	// that they explained, as after a bigger plan or an early reset, and one that
	// came without a time.
	newer := u.Updated > l.At/1000+30
	switch {
	case l.ResetsAt > now && !(l.Seen && newer), l.ResetsAt == 0 && now-l.At/1000 < 3600 && !newer:
		return standing{spentState, l.ResetsAt}
	case l.ResetsAt > 0:
		return standing{backState, 0}
	}
	return standing{readyState, 0}
}

func runWidth(run string) int {
	b, _ := os.ReadFile(filepath.Join(run, "cols"))
	if n, err := strconv.Atoi(string(b)); err == nil && n > 0 {
		return n
	}
	return 100
}

// statusLine is what modelbaton shows inside a tool: how much of its limits is
// used, how the other tools stand, and the key to press. When there is little
// room, the parts that matter least are left out.
func statusLine(t *Tool, run string, u Usage, cols int) []span {
	type part struct {
		section int
		drop    int // the highest goes first; 0 always stays
		spans   []span
	}
	now := time.Now().Unix()
	key, _ := hotkey()
	parts := []part{{0, 3, []span{{bold, app}}}}
	hot := false
	for i, w := range u.of(u.Active, now) {
		p := part{section: 0, spans: []span{{faint, w.Name + " "}}}
		if i == 0 {
			p.spans = append(append(p.spans, gauge(w.Used, 10)...), span{"", " "})
		} else if w.Used < nearAt {
			p.drop = 4
		}
		p.spans = append(p.spans, span{level(w.Used, ""), fmt.Sprintf("%.0f%%", w.Used)})
		if i == 0 && w.Used < warnAt {
			p.spans = append(p.spans, span{faint, " used"})
		}
		if w.Used >= warnAt && w.ResetsAt > 0 {
			hot = true
			p.spans = append(p.spans, span{level(w.Used, ""), " until " + clock(w.ResetsAt)})
		} else if left := u.lasts(now); i == 0 && left > 0 {
			p.spans = append(p.spans, span{faint, ", ~" + roughly(left) + " left"})
		}
		parts = append(parts, p)
	}
	for i, o := range tools {
		if o == t || o.path() == "" {
			continue
		}
		name, info := []span{{o.Colour, "● "}, {faint, o.Name}}, span{}
		ou := usageIn(run, o)
		switch s := stand(run, o, ou, now); s.state {
		case spentState:
			info = span{faint, " used up"}
			if s.until > 0 {
				info = span{faint, " back " + clock(s.until)}
			}
		case backState:
			info = span{green, " is back"}
		default:
			used, ok := ou.room(now)
			if !ok {
				continue
			}
			info = span{faint, fmt.Sprintf(" %.0f%% used", used)}
		}
		parts = append(parts, part{1, 1 + i%2, append(name, info)})
	}
	if _, err := os.Stat(filepath.Join(run, "waiting")); err == nil {
		parts = append(parts, part{2, 0, []span{{yellow, "handoff not sent yet · " + key.Name}}})
	} else if hot {
		parts = append(parts, part{2, 0, []span{{yellow, key.Name + " to hand off"}}})
	} else {
		parts = append(parts, part{2, 0, []span{{"", key.Name}, {faint, " switch"}}})
	}
	for {
		var line []span
		n, worst := 0, 0
		for i, p := range parts {
			if i > 0 && p.section != parts[i-1].section {
				line = append(line, span{faint, "  │  "})
			} else if i > 0 {
				line = append(line, span{"", "  "})
			}
			line = append(line, p.spans...)
			if p.drop > parts[worst].drop {
				worst = i
			}
		}
		for _, s := range line {
			n += width(s.text)
		}
		if n <= cols-4 || parts[worst].drop == 0 {
			return line
		}
		parts = append(parts[:worst], parts[worst+1:]...)
	}
}

func roughly(d time.Duration) string {
	if m := int(d.Minutes()); m < 100 {
		return fmt.Sprintf("%d min", max(5, m/5*5))
	}
	return fmt.Sprintf("%.0f h", d.Hours())
}
