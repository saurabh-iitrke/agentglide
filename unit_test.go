package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
		"\x1d": true, "\x1b[93;5u": true, "\x1b[93:125;5u": true, "\x1b[93;5:1u": true,
		"\x1b[27;5;93~": true, "\x1b[93;69u": true, "ab\x1b[93;5u": true, "\x1b[93;5:3u": false,
	} {
		if _, _, p, ok := k.Find([]byte(in)); !ok || p != press {
			t.Errorf("%q: found %v press %v", in, ok, p)
		}
	}
	for _, in := range []string{"]", "a\x1db", "\x1b[93;6u", "\x1b[93u", "\x1b[193;5u", "\x1b[A"} {
		if _, _, _, ok := k.Find([]byte(in)); ok {
			t.Errorf("%q taken as the hotkey", in)
		}
	}
	if a, ok := ParseHotkey("Ctrl-G"); !ok || a.Name != "ctrl+g" {
		t.Error("ctrl-g was not accepted")
	}
	for _, bad := range []string{"x", "ctrl+c", "ctrl+m", "ctrl+[", "ctrl+z", "ctrl+", "ctrl+f1"} {
		if _, ok := ParseHotkey(bad); ok {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestReadKeys(t *testing.T) {
	for in, want := range map[string][]rune{
		"\x1b": {keyEsc}, "\x1b[27u": {keyEsc}, "1": {'1'}, "\x1b[49u": {'1'}, "\x1b[49;1:3u": nil, "\x1b[49;5u": nil,
		"\x1b[A": {keyUp}, "\x1bOB": {keyDown}, "\x1b[1;1:1B\x1b[1;1:3B": {keyDown}, "\r": {keyEnter}, "\x1b[13u": {keyEnter},
		"\x1b[<35;10;5M": nil, "\x1b[I": nil, "\x1b[?62;22c": nil, "jj\r": {'j', 'j', keyEnter}, "\x1b[B\r": {keyDown, keyEnter},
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

func TestClaudeSession(t *testing.T) {
	path := write(t, t.TempDir()+"/s.jsonl", claudeLog)
	s, err := claude.Read(path, period{})
	if err != nil {
		t.Fatal(err)
	}
	b := Brief(s, "Claude Code", "/w")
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
	has(t, Brief(s, "Claude Code", "/w"), "What was done after that message, most recent last\n- Bash: go vet\n- Bash: go test (cut off before it finished)\n")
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
	b := Brief(s, "Claude Code", t.TempDir())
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
	b := Brief(s, "Antigravity", "/w")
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
	b := Brief(s, "Codex", "/w")
	has(t, b, "Original request\nSpeed up the importer", "I will batch the inserts.", "in_progress: Batch inserts",
		"command pytest -q → Exit code 1 1 failed KeyError: id", "edit → apply_patch verification failed", "- importer.py", "- b.py", "- command: ls\n- command: make slow (cut off before it finished)\n")
	lacks(t, b, "INSTRUCTIONS", "/bin/zsh", "make slow →")
	if !s.Refused || s.Cut.IsZero() {
		t.Error("the refusal was not seen")
	}
}

func TestGoalSurvivesANewRun(t *testing.T) {
	first := Brief(&Session{User: []string{"Build the importer", "Use CSV"}, Assistant: []string{"ok"}}, "Claude Code", "/none")
	log := encode(object{"type": "USER_INPUT", "created_at": time.Now(), "content": first}) + "\n" +
		encode(object{"type": "USER_INPUT", "created_at": time.Now(), "content": "Now add XLSX"}) + "\n"
	path := write(t, t.TempDir()+"/t.jsonl", log)
	b, args := handoff([]leg{{tool: antigravity, ref: SessionRef{"a", path}}}, "", claude, "/none", false)
	has(t, b, "## Original request\nBuild the importer\n", "\n- Use CSV\n- Now add XLSX\n")
	if strings.Count(b, briefMark) != 1 || !slices.Equal(args, []string{b}) {
		t.Error("handoff nested inside a handoff")
	}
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
	t.Setenv("MODELBATON_HOME", t.TempDir())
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
	at := func(used float64, ago int64) Usage {
		return Usage{Updated: now - ago, Windows: []Window{{"", "5h", used, now + 3*3600}}}
	}
	u := Usage{}.add(Usage{Updated: now - 2000, Windows: []Window{{"", "week", 30, now + 9000}, {"", "5h", 20, now + 3*3600}}})
	u = u.add(at(40, 1000)).add(at(60, 0))
	if len(u.Windows) != 2 {
		t.Errorf("a window the newer source leaves out was lost: %+v", u.Windows)
	}
	if left := u.lasts(now); left < 32*time.Minute || left > 34*time.Minute { // 40% in 2000 s, 40% to go
		t.Errorf("holds for %v", left)
	}
	if left := u.add(at(61, 0)).lasts(now); left == 0 {
		t.Error("no estimate after one more reading")
	}
	if u = u.add(at(5, 0)); u.lasts(now) != 0 || len(u.Trail) != 1 {
		t.Errorf("the pace from before a reset was kept: %+v", u.Trail)
	}
	if until, out := (Usage{Updated: now, Windows: []Window{{"", "5h", 100, now + 50}, {"", "week", 100, now + 500}}}).out(now); !out || until != now+500 {
		t.Errorf("back at %d, want the later of the two", until-now)
	}
	if _, out := (Usage{Updated: now, Windows: []Window{{"", "5h", 100, now - 1}}}).out(now); out {
		t.Error("a limit that has reset still counts")
	}
}

// The status line and the cards must fit any window without breaking a line.
func TestScreensFit(t *testing.T) {
	home, run := t.TempDir(), t.TempDir()
	t.Setenv("MODELBATON_HOME", home)
	bin := t.TempDir()
	for _, tool := range tools {
		write(t, bin+"/"+tool.Bin, "#!/bin/sh\n")
		os.Chmod(bin+"/"+tool.Bin, 0o755)
	}
	t.Setenv("PATH", bin)
	now := time.Now().Unix()
	saveUsage(claude, Usage{Updated: now, Windows: []Window{{"", "5h", 93, now + 4000}, {"", "week", 28, now + 90000}, {"Fable", "week", 88, now + 90000}}})
	saveUsage(antigravity, Usage{Updated: now, Active: agyGemini, Windows: []Window{{agyGemini, "5h", 100, now + 4000}, {agyOther, "week", 50, now + 90000}}})
	saveUsage(codex, Usage{Updated: now, Windows: []Window{{"", "month", 100, now + 900000}}})
	last := ""
	for cols := 30; cols <= 160; cols++ {
		os.WriteFile(filepath.Join(run, "cols"), []byte(fmt.Sprint(cols)), 0o600)
		line := paintAll(statusLine(claude, run, loadUsage(claude), runWidth(run)))
		if w := width(line); w > max(cols-4, 52) {
			t.Errorf("at %d columns the status line takes %d: %s", cols, w, sgr.ReplaceAllString(line, ""))
		}
		if last = sgr.ReplaceAllString(line, ""); strings.Contains(last, app) && !strings.Contains(last, "● Codex") {
			t.Errorf("at %d columns the name took the place of another tool: %s", cols, last)
		}
		if !strings.Contains(last, "93%") || !strings.Contains(last, "ctrl+] to hand off") {
			t.Errorf("at %d columns the essentials are gone: %s", cols, last)
		}
	}
	has(t, last, app, "until", "week 28%", "● Antigravity 50% used", "● Codex back")
	h := newHost(run, "modelbaton", home, ctrl(']'), nil)
	h.later = make(chan func(), 100)
	m := &menu{head: "Claude Code has reached its limit. It is back at 02:00.", verb: "switch", leave: "stay", foot: "Switching stops it.",
		notes: loadUsage(claude).lines(now, 76)}
	m.make = func() (items []item) {
		for _, tool := range tools {
			it := h.entry(tool, "Continue in "+tool.Name)
			it.review, it.text = true, func(bool) string { return "" }
			items = append(items, it)
		}
		return items
	}
	m.items = m.make()
	page := *m
	page.open("Help", helpText())
	for _, m := range []*menu{m, &page} {
		for cols := 24; cols <= 130; cols += 3 {
			for rows := 8; rows <= 50; rows += 3 {
				card := m.card(cols, rows, "~/a/rather/long/folder/name/that/goes/on")
				if len(card) > rows {
					t.Fatalf("%d lines in %d rows", len(card), rows)
				}
				for _, l := range card {
					if width(l) > cols {
						t.Fatalf("%d columns wide in %d: %q", width(l), cols, l)
					}
				}
				if m.page == "" && cols >= 40 && rows > 14 && !strings.Contains(strings.Join(card, ""), "Codex") {
					t.Fatalf("the last choice is missing at %dx%d", cols, rows)
				}
			}
		}
	}
	two := Usage{Updated: now, Windows: []Window{{agyGemini, "5h", 100, now + 9}, {agyGemini, "week", 26, now + 9}, {agyOther, "5h", 78, now + 9}, {agyOther, "week", 50, now + 9}}}
	for _, room := range []int{44, 52, 72} { // in windows of 52, 60 and 80 columns
		for i, l := range two.lines(now, room) {
			l = sgr.ReplaceAllString(l, "")
			if want := []string{"26%", "50%"}[i]; width(l) > room || i == 0 && !strings.Contains(l, map[bool]string{true: " until " + clock(now+9), false: " full "}[room >= 50]) || !strings.HasSuffix(l, want) || room == 72 && strings.Count(l, "━")+strings.Count(l, "─") != 20 {
				t.Errorf("limits in %d columns: %q", room, l)
			}
		}
	}
	keys := func(cols int) string { return sgr.ReplaceAllString(m.footer(cols, 1)[0], "") }
	has(t, keys(80), "p read the handoff", "? help", "esc stay")
	for cols := 38; cols < 80; cols++ {
		has(t, keys(cols), "enter switch", "esc stay")
		lacks(t, keys(cols), "…")
	}
	card := strings.Join(m.card(100, 40, "~/x"), "\n")
	has(t, sgr.ReplaceAllString(card, ""), "Fable", "change its model", "used up · back", "Have it review the changes first")
}

func TestToolThatIsNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	h := newHost(t.TempDir(), "modelbaton", "/", ctrl(']'), nil)
	it := h.entry(claude, "New session in Claude Code")
	if !it.off || it.badge.text != "not installed" || !strings.Contains(it.lines[0], claude.Install) {
		t.Errorf("%+v", it)
	}
}
