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
	"syscall"
	"testing"
	"time"

	"golang.org/x/term"
)

// The test binary plays every part: linked under the name of a tool it acts as
// that tool, and under agentglide's name it is agentglide.
func TestMain(m *testing.M) {
	name := filepath.Base(os.Args[0])
	if name == app {
		os.Exit(run(os.Args[1:]))
	}
	if t := toolByName(name); t != nil {
		os.Exit(playTool(t, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fake is a tool with a made-up model. It keeps its session file, reports its
// limits and its state, draws on the same screen and closes in the way of the
// real one. Files named after it in the home folder steer it: used (percent),
// reset (time), signedout, closes, deaf, slow (works until the file is gone),
// asks (needs a "y", and writes down in answers what it gets), mute (does not
// report its state), own (the effort that it is set to), bigout (the model Big has
// reached a limit of its own), hold (tells its limits only when the file is gone,
// as they were when it was asked).
type fake struct {
	*Tool
	id, path, status, hook string
	model, effort          string
	resumed                bool
	keys                   chan []byte
	early                  []byte
	loaded                 bool
}

func home(name string) string { return filepath.Join(os.Getenv("HOME"), name) }

func (f *fake) told(what string) string {
	b, _ := os.ReadFile(home(f.ID + "." + what))
	return string(b)
}

func (f *fake) used() float64 { n, _ := strconv.ParseFloat(f.told("used"), 64); return n }
func (f *fake) reset() int64 {
	if n, _ := strconv.ParseInt(f.told("reset"), 10, 64); n > 0 {
		return n
	}
	return time.Now().Add(time.Hour).Unix()
}

func playTool(t *Tool, args []string) int {
	f := &fake{Tool: t}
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
		case "--no-server", "--no-daemon", "--prompt-interactive", "--verbose":
		default:
			prompt = a
		}
	}
	if f.id == "" {
		f.id = f.ID + "-" + strconv.Itoa(os.Getpid())
	}
	if f.model == "" {
		f.model = map[*Tool]string{claude: "big", codex: "gpt-x", antigravity: "gemini-4-neon-high"}[f.Tool]
	}
	if f.effort == "" {
		f.effort = "high"
	}
	footer := func() {}
	switch f.Tool {
	case claude:
		f.path = filepath.Join(claudeConfig(), "projects", notAlnum.ReplaceAllString(cwd, "-"), f.id+".jsonl")
	case antigravity:
		f.path = filepath.Join(agyConfig(), "brain", f.id, ".system_generated", "logs", "transcript.jsonl")
	case codex:
		f.path = filepath.Join(codexConfig(), "sessions", "2026", "12", "22", "rollout-2026-12-22T10-00-00-"+f.id+".jsonl")
		if !f.resumed {
			note(f.path, encode(object{"type": "session_meta", "payload": object{"id": f.id, "cwd": cwd, "source": "cli"}}))
		}
		footer = f.footer(args)
	}
	old, _ := term.MakeRaw(0)
	defer term.Restore(0, old)
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	// All of them ask the terminal a few things at the start. The answers must
	// come back to them and to nobody else.
	fmt.Print("\x1b[?2004h\x1b]7501;?\x1b\\\x1b]11;?\x07\x1b[c\x1b[?1049h")
	if f.Tool == antigravity { // only its first picture is on the other screen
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
	if f.Tool == antigravity {
		f.report("idle")
	}
	if prompt != "" && f.told("deaf") == "" {
		f.message(prompt)
	}
	bye := func(why string) {
		if f.Tool != antigravity {
			fmt.Print("\x1b[?1049l")
		}
		say("%s ENDED BY %s", f.ID, why)
	}
	typed, breaks := "", 0
	for {
		var b []byte
		if b, f.early = f.early, nil; b == nil {
			select {
			case <-term:
				bye("SIGNAL")
				return 0
			case b = <-f.keys:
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
			default:
				typed += raw
			}
		}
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
	refused := f.used() >= 100 || f.model == "big" && f.told("bigout") != ""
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
	for f.told("slow") != "" {
		time.Sleep(20 * time.Millisecond)
	}
	if f.told("asks") != "" {
		os.Remove(home(f.ID + ".asks"))
		say("%s ASKS: may I?", f.ID)
		f.is("blocked:kind=permission")
		for answer := ""; answer != "y"; {
			answer = string(<-f.keys)
			note(home(f.ID+".answers"), strconv.Quote(answer))
		}
		f.is("working")
	}
	reply := f.ID + " did: " + short
	if name, ok := strings.CutPrefix(text, "make "); ok && !refused {
		os.WriteFile(name, []byte("by "+f.ID+"\n"), 0o644)
	}
	switch f.Tool {
	case claude:
		note(f.path, encode(object{"type": "user", "timestamp": now, "origin": object{"kind": "human"}, "message": object{"content": text}}))
		if refused {
			said := "You've hit your session limit"
			note(f.path, encode(object{"type": "assistant", "timestamp": now, "isApiErrorMessage": true, "error": "rate_limit",
				"message": object{"content": []object{{"type": "text", "text": said}}}}))
			f.call(f.hook, object{"hook_event_name": "StopFailure", "error": "rate_limit", "session_id": f.id, "transcript_path": f.path, "last_assistant_message": said})
		} else {
			note(f.path, encode(object{"type": "assistant", "timestamp": now, "message": object{"content": []object{{"type": "text", "text": reply}}}}))
		}
	case antigravity:
		note(f.path, encode(object{"type": "USER_INPUT", "created_at": now, "content": "<USER_REQUEST>\n" + text + "\n</USER_REQUEST>"}))
		cwd, _ := os.Getwd()
		writeJSON(filepath.Join(agyConfig(), "cache", "last_conversations.json"), map[string]string{cwd: f.id})
		if !refused {
			note(f.path, encode(object{"type": "PLANNER_RESPONSE", "created_at": now, "content": reply}))
		}
	case codex:
		item := func(kind, text string) {
			note(f.path, encode(object{"timestamp": now, "type": "event_msg", "payload": object{"type": "item_completed",
				"item": object{"type": kind, "content": []object{{"type": "text", "text": text}}}}}))
		}
		item("UserMessage", text)
		end := object{"type": "task_complete"}
		if refused {
			end["error"] = object{"message": "You've hit your usage limit.", "codex_error_info": "usage_limit_exceeded"}
		} else {
			item("AgentMessage", reply)
		}
		note(f.path, encode(object{"timestamp": now, "type": "event_msg", "payload": end}))
	}
	if refused {
		reply = f.ID + " refused: " + short
	}
	say("%s", reply)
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
	switch f.Tool {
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
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	c.Start()
	answers := bufio.NewReader(out)
	n := 0
	ask := func(method string, params any) string {
		n++
		io.WriteString(in, encode(object{"jsonrpc": "2.0", "id": n, "method": method, "params": params})+"\n")
		a, _ := answers.ReadString('\n')
		return a
	}
	ask("initialize", object{})
	io.WriteString(in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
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
