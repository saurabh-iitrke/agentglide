package main

import (
	"path/filepath"
	"strings"
)

// settings are the user's choices. All are off, or as modelbaton comes, when they
// have not chosen.
type settings struct {
	Key     string `json:"key,omitempty"`     // the menu key
	Apart   bool   `json:"apart,omitempty"`   // project rules are not shared between the tools
	Tell    bool   `json:"tell,omitempty"`    // when a limit ends, only tell; do not go on
	Sound   bool   `json:"sound,omitempty"`   // when a tool needs the user
	Greeted bool   `json:"greeted,omitempty"` // has seen the first screen

	Models map[string]choice `json:"models,omitempty"` // for each tool
}

func settingsPath() string { return filepath.Join(appHome(), "settings.json") }

func loadSettings() (s settings) { readJSON(settingsPath(), &s); return s }

func (s settings) save() { writeJSON(settingsPath(), s) }

// hotkey is the key in use: from the environment, the settings, or as it comes.
func (s settings) hotkey() (Hotkey, bool) {
	for _, name := range []string{setting("KEY"), s.Key} {
		if k, ok := ParseHotkey(name); ok {
			return k, true
		}
	}
	return ParseHotkey(firstKey)
}

// rows are the lines of the settings screen: what each is called, how it stands,
// and what enter does.
func (s *settings) rows() []row {
	pick := func(on bool, yes, no string) string {
		if on {
			return yes
		}
		return no
	}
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
		{label: "Project rules", right: pick(s.Apart, "not shared", "shared with every tool"), pick: flip(&s.Apart)},
		{label: "When a limit ends", right: pick(s.Tell, "tell me", "go on by itself"), pick: flip(&s.Tell)},
		{label: "Sound when a tool needs me", right: pick(s.Sound, "on", "off"), pick: flip(&s.Sound)},
	}
}
