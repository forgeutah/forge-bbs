// Package tui is the Bubble Tea program each SSH session runs: threads, chat
// and people, on top of the shared store and hub.
package tui

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/preview"
	"github.com/forgeutah/forge-bbs/internal/store"
)

type tab int

const (
	tabThreads tab = iota
	tabChat
	tabPeople
)

var tabNames = []string{"posts", "chat", "people"}

// App is one session's state.
type App struct {
	ctx context.Context
	st  *store.Store
	hub *hub.Hub
	me  *store.Member
	now func() time.Time

	w, h  int
	tab   tab
	help  bool
	flash string
	isErr bool

	// intro, while set, is the login animation: it owns the screen and any
	// key ends it.
	intro   *intro
	profile *profileForm
	compose *composer
	// line, while set, is the command line (":" or ctrl+k). It has the
	// keyboard, and is drawn over whatever screen it was opened from.
	line *cmdLine

	threads threadsView
	chat    chatView
	people  peopleView

	// previews finds what the links in posts lead to. Nil when that is
	// turned off.
	previews *preview.Service
	// cellW and cellH are the size of one cell in pixels, which gives a
	// picture's shape in cells. Zero until the terminal has said.
	cellW, cellH int
	// blocks is true when the terminal can only draw pictures as colored
	// half blocks.
	blocks bool
	// shots are the images of the frame being drawn, set by the screen
	// that has any.
	shots []tea.Image
}

// New builds the program model for one member's session.
func New(ctx context.Context, st *store.Store, h *hub.Hub, me *store.Member, width, height int) *App {
	a := &App{ctx: ctx, st: st, hub: h, me: me, now: time.Now, w: width, h: height}
	a.chat.init()
	a.people.init()
	a.reloadBoards()
	// Start on the first board they belong to.
	for i, b := range a.threads.boards {
		if b.Joined {
			a.threads.bi = i
			break
		}
	}
	a.reloadNotices()
	a.reloadThreads()
	a.chat.buildRooms(a.threads.boards)
	a.reloadChat()
	a.reloadPeople()
	if !me.Onboarded {
		a.profile = newProfileForm(me, true)
	}
	return a
}

// Init implements tea.Model.
func (a *App) Init() tea.Cmd {
	if a.intro != nil {
		return introTickCmd()
	}
	return nil
}

func (a *App) fail(err error) {
	if err != nil {
		a.flash, a.isErr = err.Error(), true
	}
}

func (a *App) say(format string, args ...any) {
	a.flash, a.isErr = fmt.Sprintf(format, args...), false
}

// bodyTop is the screen row a screen's first line is on: under the top bar
// and the row of air below it.
const bodyTop = 2

// bodyH is the height available for a screen: everything but the top bar,
// the blank row under it, and the status bar.
func (a *App) bodyH() int { return max(a.h-3, 3) }

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = msg.Width, msg.Height
		if !introFits(a.w, a.h) {
			a.intro = nil
		}
		a.threads.keepVisible(a)
		a.threads.keepListVisible(a)
		return a, nil
	case hub.Event:
		a.onEvent(msg)
		a.refreshLine()
		return a, nil
	case tea.ImageSupportMsg:
		// Bubble Tea asks the terminal how it draws pictures the first
		// time a screen has one. The answer changes how much room they
		// take, so lay the post out again.
		a.cellW, a.cellH = msg.CellWidth, msg.CellHeight
		a.blocks = msg.Protocol == tea.ImageProtocolHalfBlocks
		a.threads.keepVisible(a)
		a.threads.keepListVisible(a)
		return a, nil
	case introTickMsg:
		if a.intro == nil {
			return a, nil
		}
		a.intro.frame++
		if a.intro.done() {
			a.intro = nil
			return a, nil
		}
		return a, introTickCmd()
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return a, tea.Quit
		}
		if a.intro != nil {
			// Any key skips the intro, and is not passed on.
			a.intro = nil
			return a, nil
		}
		a.flash = ""
		if a.line != nil {
			return a, a.lineKey(msg)
		}
		if msg.String() == "ctrl+k" {
			// From anywhere, a text box included. ":" is the other way in,
			// further down, where no text box has the keyboard.
			a.help = false
			return a, a.openLine(false, "")
		}
		switch {
		case a.profile != nil:
			return a, a.profile.update(a, msg)
		case a.compose != nil:
			return a, a.compose.update(a, msg)
		case a.help:
			a.help = false
			return a, nil
		}
		// Text inputs own the keyboard while focused.
		if a.tab == tabChat && a.chat.typing {
			return a, a.chat.updateTyping(a, msg)
		}
		if a.tab == tabPeople && a.people.filtering {
			return a, a.people.updateFilter(a, msg)
		}
		switch msg.String() {
		case ":":
			return a, a.openLine(true, "")
		case "?":
			a.help = true
			return a, nil
		case "1":
			a.tab = tabThreads
			return a, nil
		case "2":
			// The input is not focused yet, so 1 and 3 still switch tabs
			// straight away. enter starts typing.
			a.tab = tabChat
			a.reloadChat()
			return a, nil
		case "3":
			a.tab = tabPeople
			a.reloadPeople()
			return a, nil
		}
		switch a.tab {
		case tabThreads:
			return a, a.threads.update(a, msg)
		case tabChat:
			return a, a.chat.update(a, msg)
		case tabPeople:
			return a, a.people.update(a, msg)
		}
	default:
		// Cursor blink and paste messages for whichever input is live.
		if a.line != nil {
			var cmd tea.Cmd
			a.line.input, cmd = a.line.input.Update(msg)
			a.refreshLine()
			return a, cmd
		}
		switch {
		case a.profile != nil:
			return a, a.profile.passthrough(msg)
		case a.compose != nil:
			return a, a.compose.passthrough(a, msg)
		case a.tab == tabChat && a.chat.typing:
			return a, a.chat.passthrough(a, msg)
		case a.tab == tabPeople && a.people.filtering:
			return a, a.people.passthrough(msg)
		}
	}
	return a, nil
}

// onEvent reacts to something another session did.
func (a *App) onEvent(e hub.Event) {
	switch e.Kind {
	case hub.Chat:
		if a.tab == tabChat && a.chat.room().key == e.Room {
			a.reloadChat()
		} else if e.MemberID != a.me.ID {
			a.chat.unread[e.Room]++
		}
	case hub.Thread:
		a.reloadBoards()
		a.reloadNotices()
		// The feed and notifications span boards, so any post can change them.
		if b := a.threads.board(); a.threads.mode != viewBoard || (b != nil && b.ID == e.BoardID) {
			a.reloadThreads()
		}
		if a.threads.open != nil && a.threads.open.ID == e.ThreadID {
			a.reloadPosts()
		}
	case hub.Profile:
		a.reloadPeople()
		// What this member may do can change too: an admin can make
		// them a moderator while they are connected.
		if me, err := a.st.Member(a.ctx, a.me.ID); err == nil {
			a.me = me
		}
	case hub.Preview:
		// A link somewhere has a preview now.
		// If it is in a post on screen, this is where it appears.
		a.loadListPreviews()
		a.threads.keepListVisible(a)
		if a.threads.open != nil {
			a.loadPreviews()
			a.threads.keepVisible(a)
		}
	}
}

// View implements tea.Model.
func (a *App) View() tea.View {
	if a.intro != nil {
		lines := a.intro.view(a.w, a.h-1)
		lines = append(lines, fitBar(sBar.Render(" ")+sBarKey.Render("any key")+sBar.Render(" skip"), a.w))
		v := tea.NewView(strings.Join(lines, "\n"))
		v.AltScreen = true
		v.BackgroundColor = cInk1
		v.ForegroundColor = cText
		v.WindowTitle = "forge utah"
		return v
	}
	var body string
	var hints []hint
	where := ""
	a.shots = nil
	switch {
	case a.w < 60 || a.h < 12:
		body = sDim.Render("forge-bbs needs a terminal of at least 60 x 12.")
	case a.profile != nil:
		body, hints, where = a.profile.view(a)
	case a.help:
		body, hints, where = a.helpView()
	case a.compose != nil:
		body, hints, where = a.compose.view(a)
	case a.tab == tabThreads:
		body, hints, where = a.threads.view(a)
	case a.tab == tabChat:
		body, hints, where = a.chat.view(a)
	default:
		body, hints, where = a.people.view(a)
	}
	lines := column(strings.Split(body, "\n"), a.w, a.bodyH())
	small := a.w < 60 || a.h < 12
	bottom := ""
	switch {
	case small:
	case a.line != nil:
		under := lines
		lines, bottom = a.overlay(lines)
		hints = a.line.hints()
		// Whatever the command line drew over, a picture must not cover.
		covered := map[int]bool{}
		for i := range lines {
			if i < len(under) && lines[i] != under[i] {
				covered[i+bodyTop] = true
			}
		}
		a.shots = hideUnder(a.shots, covered)
	case !a.help:
		hints = a.withLineHint(hints)
	}
	out := make([]string, 0, a.h)
	out = append(out, a.topBar(), paint(strings.Repeat(" ", a.w))) // one row of air under the menu
	for _, l := range lines {
		out = append(out, paint(l))
	}
	if bottom != "" {
		// The command line takes the status bar's row, as in vim.
		out = append(out, paint(bottom))
	} else {
		out = append(out, a.statusBar(hints, where))
	}
	v := tea.NewView(strings.Join(out, "\n"))
	v.AltScreen = true
	if !small {
		v.Images = a.shots
	}
	// Ask the terminal for the Forge ground too, so resizes and margins
	// match. Every cell is painted anyway for terminals that ignore this.
	v.BackgroundColor = cInk1
	v.ForegroundColor = cText
	v.WindowTitle = "forge utah"
	return v
}

func (a *App) topBar() string {
	var b strings.Builder
	b.WriteString(sBrand.Render(" forge utah "))
	for i, name := range tabNames {
		label := fmt.Sprintf("%d %s", i+1, name)
		if tab(i) == a.tab {
			b.WriteString(sBar.Render(" ") + sTabOn.Render(label) + sBar.Render(" "))
		} else {
			if tab(i) == tabChat {
				if n := a.chat.totalUnread(); n > 0 {
					label += fmt.Sprintf(" (%d)", n)
				}
			}
			// On another tab, unread notifications show on the threads tab.
			if tab(i) == tabThreads && a.threads.unseen > 0 {
				label += fmt.Sprintf(" (%d)", a.threads.unseen)
			}
			b.WriteString(sBar.Render(" " + label + " "))
		}
	}
	left := b.String()
	right := sBar.Foreground(cGreen).Render("●") + sBar.Render(fmt.Sprintf(" %d online · @%s ", len(a.hub.Online()), a.me.Handle))
	gap := a.w - lipWidth(left) - lipWidth(right)
	if gap < 0 {
		return fitBar(left, a.w)
	}
	return left + sBar.Render(strings.Repeat(" ", gap)) + right
}

type hint struct{ key, label string }

func (a *App) statusBar(hints []hint, where string) string {
	if a.flash != "" {
		style := sBar
		if a.isErr {
			style = sBar.Foreground(cEmber).Bold(true)
		}
		return fitBar(style.Render(" "+a.flash), a.w)
	}
	var b strings.Builder
	b.WriteString(sBar.Render(" "))
	for _, h := range hints {
		b.WriteString(sBarKey.Render(h.key) + sBar.Render(" "+h.label+"  "))
	}
	left := b.String()
	right := sBar.Render(where + " ")
	gap := a.w - lipWidth(left) - lipWidth(right)
	if gap < 1 {
		return fitBar(left, a.w)
	}
	return left + sBar.Render(strings.Repeat(" ", gap)) + right
}

func (a *App) helpView() (string, []hint, string) {
	rows := [][2]string{
		{"1 2 3", "switch between posts, chat and people"},
		{"j / k", "move down and up (arrow keys work too)"},
		{"enter", "open the selected board, post or person"},
		{"q or esc", "go back; q on a top-level screen quits"},
		{":", "a command line, as in vim: it lists what fits as you type"},
		{"ctrl+k", "search what this screen can do, and run it; works in a text box too"},
		{"", ""},
		{"posts", ""},
		{"b", "list every board; space there joins or leaves one"},
		{"your feed", "top of the left column: every post on your boards, newest first by when it was started"},
		{"notifications", "under it: replies to what you wrote, and @mentions, by board"},
		{"n", "start a post on this board"},
		{"r", "reply to the selected reply; R replies to the original post (OP)"},
		{"enter", "on \"N more replies\": step into the replies folded under it"},
		{"+", "mark the selected reply helpful"},
		{"D", "delete the selected post or reply: your own, or anyone's if you moderate"},
		{"y", "copy a link from the selected post (cmd-click or ctrl-click opens one)"},
		{"h / l", "left and right: back out of a post or list, into one"},
		{"m", "mark every post on this board read; M does every board"},
		{"", ""},
		{"chat", ""},
		{"enter", "send; esc leaves the input so the keys below work"},
		{"j / k", "switch rooms"},
		{"v then t", "select messages and turn them into a post"},
		{"", ""},
		{"people", ""},
		{"/", "filter by handle, name, or skill"},
		{"e", "edit your profile"},
		{"", ""},
		{"commands", ""},
		{":w  :q", "save what you are writing; go back (:q! leaves it unsaved)"},
		{":b name", "open a board; :bn and :bp are the next and the one before"},
		{":chat room", "open a chat room; :people rust filters people"},
		{":12  :$", "put the cursor on row 12; on the last row"},
	}
	lines := []string{"", sStrong.Render("  forge-bbs keys"), ""}
	for _, r := range rows {
		switch {
		case r[0] == "":
			lines = append(lines, "")
		case r[1] == "":
			lines = append(lines, "  "+sLabel.Render(strings.ToUpper(r[0])))
		default:
			lines = append(lines, "  "+sStrong.Render(fit(r[0], 12))+sText.Render(r[1]))
		}
	}
	return strings.Join(lines, "\n"), []hint{{"any key", "close"}}, "help"
}

// ---------------------------------------------------------------- loaders

func (a *App) reloadBoards() {
	boards, err := a.st.Boards(a.ctx, a.me.ID)
	if err != nil {
		a.fail(err)
		return
	}
	a.threads.boards = boards
	a.threads.bi = clamp(a.threads.bi, 0, len(boards)-1)
	a.threads.di = clamp(a.threads.di, 0, len(boards)-1)
}

func (a *App) reloadThreads() {
	// Keep the cursor on the same thread when the list reorders under it.
	var keep int64
	if t := a.threads.current(); t != nil {
		keep = t.ID
	}
	list, notes, err := a.loadList()
	if err != nil {
		a.fail(err)
		return
	}
	a.threads.list, a.threads.notes = list, notes
	a.threads.ti = clamp(a.threads.ti, 0, len(list)-1)
	for i, t := range list {
		if t.ID == keep {
			a.threads.ti = i
		}
	}
	a.loadListPreviews()
	a.threads.keepListVisible(a)
}

func (a *App) reloadPosts() {
	t := a.threads.open
	if t == nil {
		return
	}
	fresh, err := a.st.Thread(a.ctx, a.me.ID, t.ID)
	if errors.Is(err, sql.ErrNoRows) {
		// Deleted while it was open here: back to the list it was on.
		a.threads.closeThread()
		a.compose, a.threads.reserve = nil, 0
		a.reloadThreads()
		a.say("this post was deleted")
		return
	}
	if err != nil {
		a.fail(err)
		return
	}
	posts, err := a.st.Posts(a.ctx, a.me.ID, t.ID)
	if err != nil {
		a.fail(err)
		return
	}
	// A new reply can land in the middle of the thread, so keep the cursor
	// on the post it was on, not on a row number.
	var keep int64
	if p := a.threads.post(); p != nil {
		keep = p.ID
	}
	a.threads.open = fresh
	a.threads.all = posts
	a.loadPreviews()
	a.threads.rebuild()
	a.threads.selectPost(keep)
	a.fail(a.st.MarkRead(a.ctx, t.ID, a.me.ID))
	a.reloadNotices()
	a.threads.keepVisible(a)
}

func (a *App) reloadChat() {
	msgs, err := a.st.Chat(a.ctx, a.chat.room().key, 200)
	if err != nil {
		a.fail(err)
		return
	}
	a.chat.msgs = msgs
	a.chat.unread[a.chat.room().key] = 0
}

func (a *App) reloadPeople() {
	list, err := a.st.Members(a.ctx, a.people.filter.Value())
	if err != nil {
		a.fail(err)
		return
	}
	a.people.list = list
	a.people.idx = clamp(a.people.idx, 0, len(list)-1)
	a.people.countHelpers(a.me)
	a.people.loadStats(a)
}

// closeCompose drops the composer and gives the thread view its rows back.
func (a *App) closeCompose() {
	a.compose = nil
	a.threads.reserve = 0
	a.threads.keepVisible(a)
}

// reloadMe refreshes the session's own member row after a profile edit.
func (a *App) reloadMe() {
	me, err := a.st.Member(a.ctx, a.me.ID)
	if err != nil {
		a.fail(err)
		return
	}
	a.me = me
	a.hub.Rename(me.ID, me.Handle)
}
