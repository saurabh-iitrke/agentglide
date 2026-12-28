package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// field is a text that the user writes. Cards have one where words are needed. It knows
// the keys that the tools know as well, so it can also follow what is typed into them.
type field struct {
	text []rune
	at   int    // where the cursor is
	hint string // shown while there is nothing
	lost bool   // a key was pressed that may have changed the text in another way
}

func (f *field) String() string { return strings.TrimSpace(string(f.text)) }

// put adds a text where the cursor is.
func (f *field) put(s string) {
	add := []rune(clean(strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "  ").Replace(s)))
	f.text = slices.Concat(f.text[:f.at], add, f.text[f.at:])
	f.at += len(add)
}

func (f *field) cut(from, to int) {
	f.text, f.at = slices.Concat(f.text[:from], f.text[to:]), from
}

// clear empties it.
func (f *field) clear() { f.text, f.at, f.lost = nil, 0, false }

// Keys for a text, as terminals send them.
var editing = map[string]string{
	"\x7f": "back", "\b": "back", "\x1b[3~": "delete", "\x04": "delete",
	"\x1b[D": "left", "\x1bOD": "left", "\x02": "left", "\x1b[C": "right", "\x1bOC": "right", "\x06": "right",
	"\x1b[A": "up", "\x1bOA": "up", "\x1b[B": "down", "\x1bOB": "down",
	"\x01": "home", "\x1b[H": "home", "\x1bOH": "home", "\x1b[1~": "home", "\x1b[1;9D": "home",
	"\x05": "end", "\x1b[F": "end", "\x1bOF": "end", "\x1b[4~": "end", "\x1b[1;9C": "end",
	"\x1bb": "word left", "\x1b[1;3D": "word left", "\x1b[1;5D": "word left", "\x1b\x1b[D": "word left",
	"\x1bf": "word right", "\x1b[1;3C": "word right", "\x1b[1;5C": "word right", "\x1b\x1b[C": "word right",
	"\x17": "cut word", "\x1b\x7f": "cut word", "\x1b\b": "cut word", "\x15": "cut line", "\x0b": "cut rest",
	"\n": "new line", "\x1b\r": "new line", "\x1b\n": "new line",
}

// movingKey is an arrow, or one like it, with what is held down and whether it is let go.
var movingKey = regexp.MustCompile(`^\x1b\[(\d*);(\d+)(?::(\d))?([A-DFH~])$`)

// held reads which other keys are held down. Caps lock and num lock do not count.
func held(mods []byte) int {
	n, err := strconv.Atoi(string(mods))
	return pick(err != nil, 0, (n-1)&0x3f)
}

// plainKey turns a key in the kitty form into the older one.
func plainKey(k []byte) string {
	if m := movingKey.FindSubmatch(k); m != nil {
		switch mods := held(m[2]); {
		case string(m[3]) == "3":
			return ""
		case mods > 0:
			return fmt.Sprintf("\x1b[%s;%d%s", m[1], mods+1, m[4])
		case m[4][0] == '~':
			return "\x1b[" + string(m[1]) + "~"
		default:
			return "\x1b[" + string(m[4])
		}
	}
	m := kittyKey.FindSubmatch(k)
	if m == nil {
		return string(k)
	}
	if string(m[3]) == "3" { // it is let go
		return ""
	}
	code, _ := strconv.Atoi(string(m[1]))
	switch mods := held(m[2]); {
	case mods <= 1 && code == keyEnter:
		return pick(mods == 1, "\n", "\r") // with shift it is a new line
	case mods <= 1:
		if code >= 0xe000 && code <= 0xf8ff { // keys such as volume
			return ""
		}
		return pick(mods == 1, strings.ToUpper(string(rune(code))), string(rune(code)))
	case mods == 2:
		return "\x1b" + string(rune(code))
	case mods == ctrlBit && code == 0x7f:
		return "\x17"
	case mods == ctrlBit && code < 0x80:
		return string(rune(code & 0x1f))
	}
	return ""
}

// key takes one key, and says whether it was one for a text.
func (f *field) key(k []byte) bool {
	raw := plainKey(k)
	does := editing[raw]
	from, to := f.line()
	switch does {
	case "back":
		if f.at > 0 {
			f.cut(f.at-1, f.at)
		}
	case "delete":
		if f.at < len(f.text) {
			f.cut(f.at, f.at+1)
		}
	case "left":
		f.at = max(0, f.at-1)
	case "right":
		f.at = min(len(f.text), f.at+1)
	case "home":
		f.at = from
	case "end":
		f.at = to
	case "word left":
		f.at = f.word(-1)
	case "word right":
		f.at = f.word(1)
	case "cut word":
		f.cut(f.word(-1), f.at)
	case "cut line":
		f.cut(from, f.at)
	case "cut rest":
		f.cut(f.at, to)
	case "new line":
		f.put("\n")
	case "up", "down":
		return false // that depends on how wide it is
	default:
		if r := []rune(raw); len(r) != 1 || !unicode.IsPrint(r[0]) {
			return false
		}
		f.put(raw)
	}
	return true
}

// follow keeps up with a key that a tool has got. Some of them bring in another text,
// such as an earlier one, and nobody can tell which.
func (f *field) follow(k []byte) {
	raw := plainKey(k)
	if f.key(k) || raw == "" {
		return
	}
	does := editing[raw]
	control := len(raw) == 1 && raw[0] < 0x20
	f.lost = f.lost || does == "up" || does == "down" || control && (raw != "\x1b" || len(f.text) > 0)
}

// line is where the line with the cursor begins and ends.
func (f *field) line() (from, to int) {
	from, to = f.at, f.at
	for from > 0 && f.text[from-1] != '\n' {
		from--
	}
	for to < len(f.text) && f.text[to] != '\n' {
		to++
	}
	return from, to
}

// word is where the next word begins or ends.
func (f *field) word(way int) int {
	i := f.at
	see := func() (rune, bool) {
		j := pick(way < 0, i-1, i)
		if j < 0 || j >= len(f.text) {
			return 0, false
		}
		return f.text[j], true
	}
	for _, space := range []bool{true, false} {
		for r, ok := see(); ok && unicode.IsSpace(r) == space; r, ok = see() {
			i += way
		}
	}
	return i
}

// rows are the lines of the text on w columns: where each begins and ends.
func (f *field) rows(w int) (out [][2]int) {
	from, space, n := 0, -1, 0
	for i := 0; i <= len(f.text); i++ {
		if i == len(f.text) || f.text[i] == '\n' {
			out = append(out, [2]int{from, i})
			from, space, n = i+1, -1, 0
			continue
		}
		if f.text[i] == ' ' {
			space = i
		}
		if n += runeWidth(f.text[i]); n > w {
			cut := pick(space >= from, space+1, i)
			out = append(out, [2]int{from, cut})
			from, space, n = cut, -1, 0
			for _, r := range f.text[from:min(i+1, len(f.text))] {
				n += runeWidth(r)
			}
		}
	}
	return out
}

func (f *field) row(rows [][2]int) int {
	for i, r := range slices.Backward(rows) {
		if r[0] <= f.at {
			return i
		}
	}
	return 0
}

// step moves the cursor to the line over or under it, and says whether there is one.
func (f *field) step(by, w int) bool {
	rows := f.rows(w)
	i := f.row(rows)
	if i+by < 0 || i+by >= len(rows) {
		return false
	}
	to := rows[i+by]
	last := to[1]
	if i+by < len(rows)-1 && to[1] > to[0] && f.text[to[1]-1] == ' ' {
		last-- // after that space the next line begins
	}
	f.at = min(to[0]+f.at-rows[i][0], last)
	return true
}

// draw shows the text on w columns and at most h lines, with the cursor always in view.
func (f *field) draw(w, h int) (out [][]span) {
	if len(f.text) == 0 {
		hint := []rune(clipTo(f.hint+" ", w))
		return [][]span{{{"7", string(hint[:1])}, {faint, string(hint[1:])}}}
	}
	rows := f.rows(w - 1)
	i := f.row(rows)
	top := max(0, min(i-h+1, len(rows)-h))
	for j, r := range rows[top:min(len(rows), top+h)] {
		line := f.text[r[0]:r[1]]
		if j+top != i {
			out = append(out, []span{{"", string(line)}})
			continue
		}
		at := f.at - r[0]
		under, rest := " ", ""
		if at < len(line) {
			under, rest = string(line[at:at+1]), string(line[at+1:])
		}
		out = append(out, []span{{"", string(line[:at])}, {"7", under}, {"", rest}})
	}
	return out
}
