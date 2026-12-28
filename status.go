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
	"strings"
	"time"
)

// ownStatusLine finds the status line command the user has set for a tool, so
// agentglide can keep it.
func ownStatusLine(t *Tool, project string) string {
	files := []string{filepath.Join(agyConfig(), "settings.json")}
	if t.real() == claude {
		files = []string{filepath.Join(claudeConfig(), "settings.json")}
		if project != "" {
			files = append([]string{filepath.Join(project, ".claude", "settings.local.json"), filepath.Join(project, ".claude", "settings.json")}, files...)
		}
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
	Workspace  struct {
		Project string `json:"project_dir"` // where it was opened; the user has trusted that one
	} `json:"workspace"`
	State string `json:"agent_state"`
	Model struct {
		ID     string `json:"id"`
		Name   string `json:"display_name"`
		Effort string `json:"effort"` // Antigravity's
	} `json:"model"`
	Effort struct { // Claude Code's
		Level string `json:"level"`
	} `json:"effort"`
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
	if t.real() == claude {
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

// runStatus is the status line command agentglide gives Claude Code and
// Antigravity. It records what the tool reports and shows the user's own line.
func runStatus(t *Tool, run string) {
	raw, _ := io.ReadAll(os.Stdin)
	var in statusInput
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	if own := ownStatusLine(t, in.Workspace.Project); own != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		c := exec.CommandContext(ctx, "sh", "-c", own)
		c.Stdin = bytes.NewReader(raw)
		if out, _ := c.Output(); len(bytes.TrimSpace(out)) > 0 {
			fmt.Println(strings.TrimRight(string(out), "\n"))
		}
		cancel()
	}
	if _, err := os.Stat(run); err != nil {
		return // this agentglide has ended
	}
	saveSession(run, t, SessionRef{in.SessionID, in.Transcript})
	effort := in.Effort.Level + in.Model.Effort
	id, _, _ := strings.Cut(in.Model.ID, "[") // such as "[1m]", for its longer memory
	noteModel(run, t, inUse{use{strings.TrimSuffix(id, "-"+effort), effort}, in.Model.Name})
	u := reported(run, t, in.usage(t))
	if t.real() == antigravity && (in.State == "idle" || in.State == "error") && in.SessionID != "" {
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
		u.Active = own.Active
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
