package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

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
	return &composer{boardID: b.ID, boardSlug: b.Slug, title: ti, body: newBody(a, body)}
}

// replyRows is the height of the inline reply box's text area.
const replyRows = 5

func newReplyComposer(a *App, th *store.Thread, to *store.Post) *composer {
	ta := newBody(a, "")
	ta.Placeholder = "Your reply. Markdown is fine."
	ta.SetWidth(max(a.w-6, 20))
	ta.SetHeight(replyRows)
	return &composer{reply: true, thread: th, to: to, boardID: th.BoardID, boardSlug: th.BoardSlug, body: ta, onBody: true}
}

// rows is how much of the thread view the inline reply box takes.
func (c *composer) rows() int { return replyRows + 2 }

func (c *composer) focus() tea.Cmd {
	if c.onBody {
		c.title.Blur()
		return c.body.Focus()
	}
	c.body.Blur()
	return c.title.Focus()
}

func (c *composer) passthrough(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	if c.onBody {
		c.body, cmd = c.body.Update(msg)
	} else {
		c.title, cmd = c.title.Update(msg)
	}
	return cmd
}

func (c *composer) update(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		a.closeCompose()
		a.say("draft discarded")
		return nil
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
		return nil
	}
	return c.passthrough(msg)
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
		a.threads.selectPost(id)
		a.threads.keepVisible(a)
		a.say("reply posted")
		return nil
	}
	if strings.TrimSpace(c.title.Value()) == "" {
		a.fail(fmt.Errorf("give the thread a title"))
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
	a.reloadPreview()
	a.say("thread posted in %s", c.boardSlug)
	return nil
}

func (c *composer) replyLabel() string {
	if c.to != nil {
		return "reply to @" + c.to.AuthorHandle + " ›"
	}
	return "reply to the thread ›"
}

func (c *composer) view(a *App) (string, []hint, string) {
	if c.reply {
		// The thread stays on screen; the reply box sits under it.
		thread, _, where := a.threads.viewOpen(a)
		lines := []string{thread, sLine.Render(strings.Repeat("─", a.w)), " " + sFlame.Render(c.replyLabel()) + sDim.Render(" markdown · ``` for code")}
		for _, l := range strings.Split(c.body.View(), "\n") {
			lines = append(lines, "  "+l)
		}
		return strings.Join(lines, "\n"), []hint{{"ctrl+s", "send"}, {"esc", "discard"}}, where
	}
	var lines []string
	{
		lines = append(lines, "", "  "+sDim.Render("new thread in ")+sStrong.Render(c.boardSlug), "")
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
	lines = append(lines, "  "+label)
	for _, l := range strings.Split(c.body.View(), "\n") {
		lines = append(lines, "  "+l)
	}
	hints := []hint{{"ctrl+s", "post"}, {"esc", "discard"}}
	if !c.reply {
		hints = append([]hint{{"tab", "title/body"}, {"ctrl+t", "kind"}}, hints...)
	}
	where := "new thread"
	if c.reply {
		where = "reply"
	}
	return strings.Join(lines, "\n"), hints, where
}
