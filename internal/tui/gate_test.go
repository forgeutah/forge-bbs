package tui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/forgeutah/forge-bbs/internal/store"
)

type fakeLinker struct {
	id        *store.Identity
	lookupErr error
	enrollErr error
	enrolls   int
	lookups   int
}

func (f *fakeLinker) Lookup(context.Context) (store.Identity, error) {
	f.lookups++
	if f.lookupErr != nil {
		return store.Identity{}, f.lookupErr
	}
	if f.id == nil {
		return store.Identity{}, ErrNotLinked
	}
	return *f.id, nil
}

func (f *fakeLinker) Enroll(context.Context) (Link, error) {
	f.enrolls++
	if f.enrollErr != nil {
		return Link{}, f.enrollErr
	}
	return Link{URL: "https://auth.forgeut.dev/ssh/enroll/Zm9yZ2UtYmJzLXRlc3QtdG9rZW4tMDEyMzQ1Njc4OWFi", ExpiresAt: time.Now().Add(10 * time.Minute)}, nil
}

// run executes a command and feeds its message back, the way the Bubble Tea
// runtime would. Tick commands are skipped: tests send ticks themselves.
func run(t *testing.T, m tea.Model, cmd tea.Cmd) tea.Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		next, _ := m.Update(msg)
		return next
	case <-time.After(50 * time.Millisecond):
		return m // a tick
	}
}

func gateScreen(m tea.Model) string { return ansi.Strip(m.View().Content) }

const testFP = "SHA256:k3QfA0pV5m2n8c1ZxY7wLr4tUu9Hs6Jd3Ee0Bb1Cc2D"

func newTestGate(l Linker, entered *store.Identity) *Gate {
	return NewGate(context.Background(), l, testFP, 100, 30, 15*time.Minute, func(id store.Identity, w, h int) (tea.Model, error) {
		*entered = id
		return &stubApp{}, nil
	})
}

type stubApp struct{}

func (s *stubApp) Init() tea.Cmd                       { return nil }
func (s *stubApp) Update(tea.Msg) (tea.Model, tea.Cmd) { return s, nil }
func (s *stubApp) View() tea.View                      { return tea.NewView("the app") }

func TestGateShowsTheLinkThenHandsOver(t *testing.T) {
	link := &fakeLinker{}
	var entered store.Identity
	g := newTestGate(link, &entered)
	var m tea.Model = run(t, g, g.Init())

	s := gateScreen(m)
	for _, want := range []string{"› 1 identity", "This key is new here", testFP, "https://auth.forgeut.dev/ssh/enroll/Zm9yZ2UtYmJzLXRlc3QtdG9rZW4tMDEyMzQ1Njc4OWFi", "Check that the page shows the fingerprint", "Time left: ", "2 boards", "3 profile"} {
		if !strings.Contains(s, want) {
			t.Fatalf("gate is missing %q:\n%s", want, s)
		}
	}
	if dir := os.Getenv("FORGE_BBS_SCREENS"); dir != "" {
		os.WriteFile(dir+"/00-gate.txt", []byte(s), 0o644)
	}
	// Every row is exactly the terminal width, like the app's frames.
	for i, l := range strings.Split(s, "\n") {
		if ansi.StringWidth(l) != 100 {
			t.Fatalf("row %d is %d wide", i, ansi.StringWidth(l))
		}
	}

	// Not signed in yet: a poll changes nothing.
	next, cmd := m.Update(gateTickMsg{})
	m = run(t, next, cmd)
	if _, still := m.(*Gate); !still || entered.ForgeUserID != 0 {
		t.Fatal("gate let someone through before they were linked")
	}

	// They sign in; the next poll hands the session to the app.
	link.id = &store.Identity{ForgeUserID: 42, Email: "alice@example.com", Name: "Alice"}
	next, cmd = m.Update(gateTickMsg{})
	m = run(t, next, cmd)
	if _, isGate := m.(*Gate); isGate || entered.ForgeUserID != 42 {
		t.Fatalf("gate did not hand over: model=%T entered=%+v", m, entered)
	}
}

func TestGateExpiredLinkStopsPollingUntilRenewed(t *testing.T) {
	link := &fakeLinker{}
	var entered store.Identity
	g := newTestGate(link, &entered)
	var m tea.Model = run(t, g, g.Init())

	clock := time.Now().Add(11 * time.Minute)
	g.now = func() time.Time { return clock }
	before := link.lookups
	next, cmd := m.Update(gateTickMsg{})
	m = run(t, next, cmd)
	if link.lookups != before {
		t.Fatal("gate kept polling after the link expired")
	}
	if s := gateScreen(m); !strings.Contains(s, "That link expired") || strings.Contains(s, "/ssh/enroll/") {
		t.Fatalf("expired screen:\n%s", s)
	}

	g.now = time.Now
	next, cmd = m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	m = run(t, next, cmd)
	if link.enrolls != 2 || !strings.Contains(gateScreen(m), "/ssh/enroll/") {
		t.Fatalf("r did not fetch a new link (enrolls=%d)", link.enrolls)
	}
}

func TestGateProblemsAreShownAndNeverLetAnyoneIn(t *testing.T) {
	var entered store.Identity

	// Cannot get a link at all.
	link := &fakeLinker{enrollErr: errors.New("proxy down")}
	g := newTestGate(link, &entered)
	m := run(t, g, g.Init())
	if s := gateScreen(m); !strings.Contains(s, "Could not get a sign-in link") {
		t.Fatalf("screen:\n%s", s)
	}

	// Lookups failing is not the same as being linked.
	link = &fakeLinker{lookupErr: errors.New("timeout")}
	g = newTestGate(link, &entered)
	m = run(t, g, g.Init())
	next, cmd := m.Update(gateTickMsg{})
	m = run(t, next, cmd)
	if _, still := m.(*Gate); !still || entered.ForgeUserID != 0 {
		t.Fatal("a failed lookup let someone in")
	}
	if s := gateScreen(m); !strings.Contains(s, "Having trouble reaching Forge sign-in") {
		t.Fatalf("screen:\n%s", s)
	}

	// The key got linked between lookup and enroll: straight in.
	link = &fakeLinker{enrollErr: ErrAlreadyLinked, id: &store.Identity{ForgeUserID: 7}}
	g = newTestGate(link, &entered)
	next = run(t, g, g.Init())
	// Init's message triggers a lookup command; run it.
	_, cmd = g.Update(gateLinkMsg{err: ErrAlreadyLinked})
	m = run(t, next, cmd)
	if entered.ForgeUserID != 7 {
		t.Fatalf("already-linked key was not let in: %T", m)
	}
}

func TestGateTimesOutAndStopsLettingPeopleIn(t *testing.T) {
	link := &fakeLinker{}
	var entered store.Identity
	g := NewGate(context.Background(), link, testFP, 100, 30, 5*time.Minute, func(id store.Identity, w, h int) (tea.Model, error) {
		entered = id
		return &stubApp{}, nil
	})
	gaveUp := 0
	g.OnGiveUp = func() { gaveUp++ }
	var m tea.Model = run(t, g, g.Init())
	if s := gateScreen(m); !strings.Contains(s, "Time left: 5:00") && !strings.Contains(s, "Time left: 4:59") {
		t.Fatalf("countdown should follow the 5 minute deadline, not the 10 minute link:\n%s", s)
	}

	// Past the deadline the next tick gives up.
	clock := time.Now().Add(5*time.Minute + time.Second)
	g.now = func() time.Time { return clock }
	lookups := link.lookups
	m, _ = m.Update(gateTickMsg{})
	if !g.TimedOut() || link.lookups != lookups {
		t.Fatalf("timedOut=%v lookups=%d (was %d)", g.TimedOut(), link.lookups, lookups)
	}
	if s := gateScreen(m); !strings.Contains(s, "Sign-in timed out") || strings.Contains(s, "/ssh/enroll/") {
		t.Fatalf("timed-out screen:\n%s", s)
	}

	// A late answer, a new-link request or another tick changes nothing.
	link.id = &store.Identity{ForgeUserID: 42}
	m, _ = m.Update(gateLookupMsg{id: *link.id})
	m, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	if _, still := m.(*Gate); !still || entered.ForgeUserID != 0 || cmd != nil || link.enrolls != 1 {
		t.Fatalf("timed-out gate still acted: model=%T entered=%+v enrolls=%d", m, entered, link.enrolls)
	}

	// Giving up is reported exactly once, however many ticks follow.
	m, _ = m.Update(gateTickMsg{})
	if gaveUp != 1 {
		t.Fatalf("OnGiveUp called %d times, want 1", gaveUp)
	}

	// The goodbye message ends the session.
	_, cmd = m.Update(gateGoodbyeMsg{})
	if cmd == nil {
		t.Fatal("no quit after the goodbye")
	}
	if _, isQuit := cmd().(tea.QuitMsg); !isQuit {
		t.Fatal("goodbye did not quit the program")
	}
}

func TestGateQuitCountsAsGivingUpButSigningInDoesNot(t *testing.T) {
	var entered store.Identity
	gaveUp := 0

	g := newTestGate(&fakeLinker{}, &entered)
	g.OnGiveUp = func() { gaveUp++ }
	m := run(t, g, g.Init())
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if gaveUp != 1 {
		t.Fatalf("quitting: OnGiveUp called %d times, want 1", gaveUp)
	}

	gaveUp = 0
	link := &fakeLinker{}
	g = newTestGate(link, &entered)
	g.OnGiveUp = func() { gaveUp++ }
	m = run(t, g, g.Init())
	link.id = &store.Identity{ForgeUserID: 9}
	next, cmd := m.Update(gateTickMsg{})
	run(t, next, cmd)
	if gaveUp != 0 || entered.ForgeUserID != 9 {
		t.Fatalf("signing in: gaveUp=%d entered=%+v", gaveUp, entered)
	}
}
