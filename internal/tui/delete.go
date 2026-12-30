package tui

import (
	"database/sql"
	"errors"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// Deleting a post or a reply. A member deletes their own; a moderator
// deletes anyone's. The key is D, and it asks first: the next D does it,
// and any other key calls it off. Deleting a post takes its replies with
// it, so the question says how many.

const (
	msgNotDeletable = "only the person who wrote it, or a moderator, can delete it"
	msgGone         = "that reply was deleted"
)

// askDelete is D on the list (the selected post) or in an open post (the
// selected reply, or the post itself). again is true when the key before
// this one was the same question about the same thing.
func (a *App) askDelete() {
	t := &a.threads
	switch {
	case t.open != nil:
		p := t.post()
		if p == nil {
			return
		}
		if !a.me.CanDelete(p) {
			a.say("%s", msgNotDeletable)
			return
		}
		if t.deleting == p.ID {
			a.deletePost(p)
			return
		}
		t.deleting = p.ID
		if len(t.all) > 0 && p.ID == t.all[0].ID {
			a.warn("delete this post%s? D again deletes it · any other key keeps it", andReplies(t.open.Replies))
		} else {
			a.warn("delete this reply? D again deletes it · any other key keeps it")
		}
	default:
		th := t.current()
		if th == nil || t.mode == viewNotes {
			return
		}
		if th.AuthorID != a.me.ID && !a.me.CanModerate() {
			a.say("%s", msgNotDeletable)
			return
		}
		if t.deleting == -th.ID {
			a.deleteThread(th)
			return
		}
		// Threads and posts are numbered apart, so a thread is kept here
		// as a negative number.
		t.deleting = -th.ID
		a.warn("delete %q%s? D again deletes it · any other key keeps it", th.Title, andReplies(th.Replies))
	}
}

func andReplies(n int) string {
	if n == 0 {
		return ""
	}
	return " and its " + plural(n, "reply", "replies")
}

// warn is say for a question that should not be missed.
func (a *App) warn(format string, args ...any) {
	a.say(format, args...)
	a.isErr = true
}

// deleted tells everyone a thread changed, the way a new reply does.
func (a *App) deleted(boardID, threadID int64) {
	a.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: boardID, ThreadID: threadID, MemberID: a.me.ID})
}

func (a *App) deletePost(p *store.Post) {
	t := &a.threads
	board, thread := t.open.BoardID, t.open.ID
	_, whole, err := a.st.DeletePost(a.ctx, p.ID, a.me)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// Someone else got there first.
		a.say("%s", msgGone)
	case err != nil:
		a.fail(err)
		return
	}
	if whole {
		t.closeThread()
		a.reloadBoards()
		a.reloadThreads()
		a.say("post deleted")
	} else {
		a.reloadPosts()
		if err == nil {
			a.say("reply deleted")
		}
	}
	a.deleted(board, thread)
}

func (a *App) deleteThread(th *store.Thread) {
	err := a.st.DeleteThread(a.ctx, th.ID, a.me)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		a.fail(err)
		return
	}
	a.reloadBoards()
	a.reloadThreads()
	a.say("post deleted")
	a.deleted(th.BoardID, th.ID)
}

// toggleModerator is M in people, for an admin: the selected member becomes
// a moderator, or stops being one.
func (a *App) toggleModerator() {
	m := a.people.current()
	if m == nil {
		return
	}
	if !a.me.IsAdmin() {
		a.say("%s", store.ErrNotAdmin.Error())
		return
	}
	if err := a.st.SetModerator(a.ctx, m.ID, !m.Moderator, a.me); err != nil {
		a.fail(err)
		return
	}
	if m.Moderator {
		a.say("@%s is no longer a moderator", m.Handle)
	} else {
		a.say("@%s is a moderator now, and can delete anyone's posts", m.Handle)
	}
	a.reloadPeople()
	// Their open sessions pick it up from this.
	a.hub.Publish(hub.Event{Kind: hub.Profile, MemberID: a.me.ID})
}
