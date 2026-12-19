// Package forum holds what the terminal UI and the web UI both need to say
// the same thing about the same data: the reading order of a thread, how
// notifications are grouped, who an @ offers first, and the short wordings
// ("3 replies", "2h"). It has no screen in it.
package forum

import (
	"fmt"
	"strings"
	"time"

	"github.com/forgeutah/forge-bbs/internal/store"
)

// LobbyRoom is the chat room everyone is in.
const LobbyRoom = "lobby"

// BoardRoom is the key of a board's chat room.
func BoardRoom(slug string) string { return "board:" + slug }

// Tree puts a thread's posts in reading order: the opening post, then each
// reply followed at once by the replies to it, oldest first at every level.
// It returns how deep each one is nested: 0 for the opening post, 1 for a
// reply to the thread, 2 for a reply to that, and so on.
func Tree(posts []*store.Post) ([]*store.Post, []int) {
	if len(posts) == 0 {
		return nil, nil
	}
	known := make(map[int64]bool, len(posts))
	for _, p := range posts {
		known[p.ID] = true
	}
	kids := map[int64][]*store.Post{}
	for _, p := range posts[1:] {
		parent := p.ParentID
		// A reply whose parent is gone, or is itself, hangs off the thread.
		if !known[parent] || parent == p.ID || parent == posts[0].ID {
			parent = 0
		}
		kids[parent] = append(kids[parent], p)
	}
	out, depth := []*store.Post{posts[0]}, []int{0}
	var walk func(parent int64, d int)
	walk = func(parent int64, d int) {
		for _, p := range kids[parent] {
			out, depth = append(out, p), append(depth, d)
			walk(p.ID, d+1)
		}
	}
	walk(0, 1)
	return out, depth
}

// MaxNoteRows caps the notifications list. Notices are already limited to
// the last 30 days and grouped one row to a thread.
const MaxNoteRows = 40

// NoteRow is one line of the notifications list: everything that happened
// for the member in one thread.
type NoteRow struct {
	ThreadID  int64
	Title     string
	BoardSlug string
	Replies   int      // answers to their thread or to a reply of theirs
	Mentions  int      // posts that @mention them
	By        []string // who, newest first, no repeats
	Unread    int
	At        time.Time // the newest of them
	// Post is where to land on opening: the oldest unread one, or the
	// newest if all are read.
	Post int64
}

// Summary says what happened in the thread, in a few words.
func (r NoteRow) Summary() string {
	who := ""
	switch n := len(r.By); {
	case n == 1:
		who = "@" + r.By[0]
	case n == 2:
		who = "@" + r.By[0] + " and @" + r.By[1]
	case n > 2:
		who = fmt.Sprintf("@%s, @%s +%d", r.By[0], r.By[1], n-2)
	}
	var parts []string
	if r.Replies > 0 {
		parts = append(parts, Plural(r.Replies, "reply", "replies"))
	}
	if r.Mentions > 0 {
		parts = append(parts, Plural(r.Mentions, "mention", "mentions"))
	}
	return strings.Join(parts, ", ") + " · " + who
}

// GroupNotices turns notices (newest first) into rows: one per thread, with
// a board's threads kept together so the list reads as a group per board.
// Boards come in order of their newest notice, and so do threads in a board.
func GroupNotices(notices []*store.Notice) (rows []NoteRow, unread int) {
	byThread := map[int64]*NoteRow{}
	var order []int64
	for _, n := range notices {
		r := byThread[n.ThreadID]
		if r == nil {
			r = &NoteRow{ThreadID: n.ThreadID, Title: n.ThreadTitle, BoardSlug: n.BoardSlug, At: n.At, Post: n.PostID}
			byThread[n.ThreadID] = r
			order = append(order, n.ThreadID)
		}
		if n.Mention {
			r.Mentions++
		}
		if n.OnMyThread || n.ToMyReply {
			r.Replies++
		}
		seen := false
		for _, h := range r.By {
			seen = seen || h == n.ByHandle
		}
		if !seen {
			r.By = append(r.By, n.ByHandle)
		}
		if n.Unread {
			r.Unread++
			unread++
			r.Post = n.PostID // notices run newest to oldest, so this ends on the oldest unread
		}
	}
	var boards []string
	inBoard := map[string][]NoteRow{}
	for _, id := range order {
		r := *byThread[id]
		if _, ok := inBoard[r.BoardSlug]; !ok {
			boards = append(boards, r.BoardSlug)
		}
		inBoard[r.BoardSlug] = append(inBoard[r.BoardSlug], r)
	}
	for _, b := range boards {
		rows = append(rows, inBoard[b]...)
	}
	if len(rows) > MaxNoteRows {
		rows = rows[:MaxNoteRows]
	}
	return rows, unread
}

// RankMentions orders the members an @query could mean: handles that start
// with the query before ones where only a later part of the handle or name
// does, and within each the people nearby (near: handles in the thread or
// room) first. Members arrive most recently seen first, and keep that order
// otherwise. The member asking is left out.
func RankMentions(members []*store.Member, near []string, query string, me int64) []*store.Member {
	q := strings.ToLower(query)
	isNear := make(map[string]bool, len(near))
	for _, h := range near {
		isNear[strings.ToLower(h)] = true
	}
	var tiers [4][]*store.Member
	for _, mem := range members {
		if mem.ID == me {
			continue
		}
		h := strings.ToLower(mem.Handle)
		tier := 0
		switch {
		case strings.HasPrefix(h, q):
		case partStarts(h, q) || partStarts(strings.ToLower(mem.Name), q):
			tier = 2
		default:
			continue
		}
		if !isNear[h] {
			tier++
		}
		tiers[tier] = append(tiers[tier], mem)
	}
	var out []*store.Member
	for _, t := range tiers {
		out = append(out, t...)
	}
	return out
}

// partStarts reports whether a part of s after the first starts with q, so
// that "berry" finds clint.berry and Clint Berry.
func partStarts(s, q string) bool {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '.' || r == '_' || r == '-' })
	for i, p := range parts {
		if i > 0 && strings.HasPrefix(p, q) {
			return true
		}
	}
	return false
}

// ThreadMeta is the line under a thread's title in a list.
func ThreadMeta(t *store.Thread) string {
	parts := []string{"@" + t.AuthorHandle}
	switch {
	case t.Answered():
		parts = append(parts, "answered")
	case t.Kind == store.KindQuestion:
		parts = append(parts, "needs an answer")
	case t.Kind == store.KindShow:
		parts = append(parts, "show-and-tell")
	}
	parts = append(parts, Plural(t.Replies, "reply", "replies"))
	return strings.Join(parts, " · ")
}

// Tags splits a comma-separated skill list.
func Tags(s string) []string {
	var out []string
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// OpenTo lists what a member is open to, as "mentor · pair · talk".
func OpenTo(m *store.Member) string {
	var parts []string
	if m.OpenMentor {
		parts = append(parts, "mentor")
	}
	if m.OpenPair {
		parts = append(parts, "pair")
	}
	if m.OpenTalk {
		parts = append(parts, "talk")
	}
	return strings.Join(parts, " · ")
}

// Helpers counts the people in list who can help with something me says
// they are learning, and how many of those are open to mentoring.
func Helpers(me *store.Member, list []*store.Member) (helpers, mentors int) {
	learning := Tags(me.Learning)
	for _, m := range list {
		if m.ID == me.ID {
			continue
		}
		match := false
		for _, want := range learning {
			for _, have := range Tags(m.Helps) {
				match = match || want == have
			}
		}
		if match {
			helpers++
			if m.OpenMentor {
				mentors++
			}
		}
	}
	return helpers, mentors
}

// ChatDraft turns a run of chat messages into the title and body of a post,
// for "make this a post". label is the room's name as people see it.
func ChatDraft(label string, msgs []*store.ChatMessage) (title, body string) {
	if len(msgs) == 0 {
		return "", ""
	}
	var b strings.Builder
	b.WriteString("From chat in " + label + ":\n\n")
	for _, m := range msgs {
		fmt.Fprintf(&b, "@%s: %s\n", m.AuthorHandle, m.Body)
	}
	title = msgs[0].Body
	if len(title) > 80 {
		title = title[:80]
	}
	return title, b.String()
}

// Ago renders a compact relative time: now, 5m, 2h, 3d, 2w.
func Ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 14*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	default:
		return fmt.Sprintf("%dw", int(d.Hours()/(24*7)))
	}
}

// Plural is "1 reply" or "3 replies".
func Plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
