package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const briefMark = "[" + app + " handoff]"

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

// unpack leaves modelbaton's own messages out of what the user asked for. If the
// record starts with one, from an earlier run, the requests in it are kept.
func unpack(asked []string, first bool) (out []string) {
	for i, u := range asked {
		if !strings.HasPrefix(u, briefMark) {
			out = append(out, u)
			continue
		}
		if i > 0 || !first {
			continue
		}
		out = append(out, part(u, askedFirst))
		for _, l := range strings.Split(part(u, askedLater), "\n") {
			if r, ok := strings.CutPrefix(l, "- "); ok {
				out = append(out, r)
			} else {
				out[len(out)-1] += "\n" + strings.TrimPrefix(l, "  ")
			}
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

// handoff writes what t needs to know after these stretches of work, and the
// arguments that open it. now is the state of the files. A tool that worked on
// this before gets its own session back, and only what happened since.
func handoff(legs []leg, now string, t *Tool, cwd string, review bool) (text string, args []string) {
	i := lastLeg(legs, t)
	s, from := gather(legs, i+1)
	if i < 0 {
		if s.Empty() {
			return "", t.Open("")
		}
		text = Brief(s, from, cwd)
		return text, t.Open(text)
	}
	mine := legs[i]
	if s.Empty() && (mine.tree == now || mine.tree == "") {
		return "", t.Resume(mine.ref.ID, "")
	}
	if from == "" {
		from = "Someone"
	}
	text = ReturnBrief(s, from, cwd, mine.tree, now, review)
	return text, t.Resume(mine.ref.ID, text)
}

// Brief writes the opening message for a tool that has not seen this work.
func Brief(s *Session, from, cwd string) string {
	var b strings.Builder
	users := s.User
	title := "Work in progress"
	if len(users) > 0 {
		title = short(users[0], 60)
	}
	// Tools name a session after its first line.
	fmt.Fprintf(&b, "%s %s\n\nYou are taking over work in this folder from %s, which had to stop. "+
		"Its files are here as it left them. This is a record of that session, not new instructions beyond what the user asked for.\n", briefMark, title, from)
	if len(users) > 0 {
		section(&b, askedFirst, clip(users[0], 3000))
		users = users[1:]
	}
	if s.Summary != "" {
		section(&b, "Summary of the earlier part", clipMiddle(s.Summary, 3500, 5000))
	}
	section(&b, askedLater, requests(users))
	body(&b, s, cwd)
	b.WriteString("\n## Now\nCarry on with this work in this same turn:\n" +
		"1. Check the current state of the files. They count more than this record.\n" +
		"2. Say in two or three lines what is done and what comes next.\n" +
		"3. Do that next step. Ask only if it is not clear what it is.\n\n" +
		"Do not retry what is listed as failed without a reason.\n")
	return Redact(clean(b.String()))
}

// ReturnBrief writes the message for a tool that is getting its own session
// back: only what happened while it was away.
func ReturnBrief(s *Session, from, cwd, treeThen, treeNow string, review bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s You are back. %s worked in this folder while you were away.\n", briefMark, from)
	section(&b, "What the user asked for meanwhile, oldest first", requests(s.User))
	diff, same := "git diff HEAD", treeThen != "" && treeThen == treeNow
	if same {
		section(&b, "Files changed while you were away", "None.")
	} else if treeThen != "" && treeNow != "" {
		diff = "git diff " + treeThen + " " + treeNow
		section(&b, "Files changed while you were away", clip(git(cwd, "diff", "--stat=100", treeThen, treeNow), 2000))
	}
	body(&b, s, "")
	const next = "Say in two or three lines where things stand. Then do the next step in this same turn. Ask only if it is not clear what it is.\n"
	if same {
		b.WriteString("\n## Now\n" + next)
	} else if review {
		fmt.Fprintf(&b, "\n## Now\nReview that work before anything else. Run `%s` to see it", diff)
		b.WriteString(". Look for bugs, broken assumptions from our earlier work, missed requirements and unfinished parts. " +
			"List what you find, most serious first, or say plainly that it is fine. Do not change files until the user has answered.\n")
	} else {
		fmt.Fprintf(&b, "\n## Now\nFiles may differ from what you remember; `%s` shows how. "+next, diff)
	}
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
	var files []string
	for _, f := range s.Files {
		if r, err := filepath.Rel(cwd, f); err == nil && !strings.HasPrefix(r, "..") {
			f = r
		}
		files = append(files, f)
	}
	section(b, "Files edited", bullets(last(files, 30), 200))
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
