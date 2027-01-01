package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

// child is one open tool in its own pseudo-terminal, with the screen it draws on.
type child struct {
	tool    *Tool
	login   bool // it is the tool's sign-in command, not the tool itself
	cmd     *exec.Cmd
	pty     *os.File
	in      chan []byte
	done    chan struct{}
	started time.Time
	vt      *vt
	fresh   bool // it has not been shown yet
	waiting bool // it has just gone to the main screen, which may be to end there
	eof     bool
	ended   bool
	then    func()     // agentglide is stopping it: what to do after that
	signed  func(bool) // after a sign-in; true when the user goes back without one

	job            // what it is working on
	mail    mail   // the last message for it, until it has arrived
	state   string // idle, working, blocked, done or error, as the tool reports it
	said    string // the same without its parts
	asking  string // the part that waits for an answer, such as the question at its start
	changed time.Time
	seen    bool   // the user was looking when it changed
	worked  bool   // it has worked since steady was set
	steady  string // the same, once it has lasted a moment
	news    bool   // it is done, and the user has not seen that yet
	refused *Limit // it has reached its limit in the middle of something
	back    bool   // that limit has ended, and it waits for the user
	visited int    // the higher, the later the user was there
	note    string // what it has known from the start
	extra   []string
	paused  bool      // another tool goes on with its work; it stays open and does nothing
	heir    *Tool     // that tool, once it is open
	halted  time.Time // when it was last told to stop what it does
	cut     bool      // the pause has stopped it in the middle of something
	draft   bool      // something is typed that has not been sent
	typed   field     // what that is, as far as one can tell
	slash   bool      // it ends with a \, which makes enter a new line

	// For the way back in auto mode.
	finished bool      // it is done with its last turn
	checked  bool      // and it is known whether that ended with a question
	puzzled  bool      // it did
	broke    bool      // the user has stopped it
	stopped  bool      // that is how its last turn has ended
	refusing bool      // or else with an answer of the user's
	leaves   time.Time // when the other tool gets the work, unless the user stays

	errand *errand          // the part of another tool's work that it does
	auto   bool             // it was opened in auto mode
	piece  *piece           // what it is at now
	began  time.Time        // when it has begun with that
	act    string           // what it does at this moment
	steps  []Step           // and how far it is with its plan
	seenAt time.Time        // when that was read
	read   map[string]int64 // how much of its session files has been counted
}

func (c *child) write(b []byte) {
	select {
	case c.in <- slices.Clone(b):
	case <-c.done:
	}
}

// send passes on what the user has typed. When the tool has asked something, that
// is the answer. Otherwise it is text, until they send it.
func (c *child) send(b []byte) {
	if c.paused && c.state == "blocked" && len(plain(b))+len(readKeys(b)) > 0 {
		c.wake() // they answer what it had asked
	}
	for rest := b; len(rest) > 0 && c.state != "blocked"; {
		t, more, ok := next(rest)
		if !ok {
			c.broke = c.broke || c.state == "working" && readKey(rest) == keyEsc
			break
		}
		switch enter := t.raw[0] != '\n' && readKey(t.raw) == keyEnter; { // with shift, or as ctrl + j, it is a new line
		case t.kind == 0:
			c.draft, c.slash = true, bytes.HasSuffix(t.raw, []byte{'\\'})
			c.typed.put(string(t.raw))
		case enter && c.slash:
			c.slash = false
			c.typed.key([]byte("\x7f"))
			c.typed.put("\n")
		case c.state == "working" && readKey(t.raw) == keyEsc:
			c.broke = true
		case enter || ctrlC.press(t.raw):
			c.broke = c.broke || !enter && c.state == "working"
			if enter && c.draft {
				c.wake() // they go on in it themselves
			}
			c.draft, c.mail.typed, c.back = false, false, false
			c.typed.clear()
			if enter && c.state == "" { // it does not say when it goes on
				c.refused = nil
			}
		default:
			c.typed.follow(t.raw)
		}
		rest = more
	}
	c.write(b)
}

// wake ends a pause.
func (c *child) wake() { c.paused, c.heir, c.back, c.cut = false, nil, false, false }

// Host runs the tools side by side in this terminal, one of them in view.
// Everything in it belongs to the loop in Run.
type Host struct {
	run, self, cwd string
	began          time.Time
	key            Hotkey
	set            settings
	extra          []string // options for the first tool, from the command line
	tty            *display

	kids   []*child
	front  *child // the one in view; nil while there is only a card
	turn   int    // counts the visits
	card   *card
	drawn  time.Time // when the card was last drawn
	stale  bool      // the tool behind it has drawn something since
	moves  bool      // the next picture of what moves on it is on its way
	notice []span    // something to say in the line at the bottom
	until  time.Time // for how long

	asks    []ask  // questions of tools to the terminal, not answered yet
	split   []byte // the start of a sequence whose end has not arrived
	pasting bool
	focused bool
	hello   func() // what to begin with, once the terminal has introduced itself
	early   []byte // typed before that, or while a tool is being opened

	ctx       context.Context // ends with this run
	asking    map[*Tool]bool  // limits being read
	askAgain  map[*Tool]bool  // and to be read once more after that
	scouting  map[*Tool]bool  // models being read
	signedOut map[*Tool]bool  // as the tool itself says
	told      map[*Tool]int64 // the last refusal shown
	spent     map[*Tool]bool  // had run out when last seen
	back      map[*Tool]bool  // has room again, and has not been opened since
	keys      chan []byte
	later     chan func() // all that happens outside the loop comes in here
	ticks     int
	over      bool
	ending    bool      // everything is being closed
	fell      time.Time // when the tool in view closed and another took its place
	code      int
	pieces    []*piece // what was done in this run
	used      map[*Tool]map[string]limit
	samples   map[*Tool][]sample
	learned   learned
	kinds     []kind // of work in this project, as its files and the log say
	wish      *wish  // a request that another tool makes clear

	unchecked  int       // how many files have changed since somebody looked for mistakes
	reviewed   string    // how the folder was then, or at the start
	reviewedAt time.Time // when that was
	looked     time.Time // and when these files were counted

	due     []*errand // parts that are done, and the tool that gave them away has not asked yet
	queue   []*errand // for a tool that the user has named, and that still has something else to do
	last    *child    // the one that was open to the end
	parting []string  // what to print when all is closed
}

// ask is a question to the terminal that a tool, or agentglide, waits for.
type ask struct {
	from *child
	kind string // what the answer looks like
	at   time.Time
}

func newHost(run, self, cwd string, extra []string) *Host {
	h := &Host{run: run, self: self, cwd: cwd, began: time.Now(), set: loadSettings(), extra: extra, ctx: context.Background(), focused: true,
		asking: map[*Tool]bool{}, askAgain: map[*Tool]bool{}, scouting: map[*Tool]bool{}, signedOut: map[*Tool]bool{}, told: map[*Tool]int64{}, spent: map[*Tool]bool{}, back: map[*Tool]bool{},
		used: map[*Tool]map[string]limit{}, samples: map[*Tool][]sample{},
		keys: make(chan []byte, 64), later: make(chan func(), 64),
		tty: &display{modes: map[int]bool{}, theme: theme{deep: deepColour()}}}
	h.key, _ = h.set.hotkey()
	return h
}

func (h *Host) kid(t *Tool) *child {
	for _, c := range h.kids {
		if c.tool == t && !c.login && c.then == nil {
			return c
		}
	}
	return nil
}

func lastPath() string        { return filepath.Join(appHome(), "last.json") }
func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func (h *Host) usage(t *Tool) Usage {
	u := usageIn(h.run, t)
	if t.real() == antigravity { // which of its limits count depends on the model
		if m, _, ok := h.uses(t); ok {
			u.Active = agyGroup(m.ID)
		}
	}
	return u
}

func (h *Host) standing(t *Tool) standing {
	return stand(h.run, t, h.usage(t), time.Now().Unix())
}

// after calls f in the loop, but not before this much time has passed.
func (h *Host) after(d time.Duration, f func()) { time.AfterFunc(d, func() { h.later <- f }) }

// work does something slow outside the loop.
func (h *Host) work(f func() string, then func(string)) {
	go func() { s := f(); h.later <- func() { then(s) } }()
}

func (h *Host) quit(code int) { h.over, h.code = true, code }

func (h *Host) size() *pty.Winsize {
	size, err := pty.GetsizeFull(os.Stdin)
	if err != nil || size.Cols == 0 || size.Rows == 0 {
		size = &pty.Winsize{Rows: 24, Cols: 80}
	}
	h.tty.cols, h.tty.rows = int(size.Cols), int(size.Rows)
	size.Y = uint16(int(size.Y) * h.tty.room() / h.tty.rows)
	size.Rows = uint16(h.tty.room())
	return size
}

// spawn starts a program for a tool. Nothing of it is in view yet.
func (h *Host) spawn(t *Tool, args []string) (*child, error) {
	if h.ending {
		return nil, errors.New(app + " is closing")
	}
	path := t.path()
	if path == "" {
		return nil, fmt.Errorf("%s is not installed. To install it:\n  %s", t.Name, t.Install)
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = h.cwd
	cmd.Env = append(os.Environ(), strings.ToUpper(app)+"_RUN="+h.run, strings.ToUpper(app)+"_TOOL="+t.ID)
	started := time.Now() // before it can do anything, such as reach its limit
	f, err := pty.StartWithSize(cmd, h.size())
	if err != nil {
		return nil, err
	}
	c := &child{tool: t, cmd: cmd, pty: f, in: make(chan []byte, 256), done: make(chan struct{}),
		started: started, vt: newVT(h.tty.cols, h.tty.room()), fresh: true, read: map[string]int64{}}
	c.vt.hide()
	go func() {
		for {
			b := make([]byte, 32<<10)
			n, err := f.Read(b)
			if n > 0 {
				h.later <- func() { h.output(c, b[:n]) }
			}
			if err != nil {
				h.later <- func() { c.eof = true; h.close(c) }
				return
			}
		}
	}()
	// A separate writer, so a large paste cannot block while the tool is itself
	// waiting for its output to be read.
	out := make(chan []byte)
	go func() {
		for {
			select {
			case b := <-out:
				f.Write(b)
			case <-c.done:
				return
			}
		}
	}()
	// What the tool has not taken yet waits here, so that the loop never has to.
	go func() {
		var queue [][]byte
		for {
			var next chan []byte
			var first []byte
			if len(queue) > 0 {
				next, first = out, queue[0]
			}
			select {
			case b := <-c.in:
				queue = append(queue, b)
			case next <- first:
				queue = queue[1:]
			case <-c.done:
				return
			}
		}
	}()
	go func() {
		cmd.Wait()
		close(c.done)
		h.later <- func() { h.close(c) }
		h.after(200*time.Millisecond, func() { c.eof = true; h.close(c) }) // something it started may still hold the terminal open
	}()
	h.kids = append(h.kids, c)
	return c, nil
}

// stop ends a tool in the way it is meant to be ended.
func (h *Host) stop(c *child, then func()) {
	if c.ended {
		then()
		return
	} else if c.then != nil {
		return
	}
	c.then = then
	keys := c.tool.QuitKeys && !c.login
	go func() {
		again := time.NewTicker(350 * time.Millisecond)
		defer again.Stop()
		hard, kill := time.After(4*time.Second), time.After(6*time.Second)
		if keys {
			c.write([]byte{3})
		} else {
			c.cmd.Process.Signal(syscall.SIGTERM)
		}
		for {
			select {
			case <-c.done:
				return
			case <-again.C:
				if keys {
					c.write([]byte{3}) // the first ones only stop what it is doing
				}
			case <-hard:
				c.cmd.Process.Signal(syscall.SIGTERM)
			case <-kill:
				c.cmd.Process.Kill()
			}
		}
	}()
}

// close handles a tool that has ended, once all it printed has been read.
func (h *Host) close(c *child) {
	select {
	case <-c.done:
	default:
		return
	}
	if !c.eof || c.ended {
		return
	}
	c.ended = true
	c.pty.Close()
	h.clockOut(c, itsStopped)
	h.kids = slices.DeleteFunc(h.kids, func(k *child) bool { return k == c })
	h.asks = slices.DeleteFunc(h.asks, func(a ask) bool { return a.from == c })
	h.tty.add("\x1b]7501;state=clear:id=" + c.tool.ID + "\x1b\\")
	front := h.front == c
	if front {
		h.front = nil
	}
	if c.then != nil {
		c.then()
		return
	}
	code := c.cmd.ProcessState.ExitCode()
	if w, ok := c.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && w.Signaled() {
		code = 128 + int(w.Signal())
	}
	h.closed(c, code, front)
}

// visit brings an open tool into view.
func (h *Host) visit(c *child) {
	if c.ended { // while a card was open that offered it
		h.away()
		return
	}
	h.card = nil
	if old := h.front; old != c {
		if old != nil {
			old.vt.hide()
			if old.vt.mode(1004) {
				old.write([]byte("\x1b[O"))
			}
		}
		h.front = c
		if c.vt.mode(1004) && h.focused {
			c.write([]byte("\x1b[I"))
		}
	}
	h.turn++
	c.visited, c.news = h.turn, false
	h.look()
	h.catchUp()
}

// look draws the tool in front, unless something else has to be seen first.
func (h *Host) look() {
	if c := h.front; c != nil && h.card == nil && !c.fresh && !c.waiting {
		h.tty.show(c, h.line())
	}
}

func (h *Host) inView(c *child) bool {
	return c == h.front && h.card == nil && !c.fresh && !c.waiting
}

// latest is the open tool that the user was in last, other than the one in front. A
// helper is not one of theirs.
func (h *Host) latest() (best *child) {
	for _, c := range h.kids {
		if c != h.front && c.then == nil && c.errand == nil && (best == nil || c.visited > best.visited) {
			best = c
		}
	}
	return best
}

// output takes in what a tool prints.
func (h *Host) output(c *child, b []byte) {
	if c.ended {
		return
	}
	on := c.vt.on
	c.vt.write(b, func(t token) {
		if h.asked(c, t) {
			return
		}
		if c.vt.on != on {
			if on = c.vt.on; h.inView(c) {
				if on == altScreen {
					h.look()
					return
				}
				h.hold(c)
			}
		}
		if h.inView(c) {
			if t.kind == 'c' { // the terminal keeps agentglide's line and what it is set to
				h.look()
			} else {
				h.tty.pass(c.vt, t)
			}
		}
	})
	if c.fresh && c.vt.drawn() {
		c.fresh = false
		if on == mainScreen {
			h.hold(c)
		}
		if c == h.front {
			h.look()
		}
	}
	h.stale = h.stale || h.card != nil && (c == h.front || c == h.card.peek) && c.vt.dirty
}

// hold waits a moment with what a tool draws on the main screen. Most tools go
// there only to say goodbye, and that belongs under the shell's own lines.
func (h *Host) hold(c *child) {
	c.waiting = true
	c.vt.hide()
	h.after(150*time.Millisecond, func() {
		if c.waiting = false; !c.ended && c == h.front {
			h.look()
		}
	})
}

// asked handles what a tool asks the terminal, and what it says about itself.
func (h *Host) asked(c *child, t token) bool {
	kind := ""
	switch t.kind {
	case ']':
		n, rest, _ := strings.Cut(t.args, ";")
		if n == "7501" {
			if strings.HasPrefix(rest, "?") {
				c.write([]byte("\x1b]7501;?\x1b\\"))
			} else {
				h.report(c, rest)
			}
			return true
		}
		if rest == "?" || strings.HasSuffix(rest, ";?") {
			kind = "]" + n
		}
	case 'P':
		if strings.HasPrefix(t.args, "$q") || strings.HasPrefix(t.args, "+q") {
			kind = "P" + pick(t.args[0] == '$', "$r", "+r")
		}
	case '_':
		// About pictures. They would stay on the screen after a jump, and some
		// terminals print the question. Without an answer the tools use text.
		return true
	case '[':
		n := t.num(0)
		switch t.id {
		case "c", ">c", "$p", "?$p", "?u", "?m":
			kind = map[string]string{"c": "?c", ">c": ">c", "$p": "$y", "?$p": "?$y", "?u": "?u", "?m": ">m"}[t.id]
		case "=c":
			kind = "P!|"
		case ">q":
			kind = "P>|"
		case "n":
			if n == 6 {
				c.write(fmt.Appendf(nil, "\x1b[%d;%dR", c.vt.y+1, c.vt.x+1))
				return true
			}
			kind = "n"
		case "?n":
			if n == 6 {
				c.write(fmt.Appendf(nil, "\x1b[?%d;%d;1R", c.vt.y+1, c.vt.x+1))
				return true
			}
			kind = "?n"
		case "t":
			switch n {
			case 18:
				c.write(fmt.Appendf(nil, "\x1b[8;%d;%dt", c.vt.rows, c.vt.cols))
				return true
			case 11, 13, 14, 15, 16, 19, 20, 21:
				kind = "t"
			}
		}
	}
	if kind == "" {
		return false
	}
	h.asks = append(h.asks, ask{c, kind, time.Now()})
	h.tty.add(string(t.raw))
	return true
}

// answered gives an answer of the terminal to whoever has asked. It reports
// whether t is one. Answers that nobody waits for any more are dropped, so that
// they are never typed into another tool.
func (h *Host) answered(t token) bool {
	kind := ""
	switch t.kind {
	case ']':
		n, _, _ := strings.Cut(t.args, ";")
		kind = "]" + n
	case 'P':
		switch a := t.args; {
		case strings.HasPrefix(a, ">|"), strings.HasPrefix(a, "!|"):
			kind = "P" + a[:2]
		case len(a) > 2 && (a[1:3] == "$r" || a[1:3] == "+r"):
			kind = "P" + a[1:3]
		}
	case '_':
		return true
	case '[':
		switch t.id {
		case "?c", ">c", "$y", "?$y", "?u", ">m", "n", "t":
			kind = t.id
		case "?n":
			if kind = "?n"; t.num(0) == 997 && !slices.ContainsFunc(h.asks, func(a ask) bool { return a.kind == kind }) {
				// The terminal has changed between light and dark.
				h.askColours()
				for _, c := range h.kids {
					if c.vt.mode(2031) {
						c.write(t.raw)
					}
				}
				return true
			}
		case "R": // also what some terminals send for a key, so only when it was asked for
			if slices.ContainsFunc(h.asks, func(a ask) bool { return a.kind == "R" }) {
				kind = "R"
			}
		}
	}
	if kind == "" {
		return false
	}
	i := slices.IndexFunc(h.asks, func(a ask) bool { return a.kind == kind })
	if i < 0 {
		return true
	}
	from := h.asks[i].from
	h.asks = slices.Delete(h.asks, i, i+1)
	switch {
	case from != nil && kind == "?u":
		from.write(fmt.Appendf(nil, "\x1b[?%du", from.vt.flags())) // each tool has its own
	case from != nil && kind == "?c":
		from.write([]byte(sixel.ReplaceAllString(string(t.raw), "$1")))
	case from != nil:
		from.write(t.raw)
	case kind == "R":
		h.tty.filled = t.num(1)
	case kind == "?c":
		h.begin()
	case kind == "]10" || kind == "]11":
		_, c, _ := strings.Cut(t.args, ";")
		if kind == "]10" {
			h.tty.fg = readColourReply(c)
		} else {
			h.tty.bg = readColourReply(c)
		}
		h.freshen()
	}
	return true
}

// sixel is where a terminal says that it can show pictures of this kind.
var sixel = regexp.MustCompile(`;4([;c])`)

func (h *Host) askColours() {
	now := time.Now()
	h.asks = append(h.asks, ask{nil, "]10", now}, ask{nil, "]11", now})
	h.tty.add("\x1b]10;?\x1b\\\x1b]11;?\x1b\\")
}

func (h *Host) begin() {
	if f := h.hello; f != nil {
		early := h.early
		h.hello, h.early = nil, nil
		if f(); len(early) > 0 {
			h.typedOn(early)
		}
	}
}

// report takes in how a tool is doing, in its own words (OSC 7501).
func (h *Host) report(c *child, args string) {
	is := map[string]string{}
	for _, p := range strings.Split(args, ":") {
		if k, v, ok := strings.Cut(p, "="); ok {
			is[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	// The user's own terminal may show it as well.
	if len(args) < 3500 && !strings.ContainsAny(args, "\x1b\x07") {
		id := c.tool.ID
		if is["id"] != "" {
			id += "/" + is["id"]
		}
		out := "\x1b]7501;id=" + id
		for _, p := range strings.Split(args, ":") {
			if k, _, _ := strings.Cut(p, "="); strings.TrimSpace(k) != "id" {
				out += ":" + p
			}
		}
		h.tty.add(out + "\x1b\\")
	}
	switch id, s := is["id"], is["state"]; {
	case id != "" && s == "blocked":
		c.asking = id
	case id != "" && id == c.asking:
		c.asking = ""
	case id != "" || !slices.Contains([]string{"clear", "idle", "working", "blocked", "done", "error"}, s):
		return
	default:
		c.said, c.asking = pick(s == "clear", "", s), ""
	}
	if s := pick(c.asking != "", "blocked", c.said); s != c.state {
		c.worked = c.worked || c.state == "working"
		c.state, c.changed, c.seen = s, time.Now(), h.inView(c) && h.focused
		if s == "working" && c.piece == nil {
			c.began = c.changed
		}
	}
}

// input takes in what comes from the user's terminal: keys, pastes, the mouse,
// and its answers to the tools' questions.
func (h *Host) input(b []byte) {
	b = append(h.split, b...)
	h.split = nil
	var typed []byte
	for len(b) > 0 {
		if h.pasting {
			i := strings.Index(string(b), pasteEnd)
			if h.pasting = i < 0; h.pasting {
				for i = max(0, len(b)-len(pasteEnd)+1); !strings.HasPrefix(pasteEnd, string(b[i:])); i++ {
				}
				h.split = slices.Clone(b[i:]) // the start of its end, perhaps
				h.pasted(b[:i])
				break
			}
			i += len(pasteEnd)
			h.pasted(b[:i])
			b = b[i:]
			continue
		}
		t, rest, ok := next(b)
		if !ok {
			if len(b) > 1 || b[0] >= 0x80 {
				h.split = slices.Clone(b)
				h.after(150*time.Millisecond, func() { // the rest is late over a slow line
					if len(h.split) > 0 && !h.pasting {
						b := h.split
						h.split = nil
						h.keysTyped(b)
					}
				})
				break
			}
			t, rest = token{raw: b, kind: 1}, nil
		}
		b = rest
		switch {
		case string(t.raw) == pasteStart:
			h.keysTyped(typed)
			typed, h.pasting = nil, true
			h.pasted(t.raw)
		case t.kind >= 'P' && h.answered(t):
		case t.kind == '[' && (t.id == "I" || t.id == "O") && t.args == "":
			h.focused = t.id == "I"
			if h.front != nil && h.front.vt.mode(1004) {
				h.front.write(t.raw)
			}
		case t.kind == '[' && (t.id == "<M" || t.id == "<m") && (h.card != nil || h.outside(t)):
			h.keysTyped(typed)
			typed = nil
			h.clicked(t)
		default:
			typed = append(typed, t.raw...)
		}
	}
	h.keysTyped(typed)
}

// outside is whether the mouse is on agentglide's own line.
func (h *Host) outside(t token) bool {
	p := t.nums()
	return h.front == nil || len(p) == 3 && p[2] > h.front.vt.rows
}

// pasted gives pasted text to the tool in view. For a card it is not a choice.
func (h *Host) pasted(b []byte) {
	if h.card != nil && h.card.wait {
		h.early = append(h.early, b...)
		return
	}
	if h.card != nil && h.card.peek != nil {
		h.card.peek.write(b)
		return
	}
	if h.card != nil && h.card.field != nil {
		h.card.under = false
		h.card.field.put(unmarked(b))
		h.draw()
		return
	}
	own := h.card != nil && h.card.own && time.Since(h.card.opened) < 700*time.Millisecond
	if own {
		h.card.opened = time.Now() // the rest of it as well
	}
	if c := h.front; c != nil && len(b) > 0 && (h.card == nil || own) {
		if c.state != "blocked" {
			c.draft = true
			c.typed.put(unmarked(b))
		}
		c.write(b)
	}
}

func (h *Host) keysTyped(b []byte) {
	switch {
	case len(b) == 0:
	case h.hello != nil:
		h.early = append(h.early, b...)
	default:
		h.typedOn(b)
	}
}

const pasteStart, pasteEnd = "\x1b[200~", "\x1b[201~"

func unmarked(paste []byte) string {
	return strings.NewReplacer(pasteStart, "", pasteEnd, "").Replace(string(paste))
}

var suspendKey, ctrlC = ctrl('z'), ctrl('c')

// forward gives keys to the tool in view, except the one for the menu.
func (h *Host) forward(b []byte) {
	c := h.front
	if c == nil {
		return
	}
	for {
		start, end, press, ok := h.key.Find(b)
		if !ok {
			break
		}
		if press {
			if start > 0 {
				c.send(b[:start])
			}
			h.menu()
			if rest := b[end:]; len(rest) > 0 {
				h.typedOn(slices.Clone(rest))
			}
			return
		}
		b = append(slices.Clone(b[:start]), b[end:]...)
	}
	// Ctrl-Z would stop the tool, with no shell to bring it back.
	b = suspendKey.without(b)
	// Someone who closes a tool with ctrl-C presses it more than once.
	if ctrlC.press(b) && time.Since(h.fell) < 700*time.Millisecond {
		h.fell, b = time.Now(), ctrlC.without(b)
	}
	if len(b) > 0 && !c.stays(b) {
		c.send(b)
	}
}

func (h *Host) resize() {
	size := h.size()
	h.tty.over, h.tty.foot = nil, ""
	for _, c := range h.kids {
		c.vt.resize(h.tty.cols, h.tty.room())
		pty.Setsize(c.pty, size)
	}
	if h.card != nil {
		h.draw()
	} else {
		h.look()
	}
}

func (h *Host) tick() {
	h.ticks++
	now := time.Now()
	h.asks = slices.DeleteFunc(h.asks, func(a ask) bool { return now.Sub(a.at) > 5*time.Second })
	for _, c := range slices.Clone(h.kids) {
		if !c.login && c.then == nil {
			h.watch(c)
		}
	}
	if p := filepath.Join(h.run, "switch"); exists(p) {
		if os.Remove(p); h.front != nil && h.card == nil {
			h.menu()
		}
	}
	if c := h.front; c != nil && c.fresh && time.Since(c.started) > 4*time.Second {
		c.fresh = false
		h.look()
	}
	if h.ticks%8 == 0 {
		h.checkBack()
	}
	if h.ticks%8 == 0 {
		h.measure()
	}
	h.errands()
	h.giveBack()
	h.cardTick()
	if h.ticks%7200 == 0 { // half an hour; opening the menu asks at once
		h.refresh(29 * time.Minute)
	}
	if h.card != nil {
		if h.ticks%4 == 0 || h.stale || h.card.live {
			h.freshen()
		}
	} else if c := h.front; c != nil && h.inView(c) {
		if l := h.line(); l != h.tty.foot {
			h.tty.under(c.vt, l)
		}
	}
}

// Run hosts the tools until the last one closes, and returns its exit code.
func (h *Host) Run(begin func()) (int, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return 1, errors.New("this needs a terminal")
	}
	defer func() {
		for range 3 {
			if os.RemoveAll(h.run) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond) // a tool that is closing has just written something there
		}
	}()
	old, err := term.MakeRaw(fd)
	if err != nil {
		return 1, err
	}
	defer term.Restore(fd, old)
	defer func() {
		if r := recover(); r != nil {
			h.tty.leave(nil)
			h.tty.flush()
			term.Restore(fd, old)
			panic(r)
		}
	}()
	go func() {
		for {
			b := make([]byte, 32<<10)
			n, err := os.Stdin.Read(b)
			if err != nil {
				return
			}
			h.keys <- b[:n]
		}
	}()
	resize, end := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(resize, syscall.SIGWINCH)
	signal.Notify(end, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var cancel func()
	h.ctx, cancel = context.WithCancel(context.Background())
	defer func() {
		// Do not leave a tool behind that is still being asked for its limits.
		if cancel(); len(h.asking)+len(h.scouting) > 0 {
			time.Sleep(50 * time.Millisecond)
		}
	}()
	h.size()
	h.tty.filled = h.tty.rows
	h.hello = begin
	h.askColours()
	h.asks = append(h.asks, ask{nil, "R", time.Now()}, ask{nil, "?c", time.Now()})
	h.tty.add("\x1b[?1004h\x1b[6n\x1b[c")
	h.tty.modes[1004] = true
	h.after(300*time.Millisecond, h.begin) // a terminal that does not say much
	// The menu should know all of it when it opens. First comes the tool itself.
	h.after(time.Second, func() {
		h.refresh(10 * time.Minute)
		if h.set.Auto {
			h.learnKinds()
		}
	})
	for !h.over {
		if h.stale && time.Since(h.drawn) > 90*time.Millisecond {
			h.draw()
		}
		h.tty.flush()
		select {
		case b := <-h.keys:
			h.input(b)
		case f := <-h.later:
			f()
		case <-resize:
			h.resize()
		case <-end:
			h.stopAll(143)
		case <-tick.C:
			h.tick()
		}
	}
	for _, p := range h.pieces {
		p.settle()
	}
	h.tty.leave(h.last)
	if c := h.last; c != nil && h.tty.owner != c && !c.vt.alt() {
		os.Stdout.WriteString(c.vt.farewell())
	}
	for _, l := range h.parting {
		os.Stdout.WriteString(paint(faint, l) + "\r\n")
	}
	return h.code, nil
}

// stopAll closes everything, as when the window is closed.
func (h *Host) stopAll(code int) {
	h.card, h.hello, h.ending = nil, nil, true
	if len(h.kids) == 0 {
		h.quit(code)
		return
	}
	for _, c := range h.kids {
		done := func() {
			if len(h.kids) == 0 {
				h.quit(code)
			}
		}
		if c.then != nil {
			c.then = done
		} else {
			h.stop(c, done)
		}
	}
}

// say puts something into the line at the bottom for a while.
func (h *Host) say(style, format string, a ...any) {
	h.notice, h.until = []span{{style, fmt.Sprintf(format, a...)}}, time.Now().Add(8*time.Second)
}
