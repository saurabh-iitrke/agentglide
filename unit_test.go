package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, text string) string {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func has(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

func lacks(t *testing.T, text string, bad ...string) {
	t.Helper()
	for _, w := range bad {
		if strings.Contains(text, w) {
			t.Errorf("unexpected %q in:\n%s", w, text)
		}
	}
}

func TestHotkeyForms(t *testing.T) {
	k, _ := ParseHotkey("ctrl+]")
	for in, press := range map[string]bool{
		"\x1d": true, "\x1d\x1d": true, "\x1b[93;5u": true, "\x1b[93:125;5u": true, "\x1b[93;5:1u": true,
		"\x1b[27;5;93~": true, "\x1b[93;69u": true, "ab\x1b[93;5u": true, "\x1b[93;5:3u": false, "\x1b[93;5:2u": false, "\x1d\r": true, "a\x1db": true,
	} {
		if _, _, p, ok := k.Find([]byte(in)); !ok || p != press {
			t.Errorf("%q: found %v press %v", in, ok, p)
		}
	}
	for _, in := range []string{"]", "\x1b[93;6u", "\x1b[93u", "\x1b[193;5u", "\x1b[A"} {
		if _, _, _, ok := k.Find([]byte(in)); ok {
			t.Errorf("%q taken as the hotkey", in)
		}
	}
	space, _ := ParseHotkey(firstKey)
	if _, _, _, ok := space.Find([]byte("\x1b\x00")); ok {
		t.Error("with alt it is taken as well")
	}
	for _, in := range []string{"\x00", "\x00\x00", "\x1b[32;5u", "\x1b[27;5;32~"} {
		if _, _, p, ok := space.Find([]byte(in)); !ok || !p {
			t.Errorf("%q not taken as ctrl + space", in)
		}
	}
	if space.Twice != "ctrl + space + space" {
		t.Error(space.Twice)
	}
	if a, ok := ParseHotkey("Ctrl-G"); !ok || a.Name != "ctrl + g" {
		t.Error("ctrl-g was not accepted")
	}
	for _, bad := range []string{"x", "space", "ctrl+c", "ctrl+m", "ctrl+[", "ctrl+z", "ctrl+", "ctrl+f1"} {
		if _, ok := ParseHotkey(bad); ok {
			t.Errorf("%q was accepted", bad)
		}
	}
	for in, want := range map[string]string{"\x00\r": "\r", "a\x1b[32;5u\x1b[32;5:3ub\x00": "ab", "ab": "ab"} {
		if got := string(space.without([]byte(in))); got != want {
			t.Errorf("%q without the key is %q", in, got)
		}
	}
	if k, ok := (settings{Key: "alt + space"}).hotkey(); !ok || k.Name != firstKey {
		t.Errorf("a key that cannot be used gives %q", k.Name)
	}
	for in, want := range map[string]string{"\x00": "ctrl + space", "\x07": "ctrl + g", "\x1d": "ctrl + ]", "\x1b[32;5u": "ctrl + space", "\x1b[103;5u": "ctrl + g",
		"\x03": "", "\x1b": "", "\r": "", "a": "", "\x1b[A": ""} {
		if k, ok := anyCtrl([]byte(in)); ok != (want != "") || ok && k.Name != want {
			t.Errorf("%q read as %q", in, k.Name)
		}
	}
}

func TestReadKeys(t *testing.T) {
	for in, want := range map[string][]rune{
		"\x1b": {keyEsc}, "\x1b[27u": {keyEsc}, "1": {'1'}, "\x1b[49u": {'1'}, "\x1b[49;1:3u": nil, "\x1b[49;5u": nil,
		"\x1b[A": {keyUp}, "\x1bOB": {keyDown}, "\x1b[1;1:1B\x1b[1;1:3B": {keyDown}, "\r": {keyEnter}, "\x1b[13u": {keyEnter},
		"\x1b[<35;10;5M": nil, "\x1b[I": nil, "\x1b[?62;22c": nil, "jj\r": {'j', 'j', keyEnter}, "\x1b[B\r": {keyDown, keyEnter}, "\x1b[C\x1bOD": {keyRight, keyLeft}, "\x1b\x1b": {keyEsc, keyEsc}, "\x1b\x1b[A": nil,
	} {
		if got := readKeys([]byte(in)); !slices.Equal(got, want) {
			t.Errorf("%q read as %q, want %q", in, got, want)
		}
	}
}

var claudeLog = strings.Replace(`{"type":"user","timestamp":"2026-12-22T10:00:00Z","origin":{"kind":"human"},"message":{"content":"Add login. key FAKEKEY"}}
{"type":"user","timestamp":"2026-12-22T10:00:01Z","isMeta":true,"message":{"content":"META"}}
{"type":"user","timestamp":"2026-12-22T10:00:02Z","message":{"content":"<command-name>/model</command-name>"}}
{"type":"user","timestamp":"2026-12-22T10:00:02Z","origin":{"kind":"task-notification"},"message":{"content":"NOTIFICATION"}}
{"type":"assistant","timestamp":"2026-12-22T10:00:03Z","message":{"content":[{"type":"text","text":"Using sessions."},{"type":"tool_use","id":"a","name":"Bash","input":{"command":"npm test"}},{"type":"tool_use","id":"b","name":"Edit","input":{"file_path":"/w/login.js"}},{"type":"tool_use","id":"q","name":"AskUserQuestion","input":{}}]}}
{"type":"user","timestamp":"2026-12-22T10:00:04Z","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true,"content":"Exit code 1\nno bcrypt"},{"type":"tool_result","tool_use_id":"b","is_error":true,"content":[{"type":"text","text":"The user doesn't want to proceed with this tool use."}]},{"type":"tool_result","tool_use_id":"q","content":"Database=Postgres"}]}}
{"type":"assistant","isSidechain":true,"timestamp":"2026-12-22T10:00:05Z","message":{"content":[{"type":"text","text":"SIDECHAIN"}]}}
{"type":"assistant","timestamp":"2026-12-22T10:00:06Z","message":{"content":[{"type":"tool_use","id":"c","name":"TaskCreate","input":{"subject":"Add form"}},{"type":"tool_use","id":"d","name":"TaskUpdate","input":{"taskId":"1","status":"completed"}}]}}
{"type":"ai-title","aiTitle":"Login work"}
{"type":"user","timestamp":"2026-12-22T11:00:00Z","origin":{"kind":"human"},"message":{"content":[{"type":"text","text":"Use argon2 instead<system-reminder>HIDDEN</system-reminder>"}]}}
{"type":"assistant","timestamp":"2026-12-22T11:00:01Z","message":{"content":[{"type":"text","text":"Next: wire argon2 into login.js"}]}}
{"type":"assistant","isApiErrorMessage":true,"error":"rate_limit","timestamp":"2026-12-22T11:00:02Z","message":{"content":[{"type":"text","text":"You've hit your weekly limit"}]}}
{"type":"assistant","timestamp":"2026-12-22T11:0`, "FAKEKEY", "sk-ant-api03-"+strings.Repeat("x1", 20), 1)

// A command that esc has stopped was not declined, or the next tool would keep away
// from it.
func TestStoppedCommand(t *testing.T) {
	path := write(t, t.TempDir()+"/s.jsonl", `{"type":"user","timestamp":"2026-12-22T10:00:00Z","origin":{"kind":"human"},"message":{"content":"Build it"}}
{"type":"assistant","timestamp":"2026-12-22T10:00:01Z","message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"make all"}}]}}
{"type":"user","timestamp":"2026-12-22T10:00:02Z","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true,"content":"The user doesn't want to proceed with this tool use. Correction to the text above: this call was stopped while running, not refused before it ran."}]}}
{"type":"user","timestamp":"2026-12-22T10:00:02Z","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}
`)
	s, err := claude.Read(path, period{})
	if err != nil {
		t.Fatal(err)
	}
	b := Brief(s, "Claude Code", "/w", nil, true)
	has(t, b, "Build it", "make all (cut off before it finished)")
	lacks(t, b, "declined: ", "interrupted")
}

func TestClaudeSession(t *testing.T) {
	path := write(t, t.TempDir()+"/s.jsonl", claudeLog)
	s, err := claude.Read(path, period{})
	if err != nil {
		t.Fatal(err)
	}
	b := Brief(s, "Claude Code", "/w", nil, true)
	has(t, b, "Add login", "Use argon2 instead", "Next: wire argon2", "npm test → Exit code 1 no bcrypt",
		"The user declined: Edit /w/login.js", "Database=Postgres", "- login.js", "completed: Add form", "[removed secret]")
	lacks(t, b, "META", "NOTIFICATION", "SIDECHAIN", "HIDDEN", "/model", "sk-ant", "weekly limit")
	lacks(t, b, "What was done after") // its last message came after every action
	if !s.Refused || s.Cut.IsZero() || s.Title != "Login work" {
		t.Errorf("refused %v at %v, title %q", s.Refused, s.Cut, s.Title)
	}
	s, _ = claude.Read(write(t, t.TempDir()+"/s.jsonl", claudeLog[:strings.LastIndex(claudeLog, "\n")+1]+
		`{"type":"assistant","timestamp":"2026-12-22T11:00:03Z","message":{"content":[{"type":"tool_use","id":"y","name":"Bash","input":{"command":"go vet"}}]}}
{"type":"user","timestamp":"2026-12-22T11:00:04Z","message":{"content":[{"type":"tool_result","tool_use_id":"y","content":"ok"}]}}
{"type":"assistant","timestamp":"2026-12-22T11:00:05Z","message":{"content":[{"type":"tool_use","id":"z","name":"Bash","input":{"command":"go test"}}]}}
`), period{})
	has(t, Brief(s, "Claude Code", "/w", nil, true), "What was done after that message, most recent last\n- Bash: go vet\n- Bash: go test (cut off before it finished)\n")
	if f := failure("Bash", "x", "Exit code 1\n"+strings.Repeat("noise ", 200)+"REAL CAUSE"); !strings.Contains(f, "Exit code 1 […]") || !strings.HasSuffix(f, "REAL CAUSE") {
		t.Error(f)
	}
	// Typed while Claude was working: seen mid-turn, sent later, taken back, or never seen.
	line := func(o object) string { o["timestamp"] = "2026-12-22T11:00:00Z"; return encode(o) + "\n" }
	put := func(text string) string {
		return line(object{"type": "queue-operation", "operation": "enqueue", "content": text})
	}
	s, _ = claude.Read(write(t, t.TempDir()+"/s.jsonl", line(object{"type": "user", "message": object{"content": "start"}})+
		put("one")+put("two")+put("three")+put("four")+put("<task-notification>x")+
		line(object{"type": "queue-operation", "operation": "remove", "reason": "absorbed_mid_turn", "content": "one"})+
		line(object{"type": "queue-operation", "operation": "remove", "reason": "edited", "content": "three"})+
		line(object{"type": "queue-operation", "operation": "dequeue"})+
		line(object{"type": "user", "message": object{"content": "two"}})+
		line(object{"type": "assistant", "message": object{"model": "<synthetic>", "content": []object{{"type": "text", "text": "No response requested."}}}})), period{})
	if !slices.Equal(s.User, []string{"start", "one", "two", "four"}) || len(s.Assistant) > 0 {
		t.Errorf("asked %q, answered %q", s.User, s.Assistant)
	}
	half, _ := time.Parse(time.RFC3339, "2026-12-22T10:30:00Z")
	if s, _ = claude.Read(path, period{since: half}); len(s.User) != 1 || len(s.Failures) != 0 {
		t.Errorf("start ignored: %+v", s)
	}
	if s, _ = claude.Read(path, period{until: half}); len(s.User) != 2 || s.Refused {
		t.Errorf("end ignored: %+v", s)
	}
}

const agyLog = `{"type":"USER_INPUT","created_at":"2026-12-22T12:00:00Z","content":"<USER_REQUEST>\nFix the parser\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nCLOCK\n</ADDITIONAL_METADATA>"}
{"type":"PLANNER_RESPONSE","created_at":"2026-12-22T12:00:01Z","content":"Looking.","tool_calls":[{"name":"run_command","args":{"CommandLine":"\"go test\""}},{"name":"edit_file","args":{"Path":"\"/w/parse.go\""}},{"name":"update_steps","args":{"steps":"[{\"status\":\"in_progress\",\"title\":\"Fix quoting\"}]"}}]}
{"type":"GENERIC","status":"DONE","created_at":"2026-12-22T12:00:02Z","content":"Command exited with code 2."}
{"type":"GENERIC","status":"ERROR","created_at":"2026-12-22T12:00:03Z","error":"target not found","content":"x"}
`

// A summary keeps its start and its end, and loses what Claude Code tells itself.
func TestLongSession(t *testing.T) {
	turn := func(kind string, more object, content any) string {
		l := object{"type": kind, "timestamp": "2026-12-22T11:00:00Z", "message": object{"content": content}}
		for k, v := range more {
			l[k] = v
		}
		return encode(l) + "\n"
	}
	fails := func(id string) string {
		return turn("assistant", nil, []object{{"type": "tool_use", "id": id, "name": "Bash", "input": object{"command": "run " + id}}}) +
			turn("user", nil, []object{{"type": "tool_result", "tool_use_id": id, "is_error": true, "content": "Exit code 1"}})
	}
	file := turn("user", nil, "build a shop")
	for _, id := range []string{"a", "b", "c", "d"} {
		file += fails(id)
	}
	file += turn("user", object{"isCompactSummary": true}, "This session is being continued from a previous conversation.\n\n"+
		"<system-reminder>\nBash\n</system-reminder>\nSummary:\n## 1. Goal\nA shop."+strings.Repeat(" detail", 2000)+"\n## 9. Next\nThe cart.\n\n"+
		"If you need specific details from before compaction, read the full transcript.\nContinue without asking.")
	file += fails("e")
	for i := range 15 {
		file += turn("user", nil, fmt.Sprintf("wish %d.", i))
	}
	s, err := claude.Read(write(t, t.TempDir()+"/s.jsonl", file), period{})
	if err != nil {
		t.Fatal(err)
	}
	b := Brief(s, "Claude Code", t.TempDir(), nil, true)
	has(t, b, "Original request\nbuild a shop", "Summary of the earlier part\n## 1. Goal\nA shop.", "\n[…]\n", "## 9. Next\nThe cart.\n",
		"(3 earlier ones are left out)\n- wish 3.", "- wish 14.", "run b", "run e")
	lacks(t, b, "being continued", "system-reminder", "specific details", "without asking", "run a →", "wish 2.")
	if len(b) > 14000 {
		t.Errorf("the handoff is %d characters long", len(b))
	}
}

func TestAntigravitySession(t *testing.T) {
	s, err := antigravity.Read(write(t, t.TempDir()+"/t.jsonl", agyLog), period{})
	if err != nil {
		t.Fatal(err)
	}
	b := Brief(s, "Antigravity", "/w", nil, true)
	has(t, b, "Fix the parser", "Looking.", "run_command go test → Command exited with code 2",
		"edit_file /w/parse.go → target not found", "- parse.go", "in_progress: Fix quoting")
	lacks(t, b, "CLOCK")
	if s.Cut.IsZero() {
		t.Error("a request without a last answer does not count as cut off")
	}
	s, _ = antigravity.Read(write(t, t.TempDir()+"/t.jsonl", agyLog+`{"type":"PLANNER_RESPONSE","created_at":"2026-12-22T12:00:04Z","content":"Done."}`+"\n"), period{})
	if !s.Cut.IsZero() {
		t.Error("an answered request counts as cut off")
	}
}

const codexLog = `{"timestamp":"2026-12-22T12:00:00Z","type":"session_meta","payload":{"id":"x1","cwd":"/w","source":"cli"}}
{"timestamp":"2026-12-22T12:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"INSTRUCTIONS"}]}}
{"timestamp":"2026-12-22T12:00:01Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Speed up the importer"}]}}}
{"timestamp":"2026-12-22T12:00:02Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"I will batch the inserts."}]}}}
{"timestamp":"2026-12-22T12:00:02Z","type":"response_item","payload":{"type":"function_call","name":"update_plan","arguments":"{\"plan\":[{\"step\":\"Batch inserts\",\"status\":\"in_progress\"}]}"}}
{"timestamp":"2026-12-22T12:00:03Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["/bin/zsh","-lc","pytest -q"],"status":"failed","aggregated_output":"1 failed\nKeyError: id","exit_code":1}}}
{"timestamp":"2026-12-22T12:00:04Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","changes":{"/w/importer.py":{"type":"update"},"/w/b.py":{"type":"add"}},"status":"completed"}}}
{"timestamp":"2026-12-22T12:00:05Z","type":"response_item","payload":{"type":"custom_tool_call_output","output":"apply_patch verification failed: no such lines"}}
{"timestamp":"2026-12-22T12:00:06Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["/bin/zsh","-lc","ls"],"status":"completed","aggregated_output":"a","exit_code":0}}}
{"timestamp":"2026-12-22T12:00:06Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["/bin/zsh","-lc","make slow"],"status":"failed","aggregated_output":"","exit_code":-1}}}
{"timestamp":"2026-12-22T12:00:07Z","type":"event_msg","payload":{"type":"task_complete","error":{"message":"You've hit your usage limit.","codex_error_info":"usage_limit_exceeded"}}}
`

func TestCodexSession(t *testing.T) {
	s, err := codex.Read(write(t, t.TempDir()+"/r.jsonl", codexLog), period{})
	if err != nil {
		t.Fatal(err)
	}
	b := Brief(s, "Codex", "/w", nil, true)
	has(t, b, "Original request\nSpeed up the importer", "I will batch the inserts.", "in_progress: Batch inserts",
		"command pytest -q → Exit code 1 1 failed KeyError: id", "edit → apply_patch verification failed", "- importer.py", "- b.py", "- command: ls\n- command: make slow (cut off before it finished)\n")
	lacks(t, b, "INSTRUCTIONS", "/bin/zsh", "make slow →")
	if !s.Refused || s.Cut.IsZero() {
		t.Error("the refusal was not seen")
	}
}

func TestGoalSurvivesANewRun(t *testing.T) {
	t.Setenv("AGENTGLIDE_HOME", t.TempDir())
	first := Brief(&Session{User: []string{"Build the importer", "Use CSV"}, Assistant: []string{"ok"}}, "Claude Code", "/none", nil, true)
	for name, opening := range map[string]string{
		"now":            "Carry on from Claude Code: Build the importer\n\nRead `" + letter("/none", "work", first) + "` first.",
		"in version 0.2": briefMark + " Build the importer\n\n" + first,
	} {
		log := encode(object{"type": "USER_INPUT", "created_at": time.Now(), "content": opening}) + "\n" +
			encode(object{"type": "USER_INPUT", "created_at": time.Now(), "content": "Now add XLSX"}) + "\n"
		path := write(t, t.TempDir()+"/t.jsonl", log)
		m, resume := handOver([]leg{{tool: antigravity, ref: SessionRef{"a", path}}}, "", claude, "/none", false, []string{"Codex is open as well."}, "")
		if resume != "" || !strings.HasPrefix(m.text, "Carry on from Antigravity: Build the importer\n\nRead `"+m.file+"` first.") {
			t.Errorf("%s: %q %q", name, m.text, resume)
		}
		b := read(t, m.file)
		has(t, b, "## Original request\nBuild the importer\n", "\n- Use CSV\n- Now add XLSX\n", "## Also open\nCodex is open as well.")
		if strings.Contains(b, "Carry on from") || strings.Count(b, "## Original request") != 1 {
			t.Errorf("%s: a record inside a record:\n%s", name, b)
		}
	}
}

// A check is about all that has changed, whoever did it, with git or without.
func TestWhatToCheck(t *testing.T) {
	t.Setenv("AGENTGLIDE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	const nothing = "No file in this folder has changed since you began."
	d := t.TempDir()
	write(t, d+"/old.py", "1")
	os.Chtimes(d+"/old.py", time.Time{}, time.Now().Add(-time.Hour))
	began := time.Now().Add(-time.Minute)
	if _, why := checkRequest(nil, []string{""}, d, began); why != nothing {
		t.Errorf("without git and without changes: %q", why)
	}
	for _, f := range []string{"shop.py", "photos/shoe.jpg", "node_modules/x/x.js", ".cache/y", ".DS_Store"} {
		write(t, d+"/"+f, "2")
	}
	path := write(t, t.TempDir()+"/s.jsonl", claudeLine("user", "Build a shop")+claudeLine("assistant", "Done."))
	mine := []leg{{tool: claude, ref: SessionRef{"a", path}}}
	m, why := checkRequest(mine, []string{""}, d, began)
	if has(t, m.text, "These files have changed: photos/shoe.jpg, shop.py. What they are for is in `"+m.file+"`."); why != "" {
		t.Error(why)
	}
	has(t, read(t, m.file), "Build a shop")
	if t.Setenv("HOME", d+"/photos"); written(d, began) != nil {
		t.Error("it went through the home folder")
	}
	for i := range 40 {
		write(t, fmt.Sprintf("%s/p%02d", d, i), "3")
	}
	t.Setenv("HOME", t.TempDir())
	m, _ = checkRequest(nil, []string{""}, d, began)
	if has(t, m.text, "p39", " and 12 more."); strings.Contains(m.text, "p00,") {
		t.Errorf("too many names: %s", m.text)
	}

	r := repo(t)
	first := head(r)
	if _, why := checkRequest(mine, []string{first, ""}, r, began); why != nothing {
		t.Errorf("with git and without changes: %q", why)
	}
	write(t, r+"/b.txt", "new")
	git(r, "add", ".")
	git(r, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "second")
	m, why = checkRequest(mine, []string{head(r), first}, r, began) // the tool in front was opened after the commit
	if has(t, m.text, "`git diff "+first[:10]+" "); why != "" {
		t.Error(why)
	}
}

// The user can type something next to a message of agentglide's and send both.
func TestWordsNextToAMessage(t *testing.T) {
	t.Setenv("AGENTGLIDE_HOME", t.TempDir())
	const secret = "ghp_abcdefghijklmnopqrstuvwxyz0123"
	d := repo(t)
	base := head(d)
	write(t, d+"/a.txt", "two\n")
	path := write(t, t.TempDir()+"/s.jsonl", claudeLine("user", "Push it with "+secret)+claudeLine("assistant", "Done."))
	mine := []leg{{tool: claude, ref: SessionRef{"a", path}}}
	work, _ := handOver(mine, "", codex, d, false, nil, "")
	since, _ := handOver([]leg{{tool: codex, ref: SessionRef{"b", path}, tree: "x"}, mine[0]}, "y", codex, d, false, nil, "")
	check, why := checkRequest(mine, []string{base}, d, time.Time{})
	s, _ := claude.Read(path, period{})
	for name, m := range map[string]mail{"work": work, "since": since, "check " + why: check,
		"checked": answerLetter(s, "Claude Code", aCheck, d), "task": answerLetter(s, "Claude Code", aTask, d)} {
		if m.file == "" || strings.Contains(m.text+read(t, m.file), secret) {
			t.Errorf("%s: the message is %q", name, m.text)
		}
		for sent, theirs := range map[string][]string{m.text: nil, "be quick\n\n" + m.text: {"be quick"}, m.text + " And be quick.": {"And be quick."},
			"one\n\n" + m.text + "\n\n" + work.text + " two": {"one\n\n\n\n two"}} {
			if got := unpack([]string{"Build it", sent}, true); !slices.Equal(got, append([]string{"Build it"}, theirs...)) {
				t.Errorf("%s: of %q this is left: %q", name, sent, got)
			}
		}
	}
	if got := unpack([]string{work.text + " Two more."}, true); !slices.Equal(got, []string{"Push it with [removed secret]", "Two more."}) {
		t.Errorf("a new run knows %q", got)
	}
	if note := taskNote(mine, "Claude Code", claude.titleOf(path), d); strings.Contains(note, secret) {
		t.Error(note)
	}
	theirs := "Do thoughts/shared/handoffs/ENG-2166/2026-12-20_plan.md, but not the API" // a folder of their own
	if got := unpack([]string{theirs, theirs}, true); len(got) != 2 {
		t.Errorf("only %q is left", got)
	}
}

func claudeLine(kind, text string) string {
	return encode(object{"type": kind, "timestamp": time.Now(), "message": object{"content": []object{{"type": "text", "text": text}}}}) + "\n"
}

func TestRedactAndClean(t *testing.T) {
	for _, s := range []string{"ghp_abcdefghijklmnopqrstuvwxyz0123", "AKIAABCDEFGHIJKLMNOP", "postgres://bob:hunter2pw@db/x",
		"DB_PASSWORD=correcthorse", `"api_key": "abcdefgh12345"`, "Authorization: Bearer abcdefghijklmnop1234", "-----BEGIN RSA PRIVATE KEY-----\nMIIabc"} {
		if r := Redact(s); !strings.Contains(r, "[removed secret]") || strings.Contains(r, "hunter2pw") || strings.Contains(r, "MIIabc") {
			t.Errorf("%q → %q", s, r)
		}
	}
	if s := "The token: fix the password form in auth.go"; Redact(s) != s {
		t.Errorf("ordinary text changed: %q", Redact(s))
	}
	if got := short("Build the importer, then the tests", 24); got != "Build the importer…" {
		t.Errorf("shortened to %q", got)
	}
	if got := clean("a\x1b[31mred\x1b[0m\x1b]0;title\x07 b\rc\u009b2J \u202egnp.exe\n\ttab"); got != "ared bc2J gnp.exe\n\ttab" {
		t.Errorf("cleaned to %q", got)
	}
}

func repo(t *testing.T) string {
	t.Helper()
	d, _ := filepath.EvalSymlinks(t.TempDir())
	write(t, d+"/a.txt", "one\n")
	write(t, d+"/.gitignore", "secret.env\n")
	for _, a := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", d}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	return d
}

func TestSnapshotLeavesRepoAlone(t *testing.T) {
	d := repo(t)
	before := Snapshot(d)
	time.Sleep(20 * time.Millisecond)
	write(t, d+"/a.txt", "two\n") // as long as before, and often in the same second
	write(t, d+"/new.txt", "n\n")
	write(t, d+"/secret.env", "s\n")
	status := git(d, "status", "--porcelain")
	index, _ := os.ReadFile(d + "/.git/index")
	after := Snapshot(d)
	if got := git(d, "diff", "--name-only", before, after); got != "a.txt\nnew.txt" {
		t.Errorf("changed files: %q", got)
	}
	now, _ := os.ReadFile(d + "/.git/index")
	if git(d, "status", "--porcelain") != status || string(index) != string(now) {
		t.Error("the repository's index or status changed")
	}
	if Snapshot(t.TempDir()) != "" {
		t.Error("snapshot outside a repository")
	}
}

func TestLimitsAsTheToolsPrintThem(t *testing.T) {
	zone := time.FixedZone("IST", 19800)
	now := time.Date(2026, 12, 22, 23, 0, 0, 0, zone)
	u, err := parseClaudeUsage(`Current session: 8% used · 1h 59m of 5h · resets Dec 23 at 2am (Asia/Calcutta)
Current week (all models): 9% used · 1d of 7d · resets Dec 28 at 6:30pm (Asia/Calcutta)
Current week (Fable): 0% used
`, now)
	want := []Window{{"", "5h", 8, time.Date(2026, 12, 23, 2, 0, 0, 0, zone).Unix()}, {"", "week", 9, time.Date(2026, 12, 28, 18, 30, 0, 0, zone).Unix()}, {"Fable", "week", 0, 0}}
	if err != nil || !slices.Equal(u.Windows, want) {
		t.Errorf("Claude: %v %+v", err, u.Windows)
	}
	if got := resetTime("You've hit your limit · resets 1am (Asia/Calcutta)", now); got != time.Date(2026, 12, 23, 1, 0, 0, 0, zone).Unix() {
		t.Errorf("1am read as %v", time.Unix(got, 0))
	}
	if got := resetTime("resets Jan 2 at 9am (Asia/Calcutta)", now); got != time.Date(2027, 1, 2, 9, 0, 0, 0, zone).Unix() {
		t.Errorf("a date in the next year read as %v", time.Unix(got, 0))
	}
	u, err = parseAgyUsage("Gemini Models\tWeekly Limit Remaining\t74%\t2026-12-28T10:00:00Z\nGemini Models\tFive Hour Limit Remaining\t0%\t2026-12-22T19:07:00Z\n"+
		"Claude and GPT models\tFive Hour Limit Remaining\t40%\t2026-12-22T21:07:00Z\n", "Claude Opus 5.5 (High)", now)
	if err != nil || u.Active != agyOther || len(u.Windows) != 3 || u.Windows[0] != (Window{agyGemini, "week", 26, 1798452000}) || u.Windows[2].Used != 60 {
		t.Errorf("Antigravity: %v %+v", err, u)
	}
	if until, out := u.out(now.Unix()); out {
		t.Errorf("one used-up group counts as all of them, until %v", until)
	}
	for _, bad := range []string{"", "Please sign in", "Error: 500"} {
		if _, err := parseClaudeUsage(bad, now); err == nil {
			t.Errorf("%q read as limits", bad)
		}
		if _, err := parseAgyUsage(bad, "", now); err == nil {
			t.Errorf("%q read as limits", bad)
		}
	}
	w := codexWindows(&codexWindow{UsedPercent: 9, WindowMins: 43200, ResetsAt: 5}, nil, &codexWindow{UsedPercent2: 42.5, WindowMins2: 300, ResetsAt2: 6})
	if !slices.Equal(w, []Window{{"", "month", 9, 5}, {"", "5h", 42.5, 6}}) {
		t.Errorf("Codex: %+v", w)
	}
}

// The model in use decides which limits count, and old numbers are not news.
func TestLimitsOfARunningTool(t *testing.T) {
	t.Setenv("AGENTGLIDE_HOME", t.TempDir())
	run, later := t.TempDir(), time.Now().Unix()+3600
	shows := func(active string, gemini, other float64) Usage {
		return Usage{Active: active, Updated: time.Now().Unix(),
			Windows: []Window{{agyGemini, "5h", gemini, later}, {agyOther, "5h", other, later}}}
	}
	check := func(what string, u Usage, active string, used float64) {
		t.Helper()
		if w, _ := u.worst(u.Active, time.Now().Unix()); u.Active != active || w.Used != used {
			t.Errorf("%s: %s %v%%, want %s %v%%", what, u.Active, w.Used, active, used)
		}
	}
	check("first report", reported(run, antigravity, shows(agyGemini, 40, 10)), agyGemini, 40)
	saveUsage(antigravity, shows(agyOther, 60, 10)) // asked for, with the settings' model
	check("the same numbers again", reported(run, antigravity, shows(agyGemini, 40, 10)), agyGemini, 60)
	check("in the menu", usageIn(run, antigravity), agyGemini, 60)
	check("another model", reported(run, antigravity, shows(agyOther, 40, 10)), agyOther, 10)
	check("after a reply", reported(run, antigravity, shows(agyOther, 40, 15)), agyOther, 15)
	check("in another run", usageIn(t.TempDir(), antigravity), agyOther, 15)
	check("no model yet", reported(run, antigravity, shows(agyGroup(""), 40, 16)), agyOther, 16)
	check("no model yet, in another run", usageIn(t.TempDir(), antigravity), agyOther, 16)
}

// For its first seconds Antigravity gives the name of its model in place of the ID.
func TestModelByItsName(t *testing.T) {
	installed(t, "agy")
	later := time.Now().Unix() + 3600
	saveUsage(antigravity, Usage{Active: agyGemini, Updated: time.Now().Unix(), Windows: []Window{{agyGemini, "5h", 3, later}, {agyOther, "week", 50, later}}})
	writeJSON(offerPath(antigravity), offer{Own: use{"gemini-4-neon", "high"}, Models: []model{{ID: "gemini-4-neon", Name: "Gemini Neon", Levels: efforts[1:4]}, {ID: "claude-big", Name: "Claude Big"}}})
	h := openTool(t, antigravity, 100, 40)
	for _, now := range []inUse{{}, {use{"Gemini Neon (High)", ""}, "Gemini Neon (High)"}, {use{"gemini-4-neon", "high"}, "Gemini Neon (High)"}, {use{"claude-big", ""}, "Claude Big"}, {use{"Claude Big", ""}, "Claude Big"}} {
		noteModel(h.run, antigravity, now)
		want := pick(strings.HasPrefix(now.Name, "Claude"), "50% usage left", "97% usage left")
		if l := h.line(); !strings.Contains(l, want) {
			t.Errorf("with %q the line has no %q: %q", now.Model, want, l)
		}
	}
}

// Whether a tool that refused can be used again.
func TestStanding(t *testing.T) {
	now := time.Now().Unix()
	soon, past := now+3600, now-60
	at := func(used float64, ago int64) Usage {
		return Usage{Updated: now - ago, Windows: []Window{{"", "5h", used, soon}}}
	}
	refused := func(ago, until int64, seen bool) *Limit { return &Limit{"", until, (now - ago) * 1000, seen} }
	two := Usage{Active: agyGemini, Updated: now, Windows: []Window{{agyGemini, "5h", 100, soon}, {agyOther, "5h", 20, soon}}}
	for _, c := range []struct {
		what  string
		u     Usage
		l     *Limit
		state string
		until int64
	}{
		{"never refused", at(40, 0), nil, readyState, 0},
		{"full, not refused here", at(100, 0), nil, spentState, soon},
		{"just refused", at(98, 200), refused(100, soon, true), spentState, soon},
		{"lifted early", at(4, 0), refused(600, soon, true), backState, 0},
		{"by a limit that is not shown", at(4, 0), refused(600, soon, false), spentState, soon},
		{"no time given", at(98, 700), refused(600, 0, false), spentState, 0},
		{"no time given, read again since", at(4, 0), refused(600, 0, false), readyState, 0},
		{"reset", Usage{}, refused(600, past, true), backState, 0},
		{"only some of its models", two, refused(600, soon, true), readyState, 0},
	} {
		run := t.TempDir()
		if c.l != nil {
			writeJSON(limitPath(run, antigravity), c.l)
		}
		if got := stand(run, antigravity, c.u, now); got != (standing{c.state, c.until}) {
			t.Errorf("%s: %+v, want %s %d", c.what, got, c.state, c.until)
		}
	}
}

func TestUsageOverTime(t *testing.T) {
	now := time.Now().Unix()
	u := Usage{}.add(Usage{Updated: now - 2000, Windows: []Window{{"", "week", 30, now + 9000}, {"", "5h", 20, now + 3*3600}}})
	u = u.add(Usage{Updated: now, Windows: []Window{{"", "5h", 60, now + 3*3600}}})
	if left, ok := u.left(now); len(u.Windows) != 2 || !ok || left != 40 {
		t.Errorf("%v%% left of %+v", left, u.Windows)
	}
	if until, out := (Usage{Updated: now, Windows: []Window{{"", "5h", 100, now + 50}, {"", "week", 100, now + 500}}}).out(now); !out || until != now+500 {
		t.Errorf("back at %d, want the later of the two", until-now)
	}
	if _, out := (Usage{Updated: now, Windows: []Window{{"", "5h", 100, now - 1}}}).out(now); out {
		t.Error("a limit that has reset still counts")
	}
	two := Usage{Active: agyGemini, Updated: now, Windows: []Window{{agyGemini, "5h", 100, now + 9}, {agyOther, "5h", 20, now + 9}}}
	if left, _ := two.left(now); left != 80 {
		t.Errorf("%v%% left, want that of the models that still work", left)
	}
}

func installed(t *testing.T, names ...string) {
	bin := t.TempDir()
	for _, n := range names {
		write(t, bin+"/"+n, "#!/bin/sh\n")
		os.Chmod(bin+"/"+n, 0o755)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENTGLIDE_HOME", t.TempDir())
}

// openTool is a host with a tool in front that has drawn nothing yet.
func openTool(t *testing.T, tool *Tool, cols, rows int) *Host {
	h := newHost(t.TempDir(), app, t.TempDir(), nil)
	h.later = make(chan func(), 100)
	h.tty.cols, h.tty.rows = cols, rows
	h.kids = []*child{{tool: tool, vt: newVT(cols, h.tty.room()), in: make(chan []byte, 99), done: make(chan struct{}), started: time.Now()}}
	h.front = h.kids[0]
	return h
}

// everyCard is a host with a tool open, and all the cards that it can show.
func everyCard(t *testing.T) (*Host, map[string]*card) {
	t.Helper()
	installed(t, "claude", "agy", "codex")
	now := time.Now().Unix()
	saveUsage(claude, Usage{Updated: now, Windows: []Window{{"", "5h", 93, now + 4000}, {"", "week", 28, now + 90000}}})
	saveUsage(antigravity, Usage{Updated: now, Active: agyGemini, Windows: []Window{{agyGemini, "5h", 100, now + 4000}, {agyOther, "week", 50, now + 90000}}})
	saveUsage(codex, Usage{Updated: now, Windows: []Window{{"", "month", 100, now + 900000}}})
	h := openTool(t, claude, 100, 40)
	h.cwd = "/tmp" // short enough to be read in full
	other := &child{tool: antigravity, vt: newVT(100, 39), steady: "blocked", started: time.Now()}
	h.kids = append(h.kids, other)
	writeJSON(offerPath(claude), offer{Own: use{"big", "xhigh"}, Models: []model{
		{ID: "big", Name: "Big 6", About: "For all the work that needs a lot of thinking", Levels: efforts}, {ID: "old", Name: "Big 5", More: true}, {ID: "small", Name: "Small 6"}}})
	writeJSON(offerPath(antigravity), offer{Models: []model{{ID: "gemini-4-neon", Name: "Gemini Neon", Levels: efforts[2:5], Usual: "medium"}, {ID: "claude-big", Name: "Claude Big"}}})
	cards := map[string]*card{}
	grab := func(name string, open func()) { open(); cards[name] = h.card }
	grab("menu", h.menu)
	grab("what", func() { h.what(codex, h.menu) })
	grab("models", func() { h.models(cards["menu"], claude, nil) })
	grab("other models", func() { h.kids = h.kids[:1]; h.models(cards["menu"], antigravity, nil) })
	grab("what, open", func() { h.kids = append(h.kids, other); h.what(antigravity, h.menu) })
	grab("go back", func() { h.goBack(other) })
	other.paused, other.heir = true, claude
	writeJSON(sessionPath(h.run, claude), SessionRef{"1", offerPath(claude)})
	grab("what, paused", func() { h.what(antigravity, h.menu) })
	grab("left", func() { h.leftWith(other, h.front, 0) })
	other.wake()
	grab("limit", func() { h.limit(h.front) })
	h.set.Auto = true
	grab("limit, auto", func() { h.limit(h.front) })
	grab("what, auto", func() { h.what(codex, h.menu) })
	grab("what, open, auto", func() { h.what(antigravity, h.menu) })
	h.set.Auto = false
	grab("settings", func() { h.settings(h.menu) })
	grab("welcome", func() { h.welcome(nil) })
	grab("message", func() {
		h.tell("Codex closed right away", []string{"", strings.Repeat("a long line ", 20), strong(codex.Install)}, nil)
	})

	// Work with a helper, and what has come of it.
	writeJSON(usagePath(codex), Usage{Updated: now, Windows: []Window{{"", "5h", 20, now + 9000}}})
	writeJSON(offerPath(codex), offer{Own: use{"sol", "medium"}, Models: []model{{ID: "sol", Name: "GPT-6.2-Sol", Levels: efforts[2:7]}, {ID: "astra", Name: "GPT-6.3-Astra", Levels: efforts[2:7]}}})
	e := &errand{From: "claude", Title: "tests for the cart", kind: kind{Name: "tests", Need: 45}}
	h.kids = append(h.kids, &child{tool: helpers[codex], vt: newVT(100, 39), steady: "working", errand: e, piece: &piece{Tool: "codex", What: e.Title, Began: now - 65},
		steps: []Step{{Status: "completed"}, {Status: "in_progress"}, {Status: "pending"}}})
	h.front.piece = &piece{Tool: "claude", What: "Add a checkout page", Began: now - 90}
	h.pieces = []*piece{{Tool: "agy", Model: "Gemini Neon", What: "Draw the empty cart", Began: now - 600, Ended: now - 500, End: itsDone, Tokens: tokens{In: 5000, Out: 900}, Said: "It is in cart.svg."},
		{Tool: "claude", Model: "Big 6", What: "Plan it", Began: now - 900, Ended: now - 700, End: itsStopped, Limit: "5h", Percent: 4, Worth: .2, Files: 2, For: "codex"}}
	h.kinds = []kind{{"page styles", 49, design}, {"docs", 24, ""}}
	grab("menu, helper", h.menu)
	grab("auto mode", func() { h.autoMode(h.menu) })
	grab("who does it", func() { h.prefer(cards["auto mode"], h.kinds[0]) })
	grab("tools", func() { h.mayUse(cards["auto mode"]) })
	h.set.Spared = []string{"codex"}
	grab("auto mode, one kept", func() { h.autoMode(h.menu) })
	grab("who does it, one kept", func() { h.prefer(cards["auto mode, one kept"], h.kinds[0]) })
	grab("tools, one kept", func() { h.mayUse(cards["auto mode, one kept"]) })
	h.set.Spared = nil
	grab("summary", func() { h.summary(h.menu) })
	grab("one of them", func() { h.detail(cards["summary"], *h.pieces[1]) })
	h.kids, h.front.piece, h.front.typed = h.kids[:2], nil, field{}

	// A prompt on its way.
	h.unchecked = 3
	grab("menu, changes", h.menu)
	h.set.Spared = []string{"codex"}
	grab("menu, one kept", h.menu)
	h.set.Spared = nil
	h.front.typed.put("make the shop search better")
	grab("menu, advice", h.menu)
	grab("prompt", func() { h.improve(h.begun()) })
	places := cards["prompt"].list
	grab("prompt, who writes", places[0].pick)
	grab("prompt, its model", h.card.list[2].pick)
	grab("prompt, who checks", places[1].pick)
	grab("prompt, who works", places[2].pick)
	w := wish{lead: claude, rough: "make the shop search better", way: [2]*Tool{codex, antigravity}, models: [2]string{"GPT-6.2-Sol", "Gemini Neon"}, stage: wishWorks}
	step := func(name string) { // a card keeps the wish that it was made for
		now := w
		h.wish = &now
		grab(name, h.wished)
	}
	step("prompt, at work")
	busy := &child{tool: helpers[codex], vt: newVT(100, 39), steady: "working", act: "looks at the history and runs all the tests", piece: &piece{Tool: "codex", Began: now - 78}}
	w.kids[0] = busy
	step("prompt, a long act")
	asking := &child{tool: helpers[codex], vt: newVT(100, 39), state: "blocked", errand: &errand{}}
	w.doing, h.kids = asking.errand, append(h.kids, asking)
	step("prompt, a question of its tool")
	w.doing, h.kids = nil, h.kids[:len(h.kids)-1]
	w.kids[0] = nil
	w.text, w.done[0], w.stage = "Goal: a search field\nContext: src/Shop.tsx has the list, and it is long enough that this line does not fit on one row of a card\n- like Filter.tsx\nDone when: `npm test` passes", true, wishAsks
	asks := func(said ...string) {
		w.asks = []*question{{text: "Should it look into the descriptions?", answers: []string{"Yes, names and descriptions", "Only names"}}, {text: "Which one?"}}
		for i, s := range said {
			w.asks[i].said, w.asks[i].told = s, s
		}
	}
	asks()
	step("prompt, asks")
	asks("Only names")
	step("prompt, asks freely")
	grab("prompt, one question back", func() { h.card.side(-1) })
	asks("Only names", "The small one")
	w.stage = wishWorks
	step("prompt, at work with answers")
	w.asks[1].said = "The big one"
	step("prompt, with a new answer")
	w.stage, w.done[1], w.fixes = wishReady, true, "- The test file is tests/shop.test.ts\n- Said how an empty field behaves"
	step("prompt, checked")
	w.done[1], w.way[1] = false, nil
	step("prompt, ready")
	grab("prompt, your answers", h.card.list[2].pick)
	grab("prompt, another answer", h.card.list[1].pick)
	w.asks = w.asks[:1]
	step("prompt, ready with one answer")
	h.wish = nil
	front := h.front
	h.kids, h.front = nil, nil
	grab("start", h.home)
	home, _ := os.UserHomeDir()
	for i := range 2 {
		write(t, fmt.Sprintf("%s/.claude/projects/-tmp/old%d.jsonl", home, i), `{"type":"user","message":{"content":"add the orders"}}`+"\n"+`{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}`+"\n")
	}
	grab("start, older sessions", h.home)
	h.wish = &wish{rough: "make the shop search better", way: [2]*Tool{claude}, stage: wishWorks}
	grab("start, all of it", h.home)
	h.wish = nil
	os.RemoveAll(home + "/.claude")
	grab("prompt, at the start", func() { h.improve("") })
	grab("prompt, who works later", h.card.list[2].pick)
	w.lead = nil
	step("prompt, for anyone")
	h.wish = nil
	grab("auto mode, at the start", func() { h.autoMode(h.home) })
	h.kids, h.front = []*child{front, other}, front
	return h, cards
}

// The cards and the line at the bottom must fit any window.
func TestScreensFit(t *testing.T) {
	h, cards := everyCard(t)
	other := h.kids[1]
	h.unchecked, h.front.typed = 0, field{}
	plain := func(s []span) string { return sgr.ReplaceAllString(paintAll(s), "") }
	for h.tty.cols = 20; h.tty.cols <= 160; h.tty.cols++ {
		h.kids = h.kids[:1]
		alone := plain(h.foot())
		h.kids = append(h.kids, other)
		if l := plain(h.foot()); width(l) >= h.tty.cols || width(alone) >= h.tty.cols {
			t.Errorf("at %d columns the line takes %d: %s", h.tty.cols, width(l), l)
		} else if h.tty.cols >= 80 && !strings.Contains(l, "7% usage left  │  ● Antigravity needs you  │  ctrl + space + space to answer") {
			t.Errorf("at %d columns something is missing: %s", h.tty.cols, l)
		} else if h.tty.cols >= 40 && !strings.Contains(alone, "ctrl + space menu") {
			t.Errorf("at %d columns the key is missing: %s", h.tty.cols, alone)
		}
	}
	h.tty.cols = 100
	if l := plain(h.foot()); l != "  agentglide  7% usage left  │  ● Antigravity needs you  │  ctrl + space + space to answer" {
		t.Error(l)
	}
	other.paused, other.heir = true, claude
	if l := plain(h.foot()); l != "  agentglide  7% usage left  │  ● Antigravity is paused  │  ctrl + space + space to go there" {
		t.Error(l)
	}
	for name, c := range cards {
		for cols, cut := range map[int]string{66: "models, other models, auto mode, summary, prompt, a long act", 100: "models, prompt, a long act"} { // what a tool writes about its models can be long
			lines, _ := c.draw(h.tty.theme, cols, 40)
			if text := sgr.ReplaceAllString(strings.Join(lines, "\n"), ""); strings.Contains(text, "…") && !strings.Contains(cut, name) {
				t.Errorf("%s: something is cut at %d columns:\n%s", name, cols, text)
			}
		}
		for cols := 40; c.close != nil && c.peek == nil && cols <= 100; cols++ {
			lines, _ := c.draw(h.tty.theme, cols, 40)
			if keys := sgr.ReplaceAllString(lines[len(lines)-2], ""); !strings.Contains(keys, " esc ") || strings.Contains(keys, "…") {
				t.Errorf("%s: at %d columns the way out is cut off: %s", name, cols, keys)
			} else if cols >= 58 && width(sgr.ReplaceAllString(paintAll(c.keys()), "")) > cols-8 {
				t.Errorf("%s: at %d columns a key is missing: %s", name, cols, keys)
			}
		}
		for cols := 20; cols <= 130; cols += 5 {
			for rows := 6; rows <= 50; rows += 4 {
				lines, w := c.draw(h.tty.theme, cols, rows)
				if len(lines) > rows || w > cols {
					t.Fatalf("%s takes %dx%d of %dx%d", name, w, len(lines), cols, rows)
				}
				for _, l := range lines {
					if width(l) != w {
						t.Fatalf("%s at %d columns: %d wide, want %d: %q", name, cols, width(l), w, sgr.ReplaceAllString(l, ""))
					}
				}
			}
		}
	}
	last := &card{rows: func() []row {
		return []row{{mark: "●", label: "Continue “A long name of the last session”", right: "just now"},
			{head: "Start something new", mark: "●", label: "Codex", under: "GPT-6 · high", bar: true, left: 50}}
	}}
	last.remake()
	lines, _ := last.draw(h.tty.theme, 66, 40)
	has(t, sgr.ReplaceAllString(strings.Join(lines, "\n"), ""), "●  Codex   GPT-6 · high ", "⠶⠶⠶⠶⠤⠤⠤⠤   50%")
	lines, _ = cards["prompt"].draw(h.tty.theme, 58, 40)
	has(t, sgr.ReplaceAllString(strings.Join(lines, "\n"), ""), "makes it clear  ⠶", "checks it ", "does the work   ⠶")
	// A long question gives way to the answer.
	w := wish{asks: []*question{{text: "Which shape should the picture for the invitation have?", said: "Portrait, for WhatsApp"}, {text: "What text?", said: "None"}}}
	last = &card{rows: func() []row { return w.given(h, nil) }}
	last.remake()
	lines, _ = last.draw(h.tty.theme, 58, 40)
	has(t, sgr.ReplaceAllString(strings.Join(lines, "\n"), ""), "▌ 1  Which shape should…   Portrait, for WhatsApp ", "  2  What text?            None ")
	lines, _ = last.draw(h.tty.theme, 100, 40)
	has(t, sgr.ReplaceAllString(strings.Join(lines, "\n"), ""), "▌ 1  Which shape should the picture for the…   Portrait, for WhatsApp ")
	// The levels have room next to a long name.
	last = &card{rows: func() []row { return []row{{mark: "✓", label: "A name of many words (Team)", right: "50%"}} },
		scale: func() (string, []string, int) { return "Effort", efforts[2:7], 1 }}
	last.remake()
	lines, _ = last.draw(h.tty.theme, 56, 40)
	has(t, sgr.ReplaceAllString(strings.Join(lines, "\n"), ""), "Effort    low  medium  high  xhigh  max ")
}

// What stands next to each other takes a second line when there is no room for all of it,
// and the arrows go there.
func TestSecondLine(t *testing.T) {
	h, cards := everyCard(t)
	c := cards["start, all of it"]
	c.draw(h.tty.theme, 100, 40)
	c.sel = slices.IndexFunc(c.list, func(r row) bool { return r.label == "Improve a prompt" })
	for i, want := range []string{"Older sessions", "Settings", "Settings", "Summary", "Auto mode"} {
		switch i {
		case 0:
			c.move(1)
		case 1, 2:
			c.along(1)
		case 3:
			c.move(-1)
		case 4:
			c.along(-1)
		}
		if got := c.list[c.sel].label; got != want {
			t.Errorf("after %d keys the cursor is on %s, want %s", i+1, got, want)
		}
	}
}

// What each card says, on a terminal of the usual size.
func TestWhatCardsSay(t *testing.T) {
	h, cards := everyCard(t)
	for name, want := range map[string][]string{
		"menu": {"agentglide", "/tmp  │", "│ ● Claude Code        │", "│ you are here         │", "⠶⠤⠤⠤⠤⠤⠤⠤⠤⠤   7% left │", "┃ ● Antigravity        ┃", "┃ needs you            ┃", "50% left ┃", "│ ● Codex", "│ back on ",
			"Improve a prompt    Auto mode off    Settings", "← → ↑ ↓ move   enter choose   m model   esc close"},
		"start, all of it":      {"  Improve a prompt Claude Code is at it    Auto mode off    Summary  │", "  Older sessions    Settings  │"},
		"start":                 {"Start something new", "7% left", "Improve a prompt    Auto mode off", "Settings", "esc quit"},
		"menu, helper":          {"│ helps Claude Code    │", "Working for Claude Code\n", "●  tests for the cart   Codex, GPT-6.2-Sol", "✓●○  1:", "Summary"},
		"menu, advice":          {"Suggested now", "▌ ●  Continue in Codex        Claude Code has 7% left", "●  Improve what you typed   “make the shop search better”"},
		"menu, changes":         {"▌ ●  Continue in Codex   Claude Code has 7% left", "●  Check the changes   in 3 files, by Codex"},
		"what, auto":            {"What should Codex do?", "Auto mode: Claude Code goes on when it is done.", "●━", "▸○", "paused, stays open", "has your work", "▌ Continue my work", "it takes over, Claude Code is paused"},
		"auto mode":             {"Auto mode  ", "●── off", "Tools", "● Claude Code   ● Codex   ● Antigravity", "Now\n", "“Add a checkout page”", "└ ●  tests for the cart", "Kinds of work in this project", "enter to change", "●  tests", "●  page styles", "●  docs", "Anything else   goes by what your tool says"},
		"menu, one kept":        {"│ for you only         │", "● Codex"},
		"auto mode, one kept":   {"● Claude Code   ○ Codex   ● Antigravity"},
		"tools":                 {"Which tools may agentglide use by itself?", "One that is off gets work only when you choose it", "▌ ●  Claude Code   7% left", "●  Codex         80% left", "━━● on"},
		"tools, one kept":       {"●  Codex         only when you choose it", "●── off", "enter change   esc back"},
		"who does it, one kept": {"Always Codex", "only when you choose it"},
		"who does it":           {"Who does “page styles”?", "agentglide chooses", "✓", "Always Claude Code", "Always Codex", "Always Antigravity", "Nobody else"},
		"summary":               {"Since ", "time and limit used", "●  Claude Code   ", "━", "What was done, the newest first", "Add a checkout page", "at work", "Draw the empty cart   Gemini Neon", "Plan it               stopped", "4%", " now ", "today", "7 days"},
		"one of them":           {"Plan it", "Tool        Claude Code, Big 6", "For         Codex\n", "Limit used  4% of its 5-hour limit", "Changed     2 files"},
		"settings":              {"Menu key", "ctrl + space", "Share project rules", "━━● on", "Sound", "●── off"},
		"prompt": {"Improve a prompt", "Your request becomes a clear prompt before any work begins.", "│ make the shop search better", "│ ● Codex              │  │ ○ Nobody             │  │ ● Claude Code", "│ makes it clear       │─▸│ checks it            │─▸│ does the work",
			"│ GPT-6.2-Sol · medium │", "80% left │", "enter make it clear   ↓ choose tools   esc back"},
		"prompt, who writes":             {"Who makes your prompt clear?", "▌ ✓  agentglide chooses   Codex now, nobody else can", "●  Claude Code", "●  Codex                GPT-6.2-Sol · medium", "80% left", "●  Antigravity", "enter choose   esc back"},
		"prompt, its model":              {"Model for Codex", "Only to make prompts clear.", "▌ ✓  GPT-6.2-Sol", "GPT-6.3-Astra", "Effort", "medium", "← → effort"},
		"prompt, who checks":             {"Who checks your prompt?", "▌ ✓  Nobody        you read it yourself", "●  Codex         makes it clear now"},
		"prompt, who works":              {"Who does the work?", "It gets the prompt when it is ready.", "▌ ✓  Claude Code   you are here", "●  Codex"},
		"prompt, at the start":           {"Say in your own words what you want", "○ You choose", "who does the work", "when it is ready"},
		"prompt, who works later":        {"Who does the work?", "▌ ✓  Decide later   when your prompt is ready", "●  Claude Code"},
		"prompt, for anyone":             {"Your prompt is ready", "You choose", "Who does the work?", "●  Claude Code", "●  Codex", "●  Antigravity", "Change something     say it in your own words"},
		"auto mode, at the start":        {"Auto mode", "Kinds of work in this project"},
		"prompt, at work":                {"Codex makes your prompt clear", "“make the shop search better”", "Antigravity", "checks it", "You can close this. You hear when it is ready.", "ctrl + c stop   esc close"},
		"prompt, a question of its tool": {"Codex makes your prompt clear", "your turn", "asks you  ", "▌ ●  Answer Codex   it asks you something", "enter choose   ctrl + c stop   esc close"},
		"prompt, a long act":             {"makes it clear     checks it", "  looks at t…  Gemini Neon        Big 6"},
		"prompt, asks":                   {"Codex asks you", "1 of 2", "Should it look into the descriptions?", "▌ Yes, names and descriptions   suggested", "Only names", "Something else", "in your own words", "your turn"},
		"prompt, asks freely":            {"2 of 2", "Which one?", "▌ Write your answer   in your own words", "Your answers", "enter to change", "1  Should it look into the descriptions?", "Only names", "↑ ↓ move   ← question 1   enter choose   esc later"},
		"prompt, one question back":      {"Change your answer", "1 of 2", "Should it look into the descriptions?", "   Yes, names and descriptions   suggested", "▌ ✓  Only names", "   Something else", "↑ ↓ move   → question 2   enter choose   esc back"},
		"prompt, at work with answers":   {"Codex makes your prompt clear", "  │\n  ← change an answer   ctrl + c stop   esc close"},
		"prompt, with a new answer":      {"Your new answer goes in next."},
		"prompt, your answers":           {"Your answers", "▌ 1  Should it look into the descriptions?   Only names", "2  Which one?", "The big one", "enter change   esc back"},
		"prompt, another answer":         {"Change your answer", "2 of 2", "Which one?", "▌ ✓  Write your answer   “The big one”", "← question 1   enter choose   esc back"},
		"prompt, ready with one answer":  {"Change your answer        “Only names”"},
		"prompt, ready": {"Your prompt is ready", "made it clear", "Goal         a search field", "Context      src/Shop.tsx has the list", "             - like Filter.tsx", "Done when    `npm test` passes",
			"▌ ●  Send it to Claude Code", "it begins at once", "Change an answer", "you gave 2", "Change something", "Edit the text", "Throw it away", "esc later"},
		"prompt, checked": {"checked it", "Antigravity has checked it and changed this:", "- The test file is tests/shop.test.ts", "- Said how an empty field behaves"},
	} {
		c := cards[name]
		if c == nil {
			t.Fatalf("there is no card %q", name)
		}
		lines, _ := c.draw(h.tty.theme, 100, 40)
		var text []string
		for _, l := range lines {
			text = append(text, strings.TrimRight(strings.Trim(sgr.ReplaceAllString(l, ""), "│"), " ")+pick(strings.Contains(l, "│"), "  │", ""))
		}
		all := strings.Join(text, "\n")
		for _, w := range want {
			if !strings.Contains(strings.ReplaceAll(all, "  │\n", "\n"), w) && !strings.Contains(all, w) {
				t.Errorf("%s: missing %q in:\n%s", name, w, all)
			}
		}
		if c.stop != nil && strings.Contains(all, "▌") == c.live {
			t.Errorf("%s: only a tool that asks something gives the user a choice:\n%s", name, all)
		}
	}
}

// A window can become smaller than anything that is shown in it.
func TestCardsInATinyWindow(t *testing.T) {
	h, cards := everyCard(t)
	asks := &child{tool: codex, vt: newVT(100, 39), steady: "blocked", started: time.Now()}
	asks.vt.write([]byte("I need this file.\r\n\r\nMay I read it? (y/n)"), nil)
	h.glance(asks, h.away)
	cards["question"] = h.card
	for h.tty.cols = 1; h.tty.cols < 130; h.tty.cols += pick(h.tty.cols < 24, 3, 21) {
		for h.tty.rows = 1; h.tty.rows < 13; h.tty.rows++ {
			h.front.vt.resize(h.tty.cols, h.tty.room())
			for _, c := range cards {
				h.card, h.tty.over = c, nil
				if h.draw(); len(h.tty.over) > h.tty.rows {
					t.Fatalf("%d lines in a window of %d", len(h.tty.over), h.tty.rows)
				}
			}
			h.shut()
			h.output(h.front, []byte("text \x1b[5;9Hmore\r\n\r\n\r\n"))
			h.tty.b.Reset()
		}
	}
}

// contrast is how well one colour stands out from another: 1 to 21, as for web pages.
func contrast(a, b colour) float64 {
	light := func(c colour) float64 {
		sum := .05
		for i, x := range rgb(full(c)) {
			x /= 255
			sum += [3]float64{.2126, .7152, .0722}[i] * pick(x <= .04045, x/12.92, math.Pow((x+.055)/1.055, 2.4))
		}
		return sum
	}
	return max(light(a), light(b)) / min(light(a), light(b))
}

// As many dots have a colour as the limit still goes, and they can be seen on any ground.
func TestGauge(t *testing.T) {
	const w = 10
	for _, look := range []theme{{fg: direct | 0xd5d9e0, bg: direct | 0x16181d, deep: true}, {fg: direct | 0xffffff, bg: direct | 0x282c34, deep: true},
		{fg: direct | 0x1d1f21, bg: direct | 0xffffff, deep: true}, {fg: direct | 0xffffff, bg: direct | 0x282c34}, {fg: direct | 0x1d1f21, bg: direct | 0xffffff}, {deep: true}, {}} {
		colours := map[colour]bool{}
		for left := 0.; left <= 100; left++ {
			v := newVT(w, 1)
			v.write([]byte(look.write(look.ground(.11), look.gauge(left, w), w)), nil)
			line := v.grid[mainScreen][0]
			is, n := line[0].pen, 0
			for n < w && line[n].pen == is {
				n++
			}
			if want := max(1, int(math.Round(left/100*w))); left > 0 && n != want {
				t.Fatalf("%v%% left on %+v: %d dots have the colour, want %d", left, look, n, want)
			}
			if got := strings.Trim(v.text(mainScreen), "⠶\n"); look.known() && got != "" {
				t.Fatalf("%v%% left: %q besides the dots", left, got)
			}
			if left > 0 {
				colours[is.fg] = true
			}
			if by := contrast(is.fg, is.bg); left > 0 && look.known() && by < 3 {
				t.Fatalf("%v%% left on %+v: the dots stand out only %.1f to 1", left, look, by)
			}
		}
		if len(colours) != 3 {
			t.Errorf("on %+v it has %d colours, want one each for much, little and almost nothing", look, len(colours))
		}
	}
	for left, want := range map[float64]colour{10: 0xff6961, 11: 0xffd60a, 30: 0xffd60a, 31: 0x30d158} {
		look := theme{fg: direct | 0xffffff, bg: direct | 0x282c34, deep: true}
		if got := look.gauge(left, w)[0].style; got != (pen{fg: direct | want}).style() {
			t.Errorf("%v%% left has the colour %s, want #%06x", left, got, want)
		}
	}
	noColor = true
	defer func() { noColor = false }()
	v := newVT(w, 1)
	v.write([]byte(theme{}.write("", theme{}.gauge(40, w), w)), nil)
	if got := strings.TrimSpace(v.text(mainScreen)); got != "⠶⠶⠶⠶⠤⠤⠤⠤⠤⠤" {
		t.Errorf("without colours it is %q", got)
	}
}

// agentglide's name is written in colours that can be read on any ground.
func TestNameInColour(t *testing.T) {
	letters := func(line string) []cell {
		v := newVT(40, 1)
		v.write([]byte(line), nil)
		if got := strings.TrimSpace(v.text(mainScreen)); got != app {
			t.Fatalf("it says %q", got)
		}
		return v.grid[mainScreen][0][:len(app)]
	}
	for _, ground := range []struct {
		is colour
		on []colour // when it is not known: the grounds that its colours have to fit
	}{{0, []colour{0x1e1e1e, 0xffffff}}, {0x000000, nil}, {0x1e1e1e, nil}, {0x282c34, nil}, {0x3b4252, nil}, {0xfdf6e3, nil}, {0xffffff, nil}} {
		for _, deep := range []bool{true, false} {
			look, on := theme{deep: deep}, ground.on
			if on == nil {
				look.bg, on = direct|ground.is, []colour{ground.is}
			}
			seen := map[colour]bool{}
			for _, c := range letters(paintAll(look.glide(app))) {
				seen[c.pen.fg] = true
				for _, bg := range on {
					if by := contrast(c.pen.fg, direct|bg); by < pick(deep && len(on) == 1, 4., 3.) {
						t.Errorf("on #%06x (any colour: %v) the letter %s stands out only %.1f to 1", bg, deep, c.text, by)
					}
				}
				if c.pen.bits&thick == 0 {
					t.Errorf("the letter %s is not bold", c.text)
				}
			}
			if len(seen) < 7 {
				t.Errorf("on #%06x (any colour: %v) it has only %d colours", ground.is, deep, len(seen))
			}
		}
	}
	// Behind a card it is grey like the rest of the line, and as bold as before.
	installed(t, "claude")
	h := openTool(t, claude, 100, 40)
	h.tty.fg, h.tty.bg = direct|0xd5d9e0, direct|0x16181d
	h.menu()
	h.draw()
	behind := newVT(100, 1)
	behind.write([]byte(h.tty.over[39]), nil)
	grey := behind.grid[mainScreen][0][2 : 2+len(app)]
	for _, c := range grey {
		if c.pen != grey[0].pen || c.pen.bits&thick == 0 {
			t.Errorf("behind a card the letter %s is %+v", c.text, c.pen)
		}
	}
	noColor = true
	defer func() { noColor = false }()
	if s := (theme{bg: direct | 0x16181d}).glide(app); len(s) != 1 || s[0] != (span{bold, app}) {
		t.Errorf("without colours it is %q", s)
	}
}

func TestChoosingAModel(t *testing.T) {
	installed(t, "claude", "agy", "codex")
	list := "Fetching…\ngemini-4-neon-high\tGemini Neon (High)\ngemini-4-neon-low\tGemini Neon (Low)\ngemini-4-neon-xhigh\tGemini Neon (XHigh)\n" +
		"gemini-team-neon\tTeam (Neon)\ngemini-team\tTeam (Carbon)\nclaude-big-low\tClaude Big (Low)\n"
	want := offer{Own: use{"gemini-4-neon", "low"}, Models: []model{{ID: "gemini-4-neon", Name: "Gemini Neon", Levels: []string{"low", "high", "xhigh"}, Usual: "medium"},
		{ID: "gemini-team-neon", Name: "Team (Neon)"}, {ID: "gemini-team", Name: "Team (Carbon)"}, {ID: "claude-big", Name: "Claude Big", Levels: []string{"low"}, Usual: "medium"}}}
	for _, own := range []string{"Gemini Neon (Low)", "gemini-4-neon-low"} {
		if got, err := parseAgyModels(list, own); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%v %+v", err, got)
		}
	}
	if got, _ := parseAgyModels(list, "Team (Neon)"); got.Own != (use{"gemini-team-neon", ""}) {
		t.Errorf("%+v", got.Own)
	}
	if _, err := parseAgyModels("Please sign in\n", ""); err == nil {
		t.Error("no models, and no error")
	}
	neon := want.Models[0]
	for in, out := range map[string]string{"low": "low", "medium": "low", "max": "xhigh", "none": "low", "": "low"} {
		if got := neon.effort(in); got != out {
			t.Errorf("%s: %s, want %s", in, got, out)
		}
	}
	if got := (model{Levels: []string{"low", "high", "something new"}}).effort("max"); got != "high" {
		t.Error(got)
	}
	if got := (model{Levels: efforts}).effort(""); got != "" {
		t.Errorf("%q is chosen, but nobody chose it", got)
	}
	options := []string{"--verbose", "--model", "x", "-m=y", "-c", "model_reasoning_effort=low", "--effort=max", "-c", "model_provider=z", "-c"}
	if got := strings.Join(withoutModel(options), " "); got != "--verbose -c model_provider=z -c" {
		t.Error(got)
	}
	for own, options := range map[string]string{"high": "-m y", "low": "-m y -c model_reasoning_effort=\"high\"", "": "-m y -c model_reasoning_effort=\"high\""} {
		if got := strings.Join(codex.Use(use{"y", "high"}, use{"x", own}), " "); got != options {
			t.Errorf("own effort %q: %s", own, got)
		}
	}
	said := &Session{User: []string{"build it"}}
	for in, out := range map[*Tool][2]string{
		claude:      {"-c|--verbose| build it |--resume|abc|--resume|--fork-session|--resume=x|--session-id|1|--add-dir|d", "--verbose|--add-dir|d"},
		codex:       {"--search|resume|0199|build it|--last|-c|a=b|--image|x.png", "--search|-c|a=b"},
		antigravity: {"--sandbox|--continue|--conversation|1|-i|build it|--mode|plan", "--sandbox|--mode|plan"},
	} {
		if got := strings.Join(in.again(strings.Split(out[0], "|"), said), "|"); got != out[1] {
			t.Errorf("%s is opened again with %s", in.Name, got)
		}
	}
	// A choice counts until the user changes the model in the tool itself.
	h := openTool(t, claude, 100, 40)
	o := want
	writeJSON(offerPath(antigravity), o)
	h.setModel(antigravity, use{"claude-big", "low"}, o.Own, func() {})
	if got := h.with(antigravity); got != "Claude Big · low" || strings.Join(antigravity.Use(use{"claude-big", "low"}, o.Own), " ") != "--model claude-big-low" {
		t.Error(got)
	}
	if h.usage(antigravity).Active != agyOther {
		t.Error("its limits are those of another model")
	}
	if h.set = loadSettings(); h.with(antigravity) != "Claude Big · low" {
		t.Error("the choice was not kept")
	}
	o.Own.Effort = "high"
	writeJSON(offerPath(antigravity), o)
	if got := h.with(antigravity); got != "Gemini Neon · high" {
		t.Error(got)
	}
	// What a running tool says counts more, also for a model that is not in the list.
	noteModel(h.run, claude, inUse{use{"claude-new-7", "high"}, "New 7"})
	if got := h.with(claude); got != "New 7 · high" {
		t.Error(got)
	}
}

func TestToolThatIsNotInstalled(t *testing.T) {
	installed(t)
	h := openTool(t, antigravity, 100, 40)
	if _, _, why, usable := h.remains(claude); usable || why != "not installed" {
		t.Errorf("%q %v", why, usable)
	}
	h.choose(claude)
	lines, _ := h.card.draw(h.tty.theme, 100, 40)
	has(t, strings.Join(lines, "\n"), "Claude Code is not installed", claude.Install)
}

// arrives is what the tool in view has got.
func arrives(h *Host) (all string) {
	for len(h.front.in) > 0 {
		all += string(<-h.front.in)
	}
	return all
}

func TestWhatTheUserTypes(t *testing.T) {
	installed(t, "claude")
	h := openTool(t, claude, 100, 40)
	c := h.front
	// Is there something in the tool's input line that has not been sent?
	for _, p := range []struct {
		state, in string
		draft     bool
	}{
		{"idle", "hello", true}, {"idle", "hello\r", false}, {"idle", "hello\x1b[13u", false}, {"idle", "hello\x03", false}, {"idle", "hello\x1b[99;5u", false},
		{"idle", "one\x1b[13;2u", true}, {"idle", "one\x1b[27;2;13~", true}, {"idle", "one\n", true}, {"idle", "one\\\r", true}, {"idle", "one\x1b\r", true},
		{"idle", "one\\\rtwo\r", false}, {"idle", "\x1b[A\x1b[B", false},
		{"idle", pasteStart + "one\rtwo\r" + pasteEnd, true}, {"blocked", "y", false}, {"blocked", "1\r", false}, {"blocked", pasteStart + "a reason" + pasteEnd, false},
	} {
		c.draft, c.state = false, p.state
		if h.input([]byte(p.in)); c.draft != p.draft {
			t.Errorf("%s: after %q unsent text: %v", p.state, p.in, c.draft)
		}
		if got := arrives(h); got != p.in {
			t.Errorf("%q came as %q", p.in, got)
		}
	}
	c.draft, c.state = true, "blocked" // it asks while the user has something typed
	if h.input([]byte("1\r")); !c.draft {
		t.Error("the answer to a question counts as sending the text")
	}
	arrives(h)
	// The end of a paste can come in two parts.
	for i := 1; i < len(pasteEnd); i++ {
		h.input([]byte(pasteStart + "one\x1b[20 two" + pasteEnd[:i]))
		if h.input([]byte(pasteEnd[i:] + "x")); h.pasting {
			t.Fatalf("cut after %d: agentglide is waiting for the end of the paste", i)
		}
		if got := arrives(h); got != pasteStart+"one\x1b[20 two"+pasteEnd+"x" {
			t.Errorf("cut after %d: %q", i, got)
		}
	}
	h.input([]byte("one\x1b[122;5u two\x1a")) // ctrl + z, with other keys
	if got := arrives(h); got != "one two" {
		t.Errorf("with ctrl + z: %q", got)
	}
	h.input([]byte("more\x00\x1b[B")) // the menu key, with other keys
	if got := arrives(h); got != "more" || h.card == nil {
		t.Errorf("with the menu key: %q, a card: %v", got, h.card != nil)
	}
	// While something is being opened, text waits for it. Other keys do nothing.
	h.wait("Opening Claude Code", "One moment")
	h.input([]byte("hel\r\x1b[Alo\x03"))
	h.input([]byte(pasteStart + "p\r" + pasteEnd))
	if h.visit(c); arrives(h) != "hello"+pasteStart+"p\r"+pasteEnd || !c.draft {
		t.Error("what was typed in the meantime is not there")
	}
	h.wait("Opening Codex", "One moment")
	h.input([]byte("text"))
	h.failed(codex, "why")
	if h.away(); arrives(h) != "" {
		t.Error("text for a tool that did not open went to another one")
	}
	h.fell = time.Now() // another tool was here and has closed on ctrl + c
	h.input([]byte{3})
	h.input([]byte{3})
	if got := arrives(h); got != "" {
		t.Errorf("%q was for the tool before", got)
	}
}

// When a limit has ended, the tool goes on, or agentglide says so.
func TestLimitHasEnded(t *testing.T) {
	installed(t, "codex")
	for _, p := range []struct{ tell, draft, kept, goes bool }{{goes: true}, {tell: true}, {draft: true}, {kept: true}} {
		h := openTool(t, codex, 100, 40)
		c := h.front
		h.set.Tell, c.draft, c.state, c.steady = p.tell, p.draft, "error", "error"
		if p.kept {
			h.set.Spared = []string{"codex"}
		}
		c.refused = &Limit{At: time.Now().Add(-10 * time.Second).UnixMilli()}
		h.limit(c) // and nobody is there to choose
		h.watch(c)
		if got := arrives(h); got != "" || c.how() != atLimit || h.card == nil {
			t.Errorf("%+v: too early: %q, it %s, a card: %v", p, got, c.how(), h.card != nil)
		}
		c.refused.At -= 10000
		if h.watch(c); h.card != nil {
			t.Errorf("%+v: the card still says %q", p, h.card.title)
		}
		if p.goes {
			got := arrives(h)
			for range 200 { // Enter comes a moment later
				select {
				case f := <-h.later:
					f()
				case <-time.After(10 * time.Millisecond):
				}
				if got += arrives(h); strings.HasSuffix(got, "\r") {
					break
				}
			}
			if got != pasteStart+"go on"+pasteEnd+"\r" || c.how() != isOpen {
				t.Errorf("%+v: it got %q and %s", p, got, c.how())
			}
			continue
		}
		if got := arrives(h); got != "" || !strings.Contains(h.line(), "Codex is back") {
			t.Errorf("%+v: it got %q, and the line is %q", p, got, h.line())
		}
		h.input([]byte("go on\r"))
		if strings.Contains(h.line(), "is back") {
			t.Errorf("%+v: the line is still %q", p, h.line())
		}
	}
}

// On a busy computer a refusal can be known before the tool has said that it
// works. The card stays until the tool works again.
func TestFastRefusal(t *testing.T) {
	installed(t, "codex")
	for first, late := range map[string]time.Duration{"": 200 * time.Millisecond, "working": 2 * time.Second} {
		h := openTool(t, codex, 100, 40)
		c := h.front
		c.fresh, c.started = false, time.Now().Add(-time.Minute)
		c.state, c.changed = first, time.Now()
		writeJSON(limitPath(h.run, codex), Limit{At: time.Now().Add(-late).UnixMilli()})
		h.watch(c)
		for _, state := range []string{"working", "error"} {
			if state != c.state {
				c.state, c.changed = state, time.Now()
			}
			time.Sleep(260 * time.Millisecond)
			if h.watch(c); h.card == nil || c.refused == nil {
				t.Fatalf("known when it says %q: after %q there is a card: %v, and it %s", first, state, h.card != nil, c.how())
			}
		}
		c.refused.At -= 5000
		c.state, c.changed = "working", time.Now().Add(-time.Second)
		if h.watch(c); h.card != nil || c.refused != nil {
			t.Errorf("known when it says %q: it works again, and there is a card: %v", first, h.card != nil)
		}
	}
}

// A card that opens by itself while someone types does not take their keys.
func TestTypingWhenACardOpens(t *testing.T) {
	installed(t, "codex")
	h := openTool(t, codex, 100, 40)
	h.limit(h.front)
	c := h.card
	for _, in := range []string{"wait", " a moment", pasteStart + "for this" + pasteEnd} {
		h.input([]byte(in))
		if got := arrives(h); got != in || h.card != c {
			t.Errorf("%q: the tool got %q, the card is still there: %v", in, got, h.card == c)
		}
	}
	h.input([]byte{0}) // they ask for the menu that has just opened
	if h.freshen(); h.card != c || !strings.Contains(c.sub[0], "Nothing is lost.") {
		t.Errorf("the card is still there: %v, and says %q", h.card == c, c.sub)
	}
	c.opened = time.Now().Add(-time.Second)
	if h.input([]byte{0}); h.card != nil {
		t.Error("after a pause the key does not close it")
	}
}

// Someone chooses on a card and types on at once, all in one read.
func TestTypingAfterAChoice(t *testing.T) {
	installed(t, "codex")
	h := openTool(t, codex, 100, 40)
	other := &card{title: "another"}
	for _, p := range []struct {
		to       func()
		in, gets string
		early    string
	}{
		{h.shut, "\rstill here\r", "still here\r", ""},
		{h.shut, "\rhi", "hi", ""},
		{h.shut, "one\rtwo three four", "", ""}, // pasted, and nothing says so
		{func() { h.open(other) }, "\rstill here\r", "", ""},
		{func() { h.card = &card{wait: true} }, "\rstill here\r", "", "still here"},
	} {
		chosen := false
		h.open(&card{close: h.shut, rows: func() []row { return []row{{label: "it", pick: func() { chosen = true; p.to() }}} }})
		h.input([]byte(p.in))
		if got := arrives(h); got != p.gets || string(h.early) != p.early || chosen != (p.in[0] == '\r') {
			t.Errorf("%q: the tool got %q, it waits with %q, chosen: %v", p.in, got, h.early, chosen)
		}
		h.card, h.early = nil, nil
	}
}

func TestWhatAToolReports(t *testing.T) {
	installed(t, "codex")
	h := openTool(t, codex, 100, 40)
	c := h.front
	for _, p := range [][2]string{{"state=blocked:id=startup/trust", "blocked"}, {"state=working:id=other", "blocked"}, {"state=clear:id=startup/trust", ""}, {"state=idle", "idle"},
		{"state=working:app=codex:title=eA==", "working"}, {"state=blocked:id=helper", "blocked"}, {"state=working:id=helper", "working"}, {"state=blocked:id=helper", "blocked"},
		{"state=done", "done"}, {"state=new", "done"}, {"?", "done"}, {"state=clear", ""}} {
		if h.output(c, []byte("\x1b]7501;"+p[0]+"\x1b\\")); c.state != p[1] {
			t.Errorf("after %s its state is %q, want %q", p[0], c.state, p[1])
		}
	}
	// A tool that sets the terminal back does not take agentglide's line with it.
	user := newVT(100, 40)
	see := func() string { user.write(h.tty.b.Bytes(), nil); h.tty.b.Reset(); return user.text(user.on) }
	c.fresh = false
	h.look()
	h.output(c, []byte("\x1b[?2004hone"))
	see()
	h.output(c, []byte("\x1bc\x1b[?2004htwo"))
	if text := see(); !strings.HasPrefix(text, "two\n") || !strings.Contains(text, "ctrl + space") || !user.mode(2004) {
		t.Errorf("after a reset the user sees %q, paste marks: %v", text, user.mode(2004))
	}
	h.kids = nil
	h.stopAll(1)
	if _, err := h.spawn(codex, nil); err == nil {
		t.Error("a tool was opened while everything closes")
	}
}

// What a program prints, and how the screen looks after it.
func TestVT(t *testing.T) {
	for in, want := range map[string]string{
		"one\r\ntwo":                       "one\ntwo",
		"0123456789ab":                     "0123456789\nab",
		"0123456789\rX":                    "X123456789",
		"abc\x1b[2DX\x1b[1;1HY":            "YXc",
		"a\tb\x1b[Zc\x1b[2Zd":              "d       c",
		"1\r\n2\r\n3\r\n4\r\n5":            "2\n3\n4\n5",
		"1\r\n2\r\n3\x1b[2;3r\x1b[3;1H\nx": "1\n3\nx",
		"1\r\n2\r\n3\x1b[1;1H\x1bMx":       "x\n1\n2\n3",
		"1\r\n2\r\n3\x1b[2;1H\x1b[Lx":      "1\nx\n2\n3",
		"1\r\n2\r\n3\x1b[2;1H\x1b[M":       "1\n3",
		"1\r\n2\r\n3\x1b[S":                "2\n3",
		"1\r\n2\x1b[T":                     "\n1\n2",
		"abcdef\x1b[1;2H\x1b[2P":           "adef",
		"abcdef\x1b[1;2H\x1b[2@":           "a  bcdef",
		"abcdef\x1b[1;2H\x1b[2X":           "a  def",
		"abcdef\x1b[1;3H\x1b[1K":           "   def",
		"a\r\nb\r\nc\x1b[2;1H\x1b[J":       "a",
		"a\r\nb\r\nc\x1b[2;1H\x1b[1J":      "\n\nc",
		"x\x1b[3b":                         "xxxx",
		"漢字ab\x1b[1;2Hx":                   " x字ab",
		"012345678漢":                       "012345678\n漢",
		"e\u0301✅👍🏽👨‍👩‍👧x":                 "e\u0301✅👍🏽👨‍👩‍👧x",
		"a\x1b7\x1b[3;3Hb\x1b8c":           "ac\n\n  b",
		"main\x1b[?1049halt\x1b[?1049l!":   "main!",
		"main\x1b[?1049halt":               "    alt",
		"a\x1b]0;title\x07b\x1b]8;;http://x\x1b\\c\x1b]8;;\x1b\\": "abc",
		"a\x1b[?2026h\x1b[>5u\x1b[1;31mb\x1b(Bc":                  "abc",
		"a\x1bPq#0;1;2\x1b\\b\x1b_Gx\x1b\\c":                      "abc",
		"ab\x1bcz":                                                "z",
	} {
		for _, step := range []int{1000, 1, 3} { // also when it comes in small pieces
			v := newVT(10, 4)
			for i := 0; i < len(in); i += step {
				v.write([]byte(in[i:min(i+step, len(in))]), nil)
			}
			if got := v.text(v.on); got != want {
				t.Errorf("%q in pieces of %d:\n%q, want\n%q", in, step, got, want)
			}
		}
	}
	v := newVT(10, 2)
	v.write([]byte("\x1b[1;4;38;5;208;48:2::1:2:3mx\x1b[22;39my\x1b[7;91;100mz\x1b[0m"), nil)
	for i, want := range []pen{{208 | indexed, 0x010203 | direct, 0, thick | 1<<8}, {0, 0x010203 | direct, 0, 1 << 8}, {9 | indexed, 8 | indexed, 0, 1<<8 | reverse}} {
		if got := v.grid[0][0][i].pen; got != want {
			t.Errorf("character %d: %+v, want %+v", i, got, want)
		}
		again := pen{}
		again.sgr(strings.TrimSuffix(strings.TrimPrefix(want.code(), "\x1b["), "m"))
		if again != want {
			t.Errorf("%+v written and read is %+v", want, again)
		}
	}
	v = newVT(10, 3)
	v.hide()
	v.write([]byte("1\r\n2\r\n3\r\n4\r\n5"), nil)
	if len(v.gone) != 2 || v.gone[0][0].text != "1" || v.gone[1][0].text != "2" {
		t.Errorf("lines that went up: %v", v.gone)
	}
	v.resize(4, 2)
	if v.text(0) != "4\n5" || len(v.gone) != 3 || v.y != 1 {
		t.Errorf("after a resize: %q, %d went up, cursor in line %d", v.text(0), len(v.gone), v.y)
	}
}

func shown(c cell) string { return pick(c.text == "" && c.wide == 1, " ", c.text) }

// Whatever a tool prints, the user sees exactly its screen, and agentglide's line
// stays under it.
func TestToolsScreenAndTheLineUnderIt(t *testing.T) {
	const cols, rows = 24, 11
	parts := []string{"hello ", "漢字", "✅", "e\u0301", "\r\n", "\n", "\r", "\t", "\b", "x\x1b[7b", "\x1b[A", "\x1b[3B", "\x1b[99B", "\x1b[2C", "\x1b[2D", "\x1b[E", "\x1b[2F", "\x1b[7G", "\x1b[Z",
		"\x1b[H", "\x1b[3;5H", "\x1b[10;1H", "\x1b[11;1H", "\x1b[99;99H", "\x1b[99d", "\x1b[J", "\x1b[1J", "\x1b[2J", "\x1b[K", "\x1b[1K", "\x1b[2K", "\x1b[2L", "\x1b[2M", "\x1b[2S", "\x1b[2T", "\x1b[2@", "\x1b[2P", "\x1b[2X",
		"\x1b[2;6r", "\x1b[3r", "\x1b[r", "\x1b[1;99r", "\x1bM", "\x1bD", "\x1bE", "\x1b7", "\x1b8", "\x1b[1m", "\x1b[2;3;4:3m", "\x1b[38;5;99;44m", "\x1b[48;2;1;2;3m", "\x1b[7m", "\x1b[m",
		"\x1b[?25l", "\x1b[?25h", "\x1b[?2026h", "\x1b[?2026l", "\x1b[?1000;1006h", "\x1b[?1000l", "\x1b[?2004h", "\x1b[>5u", "\x1b[<u", "\x1b[=3;1u", "\x1b[>4;2m", "\x1b[>4m", "\x1b[4 q", "\x1b]0;title\x07",
		"\x1b]8;;http://x\x1b\\", "\x1b]8;;\x1b\\", "\x1b[!p", "a long line that goes over the end of the row ", "\x1b[?1049h", "\x1b[?1049l", "\x1bc", "\x1b[?6h", "\x1b[?6l", "\x1b[?7l", "\x1b[?7h"}
	r := rand.New(rand.NewPCG(1, 2))
	for round := range 400 {
		d := &display{modes: map[int]bool{}, cols: cols, rows: rows}
		c := &child{vt: newVT(cols, d.room())}
		user := newVT(cols, rows)
		foot, did := "the line", ""
		sync := func(what string) {
			t.Helper()
			did += what
			wrote := d.b.String()
			user.write(d.b.Bytes(), nil)
			d.b.Reset()
			v := c.vt
			for y, l := range v.grid[v.on] {
				for x, want := range l {
					got := user.grid[user.on][y][x]
					if shown(got) != shown(want) || got.pen != want.pen || user.links[got.link] != v.links[want.link] {
						t.Fatalf("round %d, line %d column %d: the user sees %+v, the tool has %+v, after %q. For the last of it agentglide printed %q", round, y+1, x+1, got, want, did, wrote)
					}
				}
			}
			line := ""
			for _, c := range user.grid[user.on][rows-1] {
				line += shown(c)
			}
			if strings.TrimRight(line, " ") != foot || user.on != v.on {
				t.Fatalf("round %d: the line reads %q, after %q", round, line, did)
			}
			if user.x != v.x || user.y != v.y || user.wrap != v.wrap || user.pen != v.pen || user.mode(25) != v.mode(25) || user.flags() != v.flags() || user.otherKeys != v.otherKeys || user.mode(1000) != v.mode(1000) || user.shape != v.shape && v.shape+user.shape != "0" {
				t.Fatalf("round %d: the cursor is at %d,%d %v, the tool has it at %d,%d %v; %v %v; keys %d %d, after %q. For the last of it agentglide printed %q", round, user.y, user.x, user.wrap, v.y, v.x, v.wrap, user.pen, v.pen, user.flags(), v.flags(), did, wrote)
			}
		}
		d.show(c, foot)
		sync("")
		for range 400 {
			switch r.IntN(20) {
			case 0:
				foot = "line " + strconv.Itoa(r.IntN(100))
				d.under(c.vt, foot)
				sync("<line>")
			case 1: // a card comes and goes while the tool goes on
				c.vt.hide()
				d.lay(c.vt, []string{"card"}, 4, nil)
				p := parts[r.IntN(len(parts))]
				c.vt.write([]byte(p), nil)
				d.lay(c.vt, []string{"card", "more"}, 4, nil)
				user.write(d.b.Bytes(), nil)
				d.b.Reset()
				if text := user.text(user.on); !strings.Contains(text, "card") || !strings.Contains(text, "more") {
					t.Fatalf("no card on the screen: %q", text)
				}
				d.show(c, foot)
				sync("<card " + p + ">")
			default:
				p := parts[r.IntN(len(parts))]
				on := c.vt.on
				c.vt.write([]byte(p), func(k token) {
					if c.vt.on != on || k.kind == 'c' {
						on = c.vt.on
						d.show(c, foot)
						return
					}
					d.pass(c.vt, k)
				})
				sync(p)
			}
		}
	}
}

// What a tool reports after the run has ended does not bring the run's folder back.
func TestReportAfterTheEnd(t *testing.T) {
	run := t.TempDir() + "/runs/" + runName + "123"
	saveSession(run, claude, SessionRef{"1", "/x"})
	if exists(run) {
		t.Error("the folder is there again")
	}
	os.MkdirAll(run, 0o700)
	saveSession(run, claude, SessionRef{"1", "/x"})
	if !exists(sessionPath(run, claude)) {
		t.Error("nothing is written during the run")
	}
}
