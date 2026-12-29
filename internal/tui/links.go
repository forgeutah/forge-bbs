package tui

import (
	"crypto/sha1"
	"encoding/hex"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/forgeutah/forge-bbs/internal/forum"
)

// Getting from a post to what it links, from a terminal. The BBS runs on a
// server and cannot open a browser on the member's machine, so it leaves
// that to their terminal, two ways:
//
//   - Every address in a post, and the title of every preview card, is sent
//     as a hyperlink (OSC 8). A terminal that knows those opens one on
//     cmd-click or ctrl-click, however the address was wrapped.
//   - y copies the selected post's link to the member's clipboard (OSC 52),
//     to paste into a browser. With several links it asks which.

// linkTo returns style with the text it draws made a hyperlink to url. The
// id tells a terminal that the pieces of a link wrapped over several lines
// are one link.
func linkTo(style lipgloss.Style, url string) lipgloss.Style {
	sum := sha1.Sum([]byte(url))
	return style.Hyperlink(url, "id="+hex.EncodeToString(sum[:6]))
}

// linkLines styles a paragraph that has been wrapped into lines: text in
// base, each @handle in at, and each address underlined and a hyperlink.
//
// It works from the paragraph, not from each line, because wrapping cuts a
// long address in two and the second half no longer looks like one.
// Wrapping only ever changes the white space, so the characters that are
// not white space are the same in raw and in lines, in the same order:
// that is how each one is matched to the link or @handle it is part of.
func linkLines(raw string, lines []string, base, at lipgloss.Style) []string {
	spans := forum.Inline(raw)
	// of says, for each character of raw that is not white space, which
	// span it is in.
	var of []int
	for i, sp := range spans {
		for _, r := range sp.Text {
			if !unicode.IsSpace(r) {
				of = append(of, i)
			}
		}
	}
	draw := func(text string, span int) string {
		if span >= 0 {
			switch sp := spans[span]; sp.Kind {
			case forum.SpanMention:
				return at.Render(text)
			case forum.SpanLink:
				return linkTo(base.Underline(true), sp.Target).Render(text)
			}
		}
		return base.Render(text)
	}
	out := make([]string, 0, len(lines))
	next := 0
	for _, l := range lines {
		var b, run strings.Builder
		cur := -1
		flush := func() {
			if run.Len() > 0 {
				b.WriteString(draw(run.String(), cur))
				run.Reset()
			}
		}
		for _, r := range l {
			span := -1
			if !unicode.IsSpace(r) {
				// Past the end only if the wrapping did something not
				// expected of it; then the rest is plain text.
				if next < len(of) && spans[of[next]].Kind != forum.SpanText {
					span = of[next]
				}
				next++
			}
			if span != cur {
				flush()
				cur = span
			}
			run.WriteRune(r)
		}
		flush()
		out = append(out, b.String())
	}
	return out
}

// selectedLinks are the addresses in the post the cursor is on: a reply in
// an open post, or a post in the list.
func (a *App) selectedLinks() []string {
	t := &a.threads
	if a.tab != tabThreads || t.dir || a.compose != nil || a.profile != nil {
		return nil
	}
	if t.open != nil {
		if p := t.post(); p != nil {
			return forum.AllLinks(p.Body)
		}
		return nil
	}
	if cur := t.current(); cur != nil && t.mode != viewNotes {
		return forum.AllLinks(cur.Body)
	}
	return nil
}

const msgNoLinks = "there is no link in the selected post"

// copyLink is the y key. With one link in the selected post it copies it;
// with several it asks which, and comes back here with the answer.
func (a *App) copyLink(which string) tea.Cmd {
	links := a.selectedLinks()
	switch {
	case len(links) == 0:
		a.say("%s", msgNoLinks)
		return nil
	case which == "" && len(links) > 1:
		return a.openLine(false, "copy link")
	case which == "":
		which = links[0]
	}
	for _, l := range links {
		if l == which {
			// A terminal does not say whether it took it, so the address
			// is shown as well, there to be selected by hand.
			a.say("copied · %s", l)
			return tea.SetClipboard(l)
		}
	}
	a.say("%s", msgNoLinks)
	return nil
}
