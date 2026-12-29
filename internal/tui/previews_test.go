package tui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/preview"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// previews returns a preview service over the world's store with nothing
// fetching: tests put in what a fetch would have found.
func (w *world) previews(t *testing.T) *preview.Service {
	t.Helper()
	svc, err := preview.New(w.st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// keepPicture stores a picture of the given size the way a fetch would and
// returns its name.
func keepPicture(t *testing.T, svc *preview.Service, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(i + w)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	name, _, _, err := svc.Keep(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

const (
	catURL  = "https://pics.example/cat.png"
	blogURL = "https://blog.example/go-1-26"
)

// previewWorld is a member looking at a post that links a picture and a
// page, both already fetched.
func previewWorld(t *testing.T) (*world, *App, *preview.Service) {
	t.Helper()
	w := newWorld(t)
	svc := w.previews(t)
	a := w.join(t, 1, "tomk").WithPreviews(svc)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	press(a, "esc", "n", "Links", "tab", "a cat "+catURL+" and some reading "+blogURL, "ctrl+s", "enter")
	if a.threads.open == nil {
		t.Fatal("the post did not open")
	}
	if len(a.View().Images) != 0 {
		t.Fatal("nothing has been fetched, so there is nothing to draw yet")
	}
	for _, p := range []*store.Preview{
		{URL: catURL, Kind: store.PreviewImage, Image: keepPicture(t, svc, 400, 200), ImageW: 400, ImageH: 200},
		{URL: blogURL, Kind: store.PreviewPage, Title: "Go 1.26 is released", Description: strings.Repeat("Everything that changed. ", 12),
			Site: "The Go Blog", Image: keepPicture(t, svc, 1200, 630), ImageW: 1200, ImageH: 630},
	} {
		if err := w.st.SavePreview(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	// What the service says when a fetch has finished.
	a.Update(hub.Event{Kind: hub.Preview})
	return w, a, svc
}

func TestLinksInAPostGetPreviews(t *testing.T) {
	_, a, _ := previewWorld(t)
	v := a.View()
	mustContain(t, a, "The Go Blog", "Go 1.26 is released", "Everything that changed.")
	if len(v.Images) != 2 {
		t.Fatalf("%d images, want the cat and the blog's picture", len(v.Images))
	}
	rows := strings.Split(ansi.Strip(v.Content), "\n")
	row := func(want string) int {
		for i, l := range rows {
			if strings.Contains(l, want) {
				return i
			}
		}
		t.Fatalf("no row says %q", want)
		return 0
	}

	// The cat: 400 x 200 pixels is 40 x 10 cells of 10 x 20, under the
	// post's text with a blank row between, in line with the text.
	cat := v.Images[0]
	// (The text wraps; its last line is the one with the second link.)
	if cat.Width != 40 || cat.Height != 10 || cat.X != 2 || cat.Y != row("blog.example")+2 {
		t.Errorf("cat at %d,%d size %dx%d; the text ends on row %d", cat.X, cat.Y, cat.Width, cat.Height, row("blog.example"))
	}
	if cat.Image == nil || cat.Key == "" || cat.Clip == nil {
		t.Errorf("cat is missing its picture, key or clip: %+v", cat)
	}
	// Its rows are left empty for it.
	for y := cat.Y; y < cat.Y+cat.Height; y++ {
		if got := strings.TrimSpace(strings.TrimPrefix(ansi.Truncate(rows[y], 70, ""), "▌")); got != "" {
			t.Errorf("row %d under the cat is not blank: %q", y, got)
		}
	}
	// The card: the picture sits on the card's rows, left of its words.
	thumb := v.Images[1]
	site := row("The Go Blog")
	if thumb.Y != site || thumb.Width > thumbCols || thumb.Height > thumbRows || thumb.Height < 2 {
		t.Errorf("card picture at row %d size %dx%d; the card starts on row %d", thumb.Y, thumb.Width, thumb.Height, site)
	}
	if at := strings.Index(rows[site], "The Go Blog"); ansi.StringWidth(rows[site][:at]) < thumb.X+thumb.Width+1 {
		t.Errorf("the card's words start under its picture: %q", rows[site])
	}
	// A long description is cut to two lines.
	if !strings.Contains(rows[site+3], "…") || strings.Contains(rows[site+4], "Everything") {
		t.Errorf("description not cut to two lines:\n%s", strings.Join(rows[site:site+6], "\n"))
	}
	// Frames stay exactly the terminal's size.
	for i, l := range rows {
		if ansi.StringWidth(l) != 110 {
			t.Fatalf("row %d is %d wide", i, ansi.StringWidth(l))
		}
	}
	if len(rows) != 40 {
		t.Fatalf("%d rows", len(rows))
	}
	dump(t, "20-thread-previews", a)
}

// A terminal that can only do half blocks gets the linked picture, which
// is big enough to make out, but not the small one on a card.
func TestHalfBlockTerminalsGetCardsWithoutPictures(t *testing.T) {
	_, a, _ := previewWorld(t)
	a.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolHalfBlocks, CellWidth: 10, CellHeight: 20})
	v := a.View()
	if len(v.Images) != 1 || v.Images[0].Width != 40 {
		t.Fatalf("want only the cat, got %d images", len(v.Images))
	}
	// The words move left into the room the picture had.
	mustContain(t, a, "│ The Go Blog", "│ Go 1.26 is released")
}

// The size of a cell comes from the terminal, and a picture's box follows.
func TestPictureSizeFollowsTheCellSize(t *testing.T) {
	_, a, _ := previewWorld(t)
	// Cells twice the size: the same picture needs half the cells.
	a.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 20, CellHeight: 40})
	if cat := a.View().Images[0]; cat.Width != 20 || cat.Height != 5 {
		t.Errorf("cat is %dx%d cells, want 20x5", cat.Width, cat.Height)
	}
	for _, c := range []struct{ pw, ph, cols, rows int }{
		{4000, 2000, shotCols, 18}, // wide: as wide as allowed
		{500, 4000, 5, shotRows},   // tall: as tall as allowed, narrow
		{10, 10, 1, 1},             // tiny
		{0, 0, 0, 0},
	} {
		a.cellW, a.cellH = 10, 20
		if cols, rows := a.box(c.pw, c.ph, shotCols, shotRows); cols != c.cols || rows != c.rows {
			t.Errorf("box(%d, %d) = %dx%d, want %dx%d", c.pw, c.ph, cols, rows, c.cols, c.rows)
		}
	}
}

// Whatever the command line draws over must not have a picture on top of
// it, and scrolling keeps every picture listed so none is sent twice.
func TestPicturesStayOutOfTheWay(t *testing.T) {
	_, a, _ := previewWorld(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 20})
	shown := func(im tea.Image) bool {
		box := image.Rect(im.X, im.Y, im.X+im.Width, im.Y+im.Height)
		return im.Clip == nil || !box.Intersect(*im.Clip).Empty()
	}
	v := a.View()
	// The card's picture is below the fold, and is not read until it shows.
	if len(v.Images) != 1 || !shown(v.Images[0]) {
		t.Fatalf("the cat should be on screen, alone: %+v", v.Images)
	}
	// Nothing is drawn below the thread's lines: not on the "more below"
	// row, and not on the status bar.
	for _, im := range v.Images {
		if im.Clip.Max.Y > 20-2 || im.Clip.Min.Y != bodyTop+2 {
			t.Errorf("clip %v reaches outside the thread", im.Clip)
		}
	}

	press(a, "ctrl+k")
	v = a.View()
	if len(v.Images) != 1 {
		t.Fatalf("%d images with the command list open", len(v.Images))
	}
	if shown(v.Images[0]) {
		t.Error("the cat is drawn over the command list")
	}
	press(a, "esc")
	if v = a.View(); !shown(v.Images[0]) {
		t.Error("the cat did not come back")
	}

	// Other screens have no pictures.
	press(a, "?")
	if n := len(a.View().Images); n != 0 {
		t.Errorf("%d images on the help screen", n)
	}
	press(a, "esc", "h")
	if a.threads.previews != nil {
		t.Error("the closed post's previews are still held")
	}
}

// Without the service, and before anything is fetched, a post is its text.
func TestNoPreviewsNoPictures(t *testing.T) {
	w := newWorld(t)
	a := w.join(t, 1, "tomk")
	press(a, "esc", "n", "Links", "tab", "see "+catURL, "ctrl+s", "enter")
	a.Update(hub.Event{Kind: hub.Preview})
	if v := a.View(); len(v.Images) != 0 || !strings.Contains(ansi.Strip(v.Content), catURL) {
		t.Fatal("a post without previews should be its text")
	}
	if _, err := os.Stat(filepath.Join(t.TempDir(), "media")); err == nil {
		t.Fatal("unexpected directory")
	}
}

// On the list a post's card has its previews too: the linked picture, a
// little smaller than when the post is open, and the page's card.
func TestCardsInTheListHavePreviews(t *testing.T) {
	_, a, _ := previewWorld(t)
	press(a, "h")
	if a.threads.open != nil {
		t.Fatal("still inside the post")
	}
	v := a.View()
	mustContain(t, a, "Links", "a cat", "The Go Blog", "Go 1.26 is released")
	if len(v.Images) != 2 {
		t.Fatalf("%d images on the list, want the cat and the blog's picture", len(v.Images))
	}
	rows := strings.Split(ansi.Strip(v.Content), "\n")
	text := 0
	for i, l := range rows {
		if strings.Contains(l, "blog.example") {
			text = i
		}
	}
	// In the list's column, right of the boards, in line with the text.
	cat := v.Images[0]
	if cat.X != listBoards+1+4 || cat.Y != text+2 || cat.Height > cardShotRows || cat.Width != 2*cat.Height*2 {
		t.Errorf("cat at %d,%d size %dx%d; the text ends on row %d", cat.X, cat.Y, cat.Width, cat.Height, text)
	}
	if cat.Clip.Min.X != listBoards+1 || cat.Clip.Max.X != a.w {
		t.Errorf("clip %v is not the list's column", cat.Clip)
	}
	for i, l := range rows {
		if ansi.StringWidth(l) != a.w {
			t.Fatalf("row %d is %d wide", i, ansi.StringWidth(l))
		}
	}
	dump(t, "21-cards-previews", a)

	// The notifications list is rows, not cards: no pictures there.
	a.threads.focus = focusBoards
	press(a, "k", "k", "k", "k", "j")
	if a.threads.mode != viewNotes {
		t.Fatalf("not on notifications: mode %d", a.threads.mode)
	}
	if n := len(a.View().Images); n != 0 {
		t.Errorf("%d images on notifications", n)
	}
}

// A member who connects sees the pictures on the list they land on, before
// they have opened anything.
func TestPreviewsAreThereOnArrival(t *testing.T) {
	w, a, svc := previewWorld(t)
	_ = a
	// A second session for the same member, built the way the server
	// builds one. They are past the welcome steps, so it opens on the list.
	if err := w.st.SaveProfile(context.Background(), a.me.ID, store.Profile{Handle: a.me.Handle, Helps: "go"}); err != nil {
		t.Fatal(err)
	}
	again := w.join(t, 1, "tomk").WithPreviews(svc)
	again.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	if again.profile != nil || again.threads.open != nil {
		t.Fatalf("the session did not open on the list")
	}
	if n := len(again.View().Images); n != 2 {
		t.Fatalf("%d images on arrival, want the cat and the blog's picture:\n%s", n, screen(again))
	}
	mustContain(t, again, "The Go Blog", "Go 1.26 is released")
}
