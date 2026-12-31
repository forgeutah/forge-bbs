package tui

import (
	"fmt"
	"image"
	"math"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/forgeutah/forge-bbs/internal/forum"
	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

const (
	focusBoards = iota
	focusList
)

type threadsView struct {
	// boards is every board. The column down the left shows only the ones
	// the member has joined (see side); the directory shows them all.
	boards []*store.Board
	bi     int
	// dir is the all-boards directory, opened with b. di is its cursor.
	dir bool
	di  int
	// mode is what list holds: a board's threads, the feed, or
	// notifications. notes lines up with list when it is notifications.
	mode  int
	list  []*store.Thread
	notes []noteRow
	ti    int
	focus int
	// noteRows is the latest notifications, and unseen how many of the
	// posts behind them are unread. Kept current whatever is on screen.
	noteRows []noteRow
	unseen   int

	// listScroll is how many lines of the list's cards are above the
	// screen. listPreviews are what the links in the listed posts lead to,
	// by thread.
	listScroll   int
	listPreviews map[int64][]*store.Preview

	open *store.Thread
	// all is every post in the open thread, oldest first.
	all []*store.Post
	// roots are the replies stepped into, outermost first: the screen shows
	// the last one and what is under it. Empty shows the whole thread.
	roots []int64
	// posts is what is on screen, in reading order: each reply is followed
	// by the replies to it. depth is how far each one is nested, and folded
	// how many replies under it are tucked away (see foldDepth).
	posts  []*store.Post
	depth  []int
	folded []int
	pi     int
	scroll int
	// reserve is how many rows at the bottom the inline reply box is using.
	reserve int
	// deleting is what D has just asked about: a post's id, or a thread's
	// as a negative number. The next D deletes it; any other key clears
	// this. See askDelete.
	deleting int64
	// titleEnd is the line after the title in the open thread's lines, as
	// last laid out. Zero when the opening post is not among them.
	titleEnd int

	// previews are what the links in the open thread's posts lead to, by
	// post.
	previews map[int64][]*store.Preview
	// pics are the pictures this session has drawn, decoded, by name:
	// the list's and the open thread's.
	pics map[string]image.Image
}

func (t *threadsView) board() *store.Board {
	if t.bi < 0 || t.bi >= len(t.boards) {
		return nil
	}
	return t.boards[t.bi]
}

// side is which boards the left column lists, as indexes into boards: the
// ones the member has joined, plus the one on screen if they are only
// looking at it.
func (t *threadsView) side() []int {
	var out []int
	for i, b := range t.boards {
		if b.Joined || (i == t.bi && t.mode == viewBoard) {
			out = append(out, i)
		}
	}
	return out
}

func (t *threadsView) current() *store.Thread {
	if t.ti < 0 || t.ti >= len(t.list) {
		return nil
	}
	return t.list[t.ti]
}

func (t *threadsView) post() *store.Post {
	if t.pi < 0 || t.pi >= len(t.posts) {
		return nil
	}
	return t.posts[t.pi]
}

// selectPost puts the cursor on the post with this id, if it is there.
func (t *threadsView) selectPost(id int64) {
	for i, p := range t.posts {
		if p.ID == id {
			t.pi = i
		}
	}
}

// foldedAt is how many replies are tucked away under the selected post.
func (t *threadsView) foldedAt() int {
	if t.pi < 0 || t.pi >= len(t.folded) {
		return 0
	}
	return t.folded[t.pi]
}

// root is the reply the screen is stepped into, or 0 for the whole thread.
func (t *threadsView) root() int64 {
	if len(t.roots) == 0 {
		return 0
	}
	return t.roots[len(t.roots)-1]
}

// rebuild lays out what is on screen from all and roots.
func (t *threadsView) rebuild() {
	t.posts, t.depth, t.folded = subTree(t.all, t.root(), foldDepth)
	if len(t.posts) == 0 && len(t.roots) > 0 {
		// The reply stepped into is gone: fall back to the whole thread.
		t.roots = nil
		t.posts, t.depth, t.folded = subTree(t.all, 0, foldDepth)
	}
	t.pi = clamp(t.pi, 0, max(len(t.posts)-1, 0))
}

// reveal puts the cursor on a post, stepping into the folded replies above
// it as far as it takes to get the post on screen.
func (t *threadsView) reveal(id int64) {
	parent := make(map[int64]int64, len(t.all))
	for _, p := range t.all {
		parent[p.ID] = p.ParentID
	}
	if _, ok := parent[id]; !ok {
		return
	}
	for range t.all {
		shown := make(map[int64]int, len(t.posts))
		for i, p := range t.posts {
			shown[p.ID] = i
		}
		if _, ok := shown[id]; ok {
			break
		}
		// Step into the nearest reply above it that is on screen and has
		// replies folded away. If there is none, the post is outside the
		// reply the screen is stepped into: start again from the top.
		at, stepped := parent[id], false
		for at != 0 {
			if i, ok := shown[at]; ok {
				if t.folded[i] > 0 {
					t.roots, stepped = append(t.roots, at), true
				}
				break
			}
			at = parent[at]
		}
		if !stepped {
			if len(t.roots) == 0 {
				return
			}
			t.roots = nil
		}
		t.rebuild()
	}
	t.selectPost(id)
}

func (t *threadsView) update(a *App, msg tea.KeyPressMsg) tea.Cmd {
	// A delete that was asked about stands for one key only.
	if msg.String() != "D" {
		t.deleting = 0
	}
	if t.open != nil {
		return t.updateOpen(a, msg)
	}
	if t.dir {
		return t.updateDir(a, msg)
	}
	key := msg.String()
	switch key {
	case "q":
		return tea.Quit
	case "b":
		t.openDir(a)
		return nil
	case "m":
		if t.mode != viewBoard {
			t.markListRead(a)
		} else if b := t.board(); b != nil {
			t.markRead(a, b)
		}
		return nil
	case "M":
		t.markRead(a, nil)
		return nil
	case "n":
		if t.mode != viewBoard {
			a.say("a post starts on a board: pick one on the left, then n")
			return nil
		}
		if b := t.board(); b != nil {
			a.compose = newThreadComposer(a, b, "", "")
			return a.compose.focus()
		}
	}
	if t.focus == focusBoards {
		switch key {
		case "j", "down":
			t.moveBoard(a, 1)
		case "k", "up":
			t.moveBoard(a, -1)
		case "enter", "l", "right", "tab":
			if len(t.list) > 0 {
				t.focus = focusList
			}
		case "space":
			if b := t.board(); b != nil && t.mode == viewBoard {
				a.fail(a.st.SetJoined(a.ctx, b.ID, a.me.ID, !b.Joined))
				a.reloadBoards()
				a.chat.buildRooms(t.boards)
				if b.Joined {
					a.say("left %s", b.Slug)
				} else {
					a.say("joined %s", b.Slug)
				}
			}
		}
		return nil
	}
	switch key {
	case "y":
		return a.copyLink("")
	case "D":
		a.askDelete()
	case "j", "down":
		t.moveCard(a, 1)
	case "k", "up":
		t.moveCard(a, -1)
	case "h", "left", "esc", "shift+tab":
		t.focus = focusBoards
	case "enter", "l", "right":
		if cur := t.current(); cur != nil {
			// From notifications, land on the post that is the news.
			var land int64
			if t.mode == viewNotes && t.ti < len(t.notes) {
				land = t.notes[t.ti].Post
			}
			t.open, t.pi, t.scroll, t.roots = cur, 0, 0, nil
			a.reloadPosts()
			if land != 0 {
				t.reveal(land)
				t.keepVisible(a)
			}
			a.reloadBoards()
		}
	}
	return nil
}

// sideAt is where the left column's cursor is, and how many stops it has.
func (t *threadsView) sideAt() (at, n int) {
	stops := t.sideStops()
	for i, s := range stops {
		if s.mode == t.mode && (s.mode != viewBoard || s.bi == t.bi) {
			at = i
		}
	}
	return at, len(stops)
}

func (t *threadsView) moveBoard(a *App, d int) {
	stops := t.sideStops()
	at, _ := t.sideAt()
	next := stops[clamp(at+d, 0, len(stops)-1)]
	if next == stops[at] {
		return
	}
	t.mode, t.ti = next.mode, 0
	if next.mode == viewBoard {
		t.bi = next.bi
	}
	a.reloadThreads()
}

// openDir shows the all-boards directory, with the cursor on the board
// that was on screen.
func (t *threadsView) openDir(a *App) {
	t.closeThread()
	t.dir, t.di = true, t.bi
	a.reloadBoards()
}

// markRead marks every thread on b read, or on every board when b is nil.
func (t *threadsView) markRead(a *App, b *store.Board) {
	var id int64
	what := "every board"
	if b != nil {
		id, what = b.ID, b.Slug
	}
	if err := a.st.MarkBoardRead(a.ctx, id, a.me.ID); err != nil {
		a.fail(err)
		return
	}
	a.reloadBoards()
	a.reloadNotices()
	a.reloadThreads()
	a.say("marked %s read", what)
}

// updateDir handles keys in the all-boards directory.
func (t *threadsView) updateDir(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "q", "esc", "b", "left", "backspace":
		t.dir = false
	case "j", "down":
		t.di = clamp(t.di+1, 0, len(t.boards)-1)
	case "k", "up":
		t.di = clamp(t.di-1, 0, len(t.boards)-1)
	case "g", "home":
		t.di = 0
	case "G", "end":
		t.di = len(t.boards) - 1
	case "m":
		if t.di < len(t.boards) {
			t.markRead(a, t.boards[t.di])
		}
	case "M":
		t.markRead(a, nil)
	case "space", "x":
		if t.di < len(t.boards) {
			b := t.boards[t.di]
			if err := a.st.SetJoined(a.ctx, b.ID, a.me.ID, !b.Joined); err != nil {
				a.fail(err)
				break
			}
			a.reloadBoards()
			a.chat.buildRooms(t.boards)
			if b.Joined {
				a.say("left %s", b.Slug)
			} else {
				a.say("joined %s. its chat room is on the chat tab", b.Slug)
			}
		}
	case "enter", "l", "right":
		if t.di < len(t.boards) {
			t.dir, t.mode, t.bi, t.ti = false, viewBoard, t.di, 0
			a.reloadThreads()
			t.focus = focusBoards
			if len(t.list) > 0 {
				t.focus = focusList
			}
		}
	}
	return nil
}

// viewDir is the all-boards directory: one row per board with a checkbox
// for the ones the member is in.
func (t *threadsView) viewDir(a *App) (string, []hint, string) {
	h := a.bodyH()
	pw := 0
	if a.w >= 104 {
		pw = 34
	}
	lw := a.w
	if pw > 0 {
		lw = a.w - pw - 1
	}
	now := a.now()

	joined := 0
	for _, b := range t.boards {
		if b.Joined {
			joined++
		}
	}
	// Columns: cursor, checkbox, board, about, then three right-aligned numbers.
	const boxW, nameW, memW, newW, lastW = 4, 16, 9, 6, 7
	aboutW := max(lw-1-boxW-nameW-memW-newW-lastW-1, 0)
	right := func(s string, w int) string { return strings.Repeat(" ", max(w-lipWidth(s), 0)) + s }

	ll := []string{
		" " + sStrong.Render("boards") + sDim.Render(fmt.Sprintf(" · %d · you are in %d", len(t.boards), joined)),
		"",
		" " + sLabel.Render(fit("", boxW)+fit("BOARD", nameW)+fit("ABOUT", aboutW)+right("MEMBERS", memW)+right("NEW", newW)+right("LAST", lastW)),
		sLine.Render(strings.Repeat("─", lw)),
	}
	rows := max(h-len(ll)-1, 1)
	first := clamp(t.di-rows+1, 0, max(len(t.boards)-rows, 0))
	for i := first; i < len(t.boards) && i < first+rows; i++ {
		b := t.boards[i]
		box, name := sDim.Render(fit("[ ]", boxW)), sText.Render(fit(b.Slug, nameW))
		if b.Joined {
			box, name = sGreen.Render(fit("[x]", boxW)), sStrong.Render(fit(b.Slug, nameW))
		}
		fresh := sDim.Render(right("·", newW))
		if b.Unread > 0 {
			fresh = sFlame.Render(right(fmt.Sprintf("%d", b.Unread), newW))
		}
		last := "·"
		if !b.LastPostAt.IsZero() {
			last = ago(b.LastPostAt, now)
		}
		line := box + name + sDim.Render(fit(b.About, max(aboutW-1, 0))+" ") +
			sText.Render(right(fmt.Sprintf("%d", b.Members), memW)) + fresh + sDim.Render(right(last, lastW))
		if i == t.di {
			ll = append(ll, cursorRow(line, lw))
		} else {
			ll = append(ll, " "+line)
		}
	}
	cols := [][]string{column(ll, lw, h)}

	where := "boards"
	if t.di < len(t.boards) {
		b := t.boards[t.di]
		where = "boards › " + b.Slug
		if pw > 0 {
			state := "not joined"
			if b.Joined {
				state = "joined"
			}
			pl := []string{" " + sStrong.Render(b.Slug), " " + sDim.Render(plural(b.Members, "member", "members")+" · "+state), ""}
			for _, l := range wrap(b.About, pw-2) {
				pl = append(pl, " "+sText.Render(l))
			}
			pl = append(pl, "", " "+sLabel.Render("POSTS"))
			switch {
			case b.LastPostAt.IsZero():
				pl = append(pl, " "+sDim.Render("none yet"))
			case b.Unread > 0:
				pl = append(pl, " "+sFlame.Render(fmt.Sprintf("%d new", b.Unread))+sDim.Render(" · last activity "+ago(b.LastPostAt, now)))
			default:
				pl = append(pl, " "+sDim.Render("last activity "+ago(b.LastPostAt, now)))
			}
			pl = append(pl, "", " "+sLabel.Render("ROOM"))
			room := b.Slug + " chat opens on the chat tab when you join."
			if b.Joined {
				room = b.Slug + " chat is on the chat tab."
			}
			for _, l := range wrap(room, pw-2) {
				pl = append(pl, " "+sDim.Render(l))
			}
			pl = append(pl, "")
			for _, l := range wrap("Joined boards sit down the left of the posts screen. You can read and post on any board without joining.", pw-2) {
				pl = append(pl, " "+sDim.Render(l))
			}
			cols = append(cols, column(pl, pw, h))
		}
	}
	hints := []hint{{"j/k", "move"}, {"space", "join or leave"}, {"enter", "open board"}, {"m", "mark read"}, {"q", "back"}}
	return joinCols(h, cols...), hints, where
}

func (t *threadsView) updateOpen(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "q", "esc", "left", "h", "backspace":
		if n := len(t.roots); n > 0 {
			// Back up one level, onto the reply that was stepped into.
			from := t.roots[n-1]
			t.roots = t.roots[:n-1]
			t.rebuild()
			t.selectPost(from)
			t.scroll = 0
			t.keepVisible(a)
			break
		}
		t.closeThread()
		a.reloadThreads()
	case "enter", "l", "right":
		// Step into the replies folded away under the selected one.
		if p := t.post(); p != nil && t.foldedAt() > 0 {
			t.roots = append(t.roots, p.ID)
			t.rebuild()
			t.pi, t.scroll = min(1, len(t.posts)-1), 0
			t.keepVisible(a)
		}
	case "y":
		return a.copyLink("")
	case "D":
		a.askDelete()
	case "j", "down":
		t.movePost(a, 1)
	case "k", "up":
		t.movePost(a, -1)
	case "g", "home":
		// To the very top and the very bottom, of a post taller than the
		// screen too.
		t.pi, t.scroll = 0, 0
		t.keepVisible(a)
	case "G", "end":
		t.pi, t.scroll = len(t.posts)-1, math.MaxInt32
		t.keepVisible(a)
	case "r", "R":
		// r answers the selected post, so replies can chain as deep as the
		// conversation goes. R answers the thread wherever the cursor is.
		var to *store.Post
		if p := t.post(); msg.String() == "r" && p != nil && len(t.all) > 0 && p.ID != t.all[0].ID {
			if p.Deleted {
				a.say("%s", msgGone)
				return nil
			}
			to = p
		}
		a.compose = newReplyComposer(a, t.open, to)
		t.reserve = a.compose.rows()
		t.keepVisible(a)
		return a.compose.focus()
	case "+", "=":
		if p := t.post(); p != nil && !p.Deleted {
			if err := a.st.ToggleHelpful(a.ctx, p.ID, a.me.ID); err != nil {
				a.fail(err)
				break
			}
			a.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: t.open.BoardID, ThreadID: t.open.ID, MemberID: a.me.ID})
			a.reloadPosts()
		}
	}
	return nil
}

// ------------------------------------------------------------------ views

func glyph(t *store.Thread) string {
	switch {
	case t.Unread:
		return sFlame.Render("●")
	case t.Kind == store.KindShow:
		return sCyan.Render("◆")
	case t.Kind == store.KindQuestion:
		return sAmber.Render("?")
	}
	return sDim.Render("·")
}

func threadMeta(t *store.Thread) string { return forum.ThreadMeta(t) }

func (t *threadsView) view(a *App) (string, []hint, string) {
	if t.open != nil {
		return t.viewOpen(a)
	}
	if t.dir {
		return t.viewDir(a)
	}
	h := a.bodyH()
	bw := listBoards
	lw, _ := t.listDims(a)

	// Left column: the feed and notifications, then the member's boards.
	sideRow := func(name string, count int, here, bright bool) string {
		c := ""
		if count > 0 {
			c = fmt.Sprintf("%d", count)
		}
		label := fit(" "+name, bw-1-len(c)-1)
		switch {
		case here && t.focus == focusBoards:
			return cursorRow(sStrong.Render(label)+sFlame.Render(c)+" ", bw)
		case here:
			return sFlame.Render("▌") + sStrong.Render(label) + sFlame.Render(c) + " "
		case bright:
			return " " + sText.Render(label) + sFlame.Render(c) + " "
		}
		return " " + sDim.Render(label) + sFlame.Render(c) + " "
	}
	bl := []string{
		sideRow("your feed", t.feedUnread(), t.mode == viewFeed, true),
		sideRow("notifications", t.unseen, t.mode == viewNotes, true),
		"",
		" " + sLabel.Render("YOUR BOARDS"),
	}
	for _, i := range t.side() {
		b := t.boards[i]
		bl = append(bl, sideRow(b.Slug, b.Unread, t.mode == viewBoard && i == t.bi, b.Joined))
	}
	bl = append(bl, "", " "+sStrong.Render("b")+sDim.Render(" all boards"))

	// Thread list.
	var ll []string
	title := ""
	empty := []string{"No posts here yet.", "Press n to start the first one."}
	switch t.mode {
	case viewFeed:
		title = "your feed"
		ll = append(ll, between(" "+sStrong.Render("your feed"), sDim.Render(plural(len(t.list), "post", "posts")+" "), lw),
			" "+sDim.Render(fit("Posts on your boards, newest first.", lw-2)),
			sLine.Render(strings.Repeat("─", lw)))
		empty = []string{"Nothing on your boards yet.", "Press b to see every board and join more."}
	case viewNotes:
		title = "notifications"
		state := "nothing new"
		if t.unseen > 0 {
			state = fmt.Sprintf("%d new", t.unseen)
		}
		ll = append(ll, between(" "+sStrong.Render("notifications"), sDim.Render(state+" "), lw),
			" "+sDim.Render(fit("Replies to you, and @mentions.", lw-2)),
			sLine.Render(strings.Repeat("─", lw)))
		empty = []string{"Nothing for you yet.", "Replies to what you write, and @mentions, show up here."}
	default:
		if b := t.board(); b != nil {
			title = b.Slug
			state := "not joined"
			if b.Joined {
				state = "joined"
			}
			ll = append(ll, between(" "+sStrong.Render(b.Slug)+sDim.Render("  "+plural(b.Members, "member", "members")), sDim.Render(state+" "), lw))
			ll = append(ll, " "+sDim.Render(fit(b.About, lw-2)))
			ll = append(ll, sLine.Render(strings.Repeat("─", lw)))
		}
	}
	if len(t.list) == 0 {
		ll = append(ll, "", " "+sDim.Render(empty[0]), " "+sDim.Render(empty[1]))
	}
	if t.mode != viewNotes {
		// Cards, as many lines of them as fit, from where the list is
		// scrolled to.
		lines, _, shots := t.cards(a, lw)
		top, room := len(ll), h-2-len(ll)
		from := min(t.listScroll, len(lines))
		to := min(from+room, len(lines))
		if len(t.list) > 0 {
			ll = append(ll, lines[from:to]...)
			a.shots = t.place(a, shots, bw+1, bodyTop+top, from, lw, to-from)
		}
	}
	now := a.now()
	inNotes := t.mode == viewNotes && len(t.notes) == len(t.list)
	// Notifications are grouped by board: a heading where the board changes.
	heading := func(i int) (string, bool) {
		if !inNotes {
			return "", false
		}
		slug := t.notes[i].BoardSlug
		fresh := 0
		for _, r := range t.notes {
			if r.BoardSlug == slug {
				fresh += r.Unread
			}
		}
		h := " " + sLabel.Render(strings.ToUpper(slug))
		if fresh > 0 {
			h += sFlame.Render(fmt.Sprintf("  %d new", fresh))
		}
		return h, i == 0 || t.notes[i-1].BoardSlug != slug
	}
	height := func(i int) int {
		if _, starts := heading(i); starts {
			return 4
		}
		return 3
	}
	// Show as many rows above the cursor as fit, so it is never off screen.
	// One row is kept back for a heading on a group that starts above the
	// first row shown.
	avail := h - 2 - len(ll) - 1
	first := clamp(t.ti, 0, max(len(t.list)-1, 0))
	for used := 0; first > 0; first-- {
		if used += height(first); used+height(first-1) > avail {
			break
		}
	}
	for i := first; t.mode == viewNotes && i < len(t.list) && len(ll) < h-2; i++ {
		th := t.list[i]
		if head, starts := heading(i); starts || (inNotes && i == first) {
			ll = append(ll, head)
		}
		// The time is when it was started, which is what the list is in order of.
		at, mark, meta, bold := th.CreatedAt, glyph(th), threadMeta(th), th.Unread
		switch {
		case inNotes:
			r := t.notes[i]
			at, meta, bold = r.At, r.Summary(), r.Unread > 0
			mark = sDim.Render("·")
			if bold {
				mark = sFlame.Render("●")
			}
		case t.mode == viewFeed:
			meta = th.BoardSlug + " · " + meta
		}
		style := sText
		if bold || i == t.ti {
			style = sStrong
		}
		line1 := between(mark+" "+style.Render(th.Title), sDim.Render(ago(at, now)+" "), lw-1)
		line2 := sDim.Render(fit("  "+meta, lw-1))
		if i == t.ti && t.focus == focusList {
			ll = append(ll, cursorRow(line1, lw), cursorRow(line2, lw))
		} else {
			ll = append(ll, " "+line1, " "+line2)
		}
		ll = append(ll, sLine.Render(strings.Repeat("─", lw)))
	}
	// Legend pinned to the bottom of the list.
	for len(ll) < h-2 {
		ll = append(ll, "")
	}
	legend := " " + sFlame.Render("●") + sDim.Render(" new  ") + sAmber.Render("?") + sDim.Render(" question  ") + sCyan.Render("◆") + sDim.Render(" show")
	if inNotes {
		legend = " " + sFlame.Render("●") + sDim.Render(" new  · read, kept for 30 days  ") + sStrong.Render("m") + sDim.Render(" mark all read")
	}
	ll = append(ll[:h-2], sLine.Render(strings.Repeat("─", lw)), legend)

	cols := [][]string{column(bl, bw, h), column(ll, lw, h)}

	hints := []hint{{"j/k", "move"}, {"enter", "open"}, {"n", "new post"}, {"b", "all boards"}, {"m", "mark read"}}
	if t.focus == focusList && len(a.selectedLinks()) > 0 {
		hints = append(hints, hint{"y", "copy link"})
	}
	if cur := t.current(); t.focus == focusList && t.mode != viewNotes && cur != nil && (cur.AuthorID == a.me.ID || a.me.CanModerate()) {
		hints = append(hints, hint{"D", "delete"})
	}
	if t.focus == focusBoards {
		hints = append(hints, hint{"space", "join/leave"})
	} else {
		hints = append(hints, hint{"h", "your boards"})
	}
	hints = append(hints, hint{"?", "help"}, hint{"q", "quit"})
	return joinCols(h, cols...), hints, title
}

// threadTree puts a thread's posts in reading order: the opening post, then
// each reply followed at once by the replies to it, oldest first at every
// level. It returns how deep each one is nested: 0 for the opening post, 1
// for a reply to the thread, 2 for a reply to that, and so on.
func threadTree(posts []*store.Post) ([]*store.Post, []int) { return forum.Tree(posts) }

// maxIndent is the most a nested reply is pushed right, in columns.
const maxIndent = 16

// foldDepth is how many levels of replies are shown under the post at the
// top of the screen. Replies deeper than that are folded into a "more
// replies" line under the last one shown; enter steps into them, and the
// count starts again from there.
const foldDepth = 4

func (t *threadsView) closeThread() {
	t.open, t.all, t.roots, t.posts, t.depth, t.folded = nil, nil, nil, nil, nil, nil
	t.previews = nil
}

// subTree is threadTree for part of a thread: the post root and what is
// under it (the whole thread when root is 0), no more than limit levels
// deep. folded says how many replies under each post were left out.
func subTree(all []*store.Post, root int64, limit int) (posts []*store.Post, depth, folded []int) {
	if len(all) == 0 {
		return nil, nil, nil
	}
	known := make(map[int64]*store.Post, len(all))
	for _, p := range all {
		known[p.ID] = p
	}
	kids := map[int64][]*store.Post{}
	for _, p := range all[1:] {
		parent := p.ParentID
		// A reply whose parent is gone, or is itself, hangs off the thread.
		if known[parent] == nil || parent == p.ID || parent == all[0].ID {
			parent = 0
		}
		kids[parent] = append(kids[parent], p)
	}
	var count func(id int64) int
	count = func(id int64) int {
		n := len(kids[id])
		for _, k := range kids[id] {
			n += count(k.ID)
		}
		return n
	}
	var walk func(parent int64, d int)
	walk = func(parent int64, d int) {
		for _, p := range kids[parent] {
			posts, depth, folded = append(posts, p), append(depth, d), append(folded, 0)
			if d >= limit {
				folded[len(folded)-1] = count(p.ID)
				continue
			}
			walk(p.ID, d+1)
		}
	}
	top := all[0]
	if root != 0 {
		if top = known[root]; top == nil || root == all[0].ID {
			return nil, nil, nil
		}
	}
	posts, depth, folded = []*store.Post{top}, []int{0}, []int{0}
	if root == 0 {
		walk(0, 1)
	} else {
		walk(root, 1)
	}
	return posts, depth, folded
}

// layout renders the open thread into lines and records where each post
// starts, so the selected post can be scrolled into view.
func (t *threadsView) layout(a *App, w int) (lines []string, starts []int) {
	lines, starts, _ = t.layoutShots(a, w)
	return lines, starts
}

// layoutShots is layout, and also where the pictures in the thread go.
func (t *threadsView) layoutShots(a *App, w int) (lines []string, starts []int, shots []shot) {
	now := a.now()
	t.titleEnd = 0
	inner := min(w-4, 100)
	if len(t.roots) > 0 && len(t.posts) > 0 {
		// Stepped into a reply: say so, and how to get back.
		lines = append(lines, "  "+sDim.Render(fit("↰ replies under @"+t.posts[0].AuthorHandle+"'s reply · h goes back up", inner)))
	}
	for i, p := range t.posts {
		starts = append(starts, len(lines))
		mark := "  "
		if i == t.pi {
			mark = sFlame.Render("▌") + " "
		}
		head := sCyan.Render("@"+p.AuthorHandle) + sDim.Render(" · "+ago(p.CreatedAt, now))
		if p.Deleted {
			// A reply that is gone, kept as a place for the replies
			// under it.
			head = sDim.Render("[deleted] · " + ago(p.CreatedAt, now))
		}
		if p.Helpful > 0 {
			word := plural(p.Helpful, "person", "people")
			head += sDim.Render("  · " + word + " found this helpful")
		}
		if p.MarkedByMe {
			head += sGreen.Render(" (you)")
		}
		d := 0
		if i < len(t.depth) {
			d = t.depth[i]
		}
		indent := strings.Repeat(" ", clamp(2*d, 0, min(maxIndent, max(inner-30, 0))))
		lines = append(lines, mark+indent+head)
		if i == 0 && len(t.roots) == 0 {
			// The opening post reads as a post does anywhere: who and
			// when, then its title, then what it says.
			for _, l := range wrap(t.open.Title, inner) {
				lines = append(lines, mark+sStrong.Render(l))
			}
			t.titleEnd = len(lines)
			lines = append(lines, mark)
		}
		for _, l := range renderBody(p.Body, inner-len(indent)) {
			lines = append(lines, mark+indent+l)
		}
		if list := t.previews[p.ID]; len(list) > 0 {
			// The mark is two cells wide, whichever one it is.
			more, placed := t.previewLines(a, list, inner-len(indent), shotRows)
			for _, s := range placed {
				s.line += len(lines)
				s.col += 2 + len(indent)
				shots = append(shots, s)
			}
			for _, l := range more {
				lines = append(lines, mark+indent+l)
			}
		}
		if i < len(t.folded) && t.folded[i] > 0 {
			more := sFlame.Render("▸ "+plural(t.folded[i], "more reply", "more replies")) + sDim.Render(" · enter to open")
			lines = append(lines, mark+indent+"  "+more)
		}
		// A faint rule between posts; nothing under the last one.
		if i < len(t.posts)-1 {
			lines = append(lines, sLine.Render(strings.Repeat("─", w)))
		} else {
			lines = append(lines, "")
		}
	}
	return lines, starts, shots
}

func (t *threadsView) dims(a *App) (mainW, railW, viewH int) {
	railW = 0
	if a.w >= 96 {
		railW = 32
	}
	mainW = a.w
	if railW > 0 {
		mainW = a.w - railW - 1
	}
	return mainW, railW, max(a.bodyH()-t.reserve-3, 1)
}

// keepVisible adjusts scroll so the selected post is on screen.
func (t *threadsView) keepVisible(a *App) {
	if t.open == nil {
		return
	}
	mainW, _, viewH := t.dims(a)
	lines, starts := t.layout(a, mainW)
	if t.pi >= len(starts) {
		return
	}
	t.scroll = settle(t.scroll, starts[t.pi], itemEnd(starts, t.pi, len(lines)), len(lines), viewH)
}

// movePost is j and k in an open thread: to the next reply, or, when the
// selected one is taller than the screen, further through it first.
func (t *threadsView) movePost(a *App, d int) {
	mainW, _, viewH := t.dims(a)
	lines, starts := t.layout(a, mainW)
	if t.pi < len(starts) {
		if to, ok := stepIn(d, t.scroll, starts[t.pi], itemEnd(starts, t.pi, len(lines)), viewH); ok {
			t.scroll = to
			return
		}
	}
	t.pi = clamp(t.pi+d, 0, len(t.posts)-1)
	t.keepVisible(a)
}

func (t *threadsView) viewOpen(a *App) (string, []hint, string) {
	h := max(a.bodyH()-t.reserve, 4)
	mainW, railW, viewH := t.dims(a)
	th := t.open

	state := plural(th.Replies, "reply", "replies")
	if th.Kind == store.KindQuestion {
		state = sAmber.Render("? question") + sDim.Render(" · "+state)
	} else {
		state = sDim.Render(state)
	}
	lines, _, shots := t.layoutShots(a, mainW)
	// The title is the opening post's second line. The top line names the
	// board, and carries the title only once that has scrolled away, or
	// when the replies on screen are a step inside the thread.
	crumb := " " + sDim.Render(th.BoardSlug)
	if t.scroll >= t.titleEnd {
		crumb = " " + sDim.Render(th.BoardSlug+" › ") + sStrong.Render(th.Title)
	}
	ml := []string{
		between(crumb, state+" ", mainW),
		sLine.Render(strings.Repeat("─", mainW)),
	}
	end := min(t.scroll+viewH, len(lines))
	ml = append(ml, lines[min(t.scroll, len(lines)):end]...)
	// The thread's lines start under the title and its rule.
	a.shots = t.place(a, shots, 0, bodyTop+2, t.scroll, mainW, max(end-t.scroll, 0))
	for len(ml) < h-1 {
		ml = append(ml, "")
	}
	more := ""
	if end < len(lines) {
		more = sDim.Render(" ↓ more below")
	}
	ml = append(ml, more)

	cols := [][]string{column(ml, mainW, h)}
	if railW > 0 {
		rl := []string{" " + sLabel.Render("ACTIONS")}
		back := "back to board"
		if len(t.roots) > 0 {
			back = "back up a level"
		}
		for _, k := range [][2]string{{"r", "reply to selected"}, {"R", "reply to original post (OP)"}, {"+", "mark helpful"}, {"y", "copy a link"}, {"h", back}} {
			rl = append(rl, " "+sStrong.Render(k[0])+"  "+sText.Render(k[1]))
		}
		rl = append(rl, "", " "+sLabel.Render("IN THIS POST"))
		seen := map[string]bool{}
		for _, p := range t.posts {
			if !p.Deleted && !seen[p.AuthorHandle] {
				seen[p.AuthorHandle] = true
				rl = append(rl, " "+sCyan.Render("@"+p.AuthorHandle)+" "+sDim.Render(fit(p.AuthorHelps, max(railW-len(p.AuthorHandle)-4, 0))))
			}
		}
		rl = append(rl, "")
		for _, l := range wrap("Replies stay open. Answering a week later is normal here.", railW-2) {
			rl = append(rl, " "+sDim.Render(l))
		}
		cols = append(cols, column(rl, railW, h))
	}
	hints := []hint{{"j/k", "next reply"}, {"r", "reply to this"}, {"R", "reply to OP"}, {"+", "helpful"}, {"h", "back"}}
	if len(a.selectedLinks()) > 0 {
		hints = append(hints[:4:4], hint{"y", "copy link"}, hint{"h", "back"})
	}
	if a.me.CanDelete(t.post()) {
		hints = append(hints[:len(hints)-1:len(hints)-1], hint{"D", "delete"}, hint{"h", "back"})
	}
	if n := t.foldedAt(); n > 0 {
		hints = append([]hint{{"enter", "open " + plural(n, "more reply", "more replies")}}, hints...)
	}
	return joinCols(h, cols...), hints, th.BoardSlug + " › " + th.Title
}
