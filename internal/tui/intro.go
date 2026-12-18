package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The login intro: the Forge Utah mark (a flame over a gear) lights, then
// the name heats in and cools. It plays once per connection, after sign-in
// and before the home screen. The art, colors and timings are specified in
// design/login-intro.md; keep the two in step.
//
// Nothing eases. Every change is a jump at a fixed time, so a frame is a
// pure function of how long the intro has been running.

const (
	introW = 79 // columns the art needs
	introH = 16 // rows: mark and name, rule, tagline, status
	// introMinH leaves a row above the mark for sparks.
	introMinH = 17

	introTick = 40 * time.Millisecond // 25 frames a second
	introEnd  = 240                   // centiseconds: 2.4s
)

// introMark is the mark, 17 columns by 11 rows. introGear marks which of its
// cells belong to the gear ('g'); every other inked cell is flame. Rows 0 to
// 8 hold the flame and rows 7 to 10 the gear, and the two never share a cell.
var introMark = [11]string{
	"        ▄█       ",
	"       ▄█▀ █     ",
	"     ▄██▀ ▀▄     ",
	"   ▄██▀  █▄▄     ",
	"  ▄██▀    ▀██▄   ",
	"  ███       ██▄  ",
	"  ████     ▄███  ",
	"▄▄ ▀██████████ ▄▄",
	"▄▀█▄ ▀▀███▀▀▀▄█▀▄",
	" ▄▀▀███▄▄▄███▀▀▄ ",
	"    ▀ █▀█▀█ ▀    ",
}

var introGear = [11]string{
	"", "", "", "", "", "", "",
	"gg             gg",
	"gggg         gggg",
	"ggggggggggggggggg",
	"ggggggggggggggggg",
}

// introLetters are 5 by 5 pixels; a pixel is drawn two columns wide.
var introLetters = map[rune][5]string{
	'F': {"#####", "#....", "####.", "#....", "#...."},
	'O': {"#####", "#...#", "#...#", "#...#", "#####"},
	'R': {"####.", "#...#", "####.", "#..#.", "#...#"},
	'G': {"#####", "#....", "#..##", "#...#", "#####"},
	'E': {"#####", "#....", "####.", "#....", "#####"},
	'U': {"#...#", "#...#", "#...#", "#...#", "#####"},
	'T': {"#####", "..#..", "..#..", "..#..", "..#.."},
	'A': {"#####", "#...#", "#####", "#...#", "#...#"},
	'H': {"#...#", "#...#", "#####", "#...#", "#...#"},
}

// Where the name sits: four blank columns after the mark, letters ten
// columns wide and two apart.
const (
	introNameX   = 21
	introLetterW = 12
)

// Heat steps, in centiseconds since the row or letter appeared.
var (
	introHeatAt = [5]int{0, 8, 18, 32, 50}
	introHot    = [5]string{"#FFFFFF", "#FDE68A", "#FBBF24", "#F26B7A", "#C04058"} // flame rows, FORGE
	introCool   = [5]string{"#FFFFFF", "#FDE68A", "#FBBF24", "#C8CFDB", "#A8A8A8"} // UTAH
)

func introHeat(age int, steps [5]string) string {
	c := steps[0]
	for i, at := range introHeatAt {
		if age >= at {
			c = steps[i]
		}
	}
	return c
}

// introSparks fly off the tip of the flame: one character, four frames
// eight centiseconds apart. Column and row are relative to the mark's top
// left, so a negative row is above it.
var introSparks = []struct {
	start, col, row, dx int
	ch                  rune
}{
	{86, 8, -1, 1, '*'},
	{94, 10, -1, 2, '.'},
	{102, 7, -1, -1, '\''},
	{110, 12, 2, 2, '*'},
	{120, 9, -2, 0, '·'},
	{130, 12, 1, 3, '.'},
}

var introSparkColors = [4]string{"#FFFFFF", "#FBBF24", "#F26B7A", "#C04058"}

type introCell struct {
	ch    rune
	color string
	bold  bool
}

// intro is the animation's state for one session.
type intro struct {
	frame  int
	handle string
	unread int
	online int
}

// introFits reports whether a terminal is big enough for the intro.
func introFits(w, h int) bool { return w >= introW && h >= introMinH }

// cs is how long the intro has been running, in centiseconds.
func (in *intro) cs() int { return in.frame * int(introTick/(10*time.Millisecond)) }

func (in *intro) done() bool { return in.cs() >= introEnd }

// cells draws the frame at t centiseconds onto a w by h grid, centered.
func (in *intro) cells(t, w, h int) [][]introCell {
	grid := make([][]introCell, h)
	for y := range grid {
		grid[y] = make([]introCell, w)
	}
	// Centered; an odd spare row goes above, where the sparks fly.
	ox, oy := (w-introW)/2, (h-introH+1)/2
	put := func(x, y int, ch rune, color string, bold bool) {
		x, y = x+ox, y+oy
		if ch != ' ' && y >= 0 && y < h && x >= 0 && x < w {
			grid[y][x] = introCell{ch, color, bold}
		}
	}
	text := func(x, y int, s, color string, bold bool) {
		for i, r := range []rune(s) {
			put(x+i, y, r, color, bold)
		}
	}

	// The mark. Gear rows come up from the bottom, then flame rows.
	for y, line := range introMark {
		for x, r := range []rune(line) {
			if x < len(introGear[y]) && introGear[y][x] == 'g' {
				switch age := t - (10 + (10-y)*6); {
				case age < 0:
				case age < 10:
					put(x, y, r, "#2E3645", false)
				case age < 20:
					put(x, y, r, "#97A1B3", false)
				default:
					put(x, y, r, "#A8A8A8", false)
				}
				continue
			}
			age := t - (35 + (8-y)*7)
			if age < 0 {
				continue
			}
			color := introHeat(age, introHot)
			// Two flickers run down the top four rows of the flame.
			if y <= 3 {
				for _, at := range [2]int{155, 202} {
					if since := t - (at + 4*y); since >= 0 && since < 10 {
						color = "#F26B7A"
					}
				}
			}
			put(x, y, r, color, false)
		}
	}

	// Sparks.
	for _, s := range introSparks {
		if k := (t - s.start) / 8; t >= s.start && k < 4 {
			put(s.col+k*s.dx, s.row-k, s.ch, introSparkColors[k], false)
		}
	}

	// The name, a letter at a time.
	word := func(s string, y, first, every int, steps [5]string) {
		for i, r := range s {
			age := t - (first + i*every)
			if age < 0 {
				continue
			}
			color := introHeat(age, steps)
			for row, bits := range introLetters[r] {
				for col, b := range bits {
					if b == '#' {
						x := introNameX + i*introLetterW + col*2
						put(x, y+row, '█', color, false)
						put(x+1, y+row, '█', color, false)
					}
				}
			}
		}
	}
	word("FORGE", 0, 95, 7, introHot)
	word("UTAH", 6, 134, 7, introCool)

	// The rule draws left to right in four steps, then the words arrive.
	if t >= 180 {
		quarters := min((t-180)/4+1, 4)
		text(0, 12, strings.Repeat("─", introW*quarters/4), "#C04058", false)
	}
	if t >= 192 {
		text(0, 13, "Utah's community built for the builders.", "#97A1B3", false)
	}
	for i, wd := range [3]string{"Share.", "Learn.", "Build."} {
		if t >= 200+i*10 {
			text(introW-20+i*7, 13, wd, "#FFFFFF", true)
		}
	}
	if t >= 230 {
		who := "✓ " + in.handle
		text(0, 15, who, "#4ADE80", false)
		rest := fmt.Sprintf("  ·  %s  ·  %d online", plural(in.unread, "unread thread", "unread threads"), in.online)
		text(len([]rune(who)), 15, rest, "#97A1B3", false)
		text(introW-len("forge-bbs"), 15, "forge-bbs", "#97A1B3", false)
	}
	return grid
}

func introStyle(color string, bold bool) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Bold(bold)
}

// view renders the current frame as h lines of w cells.
func (in *intro) view(w, h int) []string {
	out := make([]string, 0, h)
	for _, row := range in.cells(in.cs(), w, h) {
		var b strings.Builder
		for x := 0; x < len(row); {
			c := row[x]
			end := x
			for end < len(row) && row[end].color == c.color && row[end].bold == c.bold && (row[end].ch == 0) == (c.ch == 0) {
				end++
			}
			if c.ch == 0 {
				b.WriteString(strings.Repeat(" ", end-x))
			} else {
				run := make([]rune, 0, end-x)
				for _, cell := range row[x:end] {
					run = append(run, cell.ch)
				}
				b.WriteString(introStyle(c.color, c.bold).Render(string(run)))
			}
			x = end
		}
		out = append(out, paint(b.String()))
	}
	return out
}

type introTickMsg struct{}

func introTickCmd() tea.Cmd {
	return tea.Tick(introTick, func(time.Time) tea.Msg { return introTickMsg{} })
}

// PlayIntro arranges for the login intro to play before the first screen.
// Call it once, before the program starts and after the session has joined
// the hub, so the member is in the online count. It does nothing when the
// terminal is too small for the art or the member has turned the intro off.
func (a *App) PlayIntro() {
	if a.me.IntroOff || !introFits(a.w, a.h) {
		return
	}
	unread := 0
	for _, b := range a.threads.boards {
		if b.Joined {
			unread += b.Unread
		}
	}
	a.intro = &intro{handle: a.me.Handle, unread: unread, online: len(a.hub.Online())}
}
