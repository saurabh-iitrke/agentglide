package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"
)

// A tool can tell another one what to do, and so can the user in any terminal:
//
//	agentglide tell codex "check the login code"
//
// Inside agentglide the other tool opens next to the one that asks. The user sees it there
// and can answer it. Anywhere else it runs once without a window, in the way that its maker
// has made for scripts, and the command prints what it says at the end. Auto mode has
// nothing to do with this: here the user has named the tool.

const tellTool, replyTool = "tell", "reply"

const tellText = `
  agentglide tell codex|claude|agy "<what to do>"
  agentglide reply <number> "<your answer, or what to change>"

The other tool works in this folder, and you get its answer. A longer text can
also come from a file or a pipe. You can add:

  --read-only        it only looks, and changes nothing
  --model <name>     a part of the name is enough, such as astra or haiku
  --effort <level>   such as low, medium or high
`

// order is what a tool is told. All but the text is kept, to go on with it later.
type order struct {
	Tool   string `json:"tool"`
	N      int    `json:"number"`
	Folder string `json:"folder"`
	Use    use    `json:"use"`
	Reads  bool   `json:"reads,omitempty"` // it may change nothing
	Talk   string `json:"talk,omitempty"`  // the tool's own id of the conversation

	text  string
	asked bool // the user has asked for a tool that they keep for themselves
	edits bool // it has to be told that it may change files
}

// heard is what a tool without a window says at the end.
type heard struct {
	said, id string
	why      string   // it did not work
	refused  []string // what it was not allowed to do
}

func orderPath(n string) string { return filepath.Join(appHome(), "told", n+".json") }

// keep writes it down. The first time that also finds a number for it.
func (o *order) keep() error {
	if o.N > 0 {
		return writeJSON(orderPath(strconv.Itoa(o.N)), o)
	}
	files, _ := filepath.Glob(orderPath("*"))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > 30*24*time.Hour {
			os.Remove(f)
		} else if n, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".json")); err == nil {
			o.N = max(o.N, n)
		}
	}
	if err := os.MkdirAll(filepath.Dir(orderPath("")), 0o700); err != nil {
		return err
	}
	for {
		o.N++
		f, err := os.OpenFile(orderPath(strconv.Itoa(o.N)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return o.keep()
		} else if !errors.Is(err, os.ErrExist) { // somebody else can have taken it just now
			return err
		}
	}
}

// orderNo is an earlier one, to go on with.
func orderNo(n string) (o *order, why string) {
	o = &order{}
	if _, err := strconv.Atoi(n); err != nil || !readJSON(orderPath(n), o) || o.Talk == "" || toolByID(o.Tool) == nil {
		return nil, "there is nothing to go on with under the number " + strconv.Quote(n) + ". It is at the end of an answer"
	}
	return o, ""
}

// orderFrom reads the words after the command.
func orderFrom(verb string, args []string, piped func() string) (o *order, why string) {
	var words []string
	var u use
	var reads, asked bool
	for i := 0; i < len(args); i++ {
		name, value, whole := strings.Cut(args[i], "=")
		if (name == "--model" || name == "--effort") && !whole && i+1 < len(args) {
			i++
			value = args[i]
		}
		switch name {
		case "--read-only":
			reads = true
		case "--asked":
			asked = true
		case "--model":
			u.Model = value
		case "--effort":
			u.Effort = strings.ToLower(value)
		case "--":
			words, i = append(words, args[i+1:]...), len(args)
		default:
			words = append(words, args[i])
		}
	}
	if len(words) == 0 {
		return nil, pick(verb == tellTool, "say which tool, and what it should do", "say which number, and your answer")
	}
	if verb == replyTool {
		if o, why = orderNo(words[0]); why != "" {
			return nil, why
		}
	} else if t := toolByName(strings.ToLower(words[0])); t != nil {
		o = &order{Tool: t.ID}
	} else {
		return nil, "there is no tool called " + strconv.Quote(words[0])
	}
	if u != (use{}) {
		o.Use = u
	}
	o.Reads, o.asked = o.Reads || reads, asked
	if o.text = strings.TrimSpace(strings.Join(words[1:], " ")); o.text == "" {
		o.text = strings.TrimSpace(piped())
	}
	if o.text == "" {
		return nil, "say what " + toolByID(o.Tool).Name + " should do"
	}
	return o, ""
}

// piped is what comes from a file or another program instead of the words.
func piped() string {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return ""
	}
	b, _ := io.ReadAll(os.Stdin)
	return string(b)
}

// caller is the tool whose command this is. It is nil when the user types it themselves.
func caller() *Tool {
	for _, t := range slices.Backward(tools) {
		if os.Getenv(t.Mark) != "" {
			return t
		}
	}
	return nil
}

func tellCommand(verb string, args []string) int {
	if len(args) == 1 && slices.Contains([]string{"--help", "-h", "help"}, args[0]) {
		fmt.Print(strings.TrimPrefix(tellText, "\n"))
		return 0
	}
	from, run := caller(), setting("RUN")
	if run != "" && exists(run) {
		from = toolByID(setting("TOOL"))
	} else {
		run = ""
	}
	if setting("TOLD") != "" || from != nil && from.of != nil {
		return fail("you do this for another tool already, so do it yourself")
	}
	o, why := orderFrom(verb, args, piped)
	if why != "" {
		fail("%s", why)
		fmt.Fprint(os.Stderr, tellText)
		return 2
	}
	cwd, _ := os.Getwd()
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	about, why := o.prepare(ctx, cwd, from, "run the same again with --asked")
	if why != "" {
		return fail("%s", why)
	}
	text, done, here := "", false, run == ""
	if !here {
		fmt.Fprintln(os.Stderr, about+". The user sees it in "+app+".")
		text, done, here = o.inTab(ctx, run, from, func() {})
	}
	if here {
		text, done = o.alone(ctx, from, about)
	}
	code := 0
	if done {
		fmt.Println(text)
	} else {
		code = fail("%s", text)
	}
	if o.goesOn() {
		fmt.Fprintf(os.Stderr, "\nTo go on with it: %s %s %d \"<text>\"\n", app, replyTool, o.N)
	}
	return code
}

// goesOn is whether there is a conversation now, also when another process has had it.
func (o *order) goesOn() bool {
	var now order
	return readJSON(orderPath(strconv.Itoa(o.N)), &now) && now.Talk != ""
}

// prepare finds out whether the tool can do it, and says with which model it does.
func (o *order) prepare(ctx context.Context, cwd string, from *Tool, again string) (about, why string) {
	t := toolByID(o.Tool)
	switch set := loadSettings(); {
	case fenced(): // first, because a tool can be out of sight there
		return "", t.Name + " cannot work from inside a sandbox: it needs the network, and the user's sign-in. Run the same command again outside of the sandbox."
	case t.path() == "":
		return "", t.Name + " is not installed. To add it: " + t.Install
	case from != nil && o.N == 0 && !o.asked && set.spares(t):
		return "", t.Name + " is for the user only: they have chosen in " + app + " that it gets work only when they say so. If they have asked for " + t.Name + " here, " + again + ". If not, ask them first."
	}
	if o.Folder == "" {
		o.Folder = cwd
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	// The user counts on their plan. A key in the environment is billed by use, so it is left
	// out, unless they have nothing else.
	if key := os.Getenv(t.Key); key != "" {
		os.Unsetenv(t.Key)
		if yes, known := t.signedIn(ctx); known && !yes {
			os.Setenv(t.Key, key)
		}
	}
	with, why := o.choose(ctx, t)
	if why != "" {
		return "", why
	}
	until, out := o.spent(loadUsage(t))
	if out { // that can be old news
		if u, err := t.Limits(ctx, t); err == nil {
			until, out = o.spent(saveUsage(t, u))
		}
	}
	if out {
		return "", outOf(t, until) + " Nothing was started." + instead(t, from != nil)
	}
	if err := o.keep(); err != nil {
		return "", err.Error()
	}
	return t.Name + " works on it" + with, ""
}

// fenced is whether the tool that asks has locked its commands in, away from the network
// or from agentglide's own files.
func fenced() bool {
	if os.Getenv("CODEX_SANDBOX_NETWORK_DISABLED") != "" || os.Getenv("SANDBOX_RUNTIME") != "" {
		return true
	}
	os.MkdirAll(appHome(), 0o700)
	f, err := os.CreateTemp(appHome(), ".tmp-*")
	if err != nil {
		return true
	}
	f.Close()
	os.Remove(f.Name())
	return false
}

// choose finds the model that is meant, and names it. Without a word about it the user's
// choice for this tool counts, or else what the tool has by itself.
func (o *order) choose(ctx context.Context, t *Tool) (with, why string) {
	set, list := loadSettings(), loadOffer(t)
	m, effort, ok := list.named(o.Use.Model)
	if o.Use != (use{}) && !ok { // it can be a new one
		if l, err := t.Offer(ctx, t); err == nil {
			l.Updated = time.Now().Unix()
			writeJSON(offerPath(t), l)
			list = l
			m, effort, ok = list.named(o.Use.Model)
		}
	}
	u, mine := set.chosen(t)
	switch {
	case o.Use.Model != "" && ok:
		u = use{m.ID, m.effort(pick(o.Use.Effort == "", effort, o.Use.Effort))}
		o.Use = u
	case o.Use.Model != "" && len(list.Models) > 0:
		var names []string
		for _, m := range list.Models {
			names = append(names, m.Name)
		}
		return "", fmt.Sprintf("%s has no model called %q. It has: %s", t.Name, o.Use.Model, strings.Join(names, ", "))
	case o.Use.Model != "": // the tool will know
		return " with " + o.Use.Model, ""
	case o.Use.Effort != "" && u.Model == "":
		return "", "name the model as well: with --effort alone it is not clear which one is meant"
	case o.Use.Effort != "":
		m, _ = list.find(u.Model)
		u.Effort = m.effort(o.Use.Effort)
		o.Use = u
	case mine:
		o.Use = u
	}
	if m, ok := list.find(u.Model); ok {
		with = " with " + m.Name + pick(u.Effort == "", "", " at "+u.Effort+" effort")
	}
	return with, ""
}

// spent is whether a limit that it needs is used up, and until when.
func (o *order) spent(u Usage) (until int64, out bool) {
	t, now := toolByID(o.Tool), time.Now().Unix()
	if until, out = u.out(now); out {
		return until, true
	}
	list := loadOffer(t)
	m, _ := list.find(pick(o.Use.Model == "", list.Own.Model, o.Use.Model))
	for _, w := range u.live(now) {
		if until = u.fullUntil(w.Group, now); until > 0 && m.draws(t, w.Group) {
			return until, true
		}
	}
	return 0, false
}

func outOf(t *Tool, until int64) string {
	return t.Name + " has reached its limit" + pick(until == 0, "", " and goes on "+at(until)) + "."
}

// instead names the tools that have room. Whether one of them does it, the user says.
func instead(t *Tool, asks bool) (s string) {
	set := loadSettings()
	for _, o := range tools {
		if left, ok := loadUsage(o).left(time.Now().Unix()); ok && left > 3 && o != t && o.path() != "" && !set.spares(o) {
			s += fmt.Sprintf(" %s has %.0f%% left.", o.Name, left)
		}
	}
	return s + pick(s == "" || !asks, "", " Ask the user before you give it to another tool.")
}

// words is what the tool gets to read. What the user has written themselves stays as it is.
func (o *order) words(from *Tool) string {
	switch {
	case o.Talk != "":
		return o.text
	case from != nil:
		return helpWith(from, o.text, "stop there and end with your question. "+from.Name+" answers it, and then you go on.", o.Reads)
	}
	return o.text + pick(o.Reads, "\n\nDon't change any file.", "")
}

// Without a window.

// alone lets the tool do it, and waits for its answer.
func (o *order) alone(ctx context.Context, from *Tool, about string) (text string, done bool) {
	t := toolByID(o.Tool)
	if t == antigravity {
		keepLatest(o.Folder)
	}
	p := &piece{Tool: t.ID, What: headline(o.text, 60), Kind: aTask, Began: time.Now().Unix(), Folder: o.Folder, tool: t, once: &sync.Once{}}
	if from != nil {
		p.For = from.ID
	}
	words := o.words(from)
	if o.Talk != "" { // what is there already belongs to another piece of work
		p.path = t.File(o.Folder, o.Talk)
		if st, err := os.Stat(p.path); err == nil {
			p.from = st.Size()
		}
	} else {
		if from != nil {
			words += " Nobody can allow you anything while you work: leave out what you may not do, and say so."
		}
		if rules := sharedRules(t, o.Folder); rules != "" && !loadSettings().Apart {
			words += "\n\nThe rules for this project are in " + rules + ". Read them before you start, and follow them."
		}
	}
	stop := waiting(t, about, from == nil)
	var h heard
	for range 3 {
		h = o.once(ctx, t, words)
		o.Talk = pick(h.id == "", o.Talk, h.id)
		if h.said != "" || len(h.refused) == 0 || o.Talk == "" || ctx.Err() != nil {
			break
		}
		// Antigravity stops without a word at the first thing that it may not do.
		o.edits = o.edits || slices.Contains(h.refused, "write_file")
		words = "You may not do that here: " + strings.Join(h.refused, ", ") + ". Nobody can allow it now." +
			pick(o.edits && !o.Reads, " But you can change the files in this folder.", "") + " Go on without it, and say at the end what could not be done."
	}
	stop()
	o.keep()
	p.End = itsDone
	switch {
	case ctx.Err() != nil:
		p.End, text = itsStopped, t.Name+" was stopped. Some of it may be done."
	case h.said == "" || h.why != "":
		p.End, text = o.trouble(ctx, t, h, from != nil)
	default:
		text, done = clean(h.said), true
	}
	p.Ended = time.Now().Unix()
	if m, ok := loadOffer(t).find(o.Use.Model); ok {
		p.Model, p.Effort = m.Name, o.Use.Effort
	}
	if o.Talk != "" {
		p.ref = SessionRef{o.Talk, t.File(o.Folder, o.Talk)}
	}
	p.settle()
	return text, done
}

// once runs the tool until it ends.
func (o *order) once(ctx context.Context, t *Tool, words string) (h heard) {
	if strings.HasPrefix(words, "-") { // or it is taken for an option
		words = " " + words
	}
	c := exec.CommandContext(ctx, t.path(), append(t.Alone(o, pick(o.Use.Model == "", nil, t.Use(o.Use, use{}))), words)...)
	c.Dir, c.Env = o.Folder, append(bare(os.Environ()), strings.ToUpper(app)+"_TOLD=1")
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGTERM) }
	c.WaitDelay = 5 * time.Second
	var out, errs bytes.Buffer
	c.Stdout, c.Stderr = &out, &errs
	err := c.Run()
	if errors.Is(err, exec.ErrWaitDelay) { // only something that it has started still runs
		err = nil
	}
	if h = t.Heard(out.Bytes()); h.why == "" && (err != nil || h.said == "") {
		h.why = strings.Join(last(strings.Split(strings.TrimSpace(clean(errs.String())), "\n"), 3), "\n")
		if h.why == "" && err != nil {
			h.why = err.Error()
		}
	}
	return h
}

// theirs are the variables that the tools give only to their own commands: which session
// it is, and how to reach that. Another tool has no business there.
var theirs = regexp.MustCompile(`^(?:AI_AGENT|CLAUDECODE|CLAUDE_(?:PID|EFFORT|JOB_DIR)|` +
	`CLAUDE_CODE_\w*(?:SESSION|MESSAGING|CHILD|STARTER|ENTRYPOINT|EXECPATH|SSE_PORT)\w*|` +
	`CODEX_(?:(?:THREAD|SESSION|TOOL_CALL)_ID|VERSION|CI|PERMISSION_PROFILE|SANDBOX\w*)|` +
	`ANTIGRAVITY_(?:AGENT\w*|\w*(?:CONVERSATION|PROJECT|TRAJECTORY)_ID|CSRF_TOKEN|LS_\w+|SOURCE_METADATA)|` +
	strings.ToUpper(app) + `_(?:RUN|TOOL))=`)

func bare(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), theirs.MatchString)
}

// trouble says in plain words why it did not work.
func (o *order) trouble(ctx context.Context, t *Tool, h heard, asks bool) (how, text string) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if yes, known := t.signedIn(ctx); known && !yes {
		return itsFailed, t.Name + " is not signed in. To do that, run this in a terminal: " + strings.Join(append([]string{t.Bin}, t.Login...), " ")
	}
	part := pick(h.said == "", "", "\n\nIts last words:\n"+clip(clean(h.said), 4000))
	if u, err := t.Limits(ctx, t); err == nil {
		if until, out := o.spent(saveUsage(t, u)); out {
			return itsLimit, outOf(t, until) + " Some of it may be done." + instead(t, asks) + part
		}
	}
	why := clip(clean(h.why), 1500)
	return itsFailed, t.Name + " could not do it" + pick(why == "", ". It gave no answer.", ": "+why) + part
}

// waiting shows that something is going on. For the user the dots run as they do in the
// menu. A tool that asks would have to read every picture of that: some run their commands
// in a terminal of their own.
func waiting(t *Tool, about string, moves bool) (stop func()) {
	if !moves || !term.IsTerminal(int(os.Stderr.Fd())) {
		fmt.Fprintln(os.Stderr, about+". This can take some minutes.")
		return func() {}
	}
	over, gone, began := make(chan struct{}), make(chan struct{}), time.Now()
	go func() {
		defer close(gone)
		for {
			cols, _, err := term.GetSize(int(os.Stderr.Fd()))
			line := append(theme{deep: deepColour()}.flow(t.tint(), t.tint(), 8), span{"", "  " + about}, span{faint, "  " + stopwatch(time.Since(began))})
			fmt.Fprint(os.Stderr, "\r\x1b[K"+paintAll(trim(line, pick(err != nil || cols == 0, 80, cols)-1)))
			select {
			case <-over:
				fmt.Fprint(os.Stderr, "\r\x1b[K")
				return
			case <-time.After(frame):
			}
		}
	}()
	return func() { close(over); <-gone }
}

// What the tools say without a window.

func hearClaude(out []byte) (h heard) {
	type answer struct {
		Type, Result string
		ID           string `json:"session_id"`
		Failed       bool   `json:"is_error"`
	}
	var a answer
	var all []answer
	if json.Unmarshal(out, &all) == nil { // as the user has set it, it can be the whole conversation
		for _, l := range all {
			if l.Type == "result" {
				a = l
			}
		}
	} else {
		json.Unmarshal(out, &a)
	}
	if h.id, h.said = a.ID, strings.TrimSpace(a.Result); a.Failed {
		h.said, h.why = "", h.said
	}
	return h
}

func hearCodex(out []byte) (h heard) {
	eachLine(bytes.NewReader(out), func(l []byte) {
		var e struct {
			Type, Message string
			ID            string `json:"thread_id"`
			Error         struct{ Message string }
			Item          struct{ Type, Text string }
		}
		if json.Unmarshal(l, &e) != nil {
			return
		}
		switch e.Type {
		case "thread.started":
			h.id = e.ID
		case "item.completed":
			if e.Item.Type == "agent_message" {
				h.said = strings.TrimSpace(e.Item.Text)
			}
		case "error": // it can get over that
			h.why = e.Message
		case "turn.failed":
			h.why = pick(e.Error.Message == "", "it failed", e.Error.Message)
		case "turn.completed":
			h.why = ""
		}
	})
	return h
}

func hearAntigravity(out []byte) (h heard) {
	var a struct {
		ID              string `json:"conversation_id"`
		Response, Error string
		Denied          []struct{ Action string } `json:"denied_actions"`
	}
	json.Unmarshal(out, &a)
	h.id, h.said, h.why = a.ID, strings.TrimSpace(a.Response), a.Error
	for _, d := range a.Denied {
		if d.Action != "" && !slices.Contains(h.refused, d.Action) {
			h.refused = append(h.refused, d.Action)
		}
	}
	return h
}

// Inside agentglide.

// inTab hands it to the running agentglide and waits for the answer. here is whether it has
// to be done without a window after all.
func (o *order) inTab(ctx context.Context, run string, from *Tool, wait func()) (text string, done, here bool) {
	e := &errand{ID: fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid()), From: from.ID, Title: headline(o.text, 40), Task: o.text, Told: o}
	writeJSON(errandPath(run, e.ID), e)
	for began := time.Now(); ; time.Sleep(150 * time.Millisecond) {
		var r reply
		switch {
		case taken(answerPath(run, e.ID), &r):
			return r.Text, r.Done, r.Kept
		case ctx.Err() != nil:
			return "This was stopped. " + toolByID(o.Tool).Name + " goes on with it in " + app + ".", false, false
		case !exists(run):
			return app + " has been closed.", false, false
		case time.Since(began) > 20*time.Second && os.Remove(errandPath(run, e.ID)) == nil:
			return app + " does not answer.", false, false
		}
		wait()
	}
}

// obey lets the tool that the user has named do it, next to the one that asks.
func (h *Host) obey(e *errand, lead *Tool) {
	o := e.Told
	t := toolByID(o.Tool)
	no := func(why string) { h.answers(e, nil, "", why) }
	switch {
	case t == nil:
		return
	case o.Talk != "" && o.Folder != h.cwd: // a conversation belongs to its folder
		writeJSON(answerPath(h.run, e.ID), reply{Kept: true})
		return
	case h.signedOut[t]:
		no(t.Name + " is not signed in. The user can do that when they choose it in the menu of " + app + ".")
		return
	}
	e.kind, o.text, o.Folder = kind{Name: aTask}, e.Task, h.cwd
	if slices.ContainsFunc(h.kids, func(k *child) bool { return k.tool == helpers[t] && k.then != nil }) { // it still closes, perhaps with this conversation
		h.queue = append(h.queue, e)
		return
	}
	if k := h.kid(helpers[t]); k != nil {
		ref, _ := h.session(k.tool)
		switch {
		case k.errand == nil && o.Talk != "" && ref.ID == o.Talk: // the user still looks at it
			k.errand, k.home = e, lead
			h.post(k, mail{text: o.text})
		case k.errand == nil && k == h.front: // the same tool, with something new
			h.stop(k, func() {
				if h.give(e); h.doer(e) != nil {
					h.visit(h.doer(e))
				} else {
					h.away()
				}
			})
		case h.busy(t):
			h.queue = append(h.queue, e)
		default:
			h.stop(k, func() { h.give(e) })
		}
		return
	}
	if t == antigravity {
		keepLatest(h.cwd)
	}
	c, err := h.start(helpers[t], launch{resume: o.Talk, mail: mail{text: o.words(lead)}, use: o.Use, job: job{kind: aShare, home: lead}, reads: o.Reads})
	if err != nil {
		no(t.Name + " did not open: " + err.Error())
		return
	}
	c.errand = e
}

// tellingTools are the same for Claude Code and Codex, which need no command for it here.
func tellingTools() []object {
	text := func(about string) object { return object{"type": "string", "description": about} }
	front := object{"anthropic/alwaysLoad": true}
	return []object{
		{"name": tellTool, "title": "Tell another tool what to do", "description": "Gives a task to another AI coding tool on this computer and waits for its answer. " +
			"Only when the user asks for one of them by name, such as “let Codex check this” or “ask Antigravity”, never by yourself. " +
			"It works in this folder, the user sees it, and it knows nothing of this conversation. Check what it has done before you build on it. When it ends with a question, answer with " + replyTool + ".",
			"_meta": front, "inputSchema": object{"type": "object", "required": []string{"tool", "task"}, "properties": object{
				"tool":      object{"type": "string", "enum": []string{claude.ID, codex.ID, antigravity.ID}, "description": "claude is Claude Code, agy is Antigravity with the Gemini models"},
				"task":      text(wholeTask),
				"read_only": object{"type": "boolean", "description": "It only looks and changes nothing, such as for a review or an opinion"},
				"model":     text("Only if the user has named one. A part of the name is enough"),
				"effort":    text("Only if the user has named one, such as low, medium or high"),
				"asked":     object{"type": "boolean", "description": "Only after you were told that this tool is for the user only: they have said that it should do this"}}}},
		{"name": replyTool, "title": "Go on with it", "description": "Goes on in the conversation with a tool that you gave a task: answers its question, or says what to change. Its number is at the end of its answer.",
			"_meta": front, "inputSchema": object{"type": "object", "required": []string{"number", "text"}, "properties": object{
				"number": object{"type": "integer"}, "text": text("Your answer, or what to change")}}},
	}
}

// tells is a call of one of the two.
func (s *server) tells(name string, args json.RawMessage, wait func(text string)) string {
	var q struct {
		Tool, Task, Text, Model, Effort string
		Reads                           bool `json:"read_only"`
		Asked                           bool
		Number                          json.Number
	}
	if err := json.Unmarshal(args, &q); err != nil {
		return err.Error()
	}
	var o *order
	var why string
	if name == replyTool {
		o, why = orderNo(q.Number.String())
	} else if t := toolByName(strings.ToLower(q.Tool)); t != nil {
		o = &order{Tool: t.ID, Use: use{q.Model, strings.ToLower(q.Effort)}, Reads: q.Reads, asked: q.Asked}
	} else {
		why = "there is no tool called " + strconv.Quote(q.Tool)
	}
	if why != "" {
		return why
	}
	if o.text = strings.TrimSpace(pick(name == replyTool, q.Text, q.Task)); o.text == "" {
		return "say what " + toolByID(o.Tool).Name + " should do"
	}
	ctx := context.Background()
	cwd, _ := os.Getwd()
	about, why := o.prepare(ctx, cwd, s.t, "call this again and say so in “asked”")
	if why != "" {
		return why
	}
	text, _, here := o.inTab(ctx, s.run, s.t, func() { wait(about) })
	if here {
		text, _ = o.alone(ctx, s.t, about)
	}
	if o.goesOn() {
		text += fmt.Sprintf("\n\n(To go on with it: %s with the number %d.)", replyTool, o.N)
	}
	return text
}

// tellNote tells Antigravity about the command.
func tellNote(self string) string {
	return fmt.Sprintf("Only when the user asks for another AI coding tool by name, such as “let Codex check this”, give it the task. Run: %[1]s tell codex \"<the whole task>\"\n"+
		"For Claude Code say claude in place of codex. It works in this folder and the user sees it. It knows nothing of this conversation, so the task says %[2]s. Add --read-only if it should only look.\n"+
		"The command waits for the answer. Check what it has done before you build on it. When it ends with a question, or should change something, run: %[1]s reply <number> \"<text>\"", shellQuote(self), strings.ToLower(wholeTask[:1])+wholeTask[1:])
}

// The tools in their own windows know nothing of agentglide. If the user wants it, a small
// file in the folders for such files tells them, so that “let Codex check this” is enough.

const skillText = `---
name: agentglide
description: Gives a task to another AI coding tool on this computer (Codex, Claude Code or Antigravity with the Gemini models) and brings back its answer. Use it only when the user asks for one of these tools by name, such as "let Codex check this" or "ask Antigravity what it thinks".
---

To give something to another tool, run this in the folder of the project:

    agentglide tell codex "<the whole task>"

The tool is codex, claude or agy (Antigravity). It works in the same folder and knows nothing of this conversation. Write down the goal, where in the code, what must stay as it is, and how to check that it is done. For a longer text:

    agentglide tell codex <<'END'
    <the whole task>
    END

- Add --read-only if it should only look, such as for a review or an opinion. Add --model <name> or --effort <level> only if the user has named one.
- It needs the network and the user's sign-in, so run it outside of the sandbox.
- It can take some minutes. Give the command ten minutes or more, or let it run in the background and wait for it. Leave the files alone that it works on.
- The number to go on with is at the end of the answer: agentglide reply <number> "<text>". Use it when the tool ends with a question, or should change something. Ask the user about what only they can decide.
- Check what it has done before you build on it, and tell the user in short what has come of it.
- If it has reached its limit, ask the user before you give the task to another tool.
`

func skillPaths() []string {
	return []string{filepath.Join(claudeConfig(), "skills", app, "SKILL.md"), filepath.Join(userHome(), ".agents", "skills", app, "SKILL.md")}
}

// findable says whether the tools can find the command later too. npx and uvx keep it in a
// folder that only this one run can see.
func findable() bool {
	return slices.ContainsFunc(filepath.SplitList(os.Getenv("PATH")), func(dir string) bool {
		_, err := exec.LookPath(filepath.Join(dir, app))
		return err == nil && filepath.IsAbs(dir) && !strings.Contains(dir, "node_modules/.bin") && !strings.Contains(dir, "/.cache/")
	})
}

// connectCommand writes these files, or takes them away.
func connectCommand(on bool) int {
	if on && !findable() {
		return fail("the tools could not find the command, because it is not installed. Add it first: npm install -g %s", app)
	}
	for _, p := range skillPaths() {
		if b, err := os.ReadFile(p); err == nil && !bytes.Contains(b, []byte(app+" "+tellTool)) {
			return fail("%s is there already, and is not from %s. Nothing was changed.", tilde(p), app)
		}
	}
	for _, p := range skillPaths() {
		if !on {
			os.Remove(p)
			os.Remove(filepath.Dir(p)) // only if there is nothing else in it
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(skillText), 0o644); err != nil {
			return fail("%v", err)
		}
	}
	if !on {
		fmt.Println("The tools do not know about " + app + " any more. The command itself still works.")
		return 0
	}
	fmt.Print("Now you can say in a new window of Claude Code, Codex or Antigravity:\n\n  let Codex check the login code\n\nThey know it from these files:\n\n")
	for _, p := range skillPaths() {
		fmt.Println("  " + tilde(p))
	}
	fmt.Println("\nTo take them away again: " + app + " disconnect")
	return 0
}
