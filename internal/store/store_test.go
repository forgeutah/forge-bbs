package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func member(t *testing.T, s *Store, id int64, name string) *Member {
	t.Helper()
	m, err := s.UpsertMember(context.Background(), Identity{ForgeUserID: id, Email: name + "@example.com", Name: name, Roles: []string{"member"}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestUpsertMemberIsStableAndRefreshesProxyFields(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	a := member(t, s, 42, "Alice Smith")
	if a.Handle != "alice.smith" || a.Onboarded {
		t.Fatalf("new member = %+v", a)
	}
	// Same forge user, new email and roles: same row, same handle.
	b, err := s.UpsertMember(ctx, Identity{ForgeUserID: 42, Email: "new@example.com", Name: "Alice S", Roles: []string{"admin"}})
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != a.ID || b.Handle != "alice.smith" || b.Email != "new@example.com" || !b.IsAdmin() {
		t.Fatalf("refreshed member = %+v", b)
	}
	// A second person with the same name gets a distinct handle.
	c := member(t, s, 43, "Alice Smith")
	if c.Handle != "alice.smith2" {
		t.Fatalf("handle = %q, want alice.smith2", c.Handle)
	}
	// New members are in general.
	st, err := s.Stats(ctx, a.ID)
	if err != nil || len(st.Boards) != 1 || st.Boards[0] != "general" {
		t.Fatalf("boards = %v, err = %v", st.Boards, err)
	}
	if _, err := s.UpsertMember(ctx, Identity{Email: "x@example.com"}); err == nil {
		t.Fatal("identity without a forge user id must be refused")
	}
}

func TestProfileRules(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	a, b := member(t, s, 1, "ann"), member(t, s, 2, "bob")
	if err := s.SaveProfile(ctx, a.ID, Profile{Handle: "@Ann", Helps: " Go ,, Postgres ", Learning: "rust"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Member(ctx, a.ID)
	if got.Handle != "ann" || got.Helps != "go, postgres" || !got.Onboarded {
		t.Fatalf("saved = %+v", got)
	}
	if err := s.SaveProfile(ctx, b.ID, Profile{Handle: "ann"}); !errors.Is(err, ErrHandleTaken) {
		t.Fatalf("err = %v, want ErrHandleTaken", err)
	}
	if err := s.SaveProfile(ctx, b.ID, Profile{Handle: "b"}); !errors.Is(err, ErrBadHandle) {
		t.Fatalf("err = %v, want ErrBadHandle", err)
	}
	if err := s.SaveProfile(ctx, b.ID, Profile{Handle: "bob smith"}); !errors.Is(err, ErrBadHandle) {
		t.Fatalf("err = %v, want ErrBadHandle", err)
	}
}

func TestThreadsUnreadHelpfulAndAnswers(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	asker, helper := member(t, s, 1, "asker"), member(t, s, 2, "helper")
	boards, _ := s.Boards(ctx, asker.ID)
	board := boards[1]

	if _, err := s.CreateThread(ctx, board.ID, asker.ID, " ", KindQuestion, "body"); !errors.Is(err, ErrEmpty) {
		t.Fatalf("blank title: err = %v", err)
	}
	tid, err := s.CreateThread(ctx, board.ID, asker.ID, "Why?", KindQuestion, "Because.")
	if err != nil {
		t.Fatal(err)
	}
	// Unread for the helper, read for the author.
	if th, _ := s.Thread(ctx, asker.ID, tid); th.Unread || th.Replies != 0 {
		t.Fatalf("author view = %+v", th)
	}
	if th, _ := s.Thread(ctx, helper.ID, tid); !th.Unread {
		t.Fatal("thread should be unread for others")
	}
	bs, _ := s.Boards(ctx, helper.ID)
	if bs[1].Unread != 1 {
		t.Fatalf("board unread = %d, want 1", bs[1].Unread)
	}

	pid, err := s.Reply(ctx, tid, 0, helper.ID, "Try this.")
	if err != nil {
		t.Fatal(err)
	}
	if th, _ := s.Thread(ctx, asker.ID, tid); !th.Unread || th.Replies != 1 {
		t.Fatalf("after reply, author view = %+v", th)
	}
	if err := s.MarkRead(ctx, tid, asker.ID); err != nil {
		t.Fatal(err)
	}
	if th, _ := s.Thread(ctx, asker.ID, tid); th.Unread {
		t.Fatal("MarkRead did not clear unread")
	}

	// Helpful: not on your own post; toggles.
	if err := s.ToggleHelpful(ctx, pid, helper.ID); err == nil {
		t.Fatal("marking your own post helpful must fail")
	}
	if err := s.ToggleHelpful(ctx, pid, asker.ID); err != nil {
		t.Fatal(err)
	}
	posts, _ := s.Posts(ctx, asker.ID, tid)
	if posts[1].Helpful != 1 || !posts[1].MarkedByMe {
		t.Fatalf("post = %+v", posts[1])
	}
	_ = s.ToggleHelpful(ctx, pid, asker.ID)
	posts, _ = s.Posts(ctx, asker.ID, tid)
	if posts[1].Helpful != 0 {
		t.Fatal("second toggle should remove the mark")
	}
}

func TestChatExpires(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	m := member(t, s, 1, "ann")
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	if _, err := s.Say(ctx, "lobby", m.ID, "old"); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(ChatTTL + time.Minute)
	if _, err := s.Say(ctx, "lobby", m.ID, "new\nline"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ExpireChat(ctx); err != nil || n != 1 {
		t.Fatalf("expired %d, err %v; want 1", n, err)
	}
	msgs, _ := s.Chat(ctx, "lobby", 50)
	if len(msgs) != 1 || msgs[0].Body != "new line" || msgs[0].AuthorHandle != "ann" {
		t.Fatalf("msgs = %+v", msgs)
	}
	if _, err := s.Say(ctx, "lobby", m.ID, "   "); !errors.Is(err, ErrEmpty) {
		t.Fatalf("blank message: err = %v", err)
	}
}

// A board seeded by an earlier version for a meetup that is gone is dropped
// at start, memberships and all, but never if someone posted on it.
func TestRetiredBoardsAreDroppedUnlessPostedOn(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bbs.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.UpsertMember(ctx, Identity{ForgeUserID: 1, Email: "a@example.com", Name: "A"})
	if err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"women-who-go", "kept-old"} {
		if _, err := st.db.Exec(`INSERT INTO boards (slug, about, position) VALUES (?, '', 99)`, slug); err != nil {
			t.Fatal(err)
		}
	}
	has := func(st *Store, slug string) *Board {
		boards, err := st.Boards(ctx, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range boards {
			if b.Slug == slug {
				return b
			}
		}
		return nil
	}
	gone := has(st, "women-who-go")
	if err := st.SetJoined(ctx, gone.ID, m.ID, true); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if has(st, "women-who-go") != nil {
		t.Fatal("the retired board is still listed")
	}
	if has(st, "general") == nil || has(st, "kept-old") == nil {
		t.Fatal("other boards were removed too")
	}

	// With a thread on it, the same board survives a restart.
	old := retiredBoards
	retiredBoards = []string{"kept-old"}
	t.Cleanup(func() { retiredBoards = old })
	if _, err := st.CreateThread(ctx, has(st, "kept-old").ID, m.ID, "still here", KindDiscussion, "body"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if has(st, "kept-old") == nil {
		t.Fatal("a retired board with a thread on it was dropped")
	}
}

// A database made before a column existed gains it on the next start, and
// keeps its rows.
func TestOlderDatabaseGainsNewColumns(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bbs.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.UpsertMember(ctx, Identity{ForgeUserID: 1, Email: "ann@example.com", Name: "Ann"})
	if err != nil {
		t.Fatal(err)
	}
	// Put the table back the way the first release made it.
	if _, err := st.db.Exec(`ALTER TABLE members DROP COLUMN intro_off`); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st, err = Open(path)
	if err != nil {
		t.Fatalf("opening an older database: %v", err)
	}
	defer st.Close()
	got, err := st.Member(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Handle != m.Handle || got.IntroOff {
		t.Fatalf("member after upgrade = %+v", got)
	}
	if err := st.SaveProfile(ctx, m.ID, Profile{Handle: got.Handle, IntroOff: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.Member(ctx, m.ID); !got.IntroOff {
		t.Fatal("IntroOff was not saved")
	}
}

func TestReplyParents(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m, _ := st.UpsertMember(ctx, Identity{ForgeUserID: 1, Email: "ann@example.com", Name: "Ann"})
	boards, _ := st.Boards(ctx, m.ID)
	one, _ := st.CreateThread(ctx, boards[0].ID, m.ID, "One", KindDiscussion, "open one")
	two, _ := st.CreateThread(ctx, boards[0].ID, m.ID, "Two", KindDiscussion, "open two")

	a, err := st.Reply(ctx, one, 0, m.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.Reply(ctx, one, a, m.ID, "b answers a")
	if err != nil {
		t.Fatal(err)
	}
	posts, _ := st.Posts(ctx, m.ID, one)
	// Answering the opening post is the same as replying to the thread.
	c, err := st.Reply(ctx, one, posts[0].ID, m.ID, "c answers the opening post")
	if err != nil {
		t.Fatal(err)
	}
	posts, _ = st.Posts(ctx, m.ID, one)
	parents := map[int64]int64{}
	for _, p := range posts {
		parents[p.ID] = p.ParentID
	}
	if parents[a] != 0 || parents[b] != a || parents[c] != 0 {
		t.Fatalf("parents = %v (a=%d b=%d c=%d)", parents, a, b, c)
	}
	// A post in another thread, or one that does not exist, is refused.
	if _, err := st.Reply(ctx, two, a, m.ID, "wrong thread"); !errors.Is(err, ErrBadParent) {
		t.Fatalf("reply across threads: %v", err)
	}
	if _, err := st.Reply(ctx, one, 99999, m.ID, "no such post"); !errors.Is(err, ErrBadParent) {
		t.Fatalf("reply to a missing post: %v", err)
	}
}

func TestMentions(t *testing.T) {
	for _, c := range []struct {
		body, handle string
		want         bool
	}{
		{"hey @dana look", "dana", true},
		{"thanks @dana.", "dana", true},
		{"(@Dana)", "dana", true},
		{"@dana", "dana", true},
		{"ask @dana.w about it", "dana", false},
		{"ask @dana.w about it", "dana.w", true},
		{"ask @danaw", "dana", false},
		{"ask @dana-w", "dana", false},
		{"mail dana@example.com", "dana", false},
		{"@danab and then @dana", "dana", true},
		{"no handles here", "dana", false},
	} {
		if got := Mentions(c.body, c.handle); got != c.want {
			t.Errorf("Mentions(%q, %q) = %v, want %v", c.body, c.handle, got, c.want)
		}
	}
}

func TestFeedAndNotices(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	clock := time.Now()
	st.now = func() time.Time { return clock }
	ann, _ := st.UpsertMember(ctx, Identity{ForgeUserID: 1, Email: "ann@example.com", Name: "Ann"})
	bob, _ := st.UpsertMember(ctx, Identity{ForgeUserID: 2, Email: "bob@example.com", Name: "Bob"})
	boards, _ := st.Boards(ctx, ann.ID)
	general, ai := boards[0].ID, boards[1].ID

	mine, _ := st.CreateThread(ctx, general, ann.ID, "Ann's", KindDiscussion, "hello")
	clock = clock.Add(time.Minute)
	elsewhere, _ := st.CreateThread(ctx, ai, bob.ID, "On ai", KindDiscussion, "not on ann's boards, but hi @ann")

	// The feed holds joined boards only.
	feed, _ := st.Feed(ctx, ann.ID)
	if len(feed) != 1 || feed[0].ID != mine {
		t.Fatalf("feed = %d threads, want only the one in general", len(feed))
	}
	st.SetJoined(ctx, ai, ann.ID, true)
	if feed, _ = st.Feed(ctx, ann.ID); len(feed) != 2 || feed[0].ID != elsewhere {
		t.Fatalf("after joining ai the newer thread should lead the feed")
	}

	// A mention counts wherever it is; a reply on her thread counts; her
	// own posts do not.
	clock = clock.Add(time.Minute)
	reply, _ := st.Reply(ctx, mine, 0, bob.ID, "welcome")
	notes, err := st.Notices(ctx, ann)
	if err != nil {
		t.Fatal(err)
	}
	// Ann answers. Replying counts as having read the thread that far, so
	// the notices above were taken first.
	st.Reply(ctx, mine, reply, ann.ID, "thanks bob")
	if len(notes) != 2 {
		t.Fatalf("ann has %d notices, want 2", len(notes))
	}
	if n := notes[0]; n.PostID != reply || !n.OnMyThread || n.Mention || !n.Unread || n.ByHandle != "bob" || n.BoardSlug != "general" {
		t.Fatalf("reply notice = %+v", n)
	}
	if n := notes[1]; n.ThreadID != elsewhere || !n.Mention || n.OnMyThread {
		t.Fatalf("mention notice = %+v", n)
	}
	// Bob is told Ann answered his reply.
	if bn, _ := st.Notices(ctx, bob); len(bn) != 1 || !bn[0].ToMyReply || bn[0].OnMyThread {
		t.Fatalf("bob's notices = %+v", bn)
	}
	// Reading the thread clears it; a month on, it drops off.
	if notes, _ = st.Notices(ctx, ann); notes[0].Unread || !notes[1].Unread {
		t.Fatalf("after reading: %+v %+v", notes[0], notes[1])
	}
	clock = clock.Add(31 * 24 * time.Hour)
	if notes, _ = st.Notices(ctx, ann); len(notes) != 0 {
		t.Fatalf("%d notices survive past the window", len(notes))
	}
}

func TestThreadsStayInTheOrderTheyWereStarted(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	clock := time.Unix(1_800_000_000, 0)
	st.now = func() time.Time { return clock }
	m, err := st.UpsertMember(ctx, Identity{ForgeUserID: 1, Email: "a@example.com", Name: "Ann"})
	if err != nil {
		t.Fatal(err)
	}
	boards, _ := st.Boards(ctx, m.ID)
	var general *Board
	for _, b := range boards {
		if b.Slug == "general" {
			general = b
		}
	}
	older, _ := st.CreateThread(ctx, general.ID, m.ID, "older", KindDiscussion, "x")
	clock = clock.Add(time.Hour)
	newer, _ := st.CreateThread(ctx, general.ID, m.ID, "newer", KindDiscussion, "x")
	clock = clock.Add(time.Hour)
	if _, err := st.Reply(ctx, older, 0, m.ID, "a late reply"); err != nil {
		t.Fatal(err)
	}
	list, err := st.Threads(ctx, m.ID, general.ID)
	if err != nil {
		t.Fatal(err)
	}
	feed, err := st.Feed(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string][]*Thread{"board": list, "feed": feed} {
		if len(got) != 2 || got[0].ID != newer || got[1].ID != older {
			t.Fatalf("%s: a reply moved the older thread up", name)
		}
	}
}

// people makes members with the given handles, in order.
func people(t *testing.T, s *Store, names ...string) []*Member {
	t.Helper()
	var out []*Member
	for i, n := range names {
		m, err := s.UpsertMember(context.Background(), Identity{ForgeUserID: int64(100 + i), Email: n + "@example.com", Name: n})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestDeleteReply(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	m := people(t, s, "ann", "bob", "cy")
	ann, bob, cy := m[0], m[1], m[2]
	boards, _ := s.Boards(ctx, ann.ID)
	tid, err := s.CreateThread(ctx, boards[0].ID, ann.ID, "Title", KindDiscussion, "opening")
	if err != nil {
		t.Fatal(err)
	}
	first, _ := s.Reply(ctx, tid, 0, bob.ID, "bob's reply, naming @ann")
	under, _ := s.Reply(ctx, tid, first, cy.ID, "cy under bob")
	last, _ := s.Reply(ctx, tid, 0, bob.ID, "bob's last word")

	// Not yours, and you do not moderate: no.
	if _, _, err := s.DeletePost(ctx, last, cy); !errors.Is(err, ErrNotYours) {
		t.Fatalf("cy deleting bob's reply: %v, want ErrNotYours", err)
	}

	// Bob deletes his last reply. It is gone, the count drops, and nobody
	// is told the thread has something new.
	if err := s.MarkRead(ctx, tid, ann.ID); err != nil {
		t.Fatal(err)
	}
	gotThread, whole, err := s.DeletePost(ctx, last, bob)
	if err != nil || whole || gotThread != tid {
		t.Fatalf("delete = thread %d, whole %v, %v", gotThread, whole, err)
	}
	posts, _ := s.Posts(ctx, ann.ID, tid)
	if len(posts) != 3 || posts[2].ID != under {
		t.Fatalf("after deleting a leaf: %d posts", len(posts))
	}
	th, err := s.Thread(ctx, ann.ID, tid)
	if err != nil || th.Replies != 2 || th.Unread || th.LastPostID != under {
		t.Fatalf("thread = %+v, %v; want 2 replies, read, ending at cy's", th, err)
	}
	// Twice is not found.
	if _, _, err := s.DeletePost(ctx, last, bob); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleting again: %v", err)
	}

	// Bob deletes the reply cy answered. Its place is kept for cy's reply
	// to hang from, with nothing of bob's left in it.
	if _, _, err := s.DeletePost(ctx, first, bob); err != nil {
		t.Fatal(err)
	}
	posts, _ = s.Posts(ctx, ann.ID, tid)
	if len(posts) != 3 || !posts[1].Deleted || posts[1].Body != "" || posts[1].AuthorHandle != "" || posts[1].AuthorID != 0 {
		t.Fatalf("place holder = %+v", posts[1])
	}
	if posts[2].ParentID != first || posts[2].Deleted {
		t.Fatalf("cy's reply = %+v", posts[2])
	}
	if th, _ := s.Thread(ctx, ann.ID, tid); th.Replies != 1 {
		t.Fatalf("replies = %d, want 1", th.Replies)
	}
	// Ann was mentioned in it; that notice is gone with it.
	notes, _ := s.Notices(ctx, ann)
	for _, n := range notes {
		if n.PostID == first {
			t.Fatal("a deleted reply still notifies")
		}
	}
	// A deleted reply cannot be answered, marked helpful, or deleted by a
	// moderator a second time.
	if _, err := s.Reply(ctx, tid, first, ann.ID, "too late"); !errors.Is(err, ErrBadParent) {
		t.Fatalf("replying to a deleted reply: %v", err)
	}
	if err := s.ToggleHelpful(ctx, first, ann.ID); err == nil {
		t.Fatal("a deleted reply was marked helpful")
	}
	if ann.CanDelete(posts[1]) {
		t.Fatal("a place holder is offered for deleting")
	}

	// When cy's goes too, the place holder has nothing to hold.
	if _, _, err := s.DeletePost(ctx, under, cy); err != nil {
		t.Fatal(err)
	}
	if posts, _ = s.Posts(ctx, ann.ID, tid); len(posts) != 1 {
		t.Fatalf("%d posts left, want the opening one", len(posts))
	}
	// Nothing was removed from the database.
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM posts WHERE thread_id = ? AND deleted_by <> 0 AND body <> ''`, tid).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d deleted rows kept, %v; want 3", n, err)
	}
}

func TestDeleteThread(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	m := people(t, s, "ann", "bob")
	ann, bob := m[0], m[1]
	boards, _ := s.Boards(ctx, ann.ID)
	tid, _ := s.CreateThread(ctx, boards[0].ID, ann.ID, "Going away", KindDiscussion, "opening @bob")
	keep, _ := s.CreateThread(ctx, boards[0].ID, ann.ID, "Staying", KindDiscussion, "opening")
	if _, err := s.Reply(ctx, tid, 0, bob.ID, "a reply"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteThread(ctx, tid, bob); !errors.Is(err, ErrNotYours) {
		t.Fatalf("bob deleting ann's post: %v", err)
	}
	posts, _ := s.Posts(ctx, ann.ID, tid)
	_, whole, err := s.DeletePost(ctx, posts[0].ID, ann)
	if err != nil || !whole {
		t.Fatalf("deleting the opening post: whole %v, %v", whole, err)
	}
	if _, err := s.Thread(ctx, ann.ID, tid); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("a deleted thread can still be opened: %v", err)
	}
	for name, list := range map[string]func() ([]*Thread, error){
		"board": func() ([]*Thread, error) { return s.Threads(ctx, bob.ID, boards[0].ID) },
		"feed":  func() ([]*Thread, error) { return s.Feed(ctx, bob.ID) },
	} {
		got, err := list()
		if err != nil || len(got) != 1 || got[0].ID != keep {
			t.Errorf("%s lists %d threads, %v; want only the one that stayed", name, len(got), err)
		}
	}
	if notes, _ := s.Notices(ctx, bob); len(notes) != 0 {
		t.Errorf("bob is still told about a deleted post: %+v", notes[0])
	}
	// Bob had not read it; it no longer counts as unread on the board.
	after, _ := s.Boards(ctx, bob.ID)
	if after[0].Unread != 1 {
		t.Errorf("unread on the board = %d, want 1 (the one that stayed)", after[0].Unread)
	}
	if st, _ := s.Stats(ctx, ann.ID); st.Threads != 1 || st.Posts != 1 {
		t.Errorf("ann's stats = %+v, want one thread and one post", st)
	}
	if err := s.DeleteThread(ctx, tid, ann); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("deleting it twice: %v", err)
	}
}

func TestModerators(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	m := people(t, s, "ann", "bob", "cy")
	ann, bob, cy := m[0], m[1], m[2]
	boards, _ := s.Boards(ctx, ann.ID)
	tid, _ := s.CreateThread(ctx, boards[0].ID, ann.ID, "Spam", KindDiscussion, "buy things")

	// Only an admin makes a moderator, and an admin is forge-proxy's to name.
	if err := s.SetModerator(ctx, bob.ID, true, cy); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("cy making bob a moderator: %v", err)
	}
	if err := s.SetModerator(ctx, bob.ID, true, bob); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("bob making himself a moderator: %v", err)
	}
	admin, err := s.UpsertMember(ctx, Identity{ForgeUserID: 102, Email: "cy@example.com", Name: "cy", Roles: []string{"admin"}})
	if err != nil || !admin.IsAdmin() || !admin.CanModerate() {
		t.Fatalf("cy as admin = %+v, %v", admin, err)
	}
	if bob.CanModerate() {
		t.Fatal("bob moderates before anyone said so")
	}
	if err := s.SetModerator(ctx, bob.ID, true, admin); err != nil {
		t.Fatal(err)
	}
	bob, _ = s.Member(ctx, bob.ID)
	if !bob.Moderator || !bob.CanModerate() || bob.IsAdmin() {
		t.Fatalf("bob = %+v", bob)
	}
	// Signing in again, with whatever roles forge-proxy sends, keeps it.
	if again, err := s.UpsertMember(ctx, Identity{ForgeUserID: 101, Email: "bob@example.com", Name: "bob"}); err != nil || !again.Moderator {
		t.Fatalf("bob after signing in again = %+v, %v", again, err)
	}
	// A moderator deletes what is not theirs, and cannot make moderators.
	if err := s.DeleteThread(ctx, tid, bob); err != nil {
		t.Fatalf("a moderator deleting a post: %v", err)
	}
	if err := s.SetModerator(ctx, ann.ID, true, bob); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("a moderator making a moderator: %v", err)
	}
	// forge-proxy's moderator role counts too, without the flag.
	if r, _ := s.UpsertMember(ctx, Identity{ForgeUserID: 100, Email: "ann@example.com", Name: "ann", Roles: []string{"moderator"}}); !r.CanModerate() || r.Moderator {
		t.Fatalf("ann with the role = %+v", r)
	}
	// And it can be taken away, here and from the server's command line.
	if err := s.SetModerator(ctx, bob.ID, false, admin); err != nil {
		t.Fatal(err)
	}
	if bob, _ = s.Member(ctx, bob.ID); bob.CanModerate() {
		t.Fatal("bob still moderates")
	}
	if err := s.SetModeratorByHandle(ctx, "@Bob", true); err != nil {
		t.Fatal(err)
	}
	if bob, _ = s.Member(ctx, bob.ID); !bob.Moderator {
		t.Fatal("the command line did not make bob a moderator")
	}
	if err := s.SetModeratorByHandle(ctx, "nobody", true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("an unknown handle: %v", err)
	}
}

// A database from before deleting existed gets the columns, and what is in
// it is not deleted.
func TestOldDatabasesGainTheDeleteColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bbs.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ann := people(t, s, "ann")[0]
	boards, _ := s.Boards(ctx, ann.ID)
	tid, _ := s.CreateThread(ctx, boards[0].ID, ann.ID, "Old", KindDiscussion, "from before")
	for _, c := range []string{"posts DROP COLUMN deleted_at", "posts DROP COLUMN deleted_by", "threads DROP COLUMN deleted_at", "threads DROP COLUMN deleted_by", "members DROP COLUMN moderator"} {
		if _, err := s.db.Exec(`ALTER TABLE ` + c); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	th, err := s.Thread(ctx, ann.ID, tid)
	if err != nil || th.Title != "Old" {
		t.Fatalf("the old thread: %+v, %v", th, err)
	}
	if m, _ := s.Member(ctx, ann.ID); m.Moderator {
		t.Fatal("an old member came back a moderator")
	}
}
