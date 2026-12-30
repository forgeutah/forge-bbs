package tui

import (
	"context"
	"fmt"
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
	mustContain(t, mia, "Posts on your boards, newest first.", "3 posts", "ai · @tomk", "general · @sam")
	dump(t, "13-feed", mia)

	// A board you have not joined is not in your feed, though you can read it.
	press(sam, "k", "k")
	if got := titles(sam); got != "S-general | T-general" {
		t.Fatalf("sam's feed = %q", got)
	}

	// A reply does not move its post: the order is by when each was started.
	if _, err := w.st.Reply(context.Background(), sam.threads.list[1].ID, 0, tom.me.ID, "bump"); err != nil {
		t.Fatal(err)
	}
	tell(tom, mia, sam)
	if got := titles(sam); got != "S-general | T-general" {
		t.Fatalf("a reply reordered the feed: %q", got)
	}
	if th := sam.threads.list[1]; th.Replies != 1 || !th.Unread {
		t.Fatalf("the reply did not reach the feed: %+v", th)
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
	mustContain(t, mia, "1 posts (3)")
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

// chain replies to parent n times, each reply answering the one before, and
// returns the ids from the first to the deepest.
func chain(t *testing.T, w *world, thread, parent int64, authors ...*App) []int64 {
	t.Helper()
	var ids []int64
	for i, a := range authors {
		id, err := w.st.Reply(context.Background(), thread, parent, a.me.ID, fmt.Sprintf("level %d", i+1))
		if err != nil {
			t.Fatal(err)
		}
		ids, parent = append(ids, id), id
	}
	return ids
}

func TestDeepRepliesFoldIntoASubThread(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc", "n", "Deep", "tab", "opening", "ctrl+s", "enter")
	press(mia, "esc")
	th := tom.threads.open.ID
	// Seven replies, each to the one before, and a second reply to the fifth.
	ids := chain(t, w, th, 0, mia, tom, mia, tom, mia, tom, mia)
	chain(t, w, th, ids[4], tom)
	tom.reloadPosts()

	// Four levels are shown; the rest is a line under the fourth.
	if got := len(tom.threads.posts); got != 5 {
		t.Fatalf("%d posts on screen, want the opening post and 4 replies", got)
	}
	mustContain(t, tom, "level 4", "▸ 4 more replies · enter to open")
	if s := screen(tom); strings.Contains(s, "level 5") {
		t.Fatalf("a fifth level is on screen:\n%s", s)
	}
	dump(t, "22-folded", tom)

	// enter does nothing on a reply with nothing folded, and steps in on
	// the one that has.
	press(tom, "j", "enter")
	if len(tom.threads.roots) != 0 {
		t.Fatal("enter stepped into a reply with nothing folded under it")
	}
	press(tom, "G")
	mustContain(t, tom, "enter open 4 more replies")
	press(tom, "enter")
	mustContain(t, tom, "↰ replies under @tomk's reply · h goes back up", "level 4", "level 5", "level 6", "level 7", "back up a level")
	if s := screen(tom); strings.Contains(s, "opening") || strings.Contains(s, "more repl") {
		t.Fatalf("the sub-thread shows more than the reply and what is under it:\n%s", s)
	}
	if p := tom.threads.post(); p == nil || p.ID != ids[4] {
		t.Fatalf("the cursor should land on the first reply that was folded, got %+v", p)
	}
	dump(t, "23-sub-thread", tom)

	// r on the reply at the top answers it, not the original post.
	press(tom, "k", "r")
	mustContain(t, tom, "reply to @tomk ›")
	press(tom, "esc", "esc", "R")
	mustContain(t, tom, "reply to original post (OP) ›")
	press(tom, "esc", "esc")

	// A reply that lands in the sub-thread shows up live, and stays there.
	chain(t, w, th, ids[6], mia, mia)
	tom.Update(hub.Event{Kind: hub.Thread, BoardID: tom.threads.open.BoardID, ThreadID: th})
	mustContain(t, tom, "▸ 1 more reply · enter to open")

	// h goes back up one level at a time, onto the reply it came from.
	press(tom, "h")
	if tom.threads.open == nil || len(tom.threads.roots) != 0 {
		t.Fatal("h should back out of the sub-thread, not the post")
	}
	if p := tom.threads.post(); p == nil || p.ID != ids[3] {
		t.Fatalf("back on the wrong reply: %+v", p)
	}
	mustContain(t, tom, "opening", "▸ 6 more replies")
	press(tom, "h")
	if tom.threads.open != nil {
		t.Fatal("h at the top level should close the post")
	}
}

func TestReplyingAtTheFoldStepsIntoTheSubThread(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc", "n", "Deep", "tab", "opening", "ctrl+s", "enter")
	press(mia, "esc")
	th := tom.threads.open.ID
	ids := chain(t, w, th, 0, mia, tom, mia, mia)
	tom.reloadPosts()
	press(tom, "G", "r", "level 5 from tom", "ctrl+s")
	// The new reply would be folded away: the screen follows it instead.
	if len(tom.threads.roots) != 1 || tom.threads.roots[0] != ids[3] {
		t.Fatalf("roots = %v, want the reply answered", tom.threads.roots)
	}
	if p := tom.threads.post(); p == nil || p.Body != "level 5 from tom" {
		t.Fatalf("cursor is not on the new reply: %+v", p)
	}
	mustContain(t, tom, "reply posted", "level 5 from tom", "↰ replies under @mia's reply")

	// A notification for a reply deep in a chain opens on that reply.
	deep := chain(t, w, th, tom.threads.post().ID, mia, mia, mia, mia, mia)
	if _, err := w.st.Reply(context.Background(), th, deep[4], mia.me.ID, "hey @tomk look"); err != nil {
		t.Fatal(err)
	}
	press(tom, "q", "q", "h", "k", "k", "k")
	tom.Update(hub.Event{Kind: hub.Thread, BoardID: mia.threads.board().ID, ThreadID: th})
	for tom.threads.mode != viewNotes {
		press(tom, "j")
	}
	press(tom, "l", "l")
	p := tom.threads.post()
	if p == nil || len(tom.threads.roots) == 0 {
		t.Fatalf("notification did not step into the chain: roots=%v post=%+v", tom.threads.roots, p)
	}
	mustContain(t, tom, "↰ replies under")
}
