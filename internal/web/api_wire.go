package web

import (
	"github.com/forgeutah/forge-bbs/internal/forum"
	"github.com/forgeutah/forge-bbs/internal/store"
)

// The shapes the JSON API speaks. mobile/core/src/models.rs reads every one
// of them, field for field: change the two together.
//
// Times are Unix seconds. A list is never null. An email address is never
// sent: the pages do not show one member's to another either.

type wireError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

type wireCreated struct {
	ID int64 `json:"id"`
}

type wireMember struct {
	ID       int64    `json:"id"`
	Handle   string   `json:"handle"`
	Name     string   `json:"name"`
	Helps    []string `json:"helps"`
	Learning []string `json:"learning"`
	// OpenTo is the open-to switches in words, "mentor · pair · talk".
	OpenTo     string `json:"open_to"`
	OpenMentor bool   `json:"open_mentor"`
	OpenPair   bool   `json:"open_pair"`
	OpenTalk   bool   `json:"open_talk"`
	Admin      bool   `json:"admin"`
	Online     bool   `json:"online"`
	JoinedAt   int64  `json:"joined_at"`
	LastSeenAt int64  `json:"last_seen_at"`
}

func toMember(m *store.Member, online bool) wireMember {
	return wireMember{
		ID: m.ID, Handle: m.Handle, Name: m.Name,
		Helps:    append([]string{}, forum.Tags(m.Helps)...),
		Learning: append([]string{}, forum.Tags(m.Learning)...),
		OpenTo:   forum.OpenTo(m), OpenMentor: m.OpenMentor, OpenPair: m.OpenPair, OpenTalk: m.OpenTalk,
		Admin: m.IsAdmin(), Online: online,
		JoinedAt: m.CreatedAt.Unix(), LastSeenAt: m.LastSeenAt.Unix(),
	}
}

// wireProfile is the part of a member they edit themselves. Helps and
// Learning are comma-separated, as typed.
type wireProfile struct {
	Handle     string `json:"handle"`
	Helps      string `json:"helps"`
	Learning   string `json:"learning"`
	OpenMentor bool   `json:"open_mentor"`
	OpenPair   bool   `json:"open_pair"`
	OpenTalk   bool   `json:"open_talk"`
}

type wireHome struct {
	Member wireMember `json:"member"`
	// Onboarded is false until the member has saved their profile once.
	Onboarded  bool       `json:"onboarded"`
	FeedUnread int        `json:"feed_unread"`
	NoteUnread int        `json:"note_unread"`
	Online     int        `json:"online"`
	Rooms      []wireRoom `json:"rooms"`
}

type wireBoard struct {
	ID      int64  `json:"id"`
	Slug    string `json:"slug"`
	About   string `json:"about"`
	Joined  bool   `json:"joined"`
	Members int    `json:"members"`
	Unread  int    `json:"unread"`
	// LastPostAt is 0 for a board nobody has posted on.
	LastPostAt int64 `json:"last_post_at"`
}

func toBoard(b *store.Board) wireBoard {
	out := wireBoard{ID: b.ID, Slug: b.Slug, About: b.About, Joined: b.Joined, Members: b.Members, Unread: b.Unread}
	if !b.LastPostAt.IsZero() {
		out.LastPostAt = b.LastPostAt.Unix()
	}
	return out
}

func toBoards(list []*store.Board) []wireBoard {
	out := make([]wireBoard, 0, len(list))
	for _, b := range list {
		out = append(out, toBoard(b))
	}
	return out
}

type wireBoards struct {
	Boards []wireBoard `json:"boards"`
}

// wireThread is a thread as a list shows it.
type wireThread struct {
	ID      int64  `json:"id"`
	Board   string `json:"board"`
	Title   string `json:"title"`
	Kind    string `json:"kind"` // discussion, question or show
	Author  string `json:"author"`
	Replies int    `json:"replies"`
	Unread  bool   `json:"unread"`
	// Answered is always false. Accepting an answer was taken out; the
	// field stays so that apps built before that still read a thread.
	Answered bool `json:"answered"`
	// Mark is the one thing a list says about it first: new, question,
	// show or plain.
	Mark string `json:"mark"`
	// Meta is the line under the title, "@mia · question · 3 replies".
	Meta       string `json:"meta"`
	CreatedAt  int64  `json:"created_at"`
	LastPostAt int64  `json:"last_post_at"`
}

func toThread(t *store.Thread) wireThread {
	return wireThread{
		ID: t.ID, Board: t.BoardSlug, Title: t.Title, Kind: t.Kind, Author: t.AuthorHandle,
		Replies: t.Replies, Unread: t.Unread,
		Mark: mark(t), Meta: forum.ThreadMeta(t),
		CreatedAt: t.CreatedAt.Unix(), LastPostAt: t.LastPostAt.Unix(),
	}
}

func toThreads(list []*store.Thread) []wireThread {
	out := make([]wireThread, 0, len(list))
	for _, t := range list {
		out = append(out, toThread(t))
	}
	return out
}

type wireThreads struct {
	Threads []wireThread `json:"threads"`
}

type wireBoardPage struct {
	Board   wireBoard    `json:"board"`
	Threads []wireThread `json:"threads"`
}

// wireNote is one row of notifications: everything that happened for the
// member in one thread.
type wireNote struct {
	ThreadID int64 `json:"thread_id"`
	// PostID is where to land on opening: the oldest unread, or the newest.
	PostID  int64  `json:"post_id"`
	Title   string `json:"title"`
	Board   string `json:"board"`
	Summary string `json:"summary"`
	Unread  int    `json:"unread"`
	At      int64  `json:"at"`
}

// wireNotifications is the rows in the order to show them: a board's rows
// together, boards by their newest.
type wireNotifications struct {
	Unread int        `json:"unread"`
	Rows   []wireNote `json:"rows"`
}

type wirePost struct {
	ID int64 `json:"id"`
	// ParentID is the reply this one answers. 0 for the opening post and for
	// a reply to the thread itself.
	ParentID    int64  `json:"parent_id"`
	Author      string `json:"author"`
	AuthorHelps string `json:"author_helps"`
	// Body is what was typed; Blocks is the same thing read into text, code,
	// links and mentions.
	Body   string        `json:"body"`
	Blocks []forum.Block `json:"blocks"`
	// Previews are what the post's first few links lead to, in the order
	// written. A link that has not been looked at yet, or has nothing to
	// show, is not here; a "preview" event says when to ask again.
	Previews   []wirePreview `json:"previews"`
	Helpful    int           `json:"helpful"`
	MarkedByMe bool          `json:"marked_by_me"`
	// Depth is how far the post is nested: 0 for the opening post, 1 for a
	// reply to the thread, and so on. It is not capped.
	Depth   int  `json:"depth"`
	Opening bool `json:"opening"`
	// Deleted is true for a reply that was deleted but still has replies
	// under it: a place holder, with no author and no body. CanDelete says
	// whether this member may delete the post: it is theirs, or they
	// moderate.
	Deleted   bool `json:"deleted,omitempty"`
	CanDelete bool `json:"can_delete,omitempty"`
	// Answer is always false: see wireThread.Answered.
	Answer    bool  `json:"answer"`
	Mine      bool  `json:"mine"`
	CreatedAt int64 `json:"created_at"`
}

// wirePreview is what is behind a link in a post.
type wirePreview struct {
	URL string `json:"url"`
	// Kind is "image" for a link to a picture and "page" for a page with a
	// title. Title, Description and Site are set for a page.
	Kind        string `json:"kind"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Site        string `json:"site,omitempty"`
	// Image is the picture: the linked one for an image, the page's own
	// for a page, which may have none.
	Image *wireImage `json:"image,omitempty"`
}

// wireImage is a picture kept on this server. URL is a path on it, fetched
// the way the API is. The picture is a JPEG or a PNG, at most 1200 pixels
// on its long side, and never changes.
type wireImage struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func toPreviews(found []*store.Preview) []wirePreview {
	out := make([]wirePreview, 0, len(found))
	for _, p := range found {
		w := wirePreview{URL: p.URL, Kind: p.Kind, Title: p.Title, Description: p.Description, Site: p.Site}
		if p.Image != "" {
			w.Image = &wireImage{URL: mediaPath(p.Image), Width: p.ImageW, Height: p.ImageH}
		}
		out = append(out, w)
	}
	return out
}

type wirePerson struct {
	Handle string `json:"handle"`
	Helps  string `json:"helps"`
}

// wireThreadPage is a thread with its posts in reading order.
type wireThreadPage struct {
	Thread wireThread `json:"thread"`
	// CanAccept is always false, and kept for the same reason as a
	// thread's Answered.
	CanAccept bool         `json:"can_accept"`
	Posts     []wirePost   `json:"posts"`
	People    []wirePerson `json:"people"`
}

type wireRoom struct {
	// Name is what an address calls the room: "lobby", or the board's slug.
	// Key is what an event calls it: "lobby", or "board:<slug>".
	Name  string `json:"name"`
	Key   string `json:"key"`
	Label string `json:"label"`
	// Board is where "make this a post" puts the post.
	Board string `json:"board"`
}

func toRoom(r room) wireRoom {
	return wireRoom{Name: r.Name, Key: r.Key, Label: r.Label, Board: r.Board}
}

func toRooms(list []room) []wireRoom {
	out := make([]wireRoom, 0, len(list))
	for _, r := range list {
		out = append(out, toRoom(r))
	}
	return out
}

type wireRooms struct {
	Rooms  []wireRoom `json:"rooms"`
	Online []string   `json:"online"`
}

type wireMessage struct {
	ID        int64        `json:"id"`
	Author    string       `json:"author"`
	Body      string       `json:"body"`
	Spans     []forum.Span `json:"spans"`
	Mine      bool         `json:"mine"`
	CreatedAt int64        `json:"created_at"`
}

func toMessage(m *store.ChatMessage, viewer int64) wireMessage {
	return wireMessage{
		ID: m.ID, Author: m.AuthorHandle, Body: m.Body,
		Spans: append([]forum.Span{}, forum.Inline(m.Body)...),
		Mine:  m.AuthorID == viewer, CreatedAt: m.CreatedAt.Unix(),
	}
}

type wireChat struct {
	Room     wireRoom      `json:"room"`
	Messages []wireMessage `json:"messages"`
	Online   []string      `json:"online"`
}

type wireDraft struct {
	Board string `json:"board"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

type wirePeople struct {
	Query  string       `json:"query"`
	People []wireMember `json:"people"`
	// Learning, Helpers and Mentors are the line above an unfiltered list:
	// what the member is learning and how many people could help with it.
	Learning []string `json:"learning"`
	Helpers  int      `json:"helpers"`
	Mentors  int      `json:"mentors"`
}

type wireStats struct {
	Threads int      `json:"threads"`
	Posts   int      `json:"posts"`
	Helpful int      `json:"helpful"`
	Boards  []string `json:"boards"`
}

type wirePersonPage struct {
	Member wireMember `json:"member"`
	Stats  wireStats  `json:"stats"`
	IsMe   bool       `json:"is_me"`
}
