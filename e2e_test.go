package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// screen is modelbaton running in a terminal, with fake tools and a home of its
// own.
type screen struct {
	t         *testing.T
	cmd       *exec.Cmd
	pty       *os.File
	home, dir string
	mu        sync.Mutex
	buf       string
	at        int
}

func place(t *testing.T) *screen {
	t.Helper()
	s := &screen{t: t, dir: repo(t)}
	s.home, _ = filepath.EvalSymlinks(t.TempDir())
	os.Mkdir(s.home+"/bin", 0o755)
	me, _ := os.Executable()
	for _, name := range []string{app, "claude", "agy", "codex"} {
		if err := os.Link(me, s.home+"/bin/"+name); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func (s *screen) env() []string {
	return append(os.Environ(), "PATH="+s.home+"/bin:"+os.Getenv("PATH"), "HOME="+s.home, "TERM=xterm-256color",
		"MODELBATON_HOME=", "MODELBATON_RUN=", "MODELBATON_KEY=", "CLAUDE_CONFIG_DIR=", "CODEX_HOME="+s.home+"/codex-home", "NO_COLOR=", "TZ=UTC",
		"GORACE=atexit_sleep_ms=0") // or every process takes a second to end
}

func (s *screen) set(tool, what, text string) {
	write(s.t, s.home+"/"+tool+"."+what, text)
}

func (s *screen) start(env []string, args ...string) *screen {
	s.t.Helper()
	c := exec.Command(s.home+"/bin/"+app, args...)
	c.Dir, c.Env = s.dir, append(s.env(), env...)
	f, err := pty.StartWithSize(c, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		s.t.Fatal(err)
	}
	s.cmd, s.pty = c, f
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := f.Read(b)
			s.mu.Lock()
			s.buf += string(b[:n])
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	s.t.Cleanup(func() {
		c.Process.Signal(syscall.SIGTERM)
		time.AfterFunc(9*time.Second, func() { c.Process.Kill() })
		c.Wait()
		f.Close()
	})
	return s
}

// wait waits for text to be drawn after what was last waited for.
func (s *screen) wait(want string) {
	s.t.Helper()
	if os.Getenv("WAITS") != "" {
		defer func(from time.Time) { s.t.Logf("%5.2fs %q", time.Since(from).Seconds(), want) }(time.Now())
	}
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		s.mu.Lock()
		i := strings.Index(s.buf[s.at:], want)
		if i >= 0 {
			s.at += i + len(want)
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.t.Fatalf("never saw %q; since the last match:\n%s", want, sgr.ReplaceAllString(s.buf[s.at:], ""))
}

func (s *screen) send(keys string) { s.pty.WriteString(keys) }

var cursorLine = regexp.MustCompile(`❯ ● ([^│]*?)  `)

// pick moves the cursor of the menu to an item and chooses it.
func (s *screen) pick(label string) {
	s.t.Helper()
	time.Sleep(450 * time.Millisecond) // modelbaton may just have moved the cursor
	for range 8 {
		s.mu.Lock()
		at := cursorLine.FindAllStringSubmatch(sgr.ReplaceAllString(s.buf, ""), -1)
		s.mu.Unlock()
		if len(at) > 0 && at[len(at)-1][1] == label {
			s.send("\r")
			return
		}
		s.send("j")
		time.Sleep(120 * time.Millisecond)
	}
	s.t.Fatalf("cannot choose %q", label)
}

// call is what the tool was given the nth time it was opened.
func (s *screen) call(tool string, n int) string {
	s.t.Helper()
	calls := strings.Split(read(s.t, s.home+"/"+tool+".args"), "\n----\n")
	if len(calls) <= n {
		s.t.Fatalf("%s was opened only %d times", tool, len(calls)-1)
	}
	return calls[n]
}

func (s *screen) exit(code int) {
	s.t.Helper()
	s.cmd.Wait()
	if got := s.cmd.ProcessState.ExitCode(); got != code {
		s.t.Errorf("exit code %d, want %d", got, code)
	}
	if left, _ := filepath.Glob(s.home + "/.modelbaton/runs/*"); len(left) != 0 {
		s.t.Errorf("run folder left behind: %v", left)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const settled = 700 * time.Millisecond // a menu that opens by itself ignores keys at first

func TestLimitThenReviewOnReturn(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("claude", "used", "95")
	s.start(nil, "claude")
	s.wait("ctrl+] to hand off")
	s.send("build the importer\r")
	s.wait("claude did: build the importer")
	s.set("claude", "used", "100")
	s.set("claude", "reset", strconv.FormatInt(time.Now().Add(4*time.Second).Unix(), 10))
	s.send("now add tests\r")
	s.wait("Claude Code has reached its limit. It is back at")
	s.wait("Continue in Antigravity")
	s.send("wait") // typed into Claude Code when the menu opened
	time.Sleep(50 * time.Millisecond)
	s.send("\x1d") // asked for the menu that has just opened by itself
	time.Sleep(settled)
	s.pick("Continue in Antigravity")
	s.wait("Claude Code → Antigravity")
	s.wait("agy READY")
	s.wait("agy did: the handoff")
	has(t, s.call("agy", 0), "--no-server", "--prompt-interactive", "Original request\nbuild the importer", "- now add tests",
		"Claude Code's last message\nclaude did: build the importer", "Last commit: ")
	s.send("make extra.txt\r")
	s.wait("agy did: make extra.txt")
	s.set("claude", "used", "0")
	s.wait("Claude Code is available again")
	s.send("\x1b[93;5u")
	s.wait("Return to Claude Code")
	s.send("r")
	s.wait("[x]")
	s.pick("Return to Claude Code")
	s.wait("Antigravity → Claude Code")
	s.wait("claude did: the handoff")
	back := s.call("claude", 1)
	has(t, back, "--resume\nclaude-", "agy did: make extra.txt", "- make extra.txt", "extra.txt |", "Review that work before anything else")
	lacks(t, back, "build the importer")
	diff := regexp.MustCompile("`(git diff [0-9a-f]+ [0-9a-f]+)`").FindStringSubmatch(back)
	if diff == nil {
		t.Fatal("no diff command in the review request")
	}
	out, _ := exec.Command("sh", "-c", "cd '"+s.dir+"' && "+diff[1]).Output()
	has(t, string(out), "+by agy")
	s.send("quit\r")
	s.wait("To carry on later")
	s.exit(7)
}

func TestThreeToolsInARow(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "agy")
	s.wait("agy READY")
	s.send("plan the parser\r")
	s.wait("agy did: plan the parser")
	s.send("\x1d")
	s.wait("You are in Antigravity")
	s.wait("Continue in Claude Code")
	s.pick("Continue in Claude Code")
	s.wait("claude did: the handoff")
	s.send("make parser.txt\r")
	s.wait("claude did: make parser.txt")
	s.send("\x1d")
	s.wait("Continue in Codex")
	s.pick("Continue in Codex")
	s.wait("Claude Code → Codex")
	s.wait("codex did: the handoff")
	third := s.call("codex", 0)
	has(t, third, "--no-daemon", "from Antigravity, then Claude Code", "Original request\nplan the parser\n", "- make parser.txt",
		"Claude Code's last message\nclaude did: make parser.txt", "- agy did: plan the parser")
	if strings.Count(third, briefMark) != 1 {
		t.Error("an earlier handoff was handed on")
	}
	// Codex runs out: it says so in its session file only.
	s.set("codex", "used", "100")
	s.wait("GPT-X high" + app)
	s.wait("ctrl+] to hand off")
	s.send("and the docs\r")
	s.wait("Codex has reached its limit")
	time.Sleep(settled)
	s.wait("Return to")
	s.pick("Return to Claude Code")
	s.wait("claude did: the handoff")
	back := s.call("claude", 1)
	has(t, back, "Codex worked in this folder while you were away", "- and the docs")
	lacks(t, back, "plan the parser", "make parser.txt")
	s.send("\x1d")
	s.wait("Return to Antigravity")
	s.pick("Return to Antigravity")
	s.wait("agy did: the handoff")
	has(t, s.call("agy", 1), "--conversation\nagy-", "Claude Code, then Codex, then Claude Code worked in this folder", "- make parser.txt", "- and the docs", "parser.txt |")
}

func TestHomeContinuesACutOffSession(t *testing.T) {
	t.Parallel()
	s := place(t)
	stamp := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	write(t, s.home+"/.claude/projects/"+notAlnum.ReplaceAllString(s.dir, "-")+"/old1.jsonl",
		`{"type":"user","timestamp":"`+stamp+`","message":{"content":"port it to Go"}}
{"type":"assistant","timestamp":"`+stamp+`","message":{"content":[{"type":"text","text":"Half is ported."}]}}
{"type":"user","timestamp":"`+stamp+`","message":{"content":"go on"}}
{"type":"assistant","timestamp":"`+stamp+`","isApiErrorMessage":true,"error":"rate_limit","message":{"content":[{"type":"text","text":"limit"}]}}
`)
	s.set("claude", "used", "100")
	s.start(nil)
	s.wait("Continue “port it to Go”")
	s.wait("stopped at its limit")
	s.wait("used up · back")
	s.pick("Continue “port it to Go”")
	s.wait("opens the same session again")
	s.send("\x1b") // back, and in again
	s.wait("New session in Codex")
	s.pick("Continue “port it to Go”")
	s.wait("gets a handoff from Claude Code")
	s.wait("ready")
	s.send("p")
	s.wait("What Antigravity will get")
	s.wait("Half is ported.")
	s.send("\x1b")
	s.wait("read the handoff")
	s.pick("Antigravity")
	s.wait("agy did: the handoff")
	has(t, s.call("agy", 0), "Original request\nport it to Go", "Half is ported.", "- go on")
	s.send("\x1d")
	s.wait("Return to Claude Code")
}

func TestStayAndTypeOn(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.wait("claude READY")
	s.send("\x1d")
	s.wait("Switching stops what Claude Code is doing")
	s.send(pasteStart + "1\r1\r" + pasteEnd) // pasted text is not a choice
	s.send("\x1b")
	s.wait("\x1b[?1049l")
	s.send("still here\r")
	s.wait("claude did: still here")
	big := strings.Repeat("x", 3000)
	s.send("\x1a" + big + "\r") // ctrl+z in the middle of other input goes on
	s.wait("claude did: ")
	s.send("quit\r")
	s.exit(7)
	if exists(s.home + "/agy.args") {
		t.Error("another tool was opened")
	}
}

func TestSwitchCommandOtherKeyAndSignal(t *testing.T) {
	t.Parallel()
	s := place(t).start([]string{"MODELBATON_KEY=ctrl-g"}, "agy", "--", "--resume", "mine")
	s.wait("ctrl+g")
	has(t, s.call("agy", 0), "--resume\nmine")
	runs, _ := filepath.Glob(s.home + "/.modelbaton/runs/*")
	c := exec.Command(s.home+"/bin/"+app, "switch")
	c.Env = append(s.env(), "MODELBATON_RUN="+runs[0])
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	s.wait("Continue in Claude Code")
	s.send("\x07")
	time.Sleep(200 * time.Millisecond)
	s.send("back\r")
	s.wait("agy did: back")
	s.cmd.Process.Signal(syscall.SIGTERM) // as when the tab is closed
	s.wait("\x1b[?1049l")
	s.wait("agy ENDED BY SIGNAL")
	s.exit(143)
}

func TestSignInComesBeforeTheHandoff(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("codex", "signedout", "1")
	s.start(nil, "claude")
	s.wait("claude READY")
	s.send("make a.txt\r")
	s.wait("claude did: make a.txt")
	s.send("\x1d")
	s.wait("Continue in Codex")
	s.wait("sign in first")
	s.pick("Continue in Codex")
	s.wait("Codex needs you to sign in first")
	s.wait("SIGN IN TO codex")
	if exists(s.home + "/codex.args") {
		t.Fatal("Codex was opened before the sign-in")
	}
	s.send("\x1d") // changed their mind
	s.wait("Where next?")
	s.wait("Return to Claude Code")
	s.pick("Continue in Codex")
	s.wait("SIGN IN TO codex")
	s.send("\r")
	s.wait("codex did: the handoff")
	has(t, s.call("codex", 0), "Claude Code's last message\nclaude did: make a.txt")
}

func TestHandoffThatDoesNotArrive(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("agy", "closes", "1")
	s.start(nil, "claude")
	s.wait("claude READY")
	s.send("make a.txt\r")
	s.wait("claude did: make a.txt")
	s.send("\x1d")
	s.wait("Continue in Antigravity")
	s.pick("Continue in Antigravity")
	s.wait("Antigravity closed before it got the handoff.")
	s.wait("Return to Claude Code")
	os.Remove(s.home + "/agy.closes")
	s.set("agy", "deaf", "1") // now it opens, but does not take the message
	s.pick("Continue in Antigravity")
	s.wait("agy READY")
	run, _ := filepath.Glob(s.home + "/.modelbaton/runs/*")
	write(t, run[0]+"/waiting", "") // as modelbaton does after 20 seconds
	s.send("\x1d")
	s.wait("Send Antigravity the handoff again")
	s.pick("Send Antigravity the handoff again")
	s.wait("agy did: the handoff")
	has(t, read(t, s.home+"/.gemini/antigravity-cli/cache/last_conversations.json"), "agy-")
}

func TestAntigravityAlreadyUsedUp(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("agy", "used", "100")
	s.start(nil, "agy")
	s.wait("until")
	time.Sleep(settled)
	s.send("hello\r")
	s.wait("Antigravity has reached the limit for its Gemini models.")
	s.wait("Continue in")
}

func TestCommandsWithoutATerminal(t *testing.T) {
	t.Parallel()
	s := place(t)
	call := func(args ...string) string {
		c := exec.Command(s.home+"/bin/"+app, args...)
		c.Dir, c.Env = s.dir, s.env()
		out, _ := c.CombinedOutput()
		return string(out)
	}
	has(t, call("brief"), "there is no earlier session for")
	write(t, s.home+"/.claude/projects/"+notAlnum.ReplaceAllString(s.dir, "-")+"/old1.jsonl", claudeLog)
	has(t, call("brief"), "Next: wire argon2", "from Claude Code")
	has(t, call("brief", "claude"), "Next: wire argon2")
	has(t, call("brief", "codex"), "there is no earlier session for")
	has(t, call("gemini"), `there is no tool or command called "gemini"`, "modelbaton from claude")
	has(t, call("switch"), "only inside a tool that modelbaton has opened")
	has(t, call("claude"), "this needs a terminal")
	has(t, call("help"), "ctrl+]")
}
