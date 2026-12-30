package tui

import (
	"github.com/forgeutah/forge-bbs/internal/hub"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestHandlesInRunningTextAreLighter(t *testing.T) {
	for _, c := range []struct {
		line string
		lit  []string // what is drawn lighter, in order
	}{
		{"thanks @dana.w, that fixed it", []string{"@dana.w"}},
		{"@sam and (@mia-h) should look", []string{"@sam", "@mia-h"}},
		{"ask @dana.", []string{"@dana"}},
		{"mail me@example.com or @@nobody", nil},
		{"no one here", nil},
		{"", nil},
	} {
		got := textLine(c.line)
		if plain := ansi.Strip(got); plain != c.line {
			t.Errorf("textLine(%q) changed the text to %q", c.line, plain)
		}
		rest := got
		for _, h := range c.lit {
			i := strings.Index(rest, sAt.Render(h))
			if i < 0 {
				t.Errorf("textLine(%q): %s is not lighter: %q", c.line, h, got)
				break
			}
			rest = rest[i+len(sAt.Render(h)):]
		}
		if n := strings.Count(got, strings.TrimSuffix(sAt.Render("x"), "x\x1b[m")); n != len(c.lit) {
			t.Errorf("textLine(%q) lit %d runs, want %d: %q", c.line, n, len(c.lit), got)
		}
	}
	if sAt.Render("x") == sText.Render("x") {
		t.Fatal("the handle style is the same as the text style")
	}
}

func TestHandlesAreLitInPostsAndChat(t *testing.T) {
	w := newWorld(t)
	mia := w.join(t, 1, "mia")
	w.join(t, 2, "sandy")
	press(mia, "esc", "n", "Pooling", "tab", "does @sandy know?", "enter", "```", "enter", "x := @sandy", "ctrl+s", "enter")
	lines, _ := mia.threads.layout(mia, 80)
	body := strings.Join(lines, "\n")
	// Lit in the text, left alone in the code block.
	if n := strings.Count(body, sAt.Render("@sandy")); n != 1 {
		t.Fatalf("@sandy is lit %d times in the post, want once:\n%q", n, body)
	}
	// The same on the post's card in the list, and in chat.
	press(mia, "h")
	cards, _, _ := mia.threads.cards(mia, 80)
	// There the text is a step quieter, and so is the handle: still the
	// lighter of the two.
	card := strings.Join(cards, "\n")
	if n := strings.Count(card, sText.Render("@sandy")); n != 1 || !strings.Contains(card, sSoft.Render("does ")) {
		t.Fatalf("@sandy is lit %d times on the card, want once, in quieter text:\n%q", n, card)
	}
	press(mia, "2", "enter", "ping @sandy now", "enter")
	mustContain(t, mia, "@mia ping @sandy now")
	// On the painted screen the handle is in the lighter colour and the
	// words either side are not.
	raw := mia.View().Content
	fg := strings.TrimSuffix(sAt.Render("x"), "x\x1b[m")
	i := strings.Index(raw, "@sandy")
	if i < 0 || !strings.Contains(raw[max(i-40, 0):i], strings.TrimPrefix(fg, "\x1b[")[:len(fg)-3]) {
		t.Fatalf("@sandy is not lit in chat: %q", raw[max(i-60, 0):i+10])
	}
}

// On a card the title is the brightest thing: white and bold whether or not
// the post has been read, with the text under it a step quieter than it is
// in the open post.
func TestTitlesStandOutOnCards(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc", "n", "Read already", "tab", "the first body", "ctrl+s")
	press(tom, "n", "Newer one", "tab", "the second body", "ctrl+s")
	press(mia, "esc")
	mia.Update(hub.Event{Kind: hub.Thread, BoardID: mia.threads.board().ID})
	// Tom has read both, and the cursor is on neither's title alone: every
	// title is strong all the same. Mia has read neither.
	for _, a := range []*App{tom, mia} {
		cards, _, _ := a.threads.cards(a, 80)
		card := strings.Join(cards, "\n")
		for _, title := range []string{"Read already", "Newer one"} {
			if !strings.Contains(card, sStrong.Render(title)) {
				t.Errorf("@%s: %q is not white and bold on its card", a.me.Handle, title)
			}
		}
		for _, body := range []string{"the first body", "the second body"} {
			if !strings.Contains(card, sSoft.Render(body)) || strings.Contains(card, sText.Render(body)) {
				t.Errorf("@%s: %q is not in the quieter text", a.me.Handle, body)
			}
		}
	}
	// What tells read from unread is the mark.
	mine, _, _ := tom.threads.cards(tom, 80)
	hers, _, _ := mia.threads.cards(mia, 80)
	if strings.Contains(ansi.Strip(strings.Join(mine, "\n")), "●") || strings.Count(ansi.Strip(strings.Join(hers, "\n")), "●") != 2 {
		t.Error("the new mark should be on the posts mia has not read, and only those")
	}
	// Open, the post's text is at full strength.
	press(tom, "enter")
	lines, _ := tom.threads.layout(tom, 80)
	if !strings.Contains(strings.Join(lines, "\n"), sText.Render("the second body")) {
		t.Error("the open post's text should not be quieter")
	}
}
