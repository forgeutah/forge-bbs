package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/forgeutah/forge-bbs/internal/store"
)

// ErrNotLinked is what a Linker's Lookup returns while the key has no Forge
// account yet.
var ErrNotLinked = errors.New("key is not linked to a Forge account yet")

// ErrAlreadyLinked is what a Linker's Enroll returns when the key got linked
// in the meantime. The gate just looks it up.
var ErrAlreadyLinked = errors.New("key is already linked")

// Link is a one-time sign-in link for the session's key.
type Link struct {
	URL       string
	ExpiresAt time.Time
}

// Linker links the session's SSH key to a Forge account. It is bound to the
// key the session authenticated with; the gate never sees or chooses a key.
type Linker interface {
	// Lookup returns the member the key belongs to, or ErrNotLinked.
	Lookup(ctx context.Context) (store.Identity, error)
	// Enroll returns a fresh link, or ErrAlreadyLinked.
	Enroll(ctx context.Context) (Link, error)
}

// EnterFunc turns a resolved identity into the member's session model.
type EnterFunc func(id store.Identity, width, height int) (tea.Model, error)

const gatePoll = 2 * time.Second

// DefaultLoginTimeout is how long someone may sit on the sign-in screen.
const DefaultLoginTimeout = 5 * time.Minute

// gateGoodbye is how long the "timed out" notice stays up before the
// session is closed.
const gateGoodbye = 3 * time.Second

// Gate is the screen a new SSH key lands on. It shows the sign-in link and
// polls until forge-proxy says who the key belongs to, then hands the
// session over to the app.
type Gate struct {
	ctx         context.Context
	link        Linker
	fingerprint string
	enter       EnterFunc
	// OnGiveUp, when set, is called once if the gate ends without anyone
	// signing in: the wait timed out, or they quit.
	OnGiveUp func()
	gaveUp   bool
	now      func() time.Time
	poll     time.Duration

	w, h     int
	deadline time.Time // sign in by then or the session is closed
	timedOut bool
	cur      Link
	asking   bool   // an Enroll call is in flight
	problem  string // last thing that went wrong, shown under the link
}

// NewGate builds the gate for one session. fingerprint is shown so the
// member can compare it with the page the link opens. The session is closed
// if nobody has signed in after timeout; a new link does not extend it.
func NewGate(ctx context.Context, link Linker, fingerprint string, width, height int, timeout time.Duration, enter EnterFunc) *Gate {
	if timeout <= 0 {
		timeout = DefaultLoginTimeout
	}
	return &Gate{ctx: ctx, link: link, fingerprint: fingerprint, enter: enter, now: time.Now, poll: gatePoll, w: width, h: height, deadline: time.Now().Add(timeout)}
}

// TimedOut reports whether the gate gave up waiting.
func (g *Gate) TimedOut() bool { return g.timedOut }

func (g *Gate) giveUp() {
	if !g.gaveUp {
		g.gaveUp = true
		if g.OnGiveUp != nil {
			g.OnGiveUp()
		}
	}
}

type (
	gateLinkMsg struct {
		link Link
		err  error
	}
	gateLookupMsg struct {
		id  store.Identity
		err error
	}
	gateTickMsg    struct{}
	gateGoodbyeMsg struct{}
)

func (g *Gate) enrollCmd() tea.Cmd {
	g.asking = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(g.ctx, 8*time.Second)
		defer cancel()
		l, err := g.link.Enroll(ctx)
		return gateLinkMsg{l, err}
	}
}

func (g *Gate) lookupCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(g.ctx, 8*time.Second)
		defer cancel()
		id, err := g.link.Lookup(ctx)
		return gateLookupMsg{id, err}
	}
}

func (g *Gate) tick() tea.Cmd {
	return tea.Tick(g.poll, func(time.Time) tea.Msg { return gateTickMsg{} })
}

func (g *Gate) expired() bool {
	return g.cur.URL != "" && !g.now().Before(g.cur.ExpiresAt)
}

// Init implements tea.Model.
func (g *Gate) Init() tea.Cmd { return g.enrollCmd() }

// Update implements tea.Model.
func (g *Gate) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		g.w, g.h = msg.Width, msg.Height
	case gateGoodbyeMsg:
		return g, tea.Quit
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			g.giveUp()
			return g, tea.Quit
		case "r":
			if !g.asking && !g.timedOut {
				g.problem = ""
				return g, g.enrollCmd()
			}
		}
	case gateLinkMsg:
		g.asking = false
		switch {
		case errors.Is(msg.err, ErrAlreadyLinked):
			return g, g.lookupCmd()
		case msg.err != nil:
			g.problem = "Could not get a sign-in link. Press r to try again."
		default:
			g.cur, g.problem = msg.link, ""
		}
		return g, g.tick()
	case gateTickMsg:
		if g.timedOut {
			return g, nil
		}
		if !g.now().Before(g.deadline) {
			// Out of time. Say so, then hang up.
			g.timedOut = true
			g.giveUp()
			return g, tea.Tick(gateGoodbye, func(time.Time) tea.Msg { return gateGoodbyeMsg{} })
		}
		if g.cur.URL == "" || g.expired() {
			// Nothing to wait on; keep the clock ticking for the display.
			return g, g.tick()
		}
		return g, g.lookupCmd()
	case gateLookupMsg:
		if g.timedOut {
			return g, nil
		}
		switch {
		case msg.err == nil:
			app, err := g.enter(msg.id, g.w, g.h)
			if err != nil {
				g.problem = "Your key is linked, but your account could not be loaded. Press r to try again."
				return g, g.tick()
			}
			return app, app.Init()
		case errors.Is(msg.err, ErrNotLinked):
			g.problem = ""
		default:
			g.problem = "Having trouble reaching Forge sign-in. Still trying."
		}
		return g, g.tick()
	}
	return g, nil
}

// View implements tea.Model.
func (g *Gate) View() tea.View {
	w, h := max(g.w, 20), max(g.h, 6)
	lines := []string{
		"",
		"  " + sStrong.Render("FORGE UTAH"),
		"  " + sDim.Render("Utah's community built for the builders. Share. Learn. Build."),
		"",
		step(1, "identity", "connect this SSH key to your Forge account", false, true),
		"      " + sText.Render("This key is new here:"),
		"      " + sCyan.Render(g.fingerprint),
		"",
	}
	switch {
	case g.timedOut:
		lines = append(lines, "      "+sAmber.Render("Sign-in timed out.")+sText.Render(" Connect again when you are ready."))
	case g.cur.URL == "" && g.problem == "":
		lines = append(lines, "      "+sDim.Render("Getting your sign-in link…"))
	case g.cur.URL == "":
		// No link at all; the problem line below says why.
	case g.expired():
		lines = append(lines, "      "+sAmber.Render("That link expired.")+sText.Render(" Press ")+sStrong.Render("r")+sText.Render(" for a new one."))
	default:
		lines = append(lines, "      "+sText.Render("Open this link and sign in with Slack:"), "")
		linkStyle := lipgloss.NewStyle().Foreground(cWhite).Bold(true).Hyperlink(g.cur.URL)
		for _, l := range wrap(g.cur.URL, w-10) {
			lines = append(lines, "        "+linkStyle.Render(l))
		}
		// Whichever comes first: the link expiring or the session's deadline.
		end := g.cur.ExpiresAt
		if g.deadline.Before(end) {
			end = g.deadline
		}
		left := max(end.Sub(g.now()), 0).Round(time.Second)
		lines = append(lines, "",
			"      "+sText.Render("Check that the page shows the fingerprint above before you sign in."),
			"      "+sDim.Render(fmt.Sprintf("Waiting for you. This screen moves on by itself. Time left: %d:%02d.", int(left.Minutes()), int(left.Seconds())%60)))
	}
	if g.problem != "" && !g.timedOut {
		lines = append(lines, "", "      "+sErr.Render(g.problem))
	}
	lines = append(lines, "",
		step(2, "boards", "", false, false),
		step(3, "profile", "", false, false))

	out := make([]string, 0, h)
	for _, l := range column(lines, w, h-1) {
		out = append(out, paint(l))
	}
	bar := sBar.Render(" ") + sBarKey.Render("r") + sBar.Render(" new link  ") + sBarKey.Render("q") + sBar.Render(" quit")
	out = append(out, fitBar(bar, w))
	v := tea.NewView(strings.Join(out, "\n"))
	v.AltScreen = true
	v.BackgroundColor = cInk1
	v.ForegroundColor = cText
	v.WindowTitle = "forge utah"
	return v
}
