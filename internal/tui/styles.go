package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Palette from the Forge Utah design system (colors_and_type.css).
var (
	cInk0  = lipgloss.Color("#07090C")
	cInk1  = lipgloss.Color("#0B0E13")
	cInk2  = lipgloss.Color("#11151C")
	cLine  = lipgloss.Color("#2E3645")
	cDim   = lipgloss.Color("#97A1B3")
	cText  = lipgloss.Color("#C8CFDB")
	cWhite = lipgloss.Color("#FFFFFF")
	cFlame = lipgloss.Color("#C04058")
	cEmber = lipgloss.Color("#F26B7A")
	cGreen = lipgloss.Color("#4ADE80")
	cCyan  = lipgloss.Color("#67E8F9")
	cAmber = lipgloss.Color("#FBBF24")
)

var (
	sText   = lipgloss.NewStyle().Foreground(cText)
	sDim    = lipgloss.NewStyle().Foreground(cDim)
	sStrong = lipgloss.NewStyle().Foreground(cWhite).Bold(true)
	sFlame  = lipgloss.NewStyle().Foreground(cEmber)
	sGreen  = lipgloss.NewStyle().Foreground(cGreen)
	sCyan   = lipgloss.NewStyle().Foreground(cCyan)
	sAmber  = lipgloss.NewStyle().Foreground(cAmber)
	sLine   = lipgloss.NewStyle().Foreground(cLine)
	sLabel  = lipgloss.NewStyle().Foreground(cDim).Bold(true)
	sBar    = lipgloss.NewStyle().Background(cInk2).Foreground(cDim)
	sBarKey = lipgloss.NewStyle().Background(cInk2).Foreground(cWhite).Bold(true)
	sTabOn  = lipgloss.NewStyle().Background(cInk2).Foreground(cWhite).Bold(true).Underline(true)
	sBrand  = lipgloss.NewStyle().Background(cInk2).Foreground(cEmber).Bold(true)
	sCode   = lipgloss.NewStyle().Background(cInk0).Foreground(cText)
	sErr    = lipgloss.NewStyle().Foreground(cEmber).Bold(true)
)

// fit truncates or pads s to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	if n := w - ansi.StringWidth(s); n > 0 {
		s += strings.Repeat(" ", n)
	}
	return s
}

// between puts left and right on one line of width w, right-aligned right.
func between(left, right string, w int) string {
	rw := ansi.StringWidth(right)
	if rw >= w {
		return fit(right, w)
	}
	return fit(left, w-rw-1) + " " + right
}

// Raw SGR sequences for the two backgrounds that sit behind other styles.
// Lip Gloss ends every styled run with a plain reset, which would drop the
// background mid-line, so paint and selected re-assert theirs after each one.
const (
	sgrReset = "\x1b[m"
	sgrPage  = "\x1b[48;2;11;14;19m\x1b[38;2;200;207;219m" // ink-1 ground, ink-9 text
	sgrSel   = "\x1b[48;2;24;29;38m"                       // ink-3
)

// paint puts the page background behind a whole line.
func paint(line string) string {
	return sgrPage + strings.ReplaceAll(line, sgrReset, sgrReset+sgrPage) + sgrReset
}

// selected paints a full-width selection bar behind a line, keeping the
// colors of whatever is on it.
func selected(line string, w int) string {
	return sgrSel + strings.ReplaceAll(fit(line, w), sgrReset, sgrReset+sgrSel) + sgrReset
}

// cursorRow is a selected row with the flame bar at its left edge.
func cursorRow(line string, w int) string {
	return sFlame.Render("▌") + selected(line, w-1)
}

// column normalises lines to exactly h rows of w cells.
func column(lines []string, w, h int) []string {
	out := make([]string, h)
	for i := range out {
		if i < len(lines) {
			out[i] = fit(lines[i], w)
		} else {
			out[i] = strings.Repeat(" ", w)
		}
	}
	return out
}

// joinCols lays columns side by side with a thin rule between them.
func joinCols(h int, cols ...[]string) string {
	rule := sLine.Render("│")
	var b strings.Builder
	for row := 0; row < h; row++ {
		for i, c := range cols {
			if i > 0 {
				b.WriteString(rule)
			}
			b.WriteString(c[row])
		}
		if row < h-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// wrap hard-wraps text to w cells and returns the lines.
func wrap(s string, w int) []string {
	if w < 4 {
		w = 4
	}
	return strings.Split(ansi.Wrap(s, w, ""), "\n")
}

// renderBody wraps a post body, drawing ``` fenced blocks as code.
func renderBody(body string, w int) []string {
	var out []string
	inCode := false
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(raw), "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			line := strings.ReplaceAll(raw, "\t", "    ")
			out = append(out, sCode.Render(fit(" "+line, w)))
			continue
		}
		for _, l := range wrap(raw, w) {
			out = append(out, sText.Render(l))
		}
	}
	return out
}

// ago renders a compact relative time: now, 5m, 2h, 3d, 2w.
func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 14*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	default:
		return fmt.Sprintf("%dw", int(d.Hours()/(24*7)))
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// lipWidth is the printable width of a styled string.
func lipWidth(s string) int { return ansi.StringWidth(s) }

// fitBar pads or truncates a bar line, keeping the bar background to the edge.
func fitBar(s string, w int) string {
	if n := w - ansi.StringWidth(s); n > 0 {
		return s + sBar.Render(strings.Repeat(" ", n))
	}
	return ansi.Truncate(s, w, "")
}

var cFaint = lipgloss.Color("#6B7689")

// forgeInput restyles a text input for the Forge palette.
func forgeInput(ti *textinput.Model) {
	st := ti.Styles()
	st.Focused.Text = sText
	st.Focused.Placeholder = lipgloss.NewStyle().Foreground(cFaint)
	st.Blurred.Text = sText
	st.Blurred.Placeholder = lipgloss.NewStyle().Foreground(cFaint)
	st.Cursor.Color = cEmber
	ti.SetStyles(st)
}

// forgeArea restyles a text area: no black cursor-line band, no end-of-buffer
// marks, and the Forge text colors.
func forgeArea(ta *textarea.Model) {
	st := ta.Styles()
	for _, s := range []*textarea.StyleState{&st.Focused, &st.Blurred} {
		s.Text = sText
		s.CursorLine = sText
		s.Placeholder = lipgloss.NewStyle().Foreground(cFaint)
		s.EndOfBuffer = lipgloss.NewStyle().Foreground(cInk1)
	}
	st.Cursor.Color = cEmber
	ta.SetStyles(st)
}
