package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Session is what agentglide keeps from a tool's own session file: what people
// said, what failed and what was planned. The code itself is in the folder.
type Session struct {
	Title     string   // the tool's own title for the session
	User      []string // what the person asked for, oldest first
	Assistant []string // what the model told them, oldest first
	Speaker   string   // the tool that wrote the last message
	Summary   string   // the tool's own summary, if it compacted the session
	Files     []string // files the model edited
	Failures  []string // commands and edits that failed or were declined
	Steps     []Step
	Actions   []string          // tool calls made since the last message, oldest first
	Spent     map[string]tokens // for each model

	// Cut is when the last request was left without a full answer. Refused says
	// the file itself gives a usage limit as the reason.
	Cut     time.Time
	Refused bool
}

type Step struct{ Title, Status string }

// tokens are what a model has read and written. Old is what it had read before, which
// costs little.
type tokens struct{ In, Old, Out int }

func (a tokens) plus(b tokens, times int) tokens {
	return tokens{a.In + b.In*times, a.Old + b.Old*times, a.Out + b.Out*times}
}

func (s *Session) spend(model string, n tokens, times int) {
	if s.Spent == nil {
		s.Spent = map[string]tokens{}
	}
	s.Spent[model] = s.Spent[model].plus(n, times)
}

func (s *Session) Empty() bool { return len(s.User) == 0 && len(s.Assistant) == 0 }

// Claude Code marks a long text that was pasted. Where that is the whole message, it is
// a request like any other. Next to what somebody has typed the marks stay: they tell the
// next tool that these words can be from somewhere else.
var pasteMark, pasteOnly = regexp.MustCompile(`</?pasted_content\b[^>]*>`), regexp.MustCompile(`(?s)^\s*<pasted_content\b[^>]*>(.*)</pasted_content\b[^>]*>\s*$`)

// ask records what the person said.
func (s *Session) ask(t string) {
	if m := pasteOnly.FindStringSubmatch(t); m != nil && !pasteMark.MatchString(m[1]) {
		t = m[1]
	}
	if t = strings.TrimSpace(t); t != "" {
		s.User = append(s.User, t)
	}
}

// say records a message, which makes the actions before it old news.
func (s *Session) say(t string) {
	if t = strings.TrimSpace(t); t != "" {
		s.Assistant = append(s.Assistant, t)
		s.Actions = nil
	}
}

// did records a tool call: what it was for, if the model said, or its detail.
func (s *Session) did(name, purpose, detail string) (action string) {
	if purpose == "" {
		purpose = detail
	}
	action = strings.TrimSpace(name + ": " + oneLine(purpose, 160))
	s.Actions = append(s.Actions, action)
	return action
}

// cutOff marks a tool call that has no result: it was running when the tool
// had to stop.
func (s *Session) cutOff(action string) {
	if i := lastIndex(s.Actions, action); i >= 0 {
		s.Actions[i] += " (cut off before it finished)"
	}
}

func (s *Session) failed(f string) { s.Failures = addNew(s.Failures, f) }

func addNew(list []string, item string) []string {
	if item == "" || slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}

// then adds a later stretch of work by another tool.
func (s *Session) then(n *Session) {
	s.User = append(s.User, n.User...)
	if len(n.Assistant) > 0 {
		s.Assistant, s.Speaker, s.Actions = append(s.Assistant, n.Assistant...), n.Speaker, nil
	}
	s.Actions = append(s.Actions, n.Actions...)
	for _, f := range n.Files {
		s.Files = addNew(s.Files, f)
	}
	for _, f := range n.Failures {
		s.failed(f)
	}
	if n.Summary != "" {
		s.Summary = n.Summary
	}
	if len(n.Steps) > 0 {
		s.Steps = n.Steps
	}
}

// period is one stretch of a session. The zero value is all of it.
type period struct{ since, until time.Time }

func (p period) has(t time.Time) bool {
	return !t.Before(p.since) && (p.until.IsZero() || !t.After(p.until))
}

// Read reads one stretch of a tool's session file.
func (t *Tool) Read(path string, when period) (*Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return t.read(f, when)
}

func (t *Tool) read(r io.Reader, when period) (*Session, error) {
	s := &Session{Speaker: t.Name}
	err := t.Parse(s, r, when)
	return s, err
}

// ReadTail reads only the end of a session file: enough to see how it stopped.
func (t *Tool) ReadTail(path string, when period) (*Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if size, err := f.Seek(0, io.SeekEnd); err == nil {
		f.Seek(max(0, size-512<<10), io.SeekStart)
	}
	return t.read(f, when) // a first, partial line does not parse and is skipped
}

// eachLine calls f for every JSON line, whatever its length. A last line that
// is still being written fails to parse and is skipped by the callers.
func eachLine(from io.Reader, f func([]byte)) error {
	r := bufio.NewReaderSize(from, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 1 {
			f(line)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

var injected = regexp.MustCompile(`(?s)<system-reminder[^>]*>.*?</system-reminder[^>]*>`)

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

func blocks(raw json.RawMessage) (b []claudeBlock) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []claudeBlock{{Type: "text", Text: s}}
	}
	json.Unmarshal(raw, &b)
	return b
}

func parseClaude(s *Session, r io.Reader, when period) error {
	type call struct{ name, detail, action string }
	calls := map[string]call{}
	var open []string              // ids of calls without a result
	queued := map[string]bool{}    // typed while Claude was working, and not seen as a message yet
	counted := map[string]tokens{} // an answer has a line for each of its parts, all with the same numbers
	var tasks []Step
	err := eachLine(r, func(b []byte) {
		var l struct {
			Type        string    `json:"type"`
			Timestamp   time.Time `json:"timestamp"`
			IsMeta      bool      `json:"isMeta"`
			IsSidechain bool      `json:"isSidechain"`
			IsCompact   bool      `json:"isCompactSummary"`
			IsAPIError  bool      `json:"isApiErrorMessage"`
			Error       string    `json:"error"`
			Title       string    `json:"aiTitle"`
			Operation   string    `json:"operation"`
			Reason      string    `json:"reason"`
			Content     any       `json:"content"`
			Origin      struct {
				Kind string `json:"kind"`
			} `json:"origin"`
			Message struct {
				ID      string          `json:"id"`
				Model   string          `json:"model"`
				Content json.RawMessage `json:"content"`
				Usage   struct {
					In    int `json:"input_tokens"`
					Kept  int `json:"cache_creation_input_tokens"`
					Again int `json:"cache_read_input_tokens"`
					Out   int `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(b, &l) != nil {
			return
		}
		if l.Type == "ai-title" {
			s.Title = l.Title
		}
		if u := l.Message.Usage; u.Out > 0 && l.Message.ID != "" && when.has(l.Timestamp) {
			s.spend(l.Message.Model, counted[l.Message.ID], -1)
			counted[l.Message.ID] = tokens{u.In + u.Kept, u.Again, u.Out}
			s.spend(l.Message.Model, counted[l.Message.ID], 1)
		}
		if l.IsSidechain || l.IsMeta || !when.has(l.Timestamp) {
			return
		}
		if l.IsAPIError {
			s.Cut, s.Refused = l.Timestamp, l.Error == "rate_limit"
			return
		}
		switch l.Type {
		case "queue-operation":
			// Not every one of these becomes a message of its own later.
			t, _ := l.Content.(string)
			switch t = strings.TrimSpace(t); {
			case t == "" || !typed(t):
			case l.Operation == "enqueue":
				s.ask(t)
				queued[t] = true
			case l.Operation == "remove" && l.Reason != "absorbed_mid_turn" && queued[t]: // taken back
				i := lastIndex(s.User, t)
				s.User = slices.Delete(s.User, i, i+1)
				delete(queued, t)
			}
		case "assistant":
			if l.Message.Model == "<synthetic>" {
				return // Claude Code's own filler, not the model
			}
			s.Cut, s.Refused = time.Time{}, false
			for _, c := range blocks(l.Message.Content) {
				if c.ID != "" {
					open = append(open, c.ID)
				}
				switch c.Type {
				case "text":
					s.say(c.Text)
				case "tool_use":
					var in struct {
						FilePath     string `json:"file_path"`
						NotebookPath string `json:"notebook_path"`
						Command      string `json:"command"`
						Description  string `json:"description"`
						Pattern      string `json:"pattern"`
						Query        string `json:"query"`
						URL          string `json:"url"`
						Subject      string `json:"subject"`
						TaskID       string `json:"taskId"`
						Status       string `json:"status"`
						Todos        []struct {
							Content, Status string
						} `json:"todos"`
					}
					json.Unmarshal(c.Input, &in)
					file := in.FilePath + in.NotebookPath
					detail := in.Command + file + in.Pattern + in.Query + in.URL
					calls[c.ID] = call{c.Name, detail, s.did(c.Name, in.Description, detail)}
					switch c.Name {
					case "Edit", "Write", "MultiEdit", "NotebookEdit":
						s.Files = addNew(s.Files, file)
					case "TodoWrite":
						tasks = nil
						for _, t := range in.Todos {
							tasks = append(tasks, Step{t.Content, t.Status})
						}
					case "TaskCreate":
						tasks = append(tasks, Step{in.Subject, "pending"})
					case "TaskUpdate":
						if n, err := strconv.Atoi(in.TaskID); err == nil && n > 0 && n <= len(tasks) && in.Status != "" {
							tasks[n-1].Status = in.Status
						}
					}
				}
			}
		case "user":
			var text []string
			for _, c := range blocks(l.Message.Content) {
				switch c.Type {
				case "text":
					text = append(text, c.Text)
				case "tool_result":
					var out []string
					for _, r := range blocks(c.Content) {
						out = append(out, r.Text)
					}
					body, from := strings.TrimSpace(strings.Join(out, "\n")), calls[c.ToolUseID]
					open = slices.DeleteFunc(open, func(id string) bool { return id == c.ToolUseID })
					switch {
					case from.name == "AskUserQuestion" && !c.IsError:
						s.ask("(answering a question) " + body)
					case strings.HasPrefix(body, "[Tool call interrupted"): // by an earlier switch
					case c.IsError && strings.Contains(body, "stopped while running"): // with esc, as when it is paused
						s.cutOff(from.action)
					case c.IsError && strings.Contains(body, "doesn't want to proceed"):
						s.failed("The user declined: " + from.name + " " + oneLine(from.detail, 160))
					case c.IsError:
						s.failed(failure(from.name, from.detail, body))
					}
				}
			}
			t := strings.TrimSpace(injected.ReplaceAllString(strings.Join(text, "\n"), ""))
			switch {
			case t == "":
			case l.IsCompact:
				s.Summary = ownSummary(t)
				s.Failures = slices.Clone(last(s.Failures, 3)) // it covers the earlier ones
			case l.Origin.Kind != "" && l.Origin.Kind != "human":
			case !typed(t), strings.HasPrefix(t, "[Request interrupted"):
			case queued[t]:
				delete(queued, t)
			default:
				s.ask(t)
			}
		}
	})
	for _, id := range open {
		s.cutOff(calls[id].action)
	}
	s.Steps = openSteps(tasks)
	return err
}

// ownSummary is Claude Code's summary of a long session without what it tells
// itself around it.
func ownSummary(t string) string {
	if _, rest, ok := strings.Cut(t, "Summary:\n"); ok {
		t = rest
	}
	t, _, _ = strings.Cut(t, "\nIf you need specific details from before compaction")
	return strings.TrimSpace(t)
}

// typed tells what people write from slash commands, their output and notices.
func typed(t string) bool { return !strings.HasPrefix(t, "<") || strings.HasPrefix(t, "<pasted") }

func lastIndex(list []string, item string) int {
	for i := len(list) - 1; i >= 0; i-- {
		if list[i] == item {
			return i
		}
	}
	return -1
}

func openSteps(all []Step) (out []Step) {
	for _, t := range all {
		if t.Title != "" && t.Status != "deleted" {
			out = append(out, t)
		}
	}
	return out
}

var agyRequest = regexp.MustCompile(`(?s)<USER_REQUEST>\s*(.*?)\s*</USER_REQUEST>`)
var badExit = regexp.MustCompile(`Command exited with code ([1-9]\d*)`)

func parseAntigravity(s *Session, r io.Reader, when period) error {
	type call struct{ name, detail, action string }
	var queue []call // calls whose results have not been seen yet
	err := eachLine(r, func(b []byte) {
		var l struct {
			Source, Type, Status, Error, Content, Model string
			CreatedAt                                   time.Time `json:"created_at"`
			In                                          int       `json:"input_tokens"`
			Again                                       int       `json:"cache_read_tokens"`
			Out                                         int       `json:"output_tokens"`
			ToolCalls                                   []struct {
				Name string
				Args map[string]json.RawMessage
			} `json:"tool_calls"`
		}
		if json.Unmarshal(b, &l) != nil || !when.has(l.CreatedAt) {
			return
		}
		if l.Out > 0 {
			s.spend(l.Model, tokens{l.In, l.Again, l.Out}, 1)
		}
		switch l.Type {
		case "USER_INPUT":
			t := l.Content
			if m := agyRequest.FindStringSubmatch(t); m != nil {
				t = m[1]
			}
			s.ask(t)
			s.Cut = l.CreatedAt // until it is answered
		case "PLANNER_RESPONSE":
			s.say(l.Content)
			if len(l.ToolCalls) == 0 {
				s.Cut = time.Time{}
			}
			queue = nil
			for _, c := range l.ToolCalls {
				file := agyArg(c.Args["Path"])
				detail := agyArg(c.Args["CommandLine"]) + file + agyArg(c.Args["query"])
				queue = append(queue, call{c.Name, detail, s.did(c.Name, agyArg(c.Args["toolSummary"]), detail)})
				switch c.Name {
				case "write_file", "edit_file":
					s.Files = addNew(s.Files, file)
				case "update_steps":
					var steps []Step
					if json.Unmarshal([]byte(agyArg(c.Args["steps"])), &steps) == nil {
						s.Steps = openSteps(steps)
					}
				}
			}
		case "GENERIC":
			if l.Status == "RUNNING" {
				return
			}
			var from call
			if len(queue) > 0 {
				from, queue = queue[0], queue[1:]
			}
			if l.Status == "ERROR" {
				s.failed(failure(from.name, from.detail, l.Error))
			} else if m := badExit.FindString(l.Content); m != "" && from.name == "run_command" {
				s.failed(failure(from.name, from.detail, m))
			}
		}
	})
	for _, c := range queue {
		s.cutOff(c.action)
	}
	return err
}

// agyArg unwraps an argument. Antigravity stores each one as JSON text inside
// a JSON string.
func agyArg(raw json.RawMessage) string {
	var s, inner string
	if json.Unmarshal(raw, &s) != nil {
		return string(raw)
	}
	if json.Unmarshal([]byte(s), &inner) == nil {
		return inner
	}
	return s
}

func parseCodex(s *Session, r io.Reader, when period) error {
	type part struct{ Text string }
	texts := func(parts []part) string {
		var out []string
		for _, p := range parts {
			out = append(out, p.Text)
		}
		return strings.Join(out, "\n")
	}
	return eachLine(r, func(b []byte) {
		var l struct {
			Timestamp time.Time
			Type      string
			Payload   struct {
				Type, Message, Name, Arguments, Model string
				Output                                json.RawMessage
				Usage                                 struct {
					In    int `json:"input_tokens"`
					Again int `json:"cached_input_tokens"`
					Out   int `json:"output_tokens"`
				}
				Item struct {
					Type, Status, Query string
					Content             []part
					Command             []string
					Output              string `json:"aggregated_output"`
					ExitCode            int    `json:"exit_code"`
					Changes             map[string]json.RawMessage
				}
				Error *struct {
					Info json.RawMessage `json:"codex_error_info"`
				}
			}
		}
		if json.Unmarshal(b, &l) != nil && l.Type == "" || !when.has(l.Timestamp) {
			return
		}
		p := l.Payload
		switch l.Type + " " + p.Type {
		case "event_msg item_completed":
			switch i := p.Item; i.Type {
			case "UserMessage":
				s.ask(texts(i.Content))
				s.Cut, s.Refused = l.Timestamp, false
			case "AgentMessage":
				s.say(texts(i.Content))
			case "CommandExecution":
				cmd := strings.Join(i.Command, " ")
				if n := len(i.Command); n == 3 && strings.HasSuffix(i.Command[1], "c") { // zsh -lc "…"
					cmd = i.Command[2]
				}
				action := s.did("command", "", cmd)
				if i.ExitCode < 0 {
					s.cutOff(action)
				} else if i.Status == "declined" {
					s.failed("The user declined: command " + oneLine(cmd, 160))
				} else if i.ExitCode != 0 || i.Status == "failed" {
					s.failed(failure("command", cmd, "Exit code "+strconv.Itoa(i.ExitCode)+"\n"+i.Output))
				}
			case "FileChange":
				var files []string
				for f := range i.Changes {
					files = append(files, f)
				}
				sort.Strings(files)
				for _, f := range files {
					s.Files = addNew(s.Files, f)
				}
				s.did("edit", "", strings.Join(files, ", "))
			case "Extension":
				s.did("search", "", i.Query)
			}
		// Older versions of Codex.
		case "event_msg user_message":
			s.ask(p.Message)
		case "event_msg agent_message":
			s.say(p.Message)
		case "event_msg task_complete":
			s.Cut = time.Time{}
			if p.Error != nil {
				s.Cut, s.Refused = l.Timestamp, string(p.Error.Info) == `"usage_limit_exceeded"`
			}
		case "response_item function_call":
			var plan struct {
				Plan []struct{ Step, Status string }
			}
			if p.Name == "update_plan" && json.Unmarshal([]byte(p.Arguments), &plan) == nil {
				s.Steps = nil
				for _, x := range plan.Plan {
					s.Steps = append(s.Steps, Step{x.Step, x.Status})
				}
			}
		case "response_item custom_tool_call_output":
			var out string
			if json.Unmarshal(p.Output, &out) == nil && strings.HasPrefix(out, "apply_patch verification failed") {
				s.failed("edit → " + oneLine(out, 300))
			}
		default:
			if l.Type == "compacted" && p.Message != "" {
				s.Summary = p.Message
			}
			if l.Type == "token_usage_record" {
				s.spend(p.Model, tokens{p.Usage.In - p.Usage.Again, p.Usage.Again, p.Usage.Out}, 1)
			}
		}
	})
}

func failure(name, detail, why string) string {
	// The first line says how it ended; the cause is usually at the end.
	first, rest, _ := strings.Cut(strings.TrimSpace(why), "\n")
	first, rest = oneLine(first, 120), strings.Join(strings.Fields(rest), " ")
	if r := []rune(rest); len(r) > 240 {
		rest = "[…] " + string(r[len(r)-240:])
	}
	return strings.TrimSpace(name + " " + oneLine(detail, 160) + " → " + first + " " + rest)
}
