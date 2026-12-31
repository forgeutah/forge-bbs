package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/forgeutah/forge-bbs/internal/forum"
	"github.com/forgeutah/forge-bbs/internal/hub"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// back sends the browser on after a form post. to must be one of our own
// paths; anything else goes home.
func back(w http.ResponseWriter, r *http.Request, to string) {
	if !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") || strings.ContainsAny(to, "\\\r\n") {
		to = "/"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func findBoard(boards []*store.Board, slug string) *store.Board {
	for _, b := range boards {
		if b.Slug == slug {
			return b
		}
	}
	return nil
}

// ------------------------------------------------------------------- lists

// row is one line of a list of posts.
type row struct {
	Href  string
	Mark  string // new, question, show or plain
	Title string
	Meta  string
	At    time.Time
	Bold  bool
	// Group starts a board's group in notifications; GroupNew is how many
	// of its notices are unread.
	Group    string
	GroupNew int
	// Body is what the post says and Previews what its links lead to, for
	// a list that shows each post whole: the feed and a board. Both are
	// empty in notifications, where a row is news about a post.
	Body     template.HTML
	Previews []previewView
}

// cardRows are the rows of a list of posts, each with the post's text and
// its previews.
func (s *Server) cardRows(r *http.Request, list []*store.Thread, withBoard bool) []row {
	// A card is its opening post, so that is whose links are looked up.
	posts := make([]*store.Post, 0, len(list))
	for _, t := range list {
		posts = append(posts, &store.Post{ID: t.ID, Body: t.Body})
	}
	previews := s.cfg.Previews.ForPosts(r.Context(), posts)
	rows := make([]row, 0, len(list))
	for _, t := range list {
		row := threadRow(t, withBoard)
		if strings.TrimSpace(t.Body) != "" {
			row.Body = renderBody(t.Body)
		}
		row.Previews = previewViews(previews[t.ID])
		rows = append(rows, row)
	}
	return rows
}

type listData struct {
	Kind  string // feed, notes or board
	Title string
	About string
	State string
	Board *store.Board
	Rows  []row
	Empty [2]string
	// Scope and ScopeBoard are what "mark read" on this page marks.
	Scope      string
	ScopeBoard string
	Return     string
}

func mark(t *store.Thread) string {
	switch {
	case t.Unread:
		return "new"
	case t.Kind == store.KindShow:
		return "show"
	case t.Kind == store.KindQuestion:
		return "question"
	}
	return "plain"
}

func threadRow(t *store.Thread, withBoard bool) row {
	meta := forum.ThreadMeta(t)
	if withBoard {
		meta = t.BoardSlug + " · " + meta
	}
	// The time is when it was started, which is what the lists are in
	// order of: a reply does not move a post.
	return row{Href: fmt.Sprintf("/t/%d", t.ID), Mark: mark(t), Title: t.Title, Meta: meta, At: t.CreatedAt, Bold: t.Unread}
}

// welcomeCookie is set when a new member skips the welcome page, so the
// front page stops sending them back to it.
const welcomeCookie = "bbs_welcome_skipped"

func (s *Server) feed(w http.ResponseWriter, r *http.Request) {
	if m := me(r); !m.Onboarded {
		if _, err := r.Cookie(welcomeCookie); err != nil {
			http.Redirect(w, r, "/welcome", http.StatusSeeOther)
			return
		}
	}
	p, _, err := s.newPage(w, r, "posts", "feed", "your feed")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.st.Feed(r.Context(), p.Me.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := listData{
		Kind: "feed", Title: "your feed", About: "Posts on your boards, newest first.",
		State:  forum.Plural(len(list), "post", "posts"),
		Empty:  [2]string{"Nothing on your boards yet.", "See every board and join more."},
		Scope:  "feed",
		Return: "/",
	}
	d.Rows = s.cardRows(r, list, true)
	p.Data = d
	s.show(w, http.StatusOK, "list.html", p)
}

func (s *Server) notifications(w http.ResponseWriter, r *http.Request) {
	p, _, err := s.newPage(w, r, "posts", "notes", "notifications")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	notices, err := s.st.Notices(r.Context(), p.Me)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, unseen := forum.GroupNotices(notices)
	d := listData{
		Kind: "notes", Title: "notifications", About: "Replies to you, and @mentions. Kept for 30 days.",
		State:  "nothing new",
		Empty:  [2]string{"Nothing for you yet.", "Replies to what you write, and @mentions, show up here."},
		Scope:  "notes",
		Return: "/notifications",
	}
	if unseen > 0 {
		d.State = fmt.Sprintf("%d new", unseen)
	}
	fresh := map[string]int{}
	for _, n := range rows {
		fresh[n.BoardSlug] += n.Unread
	}
	for i, n := range rows {
		rw := row{
			Href: fmt.Sprintf("/t/%d#p%d", n.ThreadID, n.Post), Mark: "plain",
			Title: n.Title, Meta: n.Summary(), At: n.At, Bold: n.Unread > 0,
		}
		if rw.Bold {
			rw.Mark = "new"
		}
		if i == 0 || rows[i-1].BoardSlug != n.BoardSlug {
			rw.Group, rw.GroupNew = n.BoardSlug, fresh[n.BoardSlug]
		}
		d.Rows = append(d.Rows, rw)
	}
	p.Data = d
	s.show(w, http.StatusOK, "list.html", p)
}

func (s *Server) board(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	p, boards, err := s.newPage(w, r, "posts", "board:"+slug, slug)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b := findBoard(boards, slug)
	if b == nil {
		s.say404(w, r, "There is no board called "+slug+".")
		return
	}
	list, err := s.st.Threads(r.Context(), p.Me.ID, b.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := listData{
		Kind: "board", Title: b.Slug, About: b.About, Board: b,
		State:      forum.Plural(b.Members, "member", "members"),
		Empty:      [2]string{"No posts here yet.", "Start the first one."},
		Scope:      "board",
		ScopeBoard: b.Slug,
		Return:     "/b/" + b.Slug,
	}
	d.Rows = s.cardRows(r, list, false)
	p.Data = d
	s.show(w, http.StatusOK, "list.html", p)
}

type boardsData struct {
	Boards []*store.Board
	Joined int
}

func (s *Server) boards(w http.ResponseWriter, r *http.Request) {
	p, boards, err := s.newPage(w, r, "posts", "boards", "boards")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := boardsData{Boards: boards}
	for _, b := range boards {
		if b.Joined {
			d.Joined++
		}
	}
	p.Data = d
	s.show(w, http.StatusOK, "boards.html", p)
}

// join joins or leaves a board.
func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	boards, err := s.st.Boards(r.Context(), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b := findBoard(boards, r.PathValue("slug"))
	if b == nil {
		s.say404(w, r, "There is no board by that name.")
		return
	}
	joined := r.PostFormValue("joined") == "1"
	if err := s.st.SetJoined(r.Context(), b.ID, m.ID, joined); err != nil {
		s.fail(w, r, err)
		return
	}
	if joined {
		setFlash(w, "ok", "joined "+b.Slug+". its chat room is on the chat tab")
	} else {
		setFlash(w, "ok", "left "+b.Slug)
	}
	back(w, r, r.PostFormValue("return"))
}

// markRead marks a list read: the feed, notifications, one board or all.
func (s *Server) markRead(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	ctx := r.Context()
	what := ""
	switch r.PostFormValue("scope") {
	case "feed":
		list, err := s.st.Feed(ctx, m.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, t := range list {
			if t.Unread {
				if err := s.st.MarkRead(ctx, t.ID, m.ID); err != nil {
					s.fail(w, r, err)
					return
				}
			}
		}
		what = "your feed"
	case "notes":
		notices, err := s.st.Notices(ctx, m)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		done := map[int64]bool{}
		for _, n := range notices {
			if n.Unread && !done[n.ThreadID] {
				done[n.ThreadID] = true
				if err := s.st.MarkRead(ctx, n.ThreadID, m.ID); err != nil {
					s.fail(w, r, err)
					return
				}
			}
		}
		what = "notifications"
	case "board":
		boards, err := s.st.Boards(ctx, m.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		b := findBoard(boards, r.PostFormValue("board"))
		if b == nil {
			s.say404(w, r, "There is no board by that name.")
			return
		}
		if err := s.st.MarkBoardRead(ctx, b.ID, m.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		what = b.Slug
	case "all":
		if err := s.st.MarkBoardRead(ctx, 0, m.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		what = "every board"
	default:
		http.Error(w, "unknown scope", http.StatusBadRequest)
		return
	}
	setFlash(w, "ok", "marked "+what+" read")
	back(w, r, r.PostFormValue("return"))
}

// ----------------------------------------------------------------- threads

type postView struct {
	*store.Post
	Depth   int
	Opening bool
	Mine    bool
	Body    template.HTML
	// Previews are what the post's links lead to: pictures, and pages
	// that say what they are.
	Previews []previewView
	// CanDelete says whether this member may delete it: it is theirs, or
	// they moderate.
	CanDelete bool
}

// previewView is a link preview as a page draws it.
type previewView struct {
	*store.Preview
	// Picture is true when the link is to a picture, which is then shown
	// whole. Otherwise it is a page, drawn as a card.
	Picture bool
	// Src is where the stored picture is served from. Empty without one.
	Src string
}

// mediaPath is where a stored picture is served.
func mediaPath(name string) string {
	if name == "" {
		return ""
	}
	return "/media/" + name
}

func previewViews(found []*store.Preview) []previewView {
	out := make([]previewView, 0, len(found))
	for _, p := range found {
		out = append(out, previewView{Preview: p, Picture: p.Kind == store.PreviewImage, Src: mediaPath(p.Image)})
	}
	return out
}

type participant struct{ Handle, Helps string }

type threadData struct {
	T      *store.Thread
	Posts  []postView
	People []participant
	// ReplyTo is the reply being answered, nil when answering the post.
	ReplyTo *store.Post
	Draft   string
	Error   string
}

// maxDepth is how far a nested reply is pushed right. Deeper replies line
// up there.
const maxDepth = 6

func (s *Server) threadID(w http.ResponseWriter, r *http.Request) (*store.Thread, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.say404(w, r, "There is no post at that address.")
		return nil, false
	}
	t, err := s.st.Thread(r.Context(), me(r).ID, id)
	if errors.Is(err, sql.ErrNoRows) {
		s.say404(w, r, "There is no post at that address.")
		return nil, false
	}
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	return t, true
}

func (s *Server) thread(w http.ResponseWriter, r *http.Request) {
	t, ok := s.threadID(w, r)
	if !ok {
		return
	}
	replyTo, _ := strconv.ParseInt(r.URL.Query().Get("reply"), 10, 64)
	s.showThread(w, r, http.StatusOK, t, replyTo, "", "")
}

// showThread draws a thread, and counts it as read: opening the page is
// reading it.
func (s *Server) showThread(w http.ResponseWriter, r *http.Request, status int, t *store.Thread, replyTo int64, draft, problem string) {
	m := me(r)
	ctx := r.Context()
	if err := s.st.MarkRead(ctx, t.ID, m.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	// The page's counts are loaded after the mark, so they leave this
	// thread out.
	p, _, err := s.newPage(w, r, "posts", "board:"+t.BoardSlug, t.Title)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	raw, err := s.st.Posts(ctx, m.ID, t.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	posts, depth := forum.Tree(raw)
	previews := s.cfg.Previews.ForPosts(ctx, posts)
	d := threadData{T: t, Draft: draft, Error: problem}
	seen := map[string]bool{}
	for i, post := range posts {
		d.Posts = append(d.Posts, postView{
			Post: post, Depth: min(depth[i], maxDepth), Opening: i == 0,
			Mine: post.AuthorID == m.ID,
			Body: renderBody(post.Body), Previews: previewViews(previews[post.ID]),
			CanDelete: m.CanDelete(post),
		})
		if !post.Deleted && !seen[post.AuthorHandle] {
			seen[post.AuthorHandle] = true
			d.People = append(d.People, participant{post.AuthorHandle, post.AuthorHelps})
		}
		if i > 0 && post.ID == replyTo {
			d.ReplyTo = post
		}
	}
	p.Data = d
	s.show(w, status, "thread.html", p)
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request) {
	t, ok := s.threadID(w, r)
	if !ok {
		return
	}
	m := me(r)
	parent, _ := strconv.ParseInt(r.PostFormValue("parent"), 10, 64)
	body := r.PostFormValue("body")
	id, err := s.st.Reply(r.Context(), t.ID, parent, m.ID, body)
	switch {
	case errors.Is(err, store.ErrEmpty):
		s.showThread(w, r, http.StatusUnprocessableEntity, t, parent, body, "Write something first.")
		return
	case errors.Is(err, store.ErrBadParent):
		s.showThread(w, r, http.StatusUnprocessableEntity, t, 0, body, "The reply you were answering is not in this post any more. Yours is kept below.")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: t.BoardID, ThreadID: t.ID, MemberID: m.ID})
	back(w, r, fmt.Sprintf("/t/%d#p%d", t.ID, id))
}

func (s *Server) helpful(w http.ResponseWriter, r *http.Request) {
	s.onPost(w, r, func(t *store.Thread, postID int64, m *store.Member) error {
		return s.st.ToggleHelpful(r.Context(), postID, m.ID)
	})
}

// deleteData is the page that asks before a post or reply is deleted.
type deleteData struct {
	T    *store.Thread
	Post *store.Post
	Body template.HTML
	// Whole is true when Post is the opening post, so the whole thread
	// goes.
	Whole bool
	Mine  bool
}

// deletable finds the post a delete request names, in the thread its
// address names, and checks the member may delete it. When it returns
// false the response has been written.
func (s *Server) deletable(w http.ResponseWriter, r *http.Request, raw string) (*store.Thread, *store.Post, bool, bool) {
	t, ok := s.threadID(w, r)
	if !ok {
		return nil, nil, false, false
	}
	m := me(r)
	postID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		http.Error(w, "which one?", http.StatusBadRequest)
		return nil, nil, false, false
	}
	posts, err := s.st.Posts(r.Context(), m.ID, t.ID)
	if err != nil {
		s.fail(w, r, err)
		return nil, nil, false, false
	}
	for i, p := range posts {
		if p.ID != postID || p.Deleted {
			continue
		}
		if !m.CanDelete(p) {
			s.sayMessage(w, r, http.StatusForbidden, "Not yours to delete", "Only the person who wrote it, or a moderator, can delete it.")
			return nil, nil, false, false
		}
		return t, p, i == 0, true
	}
	s.say404(w, r, "That is not in this post. It may have been deleted already.")
	return nil, nil, false, false
}

// askDelete is the page between the delete link and the deleting: what is
// about to go, and a button to say so. It works without scripts, and a
// stray click on the link costs nothing.
func (s *Server) askDelete(w http.ResponseWriter, r *http.Request) {
	t, post, whole, ok := s.deletable(w, r, r.URL.Query().Get("post"))
	if !ok {
		return
	}
	p, _, err := s.newPage(w, r, "posts", "board:"+t.BoardSlug, "Delete?")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Data = deleteData{T: t, Post: post, Body: renderBody(post.Body), Whole: whole, Mine: post.AuthorID == p.Me.ID}
	s.show(w, http.StatusOK, "delete.html", p)
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request) {
	t, post, _, ok := s.deletable(w, r, r.PostFormValue("post"))
	if !ok {
		return
	}
	m := me(r)
	_, whole, err := s.st.DeletePost(r.Context(), post.ID, m)
	switch {
	case errors.Is(err, store.ErrNotYours):
		s.sayMessage(w, r, http.StatusForbidden, "Not yours to delete", "Only the person who wrote it, or a moderator, can delete it.")
		return
	case errors.Is(err, sql.ErrNoRows):
		// Deleted by someone else between the question and the answer.
	case err != nil:
		s.fail(w, r, err)
		return
	}
	s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: t.BoardID, ThreadID: t.ID, MemberID: m.ID})
	if whole {
		setFlash(w, "ok", "Post deleted.")
		back(w, r, "/b/"+t.BoardSlug)
		return
	}
	setFlash(w, "ok", "Reply deleted.")
	back(w, r, fmt.Sprintf("/t/%d", t.ID))
}

// setModerator is an admin making a member a moderator, or taking it back.
func (s *Server) setModerator(w http.ResponseWriter, r *http.Request) {
	handle := r.PathValue("handle")
	who, err := s.st.MemberByHandle(r.Context(), handle)
	if errors.Is(err, sql.ErrNoRows) {
		s.say404(w, r, "Nobody here goes by @"+handle+".")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	on := r.PostFormValue("on") == "1"
	switch err := s.st.SetModerator(r.Context(), who.ID, on, me(r)); {
	case errors.Is(err, store.ErrNotAdmin):
		s.sayMessage(w, r, http.StatusForbidden, "Admins only", "Only an admin can make someone a moderator.")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	if on {
		setFlash(w, "ok", "@"+who.Handle+" is a moderator now, and can delete anyone's posts.")
	} else {
		setFlash(w, "ok", "@"+who.Handle+" is no longer a moderator.")
	}
	s.hub.Publish(hub.Event{Kind: hub.Profile, MemberID: me(r).ID})
	back(w, r, "/u/"+who.Handle)
}

// onPost runs an action on one reply of a thread and returns to it. What
// the store refuses (your own post, not your thread) is said on the page.
func (s *Server) onPost(w http.ResponseWriter, r *http.Request, do func(t *store.Thread, postID int64, m *store.Member) error) {
	t, ok := s.threadID(w, r)
	if !ok {
		return
	}
	m := me(r)
	postID, err := strconv.ParseInt(r.PostFormValue("post"), 10, 64)
	if err != nil {
		http.Error(w, "which reply?", http.StatusBadRequest)
		return
	}
	// The reply has to be in this thread: the address names the thread,
	// and the store's helpful mark does not look.
	posts, err := s.st.Posts(r.Context(), m.ID, t.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	found := false
	for _, p := range posts {
		found = found || (p.ID == postID && !p.Deleted)
	}
	if !found {
		s.say404(w, r, "That reply is not in this post.")
		return
	}
	if err := do(t, postID, m); err != nil {
		setFlash(w, "err", err.Error())
	} else {
		s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: t.BoardID, ThreadID: t.ID, MemberID: m.ID})
	}
	back(w, r, fmt.Sprintf("/t/%d#p%d", t.ID, postID))
}

type newData struct {
	Board *store.Board
	Title string
	Kind  string
	Body  string
	Kinds []string
	Error string
	// FromChat is the room the draft was lifted from, if any.
	FromChat string
}

func (s *Server) newPost(w http.ResponseWriter, r *http.Request) {
	s.showNew(w, r, http.StatusOK, newData{Kind: store.KindDiscussion})
}

func (s *Server) showNew(w http.ResponseWriter, r *http.Request, status int, d newData) {
	slug := r.PathValue("slug")
	p, boards, err := s.newPage(w, r, "posts", "board:"+slug, "new post in "+slug)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Board = findBoard(boards, slug); d.Board == nil {
		s.say404(w, r, "There is no board called "+slug+".")
		return
	}
	// "Make this a post" from chat: the picked messages arrive as m=<id>.
	if q := r.URL.Query(); r.Method == http.MethodGet && q.Get("chat") != "" {
		if rm, ok := s.room(boards, q.Get("chat")); ok {
			msgs, err := s.st.Chat(r.Context(), rm.Key, chatShown)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			want := map[string]bool{}
			for _, id := range q["m"] {
				want[id] = true
			}
			var picked []*store.ChatMessage
			for _, msg := range msgs {
				if want[strconv.FormatInt(msg.ID, 10)] {
					picked = append(picked, msg)
				}
			}
			if len(picked) > 0 {
				d.Title, d.Body = forum.ChatDraft(rm.Label, picked)
				d.FromChat = rm.Label
			}
		}
	}
	d.Kinds = store.Kinds
	p.Data = d
	s.show(w, status, "new.html", p)
}

func (s *Server) createPost(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	boards, err := s.st.Boards(r.Context(), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b := findBoard(boards, r.PathValue("slug"))
	if b == nil {
		s.say404(w, r, "There is no board by that name.")
		return
	}
	d := newData{Title: r.PostFormValue("title"), Kind: r.PostFormValue("kind"), Body: r.PostFormValue("body")}
	if len([]rune(strings.TrimSpace(d.Title))) > 120 {
		d.Error = "Keep the title to 120 characters."
		s.showNew(w, r, http.StatusUnprocessableEntity, d)
		return
	}
	id, err := s.st.CreateThread(r.Context(), b.ID, m.ID, d.Title, d.Kind, d.Body)
	switch {
	case errors.Is(err, store.ErrEmpty):
		d.Error = "A post needs a title and something to say."
		s.showNew(w, r, http.StatusUnprocessableEntity, d)
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	s.hub.Publish(hub.Event{Kind: hub.Thread, BoardID: b.ID, ThreadID: id, MemberID: m.ID})
	back(w, r, fmt.Sprintf("/t/%d", id))
}

// -------------------------------------------------------------------- chat

// chatShown is how many messages a room shows, as in the terminal.
const chatShown = 200

// room is a chat room as a page names it: "lobby", or a board's slug.
type room struct {
	Name  string // what the address says
	Key   string // what the store and hub call it
	Label string
	// Board is where "make this a post" puts the post: the room's own
	// board, or general for the lobby.
	Board string
}

// rooms lists the member's rooms: the lobby, then a room per joined board.
func rooms(boards []*store.Board) []room {
	out := []room{{Name: forum.LobbyRoom, Key: forum.LobbyRoom, Label: "lobby", Board: "general"}}
	for _, b := range boards {
		if b.Joined {
			out = append(out, room{Name: b.Slug, Key: forum.BoardRoom(b.Slug), Label: b.Slug, Board: b.Slug})
		}
	}
	return out
}

// room finds one of the member's rooms by the name in the address.
func (s *Server) room(boards []*store.Board, name string) (room, bool) {
	for _, rm := range rooms(boards) {
		if rm.Name == name {
			return rm, true
		}
	}
	return room{}, false
}

type chatData struct {
	Rooms  []room
	Room   room
	Msgs   []*store.ChatMessage
	Online []string
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("room")
	if name == "" {
		name = forum.LobbyRoom
	}
	p, boards, err := s.newPage(w, r, "chat", "", "chat")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rm, ok := s.room(boards, name)
	if !ok {
		if findBoard(boards, name) != nil {
			s.sayMessage(w, r, http.StatusNotFound, "Not your room yet", "Rooms come with boards. Join "+name+" from the list of all boards and its room opens here.")
			return
		}
		s.say404(w, r, "There is no room by that name.")
		return
	}
	msgs, err := s.st.Chat(r.Context(), rm.Key, chatShown)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Title, p.Room = "chat › "+rm.Label, rm.Key
	p.Data = chatData{Rooms: rooms(boards), Room: rm, Msgs: msgs, Online: s.hub.Online()}
	s.show(w, http.StatusOK, "chat.html", p)
}

func (s *Server) say(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	boards, err := s.st.Boards(r.Context(), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rm, ok := s.room(boards, r.PathValue("room"))
	if !ok {
		s.say404(w, r, "There is no room by that name.")
		return
	}
	_, err = s.st.Say(r.Context(), rm.Key, m.ID, r.PostFormValue("body"))
	if err != nil && !errors.Is(err, store.ErrEmpty) {
		s.fail(w, r, err)
		return
	}
	if err == nil {
		s.hub.Publish(hub.Event{Kind: hub.Chat, Room: rm.Key, MemberID: m.ID})
	}
	// The page's script posts in the background and wants no page back.
	if r.Header.Get("X-Requested-With") == "fetch" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	back(w, r, "/chat/"+url.PathEscape(rm.Name))
}

// ------------------------------------------------------------------ people

type peopleData struct {
	Query    string
	List     []*store.Member
	Learning []string
	Helpers  int
	Mentors  int
}

func (s *Server) people(w http.ResponseWriter, r *http.Request) {
	p, _, err := s.newPage(w, r, "people", "", "people")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 40 {
		q = q[:40]
	}
	list, err := s.st.Members(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := peopleData{Query: q, List: list}
	if q == "" {
		d.Learning = forum.Tags(p.Me.Learning)
		d.Helpers, d.Mentors = forum.Helpers(p.Me, list)
	}
	p.Data = d
	s.show(w, http.StatusOK, "people.html", p)
}

type personData struct {
	M      *store.Member
	Stats  store.MemberStats
	IsMe   bool
	Online bool
	// Admin is true when the member looking is an admin, who may make
	// this person a moderator.
	Admin bool
}

func (s *Server) person(w http.ResponseWriter, r *http.Request) {
	handle := r.PathValue("handle")
	m, err := s.st.MemberByHandle(r.Context(), handle)
	if errors.Is(err, sql.ErrNoRows) {
		s.say404(w, r, "Nobody here goes by @"+handle+".")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, _, err := s.newPage(w, r, "people", "", "@"+m.Handle)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	stats, err := s.st.Stats(r.Context(), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := personData{M: m, Stats: stats, IsMe: m.ID == p.Me.ID, Admin: p.Me.IsAdmin()}
	for _, h := range s.hub.Online() {
		d.Online = d.Online || h == m.Handle
	}
	p.Data = d
	s.show(w, http.StatusOK, "person.html", p)
}

type profileData struct {
	First bool
	P     store.Profile
	Error string
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	s.showProfile(w, r, http.StatusOK, profileData{
		First: r.URL.Path == "/welcome",
		P: store.Profile{
			Handle: m.Handle, Helps: m.Helps, Learning: m.Learning,
			OpenMentor: m.OpenMentor, OpenPair: m.OpenPair, OpenTalk: m.OpenTalk, IntroOff: m.IntroOff,
		},
	})
}

func (s *Server) showProfile(w http.ResponseWriter, r *http.Request, status int, d profileData) {
	title := "your profile"
	if d.First {
		title = "welcome"
	}
	p, _, err := s.newPage(w, r, "people", "", title)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Data = d
	s.show(w, status, "profile.html", p)
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	first := r.PostFormValue("first") == "1"
	prof := store.Profile{
		Handle:     r.PostFormValue("handle"),
		Helps:      r.PostFormValue("helps"),
		Learning:   r.PostFormValue("learning"),
		OpenMentor: r.PostFormValue("mentor") == "1",
		OpenPair:   r.PostFormValue("pair") == "1",
		OpenTalk:   r.PostFormValue("talk") == "1",
		IntroOff:   r.PostFormValue("intro") != "1",
	}
	if len(prof.Helps) > 120 || len(prof.Learning) > 120 {
		s.showProfile(w, r, http.StatusUnprocessableEntity, profileData{First: first, P: prof, Error: "Keep each list of skills to 120 characters."})
		return
	}
	err := s.st.SaveProfile(r.Context(), m.ID, prof)
	switch {
	case errors.Is(err, store.ErrBadHandle), errors.Is(err, store.ErrHandleTaken):
		msg := err.Error()
		s.showProfile(w, r, http.StatusUnprocessableEntity, profileData{First: first, P: prof, Error: strings.ToUpper(msg[:1]) + msg[1:] + "."})
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	saved, err := s.st.Member(r.Context(), m.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.hub.Rename(saved.ID, saved.Handle)
	s.hub.Publish(hub.Event{Kind: hub.Profile, MemberID: saved.ID})
	if first {
		setFlash(w, "ok", "welcome, @"+saved.Handle+". you are in general. join more boards here")
		back(w, r, "/boards")
		return
	}
	setFlash(w, "ok", "profile saved")
	back(w, r, "/u/"+saved.Handle)
}

func (s *Server) skipWelcome(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: welcomeCookie, Value: "1", Path: "/", MaxAge: 30 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	setFlash(w, "ok", "skipped for now. your profile is under your handle, top right")
	back(w, r, "/")
}

// handlesShown is how many people an @ offers.
const handlesShown = 5

// handles answers the @ completion: who a few typed letters could mean,
// people in the thread or room first.
func (s *Server) handles(w http.ResponseWriter, r *http.Request) {
	m := me(r)
	ctx := r.Context()
	q := r.URL.Query()
	var near []string
	if id, err := strconv.ParseInt(q.Get("thread"), 10, 64); err == nil {
		posts, err := s.st.Posts(ctx, m.ID, id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, p := range posts {
			near = append(near, p.AuthorHandle)
		}
	} else if name := q.Get("room"); name != "" {
		boards, err := s.st.Boards(ctx, m.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if rm, ok := s.room(boards, name); ok {
			msgs, err := s.st.Chat(ctx, rm.Key, chatShown)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			for i := len(msgs) - 1; i >= 0; i-- {
				near = append(near, msgs[i].AuthorHandle)
			}
		}
	}
	members, err := s.st.Members(ctx, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type match struct {
		Handle string `json:"handle"`
		Name   string `json:"name"`
	}
	out := []match{}
	for _, mem := range forum.RankMentions(members, near, q.Get("q"), m.ID) {
		if len(out) == handlesShown {
			break
		}
		out = append(out, match{mem.Handle, mem.Name})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}
