package main

import (
	"path/filepath"
	"slices"
	"strings"
)

// settings are the user's choices. All are off, or as agentglide comes, when they
// have not chosen.
type settings struct {
	Key     string `json:"key,omitempty"`     // the menu key
	Apart   bool   `json:"apart,omitempty"`   // project rules are not shared between the tools
	Tell    bool   `json:"tell,omitempty"`    // when a limit ends, only tell; do not go on
	Sound   bool   `json:"sound,omitempty"`   // when a tool needs the user
	Auto    bool   `json:"auto,omitempty"`    // agentglide shares out the work
	Greeted bool   `json:"greeted,omitempty"` // has seen the first screen

	Spared []string                     `json:"spared,omitempty"` // tools that get work only when the user chooses them
	Models map[string]choice            `json:"models,omitempty"` // for each tool
	Hands  map[string]hand              `json:"hands,omitempty"`  // who makes a prompt clear and who checks it, if the user has chosen that
	Prefer map[string]map[string]string `json:"prefer,omitempty"` // for each folder and kind of work, the tool that does it in auto mode
}

func settingsPath() string { return filepath.Join(appHome(), "settings.json") }

func loadSettings() (s settings) {
	readJSON(settingsPath(), &s)
	var old struct{ Way string } // 0.4.0 kept only the tools for a prompt, such as "agy+codex"
	if readJSON(settingsPath(), &old); old.Way != "" && s.Hands == nil {
		s.Hands = map[string]hand{}
		for i, id := range strings.SplitN(old.Way, "+", len(prompts)) {
			s.Hands[prompts[i].Name] = hand{Tool: id}
		}
	}
	return s
}

func (s settings) save() { writeJSON(settingsPath(), s) }

// spares is whether the user keeps a tool for themselves. It gets work only when they
// choose it, so that its limit is there for what they need it for.
func (s *settings) spares(t *Tool) bool { return slices.Contains(s.Spared, t.real().ID) }

func (s *settings) spare(t *Tool) {
	if s.spares(t) {
		s.Spared = slices.DeleteFunc(s.Spared, func(id string) bool { return id == t.ID })
	} else {
		s.Spared = append(s.Spared, t.ID)
	}
	s.save()
}

// hotkey is the key in use: from the environment, the settings, or as it comes.
func (s settings) hotkey() (Hotkey, bool) {
	for _, name := range []string{setting("KEY"), s.Key} {
		if k, ok := ParseHotkey(name); ok {
			return k, true
		}
	}
	return ParseHotkey(firstKey)
}

// chosen is the user's choice of a model for a tool. ok is false when they have made none,
// or it does not hold any more; then the tool's own counts.
func (s *settings) chosen(t *Tool) (u use, ok bool) {
	o := loadOffer(t)
	c, ok := s.Models[t.ID]
	if _, there := o.find(c.Model); !ok || !there || c.Own != o.Own {
		return o.Own, false
	}
	return c.use, true
}

// rows are the lines of the settings screen: what each is called, how it stands,
// and what enter does.
func (s *settings) rows() []row {
	flip := func(b *bool) func() { return func() { *b = !*b; s.save() } }
	key, _ := s.hotkey()
	keyRow := row{label: "Menu key", right: key.Name, pick: func() {
		s.Key = pick(key.Name == firstKey, otherKey, firstKey)
		s.save()
	}}
	if setting("KEY") != "" {
		keyRow.note, keyRow.off = "set by "+strings.ToUpper(app)+"_KEY", true
	}
	return []row{
		keyRow,
		{label: "Share project rules", note: "the same for every tool", end: turned(!s.Apart), pick: flip(&s.Apart)},
		{label: "Go on after a limit", note: "or it only tells you", end: turned(!s.Tell), pick: flip(&s.Tell)},
		{label: "Sound", note: "when a tool needs you", end: turned(s.Sound), pick: flip(&s.Sound)},
	}
}
