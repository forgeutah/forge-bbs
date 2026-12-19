package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/forgeutah/forge-bbs/internal/store"
)

func TestMentionAtFindsTheWordUnderTheCursor(t *testing.T) {
	for _, c := range []struct {
		line  string
		col   int
		start int
		query string
		ok    bool
	}{
		{"@", 1, 0, "", true},
		{"hi @sa", 6, 3, "sa", true},
		{"hi @sam there", 5, 3, "s", true}, // only up to the cursor
		{"(@dana.w", 8, 1, "dana.w", true},
		{"hi @sam ", 8, 0, "", false},             // the word is finished
		{"mail me@example.com", 19, 0, "", false}, // an address, not a mention
		{"@@sa", 4, 0, "", false},
		{"plain", 5, 0, "", false},
	} {
		start, query, ok := mentionAt([]rune(c.line), c.col)
		if ok != c.ok || start != c.start || query != c.query {
			t.Errorf("mentionAt(%q, %d) = %d, %q, %v; want %d, %q, %v", c.line, c.col, start, query, ok, c.start, c.query, c.ok)
		}
	}
}

func TestMentionRanksHandlePrefixAndNearbyPeopleFirst(t *testing.T) {
	m := mention{near: []string{"sandy"}, query: "sa", members: []*store.Member{
		{ID: 1, Handle: "sam", Name: "Sam"},
		{ID: 2, Handle: "lisa.sanchez", Name: "Lisa Sanchez"},
		{ID: 3, Handle: "sandy", Name: "Sandy"},
		{ID: 4, Handle: "sarah", Name: "Me"},
		{ID: 5, Handle: "tomk", Name: "Tom"},
	}}
	var got []string
	for _, mem := range m.rank(4) {
		got = append(got, mem.Handle)
	}
	// sandy is in the thread; lisa matches on a later part; sarah is me.
	if want := "sandy sam lisa.sanchez"; strings.Join(got, " ") != want {
		t.Fatalf("rank = %v, want %s", got, want)
	}
}

func TestAtCompletesAHandleInAReply(t *testing.T) {
	w := newWorld(t)
	mia := w.join(t, 1, "mia")
	sandy := w.join(t, 2, "sandy")
	w.join(t, 3, "sam")
	w.join(t, 4, "tomk")
	press(mia, "esc", "n", "Pooling", "tab", "Body.", "ctrl+s", "enter", "r")
	press(sandy, "esc")

	press(mia, "ask @sa")
	mustContain(t, mia, "@sam", "@sandy", "tab pick", "esc close list")
	if s := screen(mia); strings.Contains(s, "@tomk") || strings.Contains(s, "▸ @mia") {
		t.Fatalf("the list offers someone who does not match, or me:\n%s", s)
	}
	dump(t, "20-mention", mia)
	// The frame keeps its shape with the list on screen.
	lines := strings.Split(screen(mia), "\n")
	if len(lines) != mia.h {
		t.Fatalf("%d lines, want %d", len(lines), mia.h)
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got != mia.w {
			t.Fatalf("line %d is %d wide, want %d", i, got, mia.w)
		}
	}

	// Arrows move through the list instead of the text.
	first := mia.compose.at.matches[mia.compose.at.sel].Handle
	arrow(mia, tea.KeyDown)
	if second := mia.compose.at.matches[mia.compose.at.sel].Handle; second == first {
		t.Fatalf("down did not move the selection off %s", first)
	}
	arrow(mia, tea.KeyUp)

	// Typing on narrows it; tab fills in the handle and a space.
	press(mia, "n")
	mustContain(t, mia, "▸ @sandy")
	press(mia, "tab")
	if got := mia.compose.body.Value(); got != "ask @sandy " {
		t.Fatalf("body = %q, want %q", got, "ask @sandy ")
	}
	if mia.compose.at.open() {
		t.Fatal("the list is still open after picking")
	}

	// esc closes the list and keeps the draft; enter is a new line again.
	press(mia, "and @to")
	mustContain(t, mia, "▸ @tomk")
	press(mia, "esc")
	if mia.compose == nil || mia.compose.at.open() {
		t.Fatal("esc should close the list, not the draft")
	}
	press(mia, "enter", "more", "ctrl+s")
	if mia.compose != nil {
		t.Fatalf("reply not sent: %s", mia.flash)
	}
	mustContain(t, mia, "ask @sandy and @to", "more")

	// The completed mention reaches sandy as a notification.
	sandy.reloadNotices()
	if sandy.threads.unseen != 1 {
		t.Fatalf("sandy has %d unread notifications, want 1", sandy.threads.unseen)
	}
}

func TestAtCompletesInTheMiddleOfALine(t *testing.T) {
	w := newWorld(t)
	mia := w.join(t, 1, "mia")
	w.join(t, 2, "sandy")
	press(mia, "esc", "n", "Title", "tab", "thanks  for that")
	for i := 0; i < len(" for that"); i++ {
		arrow(mia, tea.KeyLeft)
	}
	press(mia, "@san", "enter")
	// The text after the cursor already starts with a space: none is added.
	if got := mia.compose.body.Value(); got != "thanks @sandy for that" {
		t.Fatalf("body = %q", got)
	}
}

func TestAtCompletesInChat(t *testing.T) {
	w := newWorld(t)
	mia := w.join(t, 1, "mia")
	w.join(t, 2, "tomk")
	press(mia, "esc", "2", "enter", "hey @to")
	mustContain(t, mia, "▸ @tomk", "tab pick")
	dump(t, "21-mention-chat", mia)
	// enter picks the name; it does not send half a message.
	press(mia, "enter")
	if got := mia.chat.input.Value(); got != "hey @tomk " || len(mia.chat.msgs) != 0 {
		t.Fatalf("input = %q, %d messages sent", got, len(mia.chat.msgs))
	}
	press(mia, "you around?", "enter")
	mustContain(t, mia, "@mia hey @tomk you around?")

	// A handle typed out in full leaves enter alone, and so does an address.
	press(mia, "ping @tomk", "enter")
	press(mia, "write to me@tomk", "enter")
	if len(mia.chat.msgs) != 3 {
		t.Fatalf("%d messages, want 3:\n%s", len(mia.chat.msgs), screen(mia))
	}
	// esc closes the list first, and leaves the input on the second press.
	press(mia, "@", "esc")
	if !mia.chat.typing {
		t.Fatal("esc left the input while the list was open")
	}
	press(mia, "esc")
	if mia.chat.typing {
		t.Fatal("second esc should leave the input")
	}
}
