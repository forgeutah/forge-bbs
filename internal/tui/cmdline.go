package tui

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/forgeutah/forge-bbs/internal/store"
)

// The command line, the same one the web pages have.
//
// One input, two ways of using it. Opened with ":" it sits on the bottom
// row and takes a command by name, as vim does; what was typed is what
// runs. Opened with ctrl+k it sits over the middle of the screen and
// searches the commands by title; the highlighted one runs. Both offer only
// what the screen underneath can do.
//
// ":" is a letter like any other while a text box has the keyboard, so from
// there the way in is ctrl+k, and ":" typed into the empty search turns it
// into the command line.

// command is one thing that can be done from where the member is.
type command struct {
	title string
	// ex is the names it answers to after ":".
	ex  []string
	key string
	run func(arg string, bang bool) tea.Cmd
	// arg names what may follow the command, need says it has to, and
	// options lists the values worth offering. each titles one of them.
	arg     string
	need    bool
	options []string
	each    func(string) string
	// off is why this screen cannot do it. Such a command is not offered,
	// and asking for it by name says why.
	off string
}

// cmdRow is one line of the list under (or over) the input.
type cmdRow struct {
	c      *command
	title  string
	text   string // what would run it from ":"
	key    string
	arg    string
	hasArg bool
	name   string // the ex name tab completes to
}

type cmdLine struct {
	ex    bool
	input textinput.Model
	all   []*command
	rows  []cmdRow
	sel   int // -1 when nothing is highlighted
}

const (
	msgMarkOwn = "you cannot mark your own post helpful"
	msgNoBoard = "a post starts on a board: open the board first"
	msgBusy    = "finish what you are writing first: :w saves it, :q! leaves it"
	msgUnsaved = "E37: No write since last change (add ! to override)"
)

// sgrPanel is the ground the command list sits on (ink-2).
const sgrPanel = "\x1b[48;2;17;21;28m"

func panel(line string, w int) string {
	return sgrPanel + strings.ReplaceAll(fit(line, w), sgrReset, sgrReset+sgrPanel) + sgrReset
}

func keyOf(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

// openLine shows the command line: by name when ex is set, else the search.
func (a *App) openLine(ex bool, text string) tea.Cmd {
	if a.w < 60 || a.h < 12 {
		return nil
	}
	ti := textinput.New()
	ti.Prompt = ""
	ti.CharLimit = 200
	if !ex {
		ti.Placeholder = "What do you want to do?"
	}
	forgeInput(&ti)
	ti.SetValue(text)
	ti.CursorEnd()
	l := &cmdLine{ex: ex, input: ti, sel: -1}
	if !ex {
		l.sel = 0
	}
	a.line = l
	a.refreshLine()
	return l.input.Focus()
}

// closeLine puts the command line away and hands the keyboard back to
// whichever text box had it.
func (a *App) closeLine() tea.Cmd {
	a.line = nil
	return a.refocus()
}

func (a *App) refocus() tea.Cmd {
	switch {
	case a.profile != nil:
		return a.profile.focus()
	case a.compose != nil:
		return a.compose.focus()
	case a.tab == tabChat && a.chat.typing:
		return a.chat.input.Focus()
	case a.tab == tabPeople && a.people.filtering:
		return a.people.filter.Focus()
	}
	return nil
}

func (a *App) refreshLine() {
	l := a.line
	if l == nil {
		return
	}
	l.all = a.commands()
	l.rows = l.build()
	l.sel = min(l.sel, len(l.rows)-1)
	if !l.ex && l.sel < 0 && len(l.rows) > 0 {
		l.sel = 0
	}
}

// lineKey handles a key while the command line is open.
func (a *App) lineKey(msg tea.KeyPressMsg) tea.Cmd {
	l := a.line
	n := len(l.rows)
	switch msg.String() {
	case "esc":
		return a.closeLine()
	case "ctrl+k":
		if l.ex {
			return a.openLine(false, "")
		}
		return a.closeLine()
	case "down", "ctrl+n":
		if n > 0 {
			l.sel = (l.sel + 1) % n
		}
		return nil
	case "up", "ctrl+p":
		if n > 0 {
			if l.sel < 0 {
				l.sel = n - 1
			} else {
				l.sel = (l.sel + n - 1) % n
			}
		}
		return nil
	case "tab", "shift+tab":
		if !l.ex {
			if n > 0 {
				d := 1
				if msg.String() == "shift+tab" {
					d = n - 1
				}
				l.sel = (max(l.sel, 0) + d) % n
			}
			return nil
		}
		if n == 0 {
			return nil
		}
		pick := l.rows[max(l.sel, 0)]
		text := pick.text
		if !pick.hasArg {
			text = pick.name
			if pick.c.arg != "" {
				text += " "
			}
		}
		l.input.SetValue(text)
		l.input.CursorEnd()
		l.sel = -1
		a.refreshLine()
		return nil
	case "backspace":
		// As in vim: backspace on an empty line puts it away.
		if l.ex && l.input.Value() == "" {
			return a.closeLine()
		}
	case "enter":
		if l.sel >= 0 && l.sel < n {
			return a.pickRow(l.rows[l.sel])
		}
		text, all, ex := strings.TrimSpace(l.input.Value()), l.all, l.ex
		a.line = nil
		var cmd tea.Cmd
		switch {
		case ex:
			cmd = a.exec(text, all)
		case text != "":
			a.say("nothing here is called %q", text)
		}
		return tea.Batch(cmd, a.refocus())
	}
	var cmd tea.Cmd
	l.input, cmd = l.input.Update(msg)
	// ":" in an empty search is the way from one to the other.
	if !l.ex && l.input.Value() == ":" {
		return a.openLine(true, "")
	}
	l.sel = -1
	if !l.ex {
		l.sel = 0
	}
	a.refreshLine()
	return cmd
}

// pickRow runs a row. One that needs a name it does not have yet is put on
// the command line for the name to be typed.
func (a *App) pickRow(r cmdRow) tea.Cmd {
	if r.c.need && !r.hasArg {
		return a.openLine(true, r.c.ex[0]+" ")
	}
	a.line = nil
	cmd := a.runCommand(r.c, r.arg, false)
	return tea.Batch(cmd, a.refocus())
}

func (a *App) runCommand(c *command, arg string, bang bool) tea.Cmd {
	if c.off != "" {
		a.say("%s", c.off)
		return nil
	}
	if c.need && arg == "" {
		a.say(":%s needs a %s", c.ex[0], c.arg)
		return nil
	}
	return c.run(arg, bang)
}

var (
	rowRe  = regexp.MustCompile(`^(\d+|\$)$`)
	execRe = regexp.MustCompile(`^([A-Za-z]+)(!?)\s*(.*)$`)
	typeRe = regexp.MustCompile(`^\s*([A-Za-z]*)(!?)(\s+)?(.*)$`)
)

// exec runs a line typed after ":".
func (a *App) exec(text string, all []*command) tea.Cmd {
	if text == "" {
		return nil
	}
	if rowRe.MatchString(text) {
		n, _ := strconv.Atoi(text) // "$" leaves n at 0
		a.gotoRow(n, text == "$")
		return nil
	}
	m := execRe.FindStringSubmatch(text)
	var c *command
	if m != nil {
		c = findCommand(all, m[1])
	}
	if c == nil {
		a.flash, a.isErr = "E492: Not an editor command: "+text, true
		return nil
	}
	return a.runCommand(c, strings.TrimSpace(m[3]), m[2] == "!")
}

// findCommand is the command a typed name means. Only a whole name counts:
// half of one is what tab is for, so :r never guesses at :read.
func findCommand(all []*command, word string) *command {
	for _, c := range all {
		for _, n := range c.ex {
			if n == word {
				return c
			}
		}
	}
	return nil
}

// nearest turns part of a name into the whole of it when only one fits.
func nearest(arg string, names []string) string {
	low := strings.ToLower(arg)
	var fits []string
	for _, n := range names {
		if n == low {
			return low
		}
		if strings.HasPrefix(n, low) {
			fits = append(fits, n)
		}
	}
	if len(fits) == 1 {
		return fits[0]
	}
	return arg
}

// gotoRow is :12 and :$: the cursor goes to that row of whatever list is
// on screen.
func (a *App) gotoRow(n int, last bool) {
	t := &a.threads
	count := 0
	busy := a.profile != nil || a.compose != nil
	switch {
	case busy || a.tab == tabChat:
	case a.tab == tabPeople:
		count = len(a.people.list)
	case t.open != nil:
		count = len(t.posts)
	case t.dir:
		count = len(t.boards)
	default:
		count = len(t.list)
	}
	if count == 0 {
		a.say("there are no rows to move through here")
		return
	}
	i := clamp(n-1, 0, count-1)
	if last {
		i = count - 1
	}
	switch {
	case a.tab == tabPeople:
		a.people.idx = i
		a.people.loadStats(a)
	case t.open != nil:
		t.pi = i
		t.keepVisible(a)
	case t.dir:
		t.di = i
	default:
		t.ti, t.focus = i, focusList
		a.threads.keepListVisible(a)
	}
}

// unsaved says whether leaving would lose something typed. A profile starts
// filled in, so there it is a change that counts.
func (a *App) unsaved() bool {
	if c := a.compose; c != nil {
		return c.dirty()
	}
	if f := a.profile; f != nil {
		m := a.me
		return f.inputs[0].Value() != m.Handle || f.inputs[1].Value() != m.Helps || f.inputs[2].Value() != m.Learning ||
			f.toggle != [3]bool{m.OpenMentor, m.OpenPair, m.OpenTalk} || f.intro == m.IntroOff
	}
	return false
}

// goBack is what q or esc would do from here. It returns nil at the top,
// where there is nothing to go back to.
func (a *App) goBack() func() tea.Cmd {
	t, c, p := &a.threads, &a.chat, &a.people
	switch {
	case a.profile != nil:
		return func() tea.Cmd { return a.profile.update(a, tea.KeyPressMsg{Code: tea.KeyEscape}) }
	case a.compose != nil:
		return func() tea.Cmd {
			a.compose.discard(a)
			return nil
		}
	case a.tab == tabThreads && t.open != nil:
		return func() tea.Cmd { return t.updateOpen(a, keyOf('q')) }
	case a.tab == tabThreads && t.dir:
		return func() tea.Cmd { t.dir = false; return nil }
	case a.tab == tabChat && c.selecting:
		return func() tea.Cmd { c.selecting = false; return nil }
	case a.tab == tabChat && c.typing:
		return func() tea.Cmd { c.typing = false; c.input.Blur(); return nil }
	case a.tab == tabPeople && (p.filtering || p.filter.Value() != ""):
		return func() tea.Cmd {
			p.filtering = false
			p.filter.Blur()
			p.filter.Reset()
			p.idx = 0
			a.reloadPeople()
			return nil
		}
	}
	return nil
}

// showList puts the posts tab on one of its lists: the feed, notifications,
// or the board at index bi.
func (a *App) showList(mode, bi int) {
	t := &a.threads
	t.closeThread()
	a.tab, t.dir, t.mode, t.ti = tabThreads, false, mode, 0
	if mode == viewBoard {
		t.bi = bi
	}
	a.reloadThreads()
	t.focus = focusBoards
	if len(t.list) > 0 {
		t.focus = focusList
	}
}

func (a *App) setJoined(b *store.Board, joined bool) {
	if err := a.st.SetJoined(a.ctx, b.ID, a.me.ID, joined); err != nil {
		a.fail(err)
		return
	}
	a.reloadBoards()
	a.chat.buildRooms(a.threads.boards)
	if joined {
		a.say("joined %s. its chat room is on the chat tab", b.Slug)
	} else {
		a.say("left %s", b.Slug)
	}
}

func (a *App) filterPeople(q string) {
	a.tab = tabPeople
	a.people.filtering = false
	a.people.filter.Blur()
	a.people.filter.SetValue(q)
	a.people.idx = 0
	a.reloadPeople()
}

// commands lists what can be done from here.
func (a *App) commands() []*command {
	var out []*command
	add := func(title, ex, key string, run func(arg string, bang bool) tea.Cmd) *command {
		c := &command{title: title, ex: strings.Fields(ex), key: key, run: run}
		out = append(out, c)
		return c
	}
	do := func(f func()) func(string, bool) tea.Cmd {
		return func(string, bool) tea.Cmd { f(); return nil }
	}
	t, ch := &a.threads, &a.chat
	// busy is a form that owns the screen: nothing else can be done until
	// it is saved or left.
	busy := a.profile != nil || a.compose != nil

	// Save, whatever that means from where the keyboard is.
	switch {
	case a.profile != nil:
		f := a.profile
		add("Save my profile", "w write wq x", "ctrl+s", func(string, bool) tea.Cmd { return f.save(a) })
	case a.compose != nil:
		c, title := a.compose, "Post"
		if c.reply {
			title = "Send reply"
		}
		add(title, "w write wq x", "ctrl+s", func(string, bool) tea.Cmd { return c.submit(a) })
	case a.tab == tabChat && strings.TrimSpace(ch.input.Value()) != "":
		add("Send message", "w write wq x", "enter", func(string, bool) tea.Cmd { return ch.send(a) })
	default:
		add("Save", "w write wq x", "ctrl+s", nil).off = "nothing to save here"
	}

	quit := func(_ string, bang bool) tea.Cmd {
		if !bang && a.unsaved() {
			a.flash, a.isErr = msgUnsaved, true
			return nil
		}
		return tea.Quit
	}
	if back := a.goBack(); back != nil {
		add("Go back", "q quit back", "q", func(_ string, bang bool) tea.Cmd {
			if !bang && a.unsaved() {
				a.flash, a.isErr = msgUnsaved, true
				return nil
			}
			return back()
		})
		add("Quit", "qa qall", "ctrl+c", quit)
	} else {
		// At the top, q leaves, as the q key does.
		add("Quit", "q quit qa qall", "q", quit)
	}
	always := len(out)

	// Copying a link is offered wherever the cursor is on a post that has
	// one. Each link is an option, so the search lists them to pick from.
	links := a.selectedLinks()
	yank := add("Copy link", "yank y link", "y", func(arg string, _ bool) tea.Cmd { return a.copyLink(arg) })
	switch {
	case len(links) == 0:
		yank.off = msgNoLinks
	case len(links) > 1:
		// Which one has to be said, so the search lists the links and not
		// the bare command.
		yank.arg, yank.need, yank.options = "link", true, links
		yank.each = func(o string) string { return "Copy link " + o }
	}

	// Deleting is offered on a post or reply the member may delete. By name
	// it asks, as the D key does; :delete! is the answer given in advance.
	if a.tab == tabThreads && !t.dir && a.compose == nil && a.profile == nil {
		del := add("Delete the selected post or reply", "delete del", "D", func(_ string, bang bool) tea.Cmd {
			if bang {
				a.askDelete() // sets what is being asked about
			}
			a.askDelete()
			return nil
		})
		var mine bool
		switch cur := t.current(); {
		case t.open != nil:
			mine = a.me.CanDelete(t.post())
		case cur != nil && t.mode != viewNotes:
			mine = cur.AuthorID == a.me.ID || a.me.CanModerate()
		}
		if !mine {
			del.off = msgNotDeletable
		}
	}

	onList := a.tab == tabThreads && t.open == nil && !t.dir
	n := add("New post", "new n", "n", func(string, bool) tea.Cmd { return t.update(a, keyOf('n')) })
	if !onList || t.mode != viewBoard || t.board() == nil {
		n.off = msgNoBoard
	}

	switch {
	case a.tab == tabThreads && t.open != nil:
		p := t.post()
		add("Reply to the selected reply", "reply r", "r", func(string, bool) tea.Cmd { return t.updateOpen(a, keyOf('r')) })
		add("Reply to the original post", "op R", "R", func(string, bool) tea.Cmd { return t.updateOpen(a, keyOf('R')) })
		h := add("Mark the selected reply helpful, or take it back", "helpful", "+", func(string, bool) tea.Cmd { return t.updateOpen(a, keyOf('+')) })
		if p == nil || p.AuthorID == a.me.ID {
			h.off = msgMarkOwn
		}
	case a.tab == tabChat:
		add("Type a message", "i", "enter", func(string, bool) tea.Cmd { return ch.focus() })
		add("Select messages to make a post from", "select", "v", func(string, bool) tea.Cmd {
			if ch.selecting {
				return nil
			}
			ch.typing = false
			ch.input.Blur()
			return ch.update(a, keyOf('v'))
		})
		post := add("Make a post from the selected messages", "post", "t", func(string, bool) tea.Cmd { return ch.toThread(a) })
		if !ch.selecting {
			post.off = "select some messages first: v, or :select"
		}
	}

	// Joining, leaving and marking read: the board on screen, or the one
	// under the cursor in the list of every board.
	var board *store.Board
	if a.tab == tabThreads && t.open == nil {
		if t.dir {
			if t.di >= 0 && t.di < len(t.boards) {
				board = t.boards[t.di]
			}
		} else if t.mode == viewBoard {
			board = t.board()
		}
	}
	if board != nil {
		b, key := board, ""
		if t.dir || t.focus == focusBoards {
			key = "space"
		}
		j := add("Join "+b.Slug, "join", key, do(func() { a.setJoined(b, true) }))
		l := add("Leave "+b.Slug, "leave", key, do(func() { a.setJoined(b, false) }))
		if b.Joined {
			j.off = "you are already in " + b.Slug
		} else {
			l.off = "you are not in " + b.Slug
		}
	}
	var read *command
	switch {
	case board != nil:
		b := board
		read = add("Mark "+b.Slug+" read", "read", "m", func(arg string, _ bool) tea.Cmd {
			if arg == "all" {
				t.markRead(a, nil)
			} else {
				t.markRead(a, b)
			}
			return nil
		})
	case onList:
		what := "your feed"
		if t.mode == viewNotes {
			what = "notifications"
		}
		read = add("Mark "+what+" read", "read", "m", func(arg string, _ bool) tea.Cmd {
			if arg == "all" {
				t.markRead(a, nil)
			} else {
				t.markListRead(a)
			}
			return nil
		})
	default:
		read = add("Mark every board read", "read", "", do(func() { t.markRead(a, nil) }))
	}
	read.arg, read.options = "all", []string{"all"}
	if board != nil || onList {
		read.each = func(string) string { return "Mark every board read" }
	}

	slugs := make([]string, len(t.boards))
	for i, b := range t.boards {
		slugs[i] = b.Slug
	}
	rooms := make([]string, len(ch.rooms))
	for i, r := range ch.rooms {
		rooms[i] = r.label
	}

	add("Posts: your feed", "posts feed", "1", do(func() { a.showList(viewFeed, 0) }))
	add("Notifications", "notifications notes", "", do(func() { a.showList(viewNotes, 0) }))
	add("All boards", "boards", "b", do(func() { a.tab = tabThreads; t.openDir(a) }))
	open := add("Open board", "b board", "", func(arg string, _ bool) tea.Cmd {
		name := nearest(arg, slugs)
		for i, s := range slugs {
			if s == name {
				a.showList(viewBoard, i)
				return nil
			}
		}
		a.say("there is no board called %s", arg)
		return nil
	})
	open.arg, open.need, open.options = "board", true, slugs
	open.each = func(o string) string { return "Open board " + o }

	// Stepping through the left column: boards on the posts tab, rooms in chat.
	switch {
	case a.tab == tabChat:
		next := add("Next room", "bn bnext", "j", do(func() { ch.switchRoom(a, 1) }))
		prev := add("Previous room", "bp bprevious bN", "k", do(func() { ch.switchRoom(a, -1) }))
		if ch.ri >= len(ch.rooms)-1 {
			next.off = "that is the last room"
		}
		if ch.ri <= 0 {
			prev.off = "that is the first room"
		}
	case onList:
		at, stops := t.sideAt()
		next := add("Next board", "bn bnext", "", do(func() { t.moveBoard(a, 1) }))
		prev := add("Previous board", "bp bprevious bN", "", do(func() { t.moveBoard(a, -1) }))
		if at >= stops-1 {
			next.off = "that is the last board"
		}
		if at <= 0 {
			prev.off = "that is the first board"
		}
	}

	chat := add("Chat", "chat", "2", func(arg string, _ bool) tea.Cmd {
		if arg != "" {
			name, found := nearest(arg, rooms), false
			for i, r := range rooms {
				if r == name {
					ch.ri, found = i, true
				}
			}
			if !found {
				a.say("there is no room called %s: rooms come with the boards you have joined", arg)
				return nil
			}
		}
		a.tab, ch.selecting = tabChat, false
		a.reloadChat()
		return nil
	})
	chat.arg, chat.options = "room", rooms
	chat.each = func(o string) string { return "Chat in " + o }

	add("People", "people", "3", func(arg string, _ bool) tea.Cmd { a.filterPeople(arg); return nil }).arg = "skill, name or handle"
	filter := add("Filter people", "filter", "/", func(arg string, _ bool) tea.Cmd { a.filterPeople(arg); return nil })
	filter.arg, filter.need = "skill, name or handle", true
	add("Edit my profile", "profile e edit", "e", func(string, bool) tea.Cmd {
		a.profile = newProfileForm(a.me, false)
		return a.profile.focus()
	})
	add("Show every key", "help h", "?", do(func() { a.help = true }))

	if busy {
		for _, c := range out[always:] {
			c.off = msgBusy
		}
	}
	return out
}

// score ranks a title against what was typed in the search: the words in
// order beat the letters in order, and no match is -1.
func score(text, q string) int {
	text = strings.ToLower(text)
	if q == "" {
		return 0
	}
	switch at := strings.Index(text, q); {
	case at == 0:
		return 0
	case at > 0 && text[at-1] == ' ':
		return 1
	case at > 0:
		return 2
	}
	want := []rune(q)
	j := 0
	for _, r := range text {
		if j < len(want) && r == want[j] {
			j++
		}
	}
	if j == len(want) {
		return 3
	}
	return -1
}

// build works out what to offer for what has been typed so far.
func (l *cmdLine) build() []cmdRow {
	typed := l.input.Value()
	var rows []cmdRow
	called := func(c *command, o string) string {
		if c.each != nil {
			return c.each(o)
		}
		return c.title + " " + o
	}
	var open []*command
	for _, c := range l.all {
		if c.off == "" {
			open = append(open, c)
		}
	}
	if l.ex {
		m := typeRe.FindStringSubmatchIndex(typed)
		if m == nil {
			return nil
		}
		word, rest := typed[m[2]:m[3]], typed[m[8]:m[9]]
		if m[6] < 0 {
			if rest != "" {
				return nil // a row number, or nothing that has a name
			}
			for _, c := range open {
				for _, name := range c.ex {
					if !strings.HasPrefix(name, word) {
						continue
					}
					text := name
					switch {
					case c.arg != "" && c.need:
						text += " <" + c.arg + ">"
					case c.arg != "":
						text += " [" + c.arg + "]"
					}
					rows = append(rows, cmdRow{c: c, title: c.title, text: text, key: c.key, name: name})
					break
				}
			}
			return rows
		}
		if c := findCommand(l.all, word); c != nil && c.off == "" {
			for _, o := range c.options {
				if strings.HasPrefix(o, strings.ToLower(rest)) {
					rows = append(rows, cmdRow{c: c, title: called(c, o), text: word + " " + o, arg: o, hasArg: true, name: c.ex[0]})
				}
			}
		}
		return rows
	}

	q := strings.ToLower(strings.TrimSpace(typed))
	type scored struct {
		row cmdRow
		s   int
	}
	var all []scored
	offer := func(r cmdRow) {
		s, byName := score(r.title, q), score(r.text, q)
		if s < 0 || (byName >= 0 && byName+1 < s) {
			s = -1
			if byName >= 0 {
				s = byName + 1
			}
		}
		if s >= 0 {
			all = append(all, scored{r, s})
		}
	}
	for _, c := range open {
		var named []string
		if c.each != nil {
			named = c.options
		}
		if !c.need || len(named) == 0 {
			text := c.ex[0]
			if c.need {
				text += " <" + c.arg + ">"
			}
			offer(cmdRow{c: c, title: c.title, text: text, key: c.key, name: c.ex[0]})
		}
		for _, o := range named {
			offer(cmdRow{c: c, title: called(c, o), text: c.ex[0] + " " + o, arg: o, hasArg: true, name: c.ex[0]})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].s < all[j].s })
	for _, x := range all {
		rows = append(rows, x.row)
	}
	return rows
}

// window is which rows of the list to draw so the highlighted one shows.
func (l *cmdLine) window(n int) (first, last int) {
	n = min(n, len(l.rows))
	first = clamp(l.sel-n+1, 0, max(len(l.rows)-n, 0))
	return first, first + n
}

// overlay draws the command line over the screen's body: body is exactly
// bodyH rows of a.w cells. In ex mode it returns the bottom row too, which
// takes the place of the status bar.
func (a *App) overlay(body []string) (out []string, bottom string) {
	l := a.line
	h := len(body)
	right := func(s string, w int) string { return strings.Repeat(" ", max(w-lipWidth(s), 0)) + s }
	if l.ex {
		l.input.SetWidth(max(a.w-4, 10))
		bottom = fit(" "+sFlame.Render(":")+l.input.View(), a.w)
		first, last := l.window(max(h/2, 3))
		if last == first {
			return body, bottom
		}
		xw, kw := clamp(a.w/3, 16, 34), 8
		tw := max(a.w-xw-kw-4, 0)
		note := " tab completes · ↑/↓ choose · enter runs · esc cancels "
		if len(l.rows) > last-first {
			note = fmt.Sprintf(" %d of %d ·%s", last-first, len(l.rows), strings.TrimSuffix(note, " ")) + " "
		}
		list := []string{panel(sLine.Render("──")+sDim.Render(note)+sLine.Render(strings.Repeat("─", max(a.w-2-lipWidth(note), 0))), a.w)}
		for i := first; i < last; i++ {
			r := l.rows[i]
			line := sCyan.Render(fit(":"+r.text, xw)) + " " + sText.Render(fit(r.title, tw)) + " " + sDim.Render(right(r.key, kw))
			if i == l.sel {
				list = append(list, cursorRow(line, a.w))
			} else {
				list = append(list, panel(" "+line, a.w))
			}
		}
		at := max(h-len(list), 0)
		return append(append([]string{}, body[:at]...), list[:min(len(list), h)]...), bottom
	}

	// The search: a box over the middle of the screen.
	bw := min(72, a.w-8)
	iw := bw - 2
	x := (a.w - bw) / 2
	l.input.SetWidth(max(iw-5, 10))
	first, last := l.window(clamp(h-6, 1, 12))
	xw, kw := clamp(iw/3, 12, 22), 8
	tw := max(iw-xw-kw-4, 0)
	side := sLine.Render("│")
	box := []string{
		sLine.Render("┌" + strings.Repeat("─", iw) + "┐"),
		side + panel(" "+sFlame.Render("›")+" "+l.input.View(), iw) + side,
		sLine.Render("├" + strings.Repeat("─", iw) + "┤"),
	}
	for i := first; i < last; i++ {
		r := l.rows[i]
		line := sText.Render(fit(r.title, tw)) + " " + sCyan.Render(fit(":"+r.text, xw)) + " " + sDim.Render(right(r.key, kw))
		if i == l.sel {
			box = append(box, side+cursorRow(line, iw)+side)
		} else {
			box = append(box, side+panel(" "+line, iw)+side)
		}
	}
	if len(l.rows) == 0 {
		box = append(box, side+panel(" "+sDim.Render("Nothing here is called that."), iw)+side)
	}
	foot := ""
	if len(l.rows) > last-first {
		foot = fmt.Sprintf(" %d of %d ", last-first, len(l.rows))
	}
	box = append(box, sLine.Render("└"+strings.Repeat("─", max(iw-lipWidth(foot)-1, 0)))+sDim.Render(foot)+sLine.Render("─┘"))

	out = append([]string{}, body...)
	for i, row := range box {
		y := 1 + i
		if y >= h {
			break
		}
		out[y] = ansi.Truncate(out[y], x, "") + sgrReset + row + sgrReset + ansi.Cut(out[y], x+bw, a.w)
	}
	return out, ""
}

// lineHints is the status bar while the search is open.
func (l *cmdLine) hints() []hint {
	return []hint{{"↑/↓", "choose"}, {"enter", "run"}, {":", "type a command"}, {"esc", "cancel"}}
}

// withLineHint adds the way into the command line to a screen's hints:
// ctrl+k where a text box has the keyboard (":" is a letter there), and
// ":" everywhere else, ahead of the help and quit keys.
func (a *App) withLineHint(hints []hint) []hint {
	typing := a.profile != nil || (a.compose != nil && !a.compose.paused) ||
		(a.tab == tabChat && a.chat.typing) || (a.tab == tabPeople && a.people.filtering)
	if typing {
		return append(hints, hint{"ctrl+k", "commands"})
	}
	at := len(hints)
	for i, h := range hints {
		if h.key == "?" || (h.key == "q" && h.label == "quit") {
			at = i
			break
		}
	}
	out := append([]hint{}, hints[:at]...)
	out = append(out, hint{":", "commands"})
	return append(out, hints[at:]...)
}
