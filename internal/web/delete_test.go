package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// boss is a member forge-proxy calls an admin.
var boss = person{"43", "Boss"}

func asAdmin(method, target string, form url.Values) *http.Request {
	return request(method, target, boss, form, map[string]string{headerRoles: "admin"})
}

func TestDeleteOnTheWeb(t *testing.T) {
	s := newSite(t)
	var made, reply, under wireCreated
	s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Mia's post", "body": "the opening"}, &made)
	path := "/t/" + itoa(made.ID)
	s.api(sam, "POST", "/api/v1/threads/"+itoa(made.ID)+"/replies", map[string]any{"body": "sam's reply"}, &reply)
	s.api(mia, "POST", "/api/v1/threads/"+itoa(made.ID)+"/replies", map[string]any{"parent": reply.ID, "body": "mia under sam"}, &under)

	// Each sees a delete link on what is theirs, and only there.
	samPage := s.get(sam, path).Body.String()
	if n := strings.Count(samPage, `class="danger"`); n != 1 || !strings.Contains(samPage, `href="`+path+`/delete?post=`+itoa(reply.ID)+`"`) {
		t.Fatalf("sam is offered %d deletes, want one, on his reply", n)
	}
	if n := strings.Count(s.get(mia, path).Body.String(), `class="danger"`); n != 2 {
		t.Fatalf("mia is offered %d deletes, want her post and her reply", n)
	}

	// The link asks first, and says what goes.
	ask := s.get(sam, path+"/delete?post="+itoa(reply.ID))
	wantBody(t, ask, http.StatusOK, "Delete this reply?", "sam&#39;s reply", "Replies under it stay", `action="`+path+`/delete"`)
	wantBody(t, s.get(mia, path+"/delete?post=1"), http.StatusOK, "Delete this post?", "The post and its <strong>2 replies</strong> will be gone")

	// Not yours: no page, and no deleting.
	if w := s.get(sam, path+"/delete?post=1"); w.Code != http.StatusForbidden {
		t.Errorf("sam asking to delete mia's post = %d, want 403", w.Code)
	}
	if w := s.do(request(http.MethodPost, path+"/delete", sam, url.Values{"post": {"1"}}, nil)); w.Code != http.StatusForbidden {
		t.Errorf("sam deleting mia's post = %d, want 403", w.Code)
	}
	if w := s.get(mia, path); w.Code != http.StatusOK {
		t.Fatal("mia's post is gone")
	}
	// A reply from another post is not this post's to delete.
	var other wireCreated
	s.api(sam, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Sam's own", "body": "x"}, &other)
	if w := s.do(request(http.MethodPost, "/t/"+itoa(other.ID)+"/delete", sam, url.Values{"post": {itoa(reply.ID)}}, nil)); w.Code != http.StatusNotFound {
		t.Errorf("deleting through another post's address = %d, want 404", w.Code)
	}

	// Sam deletes his reply. Mia's reply under it stays, under a place
	// marked deleted, and nothing of sam's is left on the page.
	if to := s.post(sam, path+"/delete", url.Values{"post": {itoa(reply.ID)}}); to != path {
		t.Errorf("after deleting a reply, sent to %q", to)
	}
	page := s.get(mia, path).Body.String()
	if strings.Contains(page, "sam&#39;s reply") || !strings.Contains(page, "[deleted]") || !strings.Contains(page, "mia under sam") {
		t.Fatalf("after sam deleted his reply:\n%s", page)
	}
	if strings.Contains(page, `href="/u/sam"`) {
		t.Error("the page still names who wrote the deleted reply")
	}
	wantBody(t, s.get(mia, "/b/general"), http.StatusOK, "@mia · 1 reply")
	// What is left of it cannot be deleted, marked or answered.
	if w := s.get(sam, path+"/delete?post="+itoa(reply.ID)); w.Code != http.StatusNotFound {
		t.Errorf("asking to delete it again = %d, want 404", w.Code)
	}
	if w := s.do(request(http.MethodPost, path+"/helpful", mia, url.Values{"post": {itoa(reply.ID)}}, nil)); w.Code != http.StatusNotFound {
		t.Errorf("marking a deleted reply helpful = %d, want 404", w.Code)
	}

	// Mia deletes her post: back to the board, and it is gone everywhere.
	if to := s.post(mia, path+"/delete", url.Values{"post": {"1"}}); to != "/b/general" {
		t.Errorf("after deleting a post, sent to %q", to)
	}
	if w := s.get(sam, path); w.Code != http.StatusNotFound {
		t.Errorf("a deleted post's page = %d, want 404", w.Code)
	}
	if body := s.get(sam, "/b/general").Body.String(); strings.Contains(body, "Mia&#39;s post") || !strings.Contains(body, "Sam&#39;s own") {
		t.Errorf("the board after the delete:\n%s", body)
	}
}

func TestModeratorsOnTheWeb(t *testing.T) {
	s := newSite(t)
	ctx := context.Background()
	s.get(sam, "/boards")
	s.do(asAdmin("GET", "/boards", nil))
	var made wireCreated
	s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Buy my thing", "body": "spam"}, &made)
	path := "/t/" + itoa(made.ID)

	// Sam's page of himself offers nothing; nor can he post to the address.
	if body := s.get(sam, "/u/sam").Body.String(); strings.Contains(body, "/moderator") {
		t.Error("making moderators is offered to someone who is not an admin")
	}
	if w := s.do(request(http.MethodPost, "/u/sam/moderator", sam, url.Values{"on": {"1"}}, nil)); w.Code != http.StatusForbidden {
		t.Errorf("sam making himself a moderator = %d, want 403", w.Code)
	}
	if strings.Contains(s.get(sam, path).Body.String(), `class="danger"`) {
		t.Fatal("sam is offered delete on mia's post")
	}

	// The admin makes sam one, from sam's page.
	wantBody(t, s.do(asAdmin("GET", "/u/sam", nil)), http.StatusOK, `action="/u/sam/moderator"`, "make a moderator")
	if w := s.do(asAdmin("POST", "/u/sam/moderator", url.Values{"on": {"1"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("making sam a moderator = %d", w.Code)
	}
	if m, _ := s.st.MemberByHandle(ctx, "sam"); !m.Moderator {
		t.Fatal("sam is not a moderator")
	}
	wantBody(t, s.get(mia, "/u/sam"), http.StatusOK, "◆ moderator")
	wantBody(t, s.do(asAdmin("GET", "/u/sam", nil)), http.StatusOK, "stop being a moderator")

	// Sam can delete mia's post now, and is told it is not his.
	wantBody(t, s.get(sam, path), http.StatusOK, `class="danger"`)
	wantBody(t, s.get(sam, path+"/delete?post=1"), http.StatusOK, "you are deleting it as a moderator")
	if to := s.post(sam, path+"/delete", url.Values{"post": {"1"}}); to != "/b/general" {
		t.Errorf("sent to %q", to)
	}
	if w := s.get(mia, path); w.Code != http.StatusNotFound {
		t.Errorf("the deleted post = %d, want 404", w.Code)
	}

	// Taken back, he cannot.
	s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Again", "body": "spam"}, &made)
	s.do(asAdmin("POST", "/u/sam/moderator", url.Values{"on": {"0"}}))
	if w := s.do(request(http.MethodPost, "/t/"+itoa(made.ID)+"/delete", sam, url.Values{"post": {"2"}}, nil)); w.Code != http.StatusForbidden {
		t.Errorf("sam deleting after losing it = %d, want 403", w.Code)
	}
	// The admin can, without being made a moderator.
	if w := s.do(asAdmin("POST", "/t/"+itoa(made.ID)+"/delete", url.Values{"post": {"2"}})); w.Code != http.StatusSeeOther {
		t.Errorf("an admin deleting = %d", w.Code)
	}
}

func TestDeleteThroughTheAPI(t *testing.T) {
	s := newSite(t)
	var made, reply, other wireCreated
	s.api(mia, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Mia's", "body": "the opening"}, &made)
	s.api(sam, "POST", "/api/v1/boards/general/threads", map[string]any{"title": "Sam's", "body": "x"}, &other)
	base := "/api/v1/threads/" + itoa(made.ID)
	s.api(sam, "POST", base+"/replies", map[string]any{"body": "sam's reply"}, &reply)
	s.api(mia, "POST", base+"/replies", map[string]any{"parent": reply.ID, "body": "under it"}, nil)

	var page wireThreadPage
	s.api(sam, "GET", base, nil, &page)
	if page.Posts[0].CanDelete || !page.Posts[1].CanDelete || page.Posts[2].CanDelete {
		t.Fatalf("sam's can_delete = %v %v %v, want only his reply", page.Posts[0].CanDelete, page.Posts[1].CanDelete, page.Posts[2].CanDelete)
	}
	var refused wireError
	if code := s.api(sam, "POST", base+"/delete", map[string]any{"post": made.ID}, &refused); code != http.StatusUnprocessableEntity {
		t.Fatalf("sam deleting mia's post = %d %+v", code, refused)
	}
	// Through the wrong thread's address: not found, and nothing deleted.
	if code := s.api(sam, "POST", "/api/v1/threads/"+itoa(other.ID)+"/delete", map[string]any{"post": reply.ID}, nil); code != http.StatusNotFound {
		t.Fatalf("deleting through another thread = %d, want 404", code)
	}
	if posts, _ := s.st.Posts(context.Background(), 1, made.ID); len(posts) != 3 || posts[1].Deleted {
		t.Fatal("a refused delete deleted something")
	}

	var done map[string]bool
	if code := s.api(sam, "POST", base+"/delete", map[string]any{"post": reply.ID}, &done); code != 200 || done["thread_deleted"] {
		t.Fatalf("sam deleting his reply = %d %v", code, done)
	}
	page = wireThreadPage{} // decoding into the old one would keep what this one leaves out
	s.api(mia, "GET", base, nil, &page)
	if raw := s.get(mia, base).Body.String(); strings.Contains(raw, "sam's reply") || strings.Contains(raw, `"author":"sam"`) {
		t.Fatalf("the deleted reply is still in what the API sends: %s", raw)
	}
	if len(page.Posts) != 3 || !page.Posts[1].Deleted || page.Posts[1].Author != "" || page.Posts[1].Body != "" || page.Posts[1].CanDelete || page.Posts[1].Mine {
		t.Fatalf("the place holder = %+v", page.Posts[1])
	}
	if len(page.People) != 1 || page.People[0].Handle != "mia" {
		t.Errorf("people in the post = %+v, want mia alone", page.People)
	}
	if code := s.api(mia, "POST", base+"/delete", map[string]any{"post": made.ID}, &done); code != 200 || !done["thread_deleted"] {
		t.Fatalf("mia deleting her post = %d %v", code, done)
	}
	if code := s.api(mia, "GET", base, nil, nil); code != http.StatusNotFound {
		t.Errorf("the deleted thread = %d, want 404", code)
	}
	var feed wireThreads
	s.api(mia, "GET", "/api/v1/feed", nil, &feed)
	if len(feed.Threads) != 1 || feed.Threads[0].ID != other.ID {
		t.Errorf("feed after the delete = %+v", feed.Threads)
	}
}
