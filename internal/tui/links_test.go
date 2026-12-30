package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// osc8 is how a hyperlink to url starts on the wire, whatever its id.
func osc8(line, url string) bool {
	at := strings.Index(line, "\x1b]8;")
	for at >= 0 {
		rest := line[at+4:]
		params, after, _ := strings.Cut(rest, ";")
		if strings.HasPrefix(params, "id=") && (strings.HasPrefix(after, url+"\x07") || strings.HasPrefix(after, url+"\x1b\\")) {
			return true
		}
		next := strings.Index(rest, "\x1b]8;")
		if next < 0 {
			return false
		}
		at += 4 + next
	}
	return false
}

// An address in a post is a hyperlink, so a terminal can open it on a
// click. One too long for the line is wrapped, and every piece of it still
// leads to the whole address.
func TestAddressesInPostsAreHyperlinks(t *testing.T) {
	long := "https://example.com/a/very/long/path/that/will/not/fit/on/one/line/of/a/narrow/terminal?with=a&query=too"
	raw := "watch " + long + ", then tell @dana. Also https://go.dev"
	lines := renderBody(raw, 40)
	if len(lines) < 4 {
		t.Fatalf("expected the text to wrap, got %d lines", len(lines))
	}
	// Nothing about the words changed.
	if got, want := strings.Join(strings.Fields(ansi.Strip(strings.Join(lines, " "))), ""), strings.Join(strings.Fields(raw), ""); got != want {
		t.Fatalf("text changed:\n got %q\nwant %q", got, want)
	}
	pieces := 0
	for _, l := range lines {
		plain := ansi.Strip(l)
		switch {
		case strings.Contains(plain, "example.com") || strings.Contains(plain, "narrow") || strings.Contains(plain, "query=too"):
			pieces++
			if !osc8(l, long) {
				t.Errorf("a piece of the long address is not a link to all of it: %q", l)
			}
		}
		if strings.Contains(plain, "go.dev") && !osc8(l, "https://go.dev") {
			t.Errorf("the second address is not a link: %q", l)
		}
		if strings.Contains(plain, "@dana") && !strings.Contains(l, sAt.Render("@dana")) {
			t.Errorf("the handle lost its light: %q", l)
		}
	}
	if pieces < 2 {
		t.Fatalf("the long address should be on several lines, found it on %d", pieces)
	}
	// The punctuation after an address is not part of it, and plain text
	// is not a link.
	last := lines[len(lines)-1]
	if osc8(last, "https://go.dev.") || strings.Count(strings.Join(lines, ""), "\x1b]8;;") == 0 {
		t.Errorf("links are not closed, or swallow punctuation: %q", last)
	}
	for _, l := range renderBody("no links here, just words", 40) {
		if strings.Contains(l, "\x1b]8;") {
			t.Errorf("plain text became a link: %q", l)
		}
	}
	// Code is left alone: an address in it is an example.
	for _, l := range renderBody("```\ncurl https://example.com\n```", 40) {
		if strings.Contains(l, "\x1b]8;") {
			t.Errorf("an address in code became a link: %q", l)
		}
	}
}

// The frame the terminal gets keeps the links: on the list, in an open
// post, and on a preview card's title.
func TestLinksReachTheScreen(t *testing.T) {
	_, a, _ := previewWorld(t)
	for _, where := range []string{"open post", "list"} {
		raw := a.View().Content
		if !osc8(raw, catURL) || !osc8(raw, blogURL) {
			t.Errorf("%s: the addresses in the text are not links", where)
		}
		// The card's title is a link too: blogURL is linked from the
		// text and from the card.
		title := raw[strings.Index(raw, "Go 1.26 is released")-120 : strings.Index(raw, "Go 1.26 is released")]
		if !osc8(title, blogURL) {
			t.Errorf("%s: the card's title is not a link: %q", where, title)
		}
		for i, l := range strings.Split(ansi.Strip(raw), "\n") {
			if ansi.StringWidth(l) != a.w {
				t.Fatalf("%s: row %d is %d wide", where, i, ansi.StringWidth(l))
			}
		}
		press(a, "h")
	}
}

// copied is the address a command puts on the clipboard, or "".
func copied(cmd tea.Cmd) string {
	if cmd == nil {
		return ""
	}
	// A command may be several at once: the copy, and giving the keyboard
	// back to whatever had it.
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if got := copied(c); got != "" {
				return got
			}
		}
		return ""
	}
	if strings.HasSuffix(fmt.Sprintf("%T", msg), "setClipboardMsg") {
		return fmt.Sprint(msg)
	}
	return ""
}

// y copies the selected post's link. With several it asks which.
func TestYCopiesALink(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc", "n", "No links", "tab", "just words", "ctrl+s")
	press(a, "n", "One link", "tab", "see https://one.example/x.", "ctrl+s")
	press(a, "n", "Two links", "tab", "see https://first.example/A and https://second.example", "ctrl+s", "enter")
	press(a, "R", "and https://reply.example too", "ctrl+s", "g")

	key := func(k string) string {
		_, cmd := a.Update(tea.KeyPressMsg{Code: rune(k[0]), Text: k})
		return copied(cmd)
	}

	// In the open post, on the opening post: two links, so it asks.
	mustContain(t, a, "y copy link")
	if got := key("y"); got != "" || a.line == nil {
		t.Fatalf("y with two links should ask which; copied %q", got)
	}
	mustContain(t, a, "Copy link https://first.example/A", "Copy link https://second.example")
	if strings.Contains(screen(a), "reply.example\n") && strings.Contains(screen(a), "Copy link https://reply.example") {
		t.Fatal("the list offers a link from another reply")
	}
	press(a, "down")
	_, cmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := copied(cmd); got != "https://second.example" {
		t.Fatalf("picking the second link copied %q", got)
	}
	flashed(t, a, "copied · https://second.example")

	// On the reply: one link, copied at once.
	press(a, "j")
	if got := key("y"); got != "https://reply.example" {
		t.Fatalf("y on the reply copied %q", got)
	}
	flashed(t, a, "copied · https://reply.example")

	// From the list, on the selected card. The full stop is not the link's.
	press(a, "h", "j")
	if cur := a.threads.current(); cur == nil || cur.Title != "One link" {
		t.Fatalf("not on the middle card: %+v", cur)
	}
	mustContain(t, a, "y copy link")
	if got := key("y"); got != "https://one.example/x" {
		t.Fatalf("y on the card copied %q", got)
	}

	// No link: it says so, and the keys do not offer it.
	press(a, "j")
	if strings.Contains(screen(a), "y copy link") {
		t.Fatal("y is offered on a post without links")
	}
	if got := key("y"); got != "" {
		t.Fatalf("y with no link copied %q", got)
	}
	flashed(t, a, msgNoLinks)

	// By name too.
	press(a, "k", ":", "yank", "enter")
	flashed(t, a, "copied · https://one.example/x")
}
