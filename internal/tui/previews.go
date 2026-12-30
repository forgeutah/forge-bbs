package tui

import (
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/forgeutah/forge-bbs/internal/preview"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// Link previews in the open post: a linked picture is drawn whole under the
// post that links it, and a linked page gets a card with its title. The
// text is ordinary lines; the pictures go to Bubble Tea as images over rows
// left blank for them, and it draws them the best way the member's terminal
// can: the Kitty graphics protocol, iTerm2's, Sixel, or colored half blocks.

const (
	// shotCols and shotRows are the most room a linked picture gets.
	shotCols, shotRows = 72, 18
	// thumbCols and thumbRows are the most room a page's picture gets
	// beside its title.
	thumbCols, thumbRows = 18, 5
	// cardWidth is the widest a card's text runs.
	cardWidth = 76
	// The size of a cell in pixels until the terminal says otherwise: the
	// same guess Bubble Tea makes.
	defaultCellW, defaultCellH = 10, 20
)

// shot is a picture placed in some lines: an open post's, or the list's.
type shot struct {
	// name is the stored picture's.
	name string
	// line is the line it starts on and col the cell, counted from the
	// first line and the left edge of the column the lines are in.
	line, col  int
	cols, rows int
}

// WithPreviews gives the session link previews. Without it, links are text.
func (a *App) WithPreviews(s *preview.Service) *App {
	a.previews = s
	// New has already loaded the list the session opens on, without them.
	a.loadListPreviews()
	a.threads.keepListVisible(a)
	return a
}

// loadPreviews reads what the open post's links lead to.
func (a *App) loadPreviews() {
	t := &a.threads
	if a.previews == nil || t.open == nil {
		t.previews = nil
		return
	}
	t.previews = a.previews.ForPosts(a.ctx, t.all)
}

// box returns the cells a picture of pw x ph pixels takes: its own size,
// made smaller to fit in maxCols x maxRows, in its own shape.
func (a *App) box(pw, ph, maxCols, maxRows int) (cols, rows int) {
	cw, ch := a.cellW, a.cellH
	if cw <= 0 || ch <= 0 {
		cw, ch = defaultCellW, defaultCellH
	}
	if pw <= 0 || ph <= 0 || maxCols <= 0 || maxRows <= 0 {
		return 0, 0
	}
	cols = clamp((pw+cw-1)/cw, 1, maxCols)
	rows = max((cols*cw*ph+pw*ch/2)/(pw*ch), 1)
	if rows > maxRows {
		rows = maxRows
		cols = clamp((rows*ch*pw+ph*cw/2)/(ph*cw), 1, maxCols)
	}
	return cols, rows
}

// previewLines draws a post's previews, w cells wide, to go under its
// text. A linked picture gets at most maxRows rows. The pictures are
// returned with their place in those lines.
func (t *threadsView) previewLines(a *App, list []*store.Preview, w, maxRows int) (lines []string, shots []shot) {
	for _, p := range list {
		switch p.Kind {
		case store.PreviewImage:
			cols, rows := a.box(p.ImageW, p.ImageH, min(w, shotCols), maxRows)
			if p.Image == "" || rows == 0 {
				continue
			}
			lines = append(lines, "")
			shots = append(shots, shot{name: p.Image, line: len(lines), cols: cols, rows: rows})
			for range rows {
				lines = append(lines, "")
			}
		case store.PreviewPage:
			// A card: a rule down the left, the page's picture if it has
			// one, and what the page calls itself.
			cols, rows := 0, 0
			// Half blocks make a picture this small into a smudge, so a
			// terminal that has nothing better gets the words alone.
			if p.Image != "" && !a.blocks && w >= 48 {
				cols, rows = a.box(p.ImageW, p.ImageH, thumbCols, thumbRows)
			}
			pad := 0
			if cols > 0 {
				pad = cols + 2
			}
			tw := min(w-2-pad, cardWidth)
			if tw < 12 {
				continue
			}
			// The title opens the page, for a terminal that follows links.
			text := []string{sDim.Render(fit(p.Site, tw))}
			for _, l := range clip(wrap(p.Title, tw), 2) {
				text = append(text, linkTo(sStrong, p.URL).Render(l))
			}
			for _, l := range clip(wrap(p.Description, tw), 2) {
				text = append(text, sDim.Render(l))
			}
			lines = append(lines, "")
			if cols > 0 {
				shots = append(shots, shot{name: p.Image, line: len(lines), col: 2, cols: cols, rows: rows})
			}
			for i := range max(len(text), rows) {
				l := sLine.Render("│") + " " + strings.Repeat(" ", pad)
				if i < len(text) {
					l += text[i]
				}
				lines = append(lines, l)
			}
		}
	}
	return lines, shots
}

// clip keeps the first n lines of wrapped text, ending the last with an
// ellipsis when there was more. Empty text is no lines.
func clip(lines []string, n int) []string {
	if len(lines) == 1 && strings.TrimSpace(lines[0]) == "" {
		return nil
	}
	if len(lines) <= n {
		return lines
	}
	lines = lines[:n]
	last := []rune(strings.TrimRight(lines[n-1], " "))
	if len(last) > 0 {
		last = last[:len(last)-1]
	}
	lines[n-1] = strings.TrimRight(string(last), " ") + "…"
	return lines
}

// maxPics is how many decoded pictures a session holds on to beyond the
// ones on screen.
const maxPics = 48

// place turns pictures laid out in lines into images on the screen. The
// lines are shown in a window w x h cells whose top-left cell is at x, top,
// scrolled down by scroll lines.
//
// A picture is read from disk the first time it is in the window. From then
// on it is passed to Bubble Tea whether or not it is in sight: Bubble Tea
// sends a picture to the terminal the first time it shows and keeps it
// there while it is listed, so scrolling back to one costs nothing.
func (t *threadsView) place(a *App, shots []shot, x, top, scroll, w, h int) []tea.Image {
	if len(shots) == 0 || a.previews == nil {
		return nil
	}
	window := image.Rect(x, top, x+w, top+h)
	out := make([]tea.Image, 0, len(shots))
	listed := map[string]bool{}
	for _, s := range shots {
		img := t.pics[s.name]
		if img == nil && s.line < scroll+h && s.line+s.rows > scroll {
			// A picture that cannot be read leaves its rows empty.
			var err error
			if img, err = a.previews.Picture(s.name); err != nil {
				continue
			}
			if t.pics == nil {
				t.pics = make(map[string]image.Image)
			}
			t.pics[s.name] = img
		}
		if img == nil {
			continue
		}
		listed[s.name] = true
		out = append(out, tea.Image{
			Image: img, Key: s.name,
			X: x + s.col, Y: top + s.line - scroll,
			Width: s.cols, Height: s.rows,
			Clip: &window,
		})
	}
	// Pictures from screens left behind are let go once there are many.
	if len(t.pics) > maxPics {
		for name := range t.pics {
			if !listed[name] {
				delete(t.pics, name)
			}
		}
	}
	return out
}

// hideUnder hides the images that sit on any of the given screen rows, which
// something else is drawn on: the command line's list. An image covers the
// text of its cells, so it would cover that too.
func hideUnder(imgs []tea.Image, rows map[int]bool) []tea.Image {
	if len(rows) == 0 {
		return imgs
	}
	for i, im := range imgs {
		box := image.Rect(im.X, im.Y, im.X+im.Width, im.Y+im.Height)
		if im.Clip != nil {
			box = box.Intersect(*im.Clip)
		}
		for y := box.Min.Y; y < box.Max.Y; y++ {
			if rows[y] {
				imgs[i].Clip = &image.Rectangle{}
				break
			}
		}
	}
	return imgs
}
