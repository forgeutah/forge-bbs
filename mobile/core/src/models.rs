//! What the API answers with.
//!
//! Each type here reads one shape from `internal/web/api_wire.go` on the
//! server, field for field: change the two together. Times are Unix
//! seconds. A thread is what the screens call a post, and a post is one
//! message in it.
//!
//! A value this version has not heard of (a new kind of thread, a new kind
//! of span) reads as the plainest one, so an older app keeps working
//! against a newer server.

use serde::Deserialize;

/// A person on the BBS.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Member {
    pub id: i64,
    pub handle: String,
    pub name: String,
    /// What they can help with.
    pub helps: Vec<String>,
    /// What they are learning.
    pub learning: Vec<String>,
    /// The open-to switches in words: "mentor · pair · talk".
    pub open_to: String,
    pub open_mentor: bool,
    pub open_pair: bool,
    pub open_talk: bool,
    pub admin: bool,
    pub online: bool,
    pub joined_at: i64,
    pub last_seen_at: i64,
}

/// The part of a member they edit themselves. `helps` and `learning` are
/// comma-separated, as typed.
#[derive(Debug, Clone, PartialEq, uniffi::Record)]
pub struct ProfileEdit {
    pub handle: String,
    pub helps: String,
    pub learning: String,
    pub open_mentor: bool,
    pub open_pair: bool,
    pub open_talk: bool,
}

/// What to load first and after anything changes: who the member is, and
/// the counts every screen shows.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Home {
    pub member: Member,
    /// False until the member has saved their profile once: show them the
    /// welcome step.
    pub onboarded: bool,
    pub feed_unread: u32,
    pub note_unread: u32,
    /// How many members are here now.
    pub online: u32,
    pub rooms: Vec<Room>,
}

/// A subject area. Threads live in boards, and a joined board has a room.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Board {
    pub id: i64,
    pub slug: String,
    pub about: String,
    pub joined: bool,
    pub members: u32,
    pub unread: u32,
    /// 0 for a board nobody has posted on.
    pub last_post_at: i64,
}

/// What kind of thread it is.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, uniffi::Enum)]
#[serde(rename_all = "lowercase")]
pub enum ThreadKind {
    Question,
    Show,
    #[serde(other)]
    Discussion,
}

impl ThreadKind {
    pub(crate) fn wire(self) -> &'static str {
        match self {
            ThreadKind::Discussion => "discussion",
            ThreadKind::Question => "question",
            ThreadKind::Show => "show",
        }
    }
}

/// The one thing a list says about a thread first.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, uniffi::Enum)]
#[serde(rename_all = "lowercase")]
pub enum Mark {
    New,
    Answered,
    Question,
    Show,
    #[serde(other)]
    Plain,
}

/// A thread as a list shows it.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct ThreadSummary {
    pub id: i64,
    /// The slug of the board it is on.
    pub board: String,
    pub title: String,
    pub kind: ThreadKind,
    /// The handle of who started it.
    pub author: String,
    pub replies: u32,
    pub unread: bool,
    pub answered: bool,
    pub mark: Mark,
    /// The line under the title: "@mia · needs an answer · 3 replies".
    pub meta: String,
    pub created_at: i64,
    pub last_post_at: i64,
}

/// A board and its threads, newest first.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct BoardPage {
    pub board: Board,
    pub threads: Vec<ThreadSummary>,
}

/// One row of notifications: everything that happened for the member in
/// one thread.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Notice {
    pub thread_id: i64,
    /// Where to land on opening: the oldest unread post, or the newest.
    pub post_id: i64,
    pub title: String,
    pub board: String,
    /// "2 replies, 1 mention · @sam and @jo".
    pub summary: String,
    pub unread: u32,
    pub at: i64,
}

/// Notifications in the order to show them: a board's rows together,
/// boards by their newest.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Notices {
    pub unread: u32,
    pub rows: Vec<Notice>,
}

/// What a run of text is.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, uniffi::Enum)]
#[serde(rename_all = "lowercase")]
pub enum SpanKind {
    Link,
    Mention,
    #[serde(other)]
    Text,
}

/// A run of text: plain, a link or an @handle.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Span {
    pub kind: SpanKind,
    /// What to show. For a mention it includes the @.
    pub text: String,
    /// A link's address, or the handle a mention names. Empty for text.
    #[serde(default)]
    pub target: String,
}

/// A part of a post's body: a run of text (`spans`), or a block of code
/// (`text`, to be shown in a fixed-width face exactly as it is).
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Block {
    pub code: bool,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub spans: Vec<Span>,
}

/// One message in a thread. The first is the opening post.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Post {
    pub id: i64,
    /// The reply this one answers. 0 for the opening post and for a reply
    /// to the thread itself.
    pub parent_id: i64,
    pub author: String,
    /// What the author can help with, as one line.
    pub author_helps: String,
    /// What was typed. `blocks` is the same thing, read.
    pub body: String,
    pub blocks: Vec<Block>,
    /// How many members marked it helpful.
    pub helpful: u32,
    pub marked_by_me: bool,
    /// How far it is nested: 0 for the opening post, 1 for a reply to the
    /// thread, and so on. Not capped: cap the indent on screen.
    pub depth: u32,
    pub opening: bool,
    /// The accepted answer.
    pub answer: bool,
    pub mine: bool,
    pub created_at: i64,
}

/// Someone who has written in a thread.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Participant {
    pub handle: String,
    pub helps: String,
}

/// A thread with its posts in reading order: the opening post, then each
/// reply followed at once by the replies to it.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct ThreadPage {
    pub thread: ThreadSummary,
    /// Whether this member may accept an answer here.
    pub can_accept: bool,
    pub posts: Vec<Post>,
    pub people: Vec<Participant>,
}

/// A chat room: the lobby, or a joined board's.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Room {
    /// What the API calls the room: "lobby", or the board's slug. Pass this
    /// to [`crate::Client::chat`] and [`crate::Client::say`].
    pub name: String,
    /// What a live event calls it: "lobby", or "board:<slug>".
    pub key: String,
    pub label: String,
    /// Where "make this a post" puts the post.
    pub board: String,
}

/// The member's rooms and who is here.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Rooms {
    pub rooms: Vec<Room>,
    /// Handles, sorted.
    pub online: Vec<String>,
}

/// One line in a room.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct ChatMessage {
    pub id: i64,
    pub author: String,
    pub body: String,
    /// `body` with its links and mentions picked out.
    pub spans: Vec<Span>,
    pub mine: bool,
    pub created_at: i64,
}

/// A room's messages, oldest first.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Chat {
    pub room: Room,
    pub messages: Vec<ChatMessage>,
    pub online: Vec<String>,
}

/// The start of a post, made from chat messages. Nothing is saved yet.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct Draft {
    pub board: String,
    pub title: String,
    pub body: String,
}

/// The people directory.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct People {
    pub query: String,
    pub people: Vec<Member>,
    /// What the member is learning, and how many people could help with it
    /// and would mentor. Only for an unfiltered list.
    pub learning: Vec<String>,
    pub helpers: u32,
    pub mentors: u32,
}

/// The "lately" block on a profile.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct MemberStats {
    pub threads: u32,
    pub posts: u32,
    pub helpful: u32,
    /// The boards they have joined.
    pub boards: Vec<String>,
}

/// One person's page.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct PersonPage {
    pub member: Member,
    pub stats: MemberStats,
    pub is_me: bool,
}

/// Who an @ could mean.
#[derive(Debug, Clone, PartialEq, Deserialize, uniffi::Record)]
pub struct HandleMatch {
    pub handle: String,
    pub name: String,
}

/// What to mark read.
#[derive(Debug, Clone, PartialEq, Eq, uniffi::Enum)]
pub enum ReadScope {
    /// Every thread on the boards the member has joined.
    Feed,
    /// Every thread with a notification waiting.
    Notifications,
    /// One board.
    Board { slug: String },
    /// Every board, joined or not.
    All,
}

/// Where an @ is being typed, so the people already there are offered
/// first.
#[derive(Debug, Clone, PartialEq, Eq, uniffi::Enum)]
pub enum MentionScope {
    Anywhere,
    Thread {
        id: i64,
    },
    /// `name` is [`Room::name`].
    Room {
        name: String,
    },
}

// Shapes that only wrap a list or an id.

#[derive(Deserialize)]
pub(crate) struct ThreadsWire {
    pub threads: Vec<ThreadSummary>,
}

#[derive(Deserialize)]
pub(crate) struct BoardsWire {
    pub boards: Vec<Board>,
}

#[derive(Deserialize)]
pub(crate) struct CreatedWire {
    pub id: i64,
}

#[derive(Deserialize)]
pub(crate) struct ErrorWire {
    #[serde(default)]
    pub error: String,
    #[serde(default)]
    pub message: String,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_newer_server_does_not_break_an_older_app() {
        // An unknown kind, mark and span kind, and a field this version
        // does not know.
        let raw = r#"{
            "id": 7, "board": "go", "title": "t", "kind": "poll", "author": "mia",
            "replies": 2, "unread": false, "answered": false, "mark": "pinned",
            "meta": "@mia · 2 replies", "created_at": 1, "last_post_at": 2,
            "reactions": {"fire": 3}
        }"#;
        let t: ThreadSummary = serde_json::from_str(raw).unwrap();
        assert_eq!(t.kind, ThreadKind::Discussion);
        assert_eq!(t.mark, Mark::Plain);

        let s: Span = serde_json::from_str(r#"{"kind": "emoji", "text": ":fire:"}"#).unwrap();
        assert_eq!(s.kind, SpanKind::Text);
        assert_eq!(s.target, "");
    }

    #[test]
    fn a_code_block_has_no_spans_and_a_text_block_no_text() {
        let blocks: Vec<Block> = serde_json::from_str(
            r#"[{"code": false, "spans": [{"kind": "mention", "text": "@Mia", "target": "mia"}]},
                {"code": true, "text": "go mod vendor"},
                {"code": true}]"#,
        )
        .unwrap();
        assert_eq!(blocks[0].spans[0].kind, SpanKind::Mention);
        assert!(blocks[1].code && blocks[1].spans.is_empty());
        assert_eq!(blocks[2].text, "");
    }
}
