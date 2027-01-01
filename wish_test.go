package main

import (
	"fmt"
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
	s.see("Improve a prompt", "make the shop search better", "● Codex", "makes it clear", "○ Nobody", "checks it", "● Claude Code", "does the work", "enter make it clear")
	s.send("\r")
	s.see("Codex makes your prompt clear", "“make the shop search better”", "You hear when it is ready")
	args := s.call("codex-helper", 0)
	has(t, args, "--sandbox\nread-only", "--ask-for-approval\nnever", "turn a rough request of the user's into a prompt that Claude Code can follow",
		"in the user's own words:\n\n“make the shop search better”", "you change no file")
	s.send("\x1b")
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
// 0.4.0 kept in the settings only which tools do it.
func TestPromptChecked(t *testing.T) {
	t.Parallel()
	s := opens(place(t), `{"greeted":true,"way":"codex+agy"}`, "claude")
	s.says("codex-helper", secondDraft, "**<prompt>**\nGoal: a search field at the top\nDone when: npm test passes\n</prompt>")
	s.says("agy-helper", "<prompt>\nGoal: a search field that finds names\nContext: src/List.tsx has the list\nDone when: npm test passes\n</prompt>\n<changes>\n- The list is in src/List.tsx\n</changes>",
		"<prompt>\nGoal: a search field at the top\nDone when: npm test passes\n</prompt>\n<changes>\n</changes>")
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want", "● Codex", "GPT-6.2-Sol · medium", "● Antigravity", "checks it", "Gemini Neon · high")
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

// A wrong answer is not the end of it: the user can go back to every question, from the
// next one, while the writer works with the answers, and when the prompt is ready.
func TestAnswerGivenAgain(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	draft := func(goal string) string {
		return strings.Replace(secondDraft, "a search field that finds names", goal, 1)
	}
	s.says("codex-helper", firstDraft, draft("the first try"), draft("the second try"), draft("the third try")+
		"\n<questions>\n1. Should it look into the descriptions too?\n- only names\n</questions>") // which the user has said already
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a better search\r")
	s.see("Codex asks you", "1 of 2", "names and descriptions   suggested")
	s.hasnt("Your answers", "←", "→")
	s.pick("only names")
	s.see("Codex asks you", "2 of 2", "Which place?", "Your answers", "1  Should it look into the descriptions too?   only names", "← question 1   enter choose   esc later")

	s.send("\x1b[D")
	s.see("Change your answer", "1 of 2", "   names and descriptions   suggested", "▌ ✓  only names", "→ question 2   enter choose   esc back")
	s.send("\x1b")
	s.see("Codex asks you", "2 of 2")
	s.send("\x1b[D")
	s.see("Change your answer")
	s.send("\x1b[D") // there is nothing before it
	time.Sleep(settled)
	s.see("1 of 2", "Change your answer")
	s.send("\x1b[C")
	s.see("Codex asks you", "2 of 2")
	s.pick("1")
	s.see("Change your answer")
	s.pick("names and descriptions")
	s.see("Codex asks you", "2 of 2", "descriptions too?   names and descriptions")

	s.set("codex-helper", "slow", "1")
	s.pick("Write your answer")
	s.see("enter answer")
	s.send("at the top\r")
	s.see("Codex makes your prompt clear", "← change an answer   ctrl + c stop   esc close")
	s.hasnt("goes in next", "Your answers", "▌")
	s.send("\x1b[D")
	s.see("Your answers", "descriptions too?   names and descriptions", "2  Which place?", "at the top", "enter change   esc back")
	s.send("\x1b")
	s.see("Codex makes your prompt clear")
	s.send("\x1b[D")
	s.see("Your answers")
	s.pick("2")
	s.see("Change your answer", "2 of 2", "▌ ✓  Write your answer   “at the top”")
	s.send("\r")
	s.see("Which place?", "enter answer", "at the top")
	s.send("\x15at the bottom\r")
	s.see("Codex makes your prompt clear", "Your new answer goes in next.")
	s.unset("codex-helper", "slow")
	s.see("Your prompt is ready", "Goal         the second try")
	told := s.session(codex)
	has(t, told, "Which place?\\nat the top\\n", "Which place?\\nat the bottom (the user has changed this, before it was “at the top”)", "Goal: the first try")
	lacks(t, told, "only names (", "descriptions too?\\nonly names")

	s.send("\x1b[D")
	s.see("Your answers", "at the bottom")
	s.send("\x1b")
	s.see("Your prompt is ready")
	s.pick("Change an answer")
	s.see("Your answers", "▌ 1  Should it look into the descriptions too?   names and descriptions", "2  Which place?", "at the bottom", "enter change   esc back")
	s.pick("1")
	s.see("Change your answer", "1 of 2", "▌ ✓  names and descriptions")
	s.send("\x1b")
	s.see("Your answers", "enter change")
	s.pick("1")
	s.see("Change your answer")
	time.Sleep(settled)
	s.send("\r") // the same again changes nothing
	s.see("Your prompt is ready", "the second try")
	s.pick("Change an answer")
	s.pick("1")
	s.see("Change your answer")
	s.pick("only names")
	s.see("Your prompt is ready", "Goal         the third try")
	has(t, s.session(codex), "only names (the user has changed this, before it was “names and descriptions”)", "Goal: the second try")
	s.opened("codex-helper", 1)
	s.pick("Send it to Claude Code")
	s.see("claude did: Goal: the third try")
	lacks(t, s.session(claude), "Asked “") // all of it is in the prompt
}

// A check of a prompt that goes by the wrong answer helps nobody. It ends, and what comes
// of the right one is checked.
func TestAnswerGivenAgainDuringTheCheck(t *testing.T) {
	t.Parallel()
	s := opens(place(t), `{"greeted":true,"way":"codex+agy"}`, "claude")
	s.says("codex-helper", "<prompt>\nGoal: a search field that finds all\n</prompt>\n<questions>\n1. Should it look into the descriptions?\n- names and descriptions\n- only names\n</questions>", secondDraft)
	s.set("agy-helper", "slow", "1")
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a better search\r")
	s.see("Codex asks you", "Should it look into the descriptions?")
	s.pick("names and descriptions") // so the prompt can stay as it is
	s.see("Antigravity checks your prompt", "← change your answer   ctrl + c stop")
	has(t, s.call("agy-helper", 0), "Goal: a search field that finds all", "the user said: “names and descriptions”")
	s.send("\x1b[D") // there is only one
	s.see("Change your answer", "▌ ✓  names and descriptions")
	s.pick("only names")
	s.gone("Change your answer")
	s.see("Antigravity checks your prompt")
	has(t, s.call("agy-helper", 1), "Goal: a search field that finds names", "Asked “Should it look into the descriptions?”, the user said: “only names”")
	has(t, s.session(codex), "Should it look into the descriptions?\\nonly names\\n")
	s.says("agy-helper", secondDraft+"\n<changes>\n</changes>")
	s.unset("agy-helper", "slow")
	s.see("Your prompt is ready", "finds names", "Antigravity has checked it. Nothing had to be changed.", "Change your answer", "“only names”")
	s.opened("codex-helper", 1)
	s.opened("agy-helper", 2)
	s.pick("Change your answer")
	s.see("▌ ✓  only names")
}

// While a tool works on a prompt there is nothing to choose, only light that runs through
// dots. It can be stopped, and then what was there before comes back.
func TestNothingToChooseWhileItWorks(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.says("codex-helper", firstDraft, secondDraft)
	s.set("codex-helper", "slow", "1")
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a better search\r")
	light := func() string { // the dots with their colours
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, l := range s.vt.grid[s.vt.on] {
			if slices.ContainsFunc(l, func(c cell) bool { return c.text == "⠶" }) {
				return fmt.Sprint(l)
			}
		}
		return ""
	}
	works := func(title string) {
		t.Helper()
		s.see(title, "You can close this. You hear when it is ready.", "ctrl + c stop   esc close")
		s.hasnt("▌", "enter")
		for range 3 {
			at := light()
			s.until("the light does not run", func(string) bool { return at != "" && light() != at })
		}
	}
	works("Codex makes your prompt clear")
	s.send("\r") // which chooses nothing
	time.Sleep(settled)
	s.see("Codex makes your prompt clear")
	for range 2 { // people press it more than once, and their words must stay
		s.send("\x03")
		time.Sleep(150 * time.Millisecond)
	}
	s.see("Improve a prompt", "You have stopped it.", "a better search", "enter make it clear")
	time.Sleep(settled)
	s.see("a better search")
	s.hasnt("on your prompt")

	s.says("codex-helper", firstDraft, secondDraft)
	s.unset("codex-helper", "slow")
	s.send(" in the shop\r")
	s.see("1 of 2")
	s.pick("only names")
	s.see("2 of 2")
	s.set("codex-helper", "slow", "1")
	s.pick("Write your answer")
	s.see("enter answer")
	s.send("at the top\r")
	works("Codex makes your prompt clear")
	s.send("\x03")
	s.see("Your prompt is ready", "You have stopped it. This is the prompt from before.", "Goal         a better search", "Change an answer", "you gave 2")

	s.set("agy-helper", "slow", "1")
	s.pick("Let Antigravity check it")
	works("Antigravity checks your prompt")
	s.send("\x03")
	s.see("Your prompt is ready", "You have stopped it. So the prompt is not checked.", "Let Antigravity check it")

	// Only when the tool asks something is there an answer to give, and then the same card
	// comes back.
	s.says("agy-helper", "<prompt>\nGoal: a better search\n</prompt>\n<changes>\n</changes>")
	s.set("agy-helper", "asks", "1")
	s.unset("agy-helper", "slow")
	s.pick("Let Antigravity check it")
	s.see("Antigravity checks your prompt", "your turn", "▌ ●  Answer Antigravity   it asks you something", "enter choose   ctrl + c stop")
	s.hasnt("You can close this")
	s.pick("Answer Antigravity")
	s.see("agy-helper ASKS: may I?")
	s.send("y")
	s.see("Your prompt is ready", "Antigravity has checked it. Nothing had to be changed.")
	s.pick("Send it to Claude Code")
	s.see("claude did: Goal: a better search")
	has(t, s.session(claude), "In my own words: “a better search in the shop”", "Asked “Which place?”, I say: “at the top”")
	s.opened("claude", 1)
}

// Nobody begins with a part of the work that has been taken back while somebody was being
// found for it.
func TestErrandTakenBack(t *testing.T) {
	h := bench(t, map[*Tool]float64{claude: 10, codex: 10, antigravity: 10})
	e := &errand{ID: "1", Title: "a prompt", kind: writing, then: func(*child, string) { t.Error("somebody has an answer") }}
	h.cancel(nil)
	h.cancel(e)
	if h.give(e); len(h.kids) > 0 {
		t.Errorf("%s has begun with it", h.kids[0].tool.Name)
	}
}

// Who makes it clear, and with which model, the user chooses under the text. That is kept.
func TestWhoMakesItClear(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	set := func() string { return read(t, s.home+"/.agentglide/settings.json") }
	s.menu("Improve a prompt")
	s.see("● Codex", "makes it clear", "GPT-6.2-Sol · medium", "○ Nobody", "checks it", "● Claude Code", "does the work", "↓ choose tools")
	s.send("a better search\x1b[B\r")
	s.see("Who makes your prompt clear?", "▌ ✓  agentglide chooses   Codex now, it uses less than Antigravity", "Big 6 · high", "GPT-6.2-Sol · medium", "Gemini Neon · high")
	s.pick("Antigravity")
	s.see("Model for Antigravity", "Only to make prompts clear.", "▌ ✓  Gemini Neon", "Team (Carbon)", "Claude Big")
	time.Sleep(settled)
	s.send("\x1b[D\r") // with less effort
	s.see("● Antigravity", "Gemini Neon · low", "a better search", "enter make it clear")
	has(t, set(), `"hands":{"prompt":{"tool":"agy","model":"gemini-4-neon","effort":"low"}}`)
	s.set("agy-helper", "slow", "1")
	s.send("\r")
	s.see("Antigravity makes your prompt clear")
	has(t, s.call("agy-helper", 0), "--model\ngemini-4-neon-low", "“a better search”")
	s.send("\x03")
	s.see("Improve a prompt", "You have stopped it.", "a better search")
	s.send("\x1b")
	s.see(inMenu)
	s.hasnt("on your prompt")

	s.pick("Improve a prompt")
	s.see("● Antigravity", "Gemini Neon · low")
	s.send("\t\r")
	s.see("▌ ✓  Antigravity", "✦  agentglide chooses   Codex now")
	s.pick("agentglide chooses")
	s.see("Improve a prompt", "● Codex", "GPT-6.2-Sol · medium")
	lacks(t, set(), "hands")
	s.opened("codex-helper", 0)
}

// The list says why agentglide takes somebody, and it says what is true.
func TestWhyThatOne(t *testing.T) {
	for _, p := range []struct {
		claude, codex, agy float64 // how much is used
		lead, check        *Tool
		want               string
	}{
		{10, 10, 10, nil, nil, "Claude Code now, it uses less than Codex"},
		{60, 10, 10, nil, nil, "Codex now, it uses less than Antigravity"},
		{10, 10, 10, claude, nil, "Codex now, it uses less than Antigravity"},
		{10, 10, 10, codex, nil, "Claude Code now, it uses less than Antigravity"},
		{10, 10, 10, claude, codex, "Antigravity now, nobody else can"},
		{10, 85, 10, claude, nil, "Antigravity now, it has more left than Codex"},
		{100, 10, 100, codex, nil, "Codex now, nobody else can"},
		{100, 100, 100, nil, nil, "nobody has room now"},
	} {
		h := bench(t, map[*Tool]float64{claude: p.claude, codex: p.codex, antigravity: p.agy})
		if p.check != nil {
			h.set.Hands = map[string]hand{proving.Name: {Tool: p.check.ID}}
		}
		w := &wish{lead: p.lead}
		h.hands(w)
		h.who(&card{}, w, 0, func() {})
		if got := h.card.list[0].note; got != p.want {
			t.Errorf("with %v, %v and %v used, %v at work and %v to check it, the list says %q, want %q", p.claude, p.codex, p.agy, p.lead, p.check, got, p.want)
		}
	}
}

// One that cannot do it now is not taken, and the card says why.
func TestChosenToolAtItsLimit(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.set("agy", "used", "100")
	opens(s, `{"greeted":true,"hands":{"prompt":{"tool":"agy","model":"gemini-4-neon","effort":"low"}}}`, "claude")
	s.menu("Improve a prompt")
	s.see("Antigravity has reached its limit, so it does not make this one clear.", "● Codex", "GPT-6.2-Sol")
	s.send("\t\r")
	s.see("Who makes your prompt clear?", "✓  Antigravity", "back at")
	if s.at() != "agentglide chooses" {
		t.Errorf("the cursor is on %q", s.at())
	}
	s.send("\x1b")
	s.see("esc back to your text")
	s.send("\x1b")
	s.see("↓ choose tools")
	s.says("codex-helper", secondDraft)
	s.send("a better search\r")
	s.see("Your prompt is ready")
	has(t, read(t, s.home+"/.agentglide/settings.json"), `"tool":"agy"`) // the next time it can again
}

// Without a tool open nobody knows who will do the work. The user says it when the prompt
// is ready.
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
	s.see("Say in your own words what you want", "● Codex", "○ You choose", "who does the work", "when it is ready")
	s.send("a better search\r")
	s.see("Your prompt is ready", "You choose", "Who does the work?", "▌ ●  Claude Code", "●  Codex", "●  Antigravity", "Change something")
	asked := s.call("codex-helper", 0)
	has(t, asked, "You do one part of the work of another tool, which works in this folder", "into a prompt that another tool can follow without guessing")
	lacks(t, asked, "Claude Code")
	s.send("\x1b")
	s.see("Start something new", "▌ ●  Your prompt is ready")
	s.pick("Your prompt is ready")
	s.see("Who does the work?")
	s.pick("Antigravity")
	s.see("agy did: Goal: a search field")
	has(t, s.call("agy", 0), "--prompt-interactive\nGoal: a search field that finds names", "In my own words: “a better search”")
	s.opened("claude", 1)
	s.send("quit\r")
	s.exit(7)
}

// The user can also say it before. Then the prompt is for that tool.
func TestWorkerFromTheStart(t *testing.T) {
	t.Parallel()
	s := place(t)
	s.says("codex-helper", secondDraft)
	s.start(nil)
	s.see("Start something new", "left")
	for _, id := range []string{"claude", "codex", "agy"} {
		s.until("the models of "+id+" are not known", func(string) bool { return exists(s.home + "/.agentglide/models-" + id + ".json") })
	}
	s.pick("Improve a prompt")
	s.see("○ You choose")
	s.send("a better search\t\t\t\r")
	s.see("Who does the work?", "▌ ✓  Decide later")
	s.pick("Antigravity")
	s.see("Model for Antigravity")
	s.pick("Claude Big")
	s.see("● Antigravity", "does the work", "Claude Big · low", "a better search")
	s.send("\r")
	s.see("Your prompt is ready", "▌ ●  Start Antigravity with it", "Give it to another tool")
	has(t, s.call("codex-helper", 0), "You do one part of the work of Antigravity")
	s.send("\r")
	s.see("agy did: Goal: a search field")
	has(t, s.call("agy", 0), "--model\nclaude-big-low", "In my own words: “a better search”")
}

// A helper that asks something can be the only one that is open. The menu is then like the
// first screen: nothing is there that a tool could go on with.
func TestOnlyAHelperIsOpen(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.send("quit\r")
	s.exit(7)
	s.done = make(chan struct{})
	s.says("codex-helper", secondDraft)
	s.set("codex-helper", "asks", "1")
	s.start(nil)
	s.see("Start something new")
	s.pick("Improve a prompt")
	s.see("○ You choose")
	s.send("a better search\r")
	s.see("Codex makes your prompt clear", "your turn", "▌ ●  Answer Codex   it asks you something", "ctrl + c stop")
	s.hasnt("You can close this")
	s.pick("Answer Codex")
	s.see("Codex asks", "codex-helper ASKS: may I?")
	s.send("\x1b") // later
	s.see("Start something new", "about your prompt “a better search”")
	s.pick("Answer Codex")
	s.see("Codex asks", "prompt “a better search”", "ctrl + space go there")
	s.send(menuKey + menuKey) // both at once: there, and the menu over it
	s.see(inMenu)
	s.send("\x1b")
	s.until("the helper is not in front", func(text string) bool {
		return strings.Contains(text, "codex-helper ASKS: may I?") && !strings.Contains(text, "╭")
	})
	s.menu("Improve a prompt")
	s.see("Codex makes your prompt clear") // one prompt at a time
	s.send("\x1b")
	s.gone("makes your prompt clear")
	s.menu("Antigravity")
	s.see("agy READY")
	lacks(t, s.call("agy", 0), "Codex") // it has not been told of any work
	s.send("make a.txt\r")
	s.see("agy did: make a.txt")
	s.jump()
	s.see("Codex asks", "codex-helper ASKS: may I?")
	s.send("y")
	s.see("Your prompt is ready")
	s.jump()
	s.see("Who does the work?", "you are here")
	s.pick("Antigravity")
	s.see("agy did: Goal: a search field")
	s.opened("agy", 1)
}

// With a tool open the work can go to another one. It is a task of its own, and the open
// one keeps its own work.
func TestPromptForAnotherTool(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.says("codex-helper", secondDraft)
	s.send("make b.txt\r")
	s.see("claude did: make b.txt")
	s.send("make the shop search better")
	s.see("improve this prompt")
	s.menu("Improve what you typed")
	s.see("● Claude Code", "does the work")
	s.send("\x1b[B\x1b[C\x1b[C\r")
	s.see("Who does the work?", "▌ ✓  Claude Code", "you are here")
	s.hasnt("Decide later")
	s.pick("Antigravity")
	s.see("Model for Antigravity")
	s.pick("Gemini Neon")
	s.see("● Antigravity", "does the work", "make the shop search better")
	s.send("\r")
	s.see("Your prompt is ready", "▌ ●  Start Antigravity with it")
	s.pick("Start Antigravity with it")
	s.see("agy did: Goal: a search field")
	has(t, s.call("agy", 0), "In my own words: “make the shop search better”")
	lacks(t, s.session(claude), "a search field")
	s.jump()
	s.see("claude did: make b.txt")
	s.send("make a.txt\r") // nothing is left of what was typed there
	s.see("claude did: make a.txt")
	s.opened("claude", 1)

	s.says("codex-helper", secondDraft)
	s.menu("Improve a prompt")
	s.see("Say in your own words what you want")
	s.send("a better search\r")
	s.see("Send it to Claude Code")
	s.pick("Give it to another tool")
	s.see("Who does the work?", "●  Codex", "●  Antigravity")
	s.hasnt("you are here")
	s.pick("Antigravity") // which is open already
	s.until("it has not got the user's own words", func(string) bool {
		return strings.Contains(s.session(antigravity), "In my own words: “a better search”")
	})
	s.opened("agy", 1)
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
	s.send("\x1b")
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
	type asked struct {
		text    string
		answers []string
	}
	for _, p := range []struct {
		text string
		want []asked
	}{
		{"<questions>\n1. One?\n- a\n- b\n2) **Two?**\n* c\n</questions>", []asked{{"One?", []string{"a", "b"}}, {"Two?", []string{"c"}}}},
		{"<questions>\nWhich colour do you want?\n  - red\n  - blue\n", []asked{{"Which colour do you want?", []string{"red", "blue"}}}},
		{"<questions>\nNone.\n</questions>", nil},
		{"<questions></questions>", nil},
		{"no part of that name?", nil},
		{"<questions>\n1. a?\n2. b?\n3. c?\n4. d?\n</questions>", []asked{{"a?", nil}, {"b?", nil}, {"c?", nil}}},
		{"<questions>\n1. a?\n- 1\n- 2\n- 3\n- 4\n- 5\n</questions>", []asked{{"a?", []string{"1", "2", "3", "4"}}}},
	} {
		if got := questions(p.text); !slices.EqualFunc(got, p.want, func(a *question, b asked) bool { return a.text == b.text && slices.Equal(a.answers, b.answers) }) {
			t.Errorf("%q: %v, want %v", p.text, got, p.want)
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

// A tool that closes right away, such as one that needs an update, is opened only once. The
// next one makes the prompt clear.
func TestPromptToolThatClosesAtOnce(t *testing.T) {
	t.Parallel()
	s := opens(place(t), greeted, "claude")
	s.set("codex-helper", "closes", "1")
	s.says("agy-helper", secondDraft)
	s.send("make the shop search better")
	s.see("ctrl + space improve this prompt")
	s.send(menuKey)
	s.see("Suggested now")
	time.Sleep(settled)
	s.send("\r")
	s.see("Improve a prompt", "● Codex")
	s.send("\r")
	s.see("Your prompt is ready", "Antigravity              Claude Code", "made it clear")
	s.opened("codex-helper", 1)
}
