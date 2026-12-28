package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// screen is agentglide running in a terminal, with fake tools and a home of its
// own. The tests look at what the user sees there.
type screen struct {
	t         *testing.T
	cmd       *exec.Cmd
	pty       *os.File
	home, dir string
	mu        sync.Mutex
	vt        *vt
	done      chan struct{}
}

func place(t *testing.T) *screen {
	t.Helper()
	s := &screen{t: t, dir: repo(t), done: make(chan struct{})}
	s.home, _ = filepath.EvalSymlinks(t.TempDir())
	os.Mkdir(s.home+"/bin", 0o755)
	me, _ := os.Executable()
	for _, name := range []string{app, "claude", "agy", "codex"} {
		if err := os.Link(me, s.home+"/bin/"+name); err != nil {
			t.Fatal(err)
		}
	}
	write(t, s.home+"/.agentglide/settings.json", `{"greeted":true}`)
	return s
}

func (s *screen) env() []string {
	return append(os.Environ(), "PATH="+s.home+"/bin:"+os.Getenv("PATH"), "HOME="+s.home, "TERM=xterm-256color", "COLORTERM=truecolor",
		"AGENTGLIDE_HOME=", "AGENTGLIDE_RUN=", "AGENTGLIDE_KEY=", "CLAUDE_CONFIG_DIR=", "CODEX_HOME="+s.home+"/codex-home", "NO_COLOR=", "TZ=UTC",
		"GORACE=atexit_sleep_ms=0") // or every process takes a second to end
}

func (s *screen) set(tool, what, text string) {
	write(s.t, s.home+"/"+tool+"."+what, text)
}
func (s *screen) unset(tool, what string) { os.Remove(s.home + "/" + tool + "." + what) }

const testCols, testRows = 120, 40

func (s *screen) start(env []string, args ...string) *screen {
	s.t.Helper()
	c := exec.Command(s.home+"/bin/"+app, args...)
	c.Dir, c.Env = s.dir, append(s.env(), env...)
	f, err := pty.StartWithSize(c, &pty.Winsize{Rows: testRows, Cols: testCols})
	if err != nil {
		s.t.Fatal(err)
	}
	s.cmd, s.pty, s.vt = c, f, newVT(testCols, testRows)
	s.vt.write([]byte("$ ls\r\nREADME\r\n$ agentglide\r\n"), nil) // the shell before it
	s.vt.hide()                                                   // keeps what goes up out of view
	go func() {
		defer close(s.done)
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
	s.t.Cleanup(func() {
		c.Process.Signal(syscall.SIGTERM)
		time.AfterFunc(9*time.Second, func() { c.Process.Kill() })
		c.Wait()
		f.Close()
	})
	return s
}

// answer is what a terminal says when it is asked.
func (s *screen) answer(t token) {
	switch {
	case t.kind == '[' && t.id == "c":
		s.pty.WriteString("\x1b[?62;22c")
	case t.kind == '[' && t.id == "n" && t.args == "6":
		s.pty.WriteString("\x1b[" + strconv.Itoa(s.vt.y+1) + ";" + strconv.Itoa(s.vt.x+1) + "R")
	case t.kind == ']' && t.args == "10;?":
		s.pty.WriteString("\x1b]10;rgb:d5d5/d9d9/e0e0\x1b\\")
	case t.kind == ']' && t.args == "11;?":
		s.pty.WriteString("\x1b]11;rgb:1616/1818/1d1d\x1b\\")
	}
}

func (s *screen) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vt.text(s.vt.on)
}

// all is what the shell's screen shows, and what has gone up out of view.
func (s *screen) all() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all strings.Builder
	for _, l := range append(slices.Clone(s.vt.gone), s.vt.grid[mainScreen]...) {
		for _, c := range l {
			all.WriteString(c.text)
		}
		all.WriteString("\n")
	}
	return all.String()
}

func (s *screen) until(what string, ok func(text string) bool) {
	s.t.Helper()
	if os.Getenv("WAITS") != "" {
		defer func(from time.Time) { s.t.Logf("%5.2fs %s", time.Since(from).Seconds(), what) }(time.Now())
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok(s.text()) {
			return
		}
	}
	s.t.Fatalf("%s; this is on the screen:\n%s", what, s.text())
}

// see waits until all of this is on the screen.
func (s *screen) see(want ...string) {
	s.t.Helper()
	for _, w := range want {
		s.until("never saw "+strconv.Quote(w), func(text string) bool { return strings.Contains(text, w) })
	}
}

func (s *screen) gone(bad string) {
	s.t.Helper()
	s.until("still there: "+strconv.Quote(bad), func(text string) bool { return !strings.Contains(text, bad) })
}

func (s *screen) hasnt(bad ...string) { s.t.Helper(); lacks(s.t, s.text(), bad...) }
func (s *screen) send(keys string)    { s.pty.WriteString(keys) }

const menuKey = "\x00"

// chosen is where the cursor of a card is: on a box, on a line, or on words between
// others. A battery can end in the same half block, with its number or its tip after it.
var chosen = regexp.MustCompile(`┃ ● (.+?)\s+┃|▌(?: [├└])?(?: ?[●◷✓✦])?\s*([^\s\d╸].*?)(?:  |│)`)

func (s *screen) at() string {
	if m := chosen.FindStringSubmatch(s.text()); m != nil {
		return m[1] + m[2]
	}
	return ""
}

// to moves the cursor of a card to an answer.
func (s *screen) to(label string) {
	s.t.Helper()
	s.see(label)
	time.Sleep(450 * time.Millisecond) // agentglide may just have moved the cursor
	for range 20 {
		was := s.at()
		if was == label || strings.HasPrefix(was, label+" ") {
			return
		}
		s.send("\t")
		s.until("the cursor stays at "+strconv.Quote(was), func(string) bool { now := s.at(); return now != was && now != "" })
	}
	s.t.Fatalf("cannot choose %q; this is on the screen:\n%s", label, s.text())
}

// pick chooses it.
func (s *screen) pick(label string) {
	s.t.Helper()
	s.to(label)
	s.send("\r")
}

const inMenu = "Auto mode o" // whether it is on or off, only the menu says so

// menu opens the menu and chooses a tool in it.
func (s *screen) menu(tool string) {
	s.t.Helper()
	s.send(menuKey)
	s.see(inMenu)
	s.pick(tool)
}

// auto turns auto mode on or off in the menu.
func (s *screen) auto(on bool) {
	s.t.Helper()
	s.menu("Auto mode")
	s.see("Anything else", pick(on, "●── off", "━━● on"))
	s.pick("Auto mode")
	s.see(pick(on, "━━● on", "●── off"))
	s.send("\x1b")
	s.see(inMenu + pick(on, "n", "ff"))
	s.send("\x1b")
	s.gone(inMenu)
}

func (s *screen) jump() { s.send(menuKey); time.Sleep(80 * time.Millisecond); s.send(menuKey) }

// call is what the tool was given the nth time it was opened.
func (s *screen) call(tool string, n int) string {
	s.t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(s.home + "/" + tool + ".args")
		calls := strings.Split(string(data), "\n----\n")
		if len(calls) > n+1 { // what comes after the last mark is not complete
			return calls[n]
		}
		if time.Now().After(end) {
			s.t.Fatalf("%s was opened only %d times", tool, len(calls)-1)
		}
	}
}

// opened checks how many times the tool was opened: once when it was only paused.
func (s *screen) opened(tool string, want int) {
	s.t.Helper()
	data, _ := os.ReadFile(s.home + "/" + tool + ".args")
	if n := strings.Count(string(data), "\n----\n"); n != want {
		s.t.Errorf("%s was opened %d times, want %d", tool, n, want)
	}
}

// letter is the file that the last message of agentglide's in a text names.
func (s *screen) letter(text string) string {
	s.t.Helper()
	all := letterPath.FindAllString(text, -1)
	if len(all) == 0 {
		s.t.Fatalf("no file is named in %q", text)
	}
	return read(s.t, all[len(all)-1])
}

// session is all that is in the tool's session files.
func (s *screen) session(t *Tool) (all string) {
	pattern := map[*Tool]string{claude: "/.claude/projects/*/*.jsonl", codex: "/codex-home/sessions/*/*/*/*.jsonl",
		antigravity: "/.gemini/antigravity-cli/brain/*/.system_generated/logs/transcript.jsonl"}[t]
	files, _ := filepath.Glob(s.home + pattern)
	for _, f := range files {
		all += read(s.t, f)
	}
	return all
}

func (s *screen) exit(code int) {
	s.t.Helper()
	<-s.done
	s.cmd.Wait()
	if got := s.cmd.ProcessState.ExitCode(); got != code {
		s.t.Errorf("exit code %d, want %d", got, code)
	}
	if left, _ := filepath.Glob(s.home + "/.agentglide/runs/*"); len(left) != 0 {
		s.t.Errorf("run folder left behind: %v", left)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for m, on := range s.vt.modes {
		if on != usual(m) {
			s.t.Errorf("mode %d is left %v", m, on)
		}
	}
	if s.vt.alt() || s.vt.top != 0 || s.vt.end != testRows || s.vt.flags() != 0 || s.vt.pen != (pen{}) {
		s.t.Errorf("the terminal is not as it was: alt %v, lines %d to %d, keys %d, pen %v", s.vt.alt(), s.vt.top, s.vt.end, s.vt.flags(), s.vt.pen)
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

const settled = 750 * time.Millisecond // a card that opens by itself ignores keys at first

func TestLimitThenBack(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("claude", "used", "95")
	s.start(nil, "claude")
	s.see("claude READY", "5% usage left", "ctrl + space menu")
	s.send("build the importer\r")
	s.see("claude did: build the importer")
	s.set("claude", "used", "100")
	s.set("claude", "reset", strconv.FormatInt(time.Now().Add(15*time.Second).Unix(), 10)) // a busy computer needs most of that
	s.send("now add tests\r")
	s.see("Claude Code has reached its limit", "It is back at", "Nothing is lost.", "100% left", "Wait for Claude Code", "goes on by itself")
	time.Sleep(settled)
	s.pick("Continue in Antigravity")
	s.see("agy did: the rest of the work", "agentglide  100% usage left")
	s.hasnt("LOADING", "takes over")
	first := s.call("agy", 0)
	has(t, first, "--no-server", "--prompt-interactive", "Carry on from Claude Code: build the importer")
	has(t, s.letter(first), "## Original request\nbuild the importer", "- now add tests", "Claude Code's last message\nclaude did: build the importer", "Last commit: ", "Do that next step")
	s.send("make extra.txt\r")
	s.see("agy did: make extra.txt")
	s.set("claude", "used", "0")
	s.see("Claude Code is back")
	s.send("\x1b[32;5u")
	s.see("is back", "you are here")
	s.pick("Claude Code")
	s.see("Claude Code is paused", "Its limit has ended. Antigravity has your work.", "it takes over, Antigravity is paused", "it looks for mistakes, you stay here", "Antigravity goes on with your work")
	s.send("p")
	s.see("What it gets", "You are back. Antigravity went on with this", "extra.txt |")
	s.send("\x1b")
	s.pick("Continue my work")
	s.see("claude READY", "claude refused: now add tests", "claude did: the rest of the work", "Antigravity is paused") // the same session
	s.opened("claude", 1)
	back := s.session(claude)
	has(t, back, "You are back. Antigravity went on with this while you were away.")
	has(t, s.letter(back), "agy did: make extra.txt", "- make extra.txt", "extra.txt |")
	lacks(t, s.letter(back), "build the importer")
	diff := regexp.MustCompile("`(git diff [0-9a-f]+ [0-9a-f]+)`").FindStringSubmatch(s.letter(back))
	if diff == nil {
		t.Fatal("no diff command in the message")
	}
	out, _ := exec.Command("sh", "-c", "cd '"+s.dir+"' && "+diff[1]).Output()
	has(t, string(out), "+by agy")
	s.send("quit\r")
	s.see("Claude Code has closed", "Antigravity is still open.", "Antigravity goes on from here", "it is not told what has changed", "your conversations are kept")
	time.Sleep(settled)
	s.pick("Close agentglide")
	s.exit(7)
	has(t, s.text(), "claude ENDED BY YOU\nTo carry on later, in any of your tools: agentglide")
}

// The tool's limits are being read when it refuses to go on. That answer is from
// before and does not say how long it lasts.
func TestLimitsReadTooEarly(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("claude", "used", "95")
	s.set("claude", "hold", "1")
	s.start(nil)
	asked := func(n int) {
		t.Helper()
		s.until("the limits were not read "+strconv.Itoa(n)+" times", func(string) bool {
			b, _ := os.ReadFile(s.home + "/claude.asked")
			return strings.Count(string(b), "x") >= n
		})
	}
	asked(1)
	s.pick("Claude Code")
	s.see("claude READY")
	s.set("claude", "used", "100")
	s.send("build the importer\r")
	s.see("Claude Code has reached its limit")
	s.unset("claude", "hold")
	asked(2)
	time.Sleep(300 * time.Millisecond)
	s.see("It is back at", "Nothing is lost.")
}

// git can be slow, as on a network disk. The tool in front does not wait for it.
func TestSlowGit(t *testing.T) {
	t.Parallel()
	s := place(t)
	real, _ := exec.LookPath("git")
	write(t, s.home+"/bin/git", "#!/bin/sh\nuntil [ -e '"+s.home+"/go' ]; do sleep 0.05; done\nexec '"+real+"' \"$@\"\n")
	os.Chmod(s.home+"/bin/git", 0o755)
	s.start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.menu("Codex")
	s.pick("Check my changes")
	s.see("Looking at what has changed")
	write(t, s.home+"/go", "")
	s.see("Codex is done")
	has(t, s.call("codex", 0), "See them with `git diff ")
}

func TestCheckAndBringTheAnswer(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("add a discount code\r")
	s.see("claude did: add a discount code")
	s.menu("Codex")
	s.pick("Check my changes")
	s.see("Nothing to check yet", "No file in this folder has changed")
	s.send("\x1b")
	s.gone("Nothing to check yet")
	s.send("make cart.py\r")
	s.see("claude did: make cart.py")
	s.set("codex", "slow", "1")
	s.menu("Codex")
	s.pick("Check my changes")
	s.see("Codex is working", "claude did: make cart.py")
	s.hasnt("codex READY", "Asking Codex")
	s.send("go on here\r") // the user stays and works on
	s.see("claude did: go on here")
	asked := s.call("codex", 0)
	has(t, asked, "Check the changes in this folder for mistakes. Don't change any file.", "See them with `git diff ")
	has(t, s.letter(asked), "Original request\nadd a discount code", "- make cart.py")
	lacks(t, s.letter(asked), "Do that next step")
	diff := regexp.MustCompile("`(git diff [0-9a-f]+ [0-9a-f]+)`").FindStringSubmatch(asked)
	out, _ := exec.Command("sh", "-c", "cd '"+s.dir+"' && "+diff[1]).Output()
	has(t, string(out), "+by claude")
	s.unset("codex", "slow")
	s.see("Codex is done", "ctrl + space + space to look")
	s.send("\x1b[32;5u\x1b[32;5:3u\x1b[32;5u") // both presses at once
	s.see("codex did: the check, two mistakes", "GPT-X high", "Claude Code is open", "ctrl + space + space to go back")
	s.hasnt("claude READY", "claude KNOWS", inMenu)
	s.send("is the second one real?\r")
	s.see("codex did: is the second one real?")
	s.menu("Claude Code")
	s.see("Go back to Claude Code", "Claude Code goes on from it", "Claude Code is not told")
	s.pick("Bring Codex's answer")
	s.see("claude did: read the answer", "claude did: go on here", "Codex is open")
	has(t, s.session(claude), "Codex checked the changes in this folder. Its answer is in")
	answer := s.letter(s.session(claude))
	has(t, answer, "- is the second one real?", "codex did: the check, two mistakes", "codex did: is the second one real?")
	s.jump()
	s.see("codex READY")
	s.menu("Claude Code") // it knows the answer already
	s.see("claude READY")
	s.send("make total.py\r")
	s.see("claude did: make total.py")
	s.menu("Codex")
	s.see("Codex is open", "you tell it what to do")
	s.pick("Check my changes") // again, in the same one
	s.see("claude did: make total.py")
	s.until("no second check", func(string) bool { return strings.Count(s.session(codex), "Check the changes in this folder") == 2 })
	s.see("Codex is done")
	s.send("quit\r") // the other one is still open
	s.see("codex READY", "57% usage left"[2:])
	s.hasnt("Claude Code is open")
	s.send("quit\r")
	s.exit(7)
	has(t, s.text(), "codex ENDED BY YOU")
	lacks(t, s.text(), "claude ENDED")
}

// Without git, and asked for in a tool that has not changed anything itself.
func TestCheckWithoutGit(t *testing.T) {
	t.Parallel()
	s := place(t)
	os.RemoveAll(s.dir + "/.git")
	s.start(nil, "claude")
	s.see("claude READY")
	s.send("make shop.py\r")
	s.see("claude did: make shop.py")
	s.menu("Antigravity")
	s.pick("Do another task")
	s.see("agy READY")
	s.send("name the colours\r")
	s.see("agy did: name the colours")
	s.menu("Codex")
	s.pick("Check my changes")
	s.see("Codex is done", "agy did: name the colours")
	asked := s.call("codex", 0)
	has(t, asked, "These files have changed: shop.py.")
	has(t, s.letter(asked), "from the session in Claude Code, then Antigravity", "Original request\nmake shop.py", "name the colours")
}

// The one that was done last is named, and then the other one.
func TestTwoToolsThatAreDone(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("make shop.py\r")
	s.see("claude did: make shop.py")
	s.set("claude", "slow", "1")
	s.send("add a cart\r")
	s.menu("Antigravity")
	s.pick("Do another task")
	s.see("agy READY", "Claude Code is working")
	s.set("codex", "slow", "1")
	s.menu("Codex")
	s.pick("Check my changes")
	s.call("codex", 0)
	s.unset("claude", "slow")
	s.see("Claude Code is done")
	s.unset("codex", "slow")
	s.see("Codex is done", "agy READY")
	s.jump()
	s.see("codex did: the check", "Claude Code is done")
	s.jump()
	s.see("claude did: add a cart", "ctrl + space + space to go back")
}

// A third tool knows the work in both of the others, whichever is in front.
func TestThirdToolForATask(t *testing.T) {
	t.Parallel()
	for _, said := range []string{"", "draw the shoes"} {
		s := place(t).start(nil, "claude")
		s.see("claude READY")
		s.send("make shop.py\r")
		s.see("claude did: make shop.py")
		s.menu("Antigravity")
		s.pick("Do another task")
		s.see("agy READY")
		if said != "" {
			s.send(said + "\r")
			s.see("agy did: " + said)
		}
		s.menu("Codex")
		s.see("What should Codex do?")
		if said == "" {
			s.hasnt("Continue my work")
		}
		s.pick("Do another task")
		s.see("codex READY")
		note := s.call("codex", 0)
		has(t, note, "next to Claude Code"+pick(said == "", ", in", " and Antigravity, in"), "on “make shop.py”")
		has(t, s.letter(note), "Original request\nmake shop.py", said)
	}
}

func TestTaskThatNeedsTheUser(t *testing.T) {
	t.Parallel()
	s := place(t)
	write(t, s.dir+"/CLAUDE.md", "Prices are in cents.\n")
	s.set("agy", "asks", "1")
	s.start(nil, "claude")
	for _, c := range "add a discount code" { // typed before anything is there
		s.send(string(c))
		time.Sleep(8 * time.Millisecond)
	}
	s.see("claude READY")
	time.Sleep(200 * time.Millisecond)
	s.send("\r")
	s.see("claude did: add a discount code\n")
	s.menu("Antigravity")
	s.pick("Do another task")
	s.see("agy READY", "Claude Code is open", "ctrl + space + space to go back")
	args := s.call("agy", 0)
	lacks(t, args, "--prompt-interactive")
	about := regexp.MustCompile(`--add-dir\n(\S+/about-\S+)`).FindStringSubmatch(args)
	if about == nil {
		t.Fatal("it was not told about the work")
	}
	note := read(t, about[1]+"/AGENTS.md")
	has(t, note, "Prices are in cents.", "next to Claude Code", "on “add a discount code”")
	has(t, s.letter(note), "Original request\nadd a discount code")
	s.send("calm the settings page\r")
	s.see("agy ASKS: may I?")
	s.jump()
	s.see("Antigravity needs you", "ctrl + space + space to answer", "claude did: add a discount code")
	s.hasnt("agy ASKS")
	s.send(menuKey)
	s.see("needs you")
	s.send(menuKey)                                                                                          // the second press answers it from the menu
	s.see("Antigravity asks  calm the settings page", "agy ASKS: may I?", "claude did: add a discount code") // over the tool that they are in
	s.send("\x1b")                                                                                           // later
	s.gone("agy ASKS")
	s.see("Antigravity needs you")
	s.send("\x1b[<0;60;40M\x1b[<0;60;40m") // the mouse on the line at the bottom
	s.see("Antigravity asks", "agy ASKS: may I?")
	s.send("y")
	s.see("agy did: calm the settings page")
	s.gone("Antigravity asks")
	s.see("claude did: add a discount code", "Antigravity is done")
	s.jump()
	s.see("agy READY", "agy did: calm the settings page")
	s.menu("Claude Code")
	s.pick("Bring Antigravity's answer")
	s.see("claude did: read the answer")
	has(t, s.session(claude), "Antigravity did a task in this folder: calm the settings page")
}

// A message waits as long as a tool asks something: enter would answer that. A tool
// that does not report its state could be asking, so there the user sends it.
func TestMessageForAToolThatAsks(t *testing.T) {
	t.Parallel()
	for _, mute := range []bool{false, true} {
		t.Run(map[bool]string{false: "it reports", true: "it does not"}[mute], func(t *testing.T) {
			t.Parallel()
			s := place(t)
			if mute {
				s.set("claude", "mute", "1")
			}
			s.start(nil, "claude")
			s.see("claude READY")
			s.send("make a.txt\r")
			s.see("claude did: make a.txt")
			s.menu("Codex")
			s.pick("Check my changes")
			s.until("no check", func(string) bool { return strings.Contains(s.session(codex), "codex did: the check") })
			s.set("claude", "asks", "1")
			s.send("clean up\r")
			s.see("claude ASKS: may I?")
			time.Sleep(300 * time.Millisecond)
			s.jump()
			s.see("codex did: the check")
			s.menu("Claude Code")
			s.pick("Bring Codex's answer")
			s.see("claude ASKS: may I?")
			if mute {
				s.see("press enter to send the message")
			}
			time.Sleep(1200 * time.Millisecond)
			if b, _ := os.ReadFile(s.home + "/claude.answers"); strings.Contains(string(b), `\r`) || !mute && len(b) > 0 {
				t.Fatalf("the question got %s", b)
			}
			s.send("y")
			s.see("claude did: clean up")
			if !mute {
				s.see("claude did: read the answer")
			}
		})
	}
}

// Text that the user has typed and not sent stays theirs.
func TestTextThatIsNotSent(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.menu("Codex")
	s.pick("Check my changes")
	s.see("Codex is done")
	s.send("also translate the footer")
	time.Sleep(50 * time.Millisecond)
	s.send("\x1b[13;2u") // shift + enter
	s.jump()
	s.see("codex did: the check")
	s.menu("Claude Code")
	s.pick("Bring Codex's answer")
	s.see("press enter to send the message")
	time.Sleep(600 * time.Millisecond)
	if strings.Contains(s.session(claude), "translate") {
		t.Fatal("it was sent")
	}
	s.send("\r")
	s.gone("press enter")
	s.until("it was not sent", func(string) bool { return strings.Contains(s.session(claude), "translate") })
	s.see("Codex is open")
	s.send("not finished")
	time.Sleep(50 * time.Millisecond)
	s.menu("Antigravity")
	s.pick("Continue my work")
	s.see("agy did: the rest of the work")
	has(t, s.letter(s.call("agy", 0)), "Original request\nmake a.txt", "- also translate the footer")
	s.menu("Claude Code") // it is still there after a pause
	s.pick("Just go there")
	s.see("claude did: ", "agentglide  paused")
	s.send(" yet\r")
	s.see("claude did: not finished yet", "usage left")
}

// A tool that is busy does not read what is typed. agentglide goes on, and closes.
func TestToolThatDoesNotRead(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	for _, name := range []string{"Codex", "Antigravity"} {
		s.menu(name)
		s.pick("Check my changes")
		s.see(name + " is done")
		s.jump()
		s.see("did: the check")
		s.jump()
		s.see("claude did: make a.txt")
	}
	s.set("claude", "slow", "stuck")
	s.send("think\r")
	time.Sleep(300 * time.Millisecond)
	go s.send(strings.Repeat("\x1b[<64;10;10M", 2000) + pasteStart + strings.Repeat("a long line\r", 30000) + pasteEnd)
	time.Sleep(600 * time.Millisecond)
	for _, name := range []string{"Codex", "Antigravity"} { // both have an answer for it
		s.menu(name)
		s.pick("Go there")
		s.see("did: the check")
		s.menu("Claude Code")
		s.pick("Bring " + name + "'s answer")
		s.see("claude did: make a.txt")
	}
	s.cmd.Process.Signal(syscall.SIGHUP)
	s.exit(143)
}

// A tool can close while a card still offers it, and ctrl + c is only for the tool
// that the user saw.
func TestToolThatHasClosed(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.menu("Codex")
	s.pick("Do another task")
	s.see("codex READY")
	for range 4 { // two are enough to close it
		s.send("\x03")
		time.Sleep(100 * time.Millisecond)
	}
	s.see("claude did: make a.txt", "100% usage left")
	time.Sleep(time.Second)
	s.menu("Codex")
	s.pick("Check my changes")
	s.see("Codex is done")
	s.jump()
	s.see("codex did: the check")
	s.menu("Claude Code")
	s.see("Go back to Claude Code")
	files, _ := filepath.Glob(s.home + "/.claude/projects/*/claude-*.jsonl")
	pid, _ := strconv.Atoi(strings.TrimSuffix(files[0][strings.LastIndex(files[0], "-")+1:], ".jsonl"))
	syscall.Kill(pid, syscall.SIGTERM)
	s.see("Claude Code has closed")
	s.pick("Just go back")
	s.see("codex did: the check", "ctrl + space menu")
	s.send("still here\r")
	s.see("codex did: still here")
}

// Whoever hands work on keeps the session: it stops what it does and stays open. So a
// wrong choice in the menu costs nothing.
func TestPauseAndGoBack(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.set("claude", "slow", "1")
	s.send("make b.txt\r")
	time.Sleep(300 * time.Millisecond)
	s.set("codex", "slow", "1")
	s.menu("Codex")
	s.see("it takes over, Claude Code is paused", "something new, Claude Code goes on")
	s.pick("Continue my work")
	s.see("codex READY", "Claude Code is paused", "ctrl + space + space to go back")
	if pressed := read(t, s.home+"/claude.pressed"); pressed != "\"\\x1b\"\n" {
		t.Errorf("Claude Code got %s", pressed)
	}
	letter := s.letter(s.call("codex", 0))
	has(t, letter, "Original request\nmake a.txt", "- make b.txt")
	lacks(t, letter, "interrupted")
	s.unset("claude", "slow")
	s.jump()
	s.see("Claude Code is paused", "Codex has your work.")
	s.send("\x1b") // not yet
	s.see("codex READY")
	s.gone("Codex has your work.")
	s.jump()
	s.pick("Continue my work")
	s.see("claude did: make a.txt", "claude STOPPED: make b.txt", "claude did: Go on.", "Codex is paused")
	has(t, read(t, s.home+"/codex.pressed"), `"\x1b"`)
	s.unset("codex", "slow")
	s.send("make c.txt\r")
	s.see("claude did: make c.txt", "Codex is paused")
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("codex STOPPED", "codex did: the rest of the work", "Claude Code is paused")
	has(t, s.session(codex), "You are back. Claude Code went on with this")
	s.opened("claude", 1)
	s.opened("codex", 1)

	// Only looking changes nothing. Who types there goes on in it.
	s.menu("Claude Code")
	s.pick("Just go there")
	s.see("claude did: make c.txt", "agentglide  paused", "Codex is open", "to go back")
	s.jump()
	s.see("codex did: the rest of the work", "Claude Code is paused")
	s.menu("Claude Code")
	s.pick("Just go there")
	s.see("agentglide  paused")
	s.menu("Claude Code")
	s.see("Claude Code is paused", "it takes over, Codex is paused", "Just stay here")
	s.send("\x1b")
	s.see(inMenu)
	s.send("\x1b")
	s.gone(inMenu)
	s.send("make d.txt\r")
	s.see("claude did: make d.txt", "agentglide  100% usage left", "Codex is open")
}

// The other tool was chosen by mistake: the first one goes on where it was.
func TestTheWrongChoice(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("plan it\r")
	s.see("claude did: plan it")
	s.set("claude", "slow", "1")
	s.set("codex", "slow", "1")
	s.send("make a.txt\r")
	time.Sleep(300 * time.Millisecond)
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("codex READY", "Claude Code is paused")
	s.unset("claude", "slow")
	s.jump()
	s.pick("Continue my work")
	s.see("claude STOPPED: make a.txt", "claude did: Go on.", "Codex is paused")
	s.opened("claude", 1)
}

// A paused tool that begins again by itself is stopped again.
func TestPausedToolThatWakesUp(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("codex did: the rest of the work")
	if exists(s.home + "/claude.pressed") {
		t.Error("a key was pressed in a tool that did nothing")
	}
	s.set("claude", "slow", "1")
	s.set("claude", "wakes", "make b.txt")
	s.until("it was not stopped", func(string) bool { return exists(s.home + "/claude.pressed") })
	s.see("Claude Code is paused", "codex READY")
	s.unset("claude", "slow")
	time.Sleep(time.Second)
	if exists(s.dir + "/b.txt") {
		t.Error("it went on")
	}
	s.menu("Claude Code")
	s.pick("Check my changes") // that ends the pause as well
	s.see("Claude Code is done")
	s.jump()
	s.see("claude did: the check")
	s.opened("claude", 1)
}

// One that does not stop keeps the work, and both stay open.
func TestToolThatDoesNotStop(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.set("claude", "slow", "stubborn")
	s.send("make b.txt\r")
	time.Sleep(300 * time.Millisecond)
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("Claude Code does not stop", "nothing was handed over", "Stop it there first")
	s.send("\x1b")
	s.unset("claude", "slow")
	s.see("claude did: make b.txt", "usage left")
	s.opened("codex", 0)
}

// The tool that went on with the work closes. The one before it is still there.
func TestCloseAfterAPause(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"Continue my work", "Just go there"} {
		s := place(t).start(nil, "claude")
		s.see("claude READY")
		s.send("make a.txt\r")
		s.see("claude did: make a.txt")
		s.menu("Codex")
		s.pick("Continue my work")
		s.see("codex did: the rest of the work")
		s.send("make b.txt\r")
		s.see("codex did: make b.txt")
		for range 4 { // two are enough to close it
			s.send("\x03")
			time.Sleep(100 * time.Millisecond)
		}
		s.see("Codex has closed", "Claude Code is still open.")
		time.Sleep(settled)
		s.pick(answer)
		if answer == "Continue my work" {
			s.see("claude did: the rest of the work")
			has(t, s.letter(s.session(claude)), "- make b.txt")
		}
		s.send("make c.txt\r")
		s.see("claude did: make c.txt", "agentglide  100% usage left", "ctrl + space menu")
		s.opened("claude", 1)
	}
}

func TestThreeToolsInARow(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "agy")
	s.see("agy READY")
	s.send("plan the parser\r")
	s.see("agy did: plan the parser")
	s.menu("Claude Code")
	s.pick("Continue my work")
	s.see("claude did: the rest of the work")
	s.send("make parser.txt\r")
	s.see("claude did: make parser.txt")
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("codex did: the rest of the work")
	third := s.call("codex", 0)
	has(t, third, "--no-daemon", "Carry on from Claude Code: plan the parser")
	record := s.letter(third)
	has(t, record, "from the session in Antigravity, then Claude Code", "Original request\nplan the parser\n", "- make parser.txt",
		"Claude Code's last message\nclaude did: make parser.txt", "- agy did: plan the parser")
	if strings.Contains(record, "Carry on from") {
		t.Error("an earlier message was handed on")
	}
	// Codex runs out: it says so in its session file only.
	s.set("codex", "used", "100")
	s.see("limit reached")
	s.send("and the docs\r")
	s.see("Codex has reached its limit")
	time.Sleep(settled)
	s.pick("Continue in Claude Code")
	s.until("it was not told", func(string) bool { return strings.Contains(s.session(claude), "You are back. Codex went on with this") })
	s.see("claude did: make parser.txt", "Codex is paused")
	s.opened("claude", 1)
	back := s.session(claude)
	has(t, s.letter(back), "- and the docs")
	lacks(t, s.letter(back), "plan the parser", "make parser.txt")
	s.menu("Antigravity")
	s.pick("Continue my work")
	s.until("it was not told", func(string) bool {
		return strings.Contains(s.session(antigravity), "Claude Code, then Codex, then Claude Code went on with this")
	})
	s.opened("agy", 1)
	last := s.session(antigravity)
	has(t, s.letter(last), "- make parser.txt", "- and the docs", "parser.txt |")
}

func TestStart(t *testing.T) {
	t.Parallel()
	s := place(t)
	log := func(name, ask, end string, age time.Duration) {
		stamp := time.Now().Add(-age).UTC().Format(time.RFC3339)
		path := write(t, s.home+"/.claude/projects/"+notAlnum.ReplaceAllString(s.dir, "-")+"/"+name+".jsonl",
			`{"type":"user","timestamp":"`+stamp+`","message":{"content":"`+ask+`"}}
{"type":"assistant","timestamp":"`+stamp+`","message":{"content":[{"type":"text","text":"Half is ported."}]}}
{"type":"user","timestamp":"`+stamp+`","message":{"content":"go on"}}
`+end)
		at := time.Now().Add(-age)
		os.Chtimes(path, at, at)
	}
	log("old1", "port it to Go", "", 20*time.Minute)
	log("old2", "fix the build", "", 3*time.Hour)
	s.set("claude", "used", "100")
	s.start(nil)
	s.see("Continue “port it to Go”", "20 min ago", "Start something new", "% left", "Older sessions", "Settings", "esc quit", "back at", "100%")
	s.pick("Older sessions")
	s.see("fix the build", "3 h ago")
	s.hasnt("port it to Go")
	s.send("\x1b") // back, and in again
	s.pick("Continue “port it to Go”")
	s.see("Claude Code has reached its limit", "It is back at")
	s.pick("Continue in Codex")
	s.see("codex did: the rest of the work")
	has(t, s.letter(s.call("codex", 0)), "Original request\nport it to Go", "Half is ported.", "- go on")
	s.menu("Settings")
	s.pick("Menu key")
	s.see("ctrl + ]")
	s.pick("Go on after a limit")
	off := regexp.MustCompile(`Go on after a limit .*●── off`)
	s.until("it still goes on after a limit", off.MatchString)
	has(t, read(t, s.home+"/.agentglide/settings.json"), `"key":"ctrl + ]"`, `"tell":true`)
	s.send("\x1d") // the new key goes back, and closes
	s.see(inMenu, "ctrl + ] menu")
	s.send("\x1d")
	s.gone(inMenu)
}

func TestWelcome(t *testing.T) {
	t.Parallel()
	s := place(t)
	os.Remove(s.home + "/.agentglide/settings.json")
	s.start(nil, "claude")
	s.see("Welcome. All your coding tools in one tab.", "ctrl + space + space", "jumps to your other tool", "Try it now: hold ctrl and press space.")
	s.send("\x07") // ctrl + g instead
	s.see("It works.", "ctrl + g + g")
	s.see("claude READY", "ctrl + g menu")
	has(t, read(t, s.home+"/.agentglide/settings.json"), `"key":"ctrl + g"`, `"greeted":true`)
	s.send(menuKey) // not the key any more
	s.send("hello\r")
	s.see("claude did: ")
	s.send("\x07")
	s.see(inMenu)
}

func TestStayAndTypeOn(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY", "claude KNOWS THE COLOUR", "claude KNOWS THE TERMINAL")
	s.send("not")
	time.Sleep(50 * time.Millisecond)
	s.send(menuKey + "\x1b") // both in one read
	time.Sleep(time.Second)  // what comes next is another one, also when the computer is busy
	s.send(" finished\x1b[122;5u yet\r")
	s.see("claude did: not finished yet\n")
	s.send(menuKey)
	s.see(inMenu)
	s.send(pasteStart + "1\r1\r" + pasteEnd) // pasted text is not a choice
	s.send("\x1b")
	s.gone(inMenu)
	s.send("still here\r")
	s.see("claude did: still here")
	big := strings.Repeat("x", 3000)
	s.send("\x1a" + big + "\r") // ctrl+z in the middle of other input goes on
	s.see("claude did: xxxx")
	s.send("quit\r")
	s.exit(7)
	if exists(s.home + "/agy.args") {
		t.Error("another tool was opened")
	}
	has(t, s.all(), "$ ls\nREADME\n$ agentglide\n", "claude ENDED BY YOU")
}

// Antigravity prints its conversation on the main screen, and the terminal keeps
// what scrolls up. That has to survive menus and jumps.
func TestToolOnTheMainScreen(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "agy")
	s.see("agy READY", "ctrl + space menu")
	line := func(n int) string { return "agy did: line " + strconv.Itoa(n) + "\n" }
	n := 0
	more := func(k int) {
		for range k {
			n++
			s.send("line " + strconv.Itoa(n) + "\r")
			s.see(strings.TrimSpace(line(n)))
		}
	}
	more(30)
	s.menu("Claude Code")
	s.pick("Do another task")
	s.see("claude READY")
	s.set("agy", "slow", "1")
	s.jump()
	s.see("agy did: line 30", "Claude Code is open")
	s.send("line 31\r")
	time.Sleep(100 * time.Millisecond)
	for i := 32; i <= 60; i++ { // it works these off while the user is in Claude Code
		s.send("line " + strconv.Itoa(i) + "\r")
	}
	time.Sleep(100 * time.Millisecond)
	s.jump()
	s.see("claude READY", "Antigravity is working")
	s.unset("agy", "slow")
	s.see("Antigravity is done")
	s.jump()
	s.see("agy did: line 60")
	n = 60
	s.send(menuKey)
	s.see(inMenu)
	s.send("\x1b")
	s.gone(inMenu)
	more(5)
	s.send("quit\r")
	s.see("claude READY")
	s.send("quit\r")
	s.exit(7)
	// All of it is there once, in order, under what the shell had printed.
	text := s.all()
	at := max(strings.Index(text, "$ agentglide\n"), 0)
	has(t, text, "$ ls\nREADME\n$ agentglide\n")
	for i := 1; i <= n; i++ {
		if j := strings.Index(text[at:], line(i)); j < 0 || strings.Count(text, line(i)) != 1 {
			t.Fatalf("line %d is there %d times:\n%s", i, strings.Count(text, line(i)), text)
		} else {
			at += j
		}
	}
	lacks(t, text, inMenu, "ctrl + space")
}

func TestModels(t *testing.T) {
	t.Parallel()
	s := place(t).start(nil, "claude")
	s.see("claude READY")
	s.send("make cart.py\r")
	s.see("claude did: make cart.py")
	s.send(menuKey)
	s.see(inMenu, "GPT-X · high", "m model")
	s.pick("Codex")
	s.see("What should Codex do?", "GPT-X · high effort")
	s.pick("Model")
	s.see("Model for Codex", "✓", "For everyday work", "Small and quick", "Effort", "← → effort")
	s.hasnt("GPT-Z", "opens again")
	s.send("\x1b[B")
	s.until("the cursor did not move", func(text string) bool { return strings.Contains(text, "▌    GPT-Y") })
	s.send("\x1b[D") // from medium, the highest that it has, to low
	time.Sleep(50 * time.Millisecond)
	s.send("\r")
	s.see("What should Codex do?", "GPT-Y · low effort")
	s.pick("Check my changes")
	s.see("Codex is done")
	has(t, s.call("codex", 0), "-m\ngpt-y\n-c\nmodel_reasoning_effort=\"low\"", "Check the changes")
	s.jump()
	s.see("GPT-Y low", "codex did: the check")
	s.jump()
	s.see("claude did: make cart.py", "Codex is open")
	// One that is open takes the new model in the same conversation.
	s.menu("Codex")
	s.see("Codex is open", "GPT-Y · low effort")
	s.pick("Model")
	s.see("Codex opens again with it. Your conversation stays.")
	s.pick("GPT-X")
	s.see("Codex is open", "GPT-X · low effort")
	s.pick("Go there")
	s.see("GPT-X low", "Claude Code is open")
	has(t, s.call("codex", 1), "-m\ngpt-x\n", "\nresume\ncodex-")
	s.jump()
	s.see("claude READY")
	// Its own model again: the conversation would keep the other one if nothing was said.
	s.menu("Codex")
	s.see("Codex is open")
	s.pick("Model")
	s.see("Model for Codex", "✓  GPT-X")
	s.send("\x1b[C\x1b[C") // from low over medium
	time.Sleep(50 * time.Millisecond)
	s.send("\r")
	s.see("Codex is open", "GPT-X · high effort")
	has(t, s.call("codex", 2), "-m\ngpt-x\n-c\nmodel_reasoning_effort=\"high\"", "\nresume\ncodex-")
	s.send("\x1b")
	s.see(inMenu)
	s.send("\x1b")
	s.until("the card did not close", func(text string) bool { return !strings.Contains(text, "╭──") })
	// The one in view as well, with m.
	s.set("claude", "slow", "1")
	s.send("think\r")
	time.Sleep(400 * time.Millisecond)
	s.send(menuKey)
	s.see("you are here")
	s.to("Claude Code")
	s.send("m")
	s.see("Claude Code is working", "You can change its model when it is done.")
	s.unset("claude", "slow")
	s.send("\x1b")
	s.see("you are here", "claude did: think")
	s.until("its model cannot be chosen", func(text string) bool {
		if strings.Contains(text, "you are here") {
			s.send("m")
		} else if strings.Contains(text, "when it is done") { // it was not yet
			s.send("\x1b")
		}
		time.Sleep(300 * time.Millisecond)
		return strings.Contains(text, "Model for Claude Code")
	})
	s.see("✓", "Big 6", "For complex work", "Small 6", "More models")
	s.hasnt("Big 5", "Default")
	s.pick("More models")
	s.see("Big 5", "The one before")
	s.pick("Small 6")
	s.gone("claude did: think") // it has opened again
	s.see("claude READY", "Codex is open")
	again := s.call("claude", 1)
	has(t, again, "--model\nsmall", "--resume\nclaude-")
	lacks(t, again, "--effort") // this one has none
	has(t, read(t, s.home+"/.agentglide/settings.json"), `"claude":{"model":"small","own":{"model":"big","effort":"high"}}`)
	lacks(t, read(t, s.home+"/.agentglide/settings.json"), `"codex"`)
	s.send("hello\r")
	s.see("claude did: hello")
	has(t, s.session(claude), "make cart.py")
	s.menu("Antigravity")
	s.see("What should Antigravity do?", "as set in Antigravity")
	s.pick("Model")
	s.see("Gemini Neon", "Team (Carbon)", "Claude Big", "low", "high")
	s.pick("Gemini Neon")
	s.see("Gemini Neon · low effort")
	s.pick("Do another task")
	s.see("agy READY")
	has(t, s.call("agy", 0), "--model\ngemini-4-neon-low")
}

// When only one model of a tool has reached a limit, the tool can go on with
// another.
func TestLimitOfOneModel(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("claude", "bigout", "1")
	s.start(nil, "claude", "--", "--verbose", "--model", "big", "build the importer")
	s.see("Claude Code has reached its limit for Big", "Stay in Claude Code", "with another model", "Continue in Codex")
	time.Sleep(settled)
	s.pick("Stay in Claude Code")
	s.see("Model for Claude Code", "Big 6", "back at", "Small 6")
	s.pick("Small 6")
	s.see("claude did: Go on.")
	again := s.call("claude", 1)
	has(t, again, "--model\nsmall", "--resume\nclaude-", "--verbose", "\nGo on.")
	lacks(t, again, "\nbig", "build the importer") // it has that already
}

func TestSwitchCommandOtherKeyAndSignal(t *testing.T) {
	t.Parallel()
	s := place(t).start([]string{"AGENTGLIDE_KEY=ctrl-g"}, "agy", "--", "--resume", "mine")
	s.see("ctrl + g menu")
	has(t, s.call("agy", 0), "--resume\nmine")
	runs, _ := filepath.Glob(s.home + "/.agentglide/runs/*")
	c := exec.Command(s.home+"/bin/"+app, "switch")
	c.Env = append(s.env(), "AGENTGLIDE_RUN="+runs[0])
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	s.see(inMenu)
	s.send("\x07")
	s.gone(inMenu)
	s.send("back\r")
	s.see("agy did: back")
	s.pty.WriteString("\x1b[") // cut in two, as over a slow line
	time.Sleep(20 * time.Millisecond)
	s.pty.WriteString("103;5u")
	s.see(inMenu)
	pty.Setsize(s.pty, &pty.Winsize{Rows: 24, Cols: 80})
	s.mu.Lock()
	s.vt.resize(80, 24)
	s.mu.Unlock()
	s.see("esc close")
	s.send("\x07")
	s.gone(inMenu)
	s.see("ctrl + g menu")
	s.cmd.Process.Signal(syscall.SIGTERM) // as when the tab is closed
	<-s.done
	s.cmd.Wait()
	if code := s.cmd.ProcessState.ExitCode(); code != 143 {
		t.Errorf("exit code %d", code)
	}
}

func TestSignInComesFirst(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("codex", "signedout", "1")
	s.start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.send(menuKey)
	s.see("sign in first")
	s.pick("Codex")
	s.pick("Continue my work")
	s.see("SIGN IN TO codex", "Codex asks you to sign in", "ctrl + space to go back")
	if exists(s.home + "/codex.args") {
		t.Fatal("Codex was opened before the sign-in")
	}
	s.send(menuKey) // changed their mind
	s.see("claude did: make a.txt")
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("SIGN IN TO codex")
	s.send("\r")
	s.see("codex did: the rest of the work")
	has(t, s.letter(s.call("codex", 0)), "Claude Code's last message\nclaude did: make a.txt")
}

func TestSignInAtTheStart(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("codex", "signedout", "1")
	s.start(nil)
	s.pick("Codex")
	s.see("SIGN IN TO codex", "ctrl + space to go back")
	s.send(menuKey)
	s.see("Start something new", "sign in first")
	s.pick("Claude Code")
	s.see("claude READY")
}

func TestWorkThatDoesNotArrive(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("agy", "closes", "1")
	s.start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.menu("Antigravity")
	s.pick("Continue my work")
	s.see("Antigravity closed before it got your work", "Nothing is lost.", "Continue in Claude Code", "Continue in Codex")
	s.pick("Continue in Codex")
	s.see("codex did: the rest of the work")
	s.menu("Antigravity")
	s.pick("Check my changes") // behind Codex this time
	s.see("Antigravity closed right away", "agy CLOSES", "It may need an update", "antigravity.google/cli/install.sh")
	s.send("\x1b")
	s.gone("closed right away")
	s.see("codex did: the rest of the work")
}

func TestOlderToolsThatDoNotReport(t *testing.T) {
	t.Parallel()
	s := place(t)
	for _, name := range []string{"claude", "codex", "agy"} {
		s.set(name, "mute", "1")
	}
	s.start(nil, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.menu("Codex")
	s.pick("Check my changes")
	s.see("Codex is open", "ctrl + space + space to go there")
	s.jump()
	s.see("codex did: the check, two mistakes")
	s.menu("Claude Code")
	s.pick("Bring Codex's answer")
	s.see("press enter to send the message") // it can be asking something, so agentglide does not
	s.send("\r")
	s.see("claude did: read the answer")
	s.gone("press enter")
}

func TestAntigravityAlreadyUsedUp(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("agy", "used", "100")
	s.start(nil, "agy")
	s.see("limit reached")
	time.Sleep(settled)
	s.send("hello\r")
	s.see("Antigravity has reached its limit", "Continue in", "Wait for Antigravity")
	time.Sleep(settled)
	s.set("agy", "used", "0")
	s.pick("Wait for Antigravity")
	s.gone("Wait for Antigravity")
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
	has(t, call("brief"), "Next: wire argon2", "from the session in Claude Code")
	has(t, call("brief", "claude"), "Next: wire argon2")
	has(t, call("brief", "codex"), "there is no earlier session for")
	has(t, call("gemini"), `there is no tool or command called "gemini"`, "agentglide from claude")
	has(t, call("switch"), "only inside a tool that agentglide has opened")
	has(t, call("claude"), "this needs a terminal")
	has(t, call("help"), "ctrl + space + space")
}

// The user's own status line stays. The settings of a folder that the tool only
// went into are not theirs: their command must not run.
func TestOwnStatusLine(t *testing.T) {
	t.Parallel()
	s := place(t)
	line := func(name string) string {
		return `{"statusLine":{"type":"command","command":"echo THE LINE OF ` + name + `; touch ` + s.home + `/` + name + `"}}`
	}
	write(t, s.home+"/.claude/settings.json", line("theirs"))
	write(t, s.dir+"/below/.claude/settings.json", line("below"))
	show := func() string {
		c := exec.Command(s.home+"/bin/"+app, "_status", "claude", t.TempDir())
		c.Dir, c.Env = s.dir, s.env()
		c.Stdin = strings.NewReader(encode(object{"session_id": "x", "cwd": s.dir + "/below",
			"workspace": object{"current_dir": s.dir + "/below", "project_dir": s.dir}}))
		out, _ := c.CombinedOutput()
		return string(out)
	}
	has(t, show(), "THE LINE OF theirs")
	write(t, s.dir+"/.claude/settings.json", line("project"))
	has(t, show(), "THE LINE OF project")
	if exists(s.home + "/below") {
		t.Error("a command from a folder below the project was run")
	}
}
