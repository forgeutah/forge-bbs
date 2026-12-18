package tui

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// introText is a frame as plain text, trailing spaces trimmed.
func introText(in *intro, t, w, h int) []string {
	var out []string
	for _, row := range in.cells(t, w, h) {
		var b strings.Builder
		for _, c := range row {
			if c.ch == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteRune(c.ch)
			}
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return out
}

// The last frame must be the art in design/login-intro.md, character for
// character. The design file is the source; this is what keeps them in step.
func TestIntroEndsOnTheDesignedFrame(t *testing.T) {
	doc, err := os.ReadFile("../../design/login-intro.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "## Final frame")
	if !ok {
		t.Fatal("design/login-intro.md has no Final frame section")
	}
	_, block, _ := strings.Cut(rest, "```\n")
	block, _, _ = strings.Cut(block, "\n```")
	want := strings.Split(block, "\n")

	in := &intro{handle: "clint", unread: 3, online: 12}
	got := introText(in, introEnd, introW, introH)
	if len(got) != len(want) {
		t.Fatalf("frame is %d rows, the design is %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != strings.TrimRight(want[i], " ") {
			t.Errorf("row %d\n got: %q\nwant: %q", i, got[i], want[i])
		}
	}
}

func TestIntroTimeline(t *testing.T) {
	in := &intro{handle: "clint", unread: 1, online: 2}
	at := func(cs int) string { return strings.Join(introText(in, cs, introW, introMinH), "\n") }
	color := func(cs, x, y int) string { return in.cells(cs, introW, introH)[y][x].color }

	if strings.TrimSpace(at(0)) != "" {
		t.Fatal("something is drawn at time zero")
	}
	// The gear comes up from the bottom before any flame.
	if c := in.cells(12, introW, introH); c[10][6].ch == 0 || c[9][6].ch != 0 || c[6][3].ch != 0 {
		t.Fatal("at 0.12s only the gear's bottom row should be lit")
	}
	// A flame row lights white and cools to the resting red.
	if got := color(35, 6, 8); got != "#FFFFFF" {
		t.Fatalf("flame row 8 appears %s, want white", got)
	}
	if got := color(90, 6, 8); got != "#C04058" {
		t.Fatalf("flame row 8 cools to %s, want #C04058", got)
	}
	// The gear and the flame share rows 7 and 8 but never a cell.
	if color(introEnd, 0, 8) != "#A8A8A8" || color(introEnd, 6, 8) != "#C04058" || color(introEnd, 15, 7) != "#A8A8A8" {
		t.Fatal("gear and flame cells are mixed up on the shared rows")
	}
	// FORGE rests red, UTAH rests gray, and E arrives after F.
	if color(introEnd, introNameX, 0) != "#C04058" || color(introEnd, introNameX, 6) != "#A8A8A8" {
		t.Fatal("the name does not rest in its two colors")
	}
	if c := in.cells(100, introW, introH); c[0][introNameX].ch == 0 || c[0][introNameX+4*introLetterW].ch != 0 {
		t.Fatal("at 1.00s F should be up and E not yet")
	}
	// A flicker reheats the tip of the flame for a moment.
	if color(155, 9, 0) != "#F26B7A" || color(170, 9, 0) != "#C04058" {
		t.Fatal("the flame tip does not flicker at 1.55s")
	}
	// Sparks fly above the mark and are gone by the end.
	if !strings.Contains(at(86), "*") || strings.Contains(at(introEnd), "*") {
		t.Fatal("sparks are missing mid-flight or left behind at the end")
	}
	// Words arrive in order; the status line is last.
	if s := at(205); !strings.Contains(s, "Share.") || strings.Contains(s, "Learn.") || strings.Contains(s, "✓") {
		t.Fatalf("at 2.05s only Share. should be up:\n%s", s)
	}
	if s := at(232); !strings.Contains(s, "✓ clint  ·  1 unread thread  ·  2 online") {
		t.Fatalf("status line is wrong:\n%s", s)
	}
}

func TestIntroPlaysOnceThenHandsOver(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "dana")
	press(a, "tab", "ctrl+s") // through the welcome form

	b := w.join(t, 1, "dana")
	b.PlayIntro()
	if b.intro == nil {
		t.Fatal("the intro was not set up")
	}
	if b.Init() == nil {
		t.Fatal("Init does not start the intro's clock")
	}
	// Every frame fills the terminal exactly, start to finish.
	frames := 0
	for b.intro != nil {
		lines := strings.Split(screen(b), "\n")
		if len(lines) != b.h {
			t.Fatalf("frame %d: %d lines, want %d", frames, len(lines), b.h)
		}
		for i, l := range lines {
			if got := ansi.StringWidth(l); got != b.w {
				t.Fatalf("frame %d: line %d is %d wide, want %d", frames, i, got, b.w)
			}
		}
		if frames == 0 {
			mustContain(t, b, "any key skip")
		}
		b.Update(introTickMsg{})
		if frames++; frames > 100 {
			t.Fatal("the intro never ended")
		}
	}
	if frames != 60 { // 2.4s at 25 frames a second
		t.Fatalf("the intro ran %d frames, want 60", frames)
	}
	mustContain(t, b, "YOUR BOARDS", "general")
	// A late tick does nothing.
	if _, cmd := b.Update(introTickMsg{}); cmd != nil || b.intro != nil {
		t.Fatal("a tick after the intro restarted it")
	}

	// Any key skips it, and that key is not acted on.
	c := w.join(t, 1, "dana")
	c.PlayIntro()
	press(c, "2")
	if c.intro != nil || c.tab != tabThreads {
		t.Fatalf("a key should skip the intro and nothing else: intro=%v tab=%v", c.intro != nil, c.tab)
	}
}

func TestIntroIsSkippedWhenItCannotOrShouldNotPlay(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "dana")

	// A new member sees it too, then the welcome form.
	a.PlayIntro()
	if a.intro == nil {
		t.Fatal("no intro for a new member")
	}
	press(a, "space")
	mustContain(t, a, "› 2 profile", "Login intro", "[x] play the animation when I connect")

	// Turning it off in the profile sticks.
	press(a, "tab", "tab", "tab", "tab", "tab", "tab", "space", "ctrl+s")
	if a.profile != nil || !a.me.IntroOff {
		t.Fatalf("intro was not turned off: form open=%v, IntroOff=%v, flash=%q", a.profile != nil, a.me.IntroOff, a.flash)
	}
	b := w.join(t, 1, "dana")
	b.PlayIntro()
	if b.intro != nil {
		t.Fatal("the intro played for a member who turned it off")
	}

	// Too small a terminal: no intro, and shrinking mid-play ends it.
	c := w.join(t, 2, "sam")
	c.w, c.h = 78, 30
	c.PlayIntro()
	if c.intro != nil {
		t.Fatal("the intro played in 78 columns")
	}
	c.w, c.h = 100, 30
	c.PlayIntro()
	c.Update(tea.WindowSizeMsg{Width: 100, Height: 16})
	if c.intro != nil {
		t.Fatal("the intro kept playing after the terminal got too short")
	}
}
