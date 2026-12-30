package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/forgeutah/forge-bbs/internal/forum"
	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// room is a chat room. Rooms are never created by hand: there is the lobby,
// and one room per board you have joined.
type room struct {
	key     string
	label   string
	boardID int64 // 0 for the lobby
}

const lobbyKey = forum.LobbyRoom

type chatView struct {
	rooms  []room
	ri     int
	msgs   []*store.ChatMessage
	input  textinput.Model
	typing bool
	unread map[string]int
	// at completes @handles in the input.
	at mention

	selecting bool
	selFrom   int // first selected message; the selection runs to selTo
	selTo     int
}

func (c *chatView) init() {
	c.input = textinput.New()
	c.input.Prompt = ""
	c.input.Placeholder = "say something"
	c.input.CharLimit = 2000
	forgeInput(&c.input)
	c.unread = make(map[string]int)
	c.rooms = []room{{key: lobbyKey, label: "lobby"}}
}

func (c *chatView) room() room {
	if c.ri < 0 || c.ri >= len(c.rooms) {
		return c.rooms[0]
	}
	return c.rooms[c.ri]
}

// buildRooms rebuilds the room list from the boards the member has joined,
// keeping the current room selected when it still exists.
func (c *chatView) buildRooms(boards []*store.Board) {
	current := c.room().key
	rooms := []room{{key: lobbyKey, label: "lobby"}}
	for _, b := range boards {
		if b.Joined {
			rooms = append(rooms, room{key: forum.BoardRoom(b.Slug), label: b.Slug, boardID: b.ID})
		}
	}
	c.rooms, c.ri = rooms, 0
	for i, r := range rooms {
		if r.key == current {
			c.ri = i
		}
	}
}

func (c *chatView) totalUnread() int {
	n := 0
	for _, r := range c.rooms {
		n += c.unread[r.key]
	}
	return n
}

func (c *chatView) focus() tea.Cmd {
	c.typing, c.selecting = true, false
	return c.input.Focus()
}

func (c *chatView) passthrough(a *App, msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	c.input, cmd = c.input.Update(msg)
	// The people talking in the room are offered first, latest first.
	c.at.near = c.at.near[:0]
	for i := len(c.msgs) - 1; i >= 0; i-- {
		c.at.near = append(c.at.near, c.msgs[i].AuthorHandle)
	}
	c.at.trackInput(a, &c.input)
	return cmd
}

func (c *chatView) switchRoom(a *App, d int) {
	c.ri = clamp(c.ri+d, 0, len(c.rooms)-1)
	c.selecting = false
	a.reloadChat()
}

// updateTyping handles keys while the input has focus.
func (c *chatView) updateTyping(a *App, msg tea.KeyPressMsg) tea.Cmd {
	// While the list of @matches is open it takes tab, enter, the arrows
	// and esc: enter picks a name before it sends the message.
	if pick, used := c.at.key(msg.String()); used {
		if pick != nil {
			c.at.pickInput(a, &c.input, pick)
		}
		return nil
	}
	switch msg.String() {
	case "tab":
		// Tab is for finishing a name. With no name to finish it does
		// nothing, and the message being typed keeps the keyboard.
		return nil
	case "esc":
		c.typing = false
		c.input.Blur()
		return nil
	case "ctrl+n":
		c.switchRoom(a, 1)
		return nil
	case "ctrl+p":
		c.switchRoom(a, -1)
		return nil
	case "enter":
		return c.send(a)
	}
	return c.passthrough(a, msg)
}

// send says what is in the input to the room.
func (c *chatView) send(a *App) tea.Cmd {
	text := strings.TrimSpace(c.input.Value())
	if text == "" {
		return nil
	}
	r := c.room()
	if _, err := a.st.Say(a.ctx, r.key, a.me.ID, text); err != nil {
		a.fail(err)
		return nil
	}
	c.input.Reset()
	c.at = mention{}
	a.reloadChat()
	a.hub.Publish(hub.Event{Kind: hub.Chat, Room: r.key, MemberID: a.me.ID})
	return nil
}

// update handles keys while the input does not have focus.
func (c *chatView) update(a *App, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if c.selecting {
		switch key {
		case "esc", "v", "q":
			c.selecting = false
		case "k", "up":
			c.selFrom = clamp(c.selFrom-1, 0, c.selTo)
		case "j", "down":
			c.selFrom = clamp(c.selFrom+1, 0, c.selTo)
		case "t":
			return c.toThread(a)
		}
		return nil
	}
	switch key {
	case "q":
		return tea.Quit
	case "enter", "i", "tab":
		return c.focus()
	case "j", "down":
		c.switchRoom(a, 1)
	case "k", "up":
		c.switchRoom(a, -1)
	case "v":
		if len(c.msgs) == 0 {
			a.say("nothing to select yet")
			break
		}
		c.selecting = true
		c.selTo = len(c.msgs) - 1
		c.selFrom = c.selTo
	}
	return nil
}

// toThread opens the thread composer with the selected messages quoted, on
// the room's board (general for the lobby).
func (c *chatView) toThread(a *App) tea.Cmd {
	r := c.room()
	var board *store.Board
	for _, b := range a.threads.boards {
		if (r.boardID != 0 && b.ID == r.boardID) || (r.boardID == 0 && b.Slug == "general") {
			board = b
		}
	}
	if board == nil {
		a.fail(fmt.Errorf("no board to put this post on"))
		return nil
	}
	title, body := forum.ChatDraft(r.label, c.msgs[c.selFrom:c.selTo+1])
	c.selecting = false
	a.compose = newThreadComposer(a, board, title, body)
	return a.compose.focus()
}

// threadBoard names the board a thread made from this room lands on.
func (c *chatView) threadBoard() string {
	if r := c.room(); r.boardID != 0 {
		return r.label
	}
	return "general"
}

func (c *chatView) view(a *App) (string, []hint, string) {
	h := a.bodyH()
	rw := 20
	pw := 0
	if a.w >= 96 {
		pw = 22
	}
	mw := a.w - rw - 1
	if pw > 0 {
		mw -= pw + 1
	}

	// Rooms.
	rl := []string{" " + sLabel.Render("EVERYONE")}
	for i, r := range c.rooms {
		count := ""
		if n := c.unread[r.key]; n > 0 {
			count = fmt.Sprintf("%d", n)
		}
		name := fit(" "+r.label, rw-2-len(count))
		switch {
		case i == c.ri && !c.typing && !c.selecting:
			rl = append(rl, cursorRow(sStrong.Render(name)+sFlame.Render(count)+" ", rw))
		case i == c.ri:
			rl = append(rl, sFlame.Render("▌")+sStrong.Render(name)+sFlame.Render(count)+" ")
		default:
			rl = append(rl, " "+sText.Render(name)+sFlame.Render(count)+" ")
		}
		if i == 0 && len(c.rooms) > 1 {
			rl = append(rl, "", " "+sLabel.Render("YOUR BOARDS"))
		}
	}
	rl = append(rl, "")
	for _, l := range wrap("Rooms come with boards. Nobody creates them.", rw-2) {
		rl = append(rl, " "+sDim.Render(l))
	}

	// Messages, bottom-aligned above the input.
	r := c.room()
	head := between(" "+sStrong.Render(r.label), sDim.Render("clears after 7 days "), mw)
	var ml []string
	for i, m := range c.msgs {
		prefix := m.CreatedAt.Format("15:04") + " @" + m.AuthorHandle + " "
		lines := wrap(prefix+m.Body, mw-2)
		for j, l := range lines {
			if j == 0 {
				rest := strings.TrimPrefix(l, prefix)
				l = sDim.Render(m.CreatedAt.Format("15:04")) + " " + sCyan.Render("@"+m.AuthorHandle) + " " + textLine(rest)
			} else {
				l = textLine(l)
			}
			if c.selecting && i >= c.selFrom && i <= c.selTo {
				ml = append(ml, cursorRow(" "+l, mw))
			} else {
				ml = append(ml, " "+l)
			}
		}
	}
	if len(c.msgs) == 0 {
		ml = append(ml, " "+sDim.Render("Quiet in here. Say hello."))
	}
	roomH := h - 4
	if len(ml) > roomH {
		ml = ml[len(ml)-roomH:]
	}
	body := make([]string, 0, h)
	body = append(body, head, sLine.Render(strings.Repeat("─", mw)))
	for i := 0; i < roomH-len(ml); i++ {
		body = append(body, "")
	}
	body = append(body, ml...)
	if c.typing && c.at.open() {
		// The matches sit on the rule, right above the input.
		body = append(body, " "+sLine.Render("─ ")+c.at.bar(mw-4))
	} else {
		body = append(body, sLine.Render(strings.Repeat("─", mw)))
	}
	switch {
	case c.selecting:
		n := c.selTo - c.selFrom + 1
		body = append(body, " "+sStrong.Render(fmt.Sprintf("%d selected", n))+sDim.Render(" · ")+sStrong.Render("k")+sDim.Render(" adds earlier · ")+sStrong.Render("t")+sDim.Render(" makes a post in ")+sCyan.Render(c.threadBoard()))
	case c.typing:
		c.input.SetWidth(max(mw-5, 10))
		body = append(body, " "+sFlame.Render("›")+" "+c.input.View())
	default:
		body = append(body, " "+sDim.Render("› press enter to type"))
	}

	cols := [][]string{column(rl, rw, h), column(body, mw, h)}
	if pw > 0 {
		online := a.hub.Online()
		pl := []string{" " + sLabel.Render(fmt.Sprintf("HERE NOW · %d", len(online)))}
		for i, name := range online {
			if i >= h-6 {
				pl = append(pl, " "+sDim.Render(fmt.Sprintf("+ %d more", len(online)-i)))
				break
			}
			pl = append(pl, " "+sGreen.Render("●")+" "+sText.Render(name))
		}
		pl = append(pl, "")
		for _, l := range wrap("A back-and-forth worth keeping is a post. Press esc, then v.", pw-2) {
			pl = append(pl, " "+sDim.Render(l))
		}
		cols = append(cols, column(pl, pw, h))
	}

	var hints []hint
	switch {
	case c.selecting:
		hints = []hint{{"k/j", "grow/shrink"}, {"t", "to post"}, {"esc", "cancel"}}
	case c.typing:
		hints = []hint{{"enter", "send"}, {"@", "name someone"}, {"ctrl+n/p", "next/prev room"}, {"esc", "leave input"}}
		if c.at.open() {
			hints = c.at.hints()
		}
	default:
		hints = []hint{{"enter", "type"}, {"j/k", "rooms"}, {"v", "select"}, {"1 3", "tabs"}, {"q", "quit"}}
	}
	return joinCols(h, cols...), hints, "chat › " + r.label
}
