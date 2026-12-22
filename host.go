package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

// child is one running tool in its own pseudo-terminal.
type child struct {
	tool    *Tool
	login   bool // it is the tool's sign-in command, not the tool itself
	cmd     *exec.Cmd
	pty     *os.File
	out     chan []byte
	in      chan []byte
	done    chan struct{}
	started time.Time
	alt     bool   // it is drawing on the alternate screen
	hidden  bool   // it has hidden the cursor
	tail    []byte // end of the last output, for sequences split across reads
}

func (c *child) write(b []byte) {
	select {
	case c.in <- slices.Clone(b):
	case <-c.done:
	}
}

var screenMode = regexp.MustCompile(`\x1b\[\?(1049|25)([hl])`)

// track notes which screen the tool draws on and whether its cursor shows.
func (c *child) track(b []byte) {
	seen := append(c.tail, b...)
	for _, m := range screenMode.FindAllSubmatch(seen, -1) {
		if on := m[2][0] == 'h'; string(m[1]) == "25" {
			c.hidden = !on
		} else {
			c.alt = on
		}
	}
	c.tail = slices.Clone(seen[max(0, len(seen)-7):])
}

// Host runs the tools one after another in this terminal and shows modelbaton's
// own screens over them. Everything in it belongs to the loop in Run.
type Host struct {
	run, self, cwd string
	key            Hotkey
	extra          []string // options for the first tool, from the command line

	cur   *child    // nil while there is only a screen of modelbaton's
	since time.Time // from when the current tool's session counts
	text  string    // the handoff it was opened with, until it has arrived
	legs  []leg     // what the tools did before it, oldest first

	menu    *menu
	shown   []string // what modelbaton last drew
	card    bool     // modelbaton's screen is up, on an alternate screen it entered
	held    []byte   // the tool's output while modelbaton's screen covers it
	marker  string   // a line to print above the next tool
	after   func()   // what to do once the sign-in command has ended
	pasting bool

	ctx       context.Context // ends with this run
	asking    map[*Tool]bool  // limits being read
	signedOut map[*Tool]bool  // as the tool itself says
	told      map[*Tool]int64 // the last refusal shown
	spent     map[*Tool]bool  // had run out when last seen
	keys      chan []byte
	later     chan func() // results of work done outside the loop
	ticks     int
	over      bool
	code      int
}

func newHost(run, self, cwd string, key Hotkey, extra []string) *Host {
	return &Host{run: run, self: self, cwd: cwd, key: key, extra: extra, ctx: context.Background(),
		asking: map[*Tool]bool{}, signedOut: map[*Tool]bool{}, told: map[*Tool]int64{}, spent: map[*Tool]bool{},
		keys: make(chan []byte, 64), later: make(chan func(), 16)}
}

// Leaves the terminal as a tool should have left it: mouse, paste, focus and
// theme reporting off, keyboard protocols reset, cursor on.
const resetTerminal = "\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?1004l\x1b[?2004l\x1b[?2031l\x1b[?2026l\x1b[<9u\x1b[>4;0m\x1b[?25h\x1b[0m\x1b[0 q"

func (h *Host) spawn(t *Tool, args []string) error {
	path := t.path()
	if path == "" {
		return fmt.Errorf("%s is not installed. To install it:\n  %s", t.Name, t.Install)
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = h.cwd
	cmd.Env = append(os.Environ(), strings.ToUpper(app)+"_RUN="+h.run)
	size, err := pty.GetsizeFull(os.Stdin)
	if err != nil {
		return err
	}
	f, err := pty.StartWithSize(cmd, size)
	if err != nil {
		return err
	}
	c := &child{tool: t, cmd: cmd, pty: f, out: make(chan []byte, 64), in: make(chan []byte, 256),
		done: make(chan struct{}), started: time.Now()}
	go func() {
		defer close(c.out)
		for {
			b := make([]byte, 32<<10)
			n, err := f.Read(b)
			if n > 0 {
				c.out <- b[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	// A separate writer, so a large paste cannot block while the tool is itself
	// waiting for its output to be read.
	go func() {
		for {
			select {
			case b := <-c.in:
				f.Write(b)
			case <-c.done:
				return
			}
		}
	}()
	go func() { cmd.Wait(); close(c.done) }()
	h.cur = c
	return nil
}

// open starts a tool. text is the handoff among its arguments, if there is one.
func (h *Host) open(t *Tool, args []string, text string) error {
	os.Remove(limitPath(h.run, t))
	os.Remove(h.waiting())
	args = append(append(t.Flags(h.self, h.run), h.extra...), args...)
	if err := h.spawn(t, args); err != nil {
		return err
	}
	h.extra, h.text, h.since = nil, text, time.Time{}
	if n := len(h.legs); n > 0 {
		h.since = h.legs[n-1].when.until
	}
	writeJSON(lastPath(), t.ID)
	return nil
}

func lastPath() string          { return filepath.Join(appHome(), "last.json") }
func (h *Host) waiting() string { return filepath.Join(h.run, "waiting") }
func (h *Host) hold(b []byte)   { h.held = trim(append(h.held, b...)) }
func (h *Host) running() bool   { return h.cur != nil && !h.cur.login }
func (h *Host) print(s string)  { os.Stdout.WriteString(s) }
func switchedPath() string      { return filepath.Join(appHome(), "switched") }
func (h *Host) size() (c, r int) {
	c, r, _ = term.GetSize(int(os.Stdout.Fd()))
	return max(c, 20), max(r, 6)
}
func (h *Host) where() string       { return tilde(h.cwd) }
func (h *Host) usage(t *Tool) Usage { return usageIn(h.run, t) }
func exists(path string) bool       { _, err := os.Stat(path); return err == nil }
func (h *Host) fail(err error)      { h.settle(); h.showSwitch(err.Error()) }
func (h *Host) quit(code int)       { h.over, h.code = true, code }
func (h *Host) noteSize(cols int) {
	os.WriteFile(filepath.Join(h.run, "cols"), []byte(strconv.Itoa(cols)), 0o600)
}

const maxHeld = 4 << 20

// trim keeps the output of a tool that works for hours behind an open menu from
// growing without end. It cuts at a line.
func trim(b []byte) []byte {
	if len(b) <= maxHeld {
		return b
	}
	b = b[len(b)-maxHeld/4:]
	if i := slices.Index(b, '\n'); i >= 0 {
		b = b[i+1:]
	}
	return slices.Clone(b)
}

// stop ends the current tool. Its last output is held for settle.
func (h *Host) stop() {
	c := h.cur
	keys := c.tool.QuitKeys && !c.login
	if keys {
		c.write([]byte{3})
	} else {
		c.cmd.Process.Signal(syscall.SIGTERM)
	}
	again := time.NewTicker(350 * time.Millisecond)
	defer again.Stop()
	hard, kill := time.After(4*time.Second), time.After(6*time.Second)
	out := c.out
	for {
		select {
		case b, ok := <-out:
			if !ok {
				out = nil
				continue
			}
			h.hold(b)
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
}

// settle leaves the screen as the tool that has ended left it, with its last
// output, and puts right what it left switched on. No tool is open after it.
func (h *Host) settle() {
	c := h.cur
	if c == nil {
		return
	}
	for quiet := time.After(200 * time.Millisecond); c.out != nil; {
		select {
		case b, ok := <-c.out:
			if !ok {
				c.out = nil
				break
			}
			h.hold(b)
		case <-quiet: // something it started still holds the terminal open
			go func(out chan []byte) {
				for range out {
				}
			}(c.out)
			c.out = nil
		}
	}
	c.pty.Close()
	s := "\x1b[?2026l"
	if h.card {
		s += "\x1b[?1049l"
	}
	c.track(h.held)
	s += string(h.held)
	if c.alt {
		s += resetTerminal + "\x1b[?1049l"
	}
	h.print(s + resetTerminal)
	h.card, h.held, h.cur = false, nil, nil
}

// cover puts a screen of modelbaton's over whatever is there.
func (h *Host) cover(lines []string) {
	h.shown = lines
	var b strings.Builder
	b.WriteString("\x1b[?2026l\x1b[?2026h") // end the tool's update, then draw in one go
	if !h.card && (h.cur == nil || !h.cur.alt) {
		b.WriteString("\x1b[?1049h")
		h.card = true
	}
	b.WriteString("\x1b[0m\x1b[?25l\x1b[H")
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString("\x1b[2K" + l)
	}
	b.WriteString("\x1b[J\x1b[?2026l")
	h.print(b.String())
}

// uncover takes modelbaton's screen away and lets the tool go on where it was.
func (h *Host) uncover() {
	c, cut := h.cur, len(h.held) > maxHeld/4
	h.menu = nil
	s := "\x1b[2J\x1b[H"
	if h.card {
		s = "\x1b[?1049l"
	}
	c.track(h.held)
	s += string(h.held)
	if !c.hidden {
		s += "\x1b[?25h"
	}
	h.print(s)
	h.card, h.held = false, nil
	if c.alt || cut {
		h.redraw()
	}
}

// redraw makes a tool paint itself again, by a change of size and back.
func (h *Host) redraw() {
	size, err := pty.GetsizeFull(os.Stdin)
	if err != nil {
		return
	}
	small := *size
	if small.Rows > 2 {
		small.Rows--
	}
	f := h.cur.pty
	pty.Setsize(f, &small)
	time.AfterFunc(60*time.Millisecond, func() { pty.InheritSize(os.Stdin, f) })
}

func (h *Host) session(t *Tool) (ref SessionRef, ok bool) {
	ok = readJSON(sessionPath(h.run, t), &ref) && exists(ref.Transcript)
	return ref, ok
}

// record is all the work so far, including the tool that is open now.
func (h *Host) record() []leg {
	legs := slices.Clone(h.legs)
	if h.running() {
		if ref, ok := h.session(h.cur.tool); ok {
			legs = append(legs, leg{tool: h.cur.tool, ref: ref, when: period{since: h.since}})
		}
	}
	return legs
}

// enter goes to a tool: it stops the one that is open, writes the handoff and
// opens t with it.
func (h *Host) enter(t *Tool, review bool) {
	h.menu = nil
	title, done := "Opening "+t.Name, []string(nil)
	from := ""
	if h.running() {
		from = h.cur.tool.Name
	} else if n := len(h.legs); n > 0 && h.legs[n-1].tool != t {
		from = h.legs[n-1].tool.Name
	}
	if from != "" {
		title = from + " → " + t.Name
	}
	step := func(doing string) {
		cols, rows := h.size()
		h.cover(progress(title, done, doing, t, cols, rows, h.where()))
	}
	n := len(h.legs)
	if c := h.cur; c != nil {
		step("Stopping " + c.tool.Name)
		h.stop()
		h.legs = h.record()
		h.spent[c.tool] = stand(h.run, c.tool, h.usage(c.tool), time.Now().Unix()).state == spentState
		h.settle()
		h.dropInput()
		done = append(done, "Stopped "+c.tool.Name)
	}
	text, args := "", t.Open("")
	if len(h.legs) > 0 {
		step("Saving the state of your files")
		tree := Snapshot(h.cwd)
		if last := &h.legs[len(h.legs)-1]; last.tree == "" {
			last.tree = tree
			if len(h.legs) > n {
				last.when.until = time.Now()
			}
		}
		done = append(done, "Saved the state of your files")
		step("Writing the handoff")
		if text, args = handoff(h.legs, tree, t, h.cwd, review); text != "" {
			done = append(done, "Wrote the handoff")
			out, known := h.signedOut[t]
			if !known {
				step("Checking that you are signed in")
				yes, sure := t.signedIn(h.ctx)
				out = sure && !yes
			}
			if out {
				h.signIn(t, review)
				return
			}
		}
		writeJSON(switchedPath(), true)
	}
	step("Opening " + t.Name)
	if err := h.open(t, args, text); err != nil {
		h.fail(err)
		return
	}
	if from != "" {
		h.marker = title
	}
}

// signIn runs the tool's own sign-in command. modelbaton sees nothing of what is
// typed there. The tool opens when it is done.
func (h *Host) signIn(t *Tool, review bool) {
	if err := h.spawn(t, t.Login); err != nil {
		h.fail(err)
		return
	}
	h.cur.login = true
	h.after = func() { h.enter(t, review) }
	h.marker = t.Name + " needs you to sign in first. The work continues there after that. " + h.key.Name + " goes back."
}

// dropInput throws away late replies to the old tool's terminal queries.
func (h *Host) dropInput() {
	quiet := time.After(120 * time.Millisecond)
	for {
		select {
		case <-h.keys:
		case <-quiet:
			return
		}
	}
}

func (h *Host) input(b []byte) {
	if h.menu != nil {
		h.menuInput(b)
		return
	}
	if h.cur == nil {
		return
	}
	for {
		start, end, press, ok := h.key.Find(b)
		if !ok {
			break
		}
		if press {
			if start > 0 {
				h.cur.write(b[:start])
			}
			h.showSwitch("")
			return
		}
		b = append(slices.Clone(b[:start]), b[end:]...)
	}
	// Ctrl-Z would stop the tool with no shell to bring it back.
	if _, _, _, ok := suspendKey.Find(b); ok || len(b) == 0 {
		return
	}
	h.cur.write(b)
}

var suspendKey = ctrl('z')

const pasteStart, pasteEnd = "\x1b[200~", "\x1b[201~"

func (h *Host) menuInput(b []byte) {
	// A slow connection can split an arrow key after its first byte.
	if len(b) == 1 && b[0] == keyEsc {
		select {
		case more := <-h.keys:
			b = append(slices.Clone(b), more...)
		case <-time.After(40 * time.Millisecond):
		}
	}
	// Someone may be typing when the menu opens by itself. Those keys are for the
	// tool, until there is a pause.
	if m := h.menu; m.own && h.cur != nil && time.Since(m.opened) < 700*time.Millisecond {
		if _, _, _, ok := h.key.Find(b); !ok { // the key asks for the menu that is open already
			m.opened = time.Now()
			h.cur.write(b)
		}
		return
	}
	b = []byte(h.unpaste(string(b))) // pasted text is not a choice
	if _, _, press, ok := h.key.Find(b); ok {
		if press {
			h.menu.esc()
		}
		return
	}
	keys := readKeys(b)
	if len(keys) > 8 {
		return
	}
	for _, k := range keys {
		m := h.menu
		if m.key(k, h) && h.menu == m {
			h.draw()
		}
		if h.menu != m {
			return
		}
	}
}

// unpaste takes pasted text out of what was typed.
func (h *Host) unpaste(s string) (typed string) {
	for s != "" {
		if h.pasting {
			_, rest, end := strings.Cut(s, pasteEnd)
			s, h.pasting = rest, !end
			continue
		}
		before, rest, start := strings.Cut(s, pasteStart)
		typed += before
		s, h.pasting = rest, start
	}
	return typed
}

func (h *Host) tick() {
	h.ticks++
	if h.running() && h.menu == nil {
		t := h.cur.tool
		if l, ok := refusal(h.run, t, h.usage(t)); ok && l.At != h.told[t] && l.At >= h.cur.started.UnixMilli() {
			h.told[t] = l.At
			h.showLimit()
		} else if p := filepath.Join(h.run, "switch"); exists(p) {
			os.Remove(p)
			h.showSwitch("")
		}
	}
	if h.ticks%4 == 0 {
		h.freshen()
	}
	if h.ticks%4 == 0 && h.running() && h.text != "" {
		if h.arrived() {
			h.text = ""
			os.Remove(h.waiting())
		} else if time.Since(h.cur.started) > 20*time.Second && !exists(h.waiting()) {
			os.WriteFile(h.waiting(), nil, 0o600)
		}
	}
	if h.ticks%8 == 0 {
		h.checkBack()
	}
	if h.ticks%7200 == 0 { // half an hour; opening the menu asks at once
		h.refresh(29 * time.Minute)
	}
}

// arrived looks for the handoff in the session of the tool that is open.
func (h *Host) arrived() bool {
	ref, ok := h.session(h.cur.tool)
	if !ok {
		return false
	}
	s, err := h.cur.tool.ReadTail(ref.Transcript, period{since: h.cur.started.Add(-time.Second)})
	return err == nil && slices.ContainsFunc(s.User, func(u string) bool { return strings.HasPrefix(u, briefMark) })
}

// checkBack tells the user once when a tool that had run out can be used again.
func (h *Host) checkBack() {
	now := time.Now().Unix()
	for _, t := range tools {
		if h.cur != nil && h.cur.tool == t {
			delete(h.spent, t)
			continue
		}
		if stand(h.run, t, h.usage(t), now).state == spentState {
			h.spent[t] = true
		} else if h.spent[t] {
			delete(h.spent, t)
			// A desktop notification where the terminal has them, and the bell.
			// Not in the middle of a sequence the tool is still sending.
			if h.cur == nil || !openSequence.Match(h.cur.tail) {
				h.print("\x1b]9;" + t.Name + " is available again\x07\a")
			}
		}
	}
}

var openSequence = regexp.MustCompile(`\x1b[^A-Za-z~\x07\\]*$`)

// ended handles a tool that has closed by itself.
func (h *Host) ended() {
	c := h.cur
	code := c.cmd.ProcessState.ExitCode()
	if w, ok := c.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && w.Signaled() {
		code = 128 + int(w.Signal())
	}
	if c.login {
		h.settle()
		yes, sure := c.tool.signedIn(h.ctx)
		if h.signedOut[c.tool] = sure && !yes; h.signedOut[c.tool] {
			h.showSwitch("You are not signed in to " + c.tool.Name + " yet.")
			return
		}
		h.after()
		return
	}
	lost := h.text != "" && !h.arrived()
	_, known := h.session(c.tool)
	h.settle()
	h.menu = nil
	switch {
	case lost:
		h.showSwitch(c.tool.Name + " closed before it got the handoff.")
		return
	case code != 0 && !known && time.Since(c.started) < 3*time.Second:
		h.print("\r\n" + paint(faint, fmt.Sprintf("%s: %s closed at once. %s needs a recent version of it. To update:\r\n  %s", app, c.tool.Name, app, c.tool.Install)) + "\r\n")
	case len(h.legs) > 0:
		h.print("\r\n" + paint(faint, "To carry on later, in any of your tools: "+app) + "\r\n")
	}
	h.quit(code)
}

// output shows what the tool prints, or holds it while a menu is open.
func (h *Host) output(b []byte) {
	if h.menu != nil {
		h.hold(b)
		return
	}
	if h.card { // the first output of a tool that was just opened
		h.card = false
		h.print("\x1b[?1049l" + resetTerminal)
		if h.marker != "" {
			cols, _ := h.size()
			h.print("\r\n\x1b[J" + paint(bold, app) + "  " + strings.Join(wrap(h.marker, cols-len(app)-2), "\r\n"+strings.Repeat(" ", len(app)+2)) + "\r\n\r\n")
			h.marker = ""
		}
	}
	h.cur.track(b)
	os.Stdout.Write(b)
}

// Run hosts the tools until the last one closes, and returns its exit code.
func (h *Host) Run(begin func()) (int, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return 1, errors.New("this needs a terminal")
	}
	defer os.RemoveAll(h.run)
	old, err := term.MakeRaw(fd)
	if err != nil {
		return 1, err
	}
	defer term.Restore(fd, old)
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
		if cancel(); len(h.asking) > 0 {
			time.Sleep(50 * time.Millisecond)
		}
	}()
	cols, _ := h.size()
	h.noteSize(cols)
	begin()
	for !h.over {
		var out chan []byte
		var done chan struct{}
		if h.cur != nil {
			out, done = h.cur.out, h.cur.done
		}
		select {
		case b := <-h.keys:
			h.input(b)
		case b, ok := <-out:
			if !ok {
				h.cur.out = nil // closed; its exit arrives next
				continue
			}
			h.output(b)
		case <-done:
			h.ended()
		case f := <-h.later:
			f()
		case <-resize:
			cols, _ := h.size()
			h.noteSize(cols)
			if h.cur != nil {
				pty.InheritSize(os.Stdin, h.cur.pty)
			}
			if h.menu != nil {
				if h.menu.page == "" {
					h.menu.remake() // the gauges depend on the width
				}
				h.draw()
			}
		case <-end:
			if h.cur != nil {
				h.stop()
				h.settle()
			}
			h.quit(143)
		case <-tick.C:
			h.tick()
		}
	}
	if h.card { // only modelbaton's own screen was open
		h.print("\x1b[?1049l" + resetTerminal)
	}
	return h.code, nil
}
