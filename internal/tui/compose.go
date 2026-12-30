package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// composer writes a new thread or a reply.
type composer struct {
	reply  bool
	thread *store.Thread
	// to is the reply being answered. Nil when replying to the thread.
	to        *store.Post
	boardID   int64
	boardSlug string
	title     textinput.Model
	kind      int
	body      textarea.Model
	onBody    bool
	// at completes @handles in the body.
	at mention
	// paused is true after esc: the draft is still here but no text box
	// has the keyboard, so ":" opens the command line (":w" posts it) and
	// a second esc discards it. Any of the keys that start typing in vim
	// goes back to writing.
	paused bool
}

func newBody(a *App, value string) textarea.Model {
	ta := textarea.New()
	ta.Prompt = ""
	ta.ShowLineNumbers = false
	ta.Placeholder = "Write in plain text or markdown. ``` fences make code blocks."
	ta.SetWidth(clamp(a.w-6, 20, 100))
	ta.SetHeight(clamp(a.bodyH()-10, 4, 16))
	ta.SetValue(value)
	forgeArea(&ta)
	return ta
}

func newThreadComposer(a *App, b *store.Board, title, body string) *composer {
	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = "A title someone would search for"
	ti.CharLimit = 120
	ti.SetWidth(clamp(a.w-6, 20, 100))
	ti.SetValue(title)
	forgeInput(&ti)
	return &composer{boardID: b.ID, boardSlug: b.Slug, title: ti, body: newBody(a, body), at: mention{near: threadHandles(a, nil)}}
}

// replyRows is the height of the inline reply box's text area.
const replyRows = 5

func newReplyComposer(a *App, th *store.Thread, to *store.Post) *composer {
	ta := newBody(a, "")
	ta.Placeholder = "Your reply. Markdown is fine."
	ta.SetWidth(max(a.w-6, 20))
	ta.SetHeight(replyRows)
	return &composer{reply: true, thread: th, to: to, boardID: th.BoardID, boardSlug: th.BoardSlug, body: ta, onBody: true, at: mention{near: threadHandles(a, to)}}
}

// rows is how much of the thread view the inline reply box takes.
func (c *composer) rows() int { return replyRows + 2 }

func (c *composer) focus() tea.Cmd {
	if c.paused {
		c.title.Blur()
		c.body.Blur()
		return nil
	}
	if c.onBody {
		c.title.Blur()
		return c.body.Focus()
	}
	c.body.Blur()
	return c.title.Focus()
}

// threadHandles are the people to offer first for an @: whoever is being
// answered, then everyone in the open thread.
func threadHandles(a *App, to *store.Post) []string {
	var out []string
	if to != nil {
		out = append(out, to.AuthorHandle)
	}
	for _, p := range a.threads.posts {
		if !p.Deleted {
			out = append(out, p.AuthorHandle)
		}
	}
	return out
}

func (c *composer) passthrough(a *App, msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	if c.onBody {
		c.body, cmd = c.body.Update(msg)
		c.at.trackArea(a, &c.body)
	} else {
		c.title, cmd = c.title.Update(msg)
	}
	return cmd
}

// dirty says whether anything has been typed.
func (c *composer) dirty() bool {
	return strings.TrimSpace(c.title.Value()) != "" || strings.TrimSpace(c.body.Value()) != ""
}

// discard closes the composer, saying so when that lost something.
func (c *composer) discard(a *App) {
	lost := c.dirty()
	a.closeCompose()
	if lost {
		a.say("draft discarded")
	}
}

// updatePaused is the keys after esc, while no text box has the keyboard.
func (c *composer) updatePaused(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		c.discard(a)
		return nil
	case ":":
		return a.openLine(true, "")
	case "ctrl+s":
		return c.submit(a)
	case "ctrl+t":
		if !c.reply {
			c.kind = (c.kind + 1) % len(store.Kinds)
		}
		return nil
	case "tab", "shift+tab":
		if !c.reply {
			c.onBody = !c.onBody
		}
		c.paused = false
		return c.focus()
	case "i", "a", "o", "enter":
		c.paused = false
		return c.focus()
	}
	// Anything else is left alone: a stray letter must not land in the
	// draft, and must not lose it.
	return nil
}

func (c *composer) update(a *App, msg tea.KeyPressMsg) tea.Cmd {
	if c.paused {
		return c.updatePaused(a, msg)
	}
	if c.onBody {
		// While the list of @matches is open it takes tab, enter, the
		// arrows and esc, so esc closes the list and keeps the draft.
		if pick, used := c.at.key(msg.String()); used {
			if pick != nil {
				c.at.pickArea(a, &c.body, pick)
			}
			return nil
		}
	}
	switch msg.String() {
	case "esc":
		// The first esc only stops the typing, as in vim, so that ":w"
		// can be typed. Leaving takes a second one.
		c.paused = true
		if c.dirty() {
			a.say("not posted yet · :w posts it · esc again discards your draft · i keeps writing")
		} else {
			a.say("esc again closes this · i keeps writing")
		}
		return c.focus()
	case "ctrl+s":
		return c.submit(a)
	case "ctrl+t":
		if !c.reply {
			c.kind = (c.kind + 1) % len(store.Kinds)
		}
		return nil
	case "tab", "shift+tab":
		if !c.reply {
			c.onBody = !c.onBody
			return c.focus()
		}
	case "enter":
		if !c.onBody {
			c.onBody = true
			return c.focus()
		}
	case "shift+enter", "alt+enter", "ctrl+j":
		// A new line, for hands used to chat apps where plain enter sends.
		// Plain enter does the same here. Many terminals send shift+enter
		// as plain enter, which is why the others are accepted too.
		if !c.onBody {
			c.onBody = true
			return c.focus()
		}
		c.body.InsertString("\n")
		c.at.trackArea(a, &c.body)
		return nil
	}
	return c.passthrough(a, msg)
}

func (c *composer) submit(a *App) tea.Cmd {
	if c.reply {
		var parent int64
		if c.to != nil {
			parent = c.to.ID
		}
		id, err := a.st.Reply(a.ctx, c.thread.ID, parent, a.me.ID, c.body.Value())
		if err != nil {
			a.fail(err)
			return nil
		}
		a.closeCompose()
		a.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: c.boardID, ThreadID: c.thread.ID, MemberID: a.me.ID})
		a.reloadPosts()
		// The new reply may be deeper than the screen shows: step in to it.
		a.threads.reveal(id)
		a.threads.keepVisible(a)
		a.say("reply posted")
		return nil
	}
	if strings.TrimSpace(c.title.Value()) == "" {
		a.fail(fmt.Errorf("give the post a title"))
		return nil
	}
	id, err := a.st.CreateThread(a.ctx, c.boardID, a.me.ID, c.title.Value(), store.Kinds[c.kind], c.body.Value())
	if err != nil {
		a.fail(err)
		return nil
	}
	a.closeCompose()
	a.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: c.boardID, ThreadID: id, MemberID: a.me.ID})
	// Land on the new thread.
	a.tab = tabThreads
	for i, b := range a.threads.boards {
		if b.ID == c.boardID {
			a.threads.bi = i
		}
	}
	a.threads.mode = viewBoard
	a.reloadBoards()
	a.reloadThreads()
	for i, th := range a.threads.list {
		if th.ID == id {
			a.threads.ti = i
		}
	}
	a.threads.focus = focusList
	a.threads.keepListVisible(a)
	a.say("posted in %s", c.boardSlug)
	return nil
}

// pausedHints are the keys after esc. word is what saving does here.
func (c *composer) pausedHints(word string) []hint {
	leave := hint{"esc", "close"}
	if c.dirty() {
		leave = hint{"esc", "discard draft"}
	}
	return []hint{{":w", word}, {"i", "keep writing"}, leave}
}

func (c *composer) replyLabel() string {
	if c.to != nil {
		return "reply to @" + c.to.AuthorHandle + " ›"
	}
	return "reply to original post (OP) ›"
}

func (c *composer) view(a *App) (string, []hint, string) {
	if c.reply {
		// The thread stays on screen; the reply box sits under it.
		thread, _, where := a.threads.viewOpen(a)
		label := " " + sFlame.Render(c.replyLabel())
		note, hints := sDim.Render(" markdown · ``` for code · @ names someone"), []hint{{"ctrl+s", "send"}, {"esc", "stop typing"}}
		if c.paused {
			hints = c.pausedHints("send")
		}
		if c.at.open() {
			// The matches take the note's place, right above the text.
			note, hints = "  "+c.at.bar(a.w-ansi.StringWidth(label)-3), c.at.hints()
		}
		lines := []string{thread, sLine.Render(strings.Repeat("─", a.w)), label + note}
		for _, l := range strings.Split(c.body.View(), "\n") {
			lines = append(lines, "  "+l)
		}
		return strings.Join(lines, "\n"), hints, where
	}
	var lines []string
	{
		lines = append(lines, "", "  "+sDim.Render("new post in ")+sStrong.Render(c.boardSlug), "")
		label := sLabel.Render("TITLE")
		if !c.onBody {
			label = sFlame.Render("› TITLE")
		}
		lines = append(lines, "  "+label, "  "+c.title.View(), "")
		kinds := make([]string, len(store.Kinds))
		for i, k := range store.Kinds {
			if i == c.kind {
				kinds[i] = sStrong.Render("(•) " + k)
			} else {
				kinds[i] = sDim.Render("( ) " + k)
			}
		}
		lines = append(lines, "  "+sLabel.Render("KIND")+"  "+strings.Join(kinds, "   ")+sDim.Render("   ctrl+t to change"), "")
	}
	label := sLabel.Render("BODY")
	if c.onBody {
		label = sFlame.Render("› BODY")
	}
	if c.onBody && c.at.open() {
		label += "   " + c.at.bar(a.w-14)
	}
	lines = append(lines, "  "+label)
	for _, l := range strings.Split(c.body.View(), "\n") {
		lines = append(lines, "  "+l)
	}
	hints := []hint{{"ctrl+s", "post"}, {"esc", "stop typing"}}
	if !c.reply {
		hints = append([]hint{{"tab", "title/body"}, {"ctrl+t", "kind"}}, hints...)
	}
	if c.paused {
		hints = c.pausedHints("post")
	}
	if c.onBody && c.at.open() {
		hints = c.at.hints()
	}
	where := "new post"
	if c.reply {
		where = "reply"
	}
	return strings.Join(lines, "\n"), hints, where
}
