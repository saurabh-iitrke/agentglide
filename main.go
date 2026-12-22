// modelbaton runs Claude Code, Antigravity and Codex in one terminal tab, and
// hands the work from one to the next when a usage limit is reached.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const version = "0.2.1"

const usageText = `modelbaton: Claude Code, Antigravity and Codex in one terminal tab

  modelbaton                      see your limits, then start a session or go
                                  on with your last one in this folder
  modelbaton claude|agy|codex     open a tool; options after -- go to it
  modelbaton from claude [codex]  go on with your last Claude Code session here,
                                  in the tool you name or choose
  modelbaton brief [claude]       print the handoff for your last session here
  modelbaton switch               open the menu from inside a tool: type
                                  !modelbaton switch in Claude Code
  modelbaton version

While you work, press ctrl+] to see all your limits and change tools. To use
another key, set MODELBATON_KEY, for example to ctrl+g.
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
		if past = findRecent(cwd, only); past == nil {
			return fail("there is no earlier session for %s", tilde(cwd))
		}
		if verb == "brief" {
			s, err := past.tool.Read(past.ref.Transcript, period{})
			if err != nil {
				return fail("could not read the %s session: %v", past.tool.Name, err)
			}
			s.User = unpack(s.User, true)
			fmt.Print(Brief(s, past.tool.Name, cwd))
			return 0
		}
	}

	if inside != "" && exists(inside) {
		return fail("you are already inside %s", app)
	}
	key, ok := hotkey()
	if !ok {
		return fail("%s_KEY=%s cannot be used; try ctrl+] or ctrl+g", strings.ToUpper(app), setting("KEY"))
	}
	self, err := os.Executable()
	if err != nil {
		return fail("%v", err)
	}
	dir, err := newRun()
	if err != nil {
		return fail("%v", err)
	}
	h := newHost(dir, self, cwd, key, extra)
	var failed error
	code, err := h.Run(func() {
		switch {
		case past != nil && len(named) == 2:
			h.legs = []leg{{tool: past.tool, ref: past.ref, when: period{until: time.Now()}}}
			h.enter(named[1], false)
		case past != nil:
			h.showContinue(past, func() { h.quit(0) })
		case len(named) == 1:
			if failed = h.open(named[0], nil, ""); failed != nil {
				h.quit(1)
				return
			}
			h.refresh(10 * time.Minute)
		default:
			h.showHome()
		}
	})
	if err == nil {
		err = failed
	}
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
