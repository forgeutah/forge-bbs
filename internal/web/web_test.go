package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

const (
	testSecret    = "current-secret-current-secret-current"
	testOldSecret = "previous-secret-previous-secret-prev"
	testTeam      = "T0FORGE"
	testOrigin    = "https://board.forgeut.dev"
)

type site struct {
	t   *testing.T
	st  *store.Store
	hub *hub.Hub
	srv *Server
	h   http.Handler
}

func newSite(t *testing.T) *site {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	h := hub.New()
	srv, err := New(Config{
		ProxySecrets: []string{testSecret, testOldSecret},
		SlackTeamID:  testTeam,
		PublicURL:    testOrigin,
		AuthURL:      "https://auth.forgeut.dev",
		SSHHost:      "bbs.forgeut.dev",
	}, st, h)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return &site{t: t, st: st, hub: h, srv: srv, h: srv.Handler()}
}

// person is a signed-in member as forge-proxy would describe them.
type person struct {
	id   string
	name string
}

var (
	mia = person{"41", "Mia"}
	sam = person{"42", "Sam"}
)

// request builds a request carrying a complete, valid proxy contract.
// Entries in override replace headers; an empty value removes one.
func request(method, target string, who person, form url.Values, override map[string]string) *http.Request {
	var r *http.Request
	if form != nil {
		r = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	// forge-proxy rewrites Host to the upstream's own name.
	r.Host = "forge-bbs:8080"
	headers := map[string]string{
		headerSecret:      testSecret,
		headerVersion:     "1",
		headerUserID:      who.id,
		headerEmail:       strings.ToLower(who.name) + "@example.com",
		headerName:        who.name,
		headerAvatar:      "https://avatars.example.com/a.png",
		headerRoles:       "",
		headerSlackUserID: "U0" + who.id,
		headerSlackTeamID: testTeam,
		"Sec-Fetch-Site":  "same-origin",
	}
	for k, v := range override {
		headers[k] = v
	}
	for k, v := range headers {
		if v != "" {
			r.Header.Set(k, v)
		}
	}
	return r
}

func (s *site) do(r *http.Request) *httptest.ResponseRecorder {
	s.t.Helper()
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	return w
}

func (s *site) get(who person, target string) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.do(request(http.MethodGet, target, who, nil, nil))
}

// post submits a form and returns where it redirects to.
func (s *site) post(who person, target string, form url.Values) string {
	s.t.Helper()
	w := s.do(request(http.MethodPost, target, who, form, nil))
	if w.Code != http.StatusSeeOther {
		s.t.Fatalf("POST %s = %d, want a redirect; body: %s", target, w.Code, w.Body.String())
	}
	return w.Header().Get("Location")
}

func (s *site) members() int {
	s.t.Helper()
	list, err := s.st.Members(context.Background(), "")
	if err != nil {
		s.t.Fatalf("members: %v", err)
	}
	return len(list)
}

func wantBody(t *testing.T, w *httptest.ResponseRecorder, code int, parts ...string) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, code, w.Body.String())
	}
	for _, p := range parts {
		if !strings.Contains(w.Body.String(), p) {
			t.Errorf("body does not contain %q", p)
		}
	}
}

// A member who signed in to forge-proxy with LinkKeys alone has no Slack
// identity: both Slack headers arrive empty. The workspace check is for
// Slack members and does not turn them away.
func TestMemberWithoutSlackIsAdmitted(t *testing.T) {
	s := newSite(t)
	w := s.do(request(http.MethodGet, "/", mia, nil, map[string]string{
		headerSlackTeamID: "", headerSlackUserID: "", headerAvatar: "", headerEmail: "",
	}))
	// A first visit is admitted by being sent to the welcome page.
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/welcome" {
		t.Fatalf("status = %d to %q, want the welcome redirect; body: %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if n := s.members(); n != 1 {
		t.Errorf("members = %d, want 1", n)
	}
}

// A request that fails any part of the proxy contract sees no page and
// creates no member.
func TestBrokenContractGets401AndNothingElse(t *testing.T) {
	cases := map[string]map[string]string{
		"no secret":     {headerSecret: ""},
		"wrong secret":  {headerSecret: "not-the-secret-not-the-secret-not-the"},
		"secret prefix": {headerSecret: testSecret[:10]},
		"wrong team":    {headerSlackTeamID: "T0OTHER"},
		// A Slack member with no team, or a team with no Slack member, is
		// not someone the proxy sends: neither passes as a LinkKeys member.
		"no team":             {headerSlackTeamID: ""},
		"wrong team, no user": {headerSlackTeamID: "T0OTHER", headerSlackUserID: ""},
		"unknown contract":    {headerVersion: "2"},
		"non-numeric user id": {headerUserID: "abc"},
		"missing user id":     {headerUserID: ""},
		"zero user id":        {headerUserID: "0"},
	}
	for _, path := range []string{"/", "/t/1", "/static/app.css", "/events", "/handles?q=a"} {
		for name, override := range cases {
			t.Run(name+" "+path, func(t *testing.T) {
				s := newSite(t)
				w := s.do(request(http.MethodGet, path, mia, nil, override))
				if w.Code != http.StatusUnauthorized {
					t.Errorf("status = %d, want 401", w.Code)
				}
				if got := w.Body.String(); got != "unauthorized\n" {
					t.Errorf("body = %q, want only the word", got)
				}
				if n := s.members(); n != 0 {
					t.Errorf("members = %d, want 0", n)
				}
			})
		}
	}
}

func TestNoHeadersAtAllGets401(t *testing.T) {
	s := newSite(t)
	w := s.do(httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestHealthzNeedsNoSignIn(t *testing.T) {
	s := newSite(t)
	w := s.do(httptest.NewRequest(http.MethodGet, "/healthz", nil))
	wantBody(t, w, http.StatusOK, "ok")
}

func TestPreviousSecretAcceptedDuringRotation(t *testing.T) {
	s := newSite(t)
	w := s.do(request(http.MethodGet, "/boards", mia, nil, map[string]string{headerSecret: testOldSecret}))
	wantBody(t, w, http.StatusOK, "general")
}

func TestNewRefusesAShortSecretAndNoSecret(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	if _, err := New(Config{ProxySecrets: []string{"short"}}, st, hub.New()); err == nil {
		t.Error("a short secret was accepted")
	}
	if _, err := New(Config{}, st, hub.New()); err == nil {
		t.Error("no secret at all was accepted outside dev mode")
	}
}

// The web member is the SSH member: both are keyed on the forge user id.
func TestWebAndSSHAreOneMember(t *testing.T) {
	s := newSite(t)
	ctx := context.Background()
	viaSSH, err := s.st.UpsertMember(ctx, store.Identity{ForgeUserID: 41, Email: "mia@example.com", Name: "Mia"})
	if err != nil {
		t.Fatal(err)
	}
	wantBody(t, s.get(mia, "/boards"), http.StatusOK, "@"+viaSSH.Handle)
	if n := s.members(); n != 1 {
		t.Fatalf("members = %d, want the one row", n)
	}
}

func TestIdentityHeadersAreStoredAndRefreshed(t *testing.T) {
	s := newSite(t)
	ctx := context.Background()
	s.do(request(http.MethodGet, "/boards", mia, nil, map[string]string{headerName: "UTF-8''M%C3%ADa%20R", headerRoles: "admin, founder"}))
	list, _ := s.st.Members(ctx, "")
	if len(list) != 1 {
		t.Fatalf("members = %d", len(list))
	}
	m := list[0]
	if m.Name != "Mía R" || m.Email != "mia@example.com" || !m.IsAdmin() || len(m.Roles) != 2 {
		t.Errorf("member = %+v", m)
	}
	// A changed name is written at once, not after the refresh interval.
	s.do(request(http.MethodGet, "/boards", mia, nil, map[string]string{headerName: "Mia Rivera"}))
	if m, _ = s.st.Member(ctx, m.ID); m.Name != "Mia Rivera" || m.IsAdmin() {
		t.Errorf("after a change: name %q admin %v", m.Name, m.IsAdmin())
	}
}

func TestNewMemberIsSentToWelcomeOnceThenLeftAlone(t *testing.T) {
	s := newSite(t)
	w := s.get(mia, "/")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/welcome" {
		t.Fatalf("first visit = %d to %q, want a redirect to /welcome", w.Code, w.Header().Get("Location"))
	}
	wantBody(t, s.get(mia, "/welcome"), http.StatusOK, "Welcome to Forge Utah", `value="mia"`)
	// A link to a thread is never interrupted.
	if w := s.get(mia, "/boards"); w.Code != http.StatusOK {
		t.Errorf("/boards = %d for a new member", w.Code)
	}
	if to := s.post(mia, "/profile", url.Values{"first": {"1"}, "handle": {"mia"}, "helps": {"Go,  Postgres"}, "mentor": {"1"}, "intro": {"1"}}); to != "/boards" {
		t.Errorf("after the welcome form: %q, want /boards", to)
	}
	wantBody(t, s.get(mia, "/"), http.StatusOK, "your feed")
	wantBody(t, s.get(mia, "/u/mia"), http.StatusOK, "go, postgres", "mentor")
}

func TestProfileRefusesATakenHandleAndKeepsTheForm(t *testing.T) {
	s := newSite(t)
	s.get(sam, "/boards")
	w := s.do(request(http.MethodPost, "/profile", mia, url.Values{"handle": {"sam"}, "helps": {"rust"}}, nil))
	wantBody(t, w, http.StatusUnprocessableEntity, "That handle is taken.", `value="rust"`)
}

// The whole loop: post, reply, nested reply, notification, helpful.
func TestPostReplyNotifyAndHelpful(t *testing.T) {
	s := newSite(t)
	s.get(mia, "/boards")
	s.get(sam, "/boards")

	var events []hub.Event
	got := make(chan hub.Event, 16)
	defer s.hub.Subscribe(0, "listener", func(e hub.Event) { got <- e })()
	drain := func() {
		t.Helper()
		for {
			select {
			case e := <-got:
				events = append(events, e)
			case <-time.After(50 * time.Millisecond):
				return
			}
		}
	}

	to := s.post(mia, "/b/general/new", url.Values{"title": {"Which sqlite driver?"}, "kind": {"question"}, "body": {"modernc or mattn?"}})
	if to != "/t/1" {
		t.Fatalf("new post went to %q", to)
	}
	if to := s.post(sam, "/t/1/reply", url.Values{"body": {"modernc: no cgo. <script>alert(1)</script>"}}); to != "/t/1#p2" {
		t.Fatalf("reply went to %q", to)
	}
	if to := s.post(mia, "/t/1/reply", url.Values{"parent": {"2"}, "body": {"thanks @sam"}}); to != "/t/1#p3" {
		t.Fatalf("nested reply went to %q", to)
	}
	drain()
	threads := 0
	for _, e := range events {
		if e.Kind == hub.Thread && e.ThreadID == 1 {
			threads++
		}
	}
	if threads != 3 {
		t.Errorf("thread events = %d, want one per post", threads)
	}

	// Sam is told about the reply to his reply, with a link to that post.
	wantBody(t, s.get(sam, "/notifications"), http.StatusOK, `href="/t/1#p3"`, "1 reply, 1 mention", "@mia", "1 new")
	// Opening the thread reads it.
	page := s.get(sam, "/t/1")
	wantBody(t, page, http.StatusOK, "Which sqlite driver?", "? question", `class="post d2"`,
		"&lt;script&gt;alert(1)&lt;/script&gt;", `<a class="at ref" href="/u/sam">@sam</a>`)
	if strings.Contains(page.Body.String(), "<script>alert") {
		t.Fatal("a post's HTML was not escaped")
	}
	wantBody(t, s.get(sam, "/notifications"), http.StatusOK, "nothing new")

	// Sam cannot mark his own reply. Mia can.
	s.post(sam, "/t/1/helpful", url.Values{"post": {"2"}})
	s.post(mia, "/t/1/helpful", url.Values{"post": {"2"}})
	wantBody(t, s.get(mia, "/t/1"), http.StatusOK, "1 person found this helpful")
	wantBody(t, s.get(mia, "/b/general"), http.StatusOK, "@mia · question · 2 replies")

	// Nobody accepts an answer: that is not something a post has. The
	// page does not offer it, and the address it used to post to is gone.
	for _, who := range []person{mia, sam} {
		if body := s.get(who, "/t/1").Body.String(); strings.Contains(body, "answer") {
			t.Errorf("%s's page still speaks of answers", who.name)
		}
	}
	if w := s.do(request(http.MethodPost, "/t/1/answer", mia, url.Values{"post": {"2"}}, nil)); w.Code != http.StatusNotFound {
		t.Errorf("POST /t/1/answer = %d, want 404", w.Code)
	}
}

func TestActionsOnAPostFromAnotherThreadAreRefused(t *testing.T) {
	s := newSite(t)
	s.get(sam, "/boards")
	s.post(mia, "/b/general/new", url.Values{"title": {"one"}, "body": {"a"}})
	s.post(mia, "/b/general/new", url.Values{"title": {"two"}, "body": {"b"}})
	s.post(sam, "/t/2/reply", url.Values{"body": {"in two"}}) // post 3
	w := s.do(request(http.MethodPost, "/t/1/helpful", mia, url.Values{"post": {"3"}}, nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("marking a reply from thread 2 on thread 1 = %d, want 404", w.Code)
	}
}

func TestEmptyPostAndReplyKeepTheDraft(t *testing.T) {
	s := newSite(t)
	w := s.do(request(http.MethodPost, "/b/general/new", mia, url.Values{"title": {"kept title"}, "body": {"  "}}, nil))
	wantBody(t, w, http.StatusUnprocessableEntity, "A post needs a title", `value="kept title"`)
	s.post(mia, "/b/general/new", url.Values{"title": {"t"}, "body": {"b"}})
	w = s.do(request(http.MethodPost, "/t/1/reply", mia, url.Values{"body": {""}}, nil))
	wantBody(t, w, http.StatusUnprocessableEntity, "Write something first.")
}

// forge-proxy rewrites Host, so a form post is ours when the browser says
// it is same-origin, or names the public address as its origin.
func TestCrossSiteFormPostsAreRefused(t *testing.T) {
	s := newSite(t)
	form := url.Values{"title": {"t"}, "body": {"b"}}
	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"same-origin fetch metadata", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusSeeOther},
		{"cross-site fetch metadata", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"same-site sibling app", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://other.forgeut.dev"}, http.StatusForbidden},
		{"old browser, our origin", map[string]string{"Sec-Fetch-Site": "", "Origin": testOrigin}, http.StatusSeeOther},
		{"old browser, another origin", map[string]string{"Sec-Fetch-Site": "", "Origin": "https://evil.example"}, http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := s.do(request(http.MethodPost, "/b/general/new", mia, form, c.headers))
			if w.Code != c.want {
				t.Errorf("status = %d, want %d", w.Code, c.want)
			}
		})
	}
}

func TestReturnAddressCannotLeaveTheSite(t *testing.T) {
	s := newSite(t)
	for _, to := range []string{"https://evil.example/", "//evil.example/", `/\evil.example`, ""} {
		if got := s.post(mia, "/b/go/join", url.Values{"joined": {"1"}, "return": {to}}); got != "/" {
			t.Errorf("return %q redirected to %q, want /", to, got)
		}
	}
	if got := s.post(mia, "/b/go/join", url.Values{"joined": {"0"}, "return": {"/boards"}}); got != "/boards" {
		t.Errorf("a local return went to %q", got)
	}
}

func TestChatRoomsComeWithJoinedBoards(t *testing.T) {
	s := newSite(t)
	s.get(mia, "/boards")
	wantBody(t, s.get(mia, "/chat"), http.StatusOK, "lobby", "Quiet in here")
	if w := s.get(mia, "/chat/go"); w.Code != http.StatusNotFound {
		t.Errorf("a room for a board she has not joined = %d, want 404", w.Code)
	}
	w := s.do(request(http.MethodPost, "/chat/go", mia, url.Values{"body": {"sneaking in"}}, nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("saying something there = %d, want 404", w.Code)
	}
	s.post(mia, "/b/go/join", url.Values{"joined": {"1"}, "return": {"/boards"}})

	got := make(chan hub.Event, 8)
	defer s.hub.Subscribe(0, "listener", func(e hub.Event) {
		if e.Kind == hub.Chat {
			got <- e
		}
	})()
	w = s.do(request(http.MethodPost, "/chat/go", mia, url.Values{"body": {"hello <b>go</b>"}}, map[string]string{"X-Requested-With": "fetch"}))
	if w.Code != http.StatusNoContent {
		t.Fatalf("say = %d, want 204 for the page's script", w.Code)
	}
	select {
	case e := <-got:
		if e.Room != "board:go" {
			t.Errorf("event room = %q", e.Room)
		}
	case <-time.After(time.Second):
		t.Fatal("no chat event was published")
	}
	wantBody(t, s.get(mia, "/chat/go"), http.StatusOK, "hello &lt;b&gt;go&lt;/b&gt;", `data-live="chat:board:go"`)

	// Someone named in a message is marked apart from the message's
	// author, and an address in one can be followed.
	s.do(request(http.MethodPost, "/chat/go", mia, url.Values{"body": {"thanks @sam, not a@b.co, see https://go.dev."}}, nil))
	wantBody(t, s.get(mia, "/chat/go"), http.StatusOK,
		`<a class="at" href="/u/mia">@mia</a>`,
		`thanks <a class="at ref" href="/u/sam">@sam</a>, not a@b.co, see <a href="https://go.dev" rel="noopener noreferrer nofollow">https://go.dev</a>.`)
}

func TestChatBecomesAPostDraft(t *testing.T) {
	s := newSite(t)
	s.get(mia, "/boards")
	s.get(sam, "/boards")
	for _, line := range []string{"is anyone using sqlc?", "yes, with pgx", "unrelated"} {
		s.do(request(http.MethodPost, "/chat/lobby", sam, url.Values{"body": {line}}, nil))
	}
	w := s.get(mia, "/b/general/new?chat=lobby&m=1&m=2")
	wantBody(t, w, http.StatusOK, `value="is anyone using sqlc?"`, "From chat in lobby:", "@sam: yes, with pgx")
	if strings.Contains(w.Body.String(), "unrelated") {
		t.Error("a message that was not picked is in the draft")
	}
}

func TestHandlesOffersThreadPeopleFirst(t *testing.T) {
	s := newSite(t)
	sal := person{"43", "Sal"}
	for _, p := range []person{mia, sam, sal} {
		s.get(p, "/boards")
	}
	s.post(mia, "/b/general/new", url.Values{"title": {"t"}, "body": {"b"}})
	s.post(sal, "/t/1/reply", url.Values{"body": {"here"}})
	w := s.get(mia, "/handles?q=s&thread=1")
	var got []struct{ Handle string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v: %s", err, w.Body.String())
	}
	if len(got) != 2 || got[0].Handle != "sal" || got[1].Handle != "sam" {
		t.Errorf("offered %+v, want sal (in the thread) then sam", got)
	}
}

func TestPeopleFilterAndUnknownHandle(t *testing.T) {
	s := newSite(t)
	s.post(mia, "/profile", url.Values{"handle": {"mia"}, "learning": {"rust"}})
	s.post(sam, "/profile", url.Values{"handle": {"sam"}, "helps": {"rust"}, "mentor": {"1"}})
	wantBody(t, s.get(mia, "/people"), http.StatusOK, "You are learning", "1 person here can help with it", "1 open to mentoring")
	w := s.get(mia, "/people?q=rust")
	wantBody(t, w, http.StatusOK, "@sam")
	wantBody(t, s.get(mia, "/u/nobody"), http.StatusNotFound, "Nobody here goes by @nobody")
	wantBody(t, s.get(mia, "/b/nope"), http.StatusNotFound, "no board called nope")
	wantBody(t, s.get(mia, "/t/99"), http.StatusNotFound)
}

func TestMarkReadScopes(t *testing.T) {
	s := newSite(t)
	ctx := context.Background()
	s.get(sam, "/boards")
	s.post(mia, "/b/general/new", url.Values{"title": {"in general"}, "body": {"b"}})
	s.post(mia, "/b/go/new", url.Values{"title": {"in go"}, "body": {"b"}})
	samRow, _ := s.st.MemberByHandle(ctx, "sam")
	unread := func() map[string]int {
		boards, _ := s.st.Boards(ctx, samRow.ID)
		out := map[string]int{}
		for _, b := range boards {
			out[b.Slug] = b.Unread
		}
		return out
	}
	if u := unread(); u["general"] != 1 || u["go"] != 1 {
		t.Fatalf("unread before = %v", u)
	}
	// Sam is in general only, so his feed is general only.
	s.post(sam, "/read", url.Values{"scope": {"feed"}, "return": {"/"}})
	if u := unread(); u["general"] != 0 || u["go"] != 1 {
		t.Errorf("after marking the feed read = %v", u)
	}
	s.post(sam, "/read", url.Values{"scope": {"board"}, "board": {"go"}, "return": {"/b/go"}})
	if u := unread(); u["go"] != 0 {
		t.Errorf("after marking go read = %v", u)
	}
}

func TestRenderBody(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"escapes", `a <b>bold</b> & "quoted"`, `<div class="prose">a &lt;b&gt;bold&lt;/b&gt; &amp; &#34;quoted&#34;</div>`},
		{"link", "see https://go.dev/doc/. ok", `<div class="prose">see <a href="https://go.dev/doc/" rel="noopener noreferrer nofollow">https://go.dev/doc/</a>. ok</div>`},
		{"link cannot carry markup", `https://x.example/"><script>`, `<div class="prose"><a href="https://x.example/" rel="noopener noreferrer nofollow">https://x.example/</a>&#34;&gt;&lt;script&gt;</div>`},
		{"javascript is not a link", "javascript:alert(1)", `<div class="prose">javascript:alert(1)</div>`},
		{"mention", "thanks @Dana.W.", `<div class="prose">thanks <a class="at ref" href="/u/dana.w">@Dana.W</a>.</div>`},
		{"email is not a mention", "mail me@example.com", `<div class="prose">mail me@example.com</div>`},
		{"code", "before\n```go\nif a < b {\n\treturn\n}\n```\nafter @sam", "<div class=\"prose\">before</div><pre><code>if a &lt; b {\n    return\n}</code></pre><div class=\"prose\">after <a class=\"at ref\" href=\"/u/sam\">@sam</a></div>"},
		{"mention in code is left alone", "```\n@sam https://x.example\n```", "<pre><code>@sam https://x.example</code></pre>"},
		{"open fence runs to the end", "```\nx", "<pre><code>x</code></pre>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(renderBody(c.in)); got != c.want {
				t.Errorf("\n got %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestSecurityHeadersOnEveryPage(t *testing.T) {
	s := newSite(t)
	w := s.get(mia, "/boards")
	for header, want := range map[string]string{
		"Cache-Control":           "no-store",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'self'",
	} {
		if got := w.Header().Get(header); !strings.Contains(got, want) {
			t.Errorf("%s = %q, want it to contain %q", header, got, want)
		}
	}
	if w := s.get(mia, "/static/app.js"); w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
		t.Errorf("app.js = %d %q", w.Code, w.Header().Get("Content-Type"))
	}
}

// The event stream says what changed, and an open stream is what "online"
// means for a browser.
func TestEventsStreamAndPresence(t *testing.T) {
	s := newSite(t)
	s.get(mia, "/boards")
	ts := httptest.NewServer(s.h)
	defer ts.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := request(http.MethodGet, ts.URL+"/events", mia, nil, nil).WithContext(ctx)
	req.RequestURI = ""
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				lines <- data
			}
		}
	}()
	next := func(kind string) wireEvent {
		t.Helper()
		for {
			select {
			case raw := <-lines:
				var e wireEvent
				if err := json.Unmarshal([]byte(raw), &e); err != nil {
					t.Fatalf("bad event %q: %v", raw, err)
				}
				if e.Kind == kind {
					return e
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("no %s event arrived", kind)
			}
		}
	}
	if e := next("presence"); !e.Mine {
		t.Errorf("her own arrival was not marked mine: %+v", e)
	}
	if on := s.hub.Online(); len(on) != 1 || on[0] != "mia" {
		t.Fatalf("online = %v, want mia", on)
	}
	s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: 3, ThreadID: 12, MemberID: 999})
	if e := next("thread"); e.Thread != 12 || e.Board != 3 || e.Mine {
		t.Errorf("thread event = %+v", e)
	}
	s.hub.Publish(hub.Event{Kind: hub.Chat, Room: "lobby", MemberID: 999})
	if e := next("chat"); e.Room != "lobby" {
		t.Errorf("chat event = %+v", e)
	}
}

// Loading the next page closes one stream and opens another. That must not
// look like leaving.
func TestPresenceOutlivesAPageLoad(t *testing.T) {
	s := newSite(t)
	s.get(mia, "/boards")
	m, _ := s.st.MemberByHandle(context.Background(), "mia")
	_, detach := s.srv.attach(m)
	detach()
	if on := s.hub.Online(); len(on) != 1 {
		t.Fatalf("online right after the tab closed = %v, want her still here", on)
	}
	_, detach = s.srv.attach(m)
	defer detach()
	s.srv.mu.Lock()
	lingering := s.srv.present[m.ID].leave != nil
	s.srv.mu.Unlock()
	if lingering {
		t.Error("the leave timer is still running after she came back")
	}
	if on := s.hub.Online(); len(on) != 1 {
		t.Errorf("online = %v, want one entry for her", on)
	}
}
