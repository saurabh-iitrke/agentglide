package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

// The test binary plays every part: linked under the name of a tool it acts as
// that tool, and under agentglide's name it is agentglide.
func TestMain(m *testing.M) {
	codex.Also = nil
	name := filepath.Base(os.Args[0])
	if name == app {
		if d, err := time.ParseDuration(os.Getenv("LINGER")); err == nil {
			linger = d
		}
		os.Exit(run(os.Args[1:]))
	}
	if t := toolByName(name); t != nil {
		os.Exit(playTool(t, os.Args[1:]))
	}
	// No test may reach the real tools, their accounts or the user's own settings, not
	// even with something that still runs when a test is over.
	dir, err := os.MkdirTemp("", app)
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", dir)
	os.Setenv("AGENTGLIDE_HOME", filepath.Join(dir, "own"))
	os.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// fake is a tool with a made-up model. It keeps its session file, reports its
// limits and its state, draws on the same screen and closes in the way of the
// real one. Files named after it in the home folder steer it: used (percent),
// reset (time), signedout, closes, deaf, slow (works until the file is gone, or esc;
// not if it says stubborn, or stuck, and then it does not read either),
// wakes (begins with this by itself), asks (needs a "y", and writes down in answers what it gets), mute (does not
// report its state), own (the effort that it is set to), bigout (the model Big has
// reached a limit of its own), adds (what its answers end with), says (its next answers, with ==== between them),
// wonders (what it asks the tool that it helps), hold (tells its limits only when the file is gone,
// as they were when it was asked), refuses (what it may not do without a window, one for each time).
type fake struct {
	*Tool
	id, path, status, hook string
	model, effort          string
	resumed                bool
	keys                   chan []byte
	early                  []byte
	term                   chan os.Signal
	loaded                 bool
	server                 []string // the command of agentglide's server, for Claude Code
	ask                    func(method string, params any) string
	last                   string // its last answer
	full                   bool   // which was only that its limit is reached
}

func home(name string) string { return filepath.Join(os.Getenv("HOME"), name) }

func (f *fake) told(what string) string {
	b, _ := os.ReadFile(home(f.ID + "." + what))
	return string(b)
}

// its is told of the tool itself, which has the limits of its helper as well.
func (f *fake) its(what string) string {
	b, _ := os.ReadFile(home(f.real().ID + "." + what))
	return string(b)
}

func (f *fake) used() float64 { n, _ := strconv.ParseFloat(f.its("used"), 64); return n }
func (f *fake) reset() int64 {
	if n, _ := strconv.ParseInt(f.its("reset"), 10, 64); n > 0 {
		return n
	}
	return time.Now().Add(time.Hour).Unix()
}

func playTool(t *Tool, args []string) int {
	if helping := toolByID(setting("TOOL")); helping != nil && helping.of == t {
		t = helping // as such it has files of its own
	}
	f := &fake{Tool: t}
	t = t.real()
	line := strings.Join(args, " ")
	switch {
	case t.Check != nil && strings.HasPrefix(line, strings.Join(t.Check, " ")):
		if exists(home(t.ID + ".signedout")) {
			return 1
		}
		return 0
	case line == strings.Join(t.Login, " "):
		fmt.Print("SIGN IN TO " + t.ID + "\r\n")
		bufio.NewReader(os.Stdin).ReadString('\n')
		os.Remove(home(t.ID + ".signedout"))
		return 0
	case strings.HasSuffix(line, "-p /usage") || t == claude && strings.HasSuffix(line, "/usage"):
		at := time.Unix(f.reset(), 0)
		if t == claude {
			if time.Until(at) < time.Minute { // it tells only the minute, and that may have begun
				return 1
			}
			answer := fmt.Sprintf("Current session: %.0f%% used · 1h of 5h · resets %s (UTC)\n", f.used(), at.UTC().Format("Jan 2 at 3:04pm"))
			note(home(f.ID+".asked"), "x")
			for f.told("hold") != "" {
				time.Sleep(20 * time.Millisecond)
			}
			fmt.Print(answer)
			if f.told("bigout") != "" {
				fmt.Printf("Current week (Big): 100%% used · resets %s (UTC)\n", at.UTC().Format("Jan 2 at 3:04pm"))
			}
		} else {
			fmt.Printf("Gemini Models\tFive Hour Limit Remaining\t%.0f%%\t%s\n", 100-f.used(), at.UTC().Format(time.RFC3339))
		}
		return 0
	case line == "--no-server models":
		fmt.Print("gemini-4-neon-high\tGemini Neon (High)\ngemini-4-neon-low\tGemini Neon (Low)\ngemini-pro-team\tTeam (Carbon)\nclaude-big-low\tClaude Big (Low)\n")
		return 0
	case strings.Contains(line, "--input-format stream-json"):
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			var q struct {
				ID string `json:"request_id"`
			}
			json.Unmarshal(in.Bytes(), &q)
			levels := []string{"low", "medium", "high"}
			answer := object{"models": []object{
				{"value": "default", "displayName": "Default (recommended)", "resolvedModel": "claude-big-6"},
				{"value": "big", "displayName": "Big 6", "resolvedModel": "claude-big-6", "description": "For complex work", "supportedEffortLevels": levels},
				{"value": "small", "displayName": "Small 6", "resolvedModel": "claude-small-6", "description": "For quick answers"},
				{"value": "claude-big-5", "displayName": "Big 5", "resolvedModel": "claude-big-5", "description": "The one before", "overflow": true, "supportedEffortLevels": levels}}}
			if q.ID == "get_settings" {
				answer = object{"applied": object{"model": "claude-big-6", "effort": pick(f.told("own") == "", "high", f.told("own"))}}
			}
			fmt.Println(encode(object{"type": "control_response", "response": object{"subtype": "success", "request_id": q.ID, "response": answer}}))
		}
		return 0
	case t == claude && strings.HasPrefix(line, "-p "), t == codex && strings.HasPrefix(line, "exec "), t == antigravity && strings.Contains(line, "--output-format json"):
		return f.once(args)
	case line == "app-server":
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			if strings.Contains(in.Text(), "rateLimits/read") {
				fmt.Printf(`{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":%v,"windowDurationMins":300,"resetsAt":%d}}}}`+"\n", f.used(), f.reset())
			} else if strings.Contains(in.Text(), "account/read") {
				account := "null"
				if !exists(home(t.ID + ".signedout")) {
					account = "{}"
				}
				fmt.Printf(`{"id":2,"result":{"account":%s,"requiresOpenaiAuth":true}}`+"\n", account)
			} else if strings.Contains(in.Text(), "model/list") {
				levels := []object{{"reasoningEffort": "low"}, {"reasoningEffort": "medium"}, {"reasoningEffort": "high"}}
				fmt.Println(encode(object{"id": 2, "result": object{"data": []object{
					{"model": "gpt-x", "displayName": "GPT-X", "description": "For everyday work", "isDefault": true, "defaultReasoningEffort": "medium", "supportedReasoningEfforts": levels},
					{"model": "gpt-y", "displayName": "GPT-Y", "description": "Small and quick", "defaultReasoningEffort": "low", "supportedReasoningEfforts": levels[:2]},
					{"model": "gpt-6.2-sol", "displayName": "GPT-6.2-Sol", "description": "Fast", "defaultReasoningEffort": "low", "supportedReasoningEfforts": levels},
					{"model": "gpt-6-luna", "displayName": "GPT-6-Luna", "description": "Small", "defaultReasoningEffort": "medium", "supportedReasoningEfforts": levels},
					{"model": "gpt-5-sol", "displayName": "GPT-5-Sol", "description": "Legacy model", "defaultReasoningEffort": "medium", "supportedReasoningEfforts": levels},
					{"model": "gpt-z", "displayName": "GPT-Z", "hidden": true}}}}))
			} else if strings.Contains(in.Text(), "config/read") {
				fmt.Println(`{"id":2,"result":{"config":{"model":null,"model_reasoning_effort":"high"}}}`)
			} else if strings.Contains(in.Text(), "initialize\"") {
				fmt.Println(`{"id":1,"result":{}}`)
			}
		}
		return 0
	}
	return f.play(args)
}

func note(path, text string) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	w, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	w.WriteString(text + "\n")
	w.Close()
}

func say(format string, a ...any) { fmt.Printf(format+"\r\n", a...) }

func (f *fake) play(args []string) int {
	note(home(f.ID+".args"), strings.Join(args, "\n")+"\n----")
	if f.told("closes") != "" {
		say("%s CLOSES", f.ID)
		return 1
	}
	cwd, _ := os.Getwd()
	prompt := ""
	for i := 0; i < len(args); i++ {
		next := func() string { i++; return args[i] }
		switch a := args[i]; a {
		case "--settings":
			var s struct {
				StatusLine struct{ Command string }
				Hooks      map[string][]struct{ Hooks []struct{ Command string } }
			}
			json.Unmarshal([]byte(next()), &s)
			f.status = s.StatusLine.Command
			if h := s.Hooks["StopFailure"]; h != nil {
				f.hook = h[0].Hooks[0].Command
			}
		case "--resume", "--conversation", "resume":
			f.id, f.resumed = next(), true
		case "-m", "--model":
			f.model = next()
		case "--effort":
			f.effort = next()
		case "-c", "--add-dir", "--append-system-prompt":
			if v, ok := strings.CutPrefix(next(), "model_reasoning_effort="); ok {
				f.effort = strings.Trim(v, `"`)
			}
		case "--mcp-config":
			var c struct {
				Servers map[string]struct {
					Command string
					Args    []string
				} `json:"mcpServers"`
			}
			json.Unmarshal([]byte(next()), &c)
			f.server = append([]string{c.Servers[app].Command}, c.Servers[app].Args...)
		case "--permission-mode", "--mode":
			next()
		case "--no-server", "--no-daemon", "--prompt-interactive", "--verbose":
		default:
			prompt = a
		}
	}
	f.begin(cwd, "cli")
	footer := func() {}
	if f.server != nil {
		c := exec.Command(f.server[0], f.server[1:]...)
		f.connect(c)
	}
	if f.real() == codex {
		footer = f.footer(args)
	}
	old, _ := term.MakeRaw(0)
	defer term.Restore(0, old)
	f.term = make(chan os.Signal, 1)
	signal.Notify(f.term, syscall.SIGTERM)
	// All of them ask the terminal a few things at the start. The answers must
	// come back to them and to nobody else.
	fmt.Print("\x1b[?2004h\x1b]7501;?\x1b\\\x1b]11;?\x07\x1b[c\x1b[?1049h")
	if f.real() == antigravity { // only its first picture is on the other screen
		fmt.Print("\x1b[2JLOADING")
		time.Sleep(30 * time.Millisecond)
		fmt.Print("\x1b[?1049l")
	}
	f.keys = make(chan []byte)
	go func() {
		for {
			b := make([]byte, 4096)
			n, err := os.Stdin.Read(b)
			if err != nil {
				return
			}
			f.keys <- b[:n]
		}
	}()
	say("%s READY", f.ID)
	go footer()
	f.is("idle")
	f.report("idle")
	if f.real() == antigravity {
		f.report("idle")
	}
	if prompt != "" && f.told("deaf") == "" {
		f.message(prompt)
	}
	bye := func(why string) {
		if f.real() != antigravity {
			fmt.Print("\x1b[?1049l")
		}
		say("%s ENDED BY %s", f.ID, why)
	}
	typed, breaks := "", 0
	for {
		var b []byte
		if b, f.early = f.early, nil; b == nil {
			select {
			case <-f.term:
				bye("SIGNAL")
				return 0
			case b = <-f.keys:
			case <-time.After(100 * time.Millisecond):
				if text := f.told("wakes"); text != "" {
					os.Remove(home(f.ID + ".wakes"))
					f.message(text)
				}
				continue
			}
		}
		for len(b) > 0 {
			t, rest, ok := next(b)
			if !ok {
				t, rest = token{raw: b}, nil
			}
			b = rest
			switch raw := string(t.raw); {
			case t.kind == ']' && strings.HasPrefix(t.args, "11;"):
				say("%s KNOWS THE COLOUR", f.ID)
			case t.kind == '[' && t.id == "?c":
				say("%s KNOWS THE TERMINAL", f.ID)
			case t.kind == ']' || t.kind == '[' && raw != pasteStart && raw != pasteEnd:
			case raw == "\x03":
				if breaks++; breaks == 2 {
					bye("KEY")
					return 0
				}
			case raw == "\r" && strings.Count(typed, pasteStart) == strings.Count(typed, pasteEnd):
				text := strings.NewReplacer(pasteStart, "", pasteEnd, "").Replace(typed)
				typed = ""
				if text == "quit" {
					bye("YOU")
					return 7
				}
				f.message(text)
			case raw == "\x7f":
				_, n := utf8.DecodeLastRuneInString(typed)
				typed = typed[:len(typed)-n]
			default:
				typed += raw
			}
		}
	}
}

// begin sets what it was not told, and where it keeps its session.
func (f *fake) begin(cwd, source string) {
	if f.id == "" {
		f.id = f.ID + "-" + strconv.Itoa(os.Getpid())
	}
	if f.model == "" {
		f.model = map[*Tool]string{claude: "big", codex: "gpt-x", antigravity: "gemini-4-neon-high"}[f.real()]
	}
	if f.effort == "" {
		f.effort = "high"
	}
	switch f.real() {
	case claude:
		f.path = filepath.Join(claudeConfig(), "projects", notAlnum.ReplaceAllString(cwd, "-"), f.id+".jsonl")
	case antigravity:
		f.path = filepath.Join(agyConfig(), "brain", f.id, ".system_generated", "logs", "transcript.jsonl")
	case codex:
		f.path = filepath.Join(codexConfig(), "sessions", "2026", "12", "22", "rollout-2026-12-22T10-00-00-"+f.id+".jsonl")
		if !f.resumed {
			note(f.path, encode(object{"type": "session_meta", "payload": object{"id": f.id, "cwd": cwd, "source": source}}))
		}
	}
}

// once is a run without a window. It prints its answer in the form of the real tool, and
// nothing else.
func (f *fake) once(args []string) int {
	note(home(f.ID+".alone"), strings.Join(args, "\n")+"\n----")
	for _, v := range os.Environ() { // only the names: whoever runs the tests can have keys there
		name, _, _ := strings.Cut(v, "=")
		note(home(f.ID+".env"), name)
	}
	for i, a := range args[:len(args)-1] {
		switch a {
		case "--resume", "resume", "--conversation":
			f.id, f.resumed = args[i+1], true
		case "-m", "--model":
			f.model = args[i+1]
		}
	}
	cwd, _ := os.Getwd()
	f.begin(cwd, "exec")
	f.term = make(chan os.Signal, 1)
	signal.Notify(f.term, syscall.SIGTERM)
	out, nowhere := os.Stdout, must(os.OpenFile(os.DevNull, os.O_WRONLY, 0))
	print := func(v object) { fmt.Fprintln(out, encode(v)) }
	if exists(home(f.ID+".signedout")) && os.Getenv(f.Key) == "" {
		f.last, f.full = "Not logged in", true
	} else if what, more, _ := strings.Cut(f.told("refuses"), "\n"); what != "" {
		f.set("refuses", more)
		print(object{"conversation_id": f.id, "status": "SUCCESS", "response": "", "denied_actions": []object{{"action": what, "display_name": "It"}}})
		return 0
	} else {
		os.Stdout = nowhere
		f.message(args[len(args)-1])
	}
	switch f.real() {
	case claude:
		print(object{"type": "result", "subtype": "success", "is_error": f.full, "result": f.last, "session_id": f.id, "permission_denials": []object{}})
	case codex:
		print(object{"type": "thread.started", "thread_id": f.id})
		if f.full {
			print(object{"type": "error", "message": f.last})
			print(object{"type": "turn.failed", "error": object{"message": f.last}})
			break
		}
		print(object{"type": "item.completed", "item": object{"id": "item_0", "type": "agent_message", "text": "I look at it."}})
		print(object{"type": "item.completed", "item": object{"id": "item_1", "type": "agent_message", "text": f.last}})
		print(object{"type": "turn.completed", "usage": object{"input_tokens": 1}})
	case antigravity:
		if f.full {
			print(object{"conversation_id": f.id, "status": "ERROR", "response": "", "error": f.last})
		} else {
			print(object{"conversation_id": f.id, "status": "SUCCESS", "response": f.last + "\n", "num_turns": 1})
		}
	}
	return pick(f.full, 1, 0)
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func (f *fake) set(what, text string) {
	if text == "" {
		os.Remove(home(f.ID + "." + what))
	} else {
		os.WriteFile(home(f.ID+"."+what), []byte(text), 0o644)
	}
}

// is reports the state in the way of OSC 7501.
func (f *fake) is(state string) {
	if f.told("mute") == "" {
		fmt.Print("\x1b]7501;state=" + state + ":app=" + f.ID + "\x1b\\")
	}
}

// message is one turn. "make x" makes the file x.
func (f *fake) message(text string) {
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	text = strings.TrimSpace(text)
	short := oneLine(text, 40)
	switch {
	case !letterPath.MatchString(text):
	case strings.HasPrefix(text, "Carry on"), strings.HasPrefix(text, "You are back"):
		short = "the rest of the work"
	case strings.HasPrefix(text, "Check"):
		short = "the check, two mistakes"
	default:
		short = "read the answer"
	}
	f.is("working")
	written := false
	request := func() { // they write it down at once, here only where a test looks
		if written {
			return
		}
		switch written = true; f.real() {
		case claude:
			note(f.path, encode(object{"type": "user", "timestamp": now, "origin": object{"kind": "human"}, "message": object{"content": text}}))
		case antigravity:
			note(f.path, encode(object{"type": "USER_INPUT", "created_at": now, "content": "<USER_REQUEST>\n" + text + "\n</USER_REQUEST>"}))
			cwd, _ := os.Getwd()
			writeJSON(filepath.Join(agyConfig(), "cache", "last_conversations.json"), map[string]string{cwd: f.id})
		case codex:
			note(f.path, encode(object{"timestamp": now, "type": "event_msg", "payload": object{"type": "item_completed",
				"item": object{"type": "UserMessage", "content": []object{{"type": "text", "text": text}}}}}))
		}
	}
	for how := f.told("slow"); how != ""; how = f.told("slow") {
		if how == "stuck" { // it does not even read
			time.Sleep(20 * time.Millisecond)
			continue
		}
		select {
		case b := <-f.keys:
			stops := string(b) == "\x1b" || string(b) == "\x03" && f.real() == codex
			if note(home(f.ID+".pressed"), strconv.Quote(string(b))); stops && how != "stubborn" {
				switch f.real() { // they write down the request at once
				case claude:
					for _, said := range []string{text, "[Request interrupted by user]"} {
						note(f.path, encode(object{"type": "user", "timestamp": now, "origin": object{"kind": "human"}, "message": object{"content": []object{{"type": "text", "text": said}}}}))
					}
				case codex:
					note(f.path, encode(object{"timestamp": now, "type": "event_msg", "payload": object{"type": "item_completed",
						"item": object{"type": "UserMessage", "content": []object{{"type": "text", "text": text}}}}}))
				}
				say("%s STOPPED: %s", f.ID, short)
				f.is("idle")
				return
			}
			f.early = append(f.early, b...)
		case <-f.term:
			os.Exit(0)
		case <-time.After(20 * time.Millisecond):
		}
	}
	refused := f.used() >= 100 || f.model == "big" && f.told("bigout") != "" // it can come in the middle
	if f.told("asks") != "" {
		os.Remove(home(f.ID + ".asks"))
		request()
		say("%s ASKS: may I?", f.ID)
		f.is("blocked:kind=permission")
		for answer := ""; answer != "y"; {
			answer = string(<-f.keys)
			note(home(f.ID+".answers"), strconv.Quote(answer))
			if answer == "n" {
				say("%s STOPPED: %s", f.ID, short)
				f.is("idle")
				return
			}
		}
		f.is("working")
	}
	if rest, ok := strings.CutPrefix(text, "give away "); ok {
		f.giveAway(rest)
	}
	if w := strings.Fields(text); len(w) > 2 && (w[0] == tellTool || w[0] == replyTool) {
		f.tells(w)
	}
	if q := f.told("wonders"); q != "" {
		os.Remove(home(f.ID + ".wonders"))
		if f.real() == antigravity {
			out, _ := exec.Command(home("bin/"+app), "ask", q).Output()
			note(home(f.ID+".told"), string(out))
		} else {
			f.use(askTool, object{"question": q})
		}
	}
	reply := f.ID + " did: " + short
	if says := f.told("says"); says != "" {
		reply, says, _ = strings.Cut(says, "\n====\n")
		f.set("says", says)
	}
	if more := f.told("adds"); more != "" {
		reply += ". " + more
	}
	if name, ok := strings.CutPrefix(text, "make "); ok && !refused {
		os.WriteFile(name, []byte("by "+f.ID+"\n"), 0o644)
	}
	request()
	switch f.real() {
	case claude:
		if refused {
			said := "You've hit your session limit"
			note(f.path, encode(object{"type": "assistant", "timestamp": now, "isApiErrorMessage": true, "error": "rate_limit",
				"message": object{"content": []object{{"type": "text", "text": said}}}}))
			f.call(f.hook, object{"hook_event_name": "StopFailure", "error": "rate_limit", "session_id": f.id, "transcript_path": f.path, "last_assistant_message": said})
		} else {
			for _, part := range []string{reply, ""} { // each part of an answer is a line, with the same numbers
				note(f.path, encode(object{"type": "assistant", "timestamp": now, "message": object{"id": "msg_" + now, "model": "claude-" + f.model + "-6",
					"usage": object{"input_tokens": 1000, "cache_creation_input_tokens": 500, "cache_read_input_tokens": 9000, "output_tokens": 200}, "content": []object{{"type": "text", "text": part}}}}))
			}
		}
	case antigravity:
		if !refused {
			note(f.path, encode(object{"type": "PLANNER_RESPONSE", "created_at": now, "content": reply, "model": f.model, "input_tokens": 3000, "cache_read_tokens": 100, "output_tokens": 50}))
		}
	case codex:
		item := func(kind, text string) {
			note(f.path, encode(object{"timestamp": now, "type": "event_msg", "payload": object{"type": "item_completed",
				"item": object{"type": kind, "content": []object{{"type": "text", "text": text}}}}}))
		}
		end := object{"type": "task_complete"}
		if refused {
			end["error"] = object{"message": "You've hit your usage limit.", "codex_error_info": "usage_limit_exceeded"}
		} else {
			item("AgentMessage", reply)
			note(f.path, encode(object{"timestamp": now, "type": "token_usage_record", "payload": object{"model": f.model, "usage": object{"input_tokens": 5000, "cached_input_tokens": 1000, "output_tokens": 70}}}))
		}
		note(f.path, encode(object{"timestamp": now, "type": "event_msg", "payload": end}))
	}
	if f.last, f.full = reply, refused; refused {
		f.last = "You've hit your usage limit."
		reply = f.ID + " refused: " + short
	}
	say("%s", strings.ReplaceAll(reply, "\n", "\r\n"))
	f.is("done")
	f.report("idle")
}

func (f *fake) call(command string, in any) string {
	c := exec.Command("sh", "-c", command)
	c.Stdin = strings.NewReader(encode(in))
	out, _ := c.Output()
	return strings.TrimSpace(string(out))
}

// report runs the status line command and shows what it prints.
func (f *fake) report(state string) {
	cwd, _ := os.Getwd()
	in := object{"session_id": f.id, "transcript_path": f.path, "cwd": cwd, "agent_state": state}
	switch f.real() {
	case claude:
		in["rate_limits"] = object{"five_hour": object{"used_percentage": f.used(), "resets_at": f.reset()}}
		in["model"] = object{"id": map[string]string{"big": "claude-big-6[1m]", "small": "claude-small-6"}[f.model], "display_name": "A model"}
		in["effort"] = object{"level": f.effort}
	case antigravity:
		if !f.loaded { // at first it has only the name of its model, and no limits
			f.loaded = true
			in["model"] = object{"id": "Gemini Neon (High)", "display_name": "Gemini Neon (High)"}
			break
		}
		_, level, _ := strings.Cut(strings.TrimPrefix(f.model, "gemini-4-"), "-")
		in["model"] = object{"id": f.model, "display_name": "Gemini", "effort": level}
		in["quota"] = object{"gemini-5h": object{"remaining_fraction": 1 - f.used()/100, "reset_time": time.Unix(f.reset(), 0).UTC()}}
	default:
		return
	}
	if line := f.call(f.status, in); line != "" {
		say("%s", line)
	}
}

var serverConfig = regexp.MustCompile(`command=("[^"]*"),args=(\[[^\]]*\]),env=\{([^}]*)\}`)

// footer reads the status line the way Codex does, from an MCP server, and gives
// back what shows it from then on.
func (f *fake) footer(args []string) (show func()) {
	m := serverConfig.FindStringSubmatch(strings.Join(args, " "))
	if m == nil {
		panic("no status line server in the arguments")
	}
	var command string
	var rest []string
	json.Unmarshal([]byte(m[1]), &command)
	json.Unmarshal([]byte(m[2]), &rest)
	c := exec.Command(command, rest...)
	// Codex passes on only a few of its own variables, and those it is told to.
	for _, name := range []string{"HOME", "PATH", "TZ", "GORACE"} {
		c.Env = append(c.Env, name+"="+os.Getenv(name))
	}
	for _, v := range strings.Split(m[3], ",") {
		c.Env = append(c.Env, strings.ReplaceAll(v, `"`, ""))
	}
	f.connect(c)
	ask := f.ask
	if !strings.Contains(ask("tools/list", object{}), codexURI) {
		panic("the server does not offer a status line")
	}
	return func() {
		shown := ""
		for ; ; time.Sleep(100 * time.Millisecond) {
			state := object{"account": object{"rate_limits": []object{{"limit_id": "codex",
				"primary_limit": object{"used_percent": f.used(), "window_minutes": 300, "resets_at": f.reset()}}}},
				"config": object{"statusline_items": []string{"model-with-reasoning"}},
				"thread": object{"id": f.id, "agent": object{"state": "ready"}, "model": object{"id": f.model, "display_name": strings.ToUpper(f.model), "reasoning_level": f.effort}}}
			var a struct {
				Result struct{ Contents []struct{ Text string } }
			}
			json.Unmarshal([]byte(ask("resources/read", object{"uri": codexURI, "_meta": object{"com.openai/codex-statusline-state": state}})), &a)
			if len(a.Result.Contents) == 0 {
				return
			}
			var tree any
			json.Unmarshal([]byte(a.Result.Contents[0].Text), &tree)
			if s := treeText(tree); s != shown {
				shown = s
				say("%s", s)
			}
		}
	}
}

// connect starts agentglide's server. Several can ask it at the same time.
func (f *fake) connect(c *exec.Cmd) {
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	c.Start()
	var mu sync.Mutex
	n, waiting := 0, map[int]chan string{}
	go func() {
		eachLine(out, func(b []byte) {
			var a struct {
				ID     int
				Method string
			}
			if json.Unmarshal(b, &a); a.Method != "" {
				note(home(f.ID+".heard"), a.Method)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if w := waiting[a.ID]; w != nil {
				w <- string(b)
			}
		})
	}()
	f.ask = func(method string, params any) string {
		mu.Lock()
		n++
		w := make(chan string, 1)
		waiting[n] = w
		io.WriteString(in, encode(object{"jsonrpc": "2.0", "id": n, "method": method, "params": params})+"\n")
		mu.Unlock()
		return <-w
	}
	f.ask("initialize", object{})
	io.WriteString(in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
}

// giveAway is what a tool does in auto mode: "give away tests normal small cart tests:
// make y", and with "and wait" at the end it asks for the answer in the same turn. What it
// has to decide for that, it decides.
func (f *fake) giveAway(what string) {
	what, wait := strings.CutSuffix(what, " and wait")
	head, task, _ := strings.Cut(what, ": ")
	w := strings.SplitN(head, " ", 4)
	if f.real() == antigravity {
		run := func(args ...string) string {
			out, _ := exec.Command(home("bin/"+app), args...).Output()
			return strings.TrimSpace(string(out))
		}
		note(home(f.ID+".told"), run("share", w[0], w[1], w[2], w[3], task))
		for wait {
			said := run("answers")
			note(home(f.ID+".told"), said)
			if wait = strings.Contains(said, "before this is decided"); wait {
				note(home(f.ID+".told"), run("decide", w[3], "Take the first."))
			}
		}
		return
	}
	note(home(f.ID+".tools"), f.ask("tools/list", object{}))
	f.use(shareTool, object{"kind": w[0], "difficulty": w[1], "size": w[2], "title": w[3], "task": task})
	for wait {
		if wait = strings.Contains(f.use(answersTool, object{}), "before this is decided"); wait {
			f.use(decideTool, object{"part": w[3], "decision": "Take the first."})
		}
	}
}

// tells is "tell codex --read-only the task" or "reply 1 the answer": Antigravity does it
// with the command, the others with a tool of agentglide's.
func (f *fake) tells(words []string) {
	if f.real() == antigravity {
		out, _ := exec.Command(home("bin/"+app), words...).CombinedOutput()
		note(home(f.ID+".told"), string(out))
		return
	}
	note(home(f.ID+".tools"), f.ask("tools/list", object{}))
	args := object{}
	var text []string
	for _, w := range words[2:] {
		if name, value, ok := strings.Cut(strings.TrimPrefix(w, "--"), "="); !strings.HasPrefix(w, "--") {
			text = append(text, w)
		} else if ok {
			args[name] = value
		} else {
			args[strings.ReplaceAll(name, "-", "_")] = true
		}
	}
	if words[0] == tellTool {
		args["tool"], args["task"] = words[1], strings.Join(text, " ")
	} else {
		args["number"], args["text"] = json.Number(words[1]), strings.Join(text, " ")
	}
	f.use(words[0], args)
}

// use calls one of agentglide's tools.
func (f *fake) use(name string, args object) string {
	var a struct {
		Result struct{ Content []struct{ Text string } }
	}
	json.Unmarshal([]byte(f.ask("tools/call", object{"name": name, "arguments": args})), &a)
	note(home(f.ID+".told"), a.Result.Content[0].Text)
	return a.Result.Content[0].Text
}

func treeText(v any) string {
	switch v := v.(type) {
	case string:
		return strings.ReplaceAll(v, "\u00a0", " ")
	case map[string]any:
		return treeText(v["children"])
	case []any:
		var s string
		for _, x := range v {
			s += treeText(x)
		}
		return s
	}
	return ""
}
