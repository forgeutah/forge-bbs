package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// press turns a key name ("j", "enter", "ctrl+s") or literal text into the
// key messages a terminal would send.
func press(a *App, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "ctrl+s":
			msg = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
		case "ctrl+t":
			msg = tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}
		case "ctrl+k":
			msg = tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		default:
			if utf8.RuneCountInString(k) == 1 {
				r, _ := utf8.DecodeRuneInString(k)
				msg = tea.KeyPressMsg{Code: r, Text: k}
			} else {
				// Literal text: type it one rune at a time.
				for _, r := range k {
					a.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
				continue
			}
		}
		a.Update(msg)
	}
}

func screen(a *App) string { return ansi.Strip(a.View().Content) }

type world struct {
	st  *store.Store
	hub *hub.Hub
}

func newWorld(t *testing.T) *world {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &world{st: st, hub: hub.New()}
}

// join connects a member and wires hub events straight into their model, the
// way Program.Send does in the real server (synchronously, for determinism).
func (w *world) join(t *testing.T, forgeID int64, name string) *App {
	t.Helper()
	m, err := w.st.UpsertMember(context.Background(), store.Identity{ForgeUserID: forgeID, Email: name + "@example.com", Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return New(context.Background(), w.st, w.hub, m, 120, 34)
}

func mustContain(t *testing.T, a *App, want ...string) {
	t.Helper()
	s := screen(a)
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Fatalf("screen is missing %q:\n%s", w, s)
		}
	}
}

func dump(t *testing.T, name string, a *App) {
	if dir := os.Getenv("FORGE_BBS_SCREENS"); dir != "" {
		if err := os.WriteFile(dir+"/"+name+".txt", []byte(screen(a)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFirstConnectionOnboards(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "Dana W")
	mustContain(t, a, "FORGE UTAH", "✓ 1 identity", "Signed in as Dana W (Dana W@example.com)", "› 2 profile", "I can help with", "You start in the general board")
	// Nobody is asked to pick boards on the way in.
	if s := screen(a); strings.Contains(s, "[ ] ai") || strings.Contains(s, "boards ·") {
		t.Fatalf("the welcome screen still offers boards:\n%s", s)
	}
	dump(t, "01-welcome", a)

	press(a, "tab", "go, postgres", "tab", "rust", "tab", "space", "ctrl+s")
	if a.profile != nil {
		t.Fatalf("profile form still open: %s", a.flash)
	}
	if len(a.chat.rooms) != 2 { // lobby, general
		t.Fatalf("rooms = %d, want 2: a new member is in general only", len(a.chat.rooms))
	}
	if !a.me.Onboarded || a.me.Helps != "go, postgres" || a.me.Learning != "rust" || !a.me.OpenMentor {
		t.Fatalf("profile not saved: %+v", a.me)
	}
	// A new member lands on the list of every board, to pick more.
	mustContain(t, a, "boards · 8 · you are in 1", "[x] general", "[ ] ai", "welcome, @dana.w")
	press(a, "q")
	mustContain(t, a, "YOUR BOARDS", "general", "b all boards")
}

func arrow(a *App, code rune) { a.Update(tea.KeyPressMsg{Code: code}) }

// In the profile form, up and down move between rows, and left and right
// move along the row of "open to" boxes.
func TestProfileFormArrowsFollowTheLayout(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "dana")
	f := a.profile
	want := func(stop int, after string) {
		t.Helper()
		if f.field != stop {
			t.Fatalf("after %s: on stop %d, want %d", after, f.field, stop)
		}
	}
	want(stopHandle, "opening")
	arrow(a, tea.KeyDown)
	arrow(a, tea.KeyDown)
	want(stopLearning, "two downs")
	arrow(a, tea.KeyDown)
	want(stopMentor, "down into the boxes")
	arrow(a, tea.KeyRight)
	arrow(a, tea.KeyRight)
	want(stopTalk, "two rights")
	arrow(a, tea.KeyRight)
	want(stopTalk, "right at the end of the row")
	press(a, "space")
	arrow(a, tea.KeyLeft)
	want(stopPair, "left")
	// Down leaves the row of boxes in one step, wherever you are in it.
	arrow(a, tea.KeyDown)
	want(stopIntro, "down from the middle box")
	arrow(a, tea.KeyUp)
	want(stopMentor, "up into the boxes")
	arrow(a, tea.KeyUp)
	want(stopLearning, "up out of the boxes")
	// In a text field, left and right belong to the cursor.
	arrow(a, tea.KeyLeft)
	want(stopLearning, "left in a text field")
	press(a, "ctrl+s")
	if !a.me.OpenTalk || a.me.OpenPair || a.me.OpenMentor {
		t.Fatalf("only 'giving a talk' was toggled: %+v", a.me)
	}
}

// shift+enter (and its stand-ins) put a new line in a post, the same as
// enter does.
func TestShiftEnterAddsANewLine(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "dana")
	press(a, "esc", "n", "Two lines", "tab", "first")
	a.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	press(a, "second")
	a.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})
	press(a, "third", "ctrl+s", "enter")
	if got := a.threads.posts[0].Body; got != "first\nsecond\nthird" {
		t.Fatalf("body = %q", got)
	}
	// From the title it moves on to the body, as enter does.
	press(a, "q", "n", "Another")
	a.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	if !a.compose.onBody {
		t.Fatal("shift+enter in the title did not move to the body")
	}
}

func TestMarkAllRead(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc")
	press(mia, "esc")
	// Tom posts twice in general and once in ai.
	press(tom, "n", "One", "tab", "a", "ctrl+s", "n", "Two", "tab", "b", "ctrl+s")
	press(tom, "b", "j", "enter", "n", "Three", "tab", "c", "ctrl+s")
	mia.Update(hub.Event{Kind: hub.Thread})

	unread := func() map[string]int {
		out := map[string]int{}
		for _, b := range mia.threads.boards {
			out[b.Slug] = b.Unread
		}
		return out
	}
	if u := unread(); u["general"] != 2 || u["ai"] != 1 {
		t.Fatalf("before: unread = %v", u)
	}
	// m clears the board on screen and leaves the others.
	press(mia, "m")
	if u := unread(); u["general"] != 0 || u["ai"] != 1 {
		t.Fatalf("after m: unread = %v", u)
	}
	mustContain(t, mia, "marked general read")
	for _, th := range mia.threads.list {
		if th.Unread {
			t.Fatalf("thread %q is still unread in the list", th.Title)
		}
	}
	// A reply makes that thread unread again.
	press(tom, "b", "g", "enter", "enter", "r", "more", "ctrl+s")
	mia.Update(hub.Event{Kind: hub.Thread, BoardID: mia.threads.board().ID})
	if u := unread(); u["general"] != 1 {
		t.Fatalf("after a reply: unread = %v", u)
	}
	// M, from the boards list too, clears everything.
	press(mia, "b", "M")
	if u := unread(); u["general"] != 0 || u["ai"] != 0 {
		t.Fatalf("after M: unread = %v", u)
	}
	mustContain(t, mia, "marked every board read")
}

// h and l are left and right everywhere: l goes into a thread and h comes
// back out of it. Marking a reply helpful is on +.
func TestHAndLGoInAndOutOfAThread(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc", "n", "Question", "tab", "body", "ctrl+s")
	press(mia, "esc")
	mia.Update(hub.Event{Kind: hub.Thread, BoardID: mia.threads.board().ID})
	press(mia, "l", "l")
	if mia.threads.open == nil {
		t.Fatal("l did not open the thread")
	}
	mustContain(t, mia, "+  mark helpful", "h  back to board")
	press(mia, "+")
	if mia.threads.posts[0].Helpful != 1 {
		t.Fatal("+ did not mark the post helpful")
	}
	press(mia, "h")
	if mia.threads.open != nil || mia.threads.focus != focusList {
		t.Fatal("h did not come back out to the thread list")
	}
	if p, _ := w.st.Posts(context.Background(), mia.me.ID, mia.threads.list[0].ID); p[0].Helpful != 1 {
		t.Fatal("h changed the helpful mark on its way out")
	}
	press(mia, "h")
	if mia.threads.focus != focusBoards {
		t.Fatal("a second h did not reach the boards column")
	}
}

// The left column is the member's own boards. Everything else is one key
// away, in a list with a checkbox per board.
func TestBoardsDirectoryListsEveryBoardWithCheckboxes(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "dana")
	press(a, "esc")
	if side := a.threads.side(); len(side) != 1 || a.threads.boards[side[0]].Slug != "general" {
		t.Fatalf("left column = %v, want general only", side)
	}

	press(a, "b")
	mustContain(t, a, "boards · 8 · you are in 1", "BOARD", "MEMBERS", "NEW", "LAST",
		"[x] general", "[ ] ai", "[ ] go", "[ ] hack-nights", "space join or leave", "boards › general")
	dump(t, "09-boards", a)

	// Check a board, then uncheck it.
	press(a, "j", "space")
	mustContain(t, a, "[x] ai", "you are in 2", "joined ai")
	press(a, "space")
	mustContain(t, a, "[ ] ai", "you are in 1", "left ai")

	// Join one further down and open it from here.
	press(a, "j", "space", "enter")
	if a.threads.dir || a.threads.board().Slug != "go" {
		t.Fatalf("enter did not open the go board: dir=%v board=%s", a.threads.dir, a.threads.board().Slug)
	}
	mustContain(t, a, "YOUR BOARDS", "general", "go", "No posts here yet")
	if len(a.threads.side()) != 2 {
		t.Fatalf("left column = %d boards, want general and go", len(a.threads.side()))
	}

	// A board can be read without joining it: it shows while it is open.
	press(a, "b", "G", "enter")
	if got := a.threads.board().Slug; got != "hack-nights" || a.threads.board().Joined {
		t.Fatalf("opened %s (joined=%v), want hack-nights unjoined", got, a.threads.board().Joined)
	}
	mustContain(t, a, "hack-nights", "not joined")
	press(a, "k")
	if len(a.threads.side()) != 2 {
		t.Fatalf("an unjoined board stayed in the left column after moving off it")
	}

	// Small terminals still get every row at full width.
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	press(a, "b")
	for i, l := range strings.Split(screen(a), "\n") {
		if got := ansi.StringWidth(l); got != 80 {
			t.Fatalf("directory line %d is %d wide, want 80: %q", i, got, l)
		}
	}
	mustContain(t, a, "[x] general", "[ ] st-george")
}

func TestEveryFrameFillsTheTerminal(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "dana")
	check := func(label string) {
		t.Helper()
		lines := strings.Split(screen(a), "\n")
		if len(lines) != a.h {
			t.Fatalf("%s: %d lines, want %d", label, len(lines), a.h)
		}
		for i, l := range lines {
			if got := ansi.StringWidth(l); got != a.w {
				t.Fatalf("%s: line %d is %d wide, want %d: %q", label, i, got, a.w, l)
			}
		}
	}
	check("welcome")
	press(a, "esc")
	check("threads")
	press(a, "n")
	check("compose")
	press(a, "esc", "2")
	check("chat")
	press(a, "esc", "3")
	check("people")
	press(a, "?")
	check("help")
	for _, size := range [][2]int{{80, 24}, {100, 30}, {200, 50}} {
		a.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		press(a, "1")
		check("threads resized")
		press(a, "2", "esc")
		check("chat resized")
		press(a, "3")
		check("people resized")
	}
}

func TestThreadLifecycle(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mhale")
	w.hub.Subscribe(tom.me.ID, tom.me.Handle, func(e hub.Event) {})
	press(tom, "esc")
	press(mia, "esc")

	// tom starts a question on the ai board (second in the list).
	press(tom, "j", "n", "Why is my RAG recall so bad?", "ctrl+t", "tab", "Indexed our docs and the retriever misses pages.", "ctrl+s")
	if tom.compose != nil {
		t.Fatalf("composer still open: %s", tom.flash)
	}
	mustContain(t, tom, "Why is my RAG recall so bad?", "@tomk · question · 0 replies")
	dump(t, "02-threads", tom)

	// mia sees it as unread once the hub delivers the event.
	mia.Update(hub.Event{Kind: hub.Thread, BoardID: tom.threads.board().ID})
	press(mia, "j")
	mustContain(t, mia, "● Why is my RAG recall so bad?")
	press(mia, "enter", "enter", "r", "Almost always chunking.\n```\nchunks = split(text)\n```", "ctrl+s")
	mustContain(t, mia, "Almost always chunking.", "chunks = split(text)", "reply posted")

	// tom opens it and marks the reply helpful. There is no accepting an
	// answer: a does nothing, and nothing on screen offers it.
	tom.Update(hub.Event{Kind: hub.Thread, BoardID: tom.threads.board().ID})
	press(tom, "enter", "j", "+", "a")
	mustContain(t, tom, "1 person found this helpful", "? question")
	if s := screen(tom); strings.Contains(s, "answer") || strings.Contains(s, "✓") {
		t.Fatalf("the post still speaks of answers:\n%s", s)
	}
	dump(t, "03-thread", tom)

}

func TestChatIsLiveAndTurnsIntoThreads(t *testing.T) {
	w := newWorld(t)
	sam := w.join(t, 1, "sam")
	mia := w.join(t, 2, "mhale")
	// Deliver hub events synchronously to both models.
	w.hub = nil
	deliver := func(e hub.Event) { sam.Update(e); mia.Update(e) }
	h := hub.New()
	sam.hub, mia.hub = h, h
	h.Subscribe(sam.me.ID, sam.me.Handle, func(hub.Event) {})
	h.Subscribe(mia.me.ID, mia.me.Handle, func(hub.Event) {})
	press(sam, "esc", "2")
	press(mia, "esc")
	// Arriving on chat does not focus the input: 1 and 3 still switch tabs.
	if sam.chat.typing {
		t.Fatal("the chat input took focus on arrival")
	}
	mustContain(t, sam, "› press enter to type")
	press(sam, "3", "2", "1", "2")
	if sam.tab != tabChat || sam.chat.typing || sam.chat.input.Value() != "" {
		t.Fatalf("tab keys did not switch freely: tab=%d typing=%v input=%q", sam.tab, sam.chat.typing, sam.chat.input.Value())
	}
	press(sam, "enter")

	press(sam, "can pgbouncer do prepared statements in transaction mode?", "enter")
	deliver(hub.Event{Kind: hub.Chat, Room: lobbyKey, MemberID: sam.me.ID})
	// mia is on the threads tab, so the chat tab shows an unread count.
	mustContain(t, mia, "2 chat (1)")
	press(mia, "2", "enter")
	mustContain(t, mia, "@sam can pgbouncer do prepared statements", "HERE NOW · 2")
	press(mia, "yes, from 1.21 on", "enter")
	deliver(hub.Event{Kind: hub.Chat, Room: lobbyKey, MemberID: mia.me.ID})
	mustContain(t, sam, "@mhale yes, from 1.21 on")
	dump(t, "04-chat", sam)

	// sam selects both messages and turns them into a thread on general.
	press(sam, "esc", "v", "k")
	mustContain(t, sam, "2 selected", "makes a post in general")
	dump(t, "05-chat-select", sam)
	press(sam, "t")
	if sam.compose == nil {
		t.Fatalf("composer did not open: %s", sam.flash)
	}
	mustContain(t, sam, "new post in general", "@mhale: yes, from 1.21 on")
	dump(t, "06-compose", sam)
	press(sam, "ctrl+s")
	mustContain(t, sam, "posted in general", "can pgbouncer do prepared statements")
}

func TestPeopleFilterAndProfile(t *testing.T) {
	w := newWorld(t)
	jlee := w.join(t, 1, "jlee")
	press(jlee, "tab", "rust, go", "tab", "ml infra", "tab", "space", "ctrl+s")
	priya := w.join(t, 2, "priya")
	press(priya, "tab", "ml, writing", "tab", "rust", "ctrl+s")

	press(priya, "3")
	mustContain(t, priya, "@jlee", "@priya", "people · 2", "You are learning rust. 1 person here can help with it, 1 open to mentoring.")
	press(priya, "/", "postgres")
	mustContain(t, priya, "people · 0", "Nobody matches")
	press(priya, "enter", "esc", "/", "rust", "enter")
	mustContain(t, priya, "people · 2", "CAN HELP WITH")
	// People who can help with the filter sort first.
	if priya.people.list[0].Handle != "jlee" {
		t.Fatalf("expected jlee first, got %s", priya.people.list[0].Handle)
	}
	dump(t, "07-people", priya)

	// Handles must be unique.
	press(priya, "e")
	for range "priya" {
		priya.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	press(priya, "jlee", "ctrl+s")
	if !priya.isErr || !strings.Contains(priya.flash, "taken") {
		t.Fatalf("expected handle-taken error, got %q", priya.flash)
	}
}

func TestJoiningABoardAddsItsRoom(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "dana")
	press(a, "esc")
	if len(a.chat.rooms) != 2 { // lobby + general
		t.Fatalf("rooms = %d, want 2", len(a.chat.rooms))
	}
	press(a, "b", "j", "space")
	mustContain(t, a, "joined ai")
	press(a, "q", "2")
	mustContain(t, a, "YOUR BOARDS", "ai")
	if len(a.chat.rooms) != 3 {
		t.Fatalf("rooms = %d, want 3", len(a.chat.rooms))
	}
}

func TestReplyBoxSitsUnderTheThread(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc", "n", "Inline reply", "tab", "First post body.", "ctrl+s", "enter", "r")
	if a.compose == nil || !a.compose.reply {
		t.Fatal("reply composer did not open")
	}
	// The thread is still on screen above the box, and the frame is intact.
	mustContain(t, a, "general › Inline reply", "First post body.", "reply to original post (OP) ›", "ctrl+s send")
	lines := strings.Split(screen(a), "\n")
	if len(lines) != a.h {
		t.Fatalf("%d lines, want %d", len(lines), a.h)
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got != a.w {
			t.Fatalf("line %d is %d wide, want %d", i, got, a.w)
		}
	}
	dump(t, "08-reply", a)
	press(a, "Second post.", "ctrl+s")
	if a.compose != nil || a.threads.reserve != 0 {
		t.Fatalf("composer did not close cleanly: reserve=%d flash=%q", a.threads.reserve, a.flash)
	}
	mustContain(t, a, "Second post.", "reply posted")
	// Discarding also gives the rows back.
	press(a, "r", "esc", "esc")
	if a.threads.reserve != 0 {
		t.Fatal("reserve not reset after discard")
	}
}

// Every painted body row must carry the page background from first cell to
// last, including across styled runs and selection bars.
func TestBodyRowsArePaintedEdgeToEdge(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "dana")
	press(a, "esc")
	rows := strings.Split(a.View().Content, "\n")
	for i, row := range rows[1 : len(rows)-1] {
		if !strings.HasPrefix(row, sgrPage) {
			t.Fatalf("body row %d does not start with the page background: %q", i, row)
		}
		// After any reset that is not the last thing on the row, a
		// background must be set again before more text is printed.
		rest := row
		for {
			j := strings.Index(rest, sgrReset)
			if j < 0 || j+len(sgrReset) == len(rest) {
				break
			}
			rest = rest[j+len(sgrReset):]
			if !strings.HasPrefix(rest, sgrPage) && !strings.HasPrefix(rest, sgrSel) && !strings.HasPrefix(rest, sgrReset) {
				t.Fatalf("body row %d drops its background mid-row: %q", i, rest)
			}
		}
	}
}

// Posts in an open thread are divided by a faint rule: one between each
// pair, none under the last.
func TestPostsAreDividedByARule(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc", "n", "Rules", "tab", "first post", "ctrl+s", "enter")
	rules := func() (n int) {
		lines, _ := a.threads.layout(a, 80)
		for _, l := range lines {
			if strings.HasPrefix(ansi.Strip(l), strings.Repeat("─", 80)) {
				n++
			}
		}
		return n
	}
	if got := rules(); got != 0 {
		t.Fatalf("one post, %d rules, want 0", got)
	}
	press(a, "r", "second post", "ctrl+s", "r", "third post", "ctrl+s")
	if got := rules(); got != 2 {
		t.Fatalf("three posts, %d rules, want 2", got)
	}
	// The rule is the line color, not text color, and has no cursor mark.
	lines, starts := a.threads.layout(a, 80)
	rule := lines[starts[1]-1]
	if !strings.Contains(rule, "46;54;69") || strings.Contains(rule, "▌") {
		t.Fatalf("rule is not a plain faint line: %q", rule)
	}
	dump(t, "10-thread-rules", a)
}

// Replies chain: r answers the selected post, at any depth, and each reply
// sits under the one it answers.
func TestRepliesNestAsDeepAsTheConversationGoes(t *testing.T) {
	w := newWorld(t)
	tom := w.join(t, 1, "tomk")
	mia := w.join(t, 2, "mia")
	press(tom, "esc", "n", "Nesting", "tab", "opening", "ctrl+s", "enter")
	press(mia, "esc")
	mia.Update(hub.Event{Kind: hub.Thread, BoardID: mia.threads.board().ID})
	press(mia, "l", "l")
	sync := func() {
		for _, a := range []*App{tom, mia} {
			a.Update(hub.Event{Kind: hub.Thread, BoardID: a.threads.board().ID, ThreadID: a.threads.open.ID})
		}
	}
	shape := func(a *App) string {
		var out []string
		for i, p := range a.threads.posts {
			out = append(out, fmt.Sprintf("%d:%s", a.threads.depth[i], p.Body))
		}
		return strings.Join(out, " ")
	}

	// Two replies to the thread, then a chain under the first.
	press(tom, "r", "a", "ctrl+s") // cursor was on the opening post
	press(tom, "R", "b", "ctrl+s") // R: the thread, though the cursor is on a
	sync()
	if got := shape(mia); got != "0:opening 1:a 1:b" {
		t.Fatalf("flat replies = %q", got)
	}
	press(mia, "j") // on a
	mustContain(t, mia, "r  reply to selected", "R  reply to original post (OP)")
	press(mia, "r")
	mustContain(t, mia, "reply to @tomk ›")
	press(mia, "a1", "ctrl+s")
	if mia.threads.post().Body != "a1" {
		t.Fatalf("after replying the cursor is on %q, want the new reply", mia.threads.post().Body)
	}
	press(mia, "r", "a1x", "ctrl+s", "r", "a1xy", "ctrl+s") // each answers the one before
	sync()
	want := "0:opening 1:a 2:a1 3:a1x 4:a1xy 1:b"
	if got := shape(mia); got != want {
		t.Fatalf("mia sees %q, want %q", got, want)
	}
	if got := shape(tom); got != want {
		t.Fatalf("tom sees %q, want %q", got, want)
	}

	// Each level is pushed further right, and a nested reply names its parent.
	lines, starts := mia.threads.layout(mia, 100)
	col := func(i int) int {
		body := string([]rune(ansi.Strip(lines[starts[i]+1]))[2:]) // the body line, past the cursor mark
		return len(body) - len(strings.TrimLeft(body, " "))
	}
	for i := 1; i <= 4; i++ {
		if col(i) <= col(i-1) {
			t.Fatalf("post %d is not indented past its parent: %d vs %d", i, col(i), col(i-1))
		}
	}
	if col(5) != col(1) {
		t.Fatalf("a reply to the thread should line up with the other one: %d vs %d", col(5), col(1))
	}
	// A reply's header is its author and the time, at any depth: the
	// nesting already shows what it answers.
	for i := 1; i <= 5; i++ {
		head := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ansi.Strip(lines[starts[i]])), "▌"))
		if strings.Contains(head, "↳") || !strings.HasPrefix(head, "@"+tom.threads.posts[i].AuthorHandle+" · ") {
			t.Fatalf("reply %d header = %q, want @handle and the time", i, head)
		}
	}

	// A reply landing above the cursor does not move it off its post.
	press(tom, "g", "j", "j") // tom is on a1
	if tom.threads.post().Body != "a1" {
		t.Fatalf("tom is on %q", tom.threads.post().Body)
	}
	press(mia, "g", "j", "r", "a2", "ctrl+s") // mia answers a
	sync()
	if tom.threads.post().Body != "a1" {
		t.Fatalf("a new reply moved tom's cursor to %q", tom.threads.post().Body)
	}
	if got := shape(tom); got != "0:opening 1:a 2:a1 3:a1x 4:a1xy 2:a2 1:b" {
		t.Fatalf("after a2: %q", got)
	}
	dump(t, "11-nested-replies", mia)

	// Very deep chains stop moving right and still fit a narrow terminal.
	for range 12 {
		press(mia, "G", "k", "r", "deeper", "ctrl+s")
	}
	mia.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for i, l := range strings.Split(screen(mia), "\n") {
		if got := ansi.StringWidth(l); got != 80 {
			t.Fatalf("line %d is %d wide, want 80", i, got)
		}
	}
}

// The list of posts is a column of cards: each post whole, with no pane
// beside it. The replies are what opening it is for.
func TestTheListShowsEachPostWhole(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc", "n", "Older post", "tab", "said first", "ctrl+s")
	press(a, "n", "Read me", "tab", "the opening post", "enter", "its second line", "ctrl+s", "enter")
	press(a, "r", "a reply nobody sees from the list", "ctrl+s", "h")
	if a.threads.open != nil {
		t.Fatal("still inside the thread")
	}
	mustContain(t, a, "Read me", "@tomk · 1 reply", "the opening post", "its second line", "Older post", "said first")
	s := screen(a)
	if strings.Contains(s, "a reply nobody sees") || strings.Contains(s, "enter to open") {
		t.Fatalf("the list should show posts, not their replies or a preview pane:\n%s", s)
	}
	// Newest first, each under its own title, the selected one marked all
	// the way down.
	rows := strings.Split(s, "\n")
	at := func(want string) int {
		for y, l := range rows {
			if strings.Contains(l, want) {
				return y
			}
		}
		t.Fatalf("no row says %q", want)
		return 0
	}
	if !(at("Read me") < at("the opening post") && at("its second line") < at("Older post") && at("Older post") < at("said first")) {
		t.Fatalf("cards are out of order:\n%s", s)
	}
	for y := at("Read me"); y <= at("its second line"); y++ {
		if !strings.Contains(rows[y], "│▌") {
			t.Fatalf("row %d of the selected card has no mark: %q", y, rows[y])
		}
	}
	if strings.Contains(rows[at("said first")], "▌") {
		t.Fatal("the other card is marked too")
	}
	// The list has the whole width right of the boards.
	if n := strings.Count(rows[at("the opening post")], "│"); n != 1 {
		t.Fatalf("%d column rules on a list row, want only the one after the boards", n)
	}
	dump(t, "12-cards", a)

	// j moves to the next card and enter opens it.
	press(a, "j", "enter")
	if a.threads.open == nil || a.threads.open.Title != "Older post" {
		t.Fatalf("enter did not open the selected card: %+v", a.threads.open)
	}
}

// A long post is cut short on its card, and says by how much.
func TestALongPostIsCutShortOnItsCard(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	keys := []string{"esc", "n", "Long one", "tab"}
	for i := range 20 {
		keys = append(keys, fmt.Sprintf("line %d", i), "enter")
	}
	press(a, append(keys, "the end", "ctrl+s")...)
	mustContain(t, a, "line 0", "line 11", "… 9 more lines · enter to read on")
	if s := screen(a); strings.Contains(s, "line 12") || strings.Contains(s, "the end") {
		t.Fatalf("the card shows more than its share:\n%s", s)
	}
	press(a, "enter")
	mustContain(t, a, "line 12", "the end")
}

// With more cards than fit, the list scrolls by lines to keep the selected
// card whole on screen, and every frame stays the terminal's size.
func TestTheListScrollsToTheSelectedCard(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc")
	for i := range 12 {
		press(a, "n", fmt.Sprintf("Post %d", i), "tab", fmt.Sprintf("body %d", i), "enter", "more", "ctrl+s")
	}
	// The newest is on top and selected.
	mustContain(t, a, "Post 11", "body 11")
	if strings.Contains(screen(a), "Post 0") {
		t.Fatal("twelve cards should not fit")
	}
	for range 11 {
		press(a, "j")
		cur := a.threads.current()
		mustContain(t, a, cur.Title, "body "+strings.TrimPrefix(cur.Title, "Post "))
	}
	mustContain(t, a, "Post 0", "body 0")
	if strings.Contains(screen(a), "Post 11") {
		t.Fatal("the list did not scroll")
	}
	for i, l := range strings.Split(screen(a), "\n") {
		if got := ansi.StringWidth(l); got != a.w {
			t.Fatalf("line %d is %d wide, want %d", i, got, a.w)
		}
	}
	if n := len(strings.Split(screen(a), "\n")); n != a.h {
		t.Fatalf("%d rows, want %d", n, a.h)
	}
	press(a, "k", "k", "k", "k", "k", "k", "k", "k", "k", "k", "k")
	mustContain(t, a, "Post 11", "body 11")
}

// A post taller than the screen can be read to its end: j goes further
// through it before it goes to the next one, and k comes back the same way.
func TestATallPostScrollsBeforeTheCursorMoves(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	keys := []string{"esc", "n", "Tall", "tab"}
	for i := range 60 {
		keys = append(keys, fmt.Sprintf("row %d", i), "enter")
	}
	press(a, append(keys, "last row", "ctrl+s", "enter")...)
	press(a, "R", "the reply", "ctrl+s", "g")
	mustContain(t, a, "row 0")
	if strings.Contains(screen(a), "last row") {
		t.Fatal("sixty rows should not fit")
	}
	steps := 0
	for a.threads.pi == 0 && steps < 20 {
		press(a, "j")
		steps++
		if a.threads.pi == 0 && strings.Contains(screen(a), "last row") {
			break
		}
	}
	if a.threads.pi != 0 || !strings.Contains(screen(a), "last row") {
		t.Fatalf("j left the post after %d presses without showing its end", steps)
	}
	press(a, "j")
	if a.threads.pi != 1 {
		t.Fatal("j at the end of the post should go to the reply")
	}
	mustContain(t, a, "the reply")
	// Back up: the post is entered from its end.
	press(a, "k")
	if a.threads.pi != 0 || !strings.Contains(screen(a), "last row") || strings.Contains(screen(a), "row 0\n") {
		t.Fatal("k should land on the end of the tall post")
	}
	for range 20 {
		press(a, "k")
	}
	mustContain(t, a, "row 0", "row 1")
}

// esc in a draft stops the typing, as in vim, so ":w" can be typed. Only a
// second esc leaves, and the first says what that would lose.
func TestEscPausesADraftBeforeItDiscardsIt(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc", "n", "Keep me", "tab", "typed with care", "esc")
	if a.compose == nil {
		t.Fatal("the first esc closed the draft")
	}
	mustContain(t, a, "Keep me", "typed with care", "not posted yet · :w posts it · esc again discards your draft · i keeps writing")
	// Keys that are not commands change nothing while paused, and the
	// bottom line goes on saying what the keys are.
	press(a, "x", "j", "q")
	if a.compose == nil || a.compose.body.Value() != "typed with care" || a.compose.title.Value() != "Keep me" {
		t.Fatal("a stray key changed the draft")
	}
	mustContain(t, a, ":w post", "i keep writing", "esc discard draft", ": commands")
	// i goes back to writing, where it was.
	press(a, "i", " and more", "esc")
	if got := a.compose.body.Value(); got != "typed with care and more" {
		t.Fatalf("body = %q", got)
	}
	// The command line opens with ":", and closing it leaves the draft
	// paused, not typing.
	press(a, ":")
	if a.line == nil {
		t.Fatal(": did not open the command line")
	}
	press(a, "esc")
	if a.line != nil || a.compose == nil || !a.compose.paused {
		t.Fatal("closing the command line should leave the draft as it was")
	}
	press(a, ":", "w", "enter")
	if a.compose != nil {
		t.Fatal(":w did not post the draft")
	}
	mustContain(t, a, "Keep me", "typed with care and more", "posted in general")

	// The second esc discards, and says so.
	press(a, "n", "Lose me", "esc", "esc")
	if a.compose != nil {
		t.Fatal("the second esc did not close the draft")
	}
	mustContain(t, a, "draft discarded")
	if strings.Contains(screen(a), "Lose me") {
		t.Fatal("the discarded draft was posted")
	}

	// Nothing typed: no warning about a draft, and nothing "discarded".
	press(a, "n", "esc")
	mustContain(t, a, "esc again closes this")
	if strings.Contains(screen(a), "discard") {
		t.Fatalf("an empty draft is nothing to lose:\n%s", screen(a))
	}
	press(a, "esc")
	if a.compose != nil || strings.Contains(screen(a), "draft discarded") {
		t.Fatal("closing an empty draft should be quiet")
	}

	// A reply works the same way.
	press(a, "enter", "r", "half a reply", "esc")
	if a.compose == nil {
		t.Fatal("the first esc closed the reply")
	}
	mustContain(t, a, "half a reply", "esc again discards your draft")
	press(a, ":", "w", "enter")
	mustContain(t, a, "half a reply", "reply posted")
}

// An open post reads as a post does anywhere: who wrote it and when, then
// its title, then what it says, and the replies after that.
func TestAnOpenPostLeadsWithAuthorThenTitle(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc", "n", "What the title says", "tab", "what the post says", "ctrl+s", "enter")
	press(a, "R", "a reply", "ctrl+s", "g")
	rows := strings.Split(screen(a), "\n")
	at := func(want string) int {
		for y, l := range rows {
			if strings.Contains(l, want) {
				return y
			}
		}
		t.Fatalf("no row says %q:\n%s", want, screen(a))
		return 0
	}
	author, title, body := at("@tomk · now"), at("What the title says"), at("what the post says")
	if !(author+1 == title && title+2 == body && body < at("a reply")) {
		t.Fatalf("author on row %d, title on %d, text on %d:\n%s", author, title, body, screen(a))
	}
	// The title is white and bold, on the selected post's rows, and the
	// top line names the board alone while the title is in sight.
	lines, _ := a.threads.layout(a, 80)
	if !strings.Contains(lines[1], sStrong.Render("What the title says")) || !strings.Contains(lines[1], "▌") {
		t.Fatalf("title line: %q", lines[1])
	}
	if strings.Contains(rows[2], "What the title says") || !strings.Contains(rows[2], "general") || !strings.Contains(rows[2], "1 reply") {
		t.Fatalf("top line: %q", rows[2])
	}
	// The reply has no title of its own.
	if n := strings.Count(strings.Join(rows[:len(rows)-1], "\n"), "What the title says"); n != 1 {
		t.Fatalf("the title is on screen %d times, want once", n)
	}

	// Scrolled past, the title moves up to the top line, so it is never
	// out of sight.
	for i := range 40 {
		press(a, "R", fmt.Sprintf("reply %d", i), "ctrl+s")
	}
	press(a, "G")
	rows = strings.Split(screen(a), "\n")
	if !strings.Contains(rows[2], "general › What the title says") {
		t.Fatalf("scrolled down, the top line should carry the title: %q", rows[2])
	}
	press(a, "g")
	if rows = strings.Split(screen(a), "\n"); strings.Contains(rows[2], "What the title says") {
		t.Fatalf("back at the top, the title is in the post again: %q", rows[2])
	}
	dump(t, "13-open-post", a)
}

// Tab in chat is for finishing a name. When there is none to finish it
// does nothing: the message keeps the keyboard, and esc is the way out.
func TestTabStaysInTheChatMessage(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	w.join(t, 2, "sandy")
	press(a, "esc", "2", "enter", "hello ", "tab", "there")
	if !a.chat.typing || a.chat.input.Value() != "hello there" {
		t.Fatalf("tab left the message: typing=%v value=%q", a.chat.typing, a.chat.input.Value())
	}
	// It still finishes a name.
	press(a, " @san", "tab")
	if got := a.chat.input.Value(); !a.chat.typing || !strings.HasPrefix(got, "hello there @sandy") {
		t.Fatalf("tab did not finish the name: %q", got)
	}
	press(a, "esc")
	if a.chat.typing {
		t.Fatal("esc should leave the message")
	}
}
