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

const version = "0.3.1"

const usageText = `agentglide: Claude Code, Codex and Antigravity in one terminal tab

  agentglide                      go on with your last session in this folder,
                                  or start a new one in any tool
  agentglide claude|codex|agy     open a tool; options after -- go to it
  agentglide from claude [codex]  go on with your last Claude Code session here,
                                  in the tool you name or choose
  agentglide brief [claude]       print the record of your last session here
  agentglide switch               open the menu from inside a tool: type
                                  !agentglide switch in Claude Code
  agentglide version

While you work:

  ctrl + space                    opens the menu: another tool can continue your
                                  work, check your changes, or do another task
  ctrl + space + space            jumps to your other tool: keep holding ctrl and
                                  press space twice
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
	case "_status", "_hook":
		if len(args) == 3 && toolByName(args[1]) != nil {
			if verb == "_hook" {
				runHook(toolByName(args[1]), args[2])
			} else {
				runStatus(toolByName(args[1]), args[2])
			}
		}
		return 0
	case "_codex":
		if len(args) == 2 {
			runCodex(args[1])
		}
		return 0
	case "help", "-h", "--help":
		fmt.Print(usageText)
		return 0
	case "version", "-v", "--version":
		fmt.Println(app + " " + version)
		return 0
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
	h := newHost(dir, self, cwd, extra)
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

// newRun makes the folder where the tools report to this run, and removes the
// ones that runs which were killed have left behind.
func newRun() (string, error) {
	runs := filepath.Join(appHome(), "runs")
	if err := os.MkdirAll(runs, 0o700); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(runs, "run-*"))
	for _, d := range old {
		if st, err := os.Stat(d); err == nil && time.Since(st.ModTime()) > 14*24*time.Hour {
			os.RemoveAll(d)
		}
	}
	return os.MkdirTemp(runs, "run-")
}
