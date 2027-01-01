package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Which model a tool uses, and how hard it thinks, the user can choose for each
// tool. What there is to choose from always comes from the tool itself. It runs no
// model to say so.

// model is one that a tool offers.
type model struct {
	ID     string   `json:"id"`             // what the tool takes for it
	Full   string   `json:"full,omitempty"` // what a running tool calls it, if that is another name
	Name   string   `json:"name"`
	About  string   `json:"about,omitempty"`
	Levels []string `json:"levels,omitempty"` // of effort, the lowest first
	Usual  string   `json:"usual,omitempty"`  // the level that it has by itself
	More   bool     `json:"more,omitempty"`   // the tool keeps it out of its first list
}

// use is a model and its effort.
type use struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// offer is what a tool has, and what it uses when nobody has chosen here.
type offer struct {
	Models  []model `json:"models"`
	Own     use     `json:"own"`
	Updated int64   `json:"updated"`
}

// choice is what the user has chosen here. It counts until they choose another
// model in the tool's own settings.
type choice struct {
	use
	Own use `json:"own"` // what the tool used by itself at that time
}

// efforts are the levels as the tools name them, the lowest first.
var efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

func offerPath(t *Tool) string {
	return filepath.Join(appHome(), "models-"+t.real().ID+".json")
}

func loadOffer(t *Tool) (o offer) { readJSON(offerPath(t), &o); return o }

func (o offer) find(name string) (model, bool) {
	i := slices.IndexFunc(o.Models, func(m model) bool { return name != "" && (m.ID == name || m.Full == name) })
	if i < 0 {
		return model{}, false
	}
	return o.Models[i], true
}

// named finds a model by what people call it: a part of its name is enough. The tools put
// their newest first. Its effort can be the last word.
func (o offer) named(name string) (m model, effort string, ok bool) {
	if m, ok = o.find(name); ok {
		return m, "", true
	}
	split := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r != '.' && !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	}
	want := split(name)
	for range 2 {
		for _, m := range o.Models {
			has := split(m.ID + " " + m.Full + " " + m.Name)
			if len(want) > 0 && !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(has, w) }) {
				return m, effort, true
			}
		}
		if len(want) < 2 || !slices.Contains(efforts, want[len(want)-1]) {
			break
		}
		want, effort = want[:len(want)-1], want[len(want)-1]
	}
	return model{}, "", false
}

// level is the place of an effort among those of the model, or -1 when nothing is
// known. One that the model does not have becomes the next lower one.
func (m model) level(effort string) int {
	if effort == "" {
		effort = m.Usual
	}
	if i := slices.Index(m.Levels, effort); i >= 0 || effort == "" {
		return i
	}
	best, want := 0, slices.Index(efforts, effort)
	for i, l := range m.Levels {
		if n := slices.Index(efforts, l); n >= 0 && n <= want {
			best = i
		}
	}
	return best
}

func (m model) effort(want string) string {
	if i := m.level(want); i >= 0 && len(m.Levels) > 0 {
		return m.Levels[i]
	}
	return ""
}

// claudeOffer asks in the way of programs that have Claude Code built in. Nothing
// is said to a model.
func claudeOffer(ctx context.Context, t *Tool) (o offer, err error) {
	ask := func(what string) object {
		return object{"type": "control_request", "request_id": what, "request": object{"subtype": what}}
	}
	c := quiet(ctx, t, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--no-session-persistence", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`)
	usual := ""
	err = talk(c, ask("initialize"), func(line []byte, send func(any)) (done bool, err error) {
		var m struct {
			Response struct {
				ID       string `json:"request_id"`
				Error    string
				Response struct {
					Models []struct {
						Value, DisplayName, Description, ResolvedModel string
						SupportedEffortLevels                          []string
						Overflow                                       bool
					}
					Applied use
				}
			}
		}
		if json.Unmarshal(line, &m) != nil {
			return false, nil
		}
		switch a := m.Response.Response; m.Response.ID {
		case "initialize":
			for _, m := range a.Models {
				if m.Value == "default" {
					usual = m.ResolvedModel
					continue
				}
				o.Models = append(o.Models, model{ID: m.Value, Full: m.ResolvedModel, Name: m.DisplayName, About: m.Description,
					Levels: m.SupportedEffortLevels, More: m.Overflow})
			}
			if len(o.Models) == 0 {
				return true, errors.New("no models in the answer")
			}
			send(ask("get_settings"))
		case "get_settings":
			o.Own = a.Applied
			return true, nil
		}
		return false, nil
	})
	if m, ok := o.find(pick(o.Own.Model == "", usual, o.Own.Model)); ok {
		o.Own.Model = m.ID
	}
	return o, err
}

func codexOffer(ctx context.Context, t *Tool) (o offer, err error) {
	var list struct {
		Data []struct {
			Model, DisplayName, Description, DefaultReasoningEffort string
			SupportedReasoningEfforts                               []struct{ ReasoningEffort string }
			Hidden, IsDefault                                       bool
		}
	}
	var set struct {
		Config struct {
			Model  string
			Effort string `json:"model_reasoning_effort"`
		}
	}
	if err = codexAsk(ctx, t, "model/list", &list); err != nil {
		return o, err
	}
	if err = codexAsk(ctx, t, "config/read", &set); err != nil {
		return o, err
	}
	o.Own = use{set.Config.Model, set.Config.Effort}
	for _, m := range list.Data {
		if m.Hidden {
			continue
		}
		n := model{ID: m.Model, Name: m.DisplayName, About: m.Description, Usual: m.DefaultReasoningEffort}
		for _, l := range m.SupportedReasoningEfforts {
			n.Levels = append(n.Levels, l.ReasoningEffort)
		}
		o.Models = append(o.Models, n)
		if o.Own.Model == "" && m.IsDefault {
			o.Own.Model = m.Model
		}
	}
	if len(o.Models) == 0 {
		return o, errors.New("no models in the answer")
	}
	return o, nil
}

func agyOffer(ctx context.Context, t *Tool) (offer, error) {
	out, err := quiet(ctx, t, "--no-server", "models").Output()
	if err != nil {
		return offer{}, err
	}
	var s struct{ Model string }
	readJSON(filepath.Join(agyConfig(), "settings.json"), &s)
	return parseAgyModels(string(out), s.Model)
}

var inBrackets = regexp.MustCompile(`^(.+) \((\w+)\)$`)

// parseAgyModels reads lines of a name to give and a name to show. Every effort of
// a model is a line of its own: "gemini-4-neon-low", "Gemini Neon (Low)".
func parseAgyModels(text, own string) (o offer, err error) {
	for _, line := range strings.Split(text, "\n") {
		id, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		itself, level := id == own || name == own, ""
		if m := inBrackets.FindStringSubmatch(name); m != nil && slices.Contains(efforts, strings.ToLower(m[2])) {
			if base, ok := strings.CutSuffix(id, "-"+strings.ToLower(m[2])); ok {
				id, name, level = base, m[1], strings.ToLower(m[2])
			}
		}
		if itself {
			o.Own = use{id, level}
		}
		i := slices.IndexFunc(o.Models, func(m model) bool { return m.ID == id })
		if i < 0 {
			i, o.Models = len(o.Models), append(o.Models, model{ID: id, Name: name})
		}
		if m := &o.Models[i]; level != "" {
			m.Levels, m.Usual = append(m.Levels, level), "medium" // it needs one
			slices.SortFunc(m.Levels, func(a, b string) int { return slices.Index(efforts, a) - slices.Index(efforts, b) })
		}
	}
	if len(o.Models) == 0 {
		return o, errors.New("no models in the answer")
	}
	return o, nil
}

// scout asks the tools what models they have, unless what is known is newer than
// maxAge.
func (h *Host) scout(maxAge time.Duration) {
	for _, t := range tools {
		if h.scouting[t] || t.path() == "" || time.Since(time.Unix(loadOffer(t).Updated, 0)) < maxAge {
			continue
		}
		h.scouting[t] = true
		go func() {
			ctx, cancel := context.WithTimeout(h.ctx, 25*time.Second)
			defer cancel()
			o, err := t.Offer(ctx, t)
			h.later <- func() {
				if delete(h.scouting, t); err == nil {
					o.Updated = time.Now().Unix()
					writeJSON(offerPath(t), o)
					h.freshen()
				}
			}
		}()
	}
}

// inUse is what a running tool says about its model.
type inUse struct {
	use
	Name string `json:"name"`
}

func inUsePath(run string, t *Tool) string { return filepath.Join(run, "model-"+t.ID+".json") }

func noteModel(run string, t *Tool, now inUse) {
	var old inUse
	if readJSON(inUsePath(run, t), &old); now.Model != "" && now != old {
		writeJSON(inUsePath(run, t), now)
	}
}

// uses is the model of a tool and its effort: what it reports while it is open, or
// else what it will be opened with.
func (h *Host) uses(t *Tool) (m model, effort string, ok bool) {
	o := loadOffer(t)
	var now inUse
	if slices.ContainsFunc(h.kids, func(c *child) bool { return c.tool == t && !c.login }) && readJSON(inUsePath(h.run, t), &now) { // also while it closes
		if m, ok = o.find(now.Model); !ok {
			m.ID, m.Name = now.Model, now.Name
		}
		return m, now.Effort, m.Name != ""
	}
	u, _ := h.set.chosen(t)
	m, ok = o.find(u.Model)
	return m, pick(u.Effort == "", m.Usual, u.Effort), ok
}

// with names the model of a tool and its effort.
func (h *Host) with(t *Tool) string {
	m, effort, ok := h.uses(t)
	if !ok {
		return ""
	}
	return m.Name + pick(effort == "", "", " · "+effort)
}

// draws is whether a group of limits counts for a model, and not for all of the tool's.
func (m model) draws(t *Tool, group string) bool {
	if t.real() == antigravity {
		return group != "" && agyGroup(m.ID) == group
	}
	return group != "" && strings.HasPrefix(m.Name, group)
}

// modelLeft is what is left of the limits that a model has for itself, or shares
// with only some of the tool's models.
func (h *Host) modelLeft(t *Tool, m model) string {
	now, u := time.Now().Unix(), h.usage(t)
	for _, w := range u.live(now) {
		if !m.draws(t, w.Group) {
			continue
		}
		if until := u.fullUntil(w.Group, now); until > 0 {
			return "back " + at(until)
		}
		if w, ok := u.worst(w.Group, now); ok && t.real() == antigravity {
			return fmt.Sprintf("%.0f%%", 100-w.Used)
		}
	}
	return ""
}

// called names a model of a tool with its effort.
func (h *Host) called(t *Tool, u use) string {
	m, _ := loadOffer(t).find(u.Model)
	return m.Name + pick(m.Name == "" || u.Effort == "", "", " · "+u.Effort)
}

// models lets the user choose a model for a tool, and its effort. After that comes then,
// or from again.
func (h *Host) models(from *card, t *Tool, then func()) {
	from.chose = true // its cursor stays where it is
	back := func() { h.card = from; from.remake(); h.draw() }
	if then == nil {
		then = back
	}
	k := h.kid(t)
	if k != nil && (k.how() == isWorking || k.how() == needsYou) {
		h.tell(t.Name+" "+k.how(), []string{"You can change its model when it is done."}, back)
		return
	}
	was, effort, _ := h.uses(t)
	now, sub := use{was.ID, effort}, ""
	if k != nil {
		sub = t.Name + " opens again with it. Your conversation stays." + pick(k.draft, " Text that you have not sent is lost.", "")
	}
	h.modelCard(t, sub, now, back, func(u use) {
		if u != now {
			h.setModel(t, u, loadOffer(t).Own, then)
		} else {
			then()
		}
	})
}

// modelCard shows the models of a tool. now is the one that is in use, and take gets the
// one that the user chooses.
func (h *Host) modelCard(t *Tool, sub string, now use, back func(), take func(use)) {
	h.scout(time.Minute)
	effort, all := now.Effort, false
	var list []model
	c := &card{title: "Model for " + t.Name, esc: "back", close: back}
	if sub != "" {
		c.sub = []string{sub}
	}
	here := func() (m model) {
		if c.sel < len(list) {
			m = list[c.sel]
		}
		return m
	}
	c.rows = func() (out []row) {
		o := loadOffer(t)
		list = slices.DeleteFunc(slices.Clone(o.Models), func(m model) bool { return m.More && !all && m.ID != now.Model })
		for _, m := range list {
			r := row{label: m.Name, note: m.About, right: h.modelLeft(t, m), pick: func() { take(use{m.ID, m.effort(effort)}) }}
			if m.ID == now.Model {
				r.mark, r.tone = "✓", green
			}
			if r.right != "" {
				c.corner = "usage left"
			}
			out = append(out, r)
		}
		if len(list) < len(o.Models) {
			out = append(out, row{label: "More models", gap: true, pick: func() { all, c.chose = true, false; c.remake() }})
		}
		return out
	}
	c.first = func(rows []row) int {
		if all { // the first of those that were not there before
			return max(0, slices.IndexFunc(list, func(m model) bool { return m.More && m.ID != now.Model }))
		}
		return max(0, slices.IndexFunc(list, func(m model) bool { return m.ID == now.Model }))
	}
	c.scale = func() (string, []string, int) { return "Effort", here().Levels, here().level(effort) }
	c.side = func(by int) {
		if m := here(); len(m.Levels) > 0 {
			effort = m.Levels[min(max(m.level(effort)+by, 0), len(m.Levels)-1)]
		}
	}
	h.open(c)
}

// setModel keeps a choice for this tool. One that is open takes it at once.
func (h *Host) setModel(t *Tool, u, own use, then func()) {
	if h.set.Models == nil {
		h.set.Models = map[string]choice{}
	}
	if h.set.Models[t.ID] = (choice{u, own}); u == own {
		delete(h.set.Models, t.ID)
	}
	h.set.save()
	if k := h.kid(t); k != nil {
		h.reopen(k, then)
	} else {
		then()
	}
}

// reopen closes an open tool and opens it again in the same conversation, with the
// model that is chosen now. What a limit has cut off goes on.
func (h *Host) reopen(c *child, then func()) {
	t, front := c.tool, c == h.front
	l := launch{note: c.note, job: c.job, extra: withoutModel(c.extra), named: true}
	if c.refused != nil {
		l.mail.text = "Go on."
	}
	h.wait("Opening "+t.Name, "With the model that you have chosen")
	ref, ok := h.session(t)
	h.work(func() string {
		if ok {
			s, _ := t.Read(ref.Transcript, period{since: c.started.Add(-time.Second)})
			l.resume, l.extra = ref.ID, t.again(l.extra, s)
		}
		return ""
	}, func(string) {
		h.stop(c, func() {
			n, err := h.start(t, l)
			if err != nil {
				h.failed(t, err.Error())
				return
			}
			n.paused, n.heir, n.back, n.cut = c.paused, c.heir, c.back, c.cut
			if n.visited = c.visited; front {
				h.visit(n)
			} else {
				then()
			}
		})
	})
}

// again leaves out the options from the command line that were only for the first
// time: which conversation to open, and what to say in it, which s has already.
func (t *Tool) again(options []string, s *Session) (out []string) {
	for i := 0; i < len(options); i++ {
		name, _, whole := strings.Cut(options[i], "=")
		values, once := t.Once[name]
		switch {
		case once:
			if more := i+1 < len(options); more && !whole && (values == 1 || values == maybeOne && !strings.HasPrefix(options[i+1], "-")) {
				i++
			}
		case s != nil && slices.Contains(s.User, strings.TrimSpace(options[i])):
		default:
			out = append(out, options[i])
		}
	}
	return out
}

// withoutModel leaves out the options from the command line that set a model or
// its effort.
func withoutModel(options []string) (out []string) {
	for i := 0; i < len(options); i++ {
		name, _, whole := strings.Cut(options[i], "=")
		set, _, _ := strings.Cut(options[min(i+1, len(options)-1)], "=")
		switch {
		case name == "-m" || name == "--model" || name == "--effort":
			i += pick(whole, 0, 1)
		case name == "-c" && (set == "model" || set == "model_reasoning_effort"):
			i++
		default:
			out = append(out, options[i])
		}
	}
	return out
}
