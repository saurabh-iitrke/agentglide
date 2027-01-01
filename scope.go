package main

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// What kinds of work there are is not agentglide's to say: a tool that gives a part of
// its work away describes it in its own words, and says how hard it is. The menu shows
// those that have come up in this project. Before there are any, the project's files
// speak for it.

// kind is a kind of work.
type kind struct {
	Name  string
	Need  float64 // how able a model has to be for it, on the scale of the index in route.go
	Skill string  // what it takes most, if anything
}

// Some models are better than others at these.
const design, reading, checking = "design", "reading", "checking"

// How hard a part of the work is, in the words of the tools, and what that means on
// that scale: much is read well by small models, and only able ones find mistakes.
var levels = []string{"easy", "normal", "hard"}
var needs = map[string][3]float64{"": {24, 45, 53}, design: {24, 49, 53}, reading: {24, 30, 45}, checking: {45, 53, 55}}

var skills = []struct {
	name  string
	words *regexp.Regexp
}{
	{checking, regexp.MustCompile(`(?i)\b(review(ing)?|check(s|ing)?|audit(ing)?|proofread(ing)?|verify(ing)?)\b`)},
	{design, regexp.MustCompile(`(?i)\b(ui|ux|design\w*|pages?|screens?|styl(es?|ing)|css|layouts?|components?|themes?|icons?|animations?|front-?end)\b`)},
	{reading, regexp.MustCompile(`(?i)\b(find(ing)?|searching|research(ing)?|explor(e|ing|ation)|survey|locat(e|ing)|look(ing)? up|read(ing)?)\b`)},
}

func skillFor(words string) string {
	for _, s := range skills {
		if s.words.MatchString(words) {
			return s.name
		}
	}
	return ""
}

// traces are what the files of a project say about the work in it.
var traces = []struct {
	kind
	files *regexp.Regexp
}{
	{kind{"tests", 45, ""}, regexp.MustCompile(`(^|/)(tests?|__tests__|specs?|e2e)/|[._-](test|spec)\.\w+$|(^|/)test_[^/]+\.py$`)},
	{kind{"pages and styles", 49, design}, regexp.MustCompile(`\.(tsx|jsx|vue|svelte|astro|css|scss|html)$`)},
	{kind{"app screens", 49, design}, regexp.MustCompile(`(View|Screen|Activity|Widget|Page)\w*\.(swift|kt|dart)$|\.(xib|storyboard)$`)},
	{kind{"database", 49, ""}, regexp.MustCompile(`(^|/)migrations?/|\.(sql|prisma)$`)},
	{kind{"translations", 24, ""}, regexp.MustCompile(`(^|/)(locales?|i18n|l10n)/|\.(po|arb|xcstrings)$`)},
	{kind{"data and notebooks", 45, ""}, regexp.MustCompile(`\.(ipynb|parquet|csv)$`)},
	{kind{"builds and scripts", 45, ""}, regexp.MustCompile(`(^|/)(Dockerfile|Makefile)$|(^|/)\.github/workflows/|\.(tf|sh)$`)},
	{kind{"docs", 24, ""}, regexp.MustCompile(`(^|/)docs?/|\.(md|mdx|rst)$`)},
}

// survey looks at the names of a project's files.
func survey(cwd string) (out []kind) {
	files := strings.Split(git(cwd, "ls-files", "-co", "--exclude-standard"), "\n")
	if files[0] == "" { // no repository
		files = relative(written(cwd, time.Time{}), cwd)
	}
	for _, t := range traces {
		if slices.ContainsFunc(files, func(f string) bool { return t.files.MatchString(filepath.ToSlash(f)) }) {
			out = append(out, t.kind)
		}
	}
	if len(files) > 30 {
		out = append(out, kind{"finding things", 30, reading})
	}
	return out
}

// sameKind is whether two names mean the same kind of work: all the words of one are in
// the other.
func sameKind(a, b string) bool {
	split := func(s string) (words []string) {
		for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return strings.ContainsRune(" -_/,&", r) }) {
			if w = strings.TrimSuffix(w, "s"); w != "and" && w != "the" {
				words = append(words, w)
			}
		}
		return words
	}
	x, y := split(a), split(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	return len(x) > 0 && !slices.ContainsFunc(x, func(w string) bool { return !slices.Contains(y, w) })
}

// kindOf is the kind of work that a tool speaks of. How hard it is, it knows best.
func (h *Host) kindOf(name, hard string) kind {
	k := kind{Name: short(strings.ToLower(clean(name)), 30), Skill: skillFor(name)}
	k.Need = needs[k.Skill][1]
	for _, known := range h.scope() {
		if sameKind(known.Name, k.Name) {
			k = known
			break
		}
	}
	if i := slices.Index(levels, hard); i >= 0 {
		k.Need = needs[k.Skill][i]
	}
	if k.Name == "" {
		k.Name = "other work"
	}
	return k
}

const mostKinds = 6

// scope lists the kinds of work in this project: first what was given away here, the
// newest first.
func (h *Host) scope() (out []kind) {
	add := func(k kind) {
		if k.Name != "" && len(out) < mostKinds && !slices.ContainsFunc(out, func(o kind) bool { return sameKind(o.Name, k.Name) }) {
			out = append(out, k)
		}
	}
	for _, c := range h.kids {
		if e := c.errand; e != nil && e.then == nil && e.Told == nil {
			add(e.kind)
		}
	}
	for _, p := range slices.Backward(h.pieces) {
		if p.given() {
			add(kind{p.Kind, p.Need, skillFor(p.Kind)})
		}
	}
	for _, k := range h.kinds {
		add(k)
	}
	return out
}

// learnKinds finds out what kinds of work there are here, and tells the tools how they
// are called.
func (h *Host) learnKinds() {
	var found []kind
	h.work(func() string {
		for _, p := range slices.Backward(loadWork(time.Now().AddDate(0, 0, -30), h.cwd)) {
			if p.given() && !slices.ContainsFunc(found, func(k kind) bool { return sameKind(k.Name, p.Kind) }) {
				found = append(found, kind{p.Kind, p.Need, skillFor(p.Kind)})
			}
		}
		found = append(found, survey(h.cwd)...)
		return ""
	}, func(string) {
		h.kinds = found
		var names []string
		for _, k := range h.scope() {
			names = append(names, k.Name)
		}
		writeJSON(kindsPath(h.run), names)
		h.freshen()
	})
}

func kindsPath(run string) string { return filepath.Join(run, "kinds.json") }

// Who does a kind of work the user can choose, for each project.

// keeps is their choice that the tool in front does it itself.
const keeps = "keep"

func (s *settings) prefers(folder, kind string) string {
	for name, who := range s.Prefer[folder] {
		if sameKind(name, kind) && !slices.Contains(s.Spared, who) {
			return who
		}
	}
	return ""
}

func (s *settings) choose(folder, kind, who string) {
	mine := map[string]string{}
	for name, w := range s.Prefer[folder] {
		if !sameKind(name, kind) {
			mine[name] = w
		}
	}
	if who != "" {
		mine[kind] = who
	}
	if s.Prefer == nil {
		s.Prefer = map[string]map[string]string{}
	}
	if s.Prefer[folder] = mine; len(mine) == 0 {
		delete(s.Prefer, folder)
	}
	s.save()
}
