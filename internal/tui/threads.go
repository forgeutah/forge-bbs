package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

const (
	focusBoards = iota
	focusList
)

type threadsView struct {
	boards []*store.Board
	bi     int
	list   []*store.Thread
	ti     int
	focus  int

	preview []*store.Post

	open   *store.Thread
	posts  []*store.Post
	pi     int
	scroll int
	// reserve is how many rows at the bottom the inline reply box is using.
	reserve int
}

func (t *threadsView) board() *store.Board {
	if t.bi < 0 || t.bi >= len(t.boards) {
		return nil
	}
	return t.boards[t.bi]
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

func (t *threadsView) update(a *App, msg tea.KeyPressMsg) tea.Cmd {
	if t.open != nil {
		return t.updateOpen(a, msg)
	}
	key := msg.String()
	switch key {
	case "q":
		return tea.Quit
	case "n":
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
			if b := t.board(); b != nil {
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
	case "j", "down":
		t.ti = clamp(t.ti+1, 0, len(t.list)-1)
		a.reloadPreview()
	case "k", "up":
		t.ti = clamp(t.ti-1, 0, len(t.list)-1)
		a.reloadPreview()
	case "h", "left", "esc", "shift+tab":
		t.focus = focusBoards
	case "enter", "l", "right":
		if cur := t.current(); cur != nil {
			t.open, t.pi, t.scroll = cur, 0, 0
			a.reloadPosts()
			a.reloadBoards()
		}
	}
	return nil
}

func (t *threadsView) moveBoard(a *App, d int) {
	next := clamp(t.bi+d, 0, len(t.boards)-1)
	if next == t.bi {
		return
	}
	t.bi, t.ti = next, 0
	a.reloadThreads()
}

func (t *threadsView) updateOpen(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "q", "esc", "left", "backspace":
		t.open, t.posts = nil, nil
		a.reloadThreads()
	case "j", "down":
		t.pi = clamp(t.pi+1, 0, len(t.posts)-1)
		t.keepVisible(a)
	case "k", "up":
		t.pi = clamp(t.pi-1, 0, len(t.posts)-1)
		t.keepVisible(a)
	case "g", "home":
		t.pi = 0
		t.keepVisible(a)
	case "G", "end":
		t.pi = len(t.posts) - 1
		t.keepVisible(a)
	case "r":
		a.compose = newReplyComposer(a, t.open)
		t.reserve = a.compose.rows()
		t.pi = len(t.posts) - 1
		t.keepVisible(a)
		return a.compose.focus()
	case "h":
		if p := t.post(); p != nil {
			if err := a.st.ToggleHelpful(a.ctx, p.ID, a.me.ID); err != nil {
				a.fail(err)
				break
			}
			a.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: t.open.BoardID, ThreadID: t.open.ID, MemberID: a.me.ID})
			a.reloadPosts()
		}
	case "a":
		if p := t.post(); p != nil {
			if err := a.st.SetAnswer(a.ctx, t.open.ID, p.ID, a.me); err != nil {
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
	case t.Answered():
		return sGreen.Render("✓")
	case t.Kind == store.KindShow:
		return sCyan.Render("◆")
	case t.Kind == store.KindQuestion:
		return sAmber.Render("?")
	}
	return sDim.Render("·")
}

func threadMeta(t *store.Thread) string {
	parts := []string{"@" + t.AuthorHandle}
	switch {
	case t.Answered():
		parts = append(parts, "answered")
	case t.Kind == store.KindQuestion:
		parts = append(parts, "needs an answer")
	case t.Kind == store.KindShow:
		parts = append(parts, "show-and-tell")
	}
	parts = append(parts, plural(t.Replies, "reply", "replies"))
	return strings.Join(parts, " · ")
}

func (t *threadsView) view(a *App) (string, []hint, string) {
	if t.open != nil {
		return t.viewOpen(a)
	}
	h := a.bodyH()
	bw := 22
	rest := a.w - bw - 1
	lw := rest
	pw := 0
	if rest >= 76 {
		lw = clamp(rest*45/100, 36, 52)
		pw = rest - lw - 1
	}

	// Boards.
	bl := []string{" " + sLabel.Render("BOARDS")}
	for i, b := range t.boards {
		name := b.Slug
		count := ""
		if b.Unread > 0 {
			count = fmt.Sprintf("%d", b.Unread)
		}
		switch {
		case i == t.bi && t.focus == focusBoards:
			bl = append(bl, cursorRow(sStrong.Render(fit(" "+name, bw-1-len(count)-1))+sFlame.Render(count)+" ", bw))
		case i == t.bi:
			bl = append(bl, sFlame.Render("▌")+sStrong.Render(fit(" "+name, bw-1-len(count)-1))+sFlame.Render(count)+" ")
		case b.Joined:
			bl = append(bl, " "+sText.Render(fit(" "+name, bw-1-len(count)-1))+sFlame.Render(count)+" ")
		default:
			bl = append(bl, " "+sDim.Render(fit(" "+name, bw-1-len(count)-1))+sFlame.Render(count)+" ")
		}
	}
	bl = append(bl, "", " "+sDim.Render("bright = joined"), " "+sDim.Render("space joins/leaves"))

	// Thread list.
	b := t.board()
	var ll []string
	title := ""
	if b != nil {
		title = b.Slug
		state := "not joined"
		if b.Joined {
			state = "joined"
		}
		ll = append(ll, between(" "+sStrong.Render(b.Slug)+sDim.Render("  "+plural(b.Members, "member", "members")), sDim.Render(state+" "), lw))
		ll = append(ll, " "+sDim.Render(fit(b.About, lw-2)))
		ll = append(ll, sLine.Render(strings.Repeat("─", lw)))
	}
	if len(t.list) == 0 {
		ll = append(ll, "", " "+sDim.Render("No threads here yet."), " "+sDim.Render("Press n to start the first one."))
	}
	const per = 3
	rows := max((h-len(ll)-2)/per, 1)
	first := clamp(t.ti-rows+1, 0, max(len(t.list)-rows, 0))
	now := a.now()
	for i := first; i < len(t.list) && i < first+rows; i++ {
		th := t.list[i]
		age := sDim.Render(ago(th.LastPostAt, now) + " ")
		style := sText
		if th.Unread || i == t.ti {
			style = sStrong
		}
		line1 := between(glyph(th)+" "+style.Render(th.Title), age, lw-1)
		line2 := sDim.Render(fit("  "+threadMeta(th), lw-1))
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
	ll = append(ll[:h-2], sLine.Render(strings.Repeat("─", lw)),
		" "+sFlame.Render("●")+sDim.Render(" new  ")+sGreen.Render("✓")+sDim.Render(" answered  ")+sAmber.Render("?")+sDim.Render(" open question  ")+sCyan.Render("◆")+sDim.Render(" show"))

	cols := [][]string{column(bl, bw, h), column(ll, lw, h)}

	// Preview.
	if pw > 0 {
		var pl []string
		if cur := t.current(); cur != nil && len(t.preview) > 0 {
			inner := min(pw-2, 88) // keep lines readable on very wide terminals
			for _, l := range wrap(cur.Title, inner) {
				pl = append(pl, " "+sStrong.Render(l))
			}
			pl = append(pl, " "+sDim.Render(fmt.Sprintf("@%s · %s · %s", cur.AuthorHandle, ago(cur.CreatedAt, now), plural(cur.Replies, "reply", "replies"))), "")
			for _, l := range renderBody(t.preview[0].Body, inner) {
				pl = append(pl, " "+l)
			}
			if n := len(t.preview); n > 1 {
				last := t.preview[n-1]
				pl = append(pl, "", sLine.Render(strings.Repeat("─", pw)), " "+sLabel.Render("LATEST"), " "+sCyan.Render("@"+last.AuthorHandle)+sDim.Render(" · "+ago(last.CreatedAt, now)))
				for _, l := range renderBody(last.Body, inner) {
					pl = append(pl, " "+l)
				}
			}
			// Footer pinned to the bottom of the preview.
			for len(pl) < h-1 {
				pl = append(pl, "")
			}
			foot := sStrong.Render("enter") + sDim.Render(" to open")
			if more := len(t.preview) - 2; more > 0 {
				foot = sDim.Render(plural(more, "more reply", "more replies")+" · ") + foot
			}
			pl = append(pl[:h-1], " "+foot)
		}
		cols = append(cols, column(pl, pw, h))
	}

	hints := []hint{{"j/k", "move"}, {"enter", "open"}, {"n", "new thread"}}
	if t.focus == focusBoards {
		hints = append(hints, hint{"space", "join/leave"})
	} else {
		hints = append(hints, hint{"h", "boards"})
	}
	hints = append(hints, hint{"?", "help"}, hint{"q", "quit"})
	return joinCols(h, cols...), hints, title
}

// layout renders the open thread into lines and records where each post
// starts, so the selected post can be scrolled into view.
func (t *threadsView) layout(a *App, w int) (lines []string, starts []int) {
	now := a.now()
	inner := min(w-4, 100)
	for i, p := range t.posts {
		starts = append(starts, len(lines))
		mark := "  "
		switch {
		case i == t.pi:
			mark = sFlame.Render("▌") + " "
		case p.ID == t.open.AnswerPostID:
			mark = sGreen.Render("│") + " "
		}
		head := sCyan.Render("@"+p.AuthorHandle) + sDim.Render(" · "+ago(p.CreatedAt, now))
		if p.ID == t.open.AnswerPostID {
			head += "  " + sGreen.Render("✓ answer")
		}
		if p.Helpful > 0 {
			word := plural(p.Helpful, "person", "people")
			head += sDim.Render("  · " + word + " found this helpful")
		}
		if p.MarkedByMe {
			head += sGreen.Render(" (you)")
		}
		indent := ""
		if i > 0 {
			indent = "  "
		}
		lines = append(lines, mark+indent+head)
		for _, l := range renderBody(p.Body, inner-len(indent)) {
			lines = append(lines, mark+indent+l)
		}
		lines = append(lines, "")
	}
	return lines, starts
}

func (t *threadsView) dims(a *App) (mainW, railW, viewH int) {
	railW = 0
	if a.w >= 96 {
		railW = 28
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
	start := starts[t.pi]
	end := len(lines)
	if t.pi+1 < len(starts) {
		end = starts[t.pi+1]
	}
	if end-start > viewH {
		end = start + viewH
	}
	if start < t.scroll {
		t.scroll = start
	}
	if end > t.scroll+viewH {
		t.scroll = end - viewH
	}
	t.scroll = clamp(t.scroll, 0, max(len(lines)-viewH, 0))
}

func (t *threadsView) viewOpen(a *App) (string, []hint, string) {
	h := max(a.bodyH()-t.reserve, 4)
	mainW, railW, viewH := t.dims(a)
	th := t.open

	state := plural(th.Replies, "reply", "replies")
	switch {
	case th.Answered():
		state = sGreen.Render("✓ answered") + sDim.Render(" · "+state)
	case th.Kind == store.KindQuestion:
		state = sAmber.Render("? needs an answer") + sDim.Render(" · "+state)
	default:
		state = sDim.Render(state)
	}
	ml := []string{
		between(" "+sDim.Render(th.BoardSlug+" › ")+sStrong.Render(th.Title), state+" ", mainW),
		sLine.Render(strings.Repeat("─", mainW)),
	}
	lines, _ := t.layout(a, mainW)
	end := min(t.scroll+viewH, len(lines))
	ml = append(ml, lines[min(t.scroll, len(lines)):end]...)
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
		for _, k := range [][2]string{{"r", "reply"}, {"h", "mark helpful"}, {"a", "accept as answer"}, {"q", "back to board"}} {
			rl = append(rl, " "+sStrong.Render(k[0])+"  "+sText.Render(k[1]))
		}
		rl = append(rl, "", " "+sLabel.Render("IN THIS THREAD"))
		seen := map[string]bool{}
		for _, p := range t.posts {
			if !seen[p.AuthorHandle] {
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
	hints := []hint{{"j/k", "next reply"}, {"r", "reply"}, {"h", "helpful"}, {"a", "accept answer"}, {"q", "back"}}
	return joinCols(h, cols...), hints, th.BoardSlug + " › " + th.Title
}
