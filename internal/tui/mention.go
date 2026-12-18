package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/forgeutah/forge-bbs/internal/store"
)

// mentionShown is how many matches are offered at a time.
const mentionShown = 3

// mention completes an @handle while it is being typed, in the composer and
// in chat. The owner calls track after every change to the text, offers keys
// to key while the list is open, and draws bar above the input.
type mention struct {
	// near are handles to offer first: the people in the thread or room.
	near []string

	members []*store.Member // loaded when an @ is started
	matches []*store.Member // every match, best first
	sel     int
	start   int    // column of the @ on the cursor's line
	query   string // what follows the @, up to the cursor
	active  bool   // the cursor is in an @word
	closed  bool   // esc was pressed on this @word
}

func isHandleRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
}

// mentionAt finds the @word that ends at the cursor: where its @ is, and
// what has been typed after it. An @ in the middle of a word, as in an email
// address, does not start one.
func mentionAt(line []rune, col int) (start int, query string, ok bool) {
	col = clamp(col, 0, len(line))
	i := col
	for i > 0 && isHandleRune(line[i-1]) {
		i--
	}
	if i == 0 || line[i-1] != '@' {
		return 0, "", false
	}
	if i >= 2 && (isHandleRune(line[i-2]) || line[i-2] == '@') {
		return 0, "", false
	}
	return i - 1, string(line[i:col]), true
}

// open reports whether the list is on screen and taking keys.
func (m *mention) open() bool { return m.active && !m.closed && len(m.matches) > 0 }

// track looks at the cursor's line after an edit and works out the matches.
func (m *mention) track(a *App, line []rune, col int) {
	start, query, ok := mentionAt(line, col)
	if !ok {
		*m = mention{near: m.near}
		return
	}
	if !m.active || m.start != start {
		// A new @word: fetch the members afresh, and forget an earlier esc.
		members, err := a.st.Members(a.ctx, "")
		if err != nil {
			a.fail(err)
			return
		}
		m.members, m.closed, m.sel = members, false, 0
	}
	if query != m.query {
		m.sel = 0
	}
	m.active, m.start, m.query = true, start, query
	m.matches = m.rank(a.me.ID)
	if len(m.matches) == 1 && strings.EqualFold(m.matches[0].Handle, query) {
		// Already typed in full: nothing left to offer.
		m.matches = nil
	}
	m.sel = clamp(m.sel, 0, max(len(m.matches)-1, 0))
}

// rank orders the matches: handles that start with the query before ones
// where only a later part of the handle or name does, and within each the
// people nearby first. Members arrive most recently seen first, and keep
// that order otherwise.
func (m *mention) rank(me int64) []*store.Member {
	q := strings.ToLower(m.query)
	near := make(map[string]bool, len(m.near))
	for _, h := range m.near {
		near[strings.ToLower(h)] = true
	}
	var tiers [4][]*store.Member
	for _, mem := range m.members {
		if mem.ID == me {
			continue
		}
		h := strings.ToLower(mem.Handle)
		tier := 0
		switch {
		case strings.HasPrefix(h, q):
		case partStarts(h, q) || partStarts(strings.ToLower(mem.Name), q):
			tier = 2
		default:
			continue
		}
		if !near[h] {
			tier++
		}
		tiers[tier] = append(tiers[tier], mem)
	}
	var out []*store.Member
	for _, t := range tiers {
		out = append(out, t...)
	}
	return out
}

// partStarts reports whether a part of s after the first starts with q, so
// that "berry" finds clint.berry and Clint Berry.
func partStarts(s, q string) bool {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '.' || r == '_' || r == '-' })
	for i, p := range parts {
		if i > 0 && strings.HasPrefix(p, q) {
			return true
		}
	}
	return false
}

// key handles a key while the list is open. used reports whether the list
// took the key; pick is the member chosen, if this key chose one.
func (m *mention) key(k string) (pick *store.Member, used bool) {
	if !m.open() {
		return nil, false
	}
	switch k {
	case "up", "shift+tab":
		m.sel = (m.sel + len(m.matches) - 1) % len(m.matches)
	case "down":
		m.sel = (m.sel + 1) % len(m.matches)
	case "tab", "enter":
		return m.matches[m.sel], true
	case "esc":
		m.closed = true
	default:
		return nil, false
	}
	return nil, true
}

// window is the run of matches on screen: it follows the selection.
func (m *mention) window() (from, to int) {
	from = clamp(m.sel-mentionShown+1, 0, max(len(m.matches)-mentionShown, 0))
	return from, min(from+mentionShown, len(m.matches))
}

// bar is the one-line list of matches, at most w cells wide.
func (m *mention) bar(w int) string {
	if !m.open() {
		return ""
	}
	from, to := m.window()
	var parts []string
	for i := from; i < to; i++ {
		mem := m.matches[i]
		if i == m.sel {
			item := sFlame.Render("▸ ") + sStrong.Render("@"+mem.Handle)
			if mem.Name != "" && !strings.EqualFold(mem.Name, mem.Handle) {
				item += sDim.Render(" " + mem.Name)
			}
			parts = append(parts, item)
		} else {
			parts = append(parts, sCyan.Render("@"+mem.Handle))
		}
	}
	s := strings.Join(parts, sDim.Render("   "))
	if more := len(m.matches) - mentionShown; more > 0 {
		s += sDim.Render(fmt.Sprintf("   %d of %d", m.sel+1, len(m.matches)))
	}
	return ansi.Truncate(s, w, "…")
}

// hints are the footer keys while the list is open.
func (m *mention) hints() []hint {
	return []hint{{"tab", "pick"}, {"↑↓", "choose"}, {"esc", "close list"}}
}

// areaLine is the cursor's line in a text area, and the cursor's column.
func areaLine(ta *textarea.Model) ([]rune, int) {
	lines := strings.Split(ta.Value(), "\n")
	row := ta.Line()
	if row < 0 || row >= len(lines) {
		return nil, 0
	}
	return []rune(lines[row]), ta.Column()
}

// trackArea follows the cursor in a text area.
func (m *mention) trackArea(a *App, ta *textarea.Model) {
	line, col := areaLine(ta)
	m.track(a, line, col)
}

// trackInput follows the cursor in a one-line input.
func (m *mention) trackInput(a *App, ti *textinput.Model) {
	m.track(a, []rune(ti.Value()), ti.Position())
}

// pickArea replaces the @word in a text area with the member's handle.
func (m *mention) pickArea(a *App, ta *textarea.Model, mem *store.Member) {
	line, col := areaLine(ta)
	for i := m.start + 1; i < col; i++ {
		*ta, _ = ta.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	text := mem.Handle
	if col >= len(line) || line[col] != ' ' {
		text += " "
	}
	ta.InsertString(text)
	m.trackArea(a, ta)
}

// pickInput replaces the @word in a one-line input with the member's handle.
func (m *mention) pickInput(a *App, ti *textinput.Model, mem *store.Member) {
	line, col := []rune(ti.Value()), ti.Position()
	text := mem.Handle
	if col >= len(line) || line[col] != ' ' {
		text += " "
	}
	out := string(line[:m.start+1]) + text + string(line[col:])
	ti.SetValue(out)
	ti.SetCursor(m.start + 1 + len([]rune(text)))
	m.trackInput(a, ti)
}
