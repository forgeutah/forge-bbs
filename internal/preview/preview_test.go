package preview

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgeutah/forge-bbs/internal/store"
)

// picture returns a PNG of the given size, opaque unless clear is set.
func picture(t *testing.T, w, h int, clear bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			a := uint8(255)
			if clear && x < w/2 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), 90, a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// site is a web server with one of everything a link can lead to.
func site(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	hits := new(atomic.Int32)
	mux := http.NewServeMux()
	mux.HandleFunc("/article", func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Plain title</title>
			<meta property="og:title" content="Go 1.26 is  out&#x1b;[31m">
			<meta property="og:description" content="Everything
			that changed.">
			<meta property="og:site_name" content="The Go Blog">
			<meta property="og:image" content="/big.png">
			</head><body><svg><title>not this</title></svg></body></html>`)
	})
	mux.HandleFunc("/heavy", func(w http.ResponseWriter, _ *http.Request) {
		// As YouTube does it: the tags come after most of a megabyte of
		// script.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><script>var x = "`+strings.Repeat("a", 900<<10)+`";</script>
			<title>A video - YouTube</title><meta property="og:title" content="A video">
			<meta property="og:site_name" content="YouTube"></head><body></body></html>`)
	})
	mux.HandleFunc("/endless", func(w http.ResponseWriter, _ *http.Request) {
		// Tags further in than anyone should have to read.
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><script>`+strings.Repeat("a", maxPage)+`</script><title>Too far</title></head></html>`)
	})
	mux.HandleFunc("/bare", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><title> Just a title </title><meta property="og:image" content="/missing.png"></head></html>`)
	})
	mux.HandleFunc("/untitled", func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body>hello</body></html>`)
	})
	mux.HandleFunc("/big.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(picture(t, 2400, 1200, false))
	})
	mux.HandleFunc("/clear", func(w http.ResponseWriter, _ *http.Request) {
		// No type and no extension: it is a picture by how it starts.
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(picture(t, 40, 30, true))
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/big.png", http.StatusFound)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "ftp://example.com/x.png", http.StatusFound)
	})
	mux.HandleFunc("/liar.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		fmt.Fprint(w, "<script>alert(1)</script>")
	})
	mux.HandleFunc("/doc.pdf", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		fmt.Fprint(w, "%PDF-1.7")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, hits
}

// service returns a service that may fetch from this machine.
func service(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s, err := New(st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.fetcher = newFetcher(true)
	return s
}

func TestFetchPage(t *testing.T) {
	srv, _ := site(t)
	s := service(t)
	p, err := s.fetch(context.Background(), srv.URL+"/article")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != store.PreviewPage {
		t.Fatalf("kind = %q", p.Kind)
	}
	// The escape character a page slipped into its title must not reach a
	// terminal.
	if p.Title != "Go 1.26 is out [31m" {
		t.Errorf("title = %q", p.Title)
	}
	if p.Description != "Everything that changed." || p.Site != "The Go Blog" {
		t.Errorf("description = %q, site = %q", p.Description, p.Site)
	}
	if p.ImageW != 1200 || p.ImageH != 600 || !strings.HasSuffix(p.Image, ".jpg") {
		t.Fatalf("picture = %q %dx%d, want a 1200x600 jpg", p.Image, p.ImageW, p.ImageH)
	}
	img, err := s.Picture(p.Image)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 1200 || b.Dy() != 600 {
		t.Errorf("stored picture is %v", b)
	}
	if again, _ := s.Picture(p.Image); again != img {
		t.Error("the same picture should be the same value while it is kept")
	}
}

func TestFetchPageWithoutExtras(t *testing.T) {
	srv, _ := site(t)
	s := service(t)
	p, err := s.fetch(context.Background(), srv.URL+"/bare")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != store.PreviewPage || p.Title != "Just a title" || p.Image != "" {
		t.Errorf("got %+v", p)
	}
	if p.Site != "127.0.0.1" {
		t.Errorf("site = %q, want the host", p.Site)
	}
}

func TestFetchImage(t *testing.T) {
	srv, _ := site(t)
	s := service(t)
	for _, c := range []struct {
		path, ext string
		w, h      int
	}{
		{"/big.png", ".jpg", 1200, 600},
		{"/moved", ".jpg", 1200, 600},
		{"/clear", ".png", 40, 30}, // see-through, so it stays a PNG
	} {
		p, err := s.fetch(context.Background(), srv.URL+c.path)
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if p.Kind != store.PreviewImage || p.ImageW != c.w || p.ImageH != c.h || !strings.HasSuffix(p.Image, c.ext) {
			t.Errorf("%s: got %+v", c.path, p)
		}
		path, _, ok := s.Path(p.Image)
		if !ok {
			t.Fatalf("%s: %q is not a name we give", c.path, p.Image)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", c.path, err)
		}
	}
	// Nothing is left behind but the pictures.
	files, _ := os.ReadDir(s.dir)
	if len(files) != 2 {
		t.Errorf("%d files in the picture directory, want 2", len(files))
	}
}

func TestFetchNothingToShow(t *testing.T) {
	srv, _ := site(t)
	s := service(t)
	for _, u := range []string{
		srv.URL + "/untitled",
		srv.URL + "/liar.png",
		srv.URL + "/doc.pdf",
		srv.URL + "/loop",
		srv.URL + "/away",
		srv.URL + "/nowhere",
		"ftp://example.com/a.png",
		"http://user:pass@example.com/",
		"http://" + strings.Repeat("a", maxURL) + ".example.com/",
	} {
		p, err := s.fetch(context.Background(), u)
		if err == nil || p == nil || p.Kind != store.PreviewNone {
			t.Errorf("%.60s: got %+v, %v", u, p, err)
		}
	}
}

// A member picks the address, so the fetch must not reach this machine, the
// tailnet or a cloud's metadata service.
func TestPrivateAddressesAreRefused(t *testing.T) {
	srv, hits := site(t)
	s := service(t)
	s.fetcher = newFetcher(false)
	p, err := s.fetch(context.Background(), srv.URL+"/article")
	if err == nil || p.Kind != store.PreviewNone || hits.Load() != 0 {
		t.Fatalf("a loopback address was fetched: %+v, %v, %d requests", p, err, hits.Load())
	}
	if !strings.Contains(err.Error(), "not a public address") {
		t.Errorf("refused for the wrong reason: %v", err)
	}
	for addr, want := range map[string]bool{
		"1.1.1.1":                true,
		"2606:4700:4700::1111":   true,
		"127.0.0.1":              false,
		"::1":                    false,
		"10.1.2.3":               false,
		"172.16.0.1":             false,
		"192.168.1.1":            false,
		"169.254.169.254":        false, // cloud metadata
		"100.100.100.100":        false, // the tailnet
		"0.0.0.0":                false,
		"255.255.255.255":        false,
		"224.0.0.1":              false,
		"fd7a:115c:a1e0::1":      false, // the tailnet, IPv6
		"fe80::1":                false,
		"::ffff:10.0.0.1":        false, // an IPv4 address written as IPv6
		"64:ff9b::a00:1":         false,
		"2002:a00:1::1":          false,
		"::":                     false,
		"::ffff:169.254.169.254": false,
	} {
		if got := publicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("publicAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestLookupFetchesInTheBackground(t *testing.T) {
	srv, hits := site(t)
	s := service(t)
	changed := make(chan struct{}, 8)
	s.OnChange = func() { changed <- struct{}{} }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	good, bad := srv.URL+"/article", srv.URL+"/untitled"
	if got := s.Lookup(ctx, []string{good, bad}); len(got) != 0 {
		t.Fatalf("nothing has been fetched yet, got %v", got)
	}
	// Asked again before the fetch: still one fetch each.
	s.Lookup(ctx, []string{good, bad})
	s.Start(ctx)
	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Fatal("no preview arrived")
	}
	// Wait for the one with nothing to show to be recorded too.
	deadline := time.Now().Add(10 * time.Second)
	for {
		known, err := s.st.Previews(ctx, []string{good, bad})
		if err != nil {
			t.Fatal(err)
		}
		if len(known) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of 2 recorded", len(known))
		}
		time.Sleep(10 * time.Millisecond)
	}
	got := s.Lookup(ctx, []string{good, bad})
	if len(got) != 1 || got[good] == nil || got[good].Title == "" {
		t.Fatalf("got %v", got)
	}
	posts := []*store.Post{
		{ID: 1, Body: "see " + good + " and " + bad},
		{ID: 2, Body: "no links here"},
		{ID: 3, Body: "```\n" + good + "\n```"},
	}
	by := s.ForPosts(ctx, posts)
	if len(by) != 1 || len(by[1]) != 1 || by[1][0].URL != good {
		t.Errorf("ForPosts = %v", by)
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("%d page fetches, want one for each address", n)
	}

	// A day on, the link that had nothing is tried once more; the one
	// that has a preview is left alone.
	s.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	s.Lookup(ctx, []string{good, bad})
	deadline = time.Now().Add(10 * time.Second)
	for hits.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatal("the empty link was not tried again")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := hits.Load(); n != 3 {
		t.Errorf("%d page fetches, want 3", n)
	}
}

func TestOffIsQuiet(t *testing.T) {
	var s *Service
	if s.Lookup(context.Background(), []string{"https://example.com"}) != nil ||
		s.ForPosts(context.Background(), []*store.Post{{ID: 1, Body: "https://example.com"}}) != nil {
		t.Error("previews that are off should find nothing")
	}
	if _, _, ok := s.Path(strings.Repeat("a", 64) + ".jpg"); ok {
		t.Error("previews that are off have no pictures")
	}
}

func TestPathTakesOnlyOurNames(t *testing.T) {
	s := service(t)
	for _, n := range []string{"", "../bbs.db", "a.jpg", strings.Repeat("a", 64) + ".gif", strings.Repeat("g", 64) + ".jpg", strings.Repeat("a", 64) + ".jpg/..", "incoming-123"} {
		if _, _, ok := s.Path(n); ok {
			t.Errorf("Path(%q) should be refused", n)
		}
	}
	if _, kind, ok := s.Path(strings.Repeat("0", 64) + ".png"); !ok || kind != "image/png" {
		t.Error("a name we give was refused")
	}
}

func TestOrientation(t *testing.T) {
	// A JPEG that starts with an EXIF block saying "quarter turn".
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08" + "\x00\x01" + "\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00" + "\x00\x00\x00\x00")
	exif := append([]byte("Exif\x00\x00"), tiff...)
	raw := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, byte((len(exif) + 2) >> 8), byte(len(exif) + 2)}, exif...)
	raw = append(raw, 0xFF, 0xDA)
	if got := orientation(raw); got != 6 {
		t.Fatalf("orientation = %d, want 6", got)
	}
	if got := orientation([]byte("\x89PNG....")); got != 1 {
		t.Errorf("a PNG has no orientation, got %d", got)
	}
	if got := orientation(raw[:9]); got != 1 {
		t.Errorf("a cut-off file should read as upright, got %d", got)
	}

	// Two pixels side by side, red then blue. Turned a quarter clockwise,
	// red is on top.
	src := image.NewRGBA(image.Rect(0, 0, 2, 1))
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	src.SetRGBA(0, 0, red)
	src.SetRGBA(1, 0, blue)
	got := upright(src, 6)
	if b := got.Bounds(); b.Dx() != 1 || b.Dy() != 2 || got.RGBAAt(0, 0) != red || got.RGBAAt(0, 1) != blue {
		t.Errorf("quarter turn: %v %v %v", got.Bounds(), got.RGBAAt(0, 0), got.RGBAAt(0, 1))
	}
	got = upright(src, 8)
	if got.RGBAAt(0, 0) != blue || got.RGBAAt(0, 1) != red {
		t.Error("quarter turn the other way")
	}
	if got = upright(src, 3); got.RGBAAt(0, 0) != blue || got.RGBAAt(1, 0) != red {
		t.Error("upside down")
	}
	if upright(src, 1) != src {
		t.Error("an upright picture should be left as it is")
	}
}

// The pictures are a copy of what is on the web. If they are lost, the
// posts still open, and the pictures come back.
func TestLostPicturesAreFetchedAgain(t *testing.T) {
	srv, _ := site(t)
	s := service(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	page, pic := srv.URL+"/article", srv.URL+"/big.png"
	for _, u := range []string{page, pic} {
		p, err := s.fetch(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.st.SavePreview(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Lookup(ctx, []string{page, pic}); len(got) != 2 || got[page].Image == "" {
		t.Fatalf("before: %v", got)
	}
	files, _ := os.ReadDir(s.dir)
	for _, f := range files {
		os.Remove(s.dir + "/" + f.Name())
	}
	// The page keeps its words; the picture link has nothing to draw.
	got := s.Lookup(ctx, []string{page, pic})
	if len(got) != 1 || got[page] == nil || got[page].Image != "" || got[page].Title == "" {
		t.Fatalf("with the pictures gone: %v", got)
	}
	changed := make(chan struct{}, 8)
	s.OnChange = func() { changed <- struct{}{} }
	s.Start(ctx)
	for range 2 {
		select {
		case <-changed:
		case <-time.After(10 * time.Second):
			t.Fatal("the pictures were not fetched again")
		}
	}
	if got := s.Lookup(ctx, []string{page, pic}); len(got) != 2 || got[page].Image == "" || !s.have(got[pic].Image) {
		t.Fatalf("after: %v", got)
	}
}

// A page's tags can sit a long way in. They are found, up to a limit.
func TestFetchPageWithALongHead(t *testing.T) {
	srv, _ := site(t)
	s := service(t)
	p, err := s.fetch(context.Background(), srv.URL+"/heavy")
	if err != nil || p.Kind != store.PreviewPage || p.Title != "A video" || p.Site != "YouTube" {
		t.Fatalf("got %+v, %v", p, err)
	}
	if p, err := s.fetch(context.Background(), srv.URL+"/endless"); err == nil || p.Kind != store.PreviewNone {
		t.Fatalf("a page with its title past the limit: got %+v, %v", p, err)
	}
}

// Starting forgets the links that had nothing to show, so a new version
// gets to try them, and keeps the ones that had something.
func TestStartTriesEmptyLinksAgain(t *testing.T) {
	srv, hits := site(t)
	s := service(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	good, bad := srv.URL+"/article", srv.URL+"/untitled"
	for _, u := range []string{good, bad} {
		p, _ := s.fetch(ctx, u)
		if err := s.st.SavePreview(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	before := hits.Load()
	s.Start(ctx)
	known, err := s.st.Previews(ctx, []string{good, bad})
	if err != nil || len(known) != 1 || known[good] == nil {
		t.Fatalf("after starting, known = %v, %v", known, err)
	}
	// Opening the post asks about both; only the empty one is fetched.
	s.Lookup(ctx, []string{good, bad})
	deadline := time.Now().Add(10 * time.Second)
	for hits.Load() == before {
		if time.Now().After(deadline) {
			t.Fatal("the empty link was not tried again")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := hits.Load() - before; n != 1 {
		t.Errorf("%d fetches after starting, want 1", n)
	}
}
