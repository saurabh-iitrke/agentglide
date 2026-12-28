package main

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestKindsWithTheSameName(t *testing.T) {
	for _, p := range []struct {
		a, b string
		same bool
	}{
		{"tests", "Test", true}, {"unit tests", "tests", true}, {"page styles", "styles of the page", true}, {"pages and styles", "page style", true},
		{"docs", "tests", false}, {"database migration", "migrations", true}, {"", "tests", false}, {"the docs", "docs", true}, {"api-client", "API client", true},
	} {
		if sameKind(p.a, p.b) != p.same || sameKind(p.b, p.a) != p.same {
			t.Errorf("%q and %q: want %v", p.a, p.b, p.same)
		}
	}
	for name, want := range map[string]string{"page layout": design, "code review": checking, "finding call sites": reading, "payment webhooks": "", "UI polish": design, "build scripts": "", "threads": "",
		"checkout": "", "uint parsing": "", "email verification": "", "store locations": "", "searching the code": reading, "product reviews": ""} {
		if got := skillFor(name); got != want {
			t.Errorf("%q takes %q, want %q", name, got, want)
		}
	}
}

// What a project's files say about the work in it, and what the tools say after that.
func TestKindsOfAProject(t *testing.T) {
	h := bench(t, nil)
	h.cwd = repo(t)
	for _, f := range []string{"src/Shop.tsx", "src/shop.test.ts", "migrations/001.sql", "docs/start.md", "node_modules/x/readme.md"} {
		write(t, h.cwd+"/"+f, "x\n")
	}
	write(t, h.cwd+"/.gitignore", "node_modules\n")
	name := func(list []kind) (out []string) {
		for _, k := range list {
			out = append(out, k.Name)
		}
		return out
	}
	if got := name(survey(h.cwd)); !slices.Equal(got, []string{"tests", "pages and styles", "database", "docs"}) {
		t.Errorf("the files say %q", got)
	}
	exec.Command("rm", "-rf", h.cwd+"/.git").Run()
	if got := name(survey(h.cwd)); !slices.Contains(got, "database") {
		t.Errorf("without git the files say %q", got)
	}

	now := time.Now().Unix()
	piece{Tool: "codex", What: "webhooks", Kind: "payment webhooks", Need: 53, For: "claude", Began: now - 90, Ended: now, End: itsDone, Folder: h.cwd}.keep()
	for _, k := range []kind{writing, proving} { // steps of agentglide's own
		piece{Tool: "codex", What: "a prompt", Kind: k.Name, Need: k.Need, For: "claude", Began: now - 90, Ended: now, End: itsDone, Folder: h.cwd}.keep()
	}
	piece{Tool: "codex", What: "a page", Kind: "mail templates", Need: 45, For: "claude", Began: now - 90, Ended: now, End: itsDone, Folder: "/elsewhere"}.keep()
	h.learnKinds()
	(<-h.later)()
	if got := name(h.scope()); !slices.Equal(got, []string{"payment webhooks", "tests", "pages and styles", "database", "docs"}) {
		t.Errorf("the menu shows %q", got)
	}
	h.pieces = []*piece{{Tool: "codex", Kind: "unit tests", Need: 24}, {Tool: "codex", Kind: "import of old orders", Need: 45}, {Tool: "codex", Kind: aCheck}, {Tool: "codex", Kind: writing.Name, Need: writing.Need}}
	if got := name(h.scope()); !slices.Equal(got, []string{"import of old orders", "unit tests", "payment webhooks", "pages and styles", "database", "docs"}) {
		t.Errorf("after some work the menu shows %q", got)
	}
	// A tool is told what they are called, and says how hard a part is.
	has(t, shareText(h.run), "Kinds of work here so far: payment webhooks, tests, ", "your own for a new one")
	if k := h.kindOf("Unit test", "hard"); k.Name != "unit tests" || k.Need != 53 {
		t.Errorf("%+v", k)
	}
	if k := h.kindOf("Checkout page layout", "normal"); k != (kind{"checkout page layout", 49, design}) {
		t.Errorf("%+v", k)
	}
	if k := h.kindOf("", "whatever"); k.Name != "other work" || k.Need != 45 {
		t.Errorf("%+v", k)
	}
}

// The user's choices are kept for each project.
func TestChoicesForKinds(t *testing.T) {
	h := bench(t, nil)
	h.set.choose("/a", "tests", "agy")
	h.set.choose("/a", "docs", keeps)
	h.set.choose("/b", "tests", "codex")
	s := loadSettings()
	for _, p := range [][3]string{{"/a", "unit tests", "agy"}, {"/a", "docs", keeps}, {"/b", "tests", "codex"}, {"/b", "docs", ""}, {"/c", "tests", ""}} {
		if got := s.prefers(p[0], p[1]); got != p[2] {
			t.Errorf("%s in %s: %q, want %q", p[1], p[0], got, p[2])
		}
	}
	s.choose("/a", "unit tests", "claude") // in place of the one for tests
	if len(s.Prefer["/a"]) != 2 || s.prefers("/a", "tests") != "claude" {
		t.Errorf("%v", s.Prefer)
	}
	s.choose("/b", "tests", "")
	if _, ok := loadSettings().Prefer["/b"]; ok {
		t.Error("a folder without choices is still there")
	}
}

// What agentglide suggests goes by how things stand.
func TestAdvice(t *testing.T) {
	h := bench(t, map[*Tool]float64{claude: 20, codex: 10, antigravity: 10})
	said := func() (out []string) {
		for _, r := range h.advice() {
			out = append(out, r.label)
		}
		return out
	}
	if got := said(); len(got) != 0 {
		t.Errorf("at the start it suggests %q", got)
	}
	c := &child{tool: claude, vt: newVT(100, 39), state: "idle", steady: "idle", started: time.Now()}
	h.kids, h.front = []*child{c}, c
	write(t, h.run+"/x.jsonl", "")
	writeJSON(sessionPath(h.run, claude), SessionRef{"1", h.run + "/x.jsonl"})
	if got := said(); len(got) != 0 {
		t.Errorf("when all is well it suggests %q", got)
	}
	c.typed.put("make the shop search better")
	if got := said(); !slices.Equal(got, []string{"Improve what you typed"}) {
		t.Errorf("for a rough request it suggests %q", got)
	}
	h.unchecked = 2
	if got := said(); !slices.Equal(got, []string{"Improve what you typed", "Check the changes"}) {
		t.Errorf("%q", got)
	}
	writeJSON(usagePath(claude), Usage{Updated: time.Now().Unix(), Windows: []Window{{Name: "5h", Used: 94, ResetsAt: time.Now().Add(time.Hour).Unix()}}})
	if got := said(); len(got) != mostAdvice || !strings.HasPrefix(got[0], "Continue in ") {
		t.Errorf("near the limit it suggests %q", got)
	}
	h.set.Auto = true // then that happens by itself
	if got := said(); strings.HasPrefix(got[0], "Continue in ") {
		t.Errorf("in auto mode it suggests %q", got)
	}
	k := &child{tool: codex, vt: newVT(100, 39), state: "blocked", steady: "blocked", started: time.Now(), piece: &piece{What: "tests for the cart"}}
	h.kids = append(h.kids, k)
	h.wish = &wish{lead: claude, rough: "make it", stage: wishReady}
	if got := said(); !slices.Equal(got, []string{"Answer Codex", "Your prompt is ready"}) {
		t.Errorf("what waits for the user comes first: %q", got)
	}
}

// Files that have changed since somebody looked for mistakes.
func TestCountingWhatIsNotChecked(t *testing.T) {
	h := bench(t, nil)
	h.cwd = repo(t)
	write(t, h.cwd+"/before.txt", "changed before agentglide was opened\n")
	h.reviewed = Snapshot(h.cwd)
	c := &child{tool: claude, vt: newVT(100, 39), state: "idle"}
	h.kids, h.front = []*child{c}, c
	write(t, h.run+"/x.jsonl", "")
	writeJSON(sessionPath(h.run, claude), SessionRef{"1", h.run + "/x.jsonl"})
	look := func(want int) {
		t.Helper()
		h.looked = time.Time{}
		h.lookAround()
		(<-h.later)()
		if h.unchecked != want {
			t.Errorf("%d files, want %d", h.unchecked, want)
		}
	}
	look(0)
	write(t, h.cwd+"/a.txt", "a\n")
	write(t, h.cwd+"/b/b.txt", "b\n")
	look(2)
	h.reviewed, h.reviewedAt = Snapshot(h.cwd), time.Now()
	look(0)
}
