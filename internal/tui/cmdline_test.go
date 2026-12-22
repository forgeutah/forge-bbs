package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// flashed fails unless the status bar is saying want.
func flashed(t *testing.T, a *App, want string) {
	t.Helper()
	if !strings.Contains(a.flash, want) {
		t.Fatalf("flash = %q, want %q", a.flash, want)
	}
}

func TestColonOpensACommandLineThatRunsWhatIsTyped(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc", "h") // h does nothing here but clear the welcome message
	mustContain(t, a, ": commands")

	// It lists what fits as it is typed, and tab completes.
	press(a, ":")
	if a.line == nil || !a.line.ex {
		t.Fatal(": did not open the command line")
	}
	mustContain(t, a, ":q", ":b <board>", "Open board", "tab completes")
	dump(t, "30-command-line", a)
	press(a, "bo", "tab")
	if got := a.line.input.Value(); got != "boards" {
		t.Fatalf("tab completed to %q, want boards", got)
	}
	press(a, "enter")
	if a.line != nil || !a.threads.dir {
		t.Fatal(":boards did not open the list of every board")
	}

	// A board by name, or the start of one.
	press(a, ":", "b a")
	mustContain(t, a, "Open board ai")
	press(a, "enter")
	if b := a.threads.board(); a.threads.dir || b == nil || b.Slug != "ai" {
		t.Fatalf(":b a did not open ai: dir=%v board=%v", a.threads.dir, b)
	}
	press(a, ":", "b nowhere", "enter")
	flashed(t, a, "there is no board called nowhere")

	// Tabs, with what to look for.
	press(a, ":", "chat lobby", "enter")
	if a.tab != tabChat || a.chat.room().label != "lobby" {
		t.Fatalf(":chat lobby landed on tab %d, room %q", a.tab, a.chat.room().label)
	}
	press(a, ":", "people rust", "enter")
	if a.tab != tabPeople || a.people.filter.Value() != "rust" {
		t.Fatalf(":people rust: tab %d filter %q", a.tab, a.people.filter.Value())
	}

	// What is not a command says so, as does one this screen cannot do.
	press(a, ":", "frobnicate", "enter")
	flashed(t, a, "E492: Not an editor command: frobnicate")
	press(a, ":", "w", "enter")
	flashed(t, a, "nothing to save here")
	press(a, ":", "new", "enter")
	flashed(t, a, "a post starts on a board")

	// esc and backspace on an empty line put it away.
	press(a, ":", "esc")
	if a.line != nil {
		t.Fatal("esc left the command line open")
	}
	press(a, ":", "x", "backspace", "backspace")
	if a.line != nil {
		t.Fatal("backspace on an empty line left it open")
	}
}

func TestCommandLineWritesAndQuitsLikeVim(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc")

	// In a text box ":" is a letter. ctrl+k is the way in, and ":" from
	// the empty search is the command line.
	press(a, "n", "Title:", "tab", "body")
	if got := a.compose.title.Value(); got != "Title:" {
		t.Fatalf("title = %q: the colon should have been typed", got)
	}
	mustContain(t, a, "ctrl+k commands")
	press(a, "ctrl+k")
	mustContain(t, a, "What do you want to do?", "Post", "Go back")
	if s := screen(a); strings.Contains(s, "Open board") {
		t.Fatalf("a form offers only what a form can do:\n%s", s)
	}
	dump(t, "31-commands-in-composer", a)
	press(a, ":")
	if a.line == nil || !a.line.ex {
		t.Fatal(": in the empty search did not switch to the command line")
	}

	// :q will not lose a draft; :chat will not walk away from one.
	press(a, "q", "enter")
	flashed(t, a, "E37")
	if a.compose == nil {
		t.Fatal(":q discarded a draft without being told to")
	}
	press(a, "ctrl+k", ":", "chat", "enter")
	flashed(t, a, "finish what you are writing first")
	if a.compose == nil || a.tab != tabThreads {
		t.Fatal(":chat left the composer")
	}

	// :w posts it.
	press(a, "ctrl+k", ":", "w", "enter")
	if a.compose != nil || len(a.threads.list) != 1 || a.threads.list[0].Title != "Title:" {
		t.Fatalf(":w did not post: %q", a.flash)
	}

	// :q! does discard, and :q backs out of a post.
	press(a, "enter", "r", "never mind", "ctrl+k", ":", "q!", "enter")
	if a.compose != nil || a.threads.open == nil {
		t.Fatal(":q! should close the reply box and leave the post open")
	}
	press(a, ":", "q", "enter")
	if a.threads.open != nil {
		t.Fatal(":q did not go back to the list")
	}
}

func TestCtrlKSearchesCommandsByTitle(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc")

	press(a, "ctrl+k")
	if a.line == nil || a.line.ex {
		t.Fatal("ctrl+k did not open the search")
	}
	mustContain(t, a, "What do you want to do?", "New post", "Open board general", "↑/↓ choose")
	dump(t, "32-commands", a)
	// Every row of the screen is still exactly as wide as the terminal.
	for i, l := range strings.Split(screen(a), "\n") {
		if n := ansi.StringWidth(l); n != a.w {
			t.Fatalf("row %d is %d wide, want %d: %q", i, n, a.w, l)
		}
	}

	press(a, "notif")
	if len(a.line.rows) == 0 || a.line.rows[0].title != "Notifications" {
		t.Fatalf("searching notif: rows = %+v", a.line.rows)
	}
	press(a, "enter")
	if a.line != nil || a.threads.mode != viewNotes {
		t.Fatal("enter did not run the highlighted command")
	}

	// The arrows choose; a command that needs a name asks for it.
	press(a, "ctrl+k", "chat in", "down", "up", "enter")
	if a.tab != tabChat {
		t.Fatalf("Chat in lobby: tab = %d", a.tab)
	}
	press(a, "ctrl+k", "filter people", "enter")
	if a.line == nil || !a.line.ex || a.line.input.Value() != "filter " {
		t.Fatal("picking Filter people should put :filter on the command line")
	}
	press(a, "go", "enter")
	if a.tab != tabPeople || a.people.filter.Value() != "go" {
		t.Fatalf(":filter go: tab %d filter %q", a.tab, a.people.filter.Value())
	}

	press(a, "ctrl+k", "zzzz")
	mustContain(t, a, "Nothing here is called that.")
	press(a, "ctrl+k")
	if a.line != nil {
		t.Fatal("ctrl+k again should close the search")
	}

	// It works from the chat input, and hands the keyboard back.
	press(a, "2", "enter", "hello", "ctrl+k", "esc", " there")
	if got := a.chat.input.Value(); got != "hello there" {
		t.Fatalf("chat input = %q", got)
	}
	press(a, "ctrl+k", "send", "enter")
	if len(a.chat.msgs) != 1 || a.chat.msgs[0].Body != "hello there" {
		t.Fatalf("Send message did not send: %+v", a.chat.msgs)
	}
}

func TestCommandLineMovesTheCursorAndActsOnPosts(t *testing.T) {
	w := newWorld(t)
	tom, mia := w.join(t, 1, "tomk"), w.join(t, 2, "mia")
	press(tom, "esc")
	press(mia, "esc")
	for _, title := range []string{"one", "two", "three"} {
		press(tom, "n", title, "tab", "x", "ctrl+s")
	}
	tell(tom, mia)

	// :$ and :1 are the last row and the first.
	press(mia, ":", "$", "enter")
	if mia.threads.ti != 2 || mia.threads.focus != focusList {
		t.Fatalf(":$ put the cursor on row %d", mia.threads.ti)
	}
	press(mia, ":", "1", "enter")
	if mia.threads.ti != 0 {
		t.Fatalf(":1 put the cursor on row %d", mia.threads.ti)
	}

	// In a post: reply by name, and what you may not do says why.
	press(mia, "enter", ":", "op", "enter", "a reply", "ctrl+s")
	tell(tom, mia)
	if len(mia.threads.posts) != 2 {
		t.Fatalf(":op did not reply: %d posts", len(mia.threads.posts))
	}
	press(mia, ":", "$", "enter", ":", "helpful", "enter")
	flashed(t, mia, msgMarkOwn)
	press(mia, ":", "accept", "enter")
	flashed(t, mia, msgNotYours)
	press(mia, "ctrl+k")
	if s := screen(mia); strings.Contains(s, "Accept the selected reply") {
		t.Fatalf("the search offers what this member cannot do:\n%s", s)
	}
	press(mia, "esc")

	// The author can.
	press(tom, "enter", ":", "$", "enter", ":", "accept", "enter")
	if !tom.threads.open.Answered() {
		t.Fatalf("tom's :accept did not take: %q", tom.flash)
	}

	// :join and :leave are the board on screen.
	press(mia, ":", "b ai", "enter", ":", "join", "enter")
	flashed(t, mia, "joined ai")
	press(mia, ":", "join", "enter")
	flashed(t, mia, "you are already in ai")
	press(mia, ":", "bp", "enter")
	if b := mia.threads.board(); b == nil || b.Slug != "general" {
		t.Fatalf(":bp from ai landed on %v", b)
	}
}
