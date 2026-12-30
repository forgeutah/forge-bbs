package tui

import (
	"fmt"
	"strings"

	"github.com/forgeutah/forge-bbs/internal/store"
)

// The list of posts, on a board or in the feed, is a column of cards, the
// way a feed reads on the web: each post whole, with its title, who wrote
// it, what it says and what its links lead to. Selecting one opens it,
// which is where the replies are. Notifications are not cards: a row there
// is news about a post, not the post.

const (
	// cardBody is how many lines of a post's text a card shows. A longer
	// post says how much more there is; opening it shows the rest.
	cardBody = 12
	// cardShotRows is the most room a linked picture gets in a card. It
	// gets more once the post is open.
	cardShotRows = 12
	// listBoards is the width of the boards column left of the list.
	listBoards = 22
)

// listDims is the room the list has: w cells wide, and viewH lines for its
// rows, between the heading above and the legend below.
func (t *threadsView) listDims(a *App) (w, viewH int) {
	head := 3
	if t.mode == viewBoard && t.board() == nil {
		head = 0
	}
	return a.w - listBoards - 1, max(a.bodyH()-2-head, 1)
}

// cards lays the list out as cards, w cells wide. starts is the line each
// post's card begins on, and shots the pictures in them.
func (t *threadsView) cards(a *App, w int) (lines []string, starts []int, shots []shot) {
	now := a.now()
	inner := min(w-4, 100)
	for i, th := range t.list {
		starts = append(starts, len(lines))
		here := i == t.ti && t.focus == focusList
		mark := "  "
		if here {
			mark = sFlame.Render("▌") + " "
		}
		meta := threadMeta(th)
		if t.mode == viewFeed {
			meta = th.BoardSlug + " · " + meta
		}
		// The title is always the brightest thing on its card: white and
		// bold whether or not the post has been read, which the mark
		// before it says. The time is when the post was started, which is
		// what the list is in order of.
		lines = append(lines,
			mark+between(glyph(th)+" "+sStrong.Render(th.Title), sDim.Render(ago(th.CreatedAt, now)+" "), w-2),
			mark+"  "+sDim.Render(fit(meta, inner-2)))

		// What it says, under the title and in line with it.
		if strings.TrimSpace(th.Body) != "" {
			// A step quieter than in the open post, and its @handles a
			// step quieter too, so they stay lighter than the text.
			body := renderBodyIn(th.Body, inner-2, sSoft, sText)
			more := len(body) - cardBody
			if more > 0 {
				body = body[:cardBody]
			}
			lines = append(lines, mark)
			for _, l := range body {
				lines = append(lines, mark+"  "+l)
			}
			if more > 0 {
				lines = append(lines, mark+"  "+sDim.Render(fmt.Sprintf("… %s · ", plural(more, "more line", "more lines")))+sStrong.Render("enter")+sDim.Render(" to read on"))
			}
		}
		if list := t.listPreviews[th.ID]; len(list) > 0 {
			extra, placed := t.previewLines(a, list, inner-2, cardShotRows)
			for _, s := range placed {
				s.line += len(lines)
				s.col += 4 // the mark, and the two cells the text is set in by
				shots = append(shots, s)
			}
			for _, l := range extra {
				lines = append(lines, mark+"  "+l)
			}
		}
		lines = append(lines, mark, sLine.Render(strings.Repeat("─", w)))
	}
	return lines, starts, shots
}

// keepListVisible scrolls the list so the selected post's card is on
// screen.
func (t *threadsView) keepListVisible(a *App) {
	if t.open != nil || t.mode == viewNotes {
		return
	}
	w, viewH := t.listDims(a)
	lines, starts, _ := t.cards(a, w)
	if t.ti >= len(starts) {
		t.listScroll = 0
		return
	}
	t.listScroll = settle(t.listScroll, starts[t.ti], itemEnd(starts, t.ti, len(lines)), len(lines), viewH)
}

// moveCard is j and k on the list: to the next post, or, when the selected
// one is taller than the screen, further through it first.
func (t *threadsView) moveCard(a *App, d int) {
	if t.mode != viewNotes {
		w, viewH := t.listDims(a)
		lines, starts, _ := t.cards(a, w)
		if t.ti < len(starts) {
			if to, ok := stepIn(d, t.listScroll, starts[t.ti], itemEnd(starts, t.ti, len(lines)), viewH); ok {
				t.listScroll = to
				return
			}
		}
	}
	t.ti = clamp(t.ti+d, 0, len(t.list)-1)
	t.keepListVisible(a)
}

// loadListPreviews reads what the links in the listed posts lead to.
func (a *App) loadListPreviews() {
	t := &a.threads
	t.listPreviews = nil
	if a.previews == nil || t.mode == viewNotes {
		return
	}
	// A card is its opening post, so that is whose links are looked up.
	posts := make([]*store.Post, 0, len(t.list))
	for _, th := range t.list {
		posts = append(posts, &store.Post{ID: th.ID, Body: th.Body})
	}
	t.listPreviews = a.previews.ForPosts(a.ctx, posts)
}

// itemEnd is the line after item i of a list laid out in lines: where the
// next one starts, or the end.
func itemEnd(starts []int, i, total int) int {
	if i+1 < len(starts) {
		return starts[i+1]
	}
	return total
}

// settle returns the scroll position that keeps an item, lines start to
// end of total, in a view of viewH lines, moving as little as it can. An
// item that fits is shown whole. One that does not fills the view: from its
// top when it was above, from its bottom when it was below, and left where
// it is when the view is already inside it.
func settle(scroll, start, end, total, viewH int) int {
	if end-start <= viewH {
		if start < scroll {
			scroll = start
		}
		if end > scroll+viewH {
			scroll = end - viewH
		}
	} else {
		scroll = clamp(scroll, start, end-viewH)
	}
	return clamp(scroll, 0, max(total-viewH, 0))
}

// stepIn moves the view half a screen through an item taller than it, in
// direction d. ok is false when there is no more of the item that way, or
// it fits: then the cursor moves on.
func stepIn(d, scroll, start, end, viewH int) (to int, ok bool) {
	if end-start <= viewH {
		return scroll, false
	}
	jump := max(viewH/2, 1)
	switch {
	case d > 0 && scroll+viewH < end:
		return min(scroll+jump, end-viewH), true
	case d < 0 && scroll > start:
		return max(scroll-jump, start), true
	}
	return scroll, false
}
