// agentglide runs Claude Code, Codex and Antigravity side by side in one terminal
// tab. They can take over each other's work, check it, or do another task.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const version = "0.4.4"

const usageText = `agentglide: Claude Code, Codex and Antigravity in one terminal tab

  agentglide                      go on with your last session in this folder,
                                  or start a new one in any tool
  agentglide claude|codex|agy     open a tool; options after -- go to it
  agentglide from claude [codex]  go on with your last Claude Code session
                                  here, in the tool you name or choose
  agentglide brief [claude]       print the record of your last session here
  agentglide summary [all]        what was done today in this folder, and what
                                  it used; all: in the last 7 days, everywhere
  agentglide switch               open the menu from inside a tool: type
                                  !agentglide switch in Claude Code
  agentglide version

Let one tool tell another what to do, in any window. You can do the same:

  agentglide tell codex "check the login code"
                                  or claude, or agy. It works in this folder,
                                  and you get its answer. It changes nothing
                                  if you add --read-only
  agentglide reply 3 "yes, both"  go on with it. The number is at the end of
                                  its answer
  agentglide connect              from then on "let Codex check this" is enough
                                  in Claude Code, Codex and Antigravity.
                                  agentglide disconnect ends that

While you work:

  ctrl + space                    opens the menu: another tool can continue
                                  your work, check your changes, do another
                                  task, or make a clear prompt of what you have
                                  typed
  ctrl + space + space            jumps to your other tool: keep holding ctrl
                                  and press space twice
  m                               in the menu: the model and effort of a tool
  p                               in the menu: read what a tool will get

You can choose another key in the menu under Settings, or with AGENTGLIDE_KEY,
for example ctrl+g.
`

func main() { os.Exit(run(os.Args[1:])) }

func fail(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, app+": "+format+"\n", a...)
	return 1
}

func run(args []string) int {
	if len(args) > 0 && (args[0] == tellTool || args[0] == replyTool) { // their text can have a -- in it
		return tellCommand(args[0], args[1:])
	}
	var extra []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, extra = args[:i], args[i+1:]
	}
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	inside := setting("RUN")
	switch verb {
	case "_status", "_hook", "_tools":
		if len(args) == 3 && toolByID(args[1]) != nil {
			switch t := toolByID(args[1]); verb {
			case "_hook":
				runHook(t, args[2])
			case "_status":
				runStatus(t, args[2])
			default:
				serve(t, args[2])
			}
		}
		return 0
	case "help", "-h", "--help":
		fmt.Print(usageText)
		return 0
	case "version", "-v", "--version":
		fmt.Println(app + " " + version)
		return 0
	case "connect", "disconnect":
		return connectCommand(verb == "connect")
	case "summary":
		wd, _ := os.Getwd()
		if real, err := filepath.EvalSymlinks(wd); err == nil {
			wd = real
		}
		fmt.Print(printSummary(wd, len(args) > 1 && args[1] == "all"))
		return 0
	case "share", "answers", "decide", "ask":
		if inside == "" || !exists(inside) {
			return fail("this works only inside a tool that %s has opened", app)
		}
		text, code := "", 0
		switch self, _ := os.Executable(); {
		case verb == "answers":
			text = answersCommand(self, inside, setting("TOOL"))
		case verb == "decide" && len(args) > 2:
			text = asCommand(self, decide(inside, setting("TOOL"), args[1], strings.Join(args[2:], " ")))
		case verb == "ask" && len(args) > 1:
			text = askLead(inside, partOf(inside, setting("TOOL")), strings.Join(args[1:], " "), func() {})
		case verb == "share":
			text, code = shareCommand(self, inside, setting("TOOL"), args[1:])
		default:
			return fail("this needs some text after it")
		}
		fmt.Println(text)
		return code
	case "switch":
		if inside == "" || !exists(inside) {
			return fail("this works only inside a tool that %s has opened", app)
		}
		if err := os.WriteFile(filepath.Join(inside, "switch"), nil, 0o600); err != nil {
			return fail("%v", err)
		}
		return 0
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fail("%v", err)
	}
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	}
	var named []*Tool
	rest := args
	if verb == "from" || verb == "brief" {
		rest = args[1:]
	}
	for _, a := range rest {
		t := toolByName(a)
		if t == nil {
			fmt.Fprintf(os.Stderr, "%s: there is no tool or command called %q\n\n%s", app, a, usageText)
			return 2
		}
		named = append(named, t)
	}
	if n := len(named); n > 2 || n > 1 && verb != "from" {
		fmt.Fprint(os.Stderr, usageText)
		return 2
	}

	var past *recent
	if verb == "from" || verb == "brief" {
		var only *Tool
		if len(named) > 0 {
			only = named[0]
		}
		found := earlier(cwd, only, 1)
		if len(found) == 0 {
			return fail("there is no earlier session for %s", tilde(cwd))
		}
		past = found[0]
		if verb == "brief" {
			s, err := past.tool.Read(past.ref.Transcript, period{})
			if err != nil {
				return fail("could not read the %s session: %v", past.tool.Name, err)
			}
			s.User = unpack(s.User, true)
			fmt.Print(Brief(s, past.tool.Name, cwd, nil, false))
			return 0
		}
	}

	if inside != "" && exists(inside) {
		return fail("you are already inside %s", app)
	}
	if name := setting("KEY"); name != "" {
		if _, ok := ParseHotkey(name); !ok {
			return fail("%s_KEY=%s cannot be used; try ctrl+space or ctrl+g", strings.ToUpper(app), name)
		}
	}
	self, err := os.Executable()
	if err != nil {
		return fail("%v", err)
	}
	dir, err := newRun()
	if err != nil {
		return fail("%v", err)
	}
	dropOldLetters()
	dropOldWork()
	h := newHost(dir, self, cwd, extra)
	h.showAuto()
	begin := h.home
	switch {
	case past != nil:
		legs := []leg{{tool: past.tool, ref: past.ref, when: period{until: time.Now()}}}
		begin = func() {
			h.where("Continue “"+past.title+"”", "From "+past.tool.Name+", "+ago(past.at)+".", legs, func() { h.quit(0) })
		}
		if len(named) == 2 {
			begin = func() { h.takeOver(named[1], legs) }
		}
	case len(named) == 1:
		begin = func() { h.begins(named[0]) }
	}
	code, err := h.Run(func() {
		if h.set.Greeted {
			begin()
		} else {
			h.welcome(begin)
		}
	})
	if err != nil {
		os.RemoveAll(dir)
		return fail("%v", err)
	}
	return code
}

const runName = "run-"

// newRun makes the folder where the tools report to this run, and removes the
// ones that runs which were killed have left behind.
func newRun() (string, error) {
	runs := filepath.Join(appHome(), "runs")
	if err := os.MkdirAll(runs, 0o700); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(runs, runName+"*"))
	for _, d := range old {
		if st, err := os.Stat(d); err == nil && time.Since(st.ModTime()) > 14*24*time.Hour {
			os.RemoveAll(d)
		}
	}
	return os.MkdirTemp(runs, runName)
}
