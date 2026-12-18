package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/forgeutah/forge-bbs/internal/store"
)

type peopleView struct {
	list      []*store.Member
	idx       int
	filter    textinput.Model
	filtering bool
	stats     store.MemberStats
	statsFor  int64
	// helpers and mentors count the people who can help with what the
	// viewer says they are learning. Only meaningful with no filter set.
	helpers int
	mentors int
}

// tags splits a comma-separated skill list.
func tags(s string) []string {
	var out []string
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (p *peopleView) countHelpers(me *store.Member) {
	p.helpers, p.mentors = 0, 0
	learning := tags(me.Learning)
	if p.filter.Value() != "" || len(learning) == 0 {
		return
	}
	for _, m := range p.list {
		if m.ID == me.ID {
			continue
		}
		helps := tags(m.Helps)
		match := false
		for _, want := range learning {
			for _, have := range helps {
				if want == have {
					match = true
				}
			}
		}
		if match {
			p.helpers++
			if m.OpenMentor {
				p.mentors++
			}
		}
	}
}

func (p *peopleView) init() {
	p.filter = textinput.New()
	p.filter.Prompt = ""
	p.filter.Placeholder = "a skill, a name, a handle"
	p.filter.CharLimit = 40
	p.filter.SetWidth(30)
	forgeInput(&p.filter)
}

func (p *peopleView) current() *store.Member {
	if p.idx < 0 || p.idx >= len(p.list) {
		return nil
	}
	return p.list[p.idx]
}

func (p *peopleView) loadStats(a *App) {
	m := p.current()
	if m == nil {
		p.statsFor = 0
		return
	}
	st, err := a.st.Stats(a.ctx, m.ID)
	if err != nil {
		a.fail(err)
		return
	}
	p.stats, p.statsFor = st, m.ID
}

func (p *peopleView) passthrough(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	p.filter, cmd = p.filter.Update(msg)
	return cmd
}

func (p *peopleView) updateFilter(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter", "esc", "down":
		p.filtering = false
		p.filter.Blur()
		return nil
	}
	cmd := p.passthrough(msg)
	p.idx = 0
	a.reloadPeople()
	return cmd
}

func (p *peopleView) update(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "q":
		return tea.Quit
	case "j", "down":
		p.idx = clamp(p.idx+1, 0, len(p.list)-1)
		p.loadStats(a)
	case "k", "up":
		p.idx = clamp(p.idx-1, 0, len(p.list)-1)
		p.loadStats(a)
	case "/":
		p.filtering = true
		return p.filter.Focus()
	case "esc":
		if p.filter.Value() != "" {
			p.filter.Reset()
			a.reloadPeople()
		}
	case "e":
		a.profile = newProfileForm(a.me, nil, false)
		return a.profile.focus()
	}
	return nil
}

func openTo(m *store.Member) string {
	var parts []string
	if m.OpenMentor {
		parts = append(parts, "mentor")
	}
	if m.OpenPair {
		parts = append(parts, "pair")
	}
	if m.OpenTalk {
		parts = append(parts, "talk")
	}
	return strings.Join(parts, " · ")
}

func (p *peopleView) view(a *App) (string, []hint, string) {
	h := a.bodyH()
	dw := 0
	if a.w >= 90 {
		dw = 36
	}
	lw := a.w
	if dw > 0 {
		lw = a.w - dw - 1
	}

	hw := 16
	ow := 20
	rest := lw - hw - ow - 4
	helpsW := rest * 55 / 100
	learnW := rest - helpsW

	filter := sDim.Render("/ to filter")
	if p.filtering || p.filter.Value() != "" {
		filter = sFlame.Render("/") + " " + p.filter.View()
	}
	ll := []string{between(" "+sStrong.Render("people")+sDim.Render(fmt.Sprintf(" · %d", len(p.list))), filter+" ", lw)}
	if learning := tags(a.me.Learning); len(learning) > 0 && p.filter.Value() == "" && !p.filtering {
		msg := sText.Render("You are learning ") + sStrong.Render(strings.Join(learning, ", ")) + sText.Render(". ")
		if p.helpers == 0 {
			msg += sDim.Render("Nobody here lists that yet. Ask in a thread.")
		} else {
			msg += sText.Render(plural(p.helpers, "person here can", "people here can")+" help with it") +
				sDim.Render(fmt.Sprintf(", %d open to mentoring.", p.mentors))
		}
		ll = append(ll, sLine.Render(strings.Repeat("─", lw)), fit(" "+msg, lw))
	}
	ll = append(ll,
		sLine.Render(strings.Repeat("─", lw)),
		" "+sLabel.Render(fit("WHO", hw)+" "+fit("CAN HELP WITH", helpsW)+" "+fit("LEARNING", learnW)+" "+fit("OPEN TO", ow)),
		sLine.Render(strings.Repeat("─", lw)),
	)
	if len(p.list) == 0 {
		ll = append(ll, "", " "+sDim.Render("Nobody matches that. Press esc to clear the filter."))
	}
	rows := max(h-len(ll), 1)
	first := clamp(p.idx-rows+1, 0, max(len(p.list)-rows, 0))
	for i := first; i < len(p.list) && i < first+rows; i++ {
		m := p.list[i]
		helps, learning := m.Helps, m.Learning
		if helps == "" {
			helps = "—"
		}
		if learning == "" {
			learning = "—"
		}
		row := sCyan.Render(fit("@"+m.Handle, hw)) + " " + sText.Render(fit(helps, helpsW)) + " " + sDim.Render(fit(learning, learnW)) + " " + sGreen.Render(fit(openTo(m), ow-1))
		if i == p.idx {
			ll = append(ll, cursorRow(row, lw))
			continue
		}
		ll = append(ll, " "+row)
	}
	cols := [][]string{column(ll, lw, h)}

	if dw > 0 {
		var dl []string
		if m := p.current(); m != nil {
			dl = append(dl, " "+sStrong.Render("@"+m.Handle), " "+sDim.Render(fit(m.Name, dw-2)), " "+sDim.Render("member since "+m.CreatedAt.Format("Jan 2006")))
			section := func(label, value string) {
				if value == "" {
					value = "—"
				}
				dl = append(dl, "", " "+sLabel.Render(label))
				for _, l := range wrap(value, dw-2) {
					dl = append(dl, " "+sText.Render(l))
				}
			}
			section("CAN HELP WITH", m.Helps)
			section("LEARNING", m.Learning)
			section("OPEN TO", strings.ReplaceAll(openTo(m), " · ", ", "))
			if p.statsFor == m.ID {
				section("BOARDS", strings.Join(p.stats.Boards, ", "))
				dl = append(dl, "", " "+sLabel.Render("HERE"),
					" "+sText.Render(plural(p.stats.Threads, "thread", "threads")+" started"),
					" "+sText.Render(plural(p.stats.Posts, "post", "posts")),
					" "+sGreen.Render("✓")+" "+sText.Render(plural(p.stats.Helpful, "helpful mark", "helpful marks")))
			}
			if m.ID == a.me.ID {
				dl = append(dl, "", " "+sDim.Render("This is you. Press e to edit."))
			}
		}
		cols = append(cols, column(dl, dw, h))
	}
	hints := []hint{{"j/k", "move"}, {"/", "filter"}, {"e", "edit my profile"}, {"?", "help"}, {"q", "quit"}}
	if p.filtering {
		hints = []hint{{"enter", "done"}, {"esc", "done"}}
	}
	where := "people"
	if m := p.current(); m != nil {
		where += " › @" + m.Handle
	}
	return joinCols(h, cols...), hints, where
}
