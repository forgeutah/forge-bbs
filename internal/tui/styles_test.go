package tui

import (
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
	// The same in the preview beside the list, and in chat.
	press(mia, "h")
	if raw := mia.View().Content; !strings.Contains(raw, "@sandy") || !strings.Contains(strings.Join(renderBody(mia.threads.preview[0].Body, 60), "\n"), sAt.Render("@sandy")) {
		t.Fatal("@sandy is not lit in the preview")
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
