package main

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const greeted = `{"greeted":true}`

// An answer of a stand-in, in the form that agentglide asks for.
const firstDraft = "I have looked at the shop.\n<prompt>\nGoal: a better search\nContext: src/Shop.tsx has the list\nDone when: npm test passes\n</prompt>\n" +
	"<questions>\n1. Should it look into the descriptions too?\n- names and descriptions\n- only names\n2. Which place?\n</questions>"
const secondDraft = "<prompt>\nGoal: a search field that finds names\nContext: src/Shop.tsx has the list\nDone when: npm test passes\n</prompt>"

func (s *screen) says(tool string, answers ...string) {
	s.set(tool, "says", strings.Join(answers, "\n====\n"))
}

// What the user has typed becomes a clear prompt: another tool looks at the project,
// asks what it cannot know, and only then their own tool begins.
func TestPromptMadeClear(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.says("codex-helper", firstDraft, secondDraft)
	s.set("codex-helper", "slow", "1")
	s.send("make the shop search better")
	s.see("ctrl + space improve this prompt")
	s.send(menuKey)
	s.see("Suggested now", "▌ ●  Improve what you typed   “make the shop search better”")
	time.Sleep(settled)
	s.send("\r")
	s.see("Improve a prompt", "You", "in your words", "Codex", "makes it clear", "Claude Code", "does it", "make the shop search better", "enter make it clear")
	s.send("\r")
	s.see("Codex makes your prompt clear", "“make the shop search better”", "you hear when it is ready")
	args := s.call("codex-helper", 0)
	has(t, args, "--sandbox\nread-only", "--ask-for-approval\nnever", "turn a rough request of the user's into a prompt that Claude Code can follow",
		"in the user's own words:\n\n“make the shop search better”", "you change no file")
	s.pick("Go on working")
	s.gone("makes your prompt clear")
	s.see("● Codex is on your prompt 0:")
	s.hasnt("improve this prompt")
	s.unset("codex-helper", "slow")

	s.see("● Codex has a question for your prompt", "ctrl + space + space to look")
	s.jump()
	s.see("Codex asks you", "1 of 2", "Should it look into the descriptions too?", "names and descriptions   suggested")
	s.pick("only names")
	s.see("2 of 2", "Which place?")
	s.pick("Write your answer")
	s.see("Which place?", "enter answer")
	s.send("at the top\r")
	s.see("Your prompt is ready", "Goal         a search field that finds names", "Done when    npm test passes", "▌ ●  Send it to Claude Code", "Let Antigravity check it")
	has(t, s.session(codex), "Should it look into the descriptions too?\\nonly names", "Which place?\\nat the top", "The prompt so far:")
	s.send("\x1b") // later
	s.gone("Let Antigravity check it")
	s.see("● Your prompt is ready", "ctrl + space + space to look")
	s.opened("codex-helper", 1)

	s.jump()
	s.see("Send it to Claude Code")
	s.pick("Send it to Claude Code")
	s.see("claude did: Goal: a search field")
	got := s.session(claude)
	has(t, got, "Done when: npm test passes\\n\\nIn my own words: “make the shop search better” Where the two differ, my own words count.")
	lacks(t, got, "betterGoal", "search bettermake") // what was typed is not in the way any more
	s.hasnt("prompt is ready", "improve this prompt")
	s.send(menuKey)
	s.see(inMenu, "free")
	s.hasnt("on your prompt")
	if exists(s.home + "/codex.args") {
		t.Error("the user's own Codex was opened")
	}
}

// A third tool can check the prompt. What the user changes after that is checked again.
func TestPromptChecked(t *testing.T) {
	t.Parallel()
	s := opens(place(t), `{"greeted":true,"way":"codex+agy"}`, "claude")
	s.says("codex-helper", secondDraft, "**<prompt>**\nGoal: a search field at the top\nDone when: npm test passes\n</prompt>")
	s.says("agy-helper", "<prompt>\nGoal: a search field that finds names\nContext: src/List.tsx has the list\nDone when: npm test passes\n</prompt>\n<changes>\n- The list is in src/List.tsx\n</changes>",
		"<prompt>\nGoal: a search field at the top\nDone when: npm test passes\n</prompt>\n<changes>\n</changes>")
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want", "Antigravity", "checks it", "tab who does it")
	s.send("a better search\r")
	s.see("Your prompt is ready", "src/List.tsx has the list", "Antigravity has checked it and changed this:", "- The list is in src/List.tsx", "checked it")
	s.hasnt("check it ")
	has(t, s.call("agy-helper", 0), "check a prompt before Claude Code follows it", "The prompt that Codex has written from it:", "write_file(*)")

	s.pick("Change something")
	s.see("What should be different?", "enter tell Codex")
	s.send("put it at the top\r")
	s.see("Goal         a search field at the top", "Antigravity has checked it. Nothing had to be changed.")
	has(t, s.session(codex), "The user wants this to be different: “put it at the top”")
	s.opened("codex-helper", 1)
	s.opened("agy-helper", 1)

	s.pick("Edit the text")
	s.see("Edit the prompt", "enter done")
	s.send(" and nothing else\r")
	s.see("npm test passes and nothing else")
	s.pick("Send it to Claude Code")
	s.see("claude did: Goal: a search field at the top")
	lacks(t, s.session(claude), "In my own words") // they have changed since
	s.gone("prompt is ready")
}

// Who makes it clear is chosen with tab, and that is kept.
func TestWhoMakesItClear(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.menu("Improve a prompt")
	s.see("tab who does it")
	seen := map[string]bool{}
	for range 6 {
		seen[regexp.MustCompile(`●─[^\n]*\n[^\n]*\n`).FindString(s.text())] = true
		s.send("\t")
		time.Sleep(100 * time.Millisecond)
	}
	if len(seen) != 3 { // each of the two, and Antigravity as a check; the models of Codex are too small for that here
		t.Errorf("%d ways: %v", len(seen), seen)
	}
	s.until("Antigravity cannot be chosen", func(text string) bool {
		if regexp.MustCompile(`You +Antigravity +Claude Code`).MatchString(text) {
			return true
		}
		s.send("\t")
		time.Sleep(100 * time.Millisecond)
		return false
	})
	s.set("agy-helper", "slow", "1")
	s.send("a better search\r")
	s.see("Antigravity makes your prompt clear")
	has(t, read(t, s.home+"/.agentglide/settings.json"), `"way":"agy"`)
	s.pick("Stop it")
	s.gone("makes your prompt clear")
	s.send(menuKey)
	s.see(inMenu)
	s.hasnt("on your prompt")
}

// Without a tool open it begins on the first screen, and ends with the tool that is
// opened with the prompt.
func TestPromptFromTheStart(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.send("quit\r")
	s.exit(7)
	s.done = make(chan struct{})
	s.says("codex-helper", secondDraft)
	s.start(nil)
	s.see("Start something new")
	s.pick("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a better search\r")
	s.see("Your prompt is ready", "Start Claude Code with it", "Start another tool with it")
	s.pick("Start another tool with it")
	s.see("Start which tool with it?", "Codex", "Antigravity")
	s.pick("Antigravity")
	s.see("agy did: Goal: a search field")
	has(t, s.call("agy", 0), "--prompt-interactive\nGoal: a search field that finds names", "In my own words: “a better search”")
	s.send("quit\r")
	s.exit(7)
}

// What can go wrong: the tool that writes it reaches its limit, says nothing that can
// be used, or is closed.
func TestPromptThatFails(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.set("codex-helper", "slow", "1")
	s.says("agy-helper", secondDraft)
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a better search\r")
	s.see("Codex makes your prompt clear")
	s.set("codex", "used", "100") // while it is at work
	s.unset("codex-helper", "slow")
	s.see("Your prompt is ready", "a search field that finds names", "Antigravity")
	has(t, s.call("agy-helper", 0), "turn a rough request of the user's into a prompt that Claude Code")
	s.set("codex", "used", "0")

	s.says("agy-helper", "I do not know what to write.")
	s.pick("Change something")
	s.send("shorter\r")
	s.see("Your prompt is ready", "Antigravity did not give an answer that can be used. This is the prompt", "from before.", "a search field that finds names", "made it clear", "Gemini")
	s.hasnt("GPT-6.2-Sol") // it was Codex at first
	s.pick("Throw it away")
	s.gone("Your prompt is ready")

	// What the user has answered goes with the prompt when nobody works it in.
	s.says("codex-helper", firstDraft, "Sorry.")
	s.says("agy-helper", firstDraft, "Sorry.")
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a good search\r")
	s.see("1 of 2")
	s.pick("only names")
	s.see("2 of 2")
	s.pick("Write your answer")
	s.send("at the top\r")
	s.see("did not give an answer that can be used. This is the prompt", "Goal         a better search")
	s.pick("Send it to Claude Code")
	s.see("claude did: Goal: a better search")
	has(t, s.session(claude), "In my own words: “a good search”", "Asked “Should it look into the descriptions too?”, I say: “only names”", "Asked “Which place?”, I say: “at the top”")
	s.unset("codex-helper", "says")
	s.unset("agy-helper", "says")

	s.says("agy-helper", "Which shop?")
	s.says("codex-helper", "Which shop?")
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("make it better\r")
	s.see("Improve a prompt", "did not give an answer that can be used.", "make it better") // to try again, or to write it in another way
	s.set("codex-helper", "slow", "1")
	s.set("agy-helper", "slow", "1")
	s.send(" and nicer\r")
	s.see("makes your prompt clear", "“make it better and nicer”")
	s.pick("Go on working")
	s.gone("makes your prompt clear")
	s.send("make a.txt\r") // the user's own work goes on
	s.see("claude did: make a.txt")
}

// Without a tool that is free for it, the words of the user are not lost.
func TestPromptThatNobodyCanMakeClear(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("claude", "used", "98")
	s.set("codex", "used", "100")
	s.set("agy", "used", "100")
	opens(s, greeted, "claude")
	s.send("make the shop search better")
	time.Sleep(600 * time.Millisecond)
	s.hasnt("improve this prompt")
	s.menu("Improve a prompt")
	s.see("No tool is free for this now", "“make the shop search better”")
	s.pick("Send your own words to Claude Code")
	s.see("claude did: make the shop search better")
	s.gone("No tool is free")
}

// The user can look at the tool that writes it, and close it there.
func TestPromptWhoseWriterIsClosed(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.set("codex-helper", "slow", "1")
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a better search\r")
	s.see("Codex makes your prompt clear")
	s.send("\x1b")
	s.gone("makes your prompt clear")
	s.menu("Codex")
	s.see("▌ Look at its work")
	time.Sleep(settled)
	s.send("\r")
	s.see("codex-helper READY", "ctrl + space + space to go back")
	s.unset("codex-helper", "slow")
	s.see("codex-helper did:")
	s.send("quit\r")
	s.see("claude READY")
	s.send(menuKey)
	s.see(inMenu)
	s.pick("Your prompt is not ready")
	s.see("Improve a prompt", "a better search", "enter make it clear")
}

// Work for a tool goes before a prompt that only waits for a change.
func TestPromptGivesWay(t *testing.T) {
	t.Parallel()
	s := shares(t, "claude")
	s.says("codex-helper", secondDraft)
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a better search\r")
	s.see("Your prompt is ready")
	s.send("\x1b")
	s.gone("Send it to")
	s.send("give away tests normal small cart tests: make y.txt and wait\r")
	s.see("claude did: give away tests")
	has(t, s.told("claude"), "Codex has done “cart tests”")
	s.opened("codex-helper", 2)
	s.see("Your prompt is ready", "ctrl + space + space to look")
	s.jump()
	s.see("Your prompt is ready", "a search field that finds names")
	s.pick("Change something")
	s.says("codex-helper", "<prompt>\nGoal: another one\n</prompt>")
	s.send("make it another one\r")
	s.see("Goal         another one")
	s.opened("codex-helper", 3) // a new one, which is told everything
	has(t, s.call("codex-helper", 2), "“a better search”", "a search field that finds names", "“make it another one”")
}

// A helper that meets a decision asks the tool that knows the work, and that one says
// what to do.
func TestDecision(t *testing.T) {
	t.Parallel()
	s := shares(t, "claude")
	s.set("codex-helper", "wonders", "Postgres or SQLite? I would take SQLite.")
	s.send("give away database normal small save the cart: make y.txt and wait\r")
	s.see("claude did: give away database")
	has(t, s.told("claude"), "Codex cannot go on with “save the cart” before this is decided:\n\nPostgres or SQLite? I would take SQLite.", "call decide with the part “save the cart”", "Codex has done “save the cart”")
	has(t, s.told("codex-helper"), "Claude Code has decided: Take the first.")
	has(t, read(t, s.home+"/codex-helper.args"), "If something has to be decided that is not said here and is hard to change later, call ask_lead")

	// It has ended its turn, so the question comes as a message. The menu tells what
	// the helper waits for.
	s.set("codex-helper", "wonders", "Round up or down?")
	s.set("claude", "slow", "1")
	s.send("give away database normal small round the prices: make z.txt\r")
	s.unset("claude", "slow")
	s.see("round the prices")
	s.send(menuKey)
	s.see("Working for Claude Code", "round the prices   waits for a decision of Claude Code")
	s.send("\x1b")
	s.until("the question did not arrive", func(string) bool { return strings.Contains(s.session(claude), "Round up or down?") })
	s.auto(false) // then nobody decides, and it goes on by itself
	s.until("it was not told to go on", func(string) bool {
		return strings.Contains(s.told("codex-helper"), "Nobody can decide it now. Take what is easiest to change later")
	})
}

// The same between two tools that have only commands for it.
func TestDecisionWithCommands(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("codex", "used", "100")
	s.set("claude", "used", "100")
	opens(s, autoOn, "agy")
	s.set("agy-helper", "wonders", "Which currency?")
	s.send("give away import normal large old orders: make y.txt and wait\r")
	s.see("agy did: give away import")
	has(t, s.told("agy"), "Antigravity cannot go on with “old orders” before this is decided:\n\nWhich currency?", "agentglide' decide", "Antigravity has done “old orders”")
	has(t, s.told("agy-helper"), "Antigravity has decided: Take the first.")
	has(t, s.call("agy-helper", 0), "agentglide' ask")
}

func TestQuestionsInAnAnswer(t *testing.T) {
	for _, p := range []struct {
		text string
		want []question
	}{
		{"<questions>\n1. One?\n- a\n- b\n2) **Two?**\n* c\n</questions>", []question{{"One?", []string{"a", "b"}}, {"Two?", []string{"c"}}}},
		{"<questions>\nWhich colour do you want?\n  - red\n  - blue\n", []question{{"Which colour do you want?", []string{"red", "blue"}}}},
		{"<questions>\nNone.\n</questions>", nil},
		{"<questions></questions>", nil},
		{"no part of that name?", nil},
		{"<questions>\n1. a?\n2. b?\n3. c?\n4. d?\n</questions>", []question{{"a?", nil}, {"b?", nil}, {"c?", nil}}},
		{"<questions>\n1. a?\n- 1\n- 2\n- 3\n- 4\n- 5\n</questions>", []question{{"a?", []string{"1", "2", "3", "4"}}}},
	} {
		if got := questions(p.text); !slices.EqualFunc(got, p.want, func(a, b question) bool { return a.text == b.text && slices.Equal(a.answers, b.answers) }) {
			t.Errorf("%q: %q", p.text, got)
		}
	}
	for text, want := range map[string]string{
		"first <prompt>old</prompt> and then <prompt>\nnew\n</prompt> end": "new",
		"<prompt>\nnot closed\n<questions>\n1. a?":                         "not closed",
		"<prompt>\ncut off": "cut off",
		"nothing":           "",
	} {
		if got := inside(promptIn, text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// What is worth making clear, and what is not.
func TestRoughRequests(t *testing.T) {
	for text, want := range map[string]bool{
		"make the shop search better":           true,
		"the login is slow, please fix it soon": true,
		"fix the typo in src/cart.ts line 12":   false, // it says where
		"/compact and then go on with it":       false,
		"why is the cart empty after login?":    false,
		"go on":                                 false,
		"yes please do that":                    true,
		"call total() again after the discount": false,
	} {
		if got := rough(text); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

// Claude Code marks what is pasted. The menus name a request by the user's own words.
func TestNameOfAPastedPrompt(t *testing.T) {
	line := func(text string) string {
		return encode(object{"type": "user", "timestamp": "2026-12-27T10:00:00.000Z", "origin": object{"kind": "human"}, "message": object{"content": text}}) + "\n"
	}
	prompt := "Goal: Improve `search` in src/search.js\nDone when: npm test passes"
	for _, p := range []struct{ in, kept, name string }{
		{"\n\n<pasted_content id=\"777b\">\n" + prompt + "\n\n" + ownStart + "the search is bad, make it better" + ownEnd + "\n</pasted_content id=\"777b\">\n",
			prompt + "\n\n" + ownStart + "the search is bad, make it better" + ownEnd, "the search is bad, make it better"},
		{"\n<pasted_content id=\"1\">\n" + prompt + "\n</pasted_content id=\"1\">\n", prompt, "Goal: Improve `search` in src/search.js Done when: npm…"},
		{"what does this mean? <pasted_content id=\"2\">\nan error\n</pasted_content id=\"2\">", "what does this mean? <pasted_content id=\"2\">\nan error\n</pasted_content id=\"2\">", "what does this mean? an error"},
		{"<pasted_content id=\"3\">one</pasted_content id=\"3\"> <pasted_content id=\"4\">two</pasted_content id=\"4\">",
			"<pasted_content id=\"3\">one</pasted_content id=\"3\"> <pasted_content id=\"4\">two</pasted_content id=\"4\">", "one two"},
	} {
		s, err := claude.read(strings.NewReader(line(p.in)), period{})
		if err != nil || len(s.User) != 1 || s.User[0] != p.kept {
			t.Errorf("%q became %q, %v", p.in, s.User, err)
		} else if got := asked(s); got != p.name {
			t.Errorf("%q is called %q, want %q", p.in, got, p.name)
		}
	}
}
