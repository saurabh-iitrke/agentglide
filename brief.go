package main

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// briefMark started the messages of version 0.2, which was called modelbaton and
// had the record in them.
const briefMark = "[modelbaton handoff]"

// leg is one stretch of work in one tool.
type leg struct {
	tool *Tool
	ref  SessionRef
	when period // the part of the session that belongs to it
	tree string // the files as they were when the tool stopped, once known
}

// lastLeg finds the last stretch in which t had a session, or -1.
func lastLeg(legs []leg, t *Tool) int {
	for i := len(legs) - 1; i >= 0; i-- {
		if legs[i].tool == t && legs[i].ref.ID != "" {
			return i
		}
	}
	return -1
}

// gather joins the stretches of work from the given one on into one record, and
// names the tools.
func gather(legs []leg, from int) (*Session, string) {
	all := &Session{}
	var names []string
	for i := from; i < len(legs); i++ {
		l := legs[i]
		if l.ref.ID == "" {
			continue
		}
		s, err := l.tool.Read(l.ref.Transcript, l.when)
		if err != nil {
			continue
		}
		s.User = unpack(s.User, i == 0)
		if s.Empty() && len(s.Actions) == 0 {
			continue
		}
		all.then(s)
		if len(names) == 0 || names[len(names)-1] != l.tool.Name {
			names = append(names, l.tool.Name)
		}
	}
	return all, strings.Join(names, ", then ")
}

// unpack leaves agentglide's own messages out of what the user asked for. If the
// record starts with one, from an earlier run, the requests in it are kept.
func unpack(asked []string, first bool) (out []string) {
	for i, u := range asked {
		file := letterPath.FindString(u)
		if file == "" && !strings.HasPrefix(u, briefMark) {
			out = append(out, u)
			continue
		}
		if i == 0 && first {
			record := u
			if b, err := os.ReadFile(file); err == nil {
				record = string(b)
			}
			out = append(out, part(record, askedFirst))
			for n, l := range strings.Split(part(record, askedLater), "\n") {
				if r, ok := strings.CutPrefix(l, "- "); ok {
					out = append(out, r)
				} else if n > 0 {
					out[len(out)-1] += "\n" + strings.TrimPrefix(l, "  ")
				}
			}
		}
		// The user can have typed something next to it and sent both.
		if theirs := message.ReplaceAllString(u, ""); theirs != u {
			out = append(out, strings.TrimSpace(theirs))
		}
		out = slices.DeleteFunc(out, func(r string) bool { return strings.TrimSpace(r) == "" })
	}
	return out
}

// part is the text of one section of a handoff.
func part(brief, title string) string {
	_, rest, _ := strings.Cut(brief, "## "+title+"\n")
	rest, _, _ = strings.Cut(rest, "\n\n## ")
	return strings.TrimSpace(rest)
}

const askedFirst, askedLater = "Original request", "What the user said after that, oldest first"

// handOver writes what t needs to know to go on after these stretches of work.
// now is the state of the files. A tool that worked on this before gets its own
// session back, and only what happened since. elsewhere is whether it is open in
// another one, where it knows nothing of this. promise is what else to tell it.
func handOver(legs []leg, now string, t *Tool, cwd string, elsewhere bool, others []string, promise string) (m mail, resume string) {
	i := lastLeg(legs, t)
	if elsewhere {
		i = -1
	}
	s, from := gather(legs, i+1)
	if i < 0 {
		if s.Empty() {
			return m, ""
		}
		_, them, _ := cutLast(from, ", then ")
		m.file = letter(cwd, "work", Brief(s, from, cwd, others, true))
		m.text = fmt.Sprintf("Carry on from %s: %s\n\nRead `%s` first. It says what I asked for, what is done and what comes next. "+
			"Then check the files as they are now and do the next step.", them, titled(s), m.file) + promise
		return m, ""
	}
	mine := legs[i]
	if s.Empty() && (mine.tree == now || mine.tree == "") {
		return m, mine.ref.ID
	}
	if from == "" {
		from = "Someone"
	}
	m.file = letter(cwd, "since", ReturnBrief(s, from, cwd, mine.tree, now, others))
	m.text = fmt.Sprintf("You are back. %s went on with this while you were away.\n\nRead `%s` first: what I asked for since then and what has changed. "+
		"Then do the next step.", from, m.file) + promise
	return m, mine.ref.ID
}

func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return "", s, false
}

// titled names a stretch of work after its first request.
func titled(s *Session) string {
	if len(s.User) == 0 {
		return "the work in this folder"
	}
	return headline(s.User[0], 60)
}

// checkRequest asks a tool to look for mistakes in what has changed. legs is the
// work of all open tools, bases are the commits that they began at, the one in
// front first, and began is when agentglide was opened here.
func checkRequest(legs []leg, bases []string, cwd string, began time.Time) (m mail, why string) {
	s, from := gather(legs, 0)
	see := ""
	if now := Snapshot(cwd); now != "" {
		for _, base := range bases {
			if base == "" { // not known yet
				base = head(cwd)
			}
			if _, err := gitEnv(cwd, nil, "diff", "--quiet", base, now); err != nil {
				see = fmt.Sprintf("See them with `git diff %.10s %.10s`.", base, now)
				break
			}
		}
	} else {
		files := s.Files
		for _, f := range written(cwd, began) {
			files = addNew(files, f)
		}
		if n := len(files); n > 0 {
			see = "These files have changed: " + strings.Join(last(relative(files, cwd), 30), ", ") + pick(n > 30, fmt.Sprintf(" and %d more", n-30), "") + "."
		}
	}
	if see == "" {
		return m, "No file in this folder has changed since you began."
	}
	if !s.Empty() {
		m.file = letter(cwd, "work", Brief(s, from, cwd, nil, false))
		see += fmt.Sprintf(" What they are for is in `%s`.", m.file)
	}
	m.text = "Check the changes in this folder for mistakes. Don't change any file.\n\n" + see +
		"\nSay what you find, the most serious first, with file and line. If all is well, say so."
	return m, ""
}

var fromTools = regexp.MustCompile(`^(\..*|node_modules|vendor|target|dist|build|venv|__pycache__)$`)

// written lists the files in cwd that are newer than that, for a folder without
// git. It leaves out hidden ones and what package managers and builds put there.
func written(cwd string, since time.Time) (files []string) {
	if home, err := os.UserHomeDir(); err != nil || strings.HasPrefix(home+"/", strings.TrimSuffix(cwd, "/")+"/") {
		return nil // everything the user has
	}
	stop := time.Now().Add(2 * time.Second)
	filepath.WalkDir(cwd, func(path string, d fs.DirEntry, err error) error {
		switch {
		case time.Now().After(stop):
			return fs.SkipAll
		case err != nil || path == cwd:
			return nil
		case fromTools.MatchString(d.Name()):
			return pick(d.IsDir(), fs.SkipDir, nil)
		}
		if i, err := d.Info(); err == nil && i.Mode().IsRegular() && i.ModTime().After(since) {
			files = append(files, path)
		}
		return nil
	})
	return files
}

// taskNote is what a tool knows from the start when it is opened for something
// else, next to the tool that the user works in.
func taskNote(legs []leg, next, about, cwd string) string {
	note := fmt.Sprintf("You are open next to %s, in the same folder and the same terminal tab. ", next)
	if s, from := gather(legs, 0); !s.Empty() {
		if about == "" {
			about = titled(s)
		}
		note += fmt.Sprintf("There the user works on “%s”. What they asked for and what is done is in %s: read that file when your task needs it, "+
			"and before you change a file that it names. ", about, letter(cwd, "work", Brief(s, from, cwd, nil, false)))
	}
	return note + fmt.Sprintf("Do what the user asks you here and leave the other work to %s. Files can change while you work, because they are worked on there too.", next)
}

// answerLetter carries what one tool has found or done to another.
func answerLetter(s *Session, from, kind, cwd string) (m mail) {
	if len(s.Assistant) == 0 {
		return m
	}
	asked := unpack(s.User, false)
	var b strings.Builder
	fmt.Fprintf(&b, "# From %s\n", from)
	section(&b, "What the user asked it", requests(asked))
	section(&b, "What "+from+" said, oldest first", strings.Join(clipAll(last(s.Assistant, 6), 6000), "\n\n---\n\n"))
	section(&b, "Files that "+from+" changed", bullets(last(relative(s.Files, cwd), 30), 200))
	section(&b, "What failed there or was declined", bullets(last(s.Failures, 5), 400))
	m.file = letter(cwd, "answer", Redact(clean(b.String())))
	if kind == aCheck {
		m.text = fmt.Sprintf("%s checked the changes in this folder. Its answer is in `%s`.\n\nLook at each point yourself and fix what is right.", from, m.file)
		return m
	}
	what := "."
	if len(asked) > 0 {
		what = ": " + headline(asked[0], 60)
	}
	m.text = fmt.Sprintf("%s did a task in this folder%s\n\nWhat it did is in `%s`. Read it, so that you know what has changed. "+
		"If it says what should be better in your work, look at each point yourself and fix what is right. Then go on with your own work.", from, what, m.file)
	return m
}

func clipAll(list []string, max int) (out []string) {
	for _, s := range list {
		out = append(out, clip(s, max))
	}
	return out
}

// relative names files as seen from the folder.
func relative(files []string, cwd string) (out []string) {
	for _, f := range files {
		if r, err := filepath.Rel(cwd, f); err == nil && !strings.HasPrefix(r, "..") {
			f = r
		}
		out = append(out, f)
	}
	return out
}

// Brief is the record of some work for a tool that has not seen it. goOn is for
// one that takes over.
func Brief(s *Session, from, cwd string, others []string, goOn bool) string {
	var b strings.Builder
	users := s.User
	fmt.Fprintf(&b, "# %s\n\nThis is a record of the work in this folder, from the session in %s. "+
		"It is not a list of new instructions beyond what the user asked for.\n", titled(s), from)
	if len(users) > 0 {
		section(&b, askedFirst, clip(users[0], 3000))
		users = users[1:]
	}
	if s.Summary != "" {
		section(&b, "Summary of the earlier part", clipMiddle(s.Summary, 3500, 5000))
	}
	section(&b, askedLater, requests(users))
	body(&b, s, cwd)
	section(&b, "Also open", strings.Join(others, "\n"))
	if goOn {
		b.WriteString("\n## Now\nCarry on with this work in this same turn:\n" +
			"1. Check the current state of the files. They count more than this record.\n" +
			"2. Say in two or three lines what is done and what comes next.\n" +
			"3. Do that next step. Ask only if it is not clear what it is.\n\n" +
			"Do not retry what is listed as failed without a reason.\n")
	}
	return Redact(clean(b.String()))
}

// ReturnBrief is the record for a tool that gets its own session back: only what
// happened while it was away.
func ReturnBrief(s *Session, from, cwd, treeThen, treeNow string, others []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# While you were away\n\n%s worked in this folder.\n", from)
	section(&b, "What the user asked for meanwhile, oldest first", requests(s.User))
	see := "Files may differ from what you remember; `git diff HEAD` shows how. "
	if treeThen != "" && treeThen == treeNow {
		section(&b, "Files changed while you were away", "None.")
		see = ""
	} else if treeThen != "" && treeNow != "" {
		see = fmt.Sprintf("Files may differ from what you remember; `git diff %.10s %.10s` shows how. ", treeThen, treeNow)
		section(&b, "Files changed while you were away", clip(git(cwd, "diff", "--stat=100", treeThen, treeNow), 2000))
	}
	body(&b, s, "")
	section(&b, "Also open", strings.Join(others, "\n"))
	b.WriteString("\n## Now\n" + see + "Say in two or three lines where things stand. Then do the next step in this same turn, or say that nothing is left to do. Ask only if it is not clear what comes next.\n")
	return Redact(clean(b.String()))
}

// body holds the parts both briefs share. An empty cwd leaves out git state.
func body(b *strings.Builder, s *Session, cwd string) {
	if n := len(s.Assistant); n > 0 {
		section(b, s.Speaker+"'s last message", clip(s.Assistant[n-1], 4000))
		section(b, "Messages just before that", bullets(last(s.Assistant[:n-1], 3), 400))
	}
	section(b, "What was done after that message, most recent last", bullets(last(s.Actions, 15), 200))
	var steps []string
	for _, t := range s.Steps {
		steps = append(steps, t.Status+": "+t.Title)
	}
	section(b, "Task list", bullets(last(steps, 20), 200))
	section(b, "What failed or was declined", bullets(last(s.Failures, 8), 600))
	if cwd == "" {
		return
	}
	section(b, "Files edited", bullets(last(relative(s.Files, cwd), 30), 200))
	if head := git(cwd, "log", "-1", "--format=%h %s"); head != "" {
		st := git(cwd, "status", "--short", "--branch")
		if lines := strings.Split(st, "\n"); len(lines) > 30 {
			st = strings.Join(lines[:30], "\n") + fmt.Sprintf("\n… and %d more", len(lines)-30)
		}
		section(b, "Git", "Last commit: "+head+"\nBranch: "+strings.TrimPrefix(st, "## "))
	}
}

func section(b *strings.Builder, title, text string) {
	if strings.TrimSpace(text) != "" {
		fmt.Fprintf(b, "\n## %s\n%s\n", title, strings.TrimRight(text, "\n"))
	}
}

func bullets(items []string, max int) string {
	var b strings.Builder
	for _, i := range items {
		b.WriteString("- " + strings.ReplaceAll(clip(i, max), "\n", "\n  ") + "\n")
	}
	return b.String()
}

// requests lists what the user asked for, the latest in full view.
func requests(all []string) string {
	const most = 12
	list := bullets(last(all, most), 800)
	if n := len(all) - most; n > 0 {
		list = fmt.Sprintf("(%d earlier ones are left out)\n", n) + list
	}
	return list
}

func last(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

var secrets = []*regexp.Regexp{
	regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`\b(sk|pk|rk)[-_][A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_\w{20,}|glpat-[\w-]{16,}|npm_[A-Za-z0-9]{20,})`),
	regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`),
	regexp.MustCompile(`\bAIza[\w-]{30,}`),
	regexp.MustCompile(`\bya29\.[\w-]{20,}`),
	regexp.MustCompile(`\bxox[abeoprs]-[\w-]{10,}`),
	regexp.MustCompile(`\beyJ[\w-]{10,}\.[\w-]{10,}\.[\w-]*`),
	regexp.MustCompile(`(?i)\bbearer\s+[\w.~+/-]{16,}=*`),
	regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`),
}
var assigned = regexp.MustCompile(`(?i)([\w-]*(?:password|passwd|secret|token|api[_-]?key|access[_-]?key)["']?\s*[:=]\s*["']?)([^\s"',;]{8,})`)

// Redact removes text that looks like a credential.
func Redact(s string) string {
	for _, r := range secrets {
		s = r.ReplaceAllString(s, "[removed secret]")
	}
	return assigned.ReplaceAllString(s, "${1}[removed secret]")
}

func gitEnv(cwd string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "git", append([]string{"-C", cwd}, args...)...)
	c.Env = append(append(os.Environ(), "GIT_OPTIONAL_LOCKS=0"), env...)
	out, err := c.Output()
	return strings.TrimRight(string(out), "\n"), err
}

func git(cwd string, args ...string) string {
	out, _ := gitEnv(cwd, nil, args...)
	return out
}

const maxUntracked = 50 << 20

// Snapshot records the folder's files as a git tree and returns its id. It
// works on a copy of the index, so staging, branches and files stay as they
// are. It returns "" outside a repository.
func Snapshot(cwd string) string {
	index, err := gitEnv(cwd, nil, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return ""
	}
	dir, err := os.MkdirTemp("", app+"-index-")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "index")
	if in, err := os.Open(index); err == nil {
		out, err := os.Create(tmp)
		if err == nil {
			_, err = io.Copy(out, in)
			out.Close()
		}
		st, serr := in.Stat()
		in.Close()
		if err != nil || serr != nil {
			return ""
		}
		// git compares this time with that of the files to find changes made in
		// the same second.
		os.Chtimes(tmp, st.ModTime(), st.ModTime())
	}
	// New files count too, unless there is so much that copying it into the
	// repository's object store would be rude.
	add := "-A"
	top := git(cwd, "rev-parse", "--show-toplevel")
	var size int64
	for _, f := range strings.Split(git(top, "ls-files", "-o", "--exclude-standard", "-z"), "\x00") {
		if st, err := os.Lstat(filepath.Join(top, f)); f != "" && err == nil {
			size += st.Size()
		}
	}
	if size > maxUntracked {
		add = "-u"
	}
	env := []string{"GIT_INDEX_FILE=" + tmp}
	if _, err := gitEnv(top, env, "add", add); err != nil {
		return ""
	}
	tree, err := gitEnv(top, env, "write-tree")
	if err != nil {
		return ""
	}
	return tree
}
