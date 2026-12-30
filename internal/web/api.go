package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"charm.land/log/v2"

	"github.com/forgeutah/forge-bbs/internal/forum"
	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// The JSON API is the same BBS for a client that draws its own screens: the
// mobile apps under mobile/. It lives under /api/v1 behind the same sign-in
// as the pages, so a member there is the member everywhere else.
//
// It says what the pages say. Reading order, notification grouping, the
// short wordings and how a body splits into text, code, links and mentions
// all come from internal/forum, already worked out, so a client has nothing
// to decide. The shapes are in api_wire.go, and mobile/core/src/models.rs
// reads them: change the two together.
//
// A thread here is what the screens call a post, and a post is one message
// in it, as in the store.

// apiRoutes adds the API to the routes behind sign-in.
func (s *Server) apiRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/me", s.apiMe)
	mux.HandleFunc("PUT /api/v1/profile", s.apiSaveProfile)
	mux.HandleFunc("GET /api/v1/feed", s.apiFeed)
	mux.HandleFunc("GET /api/v1/notifications", s.apiNotifications)
	mux.HandleFunc("POST /api/v1/read", s.apiMarkRead)
	mux.HandleFunc("GET /api/v1/boards", s.apiBoards)
	mux.HandleFunc("GET /api/v1/boards/{slug}", s.apiBoard)
	mux.HandleFunc("POST /api/v1/boards/{slug}/join", s.apiJoin)
	mux.HandleFunc("POST /api/v1/boards/{slug}/threads", s.apiCreateThread)
	mux.HandleFunc("GET /api/v1/threads/{id}", s.apiThread)
	mux.HandleFunc("POST /api/v1/threads/{id}/replies", s.apiReply)
	mux.HandleFunc("POST /api/v1/threads/{id}/helpful", s.apiHelpful)
	mux.HandleFunc("POST /api/v1/threads/{id}/delete", s.apiDelete)
	mux.HandleFunc("GET /api/v1/chat", s.apiRooms)
	mux.HandleFunc("GET /api/v1/chat/{room}", s.apiChat)
	mux.HandleFunc("POST /api/v1/chat/{room}", s.apiSay)
	mux.HandleFunc("POST /api/v1/chat/{room}/draft", s.apiChatDraft)
	mux.HandleFunc("GET /api/v1/people", s.apiPeople)
	mux.HandleFunc("GET /api/v1/people/{handle}", s.apiPerson)
	mux.HandleFunc("GET /api/v1/handles", s.handles)
	mux.HandleFunc("GET /api/v1/events", s.events)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		apiError(w, http.StatusNotFound, "not_found", "There is nothing at that address.")
	})
}

// ----------------------------------------------------------------- helpers

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Error("api: write", "error", err)
	}
}

// apiError is how every refusal reads. code is for the client to branch on:
// bad_request, not_found, invalid or internal. message is for the member.
func apiError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, wireError{Error: code, Message: message})
}

func (s *Server) apiFail(w http.ResponseWriter, r *http.Request, err error) {
	log.Error("api: request failed", "path", r.URL.Path, "error", err)
	apiError(w, http.StatusInternalServerError, "internal", "Something broke on our side. Try again in a moment.")
}

func apiNotFound(w http.ResponseWriter, message string) {
	apiError(w, http.StatusNotFound, "not_found", message)
}

func apiInvalid(w http.ResponseWriter, message string) {
	apiError(w, http.StatusUnprocessableEntity, "invalid", message)
}

// readJSON reads a request's JSON body into v. It answers the request
// itself when the body is not JSON, and reports whether to carry on. The
// content type is insisted on: a page on another site can make a browser
// send a form or plain text with the member's cookie, but not this.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || ct != "application/json" {
		apiError(w, http.StatusUnsupportedMediaType, "bad_request", "Send JSON, as application/json.")
		return false
	}
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		apiError(w, http.StatusBadRequest, "bad_request", "That is not JSON this address understands.")
		return false
	}
	return true
}

// sentence makes one of the store's lower-case refusals read as a sentence.
func sentence(err error) string {
	msg := err.Error()
	if msg == "" {
		return ""
	}
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}

// apiBoardBySlug finds the board an address names, answering 404 itself.
func (s *Server) apiBoardBySlug(w http.ResponseWriter, r *http.Request) (*store.Board, []*store.Board, bool) {
	boards, err := s.st.Boards(r.Context(), me(r).ID)
	if err != nil {
		s.apiFail(w, r, err)
		return nil, nil, false
	}
	b := findBoard(boards, r.PathValue("slug"))
	if b == nil {
		apiNotFound(w, "There is no board called "+r.PathValue("slug")+".")
		return nil, nil, false
	}
	return b, boards, true
}

// apiThreadByID finds the thread an address names, answering 404 itself.
func (s *Server) apiThreadByID(w http.ResponseWriter, r *http.Request) (*store.Thread, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		apiNotFound(w, "There is no post at that address.")
		return nil, false
	}
	t, err := s.st.Thread(r.Context(), me(r).ID, id)
	if errors.Is(err, sql.ErrNoRows) {
		apiNotFound(w, "There is no post at that address.")
		return nil, false
	}
	if err != nil {
		s.apiFail(w, r, err)
		return nil, false
	}
	return t, true
}

// apiRoom finds one of the member's chat rooms, answering 404 itself.
func (s *Server) apiRoom(w http.ResponseWriter, r *http.Request) (room, bool) {
	boards, err := s.st.Boards(r.Context(), me(r).ID)
	if err != nil {
		s.apiFail(w, r, err)
		return room{}, false
	}
	name := r.PathValue("room")
	rm, ok := s.room(boards, name)
	if !ok {
		if findBoard(boards, name) != nil {
			apiNotFound(w, "Rooms come with boards. Join "+name+" and its room opens.")
		} else {
			apiNotFound(w, "There is no room by that name.")
		}
		return room{}, false
	}
	return rm, true
}

func (s *Server) isOnline(handle string) bool {
	for _, h := range s.hub.Online() {
		if h == handle {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------- me

// apiMe is what a client loads first and after anything changes: who the
// member is, and the counts every screen shows.
func (s *Server) apiMe(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	boards, err := s.st.Boards(r.Context(), m.ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	notices, err := s.st.Notices(r.Context(), m)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	_, unseen := forum.GroupNotices(notices)
	out := wireHome{
		Member:     toMember(m, true),
		Onboarded:  m.Onboarded,
		NoteUnread: unseen,
		Online:     len(s.hub.Online()),
		Rooms:      toRooms(rooms(boards)),
	}
	for _, b := range boards {
		if b.Joined {
			out.FeedUnread += b.Unread
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiSaveProfile(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	var in wireProfile
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Helps) > 120 || len(in.Learning) > 120 {
		apiInvalid(w, "Keep each list of skills to 120 characters.")
		return
	}
	// The login animation is the terminal's. This leaves the member's
	// choice about it alone.
	err := s.st.SaveProfile(r.Context(), m.ID, store.Profile{
		Handle: in.Handle, Helps: in.Helps, Learning: in.Learning,
		OpenMentor: in.OpenMentor, OpenPair: in.OpenPair, OpenTalk: in.OpenTalk,
		IntroOff: m.IntroOff,
	})
	switch {
	case errors.Is(err, store.ErrBadHandle), errors.Is(err, store.ErrHandleTaken):
		apiInvalid(w, sentence(err))
		return
	case err != nil:
		s.apiFail(w, r, err)
		return
	}
	saved, err := s.st.Member(r.Context(), m.ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	s.hub.Rename(saved.ID, saved.Handle)
	s.hub.Publish(hub.Event{Kind: hub.Profile, MemberID: saved.ID})
	writeJSON(w, http.StatusOK, toMember(saved, true))
}

// ------------------------------------------------------------------- lists

func (s *Server) apiFeed(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.Feed(r.Context(), me(r).ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, wireThreads{Threads: toThreads(list)})
}

func (s *Server) apiNotifications(w http.ResponseWriter, r *http.Request) {
	notices, err := s.st.Notices(r.Context(), me(r))
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	rows, unseen := forum.GroupNotices(notices)
	out := wireNotifications{Unread: unseen, Rows: []wireNote{}}
	for _, n := range rows {
		out.Rows = append(out.Rows, wireNote{
			ThreadID: n.ThreadID, PostID: n.Post, Title: n.Title, Board: n.BoardSlug,
			Summary: n.Summary(), Unread: n.Unread, At: n.At.Unix(),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiBoards(w http.ResponseWriter, r *http.Request) {
	boards, err := s.st.Boards(r.Context(), me(r).ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, wireBoards{Boards: toBoards(boards)})
}

func (s *Server) apiBoard(w http.ResponseWriter, r *http.Request) {
	b, _, ok := s.apiBoardBySlug(w, r)
	if !ok {
		return
	}
	list, err := s.st.Threads(r.Context(), me(r).ID, b.ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, wireBoardPage{Board: toBoard(b), Threads: toThreads(list)})
}

func (s *Server) apiJoin(w http.ResponseWriter, r *http.Request) {
	b, _, ok := s.apiBoardBySlug(w, r)
	if !ok {
		return
	}
	var in struct {
		Joined bool `json:"joined"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.st.SetJoined(r.Context(), b.ID, me(r).ID, in.Joined); err != nil {
		s.apiFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiMarkRead marks a list read: the feed, notifications, one board or all.
func (s *Server) apiMarkRead(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Scope string `json:"scope"`
		Board string `json:"board"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	m := me(r)
	ctx := r.Context()
	var err error
	switch in.Scope {
	case "feed":
		var list []*store.Thread
		if list, err = s.st.Feed(ctx, m.ID); err == nil {
			for _, t := range list {
				if t.Unread && err == nil {
					err = s.st.MarkRead(ctx, t.ID, m.ID)
				}
			}
		}
	case "notifications":
		var notices []*store.Notice
		if notices, err = s.st.Notices(ctx, m); err == nil {
			done := map[int64]bool{}
			for _, n := range notices {
				if n.Unread && !done[n.ThreadID] && err == nil {
					done[n.ThreadID] = true
					err = s.st.MarkRead(ctx, n.ThreadID, m.ID)
				}
			}
		}
	case "board":
		var boards []*store.Board
		if boards, err = s.st.Boards(ctx, m.ID); err == nil {
			b := findBoard(boards, in.Board)
			if b == nil {
				apiNotFound(w, "There is no board by that name.")
				return
			}
			err = s.st.MarkBoardRead(ctx, b.ID, m.ID)
		}
	case "all":
		err = s.st.MarkBoardRead(ctx, 0, m.ID)
	default:
		apiError(w, http.StatusBadRequest, "bad_request", "The scope is feed, notifications, board or all.")
		return
	}
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ----------------------------------------------------------------- threads

// apiThread is one thread in reading order, and counts it as read: asking
// for it is reading it.
func (s *Server) apiThread(w http.ResponseWriter, r *http.Request) {
	t, ok := s.apiThreadByID(w, r)
	if !ok {
		return
	}
	m := me(r)
	ctx := r.Context()
	if err := s.st.MarkRead(ctx, t.ID, m.ID); err != nil {
		s.apiFail(w, r, err)
		return
	}
	t.Unread = false
	raw, err := s.st.Posts(ctx, m.ID, t.ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	posts, depth := forum.Tree(raw)
	previews := s.cfg.Previews.ForPosts(ctx, posts)
	out := wireThreadPage{
		Thread: toThread(t),
		Posts:  []wirePost{},
		People: []wirePerson{},
	}
	seen := map[string]bool{}
	for i, p := range posts {
		out.Posts = append(out.Posts, wirePost{
			ID: p.ID, ParentID: p.ParentID, Author: p.AuthorHandle, AuthorHelps: p.AuthorHelps,
			Body: p.Body, Blocks: append([]forum.Block{}, forum.Body(p.Body)...), Previews: toPreviews(previews[p.ID]),
			Helpful: p.Helpful, MarkedByMe: p.MarkedByMe,
			Depth: depth[i], Opening: i == 0, Mine: p.AuthorID == m.ID && !p.Deleted,
			Deleted: p.Deleted, CanDelete: m.CanDelete(p),
			CreatedAt: p.CreatedAt.Unix(),
		})
		if !p.Deleted && !seen[p.AuthorHandle] {
			seen[p.AuthorHandle] = true
			out.People = append(out.People, wirePerson{Handle: p.AuthorHandle, Helps: p.AuthorHelps})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiCreateThread(w http.ResponseWriter, r *http.Request) {
	b, _, ok := s.apiBoardBySlug(w, r)
	if !ok {
		return
	}
	var in struct {
		Title string `json:"title"`
		Kind  string `json:"kind"`
		Body  string `json:"body"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len([]rune(strings.TrimSpace(in.Title))) > 120 {
		apiInvalid(w, "Keep the title to 120 characters.")
		return
	}
	m := me(r)
	id, err := s.st.CreateThread(r.Context(), b.ID, m.ID, in.Title, in.Kind, in.Body)
	switch {
	case errors.Is(err, store.ErrEmpty):
		apiInvalid(w, "A post needs a title and something to say.")
		return
	case err != nil:
		s.apiFail(w, r, err)
		return
	}
	s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: b.ID, ThreadID: id, MemberID: m.ID})
	writeJSON(w, http.StatusCreated, wireCreated{ID: id})
}

func (s *Server) apiReply(w http.ResponseWriter, r *http.Request) {
	t, ok := s.apiThreadByID(w, r)
	if !ok {
		return
	}
	var in struct {
		// Parent is the reply being answered, or 0 for the thread itself.
		Parent int64  `json:"parent"`
		Body   string `json:"body"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	m := me(r)
	id, err := s.st.Reply(r.Context(), t.ID, in.Parent, m.ID, in.Body)
	switch {
	case errors.Is(err, store.ErrEmpty):
		apiInvalid(w, "Write something first.")
		return
	case errors.Is(err, store.ErrBadParent):
		apiInvalid(w, "The reply you were answering is not in this post any more.")
		return
	case err != nil:
		s.apiFail(w, r, err)
		return
	}
	s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: t.BoardID, ThreadID: t.ID, MemberID: m.ID})
	writeJSON(w, http.StatusCreated, wireCreated{ID: id})
}

func (s *Server) apiHelpful(w http.ResponseWriter, r *http.Request) {
	s.apiOnPost(w, r, func(t *store.Thread, postID int64, m *store.Member) error {
		return s.st.ToggleHelpful(r.Context(), postID, m.ID)
	})
}

// apiDelete (POST /api/v1/threads/{id}/delete, body {"post": id}) deletes a
// post or reply the member wrote, or any if they moderate. Deleting the
// opening post deletes the thread; the answer says which happened.
func (s *Server) apiDelete(w http.ResponseWriter, r *http.Request) {
	t, ok := s.apiThreadByID(w, r)
	if !ok {
		return
	}
	var in struct {
		Post int64 `json:"post"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	m := me(r)
	// The post has to be in the thread the address names, and that is
	// settled before anything is deleted.
	posts, err := s.st.Posts(r.Context(), m.ID, t.ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	found := false
	for _, p := range posts {
		found = found || (p.ID == in.Post && !p.Deleted)
	}
	if !found {
		apiNotFound(w, "That is not in this post. It may have been deleted already.")
		return
	}
	_, whole, err := s.st.DeletePost(r.Context(), in.Post, m)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		apiNotFound(w, "That is not in this post. It may have been deleted already.")
		return
	case errors.Is(err, store.ErrNotYours):
		apiInvalid(w, sentence(err))
		return
	case err != nil:
		s.apiFail(w, r, err)
		return
	}
	s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: t.BoardID, ThreadID: t.ID, MemberID: m.ID})
	writeJSON(w, http.StatusOK, map[string]bool{"thread_deleted": whole})
}

// apiOnPost runs an action on one reply of a thread. The reply has to be in
// the thread the address names. What the store refuses (your own post, not
// your thread) comes back as the reason.
func (s *Server) apiOnPost(w http.ResponseWriter, r *http.Request, do func(t *store.Thread, postID int64, m *store.Member) error) {
	t, ok := s.apiThreadByID(w, r)
	if !ok {
		return
	}
	var in struct {
		Post int64 `json:"post"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	m := me(r)
	posts, err := s.st.Posts(r.Context(), m.ID, t.ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	found := false
	for _, p := range posts {
		found = found || (p.ID == in.Post && !p.Deleted)
	}
	if !found {
		apiNotFound(w, "That reply is not in this post.")
		return
	}
	if err := do(t, in.Post, m); err != nil {
		apiInvalid(w, sentence(err))
		return
	}
	s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: t.BoardID, ThreadID: t.ID, MemberID: m.ID})
	w.WriteHeader(http.StatusNoContent)
}

// -------------------------------------------------------------------- chat

func (s *Server) apiRooms(w http.ResponseWriter, r *http.Request) {
	boards, err := s.st.Boards(r.Context(), me(r).ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, wireRooms{Rooms: toRooms(rooms(boards)), Online: s.online()})
}

// online is who is here, never null.
func (s *Server) online() []string {
	return append([]string{}, s.hub.Online()...)
}

// apiChat is a room's messages, oldest first. With after=<id> it is only
// the ones newer than that, which is how a client catches up on an event.
func (s *Server) apiChat(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.apiRoom(w, r)
	if !ok {
		return
	}
	msgs, err := s.st.Chat(r.Context(), rm.Key, chatShown)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	out := wireChat{Room: toRoom(rm), Messages: []wireMessage{}, Online: s.online()}
	for _, msg := range msgs {
		if msg.ID > after {
			out.Messages = append(out.Messages, toMessage(msg, me(r).ID))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiSay(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.apiRoom(w, r)
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	m := me(r)
	msg, err := s.st.Say(r.Context(), rm.Key, m.ID, in.Body)
	switch {
	case errors.Is(err, store.ErrEmpty):
		apiInvalid(w, "Write something first.")
		return
	case err != nil:
		s.apiFail(w, r, err)
		return
	}
	s.hub.Publish(hub.Event{Kind: hub.Chat, Room: rm.Key, MemberID: m.ID})
	writeJSON(w, http.StatusCreated, toMessage(msg, m.ID))
}

// apiChatDraft turns picked chat messages into the start of a post, for
// "make this a post". Nothing is saved: the client shows it to be edited.
func (s *Server) apiChatDraft(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.apiRoom(w, r)
	if !ok {
		return
	}
	var in struct {
		Messages []int64 `json:"messages"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	msgs, err := s.st.Chat(r.Context(), rm.Key, chatShown)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	want := map[int64]bool{}
	for _, id := range in.Messages {
		want[id] = true
	}
	var picked []*store.ChatMessage
	for _, msg := range msgs {
		if want[msg.ID] {
			picked = append(picked, msg)
		}
	}
	if len(picked) == 0 {
		apiInvalid(w, "Pick the messages to make a post from.")
		return
	}
	title, body := forum.ChatDraft(rm.Label, picked)
	writeJSON(w, http.StatusOK, wireDraft{Board: rm.Board, Title: title, Body: body})
}

// ------------------------------------------------------------------ people

func (s *Server) apiPeople(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 40 {
		q = q[:40]
	}
	list, err := s.st.Members(r.Context(), q)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	out := wirePeople{Query: q, People: []wireMember{}, Learning: []string{}}
	online := map[string]bool{}
	for _, h := range s.hub.Online() {
		online[h] = true
	}
	for _, p := range list {
		out.People = append(out.People, toMember(p, online[p.Handle]))
	}
	if q == "" {
		out.Learning = append(out.Learning, forum.Tags(m.Learning)...)
		out.Helpers, out.Mentors = forum.Helpers(m, list)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiPerson(w http.ResponseWriter, r *http.Request) {
	handle := r.PathValue("handle")
	p, err := s.st.MemberByHandle(r.Context(), handle)
	if errors.Is(err, sql.ErrNoRows) {
		apiNotFound(w, "Nobody here goes by @"+handle+".")
		return
	}
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	stats, err := s.st.Stats(r.Context(), p.ID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, wirePersonPage{
		Member: toMember(p, s.isOnline(p.Handle)),
		Stats: wireStats{
			Threads: stats.Threads, Posts: stats.Posts, Helpful: stats.Helpful,
			Boards: append([]string{}, stats.Boards...),
		},
		IsMe: p.ID == me(r).ID,
	})
}
