package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/forgeutah/forge-bbs/internal/store"
)

// What the middle column of the threads screen is listing. The first two
// sit above the boards in the left column.
const (
	viewBoard = iota // one board's threads
	viewFeed         // every thread on the boards the member has joined
	viewNotes        // threads with something for the member in them
)

// maxNoteRows caps the notifications list. Notices are already limited to
// the last 30 days and grouped one row to a thread.
const maxNoteRows = 40

// noteRow is one line of the notifications list: everything that happened
// for the member in one thread.
type noteRow struct {
	threadID  int64
	title     string
	boardSlug string
	replies   int      // answers to their thread or to a reply of theirs
	mentions  int      // posts that @mention them
	by        []string // who, newest first, no repeats
	unread    int
	at        time.Time // the newest of them
	// post is where to put the cursor on opening: the oldest unread one,
	// or the newest if all are read.
	post int64
}

// summary says what happened in the thread, in a few words.
func (r noteRow) summary() string {
	who := ""
	switch n := len(r.by); {
	case n == 1:
		who = "@" + r.by[0]
	case n == 2:
		who = "@" + r.by[0] + " and @" + r.by[1]
	case n > 2:
		who = fmt.Sprintf("@%s, @%s +%d", r.by[0], r.by[1], n-2)
	}
	var parts []string
	if r.replies > 0 {
		parts = append(parts, plural(r.replies, "reply", "replies"))
	}
	if r.mentions > 0 {
		parts = append(parts, plural(r.mentions, "mention", "mentions"))
	}
	return strings.Join(parts, ", ") + " · " + who
}

// groupNotices turns notices (newest first) into rows: one per thread, with
// a board's threads kept together so the list reads as a group per board.
// Boards come in order of their newest notice, and so do threads in a board.
func groupNotices(notices []*store.Notice) (rows []noteRow, unread int) {
	byThread := map[int64]*noteRow{}
	var order []int64
	for _, n := range notices {
		r := byThread[n.ThreadID]
		if r == nil {
			r = &noteRow{threadID: n.ThreadID, title: n.ThreadTitle, boardSlug: n.BoardSlug, at: n.At, post: n.PostID}
			byThread[n.ThreadID] = r
			order = append(order, n.ThreadID)
		}
		if n.Mention {
			r.mentions++
		}
		if n.OnMyThread || n.ToMyReply {
			r.replies++
		}
		seen := false
		for _, h := range r.by {
			seen = seen || h == n.ByHandle
		}
		if !seen {
			r.by = append(r.by, n.ByHandle)
		}
		if n.Unread {
			r.unread++
			unread++
			r.post = n.PostID // notices run newest to oldest, so this ends on the oldest unread
		}
	}
	var boards []string
	inBoard := map[string][]noteRow{}
	for _, id := range order {
		r := *byThread[id]
		if _, ok := inBoard[r.boardSlug]; !ok {
			boards = append(boards, r.boardSlug)
		}
		inBoard[r.boardSlug] = append(inBoard[r.boardSlug], r)
	}
	for _, b := range boards {
		rows = append(rows, inBoard[b]...)
	}
	if len(rows) > maxNoteRows {
		rows = rows[:maxNoteRows]
	}
	return rows, unread
}

// reloadNotices refreshes what there is for the member and the count shown
// beside "notifications". It does not touch the list on screen; reloadThreads
// does that when notifications are what is showing.
func (a *App) reloadNotices() {
	notices, err := a.st.Notices(a.ctx, a.me)
	if err != nil {
		a.fail(err)
		return
	}
	a.threads.noteRows, a.threads.unseen = groupNotices(notices)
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
			th, err := a.st.Thread(a.ctx, a.me.ID, r.threadID)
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
