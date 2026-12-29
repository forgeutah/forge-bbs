package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// api sends a JSON request as a member and decodes the answer into out,
// when there is one to decode. It returns the status.
func (s *site) api(who person, method, target string, in, out any) int {
	s.t.Helper()
	r := request(method, target, who, nil, map[string]string{"Sec-Fetch-Site": ""})
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			s.t.Fatalf("marshal: %v", err)
		}
		r = httptest.NewRequest(method, target, bytes.NewReader(raw))
		r.Header = request(method, target, who, nil, map[string]string{"Sec-Fetch-Site": ""}).Header
		r.Host = "forge-bbs:8080"
		r.Header.Set("Content-Type", "application/json")
	}
	w := s.do(r)
	if out != nil && w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			s.t.Fatalf("%s %s: answer is not JSON: %v; body: %s", method, target, err, w.Body.String())
		}
	}
	return w.Code
}

func TestAPINeedsTheProxyContract(t *testing.T) {
	s := newSite(t)
	r := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	if w := s.do(r); w.Code != http.StatusUnauthorized {
		t.Fatalf("no headers: status = %d, want 401", w.Code)
	}
}

func TestAPIPostReplyNotifyAndHelpful(t *testing.T) {
	s := newSite(t)

	var home wireHome
	if code := s.api(mia, "GET", "/api/v1/me", nil, &home); code != 200 {
		t.Fatalf("me = %d", code)
	}
	if home.Member.Handle != "mia" || home.Onboarded || len(home.Rooms) != 2 {
		t.Fatalf("home = %+v, want mia, not onboarded, lobby and general", home)
	}

	var made wireCreated
	code := s.api(mia, "POST", "/api/v1/boards/general/threads",
		map[string]string{"title": "How do I vendor a module?", "kind": "question", "body": "see https://go.dev/ref/mod.\n```\ngo mod vendor\n```"}, &made)
	if code != http.StatusCreated || made.ID == 0 {
		t.Fatalf("create thread = %d, id %d", code, made.ID)
	}
	path := "/api/v1/threads/" + itoa(made.ID)

	var reply wireCreated
	if code := s.api(sam, "POST", path+"/replies", map[string]any{"body": "@mia like this"}, &reply); code != http.StatusCreated {
		t.Fatalf("reply = %d", code)
	}
	// Mia is told about Sam's reply, once, and the feed shows the thread.
	var notes wireNotifications
	s.api(mia, "GET", "/api/v1/notifications", nil, &notes)
	if notes.Unread != 1 || len(notes.Rows) != 1 || notes.Rows[0].PostID != reply.ID || !strings.Contains(notes.Rows[0].Summary, "@sam") {
		t.Fatalf("notifications = %+v", notes)
	}

	var nested wireCreated
	if code := s.api(mia, "POST", path+"/replies", map[string]any{"parent": reply.ID, "body": "thanks"}, &nested); code != http.StatusCreated {
		t.Fatalf("nested reply = %d", code)
	}
	var feed wireThreads
	s.api(sam, "GET", "/api/v1/feed", nil, &feed)
	if len(feed.Threads) != 1 || feed.Threads[0].Mark != "new" || feed.Threads[0].Replies != 2 {
		t.Fatalf("sam's feed = %+v", feed)
	}

	// Reading order, depth, and the body read into blocks.
	var page wireThreadPage
	if code := s.api(mia, "GET", path, nil, &page); code != 200 {
		t.Fatalf("thread = %d", code)
	}
	if len(page.Posts) != 3 {
		t.Fatalf("thread page = %+v", page)
	}
	for i, want := range []int{0, 1, 2} {
		if page.Posts[i].Depth != want {
			t.Errorf("post %d depth = %d, want %d", i, page.Posts[i].Depth, want)
		}
	}
	open := page.Posts[0]
	if !open.Opening || !open.Mine || len(open.Blocks) != 2 || !open.Blocks[1].Code || open.Blocks[1].Text != "go mod vendor" {
		t.Fatalf("opening post = %+v", open)
	}
	if sp := open.Blocks[0].Spans; len(sp) != 3 || sp[1].Kind != "link" || sp[1].Target != "https://go.dev/ref/mod" || sp[2].Text != "." {
		t.Fatalf("opening spans = %+v", sp)
	}
	if sp := page.Posts[1].Blocks[0].Spans; sp[0].Kind != "mention" || sp[0].Target != "mia" {
		t.Fatalf("reply spans = %+v", sp)
	}
	// Opening it read it.
	s.api(sam, "GET", path, nil, nil)
	s.api(sam, "GET", "/api/v1/feed", nil, &feed)
	if feed.Threads[0].Unread || feed.Threads[0].Mark != "question" {
		t.Errorf("after reading, sam's feed still says %+v", feed.Threads[0])
	}

	// There is no accepting an answer. The fields an older app reads are
	// still sent, and always say no.
	var gone wireError
	if code := s.api(mia, "POST", path+"/answer", map[string]any{"post": reply.ID}, &gone); code != http.StatusNotFound {
		t.Fatalf("accepting = %d, want 404", code)
	}
	if code := s.api(mia, "POST", path+"/helpful", map[string]any{"post": reply.ID}, nil); code != http.StatusNoContent {
		t.Fatalf("helpful = %d", code)
	}
	s.api(mia, "GET", path, nil, &page)
	if page.Thread.Answered || page.CanAccept || page.Posts[1].Answer || page.Posts[1].Helpful != 1 || !page.Posts[1].MarkedByMe {
		t.Fatalf("after marking helpful: %+v / %+v", page.Thread, page.Posts[1])
	}
	if raw := s.get(mia, path).Body.String(); !strings.Contains(raw, `"answered":false`) || !strings.Contains(raw, `"can_accept":false`) || !strings.Contains(raw, `"answer":false`) {
		t.Errorf("the fields older apps read are missing: %s", raw)
	}

	// A reply from another thread is not this thread's to act on.
	var other wireCreated
	s.api(sam, "POST", "/api/v1/boards/general/threads", map[string]string{"title": "Other", "body": "x"}, &other)
	if code := s.api(mia, "POST", "/api/v1/threads/"+itoa(other.ID)+"/helpful", map[string]any{"post": reply.ID}, nil); code != http.StatusNotFound {
		t.Errorf("helpful across threads = %d, want 404", code)
	}
}

func TestAPIRefusals(t *testing.T) {
	s := newSite(t)
	var e wireError
	if code := s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]string{"title": " ", "body": ""}, &e); code != http.StatusUnprocessableEntity || e.Error != "invalid" {
		t.Errorf("empty thread = %d %+v", code, e)
	}
	if code := s.api(mia, "GET", "/api/v1/boards/nope", nil, &e); code != http.StatusNotFound || e.Error != "not_found" {
		t.Errorf("unknown board = %d %+v", code, e)
	}
	if code := s.api(mia, "GET", "/api/v1/threads/999", nil, &e); code != http.StatusNotFound {
		t.Errorf("unknown thread = %d", code)
	}
	if code := s.api(mia, "GET", "/api/v1/nothing", nil, &e); code != http.StatusNotFound || e.Error != "not_found" {
		t.Errorf("unknown address = %d %+v", code, e)
	}
	if code := s.api(mia, "POST", "/api/v1/read", map[string]string{"scope": "everything"}, &e); code != http.StatusBadRequest {
		t.Errorf("unknown scope = %d", code)
	}

	// A form, which another site could make a browser send, is not taken.
	r := request(http.MethodPost, "/api/v1/chat/lobby", mia, map[string][]string{"body": {"hi"}}, nil)
	if w := s.do(r); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("form post to the API = %d, want 415", w.Code)
	}
	// And a cross-site JSON post is refused before it is read.
	r = request(http.MethodPost, "/api/v1/chat/lobby", mia, nil, map[string]string{"Sec-Fetch-Site": "cross-site"})
	r.Header.Set("Content-Type", "application/json")
	if w := s.do(r); w.Code != http.StatusForbidden {
		t.Errorf("cross-site post to the API = %d, want 403", w.Code)
	}
}

func TestAPIBoardsChatAndDraft(t *testing.T) {
	s := newSite(t)
	var e wireError
	if code := s.api(mia, "GET", "/api/v1/chat/go", nil, &e); code != http.StatusNotFound || !strings.Contains(e.Message, "Join go") {
		t.Fatalf("room of a board not joined = %d %+v", code, e)
	}
	if code := s.api(mia, "POST", "/api/v1/boards/go/join", map[string]bool{"joined": true}, nil); code != http.StatusNoContent {
		t.Fatalf("join = %d", code)
	}
	var list wireBoards
	s.api(mia, "GET", "/api/v1/boards", nil, &list)
	joined := 0
	for _, b := range list.Boards {
		if b.Joined {
			joined++
		}
	}
	if joined != 2 {
		t.Fatalf("joined %d boards, want general and go", joined)
	}

	var first, second wireMessage
	if code := s.api(mia, "POST", "/api/v1/chat/go", map[string]string{"body": "anyone tried the new iterators?"}, &first); code != http.StatusCreated || !first.Mine {
		t.Fatalf("say = %d %+v", code, first)
	}
	s.api(mia, "POST", "/api/v1/chat/go", map[string]string{"body": "see @sam"}, &second)

	var room wireChat
	s.api(mia, "GET", "/api/v1/chat/go", nil, &room)
	if room.Room.Key != "board:go" || len(room.Messages) != 2 || room.Messages[1].Spans[1].Kind != "mention" {
		t.Fatalf("room = %+v", room)
	}
	s.api(mia, "GET", "/api/v1/chat/go?after="+itoa(first.ID), nil, &room)
	if len(room.Messages) != 1 || room.Messages[0].ID != second.ID {
		t.Fatalf("after=%d gave %+v", first.ID, room.Messages)
	}

	var draft wireDraft
	if code := s.api(mia, "POST", "/api/v1/chat/go/draft", map[string][]int64{"messages": {first.ID}}, &draft); code != 200 {
		t.Fatalf("draft = %d", code)
	}
	if draft.Board != "go" || draft.Title != "anyone tried the new iterators?" || !strings.Contains(draft.Body, "@mia: anyone") {
		t.Fatalf("draft = %+v", draft)
	}
}

func TestAPIProfileAndPeople(t *testing.T) {
	s := newSite(t)
	s.api(sam, "GET", "/api/v1/me", nil, nil)

	var saved wireMember
	code := s.api(mia, "PUT", "/api/v1/profile", wireProfile{Handle: "Mia.K", Helps: "Go, SQLite", Learning: "rust", OpenMentor: true}, &saved)
	if code != 200 || saved.Handle != "mia.k" || len(saved.Helps) != 2 || saved.OpenTo != "mentor" {
		t.Fatalf("save profile = %d %+v", code, saved)
	}
	var home wireHome
	s.api(mia, "GET", "/api/v1/me", nil, &home)
	if !home.Onboarded {
		t.Error("saving the profile did not onboard")
	}
	var e wireError
	if code := s.api(sam, "PUT", "/api/v1/profile", wireProfile{Handle: "mia.k"}, &e); code != http.StatusUnprocessableEntity || e.Message != "That handle is taken." {
		t.Fatalf("taken handle = %d %+v", code, e)
	}

	var people wirePeople
	s.api(sam, "GET", "/api/v1/people?q=sqlite", nil, &people)
	if len(people.People) != 1 || people.People[0].Handle != "mia.k" {
		t.Fatalf("people?q=sqlite = %+v", people.People)
	}
	var who wirePersonPage
	if code := s.api(sam, "GET", "/api/v1/people/mia.k", nil, &who); code != 200 || who.IsMe || who.Stats.Boards[0] != "general" {
		t.Fatalf("person = %d %+v", code, who)
	}
	if code := s.api(sam, "GET", "/api/v1/people/nobody", nil, &e); code != http.StatusNotFound {
		t.Errorf("unknown person = %d", code)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
