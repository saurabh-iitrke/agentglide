package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Limits always come from the tools themselves; agentglide never estimates
// them. A running tool reports its own after every reply, through its status
// line. For the others agentglide asks with each tool's own usage command,
// which does not run a model and costs nothing.

func quiet(ctx context.Context, t *Tool, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, t.path(), args...)
	os.MkdirAll(appHome(), 0o700)
	c.Dir = appHome() // away from any project's own settings
	c.WaitDelay = time.Second
	return c
}

var claudeUsed = regexp.MustCompile(`(?m)^Current (session|week)(?: \(([^)]*)\))?: ([\d.]+)% used(.*)$`)
var claudeReset = regexp.MustCompile(`resets ([^(·]+?)\s*(?:\(([^)]+)\))?\s*(?:·.*)?$`)

func claudeLimits(ctx context.Context, t *Tool) (Usage, error) {
	// No hooks, no MCP servers and no saved session: only the numbers.
	out, err := quiet(ctx, t, "-p", "--no-session-persistence", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`, "/usage").Output()
	if err != nil {
		return Usage{}, err
	}
	return parseClaudeUsage(string(out), time.Now())
}

func parseClaudeUsage(text string, now time.Time) (Usage, error) {
	u := Usage{Updated: now.Unix()}
	for _, m := range claudeUsed.FindAllStringSubmatch(text, -1) {
		w := Window{Name: "5h", ResetsAt: resetTime(m[4], now)}
		if m[1] == "week" {
			w.Name = "week"
			if m[2] != "all models" {
				w.Group = m[2]
			}
		}
		w.Used, _ = strconv.ParseFloat(m[3], 64)
		u.Windows = append(u.Windows, w)
	}
	if len(u.Windows) == 0 {
		return u, errors.New("no limits in the answer")
	}
	return u, nil
}

// resetTime reads the end of a line such as "… · resets Dec 23 at 2am
// (Asia/Calcutta)" or "… · resets 6:30pm (Asia/Calcutta)". 0 if there is none.
func resetTime(line string, now time.Time) int64 {
	m := claudeReset.FindStringSubmatch(line)
	if m == nil {
		return 0
	}
	zone, err := time.LoadLocation(m[2])
	if err != nil || m[2] == "" {
		zone = now.Location()
	}
	now = now.In(zone)
	for _, layout := range []string{"Jan 2 at 3pm", "Jan 2 at 3:04pm", "Jan 2, 3pm", "Jan 2, 3:04pm", "3pm", "3:04pm"} {
		t, err := time.ParseInLocation(layout, m[1], zone)
		if err != nil {
			continue
		}
		if strings.HasPrefix(layout, "Jan") {
			t = t.AddDate(now.Year(), 0, 0)
			if t.Before(now.AddDate(0, 0, -1)) {
				t = t.AddDate(1, 0, 0)
			}
			return t.Unix()
		}
		t = time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, zone)
		if t.Before(now) {
			t = t.AddDate(0, 0, 1)
		}
		return t.Unix()
	}
	return 0
}

func agyLimits(ctx context.Context, t *Tool) (Usage, error) {
	out, err := quiet(ctx, t, "--no-server", "-p", "/usage").Output()
	if err != nil {
		return Usage{}, err
	}
	var s struct{ Model string }
	readJSON(filepath.Join(agyConfig(), "settings.json"), &s)
	return parseAgyUsage(string(out), s.Model, time.Now())
}

// agyGroup is the set of limits that a model draws on.
func agyGroup(model string) string {
	if model == "" {
		return "" // it is not known
	}
	if strings.HasPrefix(strings.ToLower(model), "gemini") {
		return agyGemini
	}
	return agyOther
}

const agyGemini, agyOther = "Gemini", "Claude and GPT"

// parseAgyUsage reads lines of: models, limit, percent left, time of reset.
func parseAgyUsage(text, model string, now time.Time) (Usage, error) {
	u := Usage{Updated: now.Unix(), Active: agyGroup(model)}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 4 {
			continue
		}
		left, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(f[2]), "%"), 64)
		at, err2 := time.Parse(time.RFC3339, strings.TrimSpace(f[3]))
		if err != nil || err2 != nil {
			continue
		}
		name := "week"
		if strings.Contains(strings.ToLower(f[1]), "hour") {
			name = "5h"
		}
		u.Windows = append(u.Windows, Window{agyGroup(f[0]), name, 100 - left, at.Unix()})
	}
	if len(u.Windows) == 0 {
		return u, errors.New("no limits in the answer")
	}
	return u, nil
}

func codexLimits(ctx context.Context, t *Tool) (Usage, error) {
	var a struct {
		RateLimits struct{ Primary, Secondary *codexWindow }
	}
	if err := codexAsk(ctx, t, "account/rateLimits/read", &a); err != nil {
		return Usage{}, err
	}
	u := Usage{Updated: time.Now().Unix(), Windows: codexWindows(a.RateLimits.Primary, a.RateLimits.Secondary)}
	if len(u.Windows) == 0 {
		return u, errors.New("no limits in the answer")
	}
	return u, nil
}

// codexSignedIn is more exact than "codex login status", which knows nothing of
// other model providers.
func codexSignedIn(ctx context.Context, t *Tool) (yes, known bool) {
	var a struct {
		Account            any
		RequiresOpenAIAuth bool
	}
	err := codexAsk(ctx, t, "account/read", &a)
	return a.Account != nil || !a.RequiresOpenAIAuth, err == nil
}

// codexAsk puts one question to Codex's app server, which runs no model for it.
func codexAsk(ctx context.Context, t *Tool, method string, answer any) error {
	hello := object{"id": 1, "method": "initialize", "params": object{"clientInfo": object{"name": app, "title": app, "version": version}}}
	return talk(quiet(ctx, t, "app-server"), hello, func(line []byte, send func(any)) (done bool, err error) {
		var m struct {
			ID     int
			Error  *struct{ Message string }
			Result json.RawMessage
		}
		if json.Unmarshal(line, &m) != nil {
			return false, nil
		}
		switch {
		case m.Error != nil:
			return true, errors.New(m.Error.Message)
		case m.ID == 1:
			send(object{"method": "initialized"})
			send(object{"id": 2, "method": method, "params": object{}})
		case m.ID == 2:
			return true, json.Unmarshal(m.Result, answer)
		}
		return false, nil
	})
}

// talk runs a program that takes and gives lines of JSON, until heard has all that
// it wants to know.
func talk(c *exec.Cmd, first any, heard func(line []byte, send func(any)) (done bool, err error)) error {
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	defer func() { in.Close(); c.Process.Kill(); c.Wait() }()
	send := func(v any) { io.WriteString(in, encode(v)+"\n") }
	send(first)
	lines := bufio.NewScanner(out)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		if done, err := heard(lines.Bytes(), send); done {
			return err
		}
	}
	return errors.New("no answer")
}

// codexWindow is a limit as Codex sends it: camel case from the app server,
// snake case to the status line.
type codexWindow struct {
	UsedPercent  float64 `json:"usedPercent"`
	WindowMins   int64   `json:"windowDurationMins"`
	ResetsAt     int64   `json:"resetsAt"`
	UsedPercent2 float64 `json:"used_percent"`
	WindowMins2  int64   `json:"window_minutes"`
	ResetsAt2    int64   `json:"resets_at"`
}

func codexWindows(list ...*codexWindow) (out []Window) {
	for _, w := range list {
		if w == nil {
			continue
		}
		mins, name := w.WindowMins+w.WindowMins2, ""
		switch {
		case mins >= 28*24*60:
			name = "month"
		case mins >= 7*24*60:
			name = "week"
		case mins > 0:
			name = strconv.FormatInt(max(1, mins/60), 10) + "h"
		default:
			continue
		}
		out = append(out, Window{Name: name, Used: w.UsedPercent + w.UsedPercent2, ResetsAt: w.ResetsAt + w.ResetsAt2})
	}
	return out
}

// signedIn asks the tool itself. known is false when it gave no clear answer.
func (t *Tool) signedIn(ctx context.Context) (yes, known bool) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if t.SignedIn != nil {
		return t.SignedIn(ctx, t)
	}
	err := quiet(ctx, t, t.Check...).Run()
	var exit *exec.ExitError
	return err == nil, err == nil || ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() == 1
}

// refresh asks the tools for their limits, unless what is known is newer than
// maxAge. Answers arrive on the main loop.
func (h *Host) refresh(maxAge time.Duration) {
	h.scout(10 * time.Minute)
	for _, t := range tools {
		if t.path() != "" && (maxAge == 0 || time.Since(time.Unix(loadUsage(t).Updated, 0)) >= maxAge) {
			h.ask(t, maxAge == 0)
		}
	}
}

// ask reads the limits of one tool. An answer that is on its way already can be
// from before what has just happened; now asks once more after it.
func (h *Host) ask(t *Tool, now bool) {
	if h.asking[t] {
		h.askAgain[t] = h.askAgain[t] || now
		return
	}
	h.asking[t] = true
	go func() {
		ctx, cancel := context.WithTimeout(h.ctx, 25*time.Second)
		defer cancel()
		yes, known := t.signedIn(ctx)
		var u Usage
		err := errors.New("signed out")
		if yes || !known {
			u, err = t.Limits(ctx, t)
		}
		h.later <- func() {
			delete(h.asking, t)
			if known {
				h.signedOut[t] = !yes
			}
			if err == nil {
				if own := h.usage(t).Active; h.kid(t) != nil && own != "" {
					u.Active = own
				}
				saveUsage(t, u)
			}
			if h.askAgain[t] {
				delete(h.askAgain, t)
				h.ask(t, false)
			}
			h.freshen()
		}
	}()
}
