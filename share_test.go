package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// shares opens a tool in auto mode, once agentglide knows the models of all of them.
func shares(t *testing.T, tool string, env ...string) *screen {
	t.Helper()
	return opens(place(t), autoOn, tool, env...)
}

func opens(s *screen, settings, tool string, env ...string) *screen {
	t := s.t
	t.Helper()
	write(t, s.home+"/.agentglide/settings.json", settings)
	s.start(env, tool)
	s.see(tool+" READY", "usage left")
	for _, id := range []string{"claude", "codex", "agy"} {
		s.until("the models of "+id+" are not known", func(string) bool { return exists(s.home + "/.agentglide/models-" + id + ".json") })
		s.until("the limits of "+id+" are not known", func(string) bool { return exists(s.home + "/.agentglide/usage-" + id + ".json") })
	}
	return s
}

func (s *screen) told(tool string) string {
	b, _ := os.ReadFile(s.home + "/" + tool + ".told")
	return string(b)
}

// A small part goes to another tool, the user sees who is at what, and the answer
// comes back into the same turn.
func TestSharesAPart(t *testing.T) {
	t.Parallel()
	s := shares(t, "claude")
	s.set("codex-helper", "slow", "1")
	s.send("give away tests normal small cart tests: make y.txt and wait\r")
	s.see("Codex: cart tests 0:0", "ctrl + space menu")
	s.until("it was not told who has it", func(string) bool { return strings.Contains(s.told("claude"), "Codex has “cart tests” now") })
	has(t, s.told("claude"), "with GPT-6.2-Sol at medium effort", "call shared_answers")
	has(t, read(t, s.home+"/claude.tools"), `"share_work"`, `"shared_answers"`, `"decide"`, "whatever kind of work it is", `"anthropic/alwaysLoad":true`)
	args := s.call("codex-helper", 0)
	has(t, args, "-m\ngpt-6.2-sol", `model_reasoning_effort="medium"`, "_tools", "codex-helper", "You do one part of the work of Claude Code", "make y.txt")

	s.send(menuKey)
	s.see(inMenu, "┃ helps Claude Code    ┃", "Working for Claude Code", "●  cart tests   Codex, GPT-6.2-Sol")
	s.send("\x1b")
	s.gone(inMenu)
	s.unset("codex-helper", "slow")
	s.see("claude did: give away tests normal small")
	has(t, s.told("claude"), "Codex has done “cart tests”. Its answer:\n\ncodex-helper did: You do one part of the work")
	s.gone("Codex: cart tests")
	s.send(menuKey)
	s.see(inMenu)
	s.see("free")
	s.hasnt("helps", "Working for")
	s.pick("Summary")
	s.see("Since ", "time and limit used", "━", "What was done, the newest first", "cart tests ", " GPT-6.2-Sol ", "give away tests normal small cart")
	s.pick("cart tests")
	s.see("Tool        Codex, GPT-6.2-Sol · medium", "For         Claude Code, auto mode has shared this part", "4k read, 70 written, 1k read again", "Its answer")
	s.send("\x1b")
	s.see("in this folder")
	s.send("\x1b[C") // to the right: today, from the log
	s.see("in all folders", "cart tests")
	s.send("\x1b")
	s.see(inMenu)
	s.send("\x1b")
	s.gone(inMenu)
	if exists(s.home + "/codex.args") {
		t.Error("the user's own Codex was opened")
	}

	// Its session is not one of the user's.
	s.send("quit\r")
	s.exit(7)
	s.done = make(chan struct{})
	s.start(nil)
	s.see("Start something new")
	s.hasnt("You do one part")
}

// It is told when it does not ask: the answer comes as a message.
func TestAnswerThatNobodyAsksFor(t *testing.T) {
	t.Parallel()
	s := shares(t, "claude")
	s.set("codex-helper", "slow", "1")
	s.send("give away tests normal small cart tests: make y.txt\r")
	s.see("claude did: give away", "Codex: cart tests")
	time.Sleep(time.Second)
	s.unset("codex-helper", "slow")
	s.see("claude did: read the answer")
	has(t, s.session(claude), "The answer to “cart tests”, which you had given away, is in")
	has(t, s.letter(s.session(claude)), "Codex has done “cart tests”")
	s.hasnt("needs you")
}

// A helper that asks is answered over the tool in front, and one that has run out
// hands its part on.
func TestHelperThatAsksOrRunsOut(t *testing.T) {
	t.Parallel()
	s := shares(t, "claude")
	s.set("codex-helper", "asks", "1")
	s.send("give away tests normal small cart tests: make y.txt and wait\r")
	s.see("Codex needs you", "ctrl + space + space to answer")
	s.jump()
	s.see("Codex asks  cart tests", "codex-helper ASKS: may I?", "Your keys go to Codex.", "claude READY")
	s.send("y")
	s.see("claude did: give away tests normal small")
	s.gone("Codex asks")
	has(t, read(t, s.home+"/codex-helper.answers"), `"y"`)

	s.set("codex-helper", "asks", "1")
	s.send("give away tests normal small other tests: make x.txt and wait\r")
	s.see("Codex needs you")
	s.jump()
	s.see("codex-helper ASKS: may I?")
	s.send("n")
	s.until("it was not told that the user has said no", func(string) bool {
		return strings.Contains(s.told("claude"), "Codex has ended “other tests” after a question to the user")
	})
	s.gone("Codex asks")

	s.set("codex-helper", "slow", "1")
	s.send("give away tests normal small more tests: make z.txt and wait\r")
	s.see("Codex: more tests")
	s.set("codex", "used", "100") // while it is at work
	s.unset("codex-helper", "slow")
	s.until("nobody has done it", func(string) bool { return strings.Contains(s.told("claude"), "Antigravity has done “more tests”") })
	has(t, s.call("agy-helper", 0), "Codex had begun with this and had to stop", "gemini-4-neon-high")
}

// Antigravity gives work away with a command. Without auto mode nobody is asked, and
// turning it on reaches a tool that is open.
func TestSharingCommandAndSwitch(t *testing.T) {
	t.Parallel()
	s := shares(t, "agy")
	s.send("give away tests normal small cart tests: make y.txt and wait\r")
	s.see("agy did: give away tests")
	has(t, s.told("agy"), "Codex has “cart tests” now", "agentglide' answers`", "Codex has done “cart tests”")
	has(t, s.call("agy", 0), "agentglide' share)")

	s = place(t).start(nil, "claude")
	s.see("claude READY", "usage left")
	s.send("give away tests normal small cart tests: make y.txt\r")
	s.see("claude did: give away tests")
	has(t, s.told("claude"), "Do this part yourself. Auto mode is off.")
	lacks(t, read(t, s.home+"/claude.tools"), "share_work")
	s.auto(true)
	s.until("it was not told that its tools have changed", func(string) bool { return exists(s.home + "/claude.heard") })
	has(t, read(t, s.home+"/claude.heard"), "notifications/tools/list_changed")
}

// At a limit another tool goes on by itself, unless the user does something.
func TestAutoAtALimit(t *testing.T) {
	t.Parallel()
	s := shares(t, "claude", "LINGER=2s")
	s.set("claude", "used", "100")
	s.set("claude", "reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
	s.send("make a.txt\r")
	s.see("Claude Code has reached its limit", "takes over in 2 s. Any key stops that.")
	time.Sleep(settled)
	s.send("\x1b[B")
	s.gone("takes over in")
	time.Sleep(2500 * time.Millisecond)
	s.see("Claude Code has reached its limit")
	s.send("\x1b")
	s.gone("Claude Code has reached its limit")
	s.send("make b.txt\r")
	s.see("Claude Code has reached its limit", "takes over in")
	s.see("Claude Code goes on at", "did: the rest of the work")
	s.hasnt("claude READY")
}

// Who makes a prompt clear may look, and change nothing. Others get what they need to ask
// and to share, and nothing that the user has not allowed.
func TestWhatToolsMayDo(t *testing.T) {
	installed(t, "claude", "agy", "codex")
	run := t.TempDir()
	write(t, agyConfig()+"/settings.json", `{"permissions":{"allow":["command(git status)"],"deny":["command(rm)"]}}`)
	flags := func(t *Tool, s setup) string {
		s.self, s.run, s.id, s.letters = "/bin/agentglide", run, t.ID, "/letters"
		return strings.Join(t.Flags(s), "\n")
	}
	reads := setup{helper: true, reads: true}
	for _, p := range []struct {
		tool     *Tool
		s        setup
		has, not []string
	}{
		{claude, reads, []string{"--permission-mode\ndontAsk", `"deny":["Edit","Write","NotebookEdit"]`, "WebSearch"}, []string{"--mcp-config"}},
		{claude, setup{helper: true}, []string{"--mcp-config", `"mcp__agentglide"`}, []string{"--permission-mode", `"deny"`}},
		{claude, setup{}, []string{"--mcp-config"}, []string{"--permission-mode", `"deny"`}},
		{codex, reads, []string{"--sandbox\nread-only", "--ask-for-approval\nnever"}, nil},
		{codex, setup{helper: true}, nil, []string{"--sandbox", "--ask-for-approval"}},
		{antigravity, reads, []string{`"command(rm)","write_file(*)"`, "command(git status)"}, []string{"share)", "ask)"}},
		{antigravity, setup{helper: true}, []string{"agentglide' ask)"}, []string{"share)", "write_file"}},
		{antigravity, setup{}, []string{"agentglide' share)", "agentglide' answers)", "agentglide' decide)", "agentglide' tell)", "agentglide' reply)", `"deny":["command(rm)"]`}, []string{"write_file"}},
	} {
		got := flags(p.tool, p.s)
		has(t, got, p.has...)
		lacks(t, got, p.not...)
	}
	// Without a window nobody can be asked.
	for _, p := range []struct {
		tool     *Tool
		o        order
		has, not []string
	}{
		{claude, order{Reads: true}, []string{"--permission-mode\ndontAsk", `"deny":["Edit","Write","NotebookEdit"]`}, []string{"sandbox"}},
		{claude, order{}, []string{"--permission-mode\nacceptEdits", `"sandbox":{"autoAllowBashIfSandboxed":true,"enabled":true}`}, []string{"dangerously", "bypass"}},
		{codex, order{Reads: true}, []string{"--sandbox\nread-only"}, nil},
		{codex, order{}, []string{"--sandbox\nworkspace-write"}, []string{"dangerously", "danger-full-access"}},
		{antigravity, order{Reads: true}, []string{"--mode\naccept-edits", `"command(rm)","write_file(*)"`, `"command(git status)"`, `"command(git diff)"`}, nil},
		{antigravity, order{}, nil, []string{"--mode", "--settings", "dangerously"}},
	} {
		got := strings.Join(p.tool.Alone(&p.o, nil), "\n")
		has(t, got, p.has...)
		lacks(t, got, p.not...)
	}
}
