package main

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// app is the command's name. Its folder, its variables and its texts follow it.
const app = "agentglide"

// setting reads one of agentglide's own environment variables, such as
// AGENTGLIDE_KEY.
func setting(name string) string { return os.Getenv(strings.ToUpper(app) + "_" + name) }

// Styles are SGR codes. All but the tools' own colours come from the terminal's
// palette, so agentglide fits light and dark themes.
const (
	bold   = "1"
	faint  = "2"
	red    = "31"
	green  = "32"
	yellow = "33"
)

// span is a piece of text in one style.
type span struct{ style, text string }

var noColor = os.Getenv("NO_COLOR") != ""

func paint(style, text string) string {
	if style == "" || text == "" || (noColor && style != bold && style != faint) {
		return text
	}
	return "\x1b[" + style + "m" + text + "\x1b[0m"
}

func paintAll(spans []span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(paint(s.style, s.text))
	}
	return b.String()
}

// level is the colour for a limit of which this much is left, in percent.
func level(left float64, calm string) string {
	switch {
	case left <= 10:
		return red
	case left <= 30:
		return yellow
	}
	return calm
}

// gauge draws how much of a limit is left. Its colour says how much, never which
// tool: that is what the dots are for.
func gauge(left float64, w int) []span {
	n := min(int(math.Round(left/100*float64(w))), w)
	if left > 0 {
		n = max(n, 1)
	}
	return []span{{level(left, green), strings.Repeat("━", n)}, {faint, strings.Repeat("─", w-n)}}
}

var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// runeWidth is how many columns a character takes. A rare miss only shifts one
// line until the tool draws it again.
func runeWidth(r rune) int {
	switch {
	case r < 0x20:
		return 0
	case r < 0x300:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case r < 0x1100:
		return 1
	case r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf && r != 0x303f, r >= 0xac00 && r <= 0xd7a3, r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe6f, r >= 0xff00 && r <= 0xff60, r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1f64f, r >= 0x1f680 && r <= 0x1f6ff, r >= 0x1f7e0 && r <= 0x1f7ff, r >= 0x1f900 && r <= 0x1f9ff,
		r >= 0x1fa70 && r <= 0x1faff, r >= 0x20000 && r <= 0x3fffd, unicode.Is(pictures, r):
		return 2
	}
	return 1
}

// pictures are the older characters that terminals show two columns wide.
var pictures = rangetable(0x231a, 0x231b, 0x23e9, 0x23ec, 0x23f0, 0x23f0, 0x23f3, 0x23f3, 0x25fd, 0x25fe, 0x2614, 0x2615, 0x2648, 0x2653,
	0x267f, 0x267f, 0x2693, 0x2693, 0x26a1, 0x26a1, 0x26aa, 0x26ab, 0x26bd, 0x26be, 0x26c4, 0x26c5, 0x26ce, 0x26ce, 0x26d4, 0x26d4,
	0x26ea, 0x26ea, 0x26f2, 0x26f3, 0x26f5, 0x26f5, 0x26fa, 0x26fa, 0x26fd, 0x26fd, 0x2705, 0x2705, 0x270a, 0x270b, 0x2728, 0x2728,
	0x274c, 0x274c, 0x274e, 0x274e, 0x2753, 0x2755, 0x2757, 0x2757, 0x2795, 0x2797, 0x27b0, 0x27b0, 0x27bf, 0x27bf, 0x2b1b, 0x2b1c,
	0x2b50, 0x2b50, 0x2b55, 0x2b55)

func rangetable(pairs ...uint16) *unicode.RangeTable {
	t := &unicode.RangeTable{}
	for i := 0; i < len(pairs); i += 2 {
		t.R16 = append(t.R16, unicode.Range16{Lo: pairs[i], Hi: pairs[i+1], Stride: 1})
	}
	return t
}

func width(s string) (n int) {
	for _, r := range sgr.ReplaceAllString(s, "") {
		n += runeWidth(r)
	}
	return n
}

// fit makes styled text exactly w columns wide.
func fit(s string, w int) string {
	if d := w - width(s); d >= 0 {
		return s + strings.Repeat(" ", d)
	}
	var b strings.Builder
	n := 0
	for i := 0; i < len(s); {
		if m := sgr.FindString(s[i:]); m != "" && strings.HasPrefix(s[i:], m) {
			b.WriteString(m)
			i += len(m)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if n+runeWidth(r) > w-1 {
			break
		}
		b.WriteRune(r)
		n += runeWidth(r)
		i += size
	}
	return b.String() + "\x1b[0m…" + strings.Repeat(" ", max(0, w-1-n))
}

// wrap breaks plain text into lines of at most w columns, at spaces if it can.
func wrap(s string, w int) (out []string) {
	w = max(w, 8)
	for _, line := range strings.Split(strings.ReplaceAll(s, "\t", "  "), "\n") {
		for width(line) > w {
			n, cut, space := 0, 0, 0
			for i, r := range line {
				if n += runeWidth(r); n > w {
					break
				}
				if cut = i + utf8.RuneLen(r); r == ' ' {
					space = i
				}
			}
			if space > cut/2 {
				out, line = append(out, line[:space]), strings.TrimLeft(line[space:], " ")
			} else {
				out, line = append(out, line[:cut]), line[cut:]
			}
		}
		out = append(out, line)
	}
	return out
}

var escapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?`)

// clean removes escape sequences and control characters, so text taken from a
// session can neither drive the terminal nor hide what it says.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, escapes.ReplaceAllString(strings.ToValidUTF8(s, "�"), ""))
}

// oneLine is s on a single line of at most limit characters.
func oneLine(s string, limit int) string { return clip(strings.Join(strings.Fields(s), " "), limit) }

// short cuts s to one line of at most limit characters, between two words.
func short(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	cut := string(r[:limit-1])
	if i := strings.LastIndex(cut, " "); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:(") + "…"
}

// headline names a request by how it begins, or by the user's own words if a tool has
// made it clearer.
func headline(s string, limit int) string {
	if m := ownWords.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	return short(Redact(clean(pasteMark.ReplaceAllString(s, " "))), limit)
}

// clip shortens s to limit characters, marking the cut.
func clip(s string, limit int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= limit {
		return string(r)
	}
	return string(r[:limit]) + " […]"
}

// clipMiddle keeps the start and the end of a long text: a summary ends with
// what comes next.
func clipMiddle(s string, head, tail int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= head+tail {
		return string(r)
	}
	return strings.TrimSpace(string(r[:head])) + "\n[…]\n" + strings.TrimSpace(string(r[len(r)-tail:]))
}

// at is a time as people say it: "at 14:00", "on Mon at 14:00" or "on 2 Jan".
func at(unix int64) string {
	t := time.Unix(unix, 0)
	switch d := time.Until(t); {
	case d < 20*time.Hour:
		return "at " + t.Format("15:04")
	case d < 6*24*time.Hour:
		return "on " + t.Format("Mon") + " at " + t.Format("15:04")
	}
	return "on " + t.Format("2 Jan")
}

func ago(t time.Time) string {
	switch d := time.Since(t); {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	default:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
}

// tail shortens a path to w columns. Its end says more than its start.
func tail(path string, w int) string {
	if width(path) <= w {
		return path
	}
	r := []rune(path)
	for len(r) > 0 && width(string(r)) >= w {
		r = r[1:]
	}
	return "…" + string(r)
}

func tilde(path string) string {
	if h := userHome(); h != "" && (path == h || strings.HasPrefix(path, h+"/")) {
		path = "~" + path[len(h):]
	}
	return clean(path)
}
