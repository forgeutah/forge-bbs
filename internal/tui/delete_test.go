package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// tellAll hands every session the event a change publishes.
func tellAll(e hub.Event, apps ...*App) {
	for _, a := range apps {
		a.Update(e)
	}
}

func TestDeleteYourOwnReply(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc", "n", "A post", "tab", "the opening", "ctrl+s", "enter")
	press(mia, "esc")
	mia.Update(hub.Event{Kind: hub.Thread, BoardID: mia.threads.board().ID})
	press(mia, "l", "enter", "R", "mia says one thing", "ctrl+s")
	thread := hub.Event{Kind: hub.Thread, BoardID: tom.threads.open.BoardID, ThreadID: tom.threads.open.ID}
	tellAll(thread, tom)
	press(tom, "j", "r", "tom answers mia", "ctrl+s")
	tellAll(thread, mia)

	// Tom is on mia's reply: not his, and he does not moderate. Nothing
	// offers it, and D says why.
	press(tom, "g", "j")
	if strings.Contains(screen(tom), "D delete") {
		t.Fatal("delete is offered on someone else's reply")
	}
	press(tom, "D")
	flashed(t, tom, msgNotDeletable)
	press(tom, "D")
	if len(tom.threads.all) != 3 {
		t.Fatal("tom deleted mia's reply")
	}

	// Mia is on her own. D asks; any other key calls it off.
	press(mia, "g", "j")
	mustContain(t, mia, "D delete")
	press(mia, "D")
	flashed(t, mia, "delete this reply? D again deletes it")
	press(mia, "k", "j", "D")
	flashed(t, mia, "delete this reply? D again deletes it")
	if len(mia.threads.all) != 3 {
		t.Fatal("one D deleted the reply")
	}
	// D again does it. Tom's answer is still there, under the place where
	// mia's was.
	press(mia, "D")
	flashed(t, mia, "reply deleted")
	tellAll(thread, tom)
	for _, a := range []*App{mia, tom} {
		s := screen(a)
		if strings.Contains(s, "mia says one thing") || !strings.Contains(s, "[deleted]") || !strings.Contains(s, "tom answers mia") {
			t.Fatalf("@%s sees:\n%s", a.me.Handle, s)
		}
		lines, _ := a.threads.layout(a, 80)
		if thread := ansi.Strip(strings.Join(lines, "\n")); strings.Contains(thread, "@mia") {
			t.Fatalf("@%s still sees who wrote the deleted reply:\n%s", a.me.Handle, thread)
		}
	}
	// What is left of it cannot be answered or deleted.
	press(mia, "g", "j", "r")
	if mia.compose != nil {
		t.Fatal("a deleted reply can be answered")
	}
	flashed(t, mia, msgGone)
	if strings.Contains(screen(mia), "D delete") {
		t.Fatal("a deleted reply is offered for deleting")
	}

	// Tom deletes his answer; nothing hangs under the place holder now, so
	// it goes too.
	press(tom, "G", "D", "D")
	if len(tom.threads.all) != 1 || strings.Contains(screen(tom), "[deleted]") {
		t.Fatalf("after the last reply went: %d posts\n%s", len(tom.threads.all), screen(tom))
	}
}

func TestDeleteYourOwnPost(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc", "n", "Staying", "tab", "this one stays", "ctrl+s")
	press(tom, "n", "Going away", "tab", "this one goes", "ctrl+s", "enter")
	press(tom, "R", "a reply", "ctrl+s", "h")
	press(mia, "esc")
	board := hub.Event{Kind: hub.Thread, BoardID: tom.threads.board().ID}
	tellAll(board, mia)

	// Mia has it open when it goes.
	press(mia, "l", "enter")
	if mia.threads.open == nil || mia.threads.open.Title != "Going away" {
		t.Fatalf("mia did not open the post: %+v", mia.threads.open)
	}
	gone := hub.Event{Kind: hub.Thread, BoardID: board.BoardID, ThreadID: mia.threads.open.ID}
	// And cannot delete it herself, from the list or inside.
	press(mia, "g", "D")
	flashed(t, mia, msgNotDeletable)

	// From the list, tom is asked, and told what goes with it.
	mustContain(t, tom, "D delete")
	press(tom, "D")
	flashed(t, tom, `delete "Going away" and its 1 reply? D again deletes it`)
	press(tom, "D")
	flashed(t, tom, "post deleted")
	if s := screen(tom); strings.Contains(s, "Going away") || !strings.Contains(s, "Staying") {
		t.Fatalf("tom's list:\n%s", s)
	}

	// Mia is put back on the list, and told why.
	tellAll(gone, mia)
	if mia.threads.open != nil {
		t.Fatal("mia is still inside a deleted post")
	}
	flashed(t, mia, "this post was deleted")
	if s := screen(mia); strings.Contains(s, "Going away") || !strings.Contains(s, "Staying") {
		t.Fatalf("mia's list:\n%s", s)
	}

	// From inside the post, on the opening post, it is the whole post too.
	press(tom, "enter", "D")
	flashed(t, tom, "delete this post? D again deletes it")
	press(tom, "D")
	if tom.threads.open != nil || strings.Contains(screen(tom), "Staying") {
		t.Fatalf("deleting the opening post should delete the post and go back:\n%s", screen(tom))
	}
	// By name, with the answer given in advance.
	press(tom, "n", "By name", "tab", "x", "ctrl+s", ":", "delete!", "enter")
	if strings.Contains(screen(tom), "By name") {
		t.Fatal(":delete! did not delete")
	}
}

func TestModeratorsDeleteAnything(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	// The admin role is forge-proxy's to give.
	root, err := w.st.UpsertMember(ctx, store.Identity{ForgeUserID: 9, Email: "root@example.com", Name: "root", Roles: []string{"admin"}})
	if err != nil {
		t.Fatal(err)
	}
	admin := New(ctx, w.st, w.hub, root, 120, 34)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc", "n", "Buy my thing", "tab", "spam", "ctrl+s")
	press(mia, "esc")
	press(admin, "esc")
	board := hub.Event{Kind: hub.Thread, BoardID: tom.threads.board().ID}
	tellAll(board, mia, admin)

	// Mia cannot make herself a moderator.
	press(mia, "3", "M")
	flashed(t, mia, store.ErrNotAdmin.Error())
	if strings.Contains(screen(mia), "make moderator") {
		t.Fatal("making moderators is offered to someone who is not an admin")
	}

	// The admin finds mia in people and makes her one.
	press(admin, "3", "/", "mia", "enter")
	if cur := admin.people.current(); cur == nil || cur.Handle != "mia" {
		t.Fatalf("admin is not on mia: %+v", cur)
	}
	mustContain(t, admin, "M make moderator")
	press(admin, "M")
	flashed(t, admin, "@mia is a moderator now")
	// (A key that does nothing clears the message, and the keys are back.)
	press(admin, "x")
	mustContain(t, admin, "◆ moderator", "M unmake moderator")

	// Mia's open session can delete tom's post from then on.
	tellAll(hub.Event{Kind: hub.Profile}, mia)
	press(mia, "1", "l")
	mustContain(t, mia, "Buy my thing", "D delete")
	press(mia, "D", "D")
	flashed(t, mia, "post deleted")
	tellAll(board, tom)
	if strings.Contains(screen(tom), "Buy my thing") {
		t.Fatal("the post is still on tom's list")
	}

	// And not once the admin takes it back.
	press(tom, "n", "Another", "tab", "spam again", "ctrl+s")
	press(admin, "M")
	flashed(t, admin, "@mia is no longer a moderator")
	tellAll(hub.Event{Kind: hub.Profile}, mia)
	tellAll(board, mia)
	press(mia, "D")
	flashed(t, mia, msgNotDeletable)

	// An admin moderates without being made a moderator.
	tellAll(board, admin)
	press(admin, "1", "l", "D", "D")
	flashed(t, admin, "post deleted")
}
