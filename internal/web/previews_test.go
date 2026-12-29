package web

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/preview"
	"github.com/forgeutah/forge-bbs/internal/store"
)

const (
	catLink  = "https://pics.example/cat.png"
	blogLink = "https://blog.example/go-1-26?a=1&b=2"
)

// withPreviews gives the site link previews, with a picture link and a page
// link already fetched. It returns the stored picture's name.
func withPreviews(t *testing.T, s *site) (pic string) {
	t.Helper()
	svc, err := preview.New(s.st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.srv.cfg.Previews = svc
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 320, 200))); err != nil {
		t.Fatal(err)
	}
	pic, _, _, err = svc.Keep(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*store.Preview{
		{URL: catLink, Kind: store.PreviewImage, Image: pic, ImageW: 320, ImageH: 200},
		{URL: blogLink, Kind: store.PreviewPage, Title: `Go 1.26 <b>is</b> out`, Description: `"Everything" that changed`, Site: "The Go Blog"},
	} {
		if err := s.st.SavePreview(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	return pic
}

func TestThreadPageShowsLinkPreviews(t *testing.T) {
	s := newSite(t)
	pic := withPreviews(t, s)
	var made wireCreated
	body := "a cat " + catLink + " and reading " + blogLink + " and https://nothing.example/yet"
	if code := s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Links", "body": body}, &made); code != http.StatusCreated {
		t.Fatalf("create = %d", code)
	}
	path := "/t/" + itoa(made.ID)

	page := s.get(sam, path).Body.String()
	for _, want := range []string{
		`<a class="shot" href="` + catLink + `" rel="noopener noreferrer nofollow"><img src="/media/` + pic + `" width="320" height="200"`,
		`<a class="card" href="https://blog.example/go-1-26?a=1&amp;b=2"`,
		`<span class="card-site">The Go Blog</span>`,
		// What a page says about itself is text, never markup.
		`<span class="card-title">Go 1.26 &lt;b&gt;is&lt;/b&gt; out</span>`,
		`<span class="card-desc">&#34;Everything&#34; that changed</span>`,
		// The posts are redrawn when a preview arrives.
		`data-live="thread:` + itoa(made.ID) + ` preview"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("thread page is missing %s", want)
		}
	}
	if n := strings.Count(page, `class="card"`) + strings.Count(page, `class="shot"`); n != 2 {
		t.Errorf("%d previews drawn, want 2: the third link has not been fetched", n)
	}

	// The same through the API.
	var got wireThreadPage
	if code := s.api(sam, "GET", "/api/v1/threads/"+itoa(made.ID), nil, &got); code != 200 {
		t.Fatalf("thread = %d", code)
	}
	pv := got.Posts[0].Previews
	if len(pv) != 2 || pv[0].Kind != "image" || pv[0].URL != catLink || pv[0].Image == nil ||
		pv[0].Image.URL != "/media/"+pic || pv[0].Image.Width != 320 || pv[0].Image.Height != 200 {
		t.Fatalf("previews = %+v", pv)
	}
	if pv[1].Kind != "page" || pv[1].Title != "Go 1.26 <b>is</b> out" || pv[1].Site != "The Go Blog" || pv[1].Image != nil {
		t.Errorf("page preview = %+v", pv[1])
	}

	// A post without links has an empty list, not a missing one.
	var reply wireCreated
	s.api(sam, "POST", "/api/v1/threads/"+itoa(made.ID)+"/replies", map[string]any{"body": "nice"}, &reply)
	raw := s.get(sam, "/api/v1/threads/"+itoa(made.ID)).Body.String()
	if !strings.Contains(raw, `"previews":[]`) {
		t.Errorf("a post without previews should say so with an empty list: %s", raw)
	}
}

func TestMediaIsServedToMembersOnly(t *testing.T) {
	s := newSite(t)
	pic := withPreviews(t, s)

	w := s.get(mia, "/media/"+pic)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("picture = %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if _, err := png.Decode(w.Body); err != nil {
		t.Errorf("what was served is not the picture: %v", err)
	}
	// It never changes, so the browser may keep it; nothing in between may.
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "immutable") {
		t.Errorf("Cache-Control = %q", cc)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("a picture must not be sniffed into something else")
	}

	// Not through the proxy: nothing.
	if w := s.do(request("GET", "/media/"+pic, mia, nil, map[string]string{headerSecret: ""})); w.Code != http.StatusUnauthorized {
		t.Errorf("without the proxy's secret = %d, want 401", w.Code)
	}
	for _, name := range []string{strings.Repeat("0", 64) + ".png", "..%2Fbbs.db", "x.png", pic + "x"} {
		if w := s.get(mia, "/media/"+name); w.Code != http.StatusNotFound {
			t.Errorf("/media/%s = %d, want 404", name, w.Code)
		}
	}
}

// With previews off, a post is its text and there are no pictures to ask for.
func TestPreviewsOff(t *testing.T) {
	s := newSite(t)
	var made wireCreated
	s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Links", "body": "see " + catLink}, &made)
	page := s.get(mia, "/t/"+itoa(made.ID))
	if page.Code != 200 || strings.Contains(page.Body.String(), `class="previews"`) {
		t.Errorf("thread page with previews off = %d", page.Code)
	}
	if w := s.get(mia, "/media/"+strings.Repeat("0", 64)+".png"); w.Code != http.StatusNotFound {
		t.Errorf("media with previews off = %d", w.Code)
	}
}

func TestPreviewEventsReachThePage(t *testing.T) {
	if kindNames[hub.Preview] != "preview" {
		t.Fatalf("a preview event goes out as %q", kindNames[hub.Preview])
	}
}

// The feed and a board show each post whole: what it says and what its
// links lead to, under its title. Notifications stay rows.
func TestListsShowEachPostWhole(t *testing.T) {
	s := newSite(t)
	pic := withPreviews(t, s)
	var made, plain wireCreated
	s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Links", "body": "a cat " + catLink + " for @sam <b>"}, &made)
	s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Words", "body": "just words\n```\ncode here\n```"}, &plain)
	s.api(sam, "POST", "/api/v1/threads/"+itoa(made.ID)+"/replies", map[string]any{"body": "a reply the list leaves out"}, nil)

	for _, path := range []string{"/", "/b/general"} {
		// (The cookie is what skipping the welcome page leaves behind.)
		page := s.do(request("GET", path, mia, nil, map[string]string{"Cookie": welcomeCookie + "=1"})).Body.String()
		if !strings.Contains(page, `<a class="row`) {
			t.Fatalf("%s has no rows", path)
		}
		for _, want := range []string{
			` href="/t/` + itoa(made.ID) + `">`,
			`<div class="row-text"><div class="prose">a cat <a href="` + catLink + `"`,
			`<a class="at" href="/u/sam">@sam</a> &lt;b&gt;`,
			`<a class="shot" href="` + catLink + `" rel="noopener noreferrer nofollow"><img src="/media/` + pic + `"`,
			`just words`, `<pre><code>code here</code></pre>`,
			`data-live="thread preview"`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s is missing %s", path, want)
			}
		}
		if strings.Contains(page, "a reply the list leaves out") {
			t.Errorf("%s shows a reply: the list is the posts", path)
		}
		// A link inside a post is not inside the link that opens the post.
		head := page[strings.Index(page, `<a class="row`):]
		if head = head[:strings.Index(head, "</a>")]; strings.Contains(head, "row-post") || strings.Contains(head, "<a href") {
			t.Errorf("%s: the post's text is inside its title's link", path)
		}
	}
	notes := s.get(mia, "/notifications").Body.String()
	if !strings.Contains(notes, "Links") || strings.Contains(notes, "row-post") {
		t.Error("notifications should be rows without the posts' text")
	}
}

// A post's page leads with who wrote it and when, then its title, then what
// it says; the count of replies comes after the post, above them.
func TestPostPageLeadsWithAuthorThenTitle(t *testing.T) {
	s := newSite(t)
	var made wireCreated
	s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "What the title says", "kind": "question", "body": "what the post says"}, &made)
	s.api(sam, "POST", "/api/v1/threads/"+itoa(made.ID)+"/replies", map[string]any{"body": "what the reply says"}, nil)
	page := s.get(mia, "/t/"+itoa(made.ID)).Body.String()
	order := []string{
		`<a data-back href="/b/general">general</a>`,
		`<a class="at" href="/u/mia">@mia</a>`,
		`<h1 class="post-title">What the title says</h1>`,
		`what the post says`,
		`? needs an answer`,
		`1 reply`,
		`<a class="at" href="/u/sam">@sam</a>`,
		`what the reply says`,
	}
	last := -1
	for _, want := range order {
		at := strings.Index(page, want)
		if at < 0 {
			t.Fatalf("the page is missing %s", want)
		}
		if at < last {
			t.Errorf("%s comes too early on the page", want)
		}
		last = at
	}
	if n := strings.Count(page, "<h1"); n != 1 {
		t.Errorf("%d headings, want the title alone", n)
	}
}
