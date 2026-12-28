package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// bench is a host with all three tools, what they offer and what is left of them.
func bench(t *testing.T, used map[*Tool]float64) *Host {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("PATH", bin+":/usr/bin:/bin") // with git
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENTGLIDE_HOME", t.TempDir())
	week := time.Now().Add(6 * 24 * time.Hour).Unix()
	all := []string{"low", "medium", "high", "xhigh", "max"}
	offers := map[*Tool][]model{
		claude: {{ID: "opus", Name: "Opus 5.6", Levels: all}, {ID: "fable", Name: "Fable 5.2", Levels: all}, {ID: "sonnet", Name: "Sonnet 5.6", Levels: all},
			{ID: "haiku", Name: "Haiku 5.5", Levels: all}, {ID: "old", Name: "Sonnet 5.5", Levels: all, More: true}},
		codex: {{ID: "gpt-6.3-astra", Name: "GPT-6.3-Astra", Levels: all}, {ID: "gpt-6.2-astra", Name: "GPT-6.2-Astra", About: "Previous generation model", Levels: all},
			{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Levels: all}, {ID: "gpt-6-luna", Name: "GPT-6-Luna", Levels: all}},
		antigravity: {{ID: "gemini-4-neon", Name: "Gemini Neon", Levels: all[:4]}, {ID: "gemini-helium", Name: "Gemini Helium", Levels: all[:4]},
			{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Levels: all[:3]}, {ID: "unheard-of", Name: "Something New"}},
	}
	for tool, models := range offers {
		os.WriteFile(filepath.Join(bin, tool.Bin), []byte("#!/bin/sh\n"), 0o755)
		writeJSON(offerPath(tool), offer{Models: models, Own: use{Model: models[0].ID, Effort: "high"}, Updated: time.Now().Unix()})
		writeJSON(usagePath(tool), Usage{Active: pick(tool == antigravity, "Gemini", ""), Updated: time.Now().Unix(), Windows: []Window{
			{Group: pick(tool == antigravity, "Gemini", ""), Name: "5h", Used: used[tool], ResetsAt: time.Now().Add(3 * time.Hour).Unix()},
			{Group: pick(tool == antigravity, "Gemini", ""), Name: "week", Used: 10, ResetsAt: week}}})
	}
	return newHost(t.TempDir(), app, t.TempDir(), nil)
}

func names(list []candidate) (out []string) {
	for _, c := range list {
		out = append(out, strings.TrimSpace(c.name+" "+c.use.Effort))
	}
	return out
}

// Who gets which work: small work goes to small models, demanding work to able ones,
// and nothing to a tool that has hardly anything left.
func TestWhoDoesWhat(t *testing.T) {
	h := bench(t, map[*Tool]float64{claude: 50, codex: 10, antigravity: 10})
	first := func(name, hard, size string, not ...*Tool) string {
		t.Helper()
		list := h.rank(h.kindOf(name, hard), size, claude, not...)
		if len(list) == 0 {
			return ""
		}
		t.Log(name, hard, size, names(list))
		return names(list)[0]
	}
	for _, p := range [][3]string{{"renames", "easy", "GPT-6-Luna medium"}, {"docs", "easy", "GPT-6-Luna medium"}, {"tests", "normal", "GPT-6.2-Sol medium"},
		{"payment webhooks", "normal", "GPT-6.2-Sol medium"}, {"finding things", "normal", "Haiku 5.5 medium"}, {"page styles", "normal", "GPT-6.3-Astra medium"}} {
		if got := first(p[0], p[1], "medium"); got != p[2] {
			t.Errorf("%s work, %s: %s, want %s", p[1], p[0], got, p[2])
		}
	}
	if got := first("code review", "normal", "medium"); !slices.Contains([]string{"GPT-6.3-Astra high", "Gemini Neon high", "Opus 5.6 low", "Sonnet 5.6 high"}, got) {
		t.Errorf("code is checked by %s", got)
	}
	if got := first("payment webhooks", "hard", "medium"); strings.Contains(got, "Luna") || strings.Contains(got, "Sol") || strings.Contains(got, "Haiku") {
		t.Errorf("hard work goes to %s", got)
	}
	if got := first("tests", "normal", "medium", codex); strings.HasPrefix(got, "GPT") {
		t.Errorf("%s has it again", got)
	}
	for _, c := range h.rank(h.kindOf("tests", "normal"), "medium", claude) {
		if c.name == "Something New" || c.use.Model == "old" || c.name == "GPT-6.2-Astra" || c.name == "Claude Sonnet 5.5" {
			t.Errorf("%s %s is not for tests", c.name, c.use.Effort)
		}
	}

	h.set.choose(h.cwd, "tests", "agy")
	for _, name := range []string{"tests", "unit tests"} {
		if got := first(name, "normal", "medium"); !strings.HasPrefix(got, "Gemini") {
			t.Errorf("the user has chosen Antigravity, but %s go to %s", name, got)
		}
	}
	h.set.choose(h.cwd, "tests", "")
	h.set.choose(h.cwd+"/other", "tests", "agy")
	if got := first("tests", "normal", "medium"); strings.HasPrefix(got, "Gemini") {
		t.Errorf("a choice for another project counts here: %s", got)
	}

	h = bench(t, map[*Tool]float64{claude: 10, codex: 60, antigravity: 60})
	if got := first("finding things", "normal", "medium"); got != "Haiku 5.5 medium" {
		t.Errorf("%s searches, though the smallest model of the tool in front has the most room", got)
	}
	h = bench(t, map[*Tool]float64{claude: 50, codex: 97, antigravity: 10})
	if got := first("tests", "normal", "large"); strings.HasPrefix(got, "GPT") {
		t.Errorf("%s would run out in the middle", got)
	}
	h = bench(t, map[*Tool]float64{claude: 100, codex: 100, antigravity: 100})
	if got := first("tests", "normal", "small"); got != "" {
		t.Errorf("nobody has anything left, but it goes to %s", got)
	}
}

// The tool that shares its work does it itself when nobody can do it for less.
func TestNotWorthIt(t *testing.T) {
	h := bench(t, map[*Tool]float64{claude: 0, codex: 95, antigravity: 95})
	lead := h.rank(h.kindOf("tests", "normal"), "small", claude)
	if len(lead) == 0 || lead[0].tool != claude {
		t.Fatalf("the best is %v", names(lead))
	}
	for size, want := range map[string]bool{"small": true, "medium": true} { // Opus has it, and Sonnet does it for less
		if got := h.worthIt(lead[0], size, claude); got != want {
			t.Errorf("%s: %v", size, got)
		}
	}
	dear := candidate{tool: codex, cost: 100}
	if h.worthIt(dear, "medium", claude) {
		t.Error("it costs more than it saves")
	}
}

func TestWhoGoesOn(t *testing.T) {
	h := bench(t, map[*Tool]float64{claude: 100, codex: 20, antigravity: 95})
	if got := h.successor(claude); got != codex {
		t.Errorf("%v goes on", got)
	}
	h = bench(t, map[*Tool]float64{claude: 100, codex: 100, antigravity: 100})
	if got := h.successor(claude); got != nil {
		t.Errorf("%s goes on without anything left", got.Name)
	}
}

// Use is added up over a reset, and a limit that will not last is seen.
func TestMeasure(t *testing.T) {
	h := bench(t, map[*Tool]float64{claude: 10})
	set := func(used float64, resets int64) {
		writeJSON(usagePath(claude), Usage{Updated: time.Now().Unix(), Windows: []Window{{Name: "5h", Used: used, ResetsAt: resets}}})
		h.measure()
	}
	soon := time.Now().Add(2 * time.Hour).Unix()
	set(10, soon)
	p := piece{meter: map[string]limit{"5h": h.used[claude]["5h"]}}
	set(14, soon)
	set(13, soon) // a late reading
	set(3, soon+5*3600)
	p.percent(h.used[claude], h.usage(claude))
	if p.Percent != 7 || p.Limit != "5h" {
		t.Errorf("used %v of %s, want 7 of 5h", p.Percent, p.Limit)
	}
	p = piece{shared: true}
	if p.percent(h.used[claude], h.usage(claude)); p.Limit != "" {
		t.Error("nobody can tell what this one has used")
	}

	now := time.Now()
	set(80, soon)
	h.samples[claude] = []sample{{now.Add(-20 * time.Minute), 60}, {now.Add(-10 * time.Minute), 70}, {now, 80}}
	end := h.emptyAt(claude)
	if in := time.Until(time.Unix(end, 0)).Minutes(); in < 15 || in > 21 {
		t.Errorf("it lasts %.0f more minutes, want about 20", in)
	}
	h.samples[claude] = h.samples[claude][:1]
	if h.emptyAt(claude) != 0 {
		t.Error("one reading says nothing")
	}
}

func TestWorkLog(t *testing.T) {
	t.Setenv("AGENTGLIDE_HOME", t.TempDir())
	now := time.Now().Unix()
	piece{Tool: "codex", Model: "GPT-6.2-Sol", What: "cart tests", Began: now - 90, Ended: now, Limit: "5h", Percent: 4, End: itsDone, Folder: "/a"}.keep()
	piece{Tool: "claude", Model: "Opus 5.6", What: "the cart", Began: now - 5, Ended: now, Tokens: tokens{In: 1500, Out: 700}, End: itsStopped, Folder: "/b"}.keep()
	if n := len(loadWork(time.Unix(now-60, 0), "")); n != 1 {
		t.Errorf("%d pieces in the last minute", n)
	}
	st, err := os.Stat(workPath(time.Now()))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Error("others can read it", st, err)
	}
	all := printSummary("/a", true)
	has(t, all, "The last 7 days, in all folders", "Codex", "1 request", "1 min", "4%", "GPT-6.2-Sol", "cart tests", "the cart", "2k tokens", "stopped")
	if time.Now().Hour() > 0 {
		one := printSummary("/a", false)
		has(t, one, "Today in /a", "cart tests")
		lacks(t, one, "the cart")
	}
	has(t, printSummary("/c", false), "nothing yet")

	old := workPath(time.Now().AddDate(0, -5, 0))
	write(t, old, "{}\n")
	dropOldWork()
	if exists(old) || !exists(workPath(time.Now())) {
		t.Error("the old months are to go, and only they")
	}
}

func TestWorth(t *testing.T) {
	if got := worth("claude-opus-5-6", tokens{In: 1e6, Old: 1e6, Out: 1e5}); got != 4+.4+2 {
		t.Errorf("worth $%v", got)
	}
	if k, _ := knows("claude-sonnet-5-5"); k.rungs[0].index != 29.5 {
		t.Error("Sonnet 5.5 is not Sonnet 5.6")
	}
	for id, want := range map[int]string{5: "5 s", 65: "1 min", 3600: "1 h", 5400: "1 h 30 min"} {
		if got := clock(time.Duration(id) * time.Second); got != want {
			t.Errorf("%d s is %q", id, got)
		}
	}
}

// A tool that closes in the middle of its work still has the model that it used.
func TestModelOfWorkThatIsCutShort(t *testing.T) {
	h := bench(t, nil)
	c := &child{tool: helpers[antigravity], vt: newVT(100, 39), state: "working", started: time.Now(), then: func() {}, piece: &piece{Tool: "agy", What: "tests"}}
	h.kids = []*child{c}
	writeJSON(inUsePath(h.run, c.tool), inUse{use{"gemini-helium-high", "high"}, "Gemini Helium"})
	if m, effort, ok := h.uses(c.tool); !ok || m.Name != "Gemini Helium" || effort != "high" {
		t.Errorf("%q, %q, %v", m.Name, effort, ok)
	}
}

// What is left of a limit that begins again soon can be used, and the menu says until when.
func TestLimitThatBeginsAgainSoon(t *testing.T) {
	now := time.Now()
	soon, later := now.Add(30*time.Minute), now.Add(3*time.Hour)
	a, _, said := scarce(Usage{Updated: now.Unix(), Windows: []Window{{"", "5h", 29, soon.Unix()}}}, false)
	b, _, plainly := scarce(Usage{Updated: now.Unix(), Windows: []Window{{"", "5h", 29, later.Unix()}}}, false)
	if said != "71% left until "+soon.Format("15:04") || plainly != "71% left" || a >= b {
		t.Errorf("%q at %v, %q at %v", said, a, plainly, b)
	}
}
