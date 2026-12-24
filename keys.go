package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Hotkey is a ctrl combination that modelbaton takes before the tool sees it.
// Terminals send it in one of three forms: the plain control byte, the kitty
// protocol (ESC [ code ; mods u) that these tools switch on in Ghostty, kitty,
// iTerm2 and WezTerm, or xterm's modifyOtherKeys form.
type Hotkey struct {
	Name  string // as people read it
	Twice string // pressed twice while ctrl stays down
	raw   byte
	csi   *regexp.Regexp
}

const ctrlBit = 4

// ParseHotkey reads names such as "ctrl + space" or "ctrl-g". Keys that the tools
// or the terminal cannot do without are refused.
func ParseHotkey(name string) (Hotkey, bool) {
	c, ok := strings.CutPrefix(strings.NewReplacer(" ", "", "+", "-").Replace(strings.ToLower(name)), "ctrl-")
	if c == "space" {
		return ctrl(' '), ok
	}
	if !ok || len(c) != 1 || c[0] < '@' || c[0] > '~' || strings.Contains("cijm[z", c) {
		return Hotkey{}, false
	}
	return ctrl(c[0]), true
}

func ctrl(c byte) Hotkey {
	name, code := string(c), strconv.Itoa(int(c))
	if c == ' ' {
		name = "space"
	}
	return Hotkey{
		Name:  "ctrl + " + name,
		Twice: "ctrl + " + name + " + " + name,
		raw:   c & 0x1f,
		csi:   regexp.MustCompile(`\x1b\[(?:` + code + `(?::\d*)*;(\d+)(?::(\d+))?(?:;[\d:]*)?u|27;(\d+);` + code + `~)`),
	}
}

// firstKey is the key until the user chooses another. ctrl + ] is the other one
// on offer, for terminals that keep ctrl + space to themselves.
const firstKey, otherKey = "ctrl + space", "ctrl + ]"

// Find returns where the key starts and ends in what the terminal sent, and
// whether it is a press. Repeats of a key held down and releases are not.
func (h Hotkey) Find(b []byte) (start, end int, press, ok bool) {
	// Other keys can come in the same read. Pasted text does not get here.
	for i, c := range b {
		if c == h.raw && (i == 0 || b[i-1] != 0x1b) { // with alt it is another key
			return i, i + 1, true, true
		}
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
			return m[0], m[1], event == 1, true
		}
	}
	return 0, 0, false, false
}

func (h Hotkey) press(b []byte) bool { _, _, press, ok := h.Find(b); return ok && press }

// without is what the terminal sent with this key left out.
func (h Hotkey) without(b []byte) []byte {
	for {
		start, end, _, ok := h.Find(b)
		if !ok {
			return b
		}
		b = append(slices.Clone(b[:start]), b[end:]...)
	}
}

// anyCtrl reads a ctrl key that could become the menu key.
func anyCtrl(b []byte) (Hotkey, bool) {
	if len(b) == 1 && b[0] < 0x20 {
		k, ok := ParseHotkey("ctrl-" + strings.ToLower(string(rune(b[0]|0x40))))
		if b[0] == 0 {
			k, ok = ctrl(' '), true
		}
		return k, ok
	}
	if m := kittyKey.FindSubmatch(b); m != nil && string(m[2]) == "5" && string(m[3]) != "3" {
		n, _ := strconv.Atoi(string(m[1]))
		if n == ' ' {
			return ctrl(' '), true
		}
		return ParseHotkey("ctrl-" + string(rune(n)))
	}
	return Hotkey{}, false
}

const (
	keyEnter = '\r'
	keyEsc   = 0x1b
	keyUp    = 0xf700 + iota // private use: never typed
	keyDown
	keyRight
	keyLeft
)

var (
	keyToken = regexp.MustCompile(`(?s)^(?:\x1b?\x1b\[[0-?]*[ -/]*[@-~]|\x1b?\x1bO.|\x1b[^\[O\x1b]|\x1b\[?|.)`)
	arrowKey = regexp.MustCompile(`^\x1b(?:O|\[(?:1;1(?::[12])?)?)([A-D])$`)
	kittyKey = regexp.MustCompile(`^\x1b\[(\d+)(?::\d*)*(?:;(\d*)(?::(\d+))?)?(?:;[\d:]*)?u$`)
)

// readKeys splits one read from the terminal into the keys modelbaton's menus
// use. Everything else (mouse, focus, replies to terminal queries) is left out.
func readKeys(b []byte) (out []rune) {
	for len(b) > 0 {
		var k rune
		if k, b = oneKey(b); k != 0 {
			out = append(out, k)
		}
	}
	return out
}

// oneKey reads one key, and gives back what comes after it.
func oneKey(b []byte) (k rune, rest []byte) {
	m := keyToken.Find(b)
	if m == nil {
		return 0, nil
	}
	return readKey(m), b[len(m):]
}

func readKey(b []byte) rune {
	if len(b) == 1 {
		if b[0] == '\n' {
			return keyEnter
		}
		return rune(b[0])
	}
	if m := arrowKey.FindSubmatch(b); m != nil {
		return keyUp + rune(m[1][0]-'A') // the terminals' own order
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
