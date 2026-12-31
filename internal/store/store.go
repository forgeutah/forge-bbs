// Package store is the SQLite persistence layer for forge-bbs: members,
// boards, threads, posts and chat messages.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ChatTTL is how long a chat message lives. Chat is the fast lane; anything
// worth keeping is turned into a thread.
const ChatTTL = 7 * 24 * time.Hour

// Store wraps the database handle. It is safe for concurrent use: SQLite is
// opened with a single connection, so writes serialise in database/sql.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS members (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    forge_user_id INTEGER NOT NULL UNIQUE,
    email         TEXT    NOT NULL,
    name          TEXT    NOT NULL,
    handle        TEXT    NOT NULL UNIQUE,
    avatar_url    TEXT    NOT NULL DEFAULT '',
    slack_user_id TEXT    NOT NULL DEFAULT '',
    roles         TEXT    NOT NULL DEFAULT '',
    helps         TEXT    NOT NULL DEFAULT '',
    learning      TEXT    NOT NULL DEFAULT '',
    open_mentor   INTEGER NOT NULL DEFAULT 0,
    open_pair     INTEGER NOT NULL DEFAULT 0,
    open_talk     INTEGER NOT NULL DEFAULT 0,
    onboarded     INTEGER NOT NULL DEFAULT 0,
    intro_off     INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS boards (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    slug        TEXT NOT NULL UNIQUE,
    about       TEXT NOT NULL DEFAULT '',
    position    INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS board_members (
    board_id  INTEGER NOT NULL REFERENCES boards(id) ON DELETE CASCADE,
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    PRIMARY KEY (board_id, member_id)
);
CREATE TABLE IF NOT EXISTS threads (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    board_id       INTEGER NOT NULL REFERENCES boards(id) ON DELETE CASCADE,
    author_id      INTEGER NOT NULL REFERENCES members(id),
    title          TEXT    NOT NULL,
    kind           TEXT    NOT NULL DEFAULT 'discussion',
    -- answer_post_id held the reply accepted as a question's answer, until
    -- accepting answers was taken out. Nothing reads or writes it now.
    answer_post_id INTEGER,
    created_at     INTEGER NOT NULL,
    last_post_at   INTEGER NOT NULL,
    last_post_id   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS threads_board ON threads(board_id, last_post_at DESC);
CREATE INDEX IF NOT EXISTS threads_board_created ON threads(board_id, created_at DESC);
CREATE TABLE IF NOT EXISTS posts (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    thread_id  INTEGER NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    author_id  INTEGER NOT NULL REFERENCES members(id),
    body       TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    parent_id  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS posts_thread ON posts(thread_id, id);
CREATE TABLE IF NOT EXISTS post_helpful (
    post_id   INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    PRIMARY KEY (post_id, member_id)
);
CREATE TABLE IF NOT EXISTS thread_reads (
    thread_id    INTEGER NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    member_id    INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    last_post_id INTEGER NOT NULL,
    PRIMARY KEY (thread_id, member_id)
);
CREATE TABLE IF NOT EXISTS chat_messages (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    room       TEXT    NOT NULL,
    author_id  INTEGER NOT NULL REFERENCES members(id),
    body       TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS chat_room ON chat_messages(room, id);
CREATE TABLE IF NOT EXISTS link_previews (
    url         TEXT    PRIMARY KEY,
    kind        TEXT    NOT NULL,
    title       TEXT    NOT NULL DEFAULT '',
    description TEXT    NOT NULL DEFAULT '',
    site        TEXT    NOT NULL DEFAULT '',
    image       TEXT    NOT NULL DEFAULT '',
    image_w     INTEGER NOT NULL DEFAULT 0,
    image_h     INTEGER NOT NULL DEFAULT 0,
    fetched_at  INTEGER NOT NULL
);
`

// seedBoards are created on first start. Meetup boards first, open boards after.
var seedBoards = []struct{ slug, about string }{
	{"general", "Everything else. Introductions live here"},
	{"ai", "AI Utah. Models, evals, agents, what works in production"},
	{"go", "Utah Go User Group. The language, tooling, and jobs"},
	{"data-eng", "Utah Data Engineering Meetup (UDEM). Pipelines and warehouses"},
	{"kubernetes", "Utah Kubernetes. Clusters, operators, platform teams"},
	{"leadership", "Engineering Leadership Utah. Managing, hiring, staff-plus"},
	{"st-george", "St George Developers. Southern Utah meetups and people"},
	{"hack-nights", "The Foundry Hack Nights. What to bring, what got built"},
}

// Open opens (creating if needed) the database at path and applies the schema.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("store: create data dir: %w", err)
		}
	}
	db, err := sql.Open(driverName, path)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	// One connection: every statement sees the same pragmas, :memory: works
	// in tests, and writes never collide.
	db.SetMaxOpenConns(1)
	for _, p := range []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA busy_timeout = 5000",
		"PRAGMA foreign_keys = ON",
		"PRAGMA synchronous = NORMAL",
	} {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, fmt.Errorf("store: %s: %w", p, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: schema: %w", err)
	}
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.seed(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// addedColumns are columns that joined a table after its first release.
// CREATE TABLE IF NOT EXISTS leaves an existing table as it is, so a
// database made by an older version gets them here.
var addedColumns = []struct{ table, column, def string }{
	{"members", "intro_off", "INTEGER NOT NULL DEFAULT 0"},
	{"posts", "parent_id", "INTEGER NOT NULL DEFAULT 0"},
	// Deleting hides: nothing a member wrote is ever removed from the
	// database. deleted_at is when, and deleted_by the member who did it.
	{"posts", "deleted_at", "INTEGER NOT NULL DEFAULT 0"},
	{"posts", "deleted_by", "INTEGER NOT NULL DEFAULT 0"},
	{"threads", "deleted_at", "INTEGER NOT NULL DEFAULT 0"},
	{"threads", "deleted_by", "INTEGER NOT NULL DEFAULT 0"},
	{"members", "moderator", "INTEGER NOT NULL DEFAULT 0"},
}

func (s *Store) migrate() error {
	for _, c := range addedColumns {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.column).Scan(&n); err != nil {
			return fmt.Errorf("store: inspect %s: %w", c.table, err)
		}
		if n > 0 {
			continue
		}
		if _, err := s.db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.column + ` ` + c.def); err != nil {
			return fmt.Errorf("store: add %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// retiredBoards were seeded by an earlier version for meetups that no
// longer exist. An existing database drops them at start, unless someone
// posted there: threads are permanent, so a board with any is left alone.
var retiredBoards = []string{"women-who-go"}

func (s *Store) seed() error {
	for _, slug := range retiredBoards {
		if _, err := s.db.Exec(`DELETE FROM boards WHERE slug = ?
			AND NOT EXISTS (SELECT 1 FROM threads t WHERE t.board_id = boards.id)`, slug); err != nil {
			return fmt.Errorf("store: retire board %s: %w", slug, err)
		}
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM boards`).Scan(&n); err != nil {
		return fmt.Errorf("store: count boards: %w", err)
	}
	if n > 0 {
		return nil
	}
	for i, b := range seedBoards {
		if _, err := s.db.Exec(`INSERT INTO boards (slug, about, position) VALUES (?, ?, ?)`, b.slug, b.about, i); err != nil {
			return fmt.Errorf("store: seed board %s: %w", b.slug, err)
		}
	}
	return nil
}

// ---------------------------------------------------------------- members

// Identity is what forge-proxy tells us about a connecting user.
type Identity struct {
	ForgeUserID int64
	Email       string
	Name        string
	AvatarURL   string
	SlackUserID string
	Roles       []string
}

// Member is a person on the BBS.
type Member struct {
	ID          int64
	ForgeUserID int64
	Email       string
	Name        string
	Handle      string
	Roles       []string
	Helps       string
	Learning    string
	OpenMentor  bool
	OpenPair    bool
	OpenTalk    bool
	Onboarded   bool
	// IntroOff is the member's choice to skip the login animation.
	IntroOff bool
	// Moderator is set here, by an admin, and lets the member delete
	// anyone's posts. See CanModerate.
	Moderator  bool
	CreatedAt  time.Time
	LastSeenAt time.Time
}

// IsAdmin reports whether the member carries the forge-proxy admin role.
func (m *Member) IsAdmin() bool {
	for _, r := range m.Roles {
		if r == "admin" {
			return true
		}
	}
	return false
}

// CanModerate reports whether the member may delete other people's posts:
// a moderator made here, or anyone forge-proxy calls an admin or a
// moderator.
func (m *Member) CanModerate() bool {
	if m.Moderator {
		return true
	}
	for _, r := range m.Roles {
		if r == "admin" || r == "moderator" {
			return true
		}
	}
	return false
}

// CanDelete reports whether the member may delete a post: their own, or
// anyone's if they moderate. A post already deleted cannot be deleted again.
func (m *Member) CanDelete(p *Post) bool {
	return p != nil && !p.Deleted && (p.AuthorID == m.ID || m.CanModerate())
}

const memberCols = `id, forge_user_id, email, name, handle, roles, helps, learning, open_mentor, open_pair, open_talk, onboarded, intro_off, moderator, created_at, last_seen_at`

type scanner interface{ Scan(dest ...any) error }

func scanMember(r scanner) (*Member, error) {
	var m Member
	var roles string
	var created, seen int64
	if err := r.Scan(&m.ID, &m.ForgeUserID, &m.Email, &m.Name, &m.Handle, &roles, &m.Helps, &m.Learning,
		&m.OpenMentor, &m.OpenPair, &m.OpenTalk, &m.Onboarded, &m.IntroOff, &m.Moderator, &created, &seen); err != nil {
		return nil, err
	}
	if roles != "" {
		m.Roles = strings.Split(roles, ",")
	}
	m.CreatedAt = time.Unix(created, 0)
	m.LastSeenAt = time.Unix(seen, 0)
	return &m, nil
}

var handleStrip = regexp.MustCompile(`[^a-z0-9._-]+`)

// HandleFrom derives a handle candidate from a display name or email.
func HandleFrom(name, email string) string {
	base := strings.ToLower(strings.TrimSpace(name))
	base = strings.ReplaceAll(base, " ", ".")
	base = handleStrip.ReplaceAllString(base, "")
	base = strings.Trim(base, "._-")
	if base == "" {
		local, _, _ := strings.Cut(strings.ToLower(email), "@")
		base = strings.Trim(handleStrip.ReplaceAllString(local, ""), "._-")
	}
	if base == "" {
		base = "member"
	}
	if len(base) > 20 {
		base = base[:20]
	}
	return base
}

// ValidHandle reports whether h is an acceptable handle.
func ValidHandle(h string) bool {
	return len(h) >= 2 && len(h) <= 20 && handleStrip.ReplaceAllString(h, "") == h
}

// UpsertMember creates the member on first sight and refreshes the fields
// forge-proxy owns (email, name, avatar, roles) on every connection. New
// members join the general board.
func (s *Store) UpsertMember(ctx context.Context, id Identity) (*Member, error) {
	if id.ForgeUserID == 0 {
		return nil, errors.New("store: identity has no forge user id")
	}
	now := s.now().Unix()
	roles := strings.Join(id.Roles, ",")
	name := strings.TrimSpace(id.Name)
	if name == "" {
		name, _, _ = strings.Cut(id.Email, "@")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var memberID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM members WHERE forge_user_id = ?`, id.ForgeUserID).Scan(&memberID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		base := HandleFrom(id.Name, id.Email)
		handle := base
		for i := 2; ; i++ {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE handle = ?`, handle).Scan(&exists); err != nil {
				return nil, err
			}
			if exists == 0 {
				break
			}
			handle = fmt.Sprintf("%s%d", base, i)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO members (forge_user_id, email, name, handle, avatar_url, slack_user_id, roles, created_at, last_seen_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id.ForgeUserID, id.Email, name, handle, id.AvatarURL, id.SlackUserID, roles, now, now)
		if err != nil {
			return nil, fmt.Errorf("store: insert member: %w", err)
		}
		memberID, _ = res.LastInsertId()
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO board_members (board_id, member_id)
			SELECT id, ? FROM boards WHERE slug = 'general'`, memberID); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE members SET email = ?, name = ?, avatar_url = ?, slack_user_id = ?, roles = ?, last_seen_at = ? WHERE id = ?`,
			id.Email, name, id.AvatarURL, id.SlackUserID, roles, now, memberID); err != nil {
			return nil, fmt.Errorf("store: update member: %w", err)
		}
	}
	m, err := scanMember(tx.QueryRowContext(ctx, `SELECT `+memberCols+` FROM members WHERE id = ?`, memberID))
	if err != nil {
		return nil, err
	}
	return m, tx.Commit()
}

// Profile is the part of a member they edit themselves.
type Profile struct {
	Handle     string
	Helps      string
	Learning   string
	OpenMentor bool
	OpenPair   bool
	OpenTalk   bool
	// IntroOff skips the login animation.
	IntroOff bool
}

// ErrHandleTaken is returned when another member already has the handle.
var ErrHandleTaken = errors.New("that handle is taken")

// ErrBadHandle is returned for handles outside a-z 0-9 . _ - or the wrong length.
var ErrBadHandle = errors.New("handles are 2 to 20 characters: a-z, 0-9, dot, dash, underscore")

// SaveProfile stores the member's own profile fields and marks them onboarded.
func (s *Store) SaveProfile(ctx context.Context, memberID int64, p Profile) error {
	p.Handle = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p.Handle), "@"))
	if !ValidHandle(p.Handle) {
		return ErrBadHandle
	}
	var other int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE handle = ? AND id <> ?`, p.Handle, memberID).Scan(&other); err != nil {
		return err
	}
	if other > 0 {
		return ErrHandleTaken
	}
	_, err := s.db.ExecContext(ctx, `UPDATE members SET handle = ?, helps = ?, learning = ?, open_mentor = ?, open_pair = ?, open_talk = ?, intro_off = ?, onboarded = 1 WHERE id = ?`,
		p.Handle, normTags(p.Helps), normTags(p.Learning), p.OpenMentor, p.OpenPair, p.OpenTalk, p.IntroOff, memberID)
	return err
}

// normTags tidies a comma-separated tag list: lower case, trimmed, no blanks.
func normTags(s string) string {
	var out []string
	for _, t := range strings.Split(s, ",") {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, ", ")
}

// Member returns one member by id.
func (s *Store) Member(ctx context.Context, id int64) (*Member, error) {
	return scanMember(s.db.QueryRowContext(ctx, `SELECT `+memberCols+` FROM members WHERE id = ?`, id))
}

// MemberByHandle returns the member with this handle, ignoring case.
// It returns sql.ErrNoRows when nobody has it.
func (s *Store) MemberByHandle(ctx context.Context, handle string) (*Member, error) {
	return scanMember(s.db.QueryRowContext(ctx, `SELECT `+memberCols+` FROM members WHERE handle = ?`, strings.ToLower(strings.TrimSpace(handle))))
}

// Members lists members whose handle, name, helps or learning contain filter.
func (s *Store) Members(ctx context.Context, filter string) ([]*Member, error) {
	like := "%" + strings.ToLower(strings.TrimSpace(filter)) + "%"
	rows, err := s.db.QueryContext(ctx, `SELECT `+memberCols+` FROM members
		WHERE lower(handle) LIKE ? OR lower(name) LIKE ? OR helps LIKE ? OR learning LIKE ?
		ORDER BY (helps LIKE ?) DESC, last_seen_at DESC LIMIT 500`, like, like, like, like, like)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Member
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MemberStats is the "lately" block on a profile.
type MemberStats struct {
	Threads int
	Posts   int
	Helpful int
	Boards  []string
}

// Stats returns activity counts for a member.
func (s *Store) Stats(ctx context.Context, memberID int64) (MemberStats, error) {
	var st MemberStats
	if err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM threads WHERE author_id = ?1 AND deleted_at = 0),
		(SELECT COUNT(*) FROM posts p JOIN threads t ON t.id = p.thread_id WHERE p.author_id = ?1 AND p.deleted_at = 0 AND t.deleted_at = 0),
		(SELECT COUNT(*) FROM post_helpful h JOIN posts p ON p.id = h.post_id JOIN threads t ON t.id = p.thread_id
		   WHERE p.author_id = ?1 AND p.deleted_at = 0 AND t.deleted_at = 0)`, memberID).
		Scan(&st.Threads, &st.Posts, &st.Helpful); err != nil {
		return st, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b.slug FROM boards b JOIN board_members bm ON bm.board_id = b.id WHERE bm.member_id = ? ORDER BY b.position`, memberID)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			return st, err
		}
		st.Boards = append(st.Boards, slug)
	}
	return st, rows.Err()
}

// ----------------------------------------------------------------- boards

// Board is a subject area. Threads live in boards; each board has a chat room.
type Board struct {
	ID      int64
	Slug    string
	About   string
	Joined  bool
	Members int
	Unread  int
	// LastPostAt is when anything was last posted on the board. Zero when
	// the board has no threads.
	LastPostAt time.Time
}

// Boards lists every board with the viewer's joined flag and unread thread count.
func (s *Store) Boards(ctx context.Context, viewerID int64) ([]*Board, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.id, b.slug, b.about,
		EXISTS(SELECT 1 FROM board_members bm WHERE bm.board_id = b.id AND bm.member_id = ?1),
		(SELECT COUNT(*) FROM board_members bm WHERE bm.board_id = b.id),
		(SELECT COUNT(*) FROM threads t LEFT JOIN thread_reads r ON r.thread_id = t.id AND r.member_id = ?1
		   WHERE t.board_id = b.id AND t.deleted_at = 0 AND COALESCE(r.last_post_id, 0) < t.last_post_id),
		COALESCE((SELECT MAX(t.last_post_at) FROM threads t WHERE t.board_id = b.id AND t.deleted_at = 0), 0)
		FROM boards b ORDER BY b.position, b.slug`, viewerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Board
	for rows.Next() {
		var b Board
		var last int64
		if err := rows.Scan(&b.ID, &b.Slug, &b.About, &b.Joined, &b.Members, &b.Unread, &last); err != nil {
			return nil, err
		}
		if last > 0 {
			b.LastPostAt = time.Unix(last, 0)
		}
		out = append(out, &b)
	}
	return out, rows.Err()
}

// SetJoined joins or leaves a board.
func (s *Store) SetJoined(ctx context.Context, boardID, memberID int64, joined bool) error {
	if joined {
		_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO board_members (board_id, member_id) VALUES (?, ?)`, boardID, memberID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM board_members WHERE board_id = ? AND member_id = ?`, boardID, memberID)
	return err
}

// ---------------------------------------------------------------- threads

// Thread kinds.
const (
	KindDiscussion = "discussion"
	KindQuestion   = "question"
	KindShow       = "show"
)

// Kinds is the cycle order used by the composer.
var Kinds = []string{KindDiscussion, KindQuestion, KindShow}

// Thread is a titled conversation on a board.
type Thread struct {
	ID           int64
	BoardID      int64
	BoardSlug    string
	AuthorID     int64
	AuthorHandle string
	Title        string
	Kind         string
	Replies      int
	Unread       bool
	CreatedAt    time.Time
	LastPostAt   time.Time
	LastPostID   int64
	// Body is what the opening post says.
	Body string
}

const threadSelect = `SELECT t.id, t.board_id, b.slug, t.author_id, m.handle, t.title, t.kind,
	(SELECT COUNT(*) FROM posts p WHERE p.thread_id = t.id AND p.deleted_at = 0) - 1,
	COALESCE(r.last_post_id, 0) < t.last_post_id, t.created_at, t.last_post_at, t.last_post_id,
	COALESCE((SELECT p.body FROM posts p WHERE p.thread_id = t.id ORDER BY p.id LIMIT 1), '')
	FROM threads t JOIN boards b ON b.id = t.board_id JOIN members m ON m.id = t.author_id
	LEFT JOIN thread_reads r ON r.thread_id = t.id AND r.member_id = ?1`

func scanThread(r scanner) (*Thread, error) {
	var t Thread
	var created, last int64
	if err := r.Scan(&t.ID, &t.BoardID, &t.BoardSlug, &t.AuthorID, &t.AuthorHandle, &t.Title, &t.Kind,
		&t.Replies, &t.Unread, &created, &last, &t.LastPostID, &t.Body); err != nil {
		return nil, err
	}
	t.CreatedAt, t.LastPostAt = time.Unix(created, 0), time.Unix(last, 0)
	return &t, nil
}

// Threads lists a board's threads, newest first. A reply does not move a
// thread: the order is by when each was started.
func (s *Store) Threads(ctx context.Context, viewerID, boardID int64) ([]*Thread, error) {
	rows, err := s.db.QueryContext(ctx, threadSelect+` WHERE t.board_id = ?2 AND t.deleted_at = 0 ORDER BY t.created_at DESC, t.id DESC LIMIT 200`, viewerID, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Feed lists the threads on every board the member has joined, newest first,
// by when each was started.
func (s *Store) Feed(ctx context.Context, viewerID int64) ([]*Thread, error) {
	rows, err := s.db.QueryContext(ctx, threadSelect+` WHERE EXISTS
		(SELECT 1 FROM board_members bm WHERE bm.board_id = t.board_id AND bm.member_id = ?1)
		AND t.deleted_at = 0
		ORDER BY t.created_at DESC, t.id DESC LIMIT 200`, viewerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Notice is one post that concerns a member: someone answered a thread they
// started or a reply they wrote, or mentioned them by handle.
type Notice struct {
	PostID      int64
	ThreadID    int64
	ThreadTitle string
	BoardID     int64
	BoardSlug   string
	ByHandle    string
	At          time.Time
	// Why it concerns them. More than one can be true.
	OnMyThread bool
	ToMyReply  bool
	Mention    bool
	// Unread is true until the member has opened the thread past this post.
	Unread bool
}

// noticeWindow is how far back notices go. Older ones drop off, read or not.
const noticeWindow = 30 * 24 * time.Hour

// Notices lists the posts that concern a member, newest first: replies on
// their threads, replies to their own replies, and posts that mention
// @handle. Their own posts never count. Nothing is stored for this: it is
// read from the posts, and "unread" is the same mark threads already keep.
func (s *Store) Notices(ctx context.Context, me *Member) ([]*Notice, error) {
	at := "@" + strings.ToLower(me.Handle)
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, t.id, t.title, b.id, b.slug, m.handle, p.created_at,
		t.author_id = ?1, COALESCE(pp.author_id, 0) = ?1, p.body,
		p.id > COALESCE(r.last_post_id, 0)
		FROM posts p
		JOIN threads t ON t.id = p.thread_id
		JOIN boards b ON b.id = t.board_id
		JOIN members m ON m.id = p.author_id
		LEFT JOIN posts pp ON pp.id = p.parent_id
		LEFT JOIN thread_reads r ON r.thread_id = t.id AND r.member_id = ?1
		WHERE p.author_id <> ?1 AND p.created_at >= ?2 AND p.deleted_at = 0 AND t.deleted_at = 0
		  AND (t.author_id = ?1 OR pp.author_id = ?1 OR instr(lower(p.body), ?3) > 0)
		ORDER BY p.id DESC LIMIT 300`, me.ID, s.now().Add(-noticeWindow).Unix(), at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Notice
	for rows.Next() {
		var n Notice
		var created int64
		var body string
		if err := rows.Scan(&n.PostID, &n.ThreadID, &n.ThreadTitle, &n.BoardID, &n.BoardSlug, &n.ByHandle, &created,
			&n.OnMyThread, &n.ToMyReply, &body, &n.Unread); err != nil {
			return nil, err
		}
		n.At = time.Unix(created, 0)
		// The query matches "@dan" inside "@dana"; this is the exact test.
		n.Mention = Mentions(body, me.Handle)
		if n.OnMyThread || n.ToMyReply || n.Mention {
			out = append(out, &n)
		}
	}
	return out, rows.Err()
}

// Mentions reports whether body mentions the handle as @handle. The match
// ignores case and must end where the handle ends: "@dan" is not a mention
// of "dana", and "thanks @dana." is one of "dana".
func Mentions(body, handle string) bool {
	body, at := strings.ToLower(body), "@"+strings.ToLower(handle)
	for from := 0; ; {
		i := strings.Index(body[from:], at)
		if i < 0 {
			return false
		}
		end := from + i + len(at)
		rest := body[end:]
		isHandle := func(c byte) bool {
			return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
		}
		switch {
		case rest == "":
			return true
		case isHandle(rest[0]):
			// A longer handle that starts the same way.
		case rest[0] == '.' && len(rest) > 1 && isHandle(rest[1]):
			// A dot inside a longer handle, as in @dana.w.
		default:
			return true
		}
		from = end
	}
}

// Thread returns one thread.
func (s *Store) Thread(ctx context.Context, viewerID, threadID int64) (*Thread, error) {
	return scanThread(s.db.QueryRowContext(ctx, threadSelect+` WHERE t.id = ?2 AND t.deleted_at = 0`, viewerID, threadID))
}

// ErrEmpty is returned when a title or body is blank.
var ErrEmpty = errors.New("nothing to post")

// CreateThread starts a thread with its first post and returns the thread id.
func (s *Store) CreateThread(ctx context.Context, boardID, authorID int64, title, kind, body string) (int64, error) {
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	if title == "" || body == "" {
		return 0, ErrEmpty
	}
	switch kind {
	case KindDiscussion, KindQuestion, KindShow:
	default:
		kind = KindDiscussion
	}
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO threads (board_id, author_id, title, kind, created_at, last_post_at) VALUES (?, ?, ?, ?, ?, ?)`,
		boardID, authorID, title, kind, now, now)
	if err != nil {
		return 0, fmt.Errorf("store: insert thread: %w", err)
	}
	threadID, _ := res.LastInsertId()
	res, err = tx.ExecContext(ctx, `INSERT INTO posts (thread_id, author_id, body, created_at) VALUES (?, ?, ?, ?)`, threadID, authorID, body, now)
	if err != nil {
		return 0, fmt.Errorf("store: insert first post: %w", err)
	}
	postID, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `UPDATE threads SET last_post_id = ? WHERE id = ?`, postID, threadID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO thread_reads (thread_id, member_id, last_post_id) VALUES (?, ?, ?)`, threadID, authorID, postID); err != nil {
		return 0, err
	}
	return threadID, tx.Commit()
}

// Post is one message in a thread. The first post is the thread's opener.
type Post struct {
	ID       int64
	ThreadID int64
	// ParentID is the reply this post answers. Zero for the opening post
	// and for a reply to the thread itself.
	ParentID     int64
	AuthorID     int64
	AuthorHandle string
	AuthorHelps  string
	Body         string
	Helpful      int
	MarkedByMe   bool
	CreatedAt    time.Time
	// Deleted is set for a reply that was deleted but still has replies
	// under it, which need something to hang from. Nothing of it is left
	// but its place: no body, and no author.
	Deleted bool
}

// Posts returns a thread's posts, oldest first. A deleted reply is left out,
// unless replies to it are still there: then it comes back as an empty
// place holder, marked Deleted.
func (s *Store) Posts(ctx context.Context, viewerID, threadID int64) ([]*Post, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.thread_id, p.author_id, m.handle, m.helps, p.body,
		(SELECT COUNT(*) FROM post_helpful h WHERE h.post_id = p.id),
		EXISTS(SELECT 1 FROM post_helpful h WHERE h.post_id = p.id AND h.member_id = ?1),
		p.created_at, p.parent_id, p.deleted_at <> 0
		FROM posts p JOIN members m ON m.id = p.author_id WHERE p.thread_id = ?2 ORDER BY p.id`, viewerID, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Post
	for rows.Next() {
		var p Post
		var created int64
		if err := rows.Scan(&p.ID, &p.ThreadID, &p.AuthorID, &p.AuthorHandle, &p.AuthorHelps, &p.Body, &p.Helpful, &p.MarkedByMe, &created, &p.ParentID, &p.Deleted); err != nil {
			return nil, err
		}
		p.CreatedAt = time.Unix(created, 0)
		if p.Deleted {
			// What it said and who said it stay in the database, and go
			// no further than this.
			p.AuthorID, p.AuthorHandle, p.AuthorHelps, p.Body, p.Helpful, p.MarkedByMe = 0, "", "", "", 0, false
		}
		out = append(out, &p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return withoutDeadEnds(out), nil
}

// withoutDeadEnds drops each deleted post that nothing live is under.
// Replies come after what they answer, so one pass from the newest back
// knows, by the time it reaches a post, whether anything under it is kept.
func withoutDeadEnds(posts []*Post) []*Post {
	holds := make(map[int64]bool, len(posts))
	keep := make([]bool, len(posts))
	for i := len(posts) - 1; i >= 0; i-- {
		p := posts[i]
		keep[i] = !p.Deleted || holds[p.ID]
		if keep[i] {
			holds[p.ParentID] = true
		}
	}
	out := posts[:0]
	for i, p := range posts {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
}

// ErrBadParent is returned by Reply when the post being answered is not in
// the thread.
var ErrBadParent = errors.New("that reply belongs to another post")

// Reply adds a post to a thread and returns its id. parentID is the reply
// being answered, or zero to reply to the thread itself.
func (s *Store) Reply(ctx context.Context, threadID, parentID, authorID int64, body string) (int64, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return 0, ErrEmpty
	}
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if parentID != 0 {
		var parentThread, opening int64
		err := tx.QueryRowContext(ctx, `SELECT p.thread_id, (SELECT MIN(id) FROM posts WHERE thread_id = p.thread_id)
			FROM posts p WHERE p.id = ? AND p.deleted_at = 0`, parentID).Scan(&parentThread, &opening)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && parentThread != threadID) {
			return 0, ErrBadParent
		}
		if err != nil {
			return 0, err
		}
		// Answering the opening post is replying to the thread.
		if parentID == opening {
			parentID = 0
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO posts (thread_id, author_id, body, created_at, parent_id) VALUES (?, ?, ?, ?, ?)`, threadID, authorID, body, now, parentID)
	if err != nil {
		return 0, fmt.Errorf("store: insert reply: %w", err)
	}
	postID, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `UPDATE threads SET last_post_at = ?, last_post_id = ? WHERE id = ?`, now, postID, threadID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO thread_reads (thread_id, member_id, last_post_id) VALUES (?, ?, ?)`, threadID, authorID, postID); err != nil {
		return 0, err
	}
	return postID, tx.Commit()
}

// MarkRead records that the member has seen the thread up to its latest post.
func (s *Store) MarkRead(ctx context.Context, threadID, memberID int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO thread_reads (thread_id, member_id, last_post_id)
		SELECT id, ?, last_post_id FROM threads WHERE id = ?`, memberID, threadID)
	return err
}

// MarkBoardRead marks every thread on one board read for the member, or on
// every board when boardID is zero.
func (s *Store) MarkBoardRead(ctx context.Context, boardID, memberID int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO thread_reads (thread_id, member_id, last_post_id)
		SELECT id, ?1, last_post_id FROM threads WHERE ?2 = 0 OR board_id = ?2`, memberID, boardID)
	return err
}

// ToggleHelpful flips the member's helpful mark on a post. You cannot mark
// your own post.
func (s *Store) ToggleHelpful(ctx context.Context, postID, memberID int64) error {
	var author int64
	if err := s.db.QueryRowContext(ctx, `SELECT author_id FROM posts WHERE id = ? AND deleted_at = 0`, postID).Scan(&author); err != nil {
		return err
	}
	if author == memberID {
		return errors.New("you cannot mark your own post helpful")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM post_helpful WHERE post_id = ? AND member_id = ?`, postID, memberID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO post_helpful (post_id, member_id) VALUES (?, ?)`, postID, memberID)
	return err
}

// ErrNotYours is returned when a member tries to delete what they did not
// write and may not moderate.
var ErrNotYours = errors.New("only the person who wrote it, or a moderator, can delete it")

// DeletePost deletes a post for the member by, who must have written it or
// be a moderator. Deleting the opening post deletes the whole thread, its
// replies with it, and whole says so. It returns the thread the post was in.
//
// Nothing is removed from the database: the rows are marked, with who did
// it and when, and every query leaves them out. It returns sql.ErrNoRows
// when there is no such post, or it is already deleted.
func (s *Store) DeletePost(ctx context.Context, postID int64, by *Member) (threadID int64, whole bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	var author, opening int64
	if err := tx.QueryRowContext(ctx, `SELECT p.thread_id, p.author_id, (SELECT MIN(id) FROM posts WHERE thread_id = p.thread_id)
		FROM posts p JOIN threads t ON t.id = p.thread_id
		WHERE p.id = ? AND p.deleted_at = 0 AND t.deleted_at = 0`, postID).Scan(&threadID, &author, &opening); err != nil {
		return 0, false, err
	}
	if author != by.ID && !by.CanModerate() {
		return threadID, false, ErrNotYours
	}
	now := s.now().Unix()
	if postID == opening {
		if _, err := tx.ExecContext(ctx, `UPDATE threads SET deleted_at = ?, deleted_by = ? WHERE id = ?`, now, by.ID, threadID); err != nil {
			return 0, false, err
		}
		return threadID, true, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE posts SET deleted_at = ?, deleted_by = ? WHERE id = ?`, now, by.ID, postID); err != nil {
		return 0, false, err
	}
	// The thread's latest post is what "unread" is measured against. If
	// that was the one deleted, step back to the latest that is left, so
	// nobody is told there is something new when there is not.
	if _, err := tx.ExecContext(ctx, `UPDATE threads SET
		last_post_id = (SELECT MAX(id) FROM posts WHERE thread_id = ?1 AND deleted_at = 0),
		last_post_at = (SELECT created_at FROM posts WHERE thread_id = ?1 AND deleted_at = 0 ORDER BY id DESC LIMIT 1)
		WHERE id = ?1`, threadID); err != nil {
		return 0, false, err
	}
	return threadID, false, tx.Commit()
}

// DeleteThread deletes a thread and everything in it, for its author or a
// moderator: DeletePost on its opening post.
func (s *Store) DeleteThread(ctx context.Context, threadID int64, by *Member) error {
	var opening int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MIN(p.id), 0) FROM posts p JOIN threads t ON t.id = p.thread_id
		WHERE t.id = ? AND t.deleted_at = 0`, threadID).Scan(&opening); err != nil {
		return err
	}
	if opening == 0 {
		return sql.ErrNoRows
	}
	_, _, err := s.DeletePost(ctx, opening, by)
	return err
}

// ErrNotAdmin is returned when someone who is not an admin tries to make or
// unmake a moderator.
var ErrNotAdmin = errors.New("only an admin can make someone a moderator")

// SetModerator makes a member a moderator, or stops them being one. by must
// be an admin: the admin role is forge-proxy's to give, so there is always
// someone outside the BBS who decides who can do this.
func (s *Store) SetModerator(ctx context.Context, memberID int64, on bool, by *Member) error {
	if by == nil || !by.IsAdmin() {
		return ErrNotAdmin
	}
	return s.setModerator(ctx, memberID, on)
}

// SetModeratorByHandle is SetModerator from the command line on the server,
// where being able to run the command is the authority.
func (s *Store) SetModeratorByHandle(ctx context.Context, handle string, on bool) error {
	m, err := s.MemberByHandle(ctx, strings.TrimPrefix(handle, "@"))
	if err != nil {
		return err
	}
	return s.setModerator(ctx, m.ID, on)
}

func (s *Store) setModerator(ctx context.Context, memberID int64, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE members SET moderator = ? WHERE id = ?`, on, memberID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ------------------------------------------------------------------- chat

// ChatMessage is one line in a room.
type ChatMessage struct {
	ID           int64
	Room         string
	AuthorID     int64
	AuthorHandle string
	Body         string
	CreatedAt    time.Time
}

// Say posts a chat message and returns it.
func (s *Store) Say(ctx context.Context, room string, authorID int64, body string) (*ChatMessage, error) {
	body = strings.TrimSpace(strings.ReplaceAll(body, "\n", " "))
	if body == "" {
		return nil, ErrEmpty
	}
	if len(body) > 2000 {
		body = body[:2000]
	}
	now := s.now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO chat_messages (room, author_id, body, created_at) VALUES (?, ?, ?, ?)`, room, authorID, body, now.Unix())
	if err != nil {
		return nil, fmt.Errorf("store: insert chat: %w", err)
	}
	id, _ := res.LastInsertId()
	var handle string
	if err := s.db.QueryRowContext(ctx, `SELECT handle FROM members WHERE id = ?`, authorID).Scan(&handle); err != nil {
		return nil, err
	}
	return &ChatMessage{ID: id, Room: room, AuthorID: authorID, AuthorHandle: handle, Body: body, CreatedAt: now}, nil
}

// Chat returns the most recent messages in a room, oldest first.
func (s *Store) Chat(ctx context.Context, room string, limit int) ([]*ChatMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (SELECT c.id, c.room, c.author_id, m.handle, c.body, c.created_at
		FROM chat_messages c JOIN members m ON m.id = c.author_id WHERE c.room = ? ORDER BY c.id DESC LIMIT ?) ORDER BY id`, room, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*ChatMessage
	for rows.Next() {
		var c ChatMessage
		var created int64
		if err := rows.Scan(&c.ID, &c.Room, &c.AuthorID, &c.AuthorHandle, &c.Body, &created); err != nil {
			return nil, err
		}
		c.CreatedAt = time.Unix(created, 0)
		out = append(out, &c)
	}
	return out, rows.Err()
}

// ExpireChat deletes chat older than ChatTTL and reports how many rows went.
func (s *Store) ExpireChat(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_messages WHERE created_at < ?`, s.now().Add(-ChatTTL).Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Kinds of link preview.
const (
	// PreviewImage is a link to a picture: Image is a copy of it.
	PreviewImage = "image"
	// PreviewPage is a link to a page that says what it is: a title, and
	// often a description and a picture.
	PreviewPage = "page"
	// PreviewNone is a link that was looked at and has nothing to show, or
	// could not be read. It is kept so the link is not fetched every time
	// someone opens the post.
	PreviewNone = "none"
)

// Preview is what was found at a link in a post. Previews are keyed on the
// address alone, so a link posted twice is fetched once.
type Preview struct {
	URL  string
	Kind string
	// Title, Description and Site are set for a page. They are plain text.
	Title       string
	Description string
	Site        string
	// Image names the stored picture, in the preview package's directory:
	// the picture itself for an image, the page's own picture for a page.
	// Empty when there is none. ImageW and ImageH are its size in pixels.
	Image     string
	ImageW    int
	ImageH    int
	FetchedAt time.Time
}

// Previews returns what is known about each of the addresses. An address
// nobody has fetched yet is not in the result.
func (s *Store) Previews(ctx context.Context, urls []string) (map[string]*Preview, error) {
	out := make(map[string]*Preview, len(urls))
	// In batches, to stay well inside SQLite's limit on parameters.
	for len(urls) > 0 {
		n := min(len(urls), 200)
		args := make([]any, n)
		for i, u := range urls[:n] {
			args[i] = u
		}
		urls = urls[n:]
		rows, err := s.db.QueryContext(ctx, `SELECT url, kind, title, description, site, image, image_w, image_h, fetched_at
			FROM link_previews WHERE url IN (?`+strings.Repeat(",?", n-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p Preview
			var at int64
			if err := rows.Scan(&p.URL, &p.Kind, &p.Title, &p.Description, &p.Site, &p.Image, &p.ImageW, &p.ImageH, &at); err != nil {
				rows.Close()
				return nil, err
			}
			p.FetchedAt = time.Unix(at, 0)
			out[p.URL] = &p
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SavePreview records what was found at an address, replacing what was
// known before. FetchedAt is set to now.
func (s *Store) SavePreview(ctx context.Context, p *Preview) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO link_previews (url, kind, title, description, site, image, image_w, image_h, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(url) DO UPDATE SET kind = excluded.kind, title = excluded.title, description = excluded.description,
			site = excluded.site, image = excluded.image, image_w = excluded.image_w, image_h = excluded.image_h,
			fetched_at = excluded.fetched_at`,
		p.URL, p.Kind, p.Title, p.Description, p.Site, p.Image, p.ImageW, p.ImageH, s.now().Unix())
	return err
}

// ForgetEmptyPreviews drops what is remembered about links that had nothing
// to show, so each is looked at again the next time its post is opened. It
// returns how many there were.
func (s *Store) ForgetEmptyPreviews(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM link_previews WHERE kind = ?`, PreviewNone)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
