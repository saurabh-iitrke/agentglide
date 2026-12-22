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
const app = "modelbaton"

// setting reads one of modelbaton's own environment variables, such as
// MODELBATON_KEY.
func setting(name string) string { return os.Getenv(strings.ToUpper(app) + "_" + name) }

// Styles are SGR codes. All but the tools' own colours come from the terminal's
// palette, so modelbaton fits light and dark themes.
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

// level is the colour for a limit that is this full.
func level(used float64, calm string) string {
	switch {
	case used >= warnAt:
		return red
	case used >= nearAt:
		return yellow
	}
	return calm
}

// gauge draws how much of a limit is used. It looks full only when it is. Its
// colour says how full, never which tool: that is what the dots are for.
func gauge(used float64, w int) []span {
	n := int(math.Round(used / 100 * float64(w)))
	if used >= fullAt {
		n = w
	} else {
		n = min(max(n, 0), w-1)
		if used >= 1 {
			n = max(n, 1)
		}
	}
	return []span{{level(used, green), strings.Repeat("━", n)}, {faint, strings.Repeat("─", w-n)}}
}

var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// runeWidth is how many columns a character takes. It covers what people type
// in prompts; a rare miss only shifts one line of a preview.
func runeWidth(r rune) int {
	switch {
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case r < 0x1100:
		return 1
	case r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7a3, r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe6f, r >= 0xff00 && r <= 0xff60, r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1faff, r >= 0x20000 && r <= 0x3fffd:
		return 2
	}
	return 1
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

// clock is a time of day, with the date only when it is not within a day.
func clock(unix int64) string {
	t := time.Unix(unix, 0)
	switch d := time.Until(t); {
	case d < 20*time.Hour:
		return t.Format("15:04")
	case d < 6*24*time.Hour:
		return t.Format("Mon 15:04")
	}
	return t.Format("2 Jan")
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

func tilde(path string) string {
	if h := userHome(); h != "" && (path == h || strings.HasPrefix(path, h+"/")) {
		return "~" + path[len(h):]
	}
	return path
}
