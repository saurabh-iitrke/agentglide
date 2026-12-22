package main

import (
	"regexp"
	"strconv"
	"strings"
)

// Hotkey is a ctrl combination that modelbaton takes before the tool sees it.
// Terminals send it in one of three forms: the plain control byte, the kitty
// protocol (ESC [ code ; mods u) that these tools switch on in Ghostty, kitty,
// iTerm2 and WezTerm, or xterm's modifyOtherKeys form.
type Hotkey struct {
	Name string
	raw  byte
	csi  *regexp.Regexp
}

const ctrlBit = 4

// ParseHotkey reads names such as "ctrl+]" or "ctrl-g". Keys that the tools or
// the terminal cannot do without are refused.
func ParseHotkey(name string) (Hotkey, bool) {
	c, ok := strings.CutPrefix(strings.ReplaceAll(strings.ToLower(name), "+", "-"), "ctrl-")
	if !ok || len(c) != 1 || c[0] < '@' || c[0] > '~' || strings.Contains("cijm[z", c) {
		return Hotkey{}, false
	}
	return ctrl(c[0]), true
}

func ctrl(c byte) Hotkey {
	code := strconv.Itoa(int(c))
	return Hotkey{
		Name: "ctrl+" + string(c),
		raw:  c & 0x1f,
		csi:  regexp.MustCompile(`\x1b\[(?:` + code + `(?::\d*)*;(\d+)(?::(\d+))?(?:;[\d:]*)?u|27;(\d+);` + code + `~)`),
	}
}

// hotkey is the key in use: MODELBATON_KEY, or ctrl+] by default.
func hotkey() (Hotkey, bool) {
	name := setting("KEY")
	if name == "" {
		name = "ctrl+]"
	}
	return ParseHotkey(name)
}

// Find returns where the key starts and ends in one read from the terminal, and
// whether it is a press (false for a key release, which is only dropped).
func (h Hotkey) Find(b []byte) (start, end int, press, ok bool) {
	// The plain byte counts only when it arrives alone, so pasted text that
	// happens to contain it is left as it is.
	if len(b) == 1 && b[0] == h.raw {
		return 0, 1, true, true
	}
	for _, m := range h.csi.FindAllSubmatchIndex(b, -1) {
		mods, event := 0, 1
		if m[2] >= 0 {
			mods, _ = strconv.Atoi(string(b[m[2]:m[3]]))
		} else {
			mods, _ = strconv.Atoi(string(b[m[6]:m[7]]))
		}
		if m[4] >= 0 {
			event, _ = strconv.Atoi(string(b[m[4]:m[5]]))
		}
		// Ignore caps lock and num lock; accept ctrl with nothing else held.
		if (mods-1)&0x3f == ctrlBit {
			return m[0], m[1], event != 3, true
		}
	}
	return 0, 0, false, false
}

const (
	keyEnter = '\r'
	keyEsc   = 0x1b
	keyUp    = 0xf700 + iota // private use: never typed
	keyDown
)

var (
	keyToken = regexp.MustCompile(`(?s)^(?:\x1b\[[0-?]*[ -/]*[@-~]|\x1bO.|\x1b[^\[O]|\x1b\[?|.)`)
	arrowKey = regexp.MustCompile(`^\x1b(?:O|\[(?:1;1(?::[12])?)?)([AB])$`)
	kittyKey = regexp.MustCompile(`^\x1b\[(\d+)(?::\d*)*(?:;(\d*)(?::(\d+))?)?(?:;[\d:]*)?u$`)
)

// readKeys splits one read from the terminal into the keys modelbaton's menus
// use. Everything else (mouse, focus, replies to terminal queries) is left out.
func readKeys(b []byte) (out []rune) {
	for len(b) > 0 {
		m := keyToken.Find(b)
		if m == nil {
			return out
		}
		b = b[len(m):]
		if k := readKey(m); k != 0 {
			out = append(out, k)
		}
	}
	return out
}

func readKey(b []byte) rune {
	if len(b) == 1 {
		if b[0] == '\n' {
			return keyEnter
		}
		return rune(b[0])
	}
	if m := arrowKey.FindSubmatch(b); m != nil {
		if m[1][0] == 'A' {
			return keyUp
		}
		return keyDown
	}
	m := kittyKey.FindSubmatch(b)
	if m == nil || string(m[3]) == "3" {
		return 0
	}
	if mods, err := strconv.Atoi(string(m[2])); err == nil && (mods-1)&0x3f != 0 {
		return 0
	}
	n, _ := strconv.Atoi(string(m[1]))
	return rune(n)
}
