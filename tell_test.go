package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// said is what a command has printed, and how it has ended.
type said struct {
	out, err string
	code     int
}

func (s *screen) command(env []string, in string, args ...string) *exec.Cmd {
	c := exec.Command(s.home+"/bin/"+app, args...)
	c.Dir, c.Env, c.Stdin = s.dir, append(append(bare(s.env()), claude.Key+"=", codex.Key+"="), env...), strings.NewReader(in) // the tests themselves can run in one of the tools
	return c
}

// shell runs agentglide in the way of a tool or a script: without a terminal.
func (s *screen) shell(env []string, in string, args ...string) said {
	s.t.Helper()
	c := s.command(env, in, args...)
	var out, errs bytes.Buffer
	c.Stdout, c.Stderr = &out, &errs
	if err := c.Run(); c.ProcessState == nil {
		s.t.Fatal(err)
	}
	return said{out.String(), errs.String(), c.ProcessState.ExitCode()}
}

// asking are the variables that a tool gives to its commands.
func asking(t *Tool) []string {
	return map[*Tool][]string{
		claude:      {"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=abc", "CLAUDE_CODE_MESSAGING_TOKEN=secret", "CLAUDE_CODE_ENTRYPOINT=cli", "AI_AGENT=claude", "CLAUDE_CODE_USE_BEDROCK=0"},
		codex:       {"CODEX_THREAD_ID=abc", "CODEX_CI=1", "CODEX_SANDBOX=seatbelt"},
		antigravity: {"ANTIGRAVITY_AGENT=1", "ANTIGRAVITY_CONVERSATION_ID=abc", "ANTIGRAVITY_CSRF_TOKEN=secret", "CLAUDECODE=1"},
	}[t]
}

// Each tool can tell each other one what to do, in a window without agentglide. The answer
// comes back, and the conversation can go on.
func TestTellInAPlainWindow(t *testing.T) {
	t.Parallel()
	for _, p := range []struct {
		from, to    *Tool
		model       string
		first, then []string // the arguments
	}{
		{claude, codex, "GPT-X at high effort", []string{"exec\n--json\n--skip-git-repo-check\n--sandbox\nworkspace-write\nYou do"}, []string{"exec\n--json\n--skip-git-repo-check\n--sandbox\nworkspace-write\nresume\ncodex-"}},
		{claude, antigravity, "Gemini Neon", []string{"--no-server\n--output-format\njson\n-p\nYou do"}, []string{"--no-server\n--output-format\njson\n--conversation\nagy-"}},
		{codex, claude, "Big 6 at high effort", []string{"-p\n--output-format\njson\n--permission-mode\nacceptEdits\n--settings\n", `"autoAllowBashIfSandboxed":true`, "\nYou do"}, []string{"--resume\nclaude-"}},
		{antigravity, claude, "Big 6 at high effort", []string{"-p\n--output-format\njson", "\nYou do"}, []string{"--resume\nclaude-"}},
		{antigravity, codex, "GPT-X at high effort", []string{"exec\n--json", "\nYou do"}, []string{"resume\ncodex-"}},
		{codex, antigravity, "Gemini Neon", []string{"--no-server", "\nYou do"}, []string{"--conversation\nagy-"}},
		{claude, claude, "Big 6 at high effort", []string{"-p\n--output-format\njson", "\nYou do"}, []string{"--resume\nclaude-"}},
	} {
		t.Run(p.from.ID+" to "+p.to.ID, func(t *testing.T) {
			t.Parallel()
			s := place(t)
			write(t, s.dir+"/"+map[*Tool]string{claude: "GEMINI.md", codex: "CLAUDE.md", antigravity: "CLAUDE.md"}[p.to], "Be kind.\n")
			// Its models are known only when agentglide was open before. The name is not needed for this.
			writeJSON(s.home+"/.agentglide/models-"+p.to.ID+".json", map[*Tool]offer{
				claude:      {Own: use{"big", "high"}, Models: []model{{ID: "big", Name: "Big 6", Levels: efforts[2:5]}}},
				codex:       {Own: use{"gpt-x", "high"}, Models: []model{{ID: "gpt-x", Name: "GPT-X", Levels: efforts[2:5]}}},
				antigravity: {Own: use{"gemini-4-neon", ""}, Models: []model{{ID: "gemini-4-neon", Name: "Gemini Neon"}}},
			}[p.to])
			got := s.shell(asking(p.from), "", "tell", p.to.ID, "make the docs clear")
			if got.code != 0 || got.out != p.to.ID+" did: You do one part of the work of "+short(p.from.Name+", which", 9)+"\n" && !strings.HasPrefix(got.out, p.to.ID+" did: You do one part of the work of") {
				t.Errorf("it said %q and ended with %d; %s", got.out, got.code, got.err)
			}
			has(t, got.err, p.to.Name+" works on it with "+p.model+".", "To go on with it: agentglide reply 1 \"<text>\"")
			args := read(t, s.home+"/"+p.to.ID+".alone")
			has(t, args, p.first...)
			has(t, args, "You do one part of the work of "+p.from.Name+", which works in this folder at the same time.\n\nmake the docs clear\n\nDo only this",
				"stop there and end with your question. "+p.from.Name+" answers it", "Nobody can allow you anything while you work", "The rules for this project are in "+s.dir)
			env := read(t, s.home+"/"+p.to.ID+".env")
			has(t, env, "AGENTGLIDE_TOLD\n", "HOME\n", "CODEX_HOME\n")
			lacks(t, env, "CLAUDECODE", "SESSION_ID", "MESSAGING", "ENTRYPOINT", "AI_AGENT", "CODEX_THREAD", "CODEX_CI", "CODEX_SANDBOX", "ANTIGRAVITY_", "AGENTGLIDE_RUN", "AGENTGLIDE_TOOL")
			if p.from == claude {
				has(t, env, "CLAUDE_CODE_USE_BEDROCK\n") // that is the user's own
			}

			s.unset(p.to.ID, "alone")
			if got = s.shell(asking(p.from), "", "reply", "1", "yes, both"); got.code != 0 || got.out != p.to.ID+" did: yes, both\n" {
				t.Errorf("then it said %q and ended with %d; %s", got.out, got.code, got.err)
			}
			has(t, read(t, s.home+"/"+p.to.ID+".alone"), append(p.then, "\nyes, both\n")...)
			has(t, got.err, "reply 1 ")

			work := s.shell(nil, "", "summary").out
			has(t, work, "2 requests", "make the docs clear", "yes, both")
			// What the second one has used does not count the first once more.
			for _, w := range loadWorkIn(t, s) {
				if w.For != p.from.ID || w.Kind != aTask || w.End != itsDone || w.Tokens.Out == 0 || w.Tokens.Out > 200 || w.Said == "" {
					t.Errorf("this is in the log: %+v", w)
				}
			}
		})
	}
}

func loadWorkIn(t *testing.T, s *screen) (out []piece) {
	t.Helper()
	files, _ := filepath.Glob(s.home + "/.agentglide/work/*.jsonl")
	for _, f := range files {
		eachLine(strings.NewReader(read(t, f)), func(l []byte) {
			var p piece
			if err := json.Unmarshal(l, &p); err != nil {
				t.Error(err)
			}
			out = append(out, p)
		})
	}
	return out
}

// The user can do the same in any terminal. Their words stay as they are, and something
// moves until the answer is there.
func TestTellFromATerminal(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("codex", "slow", "1")
	c := s.command(nil, "", "tell", "codex", "--read-only", "--model", "sol", "--effort=max", "what", "does", "this", "do?")
	c.Stdin = nil
	f, err := pty.StartWithSize(c, &pty.Winsize{Rows: 20, Cols: 70})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.vt, s.pty = newVT(70, 20), f
	done := make(chan struct{})
	go func() {
		defer close(done)
		b := make([]byte, 4096)
		for {
			n, err := f.Read(b)
			s.mu.Lock()
			s.vt.write(b[:n], s.answer)
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	s.see("Codex works on it with GPT-6.2-Sol at high effort  0:0", "⠶")
	seen := map[string]bool{}
	for range 20 {
		s.mu.Lock()
		seen[fmt.Sprint(s.vt.grid[mainScreen][0][:8])] = true
		s.mu.Unlock()
		time.Sleep(25 * time.Millisecond)
	}
	if len(seen) < 3 {
		t.Errorf("nothing moves: %d pictures", len(seen))
	}
	s.unset("codex", "slow")
	s.see("codex did: what does this do?", "To go on with it: agentglide reply 1 \"<text>\"")
	c.Wait()
	<-done
	s.hasnt("works on it", "⠶")
	if strings.Index(s.text(), "codex did") > strings.Index(s.text(), "To go on") {
		t.Error("the answer does not come first")
	}
	args := read(t, s.home+"/codex.alone")
	has(t, args, "--sandbox\nread-only\n-m\ngpt-6.2-sol\n-c\nmodel_reasoning_effort=\"high\"\nwhat does this do?\n\nDon't change any file.\n")
	lacks(t, args, "You do one part", "Nobody can allow")

	// Antigravity runs its commands in a terminal too, and has to read all that comes.
	c = s.command([]string{"ANTIGRAVITY_CONVERSATION_ID=1"}, "", "tell", "codex", "x")
	c.Stdin = nil
	f, err = pty.Start(c)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	all, _ := io.ReadAll(f)
	c.Wait()
	if n := strings.Count(string(all), "works on it"); n != 1 || strings.Contains(string(all), "\x1b") {
		t.Errorf("a tool has to read this: %q", all)
	}
}

// A longer text comes from a file or a pipe, and can hold anything.
func TestTellText(t *testing.T) {
	t.Parallel()
	s := place(t)
	text := "--first: a `line` with $HOME and \"quotes\"\n\nand -- more --model none"
	got := s.shell(nil, text+"\n", "tell", "claude")
	has(t, read(t, s.home+"/claude.alone"), "\n "+text+"\n")
	if got.code != 0 {
		t.Error(got)
	}
	s.shell(nil, "", "tell", "claude", "fix", "--", "--model", "is", "wrong")
	has(t, read(t, s.home+"/claude.alone"), "\nfix --model is wrong\n")
	for _, verb := range []string{"tell", "reply"} {
		if got = s.shell(nil, "", verb, "--help"); got.code != 0 || got.err != "" || !strings.HasPrefix(got.out, "  agentglide tell codex|claude|agy") {
			t.Error(got)
		}
	}
}

// When it cannot be done the tool that asks hears why, in words that it can hand on, and
// nothing has been started.
func TestTellSaysWhyNot(t *testing.T) {
	t.Parallel()
	in := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	for _, p := range []struct {
		name string
		make func(s *screen)
		env  []string
		args []string
		says []string
		code int
	}{
		{name: "nothing said", args: []string{"tell"}, says: []string{"say which tool, and what it should do", "--read-only", "agentglide reply <number>"}, code: 2},
		{name: "no text", args: []string{"tell", "codex"}, says: []string{"say what Codex should do", "--model <name>"}, code: 2},
		{name: "no such tool", args: []string{"tell", "cursor", "x"}, says: []string{`there is no tool called "cursor"`}, code: 2},
		{name: "no such number", args: []string{"reply", "7", "yes"}, says: []string{`there is nothing to go on with under the number "7"`}, code: 2},
		{name: "no number", args: []string{"reply", "../x", "yes"}, says: []string{`under the number "../x"`}, code: 2},
		{name: "not installed", make: func(s *screen) { os.Remove(s.home + "/bin/codex") }, args: []string{"tell", "codex", "x"}, says: []string{"Codex is not installed. To add it: npm install -g @openai/codex"}, code: 1},
		{name: "no such model", args: []string{"tell", "codex", "--model", "opus", "x"}, says: []string{`Codex has no model called "opus". It has: GPT-X, GPT-Y`}, code: 1},
		{name: "at its limit", make: func(s *screen) {
			s.set("codex", "used", "100")
			s.set("codex", "reset", in)
			writeJSON(s.home+"/.agentglide/usage-codex.json", Usage{Updated: time.Now().Unix(), Windows: []Window{{"", "5h", 100, time.Now().Unix() + 3600}}})
			writeJSON(s.home+"/.agentglide/usage-agy.json", Usage{Updated: time.Now().Unix(), Windows: []Window{{agyGemini, "5h", 20, time.Now().Unix() + 3600}}})
		}, args: []string{"tell", "codex", "x"}, says: []string{"Codex has reached its limit and goes on ", "Nothing was started. Antigravity has 80% left. Ask the user before you give it to another tool."}, code: 1},
		{name: "in the sandbox of Codex", env: []string{"CODEX_THREAD_ID=1", "CODEX_SANDBOX_NETWORK_DISABLED=1"}, args: []string{"tell", "claude", "x"}, says: []string{"Claude Code cannot work from inside a sandbox", "Run the same command again outside of the sandbox."}, code: 1},
		{name: "in the sandbox of Claude Code", env: []string{"SANDBOX_RUNTIME=1"}, args: []string{"tell", "codex", "x"}, says: []string{"outside of the sandbox"}, code: 1},
		{name: "in another sandbox", make: func(s *screen) { os.Remove(s.home + "/bin/codex") }, env: []string{"AGENTGLIDE_HOME=/dev/null/x"}, args: []string{"tell", "codex", "x"}, says: []string{"outside of the sandbox"}, code: 1},
		{name: "kept by the user", make: func(s *screen) { write(s.t, s.home+"/.agentglide/settings.json", `{"spared":["codex"]}`) }, args: []string{"tell", "codex", "x"},
			says: []string{"Codex is for the user only", "If they have asked for Codex here, run the same again with --asked. If not, ask them first."}, code: 1},
		{name: "told itself", env: []string{"AGENTGLIDE_TOLD=1"}, args: []string{"tell", "codex", "x"}, says: []string{"you do this for another tool already, so do it yourself"}, code: 1},
	} {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			s := place(t)
			if p.make != nil {
				p.make(s)
			}
			got := s.shell(append([]string{"CLAUDECODE=1"}, p.env...), "", p.args...)
			if got.code != p.code || got.out != "" {
				t.Errorf("it ended with %d and said %q", got.code, got.out)
			}
			has(t, got.err, append(p.says, "agentglide: ")...)
			lacks(t, got.err, "To go on with it")
			for _, tool := range tools {
				if exists(s.home + "/" + tool.ID + ".alone") {
					t.Errorf("%s was started", tool.Name)
				}
			}
			if left, _ := filepath.Glob(s.home + "/.agentglide/told/*"); len(left) > 0 {
				t.Errorf("this is left: %v", left)
			}
		})
	}
}

// It can also go wrong on the way. What was a limit is said to be one.
func TestTellThatFails(t *testing.T) {
	t.Parallel()
	for _, tool := range tools {
		t.Run(tool.ID, func(t *testing.T) {
			t.Parallel()
			s := place(t)
			s.set(tool.ID, "used", "100")
			s.set(tool.ID, "reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
			got := s.shell([]string{"CLAUDECODE=1"}, "", "tell", tool.ID, "x") // agentglide has never seen its limits
			if got.code != 1 || got.out != "" {
				t.Errorf("it ended with %d and said %q", got.code, got.out)
			}
			has(t, got.err, tool.Name+" has reached its limit and goes on ", "Some of it may be done.", "To go on with it: agentglide reply 1 ")
			if w := loadWorkIn(t, s); len(w) != 1 || w[0].End != itsLimit {
				t.Errorf("this is in the log: %+v", w)
			}
			s.unset(tool.ID, "used")
			if got = s.shell(nil, "", "reply", "1", "go on"); got.out != tool.ID+" did: go on\n" {
				t.Errorf("then it said %q; %s", got.out, got.err)
			}

			s.set(tool.ID, "signedout", "1")
			got = s.shell(nil, "", "tell", tool.ID, "x")
			has(t, got.err, "agentglide: "+tool.Name+" is not signed in. To do that, run this in a terminal: "+tool.Bin+" "+strings.Join(tool.Login, " "))
			s.unset(tool.ID, "signedout")

			// The one who asks is stopped.
			s.set(tool.ID, "slow", "1")
			os.Remove(s.home + "/" + tool.ID + ".alone")
			c := s.command(nil, "", "tell", tool.ID, "x")
			var errs bytes.Buffer
			c.Stderr = &errs
			c.Start()
			for end := time.Now().Add(10 * time.Second); !exists(s.home+"/"+tool.ID+".alone") && time.Now().Before(end); {
				time.Sleep(20 * time.Millisecond)
			}
			time.Sleep(200 * time.Millisecond)
			c.Process.Signal(syscall.SIGTERM)
			c.Wait()
			has(t, errs.String(), tool.Name+" was stopped. Some of it may be done.")
		})
	}
}

// Antigravity stops without a word at the first thing that it may not do. It is told so, and
// goes on without it.
func TestAntigravityStopsWithoutAWord(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("agy", "refuses", "command\nwrite_file")
	got := s.shell([]string{"CLAUDECODE=1"}, "", "tell", "agy", "x")
	if got.code != 0 || !strings.HasPrefix(got.out, "agy did: You may not do that here: write_file") {
		t.Errorf("it ended with %d and said %q; %s", got.code, got.out, got.err)
	}
	runs := strings.Split(read(t, s.home+"/agy.alone"), "\n----\n")
	if len(runs) != 4 {
		t.Fatalf("it ran %d times", len(runs)-1)
	}
	has(t, runs[1], "--conversation\nagy-", "-p\nYou may not do that here: command. Nobody can allow it now. Go on without it")
	lacks(t, runs[1], "--mode", "But you can change")
	has(t, runs[2], "--mode\naccept-edits", "You may not do that here: write_file. Nobody can allow it now. But you can change the files in this folder.")
	if n := len(loadWorkIn(t, s)); n != 1 {
		t.Errorf("%d pieces of work in the log", n)
	}

	// If that does not help either, it says that there is no answer.
	s.set("agy", "refuses", "command\ncommand\ncommand\ncommand")
	got = s.shell(nil, "", "tell", "agy", "--read-only", "x")
	if got.code != 1 {
		t.Error(got)
	}
	has(t, got.err, "Antigravity could not do it. It gave no answer.")
	runs = strings.Split(read(t, s.home+"/agy.alone"), "\n----\n")
	has(t, runs[3], "--mode\naccept-edits\n--settings", `"deny":["write_file(*)"]`, `"command(git diff)"`)
	lacks(t, runs[5], "But you can change")
}

// A key in the environment would be billed by use. It is left out when the user is signed
// in without it, and only then.
func TestKeyIsLeftOut(t *testing.T) {
	t.Parallel()
	for _, tool := range []*Tool{claude, codex} {
		s := place(t)
		key := []string{tool.Key + "=test"}
		if got := s.shell(key, "", "tell", tool.ID, "x"); got.code != 0 {
			t.Error(got)
		}
		lacks(t, read(t, s.home+"/"+tool.ID+".env"), tool.Key)
		s.unset(tool.ID, "env")
		s.set(tool.ID, "signedout", "1")
		if got := s.shell(key, "", "tell", tool.ID, "x"); got.code != 0 {
			t.Error(got)
		}
		has(t, read(t, s.home+"/"+tool.ID+".env"), tool.Key+"\n")
	}
}

// A tool that the user keeps for themselves gets it once they have said so. What it was
// given it also goes on with.
func TestTellAToolThatIsKept(t *testing.T) {
	t.Parallel()
	s := place(t)
	write(t, s.home+"/.agentglide/settings.json", `{"spared":["codex"]}`)
	if got := s.shell(asking(claude), "", "tell", "codex", "--asked", "x"); got.code != 0 {
		t.Error(got)
	}
	if got := s.shell(asking(claude), "", "reply", "1", "y"); got.code != 0 {
		t.Error(got)
	}
	s.unset("codex", "alone")
	if got := s.shell(nil, "", "tell", "codex", "x"); got.code != 0 { // the user themselves
		t.Error(got)
	}
}

// Inside agentglide the other tool opens in the same tab, also without auto mode. The
// answer comes into the same turn, and the conversation goes on.
func TestTellInATab(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.set("codex-helper", "slow", "1")
	s.send("tell codex --model=sol check the login code\r")
	s.see("Codex: check the login code 0:0")
	args := s.call("codex-helper", 0)
	has(t, args, "-m\ngpt-6.2-sol", "You do one part of the work of Claude Code", "check the login code", "stop there and end with your question. Claude Code answers it")
	lacks(t, args, "ask_lead", "Nobody can allow you", "read-only")
	has(t, read(t, s.home+"/claude.tools"), `"name":"tell"`, `"name":"reply"`, "Only when the user asks for one of them by name")
	lacks(t, read(t, s.home+"/claude.tools"), "share_work")
	s.send(menuKey)
	s.see(inMenu, "┃ helps Claude Code    ┃", "Working for Claude Code", "●  check the login code   Codex, GPT-6.2-Sol")
	s.send("\x1b")
	s.gone(inMenu)
	s.says("codex-helper", "It is fine. Shall I also look at the logout?")
	s.unset("codex-helper", "slow")
	s.see("claude did: tell codex")
	has(t, s.told("claude"), "It is fine. Shall I also look at the logout?\n\n(To go on with it: reply with the number 1.)")
	lacks(t, s.told("claude"), "has done")
	s.gone("Codex: check")
	if !strings.Contains(read(t, s.home+"/.agentglide/told/1.json"), `"talk":"codex-helper-`) {
		t.Error("the conversation is not known")
	}

	// It goes on in the same conversation, after it was closed.
	s.set("codex-helper", "slow", "1")
	s.send("reply 1 yes, that too\r")
	s.see("Codex: yes, that too 0:0")
	has(t, s.call("codex-helper", 1), "resume\ncodex-helper-", "\nyes, that too", "-m\ngpt-6.2-sol")
	// The user looks at it, and stays when it is done.
	s.jump()
	s.see("codex-helper READY")
	s.unset("codex-helper", "slow")
	s.see("codex-helper did: yes, that too")
	s.until("the answer has not come back", func(string) bool { return strings.Contains(s.told("claude"), "codex-helper did: yes, that too") })
	s.unset("claude", "told")

	// What comes next they see there, in the same conversation.
	s.jump()
	s.see("claude did: reply 1 yes, that too")
	s.send("reply 1 and the last one\r")
	s.until("the third answer has not come back", func(string) bool { return strings.Contains(s.told("claude"), "codex-helper did: and the last one") })

	s.menu("Summary")
	s.see("yes, that too", "and the last one")
	s.pick("and the last one")
	s.see("For         Claude Code", "Tool        Codex, GPT-6.2-Sol")
	s.hasnt("auto mode has shared")
	if exists(s.home + "/codex.args") {
		t.Error("the user's own Codex was opened")
	}
}

// Codex and Antigravity can do the same. Codex learns of it at the start, and Antigravity,
// which takes no tools from agentglide, by a note about the command.
func TestTellFromTheOthers(t *testing.T) {
	t.Parallel()
	for _, p := range []struct {
		from, to *Tool
		again    string
	}{
		{codex, antigravity, "(To go on with it: reply with the number 1.)"},
		{antigravity, claude, "To go on with it: agentglide reply 1 \"<text>\""},
	} {
		t.Run(p.from.ID, func(t *testing.T) {
			t.Parallel()
			s := opens(place(t), greeted, p.from.ID)
			s.says(p.to.ID+"-helper", "All is well.")
			s.send("tell " + p.to.ID + " --read-only look at it\r")
			s.see(p.from.ID + " did: tell " + p.to.ID)
			has(t, s.told(p.from.ID), "All is well.", p.again)
			has(t, s.call(p.to.ID+"-helper", 0), "You do one part of the work of "+p.from.Name, "look at it", "Don't change any file. At the end say what you have found.",
				map[*Tool]string{antigravity: `"write_file(*)"`, claude: "--permission-mode\ndontAsk"}[p.to])
			if p.from == antigravity {
				args := s.call("agy", 0)
				has(t, args, "agentglide' tell)", "agentglide' reply)")
				about := read(t, regexp.MustCompile(`(?m)^/.*/about-\S+$`).FindString(args)+"/AGENTS.md")
				has(t, about, "agentglide' tell codex \"<the whole task>\"", "Only when the user asks for another AI coding tool by name")
				lacks(t, about, "Auto mode")
			}
		})
	}
}

// In auto mode the tool can be busy with a part of the work. What the user has asked for
// waits until that is done. Nobody else gets it, also not when the limit ends.
func TestTellWaitsAndEnds(t *testing.T) {
	t.Parallel()
	s := shares(t, "claude")
	s.set("codex-helper", "slow", "1")
	s.send("give away tests normal small cart tests: make y.txt\r")
	s.see("claude did: give away", "Codex: cart tests")
	s.send("tell codex look at the cart\r")
	time.Sleep(time.Second)
	s.opened("codex-helper", 1)
	s.unset("codex-helper", "slow")
	s.see("claude did: tell codex look at the cart")
	has(t, s.told("claude"), "codex-helper did: You do one part")
	s.opened("codex-helper", 2)
	has(t, s.call("codex-helper", 1), "look at the cart", "stop there and end with your question")

	s.set("codex-helper", "slow", "1")
	s.send("tell codex look once more\r")
	s.see("Codex: look once more")
	s.set("codex", "used", "100")
	s.set("codex", "reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
	s.unset("codex-helper", "slow")
	s.until("it does not hear of the limit", func(string) bool {
		return strings.Contains(s.told("claude"), "Codex has reached its limit and goes on ")
	})
	has(t, s.told("claude"), "Some of it may be done.", "Antigravity has 100% left. Ask the user before you give it to another tool.", "reply with the number 2")
	if exists(s.home + "/agy-helper.args") {
		t.Error("another tool has got it")
	}
	s.unset("claude", "told")
	s.send("tell codex and again\r")
	s.until("it was started at the limit", func(string) bool { return strings.Contains(s.told("claude"), "Nothing was started.") })
}

// The user can end it, and the tool can be broken.
func TestTellThatIsEnded(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.set("codex-helper", "slow", "1")
	s.send("tell codex look at it\r")
	s.see("Codex: look at it")
	s.jump()
	s.see("codex-helper READY")
	s.send("\x1b")
	s.see("codex-helper STOPPED")
	s.unset("codex-helper", "slow")
	s.until("it does not hear that it was stopped", func(string) bool {
		return strings.Contains(s.told("claude"), "The user has stopped Codex in the middle of “look at it”. Some of it may be done. Ask them before you go on with it.")
	})
	s.jump()
	s.see("claude did: tell codex look at it")

	s.set("agy-helper", "closes", "1")
	s.send("tell agy look at it\r")
	s.until("it does not hear that it closed", func(string) bool {
		return strings.Contains(s.told("claude"), "Antigravity closed right away. It may need an update: curl")
	})
	s.opened("agy-helper", 1)
	s.gone("Antigravity is") // the line at the bottom
	s.hasnt("needs you")
}

// A conversation from another folder goes on there, without a window.
func TestReplyFromAnotherFolder(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.shell(nil, "", "tell", "codex", "x")
	other, _ := filepath.EvalSymlinks(t.TempDir())
	was := s.dir
	s.dir = other
	opens(s, greeted, "claude")
	s.send("reply 1 yes\r")
	s.see("claude did: reply 1 yes")
	has(t, s.told("claude"), "codex did: yes", "reply with the number 1")
	if exists(s.home + "/codex-helper.args") {
		t.Error("it was opened in the wrong folder")
	}
	has(t, read(t, s.home+"/.agentglide/told/1.json"), `"folder":"`+was+`"`)
}

// The tools learn of the command when the user wants it. Files of others stay as they are.
func TestConnect(t *testing.T) {
	t.Parallel()
	s := place(t)
	mine, all := s.home+"/.claude/skills/agentglide/SKILL.md", s.home+"/.agents/skills/agentglide/SKILL.md"
	got := s.shell(nil, "", "connect")
	if got.code != 0 {
		t.Error(got)
	}
	has(t, got.out, "let Codex check the login code", "~/.claude/skills/agentglide/SKILL.md", "~/.agents/skills/agentglide/SKILL.md", "agentglide disconnect")
	for _, f := range []string{mine, all} {
		text := read(t, f)
		has(t, text, "---\nname: agentglide\ndescription: ", "agentglide tell codex", "agentglide reply <number>")
		if about := strings.Split(text, "\n")[2]; len(about) > 1024 {
			t.Errorf("the description has %d characters", len(about))
		}
	}
	write(t, s.home+"/.claude/skills/agentglide/notes.md", "mine")
	if got = s.shell(nil, "", "disconnect"); got.code != 0 || exists(mine) || exists(all) || exists(filepath.Dir(all)) {
		t.Error("something is left", got)
	}
	if !exists(s.home + "/.claude/skills/agentglide/notes.md") {
		t.Error("the user's own file is gone")
	}
	write(t, all, "something else")
	for _, verb := range []string{"connect", "disconnect"} {
		if got = s.shell(nil, "", verb); got.code != 1 || read(t, all) != "something else" || exists(mine) {
			t.Error("the file of somebody else was changed", got)
		}
		has(t, got.err, "~/.agents/skills/agentglide/SKILL.md is there already")
	}
	os.Remove(all)
	npx := s.home + "/.npm/_npx/1/node_modules/.bin"
	write(t, npx+"/agentglide", "#!/bin/sh\n")
	os.Chmod(npx+"/agentglide", 0o755)
	for _, path := range []string{"/usr/bin:/bin", npx + ":/usr/bin:/bin"} { // not there, or only for this run
		c := s.command(nil, "", "connect")
		c.Env = append(c.Env, "PATH="+path)
		out, err := c.CombinedOutput()
		if err == nil || exists(mine) {
			t.Errorf("the tools were told of a command that they cannot find, with PATH=%s", path)
		}
		has(t, string(out), "npm install -g agentglide")
	}
}

// What the real tools print. These are answers of theirs, shortened.
func TestHearing(t *testing.T) {
	for _, p := range []struct {
		tool *Tool
		out  string
		want heard
	}{
		{claude, `{"type":"result","subtype":"success","is_error":false,"result":"Done.\n","session_id":"a1","permission_denials":[{"tool_name":"Bash"}]}`, heard{said: "Done.", id: "a1"}},
		{claude, `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your session limit · resets 3pm","session_id":"a1"}`, heard{why: "You've hit your session limit · resets 3pm", id: "a1"}},
		{claude, `[{"type":"system","session_id":"a1"},{"type":"assistant"},{"type":"result","is_error":false,"result":"Done.","session_id":"a1"}]`, heard{said: "Done.", id: "a1"}},
		{claude, ``, heard{}},
		{codex, "{\"type\":\"thread.started\",\"thread_id\":\"b2\"}\n{\"type\":\"error\",\"message\":\"Reconnecting... 1/5\"}\n" +
			"{\"type\":\"item.completed\",\"item\":{\"id\":\"item_0\",\"type\":\"agent_message\",\"text\":\"I look.\"}}\n{\"type\":\"item.completed\",\"item\":{\"type\":\"command_execution\",\"command\":\"ls\"}}\n" +
			"{\"type\":\"item.completed\",\"item\":{\"id\":\"item_2\",\"type\":\"agent_message\",\"text\":\"Done.\"}}\n{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":1}}\n", heard{said: "Done.", id: "b2"}},
		{codex, "{\"type\":\"thread.started\",\"thread_id\":\"b2\"}\n{\"type\":\"turn.failed\",\"error\":{\"message\":\"You’ve hit your usage limit.\"}}\n", heard{why: "You’ve hit your usage limit.", id: "b2"}},
		{antigravity, `{"conversation_id":"c3","status":"SUCCESS","response":"Done.\n","num_turns":1}`, heard{said: "Done.", id: "c3"}},
		{antigravity, `{"conversation_id":"c3","status":"SUCCESS","response":"","denied_actions":[{"action":"command","display_name":"Bash"},{"action":"command","display_name":"Bash"}]}`, heard{id: "c3", refused: []string{"command"}}},
		{antigravity, `{"conversation_id":"c3","status":"ERROR","response":"","error":"no quota"}`, heard{id: "c3", why: "no quota"}},
	} {
		if got := p.tool.Heard([]byte(p.out)); fmt.Sprint(got) != fmt.Sprint(p.want) {
			t.Errorf("%s: %+v, want %+v", p.tool.Name, got, p.want)
		}
	}
}

// People say a part of the name of a model, and sometimes how hard it should think.
func TestNamedModels(t *testing.T) {
	o := offer{Models: []model{{ID: "opus", Full: "claude-opus-5-6", Name: "Opus 5.6"}, {ID: "claude-opus-5-5", Name: "Opus 5.5"}, {ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol"}, {ID: "gemini-4-neon", Name: "Gemini 4 Neon", Levels: efforts[2:5]}}}
	for name, want := range map[string]string{"opus": "opus ", "Opus 5.5": "claude-opus-5-5 ", "claude-opus-5-6": "opus ", "sol": "gpt-6.2-sol ", "neon": "gemini-4-neon ", "neon low": "gemini-4-neon low",
		"gemini-4-neon-high": "gemini-4-neon high", "GPT 6.2 Sol": "gpt-6.2-sol ", "": " ", "o": " ", "haiku": " ", "low": " "} {
		if m, effort, _ := o.named(name); m.ID+" "+effort != want {
			t.Errorf("%q is %q, want %q", name, m.ID+" "+effort, want)
		}
	}
}
