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
// that tool, and under modelbaton's name it is modelbaton.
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
// limits and closes in the way of the real one. Files named after it in the home
// folder steer it: used (percent), reset (time), signedout, closes, deaf.
type fake struct {
	*Tool
	id, path, status, hook string
	resumed                bool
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
			fmt.Printf("Current session: %.0f%% used · 1h of 5h · resets %s (UTC)\n", f.used(), at.UTC().Format("Jan 2 at 3:04pm"))
		} else {
			fmt.Printf("Gemini Models\tFive Hour Limit Remaining\t%.0f%%\t%s\n", 100-f.used(), at.UTC().Format(time.RFC3339))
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
		case "-c":
			next()
		case "--no-server", "--no-daemon", "--prompt-interactive":
		default:
			prompt = a
		}
	}
	if f.id == "" {
		f.id = f.ID + "-" + strconv.Itoa(os.Getpid())
	}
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
		f.footer(args)
	}
	old, _ := term.MakeRaw(0)
	defer term.Restore(0, old)
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	fmt.Print("\x1b[?2004h")
	if f.Tool == antigravity {
		fmt.Print("\x1b[?1049h")
	}
	say("%s READY", f.ID)
	f.report("idle")
	if prompt != "" && f.told("deaf") == "" {
		f.message(prompt)
	}
	keys := make(chan []byte)
	go func() {
		for {
			b := make([]byte, 4096)
			n, err := os.Stdin.Read(b)
			if err != nil {
				return
			}
			keys <- b[:n]
		}
	}()
	typed, breaks := "", 0
	for {
		select {
		case <-term:
			if f.Tool == antigravity {
				fmt.Print("\x1b[?1049l")
			}
			say("%s ENDED BY SIGNAL", f.ID)
			return 0
		case b := <-keys:
			for _, c := range string(b) {
				switch {
				case c == 3:
					if breaks++; breaks == 2 {
						say("%s ENDED BY KEY", f.ID)
						return 0
					}
				case c == '\r' && strings.Count(typed, pasteStart) == strings.Count(typed, pasteEnd):
					text := strings.NewReplacer(pasteStart, "", pasteEnd, "").Replace(typed)
					typed = ""
					if text == "quit" {
						return 7
					}
					f.message(text)
				default:
					typed += string(c)
				}
			}
		}
	}
}

// message is one turn. "make x" makes the file x.
func (f *fake) message(text string) {
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	refused := f.used() >= 100
	text = strings.TrimSpace(text)
	short := oneLine(text, 40)
	if strings.HasPrefix(text, briefMark) {
		short = "the handoff"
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
	case antigravity:
		in["model"] = object{"id": "Gemini 4"}
		in["quota"] = object{"gemini-5h": object{"remaining_fraction": 1 - f.used()/100, "reset_time": time.Unix(f.reset(), 0).UTC()}}
	default:
		return
	}
	say("%s", f.call(f.status, in))
}

var serverConfig = regexp.MustCompile(`command=("[^"]*"),args=(\[[^\]]*\]),env=\{([^}]*)\}`)

// footer reads the status line the way Codex does, from an MCP server.
func (f *fake) footer(args []string) {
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
	go func() {
		shown := ""
		for ; ; time.Sleep(100 * time.Millisecond) {
			state := object{"account": object{"rate_limits": []object{{"limit_id": "codex",
				"primary_limit": object{"used_percent": f.used(), "window_minutes": 300, "resets_at": f.reset()}}}},
				"config": object{"statusline_items": []string{"model-with-reasoning"}},
				"thread": object{"id": f.id, "agent": object{"state": "ready"}, "model": object{"display_name": "GPT-X", "reasoning_level": "high"}}}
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
	}()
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
