package tui

import (
	"github.com/forgeutah/forge-bbs/internal/forum"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// What the middle column of the threads screen is listing. The first two
// sit above the boards in the left column.
const (
	viewBoard = iota // one board's threads
	viewFeed         // every thread on the boards the member has joined
	viewNotes        // threads with something for the member in them
)

// noteRow is one line of the notifications list.
type noteRow = forum.NoteRow

// reloadNotices refreshes what there is for the member and the count shown
// beside "notifications". It does not touch the list on screen; reloadThreads
// does that when notifications are what is showing.
func (a *App) reloadNotices() {
	notices, err := a.st.Notices(a.ctx, a.me)
	if err != nil {
		a.fail(err)
		return
	}
	a.threads.noteRows, a.threads.unseen = forum.GroupNotices(notices)
}

// feedUnread is how many threads on the member's boards have something new.
func (t *threadsView) feedUnread() int {
	n := 0
	for _, b := range t.boards {
		if b.Joined {
			n += b.Unread
		}
	}
	return n
}

// loadList fetches the threads for whatever the middle column is listing.
// For notifications it also returns the row that goes with each thread.
func (a *App) loadList() ([]*store.Thread, []noteRow, error) {
	t := &a.threads
	switch t.mode {
	case viewFeed:
		list, err := a.st.Feed(a.ctx, a.me.ID)
		return list, nil, err
	case viewNotes:
		a.reloadNotices()
		var list []*store.Thread
		var rows []noteRow
		for _, r := range t.noteRows {
			th, err := a.st.Thread(a.ctx, a.me.ID, r.ThreadID)
			if err != nil {
				continue // the thread went away between the two reads
			}
			list, rows = append(list, th), append(rows, r)
		}
		return list, rows, nil
	}
	b := t.board()
	if b == nil {
		return nil, nil, nil
	}
	list, err := a.st.Threads(a.ctx, a.me.ID, b.ID)
	return list, nil, err
}

// sidePos is one stop in the left column: the feed, notifications, or a board.
type sidePos struct{ mode, bi int }

func (t *threadsView) sideStops() []sidePos {
	stops := []sidePos{{viewFeed, 0}, {viewNotes, 0}}
	for _, i := range t.side() {
		stops = append(stops, sidePos{viewBoard, i})
	}
	return stops
}

// markListRead is m on the feed or on notifications: everything listed.
func (t *threadsView) markListRead(a *App) {
	what := "your feed"
	if t.mode == viewNotes {
		what = "notifications"
	}
	for _, th := range t.list {
		if !th.Unread {
			continue
		}
		if err := a.st.MarkRead(a.ctx, th.ID, a.me.ID); err != nil {
			a.fail(err)
			return
		}
	}
	a.reloadBoards()
	a.reloadNotices()
	a.reloadThreads()
	a.say("marked %s read", what)
}
