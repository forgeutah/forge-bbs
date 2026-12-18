package tui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// Form stops, in tab order. The boards row only exists on a first connection.
const (
	stopBoards = iota - 1
	stopHandle
	stopHelps
	stopLearning
	stopMentor
	stopPair
	stopTalk
	stopCount = stopTalk + 1
)

// profileForm edits the member's own profile. On a first connection it is
// the welcome screen, and also lets them pick boards.
type profileForm struct {
	first  bool
	inputs [3]textinput.Model // handle, helps, learning
	toggle [3]bool            // mentor, pair, talk
	field  int

	boards []*store.Board
	picks  map[int64]bool
	bcur   int
}

var (
	profileLabels = [3]string{"Handle", "I can help with", "I am learning"}
	toggleLabels  = [3]string{"mentoring", "pairing", "giving a talk"}
)

func newProfileForm(m *store.Member, boards []*store.Board, first bool) *profileForm {
	f := &profileForm{first: first, toggle: [3]bool{m.OpenMentor, m.OpenPair, m.OpenTalk}, picks: map[int64]bool{}}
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
	if first {
		f.boards = boards
		for _, b := range boards {
			f.picks[b.ID] = b.Joined
		}
		f.field = stopBoards
	}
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

// move steps to the next or previous stop, skipping the boards row when the
// form does not have one.
func (f *profileForm) move(d int) tea.Cmd {
	lo := stopHandle
	if f.first {
		lo = stopBoards
	}
	n := stopCount - lo
	f.field = lo + ((f.field-lo+d)%n+n)%n
	return f.focus()
}

func (f *profileForm) update(a *App, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	switch key {
	case "esc":
		a.profile = nil
		if f.first {
			a.say("skipped for now; press 3 then e to fill in your profile")
		}
		return nil
	case "ctrl+s":
		return f.save(a)
	case "tab", "down":
		return f.move(1)
	case "shift+tab", "up":
		return f.move(-1)
	case "enter":
		if f.field == stopTalk {
			return f.save(a)
		}
		return f.move(1)
	}
	switch {
	case f.field == stopBoards:
		switch key {
		case "left", "h":
			f.bcur = clamp(f.bcur-1, 0, len(f.boards)-1)
		case "right", "l":
			f.bcur = clamp(f.bcur+1, 0, len(f.boards)-1)
		case "space":
			if f.bcur < len(f.boards) {
				id := f.boards[f.bcur].ID
				f.picks[id] = !f.picks[id]
			}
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
	})
	if err != nil {
		a.fail(err)
		f.field = stopHandle
		return f.focus()
	}
	for _, b := range f.boards {
		if f.picks[b.ID] != b.Joined {
			a.fail(a.st.SetJoined(a.ctx, b.ID, a.me.ID, f.picks[b.ID]))
		}
	}
	a.profile = nil
	a.reloadMe()
	a.reloadBoards()
	a.chat.buildRooms(a.threads.boards)
	a.reloadPeople()
	a.hub.Publish(hub.Event{Kind: hub.Profile, MemberID: a.me.ID})
	if f.first {
		a.say("welcome, @%s. press ? for keys", a.me.Handle)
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
	return append(lines, row)
}

func (f *profileForm) view(a *App) (string, []hint, string) {
	if !f.first {
		lines := []string{"", "  " + sStrong.Render("Your profile"), "  " + sDim.Render("Name and email come from your Forge account."), ""}
		lines = append(lines, f.fields()...)
		lines = append(lines, "", "    "+sDim.Render("  Separate skills with commas."))
		return strings.Join(lines, "\n"), []hint{{"tab", "next field"}, {"space", "toggle"}, {"ctrl+s", "save"}, {"esc", "cancel"}}, "your profile"
	}

	onBoards := f.field == stopBoards
	lines := []string{
		"",
		"  " + sStrong.Render("FORGE UTAH"),
		"  " + sDim.Render("Utah's community built for the builders. Share. Learn. Build."),
		"",
		step(1, "identity", "", true, false),
		"      " + sText.Render("Signed in as "+a.me.Name+" ("+a.me.Email+")"),
		"      " + sGreen.Render("Your SSH key is linked to your Forge account. No password needed."),
		"",
		step(2, "boards", "space to toggle, ←/→ to move", !onBoards, onBoards),
	}
	// Board checkboxes, wrapped to the terminal.
	row, width := "      ", 6
	for i, b := range f.boards {
		box := "[ ] "
		if f.picks[b.ID] {
			box = "[x] "
		}
		item := box + b.Slug
		if width+len(item)+3 > a.w-2 && width > 6 {
			lines = append(lines, row)
			row, width = "      ", 6
		}
		switch {
		case onBoards && i == f.bcur:
			row += sFlame.Underline(true).Render(item)
		case f.picks[b.ID]:
			row += sStrong.Render(item)
		default:
			row += sDim.Render(item)
		}
		row += "   "
		width += len(item) + 3
	}
	lines = append(lines, row, "")
	lines = append(lines, step(3, "profile", "this is how people find you", false, !onBoards))
	lines = append(lines, f.fields()...)
	lines = append(lines, "", "      "+sDim.Render("Separate skills with commas. You can change all of this later."))
	return strings.Join(lines, "\n"), []hint{{"tab", "next"}, {"space", "toggle"}, {"ctrl+s", "join"}, {"esc", "skip for now"}}, "welcome"
}
