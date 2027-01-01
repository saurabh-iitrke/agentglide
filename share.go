package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Auto mode: the tool that the user works in keeps what has to be decided, and gives
// clear parts away, whatever kind of work they are. agentglide opens another tool for
// each of them, or the same one with a smaller model, and brings the answer back. When
// such a helper meets a decision that nobody has thought of, it asks the tool in front,
// which knows the whole conversation, and that one asks the user if it has to. The user
// sees who is at what, can look in at any time, and is asked where a tool needs them.
//
// The tools find tools of agentglide's for this. Antigravity has them as commands. They
// talk to the running agentglide through files in the folder of this run.

const shareTool, answersTool, decideTool, askTool = "share_work", "shared_answers", "decide", "ask_lead"

// errand is a part of its work that a tool gives away.
type errand struct {
	ID    string   `json:"id"`
	From  string   `json:"from"`
	Kind  string   `json:"kind"`       // in its own words
	Hard  string   `json:"difficulty"` // easy, normal or hard
	Size  string   `json:"size"`
	Title string   `json:"title"`
	Task  string   `json:"task"`
	Files []string `json:"files,omitempty"`
	Told  *order   `json:"told,omitempty"` // the user has named who does it

	kind  kind
	tried []*Tool
	asks  string // what has to be decided before it can go on

	// For what agentglide itself lets a tool do for the user.
	then  func(c *child, said string) // gets the answer, or nothing and why
	only  *Tool                       // who has to do it
	with  use                         // and with what
	about string                      // what it is, for the summary
	off   bool                        // nobody needs it any more
}

// reply is what comes back: first who has it, or why nobody does, and later the
// answer.
type reply struct {
	Kept bool   `json:"kept,omitempty"` // the tool should do it itself
	Done bool   `json:"done,omitempty"`
	Text string `json:"text"`
}

const aShare = "share"

func autoPath(run string) string        { return filepath.Join(run, "auto") }
func errandPath(run, id string) string  { return filepath.Join(run, "errand-"+id+".json") }
func takenPath(run, id string) string   { return filepath.Join(run, "taken-"+id+".json") }
func answerPath(run, id string) string  { return filepath.Join(run, "answer-"+id+".json") }
func partPath(run, tool string) string  { return filepath.Join(run, "part-"+tool+".json") }   // what a helper has to do
func questPath(run, id string) string   { return filepath.Join(run, "question-"+id+".json") } // from a helper
func askedPath(run, id string) string   { return filepath.Join(run, "asked-"+id+".json") }    // the same, for the tool in front
func decidePath(run, id string) string  { return filepath.Join(run, "decide-"+id+".json") }   // from that one
func decidedPath(run, id string) string { return filepath.Join(run, "decided-"+id+".json") }  // and for the helper

// setAuto turns auto mode on or off, also for the tools that are open.
func (h *Host) setAuto(on bool) {
	h.set.Auto = on
	h.set.save()
	h.showAuto()
	if on {
		h.learnKinds()
	}
}

func (h *Host) showAuto() {
	if h.set.Auto {
		os.WriteFile(autoPath(h.run), nil, 0o600)
	} else {
		os.Remove(autoPath(h.run))
	}
}

// taken reads a file that another process has left, once.
func taken(path string, v any) bool { ok := readJSON(path, v); return os.Remove(path) == nil && ok }

// errands looks after the parts that have been given away.
func (h *Host) errands() {
	waiting := h.queue
	h.queue = nil
	for _, e := range waiting {
		h.give(e)
	}
	files, _ := filepath.Glob(errandPath(h.run, "*"))
	for _, f := range files {
		var e errand
		if taken(f, &e) {
			h.give(&e)
		}
	}
	h.decisions()
	for _, c := range slices.Clone(h.kids) {
		e := c.errand
		if e == nil && c.tool.of != nil && c != h.front && c.then == nil { // the user has left it
			h.stop(c, func() {})
		}
		if e == nil || c.then != nil || c.state == "working" || c.state == "blocked" || c.mail.text != "" {
			continue
		}
		switch {
		case c.refused != nil && e.Told != nil:
			h.answers(e, c, "", outOf(c.tool.real(), c.refused.ResetsAt)+" Some of it may be done."+instead(c.tool.real(), true))
		case c.refused != nil: // its limit has ended before the work
			h.unfinished(e, c)
			h.drop(c)
			h.give(e)
		case c.stopped:
			c.stopped = false
			h.answers(e, c, "", "The user has stopped "+c.tool.Name+" in the middle of “"+e.Title+"”. Some of it may be done. Ask them before you go on with it.")
		case c.finished && time.Since(c.changed) > 700*time.Millisecond:
			said := h.lastWords(c)
			if said == "" && time.Since(c.changed) < 5*time.Second {
				continue // it can take a moment to write it down
			}
			c.finished = false
			how := "%s has done “%s”. Its answer:\n\n%s"
			if c.refusing {
				how = "%s has ended “%s” after a question to the user, so some of it may not be done. Check that. Its last words:\n\n%s"
			}
			text := fmt.Sprintf(how, c.tool.Name, e.Title, pick(said == "", "(none; look at the files)", clip(said, 12000)))
			if e.Told != nil && !c.refusing && said != "" { // who has asked knows what it is about
				text = clip(clean(said), 30000)
			}
			h.answers(e, c, said, text)
		}
	}
	h.uncollected()
}

// unfinished writes down for the next one that c has begun with a part and cannot finish it.
func (h *Host) unfinished(e *errand, c *child) {
	e.only = nil
	if e.then == nil {
		part := h.lastWords(c)
		e.Task += "\n\n" + c.tool.Name + " had begun with this and had to stop, so some of it may be done. Look at the files first." +
			pick(part == "", "", " Its last words: "+clip(part, 1500))
	}
	e.tried = append(e.tried, c.tool.real())
}

// spare keeps a tool for the user, or lets agentglide use it by itself again. A part of
// the work that it has now goes to somebody else, unless the user is looking at it.
func (h *Host) spare(t *Tool) {
	for _, k := range prompts { // what they chose before that does not count any more
		if h.set.Hands[k.Name].Tool == t.ID {
			delete(h.set.Hands, k.Name)
		}
	}
	h.set.spare(t)
	for _, c := range slices.Clone(h.kids) {
		if e := c.errand; h.set.spares(t) && c.tool.real() == t && e != nil && e.then == nil && e.Told == nil && c.then == nil && c != h.front {
			h.unfinished(e, c)
			c.errand, c.home, e.asks = nil, nil, ""
			os.Remove(partPath(h.run, c.tool.ID))
			os.Remove(askedPath(h.run, e.ID))
			h.say(t.Colour, "%s stops, and “%s” goes on without it", t.Name, short(e.Title, 30))
			h.stop(c, func() { h.give(e) })
		}
	}
}

// decisions brings what a helper cannot decide to the tool in front, and back what that
// one says.
func (h *Host) decisions() {
	var open []*errand
	for _, c := range h.kids {
		e := c.errand
		if e == nil || e.then != nil || e.Told != nil {
			continue
		}
		var q, d reply
		if taken(questPath(h.run, e.ID), &q) {
			e.asks = q.Text
			writeJSON(askedPath(h.run, e.ID), reply{Text: fmt.Sprintf("%s cannot go on with “%s” before this is decided:\n\n%s\n\nDecide it, from all that you know of the work and of what the user wants. "+
				"Only if you cannot, ask the user. Then call %s with the part “%s” and your decision.", c.tool.Name, e.Title, e.asks, decideTool, e.Title)})
		}
		if e.asks == "" {
			continue
		}
		if to := h.holder(h.kid(toolByID(e.From))); !h.set.Auto || to == nil || to.paused {
			d.Text = "Nobody can decide it now. Take what is easiest to change later, and say at the end what you took."
			os.Remove(askedPath(h.run, e.ID))
			writeJSON(decidedPath(h.run, e.ID), d)
			e.asks = ""
			continue
		}
		open = append(open, e)
	}
	files, _ := filepath.Glob(decidePath(h.run, "*"))
	for _, f := range files {
		var d errand // whose title says which part it is for
		if !taken(f, &d) || len(open) == 0 {
			continue
		}
		e := open[0]
		for _, o := range open {
			if o.From == d.From && sameKind(o.Title, d.Title) {
				e = o
			}
		}
		writeJSON(decidedPath(h.run, e.ID), reply{Text: toolByID(e.From).Name + " has decided: " + d.Task})
		os.Remove(askedPath(h.run, e.ID))
		e.asks = ""
	}
}

// follow finds out what a tool does right now, and how far it is with its plan.
func (h *Host) follow(c *child) {
	ref, ok := h.session(c.tool)
	if !ok || c.piece == nil || time.Since(c.seenAt) < time.Second {
		return
	}
	c.seenAt = time.Now()
	var s *Session
	began := time.Unix(c.piece.Began, 0).Add(-3 * time.Second)
	h.work(func() string { s, _ = c.tool.ReadTail(ref.Transcript, period{since: began}); return "" }, func(string) {
		if s != nil {
			if c.act, c.steps = "", s.Steps; len(s.Actions) > 0 {
				c.act = doing(s.Actions[len(s.Actions)-1])
			}
		}
	})
}

var doings = []struct {
	words *regexp.Regexp
	does  string
}{
	{regexp.MustCompile(`(?i)web|url|browser`), "looks on the web"},
	{regexp.MustCompile(`(?i)edit|write|replace|patch`), "changes"},
	{regexp.MustCompile(`(?i)read|view`), "reads"},
	{regexp.MustCompile(`(?i)grep|glob|find|search|list|codebase`), "searches"},
}

// doing says in a few words what a call of a tool is for.
func doing(action string) string {
	name, detail, _ := strings.Cut(action, ": ")
	for _, d := range doings {
		if d.words.MatchString(name) {
			if d.does == "reads" || d.does == "changes" {
				detail, _, _ = strings.Cut(detail, ", ")
				return d.does + " " + filepath.Base(strings.TrimPrefix(detail, "file://"))
			}
			return d.does
		}
	}
	return pick(detail == "", name, detail)
}

// drop closes a helper that is done, unless the user is looking at it. Then it goes
// when they leave.
func (h *Host) drop(c *child) {
	c.errand, c.home = nil, nil
	os.Remove(partPath(h.run, c.tool.ID))
	if c != h.front {
		h.stop(c, func() {})
	}
}

// cancel takes an errand back, also while somebody for it is only being found.
func (h *Host) cancel(e *errand) {
	if e == nil {
		return
	}
	e.off = true
	if c := h.doer(e); c != nil {
		h.drop(c)
	}
}

// give finds somebody for a part of the work.
func (h *Host) give(e *errand) {
	lead := toolByID(e.From)
	if e.off || lead == nil && e.then == nil {
		return
	} else if e.Told != nil {
		h.obey(e, lead)
		return
	}
	self := func(why string) {
		if e.then != nil {
			e.then(nil, why)
		} else if len(e.tried) > 0 { // it was told that somebody has it
			h.answers(e, nil, "", "Nobody could finish “"+e.Title+"”. "+why+" Do the rest yourself.")
		} else {
			writeJSON(takenPath(h.run, e.ID), reply{Kept: true, Text: "Do this part yourself. " + why})
		}
	}
	if _, sized := sizes[e.Size]; !sized {
		e.Size = "medium"
	}
	if e.then == nil {
		e.kind = h.kindOf(pick(e.Kind == "", e.Title, e.Kind), e.Hard)
	}
	mine := h.set.prefers(h.cwd, e.kind.Name)
	switch {
	case e.then != nil:
	case !h.set.Auto:
		self("Auto mode is off.")
		return
	case mine == keeps:
		self("The user wants this kind of work to stay with you.")
		return
	}
	list := slices.DeleteFunc(h.rank(e.kind, e.Size, lead, e.tried...), func(c candidate) bool { return h.busy(c.tool) })
	if t := e.only; t != nil { // the user has seen who it is, or has chosen it
		if why := h.cannot(t, e.with); why != "" {
			self(t.Name + " " + why + ".")
			return
		}
		list = []candidate{{tool: t, use: e.with}}
	}
	if len(list) == 0 {
		self("No other model is free for it now, or has enough left of its limit.")
		return
	}
	best := list[0]
	if mine == "" && len(e.tried) == 0 && e.then == nil && !h.worthIt(best, e.Size, lead) {
		self("It is too small to be worth giving away.")
		return
	}
	t := helpers[best.tool]
	if k := h.kid(t); k != nil { // it has nothing to do any more
		h.stop(k, func() { h.give(e) })
		return
	}
	if best.tool == antigravity {
		keepLatest(h.cwd)
	}
	if e.then == nil {
		writeJSON(partPath(h.run, t.ID), e)
	}
	c, err := h.start(t, launch{mail: mail{text: e.letter(h.self, lead, t)}, use: best.use, job: job{kind: aShare, home: lead}, reads: e.then != nil})
	if err != nil {
		e.tried = append(e.tried, best.tool)
		h.give(e)
		return
	}
	if c.errand = e; e.then != nil {
		e.with = best.use
		return
	}
	with := best.name + pick(best.use.Effort == "", "", " at "+best.use.Effort+" effort")
	if len(e.tried) == 0 {
		writeJSON(takenPath(h.run, e.ID), reply{Text: fmt.Sprintf("%s has “%s” now, with %s. Go on with your own part and leave its files alone. "+
			"When you need the answer, or have nothing else to do, call %s.%s", t.Name, e.Title, with, answersTool, h.hurry(lead))})
	}
	if h.holder(h.kid(lead)) != nil {
		h.say(t.Colour, "%s does “%s”, %s", t.Name, short(e.Title, 30), best.reason)
	}
}

// busy is whether a tool is open for a second time already and has something to do. One
// that has made a prompt clear stays only in case the user wants a change.
func (h *Host) busy(t *Tool) bool {
	k := h.kid(helpers[t])
	return k != nil && (!h.wish.has(k) || k == h.front || k.finished || k.mail.text != "" || k.state == "working" || k.state == "blocked")
}

// hurry says that the limit of a tool ends soon, if so.
func (h *Host) hurry(t *Tool) string {
	if end := h.emptyAt(t); end > 0 {
		return fmt.Sprintf(" Your own limit will be used up about %s if you go on like this, so give away what you can.", at(end))
	}
	return ""
}

const helperStart = "You do one part of the work of "

// helpWith is what a helper gets to read. asks says how it gets a decision that is not for it.
func helpWith(lead *Tool, task, asks string, reads bool) string {
	return helperStart + lead.Name + ", which works in this folder at the same time.\n\n" + strings.TrimSpace(task) +
		"\n\nDo only this, and change only what it needs. Small things you decide yourself. If something has to be decided that is not said here and is hard to change later, " + asks +
		pick(reads, " Don't change any file. At the end say what you have found.", " At the end say in a few lines what you did, which files you changed and what is left open.")
}

func (e *errand) letter(self string, lead, t *Tool) string {
	if e.then != nil {
		return e.Task
	}
	task := strings.TrimSpace(e.Task)
	if len(e.Files) > 0 {
		task += "\n\nFiles: " + strings.Join(e.Files, ", ")
	}
	ask := "call " + askTool
	if t.real() == antigravity {
		ask = "run `" + shellQuote(self) + " ask \"<your question>\"`"
	}
	return helpWith(lead, task, ask+": "+lead.Name+" knows the whole work and answers you, and then you go on.", e.kind.Skill == checking || e.kind.Skill == reading)
}

// answers hands on what has come of a part. c is the helper that did it, if it is still
// open: it is not needed any more then.
func (h *Host) answers(e *errand, c *child, said, text string) {
	if e.then != nil { // who asked for it says what comes next
		e.then(c, pick(c == nil, text, said))
		return
	}
	if e.Told != nil {
		if ref, ok := h.session(helpers[toolByID(e.Told.Tool)]); ok {
			e.Told.Talk = ref.ID
			e.Told.keep()
		}
		writeJSON(answerPath(h.run, e.ID), reply{Done: said != "", Text: text})
	} else {
		writeJSON(answerPath(h.run, e.ID), reply{Done: true, Text: text + h.hurry(toolByID(e.From))})
	}
	os.Remove(askedPath(h.run, e.ID))
	h.due = append(h.due, e)
	if c != nil {
		h.drop(c)
	}
}

// uncollected brings answers and questions to a tool that has ended its turn without
// asking for them.
func (h *Host) uncollected() {
	free := func(e *errand) *child {
		to := h.holder(h.kid(toolByID(e.From)))
		if to == nil || to.paused || to.steady == "working" || to.state == "working" || to.state == "blocked" || to.mail.text != "" || time.Since(to.changed) < 3*time.Second {
			return nil
		}
		return to
	}
	for _, c := range h.kids {
		if e := c.errand; e != nil && e.asks != "" && exists(askedPath(h.run, e.ID)) {
			var r reply
			if to := free(e); to != nil && taken(askedPath(h.run, e.ID), &r) {
				if to.tool.real() == antigravity {
					r.Text = asCommand(h.self, r.Text)
				}
				h.post(to, mail{text: r.Text})
			}
		}
	}
	h.due = slices.DeleteFunc(h.due, func(e *errand) bool {
		path := answerPath(h.run, e.ID)
		if !exists(path) {
			return true
		}
		to := free(e)
		if to == nil {
			return false
		}
		var r reply
		if !taken(path, &r) {
			return true
		}
		m := mail{file: letter(h.cwd, "answer", Redact(clean(r.Text)))}
		m.text = fmt.Sprintf("The answer to “%s”, which you had given away, is in `%s`. Read it, check the result, and go on.", e.Title, m.file)
		h.post(to, m)
		return true
	})
}

// given is whether parts of a tool's work are still with others.
func (h *Host) given(c *child) bool {
	return slices.ContainsFunc(h.kids, func(k *child) bool {
		return k.errand != nil && k.errand.then == nil && k.errand.From == c.tool.ID
	}) ||
		slices.ContainsFunc(h.due, func(e *errand) bool { return e.From == c.tool.ID })
}

// What the tool in front sees of this.

func shareText(run string) string {
	s := "Auto mode of agentglide is on: another model can do a part of your work, in the same folder, while you go on. This saves your own usage limit. " +
		"Use it without asking the user, whenever a part is clear and has nothing left to decide, whatever kind of work it is. " +
		"Keep for yourself: decisions, design, hard bugs, whatever needs this conversation, and what takes only one or two steps. " +
		"agentglide chooses the model, by how hard the part is, what each model is good at and what is left of its limit. " +
		"The other model knows nothing of this conversation: write down all that it needs. If it meets something that has to be decided, it asks you. " +
		"Give away several parts at once if they touch different files."
	var names []string
	if readJSON(kindsPath(run), &names); len(names) > 0 {
		s += " Kinds of work here so far: " + strings.Join(names, ", ") + ". Use the same name for the same kind, and your own for a new one."
	}
	return s
}

const wholeTask = "The whole task: the goal, where in the code, what must stay as it is, and how to check that it is done"

func sharingTools(run string) []object {
	text := func(about string) object { return object{"type": "string", "description": about} }
	front := object{"anthropic/alwaysLoad": true}
	return []object{
		{"name": shareTool, "title": "Give away a part of the work", "description": shareText(run), "_meta": front, "inputSchema": object{"type": "object",
			"required": []string{"kind", "difficulty", "size", "title", "task"}, "properties": object{
				"kind":       text("What kind of work it is, in one to three words, such as: tests, page layout, database migration"),
				"difficulty": object{"type": "string", "enum": levels, "description": "easy: there is one obvious way. normal: some code has to be understood. hard: it is easy to get wrong."},
				"size":       object{"type": "string", "enum": []string{"small", "medium", "large"}, "description": "small: some minutes. medium: a file or two. large: many files."},
				"title":      text("Two to five words for the user, such as: tests for the cart"),
				"task":       text(wholeTask),
				"files":      object{"type": "array", "items": object{"type": "string"}, "description": "The files that it is about"}}}},
		{"name": answersTool, "title": "Get the answers", "description": "Waits until all the parts that you gave away are done, and returns their answers. Look at each result before you build on it. " +
			"It comes back earlier when a part needs a decision of yours: decide it, and call this again.",
			"_meta": front, "annotations": object{"readOnlyHint": true}, "inputSchema": object{"type": "object", "properties": object{}}},
		{"name": decideTool, "title": "Decide something for a part", "description": "Answers a model that asks you about a part that you gave away. It goes on with that.",
			"_meta": front, "inputSchema": object{"type": "object", "required": []string{"part", "decision"}, "properties": object{
				"part": text("The title of the part"), "decision": text("What it is to do, and why in a few words")}}},
	}
}

func helpingTools() []object {
	return []object{{"name": askTool, "title": "Ask for a decision", "description": "Asks the tool that gave you this part of its work, which knows the whole conversation with the user, and waits for the answer. " +
		"For something that is not said in your task, that you cannot find out here, and that is hard to change later. Small things you decide yourself.",
		"_meta": object{"anthropic/alwaysLoad": true}, "inputSchema": object{"type": "object", "required": []string{"question"}, "properties": object{
			"question": object{"type": "string", "description": "What has to be decided, what there is to choose from, and which you would take"}}}}}
}

// server answers the requests of one tool. It is a program of its own, which the tool
// starts.
type server struct {
	t     *Tool
	run   string
	out   sync.Mutex
	open  sync.Mutex
	gave  []string // ids of the parts that are not back yet
	part  string   // of a helper: the id of what it has to do
	foot  codexFooter
	hello bool
}

func (s *server) send(v any) {
	s.out.Lock()
	defer s.out.Unlock()
	fmt.Println(encode(v))
}

func (s *server) sharing() bool { return s.t.of == nil && exists(autoPath(s.run)) }

// serve runs until the tool closes the connection.
func serve(t *Tool, run string) {
	s := &server{t: t, run: run, foot: codexFooter{run: run, tool: t}}
	if t.of != nil {
		s.part = partOf(run, t.ID)
	}
	go func() { // auto mode can be turned on and off while the tool is open
		for was := s.sharing(); ; time.Sleep(400 * time.Millisecond) {
			if now := s.sharing(); now != was {
				if was = now; s.hello {
					s.send(object{"jsonrpc": "2.0", "method": "notifications/tools/list_changed"})
				}
			}
		}
	}()
	eachLine(os.Stdin, func(b []byte) {
		var q struct {
			ID     json.RawMessage
			Method string
			Params struct {
				URI, Name string
				Arguments json.RawMessage
				Meta      map[string]json.RawMessage `json:"_meta"`
			}
		}
		if json.Unmarshal(b, &q) != nil || q.ID == nil {
			return
		}
		answer := object{"jsonrpc": "2.0", "id": q.ID}
		switch q.Method {
		case "initialize":
			can := object{"tools": object{"listChanged": true}}
			if t.real() == codex {
				can["resources"] = object{}
			}
			s.hello = true
			hello := object{"protocolVersion": "2025-06-18", "capabilities": can, "serverInfo": object{"name": app, "version": version}}
			if t.real() == codex && s.sharing() { // it shows its model only this of a server, until it searches for the tools
				hello["instructions"] = "Auto mode is on. " + shareTool + " gives a clear part of your work to another model and saves your own limit. " +
					"Look for it whenever a request has a part with nothing left to decide, whatever kind of work that is."
			} else if t.real() == codex && s.part != "" {
				hello["instructions"] = askTool + " asks the tool that gave you your task, when something has to be decided that the task does not say."
			}
			if t == codex {
				said, _ := hello["instructions"].(string)
				hello["instructions"] = strings.TrimSpace(said + " " + tellTool + " gives a task to Claude Code or Antigravity. Look for it when the user asks for one of them by name.")
			}
			answer["result"] = hello
		case "ping":
			answer["result"] = object{}
		case "tools/list":
			list := []object{}
			if t.real() == codex {
				list = append(list, codexStatusTool())
			}
			if t.of == nil {
				list = append(list, tellingTools()...)
			}
			if s.sharing() {
				list = append(list, sharingTools(run)...)
			} else if s.part != "" {
				list = append(list, helpingTools()...)
			}
			answer["result"] = object{"tools": list}
		case "tools/call":
			go func() { // it can take long, and the status line goes on
				answer["result"] = object{"content": []object{{"type": "text", "text": s.call(q.Params.Name, q.Params.Arguments, q.Params.Meta["progressToken"])}}}
				s.send(answer)
			}()
			return
		case "resources/list":
			answer["result"] = object{"resources": []object{{"name": "footer", "uri": codexURI, "mimeType": "application/json"}}}
		case "resources/templates/list":
			answer["result"] = object{"resourceTemplates": []object{}}
		case "resources/read":
			var c codexState
			json.Unmarshal(q.Params.Meta["com.openai/codex-statusline-state"], &c)
			answer["result"] = object{"contents": []object{{"uri": codexURI, "mimeType": "application/json", "text": encode(s.foot.footer(c))}}}
		default:
			answer["error"] = object{"code": -32601, "message": "Method not found"}
		}
		s.send(answer)
	})
}

func (s *server) call(name string, args json.RawMessage, progress json.RawMessage) string {
	beat := time.Now()
	wait := func(text string) {
		if progress != nil && time.Since(beat) > 30*time.Second { // or it looks as if this hangs
			beat = time.Now()
			s.send(object{"jsonrpc": "2.0", "method": "notifications/progress", "params": object{"progressToken": progress, "progress": time.Now().Unix(), "message": text}})
		}
	}
	switch name {
	case shareTool:
		var e errand
		if json.Unmarshal(args, &e) != nil || strings.TrimSpace(e.Task) == "" {
			return "Say what to do in “task”."
		}
		e.From = s.t.ID
		r := ask1(s.run, &e)
		if !r.Kept {
			s.open.Lock()
			s.gave = append(s.gave, e.ID)
			s.open.Unlock()
		}
		return r.Text
	case answersTool:
		s.open.Lock()
		ids := s.gave
		s.gave = nil
		s.open.Unlock()
		text, left := collect(s.run, ids, func(back, all int) { wait(fmt.Sprintf("%d of %d are back", back, all)) })
		s.open.Lock()
		s.gave = append(left, s.gave...)
		s.open.Unlock()
		return text
	case decideTool:
		var d struct{ Part, Decision string }
		if json.Unmarshal(args, &d) != nil || strings.TrimSpace(d.Decision) == "" {
			return "Say what to do in “decision”."
		}
		return decide(s.run, s.t.ID, d.Part, d.Decision)
	case askTool:
		var q struct{ Question string }
		if json.Unmarshal(args, &q) != nil || strings.TrimSpace(q.Question) == "" {
			return "Say what has to be decided in “question”."
		}
		return askLead(s.run, s.part, q.Question, func() { wait("waiting for a decision") })
	case tellTool, replyTool:
		return s.tells(name, args, wait)
	}
	return "This is only a status line."
}

func partOf(run, tool string) string {
	var e errand
	readJSON(partPath(run, tool), &e)
	return e.ID
}

// askLead brings a question of a helper to the tool that gave it the part, and waits
// for the answer.
func askLead(run, part, question string, wait func()) string {
	alone := "Nobody answers. Take what is easiest to change later, and say at the end what you took."
	if part == "" {
		return alone
	}
	writeJSON(questPath(run, part), reply{Text: clip(clean(question), 4000)})
	for end := time.Now().Add(time.Hour); time.Now().Before(end) && exists(run); time.Sleep(150 * time.Millisecond) {
		var r reply
		if taken(decidedPath(run, part), &r) {
			return r.Text
		}
		wait()
	}
	return alone
}

func decide(run, tool, part, decision string) string {
	id := fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid())
	writeJSON(decidePath(run, id), errand{ID: id, From: tool, Title: part, Task: clip(clean(decision), 4000)})
	return "It goes on with that. When you need the answer, or have nothing else to do, call " + answersTool + "."
}

// ask1 gives a part to the running agentglide and waits until somebody has it.
func ask1(run string, e *errand) (r reply) {
	e.ID = fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid())
	if e.Title = short(clean(e.Title), 48); e.Title == "" {
		e.Title = short(clean(e.Task), 40)
	}
	writeJSON(errandPath(run, e.ID), e)
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if readJSON(takenPath(run, e.ID), &r) {
			os.Remove(takenPath(run, e.ID))
			return r
		}
	}
	os.Remove(errandPath(run, e.ID))
	return reply{Kept: true, Text: "Do this part yourself. agentglide does not answer."}
}

// collect waits for the answers to these parts. When one of them needs a decision it
// comes back before, and says which are still open.
func collect(run string, ids []string, wait func(back, all int)) (text string, left []string) {
	if len(ids) == 0 {
		return "You have given nothing away, or have all the answers already.", nil
	}
	line := "\n\n" + strings.Repeat("─", 30) + "\n\n"
	texts := make([]string, len(ids))
	for {
		back, asked := 0, ""
		for i, id := range ids {
			var r reply
			if texts[i] == "" && readJSON(answerPath(run, id), &r) {
				if texts[i] = r.Text; os.Remove(answerPath(run, id)) != nil {
					texts[i] = "The answer to this part has come as a message."
				}
			}
			if texts[i] != "" {
				back++
			} else if taken(askedPath(run, id), &r) {
				asked = r.Text
			}
		}
		switch {
		case back == len(ids):
			return strings.Join(texts, line), nil
		case asked != "":
			for i, t := range texts {
				if t == "" {
					left = append(left, ids[i])
				}
			}
			texts = slices.DeleteFunc(texts, func(t string) bool { return t == "" })
			return strings.Join(append(texts, asked), line) + " Then call " + answersTool + " again.", left
		case !exists(run):
			return "agentglide has been closed.", nil
		}
		wait(back, len(ids))
		time.Sleep(150 * time.Millisecond)
	}
}

// The same as commands, for Antigravity: it takes no such server for one session.

func gavePath(run, tool string) string { return filepath.Join(run, "gave-"+tool+".json") }

const shareUse = "share \"<kind of work>\" <easy|normal|hard> <small|medium|large> \"<title for the user>\" \"<the whole task>\""

// asCommand turns the names of the tools into those of the commands.
func asCommand(self, text string) string {
	return strings.NewReplacer("call "+answersTool, "run `"+shellQuote(self)+" answers`",
		"call "+decideTool+" with the part “", "run `"+shellQuote(self)+" decide \"<part>\" \"<decision>\"` with the part “").Replace(text)
}

func shareCommand(self, run, tool string, args []string) (string, int) {
	if !exists(autoPath(run)) {
		return "Auto mode is off. Do it yourself.", 0
	}
	if len(args) < 5 {
		return "Use: " + app + " " + shareUse + "\n\n" + shareText(run), 2
	}
	e := &errand{From: tool, Kind: args[0], Hard: args[1], Size: args[2], Title: args[3], Task: strings.Join(args[4:], " ")}
	r := ask1(run, e)
	if !r.Kept {
		var ids []string
		readJSON(gavePath(run, tool), &ids)
		writeJSON(gavePath(run, tool), append(ids, e.ID))
	}
	return asCommand(self, r.Text), 0
}

func answersCommand(self, run, tool string) string {
	var ids []string
	taken(gavePath(run, tool), &ids)
	text, left := collect(run, ids, func(int, int) {})
	if len(left) > 0 {
		writeJSON(gavePath(run, tool), left)
	}
	return asCommand(self, text)
}

// shareNote tells Antigravity about the commands.
func shareNote(self, run string) string {
	self = shellQuote(self)
	return shareText(run) + fmt.Sprintf("\n\nTo give a part away run: %s %s\n"+
		"easy: there is one obvious way. normal: some code has to be understood. hard: it is easy to get wrong. The title has two to five words. The task says %s.\n"+
		"To wait for the answers run: %s answers\n"+
		"When a part needs a decision of yours, run: %s decide \"<title of the part>\" \"<decision>\"", self, shareUse, strings.ToLower(wholeTask[:1])+wholeTask[1:], self, self)
}

// Antigravity remembers only one conversation for each folder. That of a helper would
// take the place of the user's.
func latestPath() string { return filepath.Join(appHome(), "latest-agy.json") }

func keepLatest(cwd string) {
	if refs := antigravity.Latest(cwd); len(refs) > 0 && antigravity.titleOf(refs[0].Transcript) != "" { // or it is a helper's already
		all := map[string]SessionRef{}
		readJSON(latestPath(), &all)
		all[cwd] = refs[0]
		writeJSON(latestPath(), all)
	}
}
