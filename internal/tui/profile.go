package tui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// Form stops, in tab order.
const (
	stopHandle = iota
	stopHelps
	stopLearning
	stopMentor
	stopPair
	stopTalk
	stopIntro
	stopCount = stopIntro + 1
)

// profileForm edits the member's own profile. On a first connection it is
// the welcome screen. Boards are not chosen here: a new member starts in
// general and joins others from the boards list.
type profileForm struct {
	first  bool
	inputs [3]textinput.Model // handle, helps, learning
	toggle [3]bool            // mentor, pair, talk
	intro  bool               // play the login animation
	field  int
}

var (
	profileLabels = [3]string{"Handle", "I can help with", "I am learning"}
	toggleLabels  = [3]string{"mentoring", "pairing", "giving a talk"}
)

func newProfileForm(m *store.Member, first bool) *profileForm {
	f := &profileForm{first: first, toggle: [3]bool{m.OpenMentor, m.OpenPair, m.OpenTalk}, intro: !m.IntroOff}
	values := [3]string{m.Handle, m.Helps, m.Learning}
	hints := [3]string{"how people @ you", "go, postgres, distributed systems", "rust, ml infra"}
	for i := range f.inputs {
		ti := textinput.New()
		ti.Prompt = ""
		ti.Placeholder = hints[i]
		ti.CharLimit = 120
		ti.SetWidth(48)
		ti.SetValue(values[i])
		forgeInput(&ti)
		f.inputs[i] = ti
	}
	f.inputs[0].CharLimit = 20
	f.focus()
	return f
}

func (f *profileForm) focus() tea.Cmd {
	var cmd tea.Cmd
	for i := range f.inputs {
		if i == f.field {
			cmd = f.inputs[i].Focus()
		} else {
			f.inputs[i].Blur()
		}
	}
	return cmd
}

func (f *profileForm) passthrough(msg tea.Msg) tea.Cmd {
	if f.field < stopHandle || f.field > stopLearning {
		return nil
	}
	var cmd tea.Cmd
	f.inputs[f.field], cmd = f.inputs[f.field].Update(msg)
	return cmd
}

// formRows groups the stops into the rows they are drawn on. The three
// "open to" boxes share one.
var formRows = [][]int{{stopHandle}, {stopHelps}, {stopLearning}, {stopMentor, stopPair, stopTalk}, {stopIntro}}

// moveRow steps to the row below or above, wrapping round, and lands on
// its first stop.
func (f *profileForm) moveRow(d int) tea.Cmd {
	at := 0
	for i, row := range formRows {
		for _, stop := range row {
			if stop == f.field {
				at = i
			}
		}
	}
	n := len(formRows)
	f.field = formRows[((at+d)%n+n)%n][0]
	return f.focus()
}

// move steps to the next or previous stop, wrapping round.
func (f *profileForm) move(d int) tea.Cmd {
	f.field = ((f.field+d)%stopCount + stopCount) % stopCount
	return f.focus()
}

func (f *profileForm) update(a *App, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	switch key {
	case "esc":
		a.profile = nil
		if f.first {
			a.say("skipped for now. 3 then e edits your profile, b lists all boards")
		}
		return nil
	case "ctrl+s":
		return f.save(a)
	case "tab":
		return f.move(1)
	case "shift+tab":
		return f.move(-1)
	case "down":
		return f.moveRow(1)
	case "up":
		return f.moveRow(-1)
	case "left", "right":
		// Along the row of "open to" boxes. In a text field these move the
		// cursor instead, further down.
		if f.field >= stopMentor && f.field <= stopTalk {
			d := 1
			if key == "left" {
				d = -1
			}
			f.field = clamp(f.field+d, stopMentor, stopTalk)
			return nil
		}
	case "enter":
		if f.field == stopCount-1 {
			return f.save(a)
		}
		return f.move(1)
	}
	switch {
	case f.field == stopIntro:
		if key == "space" {
			f.intro = !f.intro
		}
		return nil
	case f.field >= stopMentor:
		if key == "space" {
			f.toggle[f.field-stopMentor] = !f.toggle[f.field-stopMentor]
		}
		return nil
	}
	return f.passthrough(msg)
}

func (f *profileForm) save(a *App) tea.Cmd {
	err := a.st.SaveProfile(a.ctx, a.me.ID, store.Profile{
		Handle:     f.inputs[0].Value(),
		Helps:      f.inputs[1].Value(),
		Learning:   f.inputs[2].Value(),
		OpenMentor: f.toggle[0],
		OpenPair:   f.toggle[1],
		OpenTalk:   f.toggle[2],
		IntroOff:   !f.intro,
	})
	if err != nil {
		a.fail(err)
		f.field = stopHandle
		return f.focus()
	}
	a.profile = nil
	a.reloadMe()
	a.reloadBoards()
	a.chat.buildRooms(a.threads.boards)
	a.reloadPeople()
	a.hub.Publish(hub.Event{Kind: hub.Profile, MemberID: a.me.ID})
	if f.first {
		a.tab = tabThreads
		a.threads.openDir(a)
		a.say("welcome, @%s. you are in general. space joins more boards, q when done", a.me.Handle)
	} else {
		a.say("profile saved")
	}
	return nil
}

// step renders a numbered step heading: done, active or still to come.
func step(n int, label, note string, done, active bool) string {
	title := label
	switch {
	case active:
		title = sFlame.Render("› " + string(rune('0'+n)) + " " + label)
	case done:
		title = sGreen.Render("✓ " + string(rune('0'+n)) + " " + label)
	default:
		title = sDim.Render("  " + string(rune('0'+n)) + " " + label)
	}
	if note != "" {
		title += sDim.Render(" · " + note)
	}
	return "  " + title
}

func (f *profileForm) fields() []string {
	var lines []string
	for i := range f.inputs {
		label := fit(profileLabels[i], 18)
		if f.field == i {
			lines = append(lines, "    "+sFlame.Render("› "+label)+f.inputs[i].View())
		} else {
			lines = append(lines, "    "+sDim.Render("  "+label)+f.inputs[i].View())
		}
	}
	row := "    " + sDim.Render("  "+fit("Open to", 18))
	for i, on := range f.toggle {
		box := "[ ] "
		if on {
			box = "[x] "
		}
		item := box + toggleLabels[i]
		switch {
		case f.field == i+stopMentor:
			row += sFlame.Underline(true).Render(item)
		case on:
			row += sStrong.Render(item)
		default:
			row += sDim.Render(item)
		}
		row += "   "
	}
	box := "[ ] "
	if f.intro {
		box = "[x] "
	}
	item := box + "play the animation when I connect"
	label := sDim.Render("  " + fit("Login intro", 18))
	switch {
	case f.field == stopIntro:
		item = sFlame.Underline(true).Render(item)
	case f.intro:
		item = sStrong.Render(item)
	default:
		item = sDim.Render(item)
	}
	return append(lines, row, "    "+label+item)
}

func (f *profileForm) view(a *App) (string, []hint, string) {
	if !f.first {
		lines := []string{"", "  " + sStrong.Render("Your profile"), "  " + sDim.Render("Name and email come from your Forge account."), ""}
		lines = append(lines, f.fields()...)
		lines = append(lines, "", "    "+sDim.Render("  Separate skills with commas."))
		return strings.Join(lines, "\n"), []hint{{"↑/↓", "move"}, {"←/→", "along a row"}, {"space", "toggle"}, {"ctrl+s", "save"}, {"esc", "cancel"}}, "your profile"
	}

	lines := []string{
		"",
		"  " + sStrong.Render("FORGE UTAH"),
		"  " + sDim.Render("Utah's community built for the builders. Share. Learn. Build."),
		"",
		step(1, "identity", "", true, false),
		"      " + sText.Render("Signed in as "+a.me.Name+" ("+a.me.Email+")"),
		"      " + sGreen.Render("Your SSH key is linked to your Forge account. No password needed."),
		"",
		step(2, "profile", "this is how people find you", false, true),
	}
	lines = append(lines, f.fields()...)
	lines = append(lines, "",
		"      "+sDim.Render("Separate skills with commas. You can change all of this later."),
		"",
		"      "+sText.Render("You start in the ")+sStrong.Render("general")+sText.Render(" board. The list of every board is next, to join more."))
	return strings.Join(lines, "\n"), []hint{{"↑/↓", "move"}, {"space", "toggle"}, {"ctrl+s", "save"}, {"esc", "skip for now"}}, "welcome"
}
