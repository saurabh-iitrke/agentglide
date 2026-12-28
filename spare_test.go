package main

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A tool that the user keeps for themselves is never what agentglide chooses. They can
// still choose it, where there is something to choose.
func TestKeptTool(t *testing.T) {
	h := bench(t, map[*Tool]float64{claude: 60, codex: 5, antigravity: 75})
	h.set.Auto = true
	tests := h.kindOf("tests", "normal")
	h.set.choose(h.cwd, "tests", "codex")
	writeJSON(lastPath(), "codex")
	c := &child{tool: claude, vt: newVT(100, 39), state: "idle", steady: "idle", started: time.Now()}
	c.typed.put("make the shop search better")
	h.kids = []*child{c}
	look := func() (got []string) {
		say := func(what string, tool *Tool) {
			name := "nobody"
			if tool != nil {
				name = tool.Name
			}
			got = append(got, what+" "+name)
		}
		h.front = nil
		say("the prompt is for", h.leads())
		h.front = c
		say("parts go to", h.rank(tests, "medium", claude)[0].tool)
		say("checks go to", h.reviewer(claude))
		say("at a limit", h.successor(claude))
		say("the prompt is by", h.writer(claude))
		say("suggested is", h.clearer(c))
		var others []string
		for _, r := range h.carriers(claude, nil) {
			others = append(others, strings.TrimPrefix(r.label, "Continue in "))
		}
		return append(got, "to choose from "+strings.Join(others, ", "), "tests by "+h.set.prefers(h.cwd, "tests"),
			"gets work back "+strconv.FormatBool(h.regains(codex)), "goes on after a limit "+strconv.FormatBool(!h.tells(codex)))
	}
	free := []string{"the prompt is for Codex", "parts go to Codex", "checks go to Codex", "at a limit Codex", "the prompt is by Codex", "suggested is Codex",
		"to choose from Codex, Antigravity", "tests by codex", "gets work back true", "goes on after a limit true"}
	kept := []string{"the prompt is for Claude Code", "parts go to Claude Code", "checks go to Antigravity", "at a limit Antigravity", "the prompt is by Antigravity", "suggested is Antigravity",
		"to choose from Antigravity, Codex", "tests by ", "gets work back false", "goes on after a limit false"}
	for i, want := range [][]string{free, kept, free} {
		if i > 0 {
			h.spare(codex)
		}
		if got := look(); !slices.Equal(got, want) {
			t.Errorf("step %d:\n%q, want\n%q", i, got, want)
		}
		if s := loadSettings(); s.spares(codex) != (i == 1) || s.spares(claude) {
			t.Errorf("step %d: the file has %q", i, s.Spared)
		}
	}
	// Who has written the last prompt is suggested for the next one.
	h.set.Way = "agy"
	if by, said := h.writer(claude), h.clearer(c); by != antigravity || said != antigravity {
		t.Errorf("after a prompt by Antigravity the next one is by %s, and the menu suggests %s", by.Name, said.Name)
	}
	h.set.Way = ""

	h.spare(codex)
	for _, c := range h.rank(tests, "medium", claude) {
		if c.tool == codex {
			t.Error("it is among those that agentglide chooses from")
		}
	}
	if list := h.choices(tests, "medium", claude); list[len(list)-1].tool != codex {
		t.Errorf("the user cannot choose it: %q", names(list))
	}
	// Ways with it are there for a prompt, after all others, and none of them is kept
	// for the next time.
	ways := func() (out []string) {
		for _, p := range h.plans(claude) {
			out = append(out, p.String())
		}
		return out
	}
	if got := ways(); !slices.Equal(got, []string{"agy", "agy+codex", "codex", "codex+agy"}) {
		t.Errorf("a prompt can go by %q", got)
	}
	h.set.Way = "codex"
	h.improve("a better search")
	if got := h.card.art(h.tty.theme, 90); !strings.Contains(paintAll(got[1]), "Antigravity") || strings.Contains(paintAll(got[1]), "Codex") {
		t.Errorf("at first the prompt goes by %q", paintAll(got[1]))
	}
	// Without another tool the one in front does it itself.
	h.signedOut[antigravity] = true
	if got := ways(); !slices.Equal(got, []string{"claude", "claude+codex", "codex"}) {
		t.Errorf("with only two tools it can go by %q", got)
	}
	if h.wish = nil; h.clearer(c) != nil || h.successor(claude) != nil || h.reviewer(claude) != nil {
		t.Error("it suggests a tool that the user keeps for themselves")
	}
	// The one in front can be kept too: then nothing goes to its smaller models.
	h.signedOut[antigravity] = false
	h.spare(claude)
	if got := h.rank(tests, "medium", claude); len(got) == 0 || slices.ContainsFunc(got, func(c candidate) bool { return c.tool != antigravity }) {
		t.Errorf("parts go to %q", names(got))
	}
	h.spare(antigravity)
	if r := h.whoDoes(tests, claude); r.right != "stays in Claude Code" {
		t.Errorf("with all of them kept: %q", r.right)
	}
}

// What a tool has from agentglide goes to another one when the user keeps it for
// themselves. From then on it gets work only when they choose it.
func TestKeepingATool(t *testing.T) {
	t.Parallel()
	s := shares(t, "claude", "LINGER=2s")
	s.set("codex-helper", "slow", "1")
	s.send("give away tests normal small cart tests: make y.txt and wait\r")
	s.see("Codex: cart tests 0:0")
	s.menu("Auto mode")
	s.see("● Claude Code   ● Codex   ● Antigravity")
	s.pick("Tools")
	s.see("Which tools may agentglide use by itself?")
	s.pick("Codex")
	s.see("only when you choose it", "●── off", "Codex stops, and “cart tests” goes on without it")
	has(t, read(t, s.home+"/.agentglide/settings.json"), `"spared":["codex"]`)
	s.send("\x1b")
	s.see("● Claude Code   ○ Codex   ● Antigravity")
	if s.at() != "Tools" {
		t.Errorf("back in auto mode the cursor is on %q", s.at())
	}
	s.send("\x1b")
	s.see(inMenu, "for you only")
	s.send("\x1b")
	s.until("nobody else has done it", func(string) bool { return strings.Contains(s.told("claude"), "Antigravity has done “cart tests”") })
	has(t, s.call("agy-helper", 0), "Codex had begun with this and had to stop")
	s.see("claude did: give away tests")

	s.send("give away tests normal small more tests: make x.txt and wait\r")
	s.until("somebody else has it", func(string) bool { return strings.Contains(s.told("claude"), "Antigravity has done “more tests”") })

	// At a limit the other one goes on, though this one has more left.
	s.set("agy", "used", "60")
	s.set("claude", "used", "100")
	s.set("claude", "reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
	s.send("make a.txt\r")
	s.see("Claude Code has reached its limit", "Auto mode: Antigravity takes over in")
	s.see("agy did: the rest of the work")
	if n := strings.Count(read(t, s.home+"/codex-helper.args"), "\n----\n"); n != 1 || exists(s.home+"/codex.args") {
		t.Errorf("Codex was opened by itself, as a helper %d times", n)
	}
	s.menu("Codex") // now the user wants it
	s.see("What should Codex do?")
	s.pick("Continue my work")
	s.see("codex did: the rest of the work")
}

// When no other tool may do it, the one that has given the part away does the rest.
func TestKeepingAllTools(t *testing.T) {
	t.Parallel()
	s := opens(place(t), `{"greeted":true,"auto":true,"spared":["claude","agy"]}`, "claude")
	s.set("codex-helper", "slow", "1")
	s.send("give away tests normal small cart tests: make y.txt and wait\r")
	s.see("Codex: cart tests 0:0")
	s.menu("Auto mode")
	s.see("○ Claude Code   ● Codex   ○ Antigravity")
	s.pick("Tools")
	s.see("Which tools may agentglide use by itself?")
	s.pick("Codex")
	s.see("Codex stops, and “cart tests” goes on without it")
	s.until("it was not told to do the rest", func(string) bool {
		return strings.Contains(s.told("claude"), "Nobody could finish “cart tests”.") && strings.Contains(s.told("claude"), "Do the rest yourself.")
	})
	s.send("\x1b")
	s.see("○ Claude Code   ○ Codex   ○ Antigravity", "stays in Claude Code")
	if exists(s.home + "/agy-helper.args") {
		t.Error("a tool was opened that the user keeps for themselves")
	}
}

// Work that the user has taken elsewhere does not go back to it by itself.
func TestNoWayBackToAKeptTool(t *testing.T) {
	t.Parallel()
	s := opens(place(t), `{"greeted":true,"auto":true,"spared":["claude"]}`, "claude", "LINGER=1s")
	s.send("make a.txt\r")
	s.see("claude did: make a.txt")
	s.menu("Codex")
	s.see("What should Codex do?")
	s.hasnt("goes on when it is done")
	s.pick("Continue my work")
	s.see("codex did: the rest of the work", "Claude Code is paused")
	lacks(t, s.call("codex", 0), "by itself")
	time.Sleep(3 * time.Second)
	s.see("codex did: the rest of the work", "Claude Code is paused")
	s.hasnt("Back to")
	s.menu("Claude Code")
	s.see("Claude Code is paused")
	s.pick("Continue my work")
	s.see("claude did: the rest of the work")
}
