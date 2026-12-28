package main

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

const autoOn = `{"greeted":true,"auto":true}`

// The work goes back by itself once the other tool is done with it, and stays there.
func TestAutoHandoff(t *testing.T) {
	t.Parallel()
	s := place(t).start([]string{"LINGER=2s"}, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.set("codex", "slow", "1")
	s.auto(true)
	s.see("agentglide auto")
	s.menu("Codex")
	s.see("Auto mode: Claude Code goes on when it is done.")
	s.pick("Continue my work")
	s.see("codex READY", "Claude Code goes on when this is done", "ctrl + space + space to go back")
	has(t, s.call("codex", 0), "do the next step. Go on until all of it is done: then Claude Code gets the work back by itself. End with a question only if you need my answer.")
	has(t, read(t, s.home+"/.agentglide/settings.json"), `"auto":true`)
	s.unset("codex", "slow")
	s.see("codex did: the rest of the work", "Codex is done. Back to Claude Code in 2 s", "esc to stay")
	s.see("claude did: the rest of the work", "claude did: make a.txt", "Codex is paused")
	has(t, s.session(claude), "You are back. Codex went on with this while you were away.")
	lacks(t, s.session(claude), "Go on until all of it is done")
	time.Sleep(4 * time.Second) // now this one is done, and keeps the work
	s.see("claude did: the rest of the work", "Codex is paused")
	s.hasnt("Back to", "goes on when")

	// A third tool gives it back to the one where the work began.
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("codex did: the rest of the work", "Codex is done. Back to Claude Code")
	s.send("make b.txt\r") // the user goes on here instead
	s.see("codex did: make b.txt", "Codex is done. Back to Claude Code")
	s.send(menuKey) // the menu keeps it from leaving
	s.see(inMenu)
	time.Sleep(3 * time.Second)
	s.pick("Antigravity")
	s.see("Auto mode: Claude Code goes on when it is done.")
	s.pick("Continue my work")
	s.see("agy did: the rest of the work", "Antigravity is done. Back to Claude Code")
	letter := s.letter(s.call("agy", 0))
	has(t, letter, "- make b.txt")
	lacks(t, letter, "Go on until", "by itself")
	s.until("it did not come back", func(string) bool { return strings.Count(s.session(claude), "You are back.") == 2 })
	s.see("claude did: make a.txt")
	s.opened("claude", 1)
	s.opened("codex", 1)
	has(t, s.letter(s.session(claude)), "Codex, then Antigravity worked in this folder", "- make b.txt")
}

// It does not leave when the user stays, or has stopped the tool.
func TestAutoHandoffStays(t *testing.T) {
	t.Parallel()
	s := place(t)
	write(t, s.home+"/.agentglide/settings.json", autoOn)
	s.start([]string{"LINGER=2s"}, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("codex did: the rest of the work", "esc to stay")
	s.send("\x1b")
	s.gone("Back to Claude Code")
	s.see("Claude Code is paused", "to go back")
	time.Sleep(3 * time.Second)
	s.see("codex READY", "Claude Code is paused")

	s.set("codex", "slow", "1")
	s.send("make b.txt\r") // without the esc from before
	s.see("Claude Code goes on when this is done")
	s.send("\x1b")
	s.see("codex STOPPED: make b.txt", "Claude Code is paused")
	s.unset("codex", "slow")
	time.Sleep(3 * time.Second)
	s.hasnt("Back to Claude Code", "claude READY")
	s.see("codex READY")
}

// It waits for the answer when it has asked something, and for nothing once auto mode
// is off.
func TestAutoHandoffAsks(t *testing.T) {
	t.Parallel()
	s := place(t)
	write(t, s.home+"/.agentglide/settings.json", autoOn)
	s.start([]string{"LINGER=1s"}, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.set("codex", "adds", "Which one do you want?\n1. Red\n2. Blue")
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("Codex has a question for you")
	time.Sleep(2 * time.Second)
	s.see("codex did: the rest of the work", "Codex has a question for you")
	s.unset("codex", "adds")
	s.send("red")
	time.Sleep(2 * time.Second) // text that is not sent keeps it here too
	s.send("\r")
	s.see("codex did: red", "Codex is done. Back to Claude Code", "claude did: the rest of the work")
	s.opened("claude", 1)

	s.auto(false)
	s.menu("Codex")
	s.pick("Continue my work")
	s.see("codex READY", "codex did: red", "Claude Code is paused")
	time.Sleep(2500 * time.Millisecond)
	s.see("codex READY", "Claude Code is paused")
}

// The other tool has reached its limit: it gets the work back when that has ended,
// also while the user is in it.
func TestAutoHandoffAfterALimit(t *testing.T) {
	t.Parallel()
	s := place(t)
	write(t, s.home+"/.agentglide/settings.json", autoOn)
	s.set("agy", "used", "90") // so it is Codex that goes on
	s.start([]string{"LINGER=1s"}, "claude")
	s.see("claude READY")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.set("claude", "used", "100")
	s.set("claude", "reset", strconv.FormatInt(time.Now().Add(14*time.Second).Unix(), 10))
	s.send("make b.txt\r")
	s.see("Claude Code has reached its limit", "It is back at", "and gets the work back then. Nothing is lost.") // Codex takes over by itself
	s.see("codex did: the rest of the work", "Claude Code goes on at ")
	s.set("claude", "used", "0")
	s.menu("Claude Code")
	s.pick("Just go there")
	s.see("claude refused: make b.txt", "agentglide auto  paused")
	s.see("claude did: the rest of the work")
	s.see("Codex is done, Claude Code goes on")
	s.opened("claude", 1)
	if n := strings.Count(s.session(claude), "You are back."); n != 1 {
		t.Errorf("it was told %d times", n)
	}
}

// What it has found or done for another tool goes there by itself as well.
func TestAutoHandoffBringsTheAnswer(t *testing.T) {
	t.Parallel()
	s := place(t)
	write(t, s.home+"/.agentglide/settings.json", autoOn)
	s.start([]string{"LINGER=1s"}, "claude")
	s.see("claude READY")
	s.send("make cart.py\r")
	s.see("claude did: make cart.py")
	s.set("codex", "adds", "Shall I fix them?") // it was only asked to look
	s.menu("Codex")
	s.pick("Check my changes")
	s.see("Codex is done, Claude Code gets its answer", "claude did: read the answer", "claude did: make cart.py")
	has(t, s.letter(s.session(claude)), "codex did: the check, two mistakes")
	s.see("Codex is open")
	s.hasnt("codex READY")

	s.menu("Antigravity")
	s.pick("Do another task")
	s.see("agy READY")
	time.Sleep(2 * time.Second) // nothing has been done yet
	s.see("agy READY")
	s.send("make logo.txt\r")
	s.see("agy did: make logo.txt", "Antigravity is done. Back to Claude Code")
	s.see("claude did: make cart.py", "Antigravity is open")
	s.until("it was not told", func(string) bool {
		return strings.Contains(s.session(claude), "Antigravity did a task in this folder: make logo.txt")
	})
	time.Sleep(2 * time.Second)
	if n := strings.Count(s.session(claude), "Its answer is in"); n != 1 {
		t.Errorf("the answer came %d times", n)
	}
}

func TestEndsAsking(t *testing.T) {
	for said, want := range map[string]bool{
		"":                                false,
		"All done. The tests pass.":       false,
		"Is it fast? Yes.\n\nAll is done": false,
		"Which one?\n\nI took the first.": false,
		"What should it cost?":            true,
		"**Which colour do you want?**\n": true,
		"Which one?\n\n1. Red\n2. Blue\n": true,
		"Which one?\n- *Red*: warm\n- Blue, as in the logo\n   which you know": true,
		"Pick one:\n(a) red\n(b) blue?":                                        true,
		"どちらにしますか？":                                                            true,
		"- One\n- Two":                                                         false,
	} {
		if endsAsking(said) != want {
			t.Errorf("%q: want %v", said, want)
		}
	}
}
