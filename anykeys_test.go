package main

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// Any keys, clicks and window sizes, while the tools ask, reach their limits and close:
// agentglide must not break, and must still answer. KEYS=60 presses them for a minute,
// and FROM=100 begins with other ones.
func TestAnyKeys(t *testing.T) {
	from, _ := strconv.Atoi(os.Getenv("FROM"))
	for i := range 3 {
		t.Run(strconv.Itoa(from+i), func(t *testing.T) {
			t.Parallel()
			anyKeys(t, uint64(from+i))
		})
	}
}

func anyKeys(t *testing.T, seed uint64) {
	r := rand.New(rand.NewPCG(seed, 7))
	some := func(list ...string) string { return list[r.IntN(len(list))] }
	s := place(t)
	write(t, s.home+"/.agentglide/settings.json", some(`{"greeted":true}`, `{"greeted":true,"auto":true}`, `{}`,
		`{"greeted":true,"hands":{"prompt":{"tool":"agy","model":"gemini-4-neon","effort":"low"},"prompt check":{"tool":"codex"}},"spared":["claude"]}`))
	s.start([]string{"LINGER=700ms"}, slices.DeleteFunc([]string{some("claude", "codex", "agy", "")}, func(tool string) bool { return tool == "" })...)
	time.Sleep(time.Second)

	var steps []string
	press := func(k string, wait int) {
		steps = append(steps, fmt.Sprintf("%q", k))
		s.send(k)
		time.Sleep(time.Duration(wait) * time.Millisecond)
	}
	size := func(cols, rows int) {
		steps = append(steps, fmt.Sprintf("%d x %d", cols, rows))
		s.mu.Lock()
		defer s.mu.Unlock()
		pty.Setsize(s.pty, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
		s.vt.resize(cols, rows)
	}
	key := func() string { // another one can have been chosen in the settings
		var set settings
		readJSON(s.home+"/.agentglide/settings.json", &set)
		if name := strings.TrimPrefix(set.Key, "ctrl + "); len(name) == 1 {
			return string(rune(name[0] & 0x1f))
		}
		return menuKey
	}
	over := func() bool { // it can end when a tool does
		select {
		case <-s.done:
			s.cmd.Wait()
		default:
			return false
		}
		if all := s.text() + s.all(); s.cmd.ProcessState.ExitCode() == 2 || strings.Contains(all, "panic:") {
			t.Errorf("it broke after %s\n%s", strings.Join(steps[max(0, len(steps)-30):], " "), all)
		}
		return true
	}

	texts := []string{"make the search in the shop better", "make x.txt", "give away tests easy small unit: make z.txt", "hello", "quit", "日本 é", "/model", "y", "n", "m", "p", " "}
	keys := []string{"\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D", "\t", "\x1b[Z", "\x7f", "\x1b[3~", "\x01", "\x05", "\x15", "\n", "\x1b[H", "\x1b[5~", "\x1b[6~", "\x1b"}
	secs, _ := strconv.Atoi(os.Getenv("KEYS"))
	for end := time.Now().Add(time.Duration(max(secs, 6)) * time.Second); time.Now().Before(end); {
		if over() {
			return
		}
		switch n := r.IntN(100); {
		case n < 18:
			press(key(), r.IntN(60))
		case n < 38:
			press("\r", r.IntN(60))
		case n < 72:
			press(some(keys...), r.IntN(60))
		case n < 84:
			text := some(texts...)
			press(some(text, text+"\r", pasteStart+text+pasteEnd), r.IntN(60))
		case n < 88: // what leads to a prompt that is made clear, and to who does that
			way := []string{key(), "\x1b[B", "\r", texts[0]}
			for range r.IntN(4) {
				way = append(way, some("\t", "\t\t", "\t\t\t", "\x1b[B"), "\r", some("\x1b[A", "\x1b[B", "\x1b[B\x1b[B"), "\r", some("\x1b[B", "\x1b[D", "\x1b[C", "\x1b"), some("\r", ""))
			}
			way = append(way, "\r", "\r")
			if r.IntN(3) == 0 { // and stops it, at once or a little later
				way = append(way, some("", " ", "\x1b[D"), "\x03", some("", "\r"))
			}
			for _, k := range way {
				press(k, 40+r.IntN(120))
			}
		case n < 92:
			press(fmt.Sprintf("\x1b[<%s;%d;%dM", some("0", "64", "65", "35"), 1+r.IntN(testCols), 1+r.IntN(testRows)), r.IntN(60))
		case n < 95:
			size(1+r.IntN(160), 1+r.IntN(50))
		default:
			who, what := some("claude", "codex", "agy", "codex-helper", "agy-helper"), some("asks", "slow", "used", "closes", "says")
			if r.IntN(3) == 0 {
				s.unset(who, what)
			} else {
				s.set(who, what, pick(what == "used", "100", pick(what == "says", some(firstDraft, secondDraft, firstDraft+"\n====\n"+firstDraft), "1")))
			}
		}
	}
	size(testCols, testRows)
	for _, who := range []string{"claude", "codex", "agy", "claude-helper", "codex-helper", "agy-helper"} {
		for _, what := range []string{"asks", "slow", "used", "closes", "says"} {
			s.unset(who, what)
		}
	}
	for i := range 16 {
		if time.Sleep(600 * time.Millisecond); over() || strings.Contains(s.text(), inMenu) {
			return
		}
		press(pick(i%2 == 0, "\x1b", key()), 200)
	}
	t.Errorf("the menu does not open any more after %s\n%s", strings.Join(steps[max(0, len(steps)-60):], " "), s.text())
}
