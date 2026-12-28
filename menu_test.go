package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// on is where the cursor of the open card is.
func on(h *Host) string {
	if h.card == nil || len(h.card.list) == 0 {
		return ""
	}
	return h.card.list[h.card.sel].label
}

// click presses the left button on a text of the open card.
func click(t *testing.T, h *Host, text string) {
	t.Helper()
	lines, _ := h.tty.fit(h.card)
	for y, l := range lines {
		if before, _, ok := strings.Cut(sgr.ReplaceAllString(l, ""), text); ok {
			h.input(fmt.Appendf(nil, "\x1b[<0;%d;%dM", h.tty.cardLeft+width(before)+1, h.tty.cardTop+y+1))
			return
		}
	}
	t.Fatalf("%q is not on the card:\n%s", text, sgr.ReplaceAllString(strings.Join(lines, "\n"), ""))
}

// The menu has boxes next to each other, lines under each other, and words in one line.
// The arrows go where one would expect.
func TestMovingInTheMenu(t *testing.T) {
	h, _ := everyCard(t)
	h.kids[1].steady, h.kids[1].state = "idle", "idle"
	h.unchecked, h.front.typed = 3, field{}
	h.menu()
	if h.card.moved = (time.Time{}); on(h) != "Continue in Codex" { // what waits for the user
		t.Fatalf("at first it is on %q", on(h))
	}
	const up, down, right, left, tab = "\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D", "\t"
	for i, p := range [][2]string{
		{up, "Claude Code"}, {right, "Codex"}, {right, "Antigravity"}, {right, "Antigravity"}, {left, "Codex"},
		{down, "Continue in Codex"}, {right, "Continue in Codex"}, {down, "Check the changes"}, {down, "Auto mode"}, // under the middle one
		{left, "Improve a prompt"}, {left, "Improve a prompt"}, {right, "Auto mode"}, {right, "Summary"}, {right, "Settings"}, {right, "Settings"},
		{up, "Check the changes"}, {up, "Continue in Codex"}, {up, "Antigravity"}, // it was at the right
		{up, "Settings"}, {down, "Antigravity"}, // round and round
		{tab, "Continue in Codex"}, {tab, "Check the changes"}, {tab, "Improve a prompt"}, {tab, "Auto mode"},
		{"\x1bOA", "Check the changes"}, {"k", "Continue in Codex"}, {"j", "Check the changes"}, {"\x1b[1;1:1B\x1b[1;1:3B", "Auto mode"},
	} {
		if h.input([]byte(p[0])); on(h) != p[1] {
			t.Fatalf("step %d, %q: it is on %q, want %q", i, p[0], on(h), p[1])
		}
	}
	// In a narrow window all are under each other, and left and right do nothing.
	h.tty.cols = 60
	h.menu()
	h.input([]byte(up + up + up))
	if on(h) != "Claude Code" {
		t.Errorf("in a narrow window it is on %q", on(h))
	}
	h.input([]byte(right))
	if h.input([]byte(down)); on(h) != "Codex" {
		t.Errorf("in a narrow window it is on %q", on(h))
	}
	if !h.set.Auto {
		h.input([]byte("\x1b"))
	}
}

// Whatever can be chosen can be clicked, right where it is drawn.
func TestClicksInTheMenu(t *testing.T) {
	for _, cols := range []int{120, 60} {
		h, _ := everyCard(t)
		h.tty.cols = cols
		h.unchecked, h.front.typed = 3, field{}
		for text, want := range map[string]string{"Improve a prompt": "Improve a prompt", "Auto mode": "Auto mode", "Settings": "Settings", "Summary": "", "Codex  ": "", pick(cols > 74, "GPT-6.2-Sol", "free"): ""} {
			h.menu()
			menu := h.card
			if click(t, h, text); h.card == menu {
				t.Errorf("at %d columns a click on %q does nothing", cols, text)
			} else if want != "" && h.card.title != want {
				t.Errorf("at %d columns a click on %q opens %q", cols, text, h.card.title)
			}
		}
		h.menu()
		menu := h.card
		if click(t, h, "Suggested now"); h.card != menu {
			t.Error("a click on the name of a part does something")
		}
		click(t, h, "Check the changes")
		if h.card == menu {
			t.Errorf("at %d columns a click on what is suggested does nothing", cols)
		}
	}
}

// A card says the same on a terminal that does not tell its colours. Only the empty part
// of a small battery is a thin line there.
func TestCardsWithoutColours(t *testing.T) {
	_, cards := everyCard(t)
	for name, c := range cards {
		a, _ := c.draw(theme{fg: 0xd5d9e0, bg: 0x16181d, deep: true}, 100, 40)
		b, _ := c.draw(theme{}, 100, 40)
		x, y := sgr.ReplaceAllString(strings.Join(a, "\n"), ""), sgr.ReplaceAllString(strings.Join(b, "\n"), "")
		if x != strings.ReplaceAll(y, "▁", "▇") {
			t.Errorf("%s is not the same without colours:\n%s\n%s", name, x, y)
		}
	}
}
