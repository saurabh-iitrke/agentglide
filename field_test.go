package main

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// What a text is after some keys. The cursor is where the | is.
func TestWriting(t *testing.T) {
	for _, p := range [][3]string{
		{"", "hello", "hello|"},
		{"one two|", "\x1b[D\x1b[Dx", "one tx|wo"},
		{"one two|", "\x7f\x7f", "one t|"},
		{"one two|", "\x01A \x05!", "A one two!|"},
		{"one two|", "\x17", "one |"},
		{"one two three|", "\x1bb\x1bb", "one |two three"},
		{"one two three|", "\x1bb\x1bbX\x1bf", "one Xtwo| three"},
		{"one\ntwo|", "\x15", "one\n|"},
		{"one |two\nthree", "\x0b", "one |\nthree"},
		{"one|", "\x1b[13;2utwo", "one\ntwo|"},                  // shift + enter
		{"one|", "\x1b\rtwo", "one\ntwo|"},                      // alt + enter
		{"on|e", "\x1b[3~", "on|"},                              // delete
		{"one|", "\x1b[97;2u\x1b[98u", "oneAb|"},                // keys in the kitty form
		{"one|", "\x1b[119;5u", "|"},                            // ctrl + w in it
		{"one|", "\x1b[98;1:3u", "one|"},                        // a key that is let go
		{"héllo wörld|", "\x1b[1;3D\x7f", "héllo|wörld"},        // letters of more than one byte
		{"one|", "\x1b[1;1:1D\x1b[1;1:3D\x1b[1;129Dx", "ox|ne"}, // arrows as some terminals send them, pressed and let go, with num lock
		{"one|", "\x1b[127u\x1b[127;1:3u", "on|"},
		{"|one", "\x7f\x1b[D", "|one"},           // nothing before it
		{"one|", "\x1b[C\x1b[3~", "one|"},        // nor after
		{"one|", "\x1b[5~\x1b[2;5~\x07", "one|"}, // keys that mean nothing here
		{"日本|語", "\x7f", "日|語"},                  // wide ones
	} {
		f := &field{}
		before, after, _ := strings.Cut(p[0], "|")
		f.text, f.at = []rune(before+after), len([]rune(before))
		for b := []byte(p[1]); len(b) > 0; {
			k := keyToken.Find(b)
			f.key(k)
			b = b[len(k):]
		}
		if got := string(f.text[:f.at]) + "|" + string(f.text[f.at:]); got != p[2] {
			t.Errorf("%q and then %q: %q, want %q", p[0], p[1], got, p[2])
		}
	}
	f := &field{}
	f.put("a\tb\r\nc\x1b[31m\rd")
	if f.String() != "a  b\nc\nd" {
		t.Errorf("pasted text is %q", f.String())
	}
}

// Every line fits, and the cursor goes up and down over them and is always in view.
func TestWritingOnSomeLines(t *testing.T) {
	f := &field{}
	f.put("make the search in the shop better, and let it look into\nthe descriptions too")
	for w := 2; w < 70; w++ {
		all := ""
		for _, r := range f.rows(w) {
			line := string(f.text[r[0]:r[1]])
			if all += line; width(strings.TrimSuffix(line, " ")) > w {
				t.Fatalf("on %d columns: %q", w, line)
			}
		}
		if strings.ReplaceAll(all, " ", "") != strings.NewReplacer(" ", "", "\n", "").Replace(string(f.text)) {
			t.Fatalf("on %d columns something is missing: %q", w, all)
		}
		for h := 1; h < 6; h++ {
			for f.at = 0; f.at <= len(f.text); f.at++ {
				lines, seen := f.draw(w, h), false
				for _, l := range lines {
					for _, s := range l {
						seen = seen || s.style == "7"
					}
					if wide(l) > w {
						t.Fatalf("on %d columns a line takes %d", w, wide(l))
					}
				}
				if !seen || len(lines) > h {
					t.Fatalf("on %d columns and %d lines, at %d: %d lines, the cursor is there: %v", w, h, f.at, len(lines), seen)
				}
			}
		}
	}
	f.at = 0
	n := 1
	for ; f.step(1, 20); n++ {
	}
	if want := len(f.rows(20)); n != want || f.at < len(f.text)-20 {
		t.Errorf("down over %d of %d lines, to %d", n, want, f.at)
	}
	for ; f.step(-1, 20); n-- {
	}
	if n != 1 || f.at != 0 {
		t.Errorf("up again it is at %d", f.at)
	}
}

// What the user types in a tool is known as long as nothing else can have changed it.
func TestFollowingATool(t *testing.T) {
	installed(t, "claude")
	h := openTool(t, claude, 100, 40)
	c := h.front
	c.state = "idle"
	for _, p := range []struct {
		in, text string
		lost     bool
	}{
		{"make the shop better", "make the shop better", false},
		{"make it\x7f\x7fthat", "make that", false},
		{"one\r", "", false},
		{"one\x03", "", false},
		{"one\\\rtwo", "one\ntwo", false},
		{pasteStart + "one\rtwo" + pasteEnd + "!", "one\ntwo!", false},
		{"one\x1b[A", "one", true},   // an earlier text comes in its place
		{"one\x1b[A\r", "", false},   // and then it is sent
		{"one\t", "one", true},       // the tool may have filled something in
		{"\x1b[A\x1b[B", "", true},   // nobody knows what is there now
		{"\x1b[<64;1;1M", "", false}, // the mouse changes no text
	} {
		c.typed.clear()
		c.draft = false
		h.input([]byte(p.in))
		if arrives(h); c.typed.String() != p.text || c.typed.lost != p.lost {
			t.Errorf("%q: %q, lost: %v", p.in, c.typed.String(), c.typed.lost)
		}
	}
	c.typed.clear()
	c.state = "blocked"
	if h.input([]byte("y")); c.typed.String() != "" {
		t.Error("the answer to a question is not a request")
	}
}

// Terminals that tell more about keys send esc and enter in another form. They have to
// do the same on a card where the user writes.
func TestKeysWhereOneWrites(t *testing.T) {
	installed(t, "claude")
	h := openTool(t, claude, 100, 40)
	for _, form := range []struct{ esc, enter, tab string }{{"\x1b", "\r", "\t"}, {"\x1b[27u", "\x1b[13u", "\x1b[9u"}, {"\x1b[27;1:1u\x1b[27;1:3u", "\x1b[13;1:1u\x1b[13;1:3u", "\x1b[9;1:1u"}} {
		said := ""
		ask := func() *field { return h.write("What?", "", "done", func(s string) { said = s; h.shut() }, h.shut) }
		ask()
		h.input([]byte("one" + form.tab))
		h.input([]byte("\x1b[13;2utwo"))
		if h.input([]byte(form.enter)); said != "one\ntwo" || h.card != nil {
			t.Errorf("%q: it says %q, a card: %v", form.enter, said, h.card != nil)
		}
		said = ""
		ask()
		if h.input([]byte(form.enter)); h.card == nil {
			t.Error("enter without any text closes it")
		}
		h.input([]byte("one\\" + form.enter + "two"))
		if got := h.card.field.String(); got != "one\ntwo" {
			t.Errorf("after a \\ enter is a new line: %q", got)
		}
		if h.input([]byte(form.esc)); h.card != nil || said != "" {
			t.Errorf("%q does not close it", form.esc)
		}
		if got := arrives(h); got != "" {
			t.Errorf("the tool behind it got %q", got)
		}
	}
}

// Under a text there can be something to choose. The cursor goes there and back, and what
// belongs to the text goes there from everywhere.
func TestChoicesUnderAText(t *testing.T) {
	installed(t, "claude")
	h := openTool(t, claude, 100, 40)
	said, picked := "", ""
	c := &card{title: "What?", field: &field{}, enter: "go", below: "choose", esc: "back", close: h.shut}
	c.done = func() { said = c.field.String() }
	c.rows = func() (out []row) {
		for _, l := range []string{"one", "two", "three"} {
			out = append(out, row{mark: "●", label: l, boxed: true, pick: func() { picked = l }})
		}
		return out
	}
	const up, down, right, left = "\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D"
	for _, wide := range []bool{true, false} {
		h.tty.cols = pick(wide, 100, 60)
		for _, p := range []struct{ keys, text, picked, said, at string }{
			{"ab\r", "ab", "", "ab", ""},                              // the text comes first
			{"ab" + down, "ab", "", "", "one"},                        // there is no line under it
			{"ab" + down + "\r", "ab", "one", "", "one"},              // enter is for where the cursor is
			{"ab\t\t\r", "ab", "two", "", "two"},                      // tab goes through all of them
			{"ab\t\t\t\t\r", "ab", "", "ab", ""},                      // and back to the text
			{"a\nb" + up + down + down, "a\nb", "", "", "one"},        // first through the lines of the text
			{"ab" + down + up + "c", "abc", "", "", ""},               // up from there is the text
			{"ab" + down + "\x1b[27u" + "c\r", "abc", "", "abc", ""},  // and so it is with esc
			{"ab" + down + "cd", "abcd", "", "", ""},                  // letters are for the text
			{"ab" + down + "\x7f\r", "a", "", "a", ""},                // like all that changes it
			{"ab" + down + "\x1b[13;1:1u", "ab", "one", "", "one"},    // enter as other terminals send it
			{"ab" + down + "\x1b[5~\x1b[1;1:3B", "ab", "", "", "one"}, // what means nothing here changes nothing
			{"ab" + down + pick(wide, right, down) + "\r", "ab", "two", "", "two"},
			{"ab" + down + pick(wide, right+right+right+left, down+down+down+up) + "\r", "ab", "two", "", "two"},
			{"ab" + down + pasteStart + "c\rd" + pasteEnd, "abc\nd", "", "", ""},
		} {
			c.field, c.under, c.sel, said, picked = &field{}, false, 0, "", ""
			h.open(c)
			h.input([]byte(p.keys))
			at := ""
			if c.under {
				at = c.list[c.sel].label
			}
			if got := string(c.field.text); got != p.text || said != p.said || picked != p.picked || at != p.at {
				t.Errorf("wide %v, %q: the text is %q, said %q, picked %q, the cursor is on %q; want %+v", wide, p.keys, got, said, picked, at, p)
			}
			lines, _ := h.tty.fit(c)
			text := strings.Join(lines, "\n")
			if keys := sgr.ReplaceAllString(text, ""); strings.Contains(keys, "enter go   ↓ choose   esc back") == c.under || strings.Contains(keys, "enter change   esc back to your text") != c.under {
				t.Errorf("%q: the keys are not those for the place where the cursor is:\n%s", p.keys, keys)
			}
			if n := strings.Count(text, "\x1b[0;7"); n != pick(c.under, 0, 1) {
				t.Errorf("%q: the text has %d cursors", p.keys, n)
			}
		}
	}
	// The mouse chooses at once, and a click beside them goes back to the text.
	h.tty.cols = 100
	c.under, picked = false, ""
	h.open(c)
	s := c.spots[1]
	click := func(x, y int) { h.input(fmt.Appendf(nil, "\x1b[<0;%d;%dM", h.tty.cardLeft+x+1, h.tty.cardTop+y+1)) }
	if click(s.x+2, s.y+1); picked != "two" || !c.under {
		t.Errorf("a click has picked %q", picked)
	}
	if click(4, 1); c.under || h.card != c {
		t.Error("a click beside them does not go back to the text")
	}
}

// The first line can be empty, and the cursor goes there like to any other.
func TestUpToAnEmptyLine(t *testing.T) {
	f := &field{}
	f.put("\nabc\n\nd")
	for i, want := range []int{5, 1, 0} {
		if !f.step(-1, 20) || f.at != want {
			t.Fatalf("step %d: at %d, want %d", i+1, f.at, want)
		}
	}
	if f.step(-1, 20) {
		t.Error("there is no line over the first")
	}
}

// Whatever is pressed, in a window of any size, the cursor stays in the text and can be
// seen.
func TestAnyKeysWhereOneWrites(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	keys := slices.Sorted(maps.Keys(editing))
	keys = append(keys, "a", "é", "日", " ", " ", "\r", "\x1b", "\x1b[13;2u", "\x1b[1;1:1D", "\x1b[1;5C", "\x1b[57414u", "word and word\n\n", "\t")
	for range 200 {
		f, w, h := &field{hint: "Say it"}, 1+r.IntN(40), 1+r.IntN(5)
		for range 1000 {
			switch k := keys[r.IntN(len(keys))]; {
			case len(k) > 12 && k[0] == 'w':
				f.put(k)
			case editing[k] == "up" || editing[k] == "down":
				f.step(pick(editing[k] == "up", -1, 1), w)
			default:
				f.key([]byte(k))
			}
			if f.at < 0 || f.at > len(f.text) {
				t.Fatalf("the cursor is at %d of %d", f.at, len(f.text))
			}
			if lines := f.draw(w, h); len(lines) == 0 || len(lines) > h {
				t.Fatalf("%d lines of %d", len(lines), h)
			}
		}
	}
}
