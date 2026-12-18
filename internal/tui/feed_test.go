package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/forgeutah/forge-bbs/internal/hub"
)

// tell delivers "something was posted" to every session, as the hub does.
func tell(apps ...*App) {
	for _, a := range apps {
		// Naming the board on screen makes its list reload too.
		a.Update(hub.Event{Kind: hub.Thread, BoardID: a.threads.board().ID})
	}
}

func titles(a *App) string {
	var out []string
	for _, th := range a.threads.list {
		out = append(out, th.Title)
	}
	return strings.Join(out, " | ")
}

func TestYourFeedIsEveryThreadOnYourBoardsNewestFirst(t *testing.T) {
	w := newWorld(t)
	tom, mia, sam := w.join(t, 1, "tomk"), w.join(t, 2, "mia"), w.join(t, 3, "sam")
	for _, a := range []*App{tom, mia, sam} {
		press(a, "esc")
	}
	press(mia, "b", "j", "space", "q") // mia joins ai; tom only reads it
	press(tom, "n", "T-general", "tab", "x", "ctrl+s")
	press(tom, "b", "j", "enter", "n", "T-ai", "tab", "x", "ctrl+s")
	press(sam, "n", "S-general", "tab", "x", "ctrl+s")
	tell(tom, mia, sam)

	// The feed sits at the top of the left column, above notifications.
	mustContain(t, mia, "your feed", "notifications", "YOUR BOARDS")
	press(mia, "k", "k")
	if mia.threads.mode != viewFeed {
		t.Fatalf("two ups from the first board should reach the feed, mode=%d", mia.threads.mode)
	}
	if got := titles(mia); got != "S-general | T-ai | T-general" {
		t.Fatalf("mia's feed = %q", got)
	}
	mustContain(t, mia, "Threads on your boards, newest first.", "3 threads", "ai · @tomk", "general · @sam")
	dump(t, "13-feed", mia)

	// A board you have not joined is not in your feed, though you can read it.
	press(sam, "k", "k")
	if got := titles(sam); got != "S-general | T-general" {
		t.Fatalf("sam's feed = %q", got)
	}

	// A reply moves its thread to the top, live.
	press(tom, "b", "g", "enter", "l", "j", "l", "r", "bump", "ctrl+s") // T-general
	tell(tom, mia, sam)
	if got := titles(sam); !strings.HasPrefix(got, "T-general") && sam.threads.list[0].LastPostID < sam.threads.list[1].LastPostID {
		t.Fatalf("the replied-to thread did not move up: %q", got)
	}

	// Threads open from the feed, and n explains itself.
	press(mia, "l", "l")
	if mia.threads.open == nil {
		t.Fatal("a thread did not open from the feed")
	}
	press(mia, "h", "n")
	if mia.compose != nil || !strings.Contains(mia.flash, "pick one on the left") {
		t.Fatalf("n on the feed: compose=%v flash=%q", mia.compose != nil, mia.flash)
	}
	// m clears the feed's unread marks.
	press(mia, "m")
	if n := mia.threads.feedUnread(); n != 0 {
		t.Fatalf("after m the feed still has %d unread", n)
	}
	// Moving down returns through notifications to the boards.
	press(mia, "h", "j", "j")
	if mia.threads.mode != viewBoard || mia.threads.board().Slug != "general" {
		t.Fatalf("two downs from the feed: mode=%d", mia.threads.mode)
	}
}

func TestNotificationsAreGroupedByBoard(t *testing.T) {
	w := newWorld(t)
	tom, mia, sam := w.join(t, 1, "tomk"), w.join(t, 2, "mia"), w.join(t, 3, "sam")
	all := []*App{tom, mia, sam}
	for _, a := range all {
		press(a, "esc")
	}
	// Mia starts a thread in general and one in ai.
	press(mia, "n", "Mia asks", "tab", "a question", "ctrl+s")
	press(mia, "b", "j", "space", "enter", "n", "Mia on ai", "tab", "x", "ctrl+s")
	tell(all...)
	if mia.threads.unseen != 0 {
		t.Fatalf("your own posts are not news: unseen=%d", mia.threads.unseen)
	}

	// Tom and Sam answer in general; Sam mentions Tom. Tom answers in ai.
	press(tom, "l", "l", "r", "an answer", "ctrl+s")
	tell(all...)
	press(sam, "l", "l", "R", "nice one @tomk, agreed", "ctrl+s")
	press(tom, "h", "b", "j", "enter", "l", "l", "r", "ai answer", "ctrl+s")
	tell(all...)

	if mia.threads.unseen != 3 {
		t.Fatalf("mia: unseen=%d, want 3 (two in general, one in ai)", mia.threads.unseen)
	}
	// On another tab the count rides on the threads tab.
	press(mia, "3")
	mustContain(t, mia, "1 threads (3)")
	press(mia, "1")

	// Open notifications: one row a thread, under a heading for its board.
	for mia.threads.mode != viewNotes {
		press(mia, "h", "k")
	}
	mustContain(t, mia, "notifications", "3 new", "AI  1 new", "GENERAL  2 new",
		"Mia on ai", "1 reply · @tomk", "Mia asks", "2 replies · @sam and @tomk")
	if len(mia.threads.list) != 2 {
		t.Fatalf("mia has %d rows, want 2 (one per thread)", len(mia.threads.list))
	}
	dump(t, "14-notifications", mia)
	for i, l := range strings.Split(screen(mia), "\n") {
		if got := ansi.StringWidth(l); got != mia.w {
			t.Fatalf("line %d is %d wide, want %d", i, got, mia.w)
		}
	}

	// Tom was mentioned in a thread that is not his.
	if tom.threads.unseen != 1 {
		t.Fatalf("tom: unseen=%d, want 1 (the mention)", tom.threads.unseen)
	}
	for tom.threads.mode != viewNotes {
		press(tom, "h", "k")
	}
	mustContain(t, tom, "Mia asks", "1 mention · @sam")

	// Opening one lands on the oldest unread post and clears that thread.
	press(mia, "l", "j", "l") // the general row
	if mia.threads.open == nil || mia.threads.open.Title != "Mia asks" {
		t.Fatalf("did not open the general thread")
	}
	if got := mia.threads.post().Body; got != "an answer" {
		t.Fatalf("landed on %q, want the oldest unread reply", got)
	}
	if mia.threads.unseen != 1 {
		t.Fatalf("after reading general: unseen=%d, want 1", mia.threads.unseen)
	}
	// Mia answers Tom's reply: that is news for Tom, on top of the mention.
	press(mia, "r", "thanks", "ctrl+s", "h")
	tell(all...)
	mustContain(t, tom, "1 reply, 1 mention · @mia and @sam")
	if tom.threads.unseen != 2 {
		t.Fatalf("tom: unseen=%d, want 2", tom.threads.unseen)
	}
	// Back in the list, the read thread stays, without its mark.
	mustContain(t, mia, "Mia asks", "AI  1 new")
	if s := screen(mia); !strings.Contains(s, "GENERAL") || strings.Contains(s, "GENERAL  1 new") || strings.Contains(s, "GENERAL  2 new") {
		t.Fatalf("general still claims something new:\n%s", screen(mia))
	}

	// m marks the rest read.
	press(mia, "m")
	if mia.threads.unseen != 0 || !strings.Contains(mia.flash, "marked notifications read") {
		t.Fatalf("after m: unseen=%d flash=%q", mia.threads.unseen, mia.flash)
	}
	mia.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	mustContain(t, mia, "nothing new")

	// Someone with nothing sees why the list is empty.
	for sam.threads.mode != viewNotes {
		press(sam, "h", "k")
	}
	mustContain(t, sam, "Nothing for you yet.")
}
