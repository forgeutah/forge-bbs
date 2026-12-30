//! The client against a real forge-bbs in dev mode.
//!
//! `scripts/test-core.sh` starts a server on an empty database and runs
//! this with `FORGE_BBS_TEST_URL` pointing at it. Without that variable the
//! test passes without doing anything, so a plain `cargo test` needs no
//! server.

use std::sync::mpsc::{Sender, channel};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use forge_bbs_core::*;

fn client(base: &str, name: &str) -> Arc<Client> {
    Client::new(Config {
        base_url: base.into(),
        credential: Credential::Dev { name: name.into() },
        user_agent: "forge-bbs-core-test".into(),
    })
    .expect("client")
}

struct Heard {
    events: Mutex<Sender<LiveEvent>>,
    states: Mutex<Sender<LiveState>>,
}

impl LiveListener for Heard {
    fn on_event(&self, event: LiveEvent) {
        let _ = self.events.lock().unwrap().send(event);
    }
    fn on_state(&self, state: LiveState) {
        let _ = self.states.lock().unwrap().send(state);
    }
}

#[test]
fn two_members_use_the_bbs() {
    let Ok(base) = std::env::var("FORGE_BBS_TEST_URL") else {
        eprintln!("FORGE_BBS_TEST_URL is not set: skipping. Run scripts/test-core.sh.");
        return;
    };
    let mia = client(&base, "mia");
    let sam = client(&base, "sam");

    // A new member: in general only, not yet onboarded.
    let home = mia.home().expect("home");
    assert_eq!(home.member.handle, "mia");
    assert!(!home.onboarded);
    let rooms: Vec<_> = home.rooms.iter().map(|r| r.name.as_str()).collect();
    assert_eq!(rooms, ["lobby", "general"]);
    sam.home().expect("sam's home");

    // Saving the profile onboards.
    let me = mia
        .save_profile(ProfileEdit {
            handle: "mia".into(),
            helps: "Go, SQLite".into(),
            learning: "rust".into(),
            open_mentor: true,
            open_pair: false,
            open_talk: false,
        })
        .expect("save profile");
    assert_eq!(me.helps, ["go", "sqlite"]);
    assert_eq!(me.open_to, "mentor");
    assert!(mia.home().unwrap().onboarded);
    assert_eq!(
        sam.save_profile(ProfileEdit {
            handle: "mia".into(),
            helps: String::new(),
            learning: String::new(),
            open_mentor: false,
            open_pair: false,
            open_talk: false,
        }),
        Err(BbsError::Invalid {
            reason: "That handle is taken.".into()
        })
    );

    // Sam listens while Mia posts.
    let (events_in, events) = channel();
    let (states_in, states) = channel();
    let watch = sam.watch(Arc::new(Heard {
        events: Mutex::new(events_in),
        states: Mutex::new(states_in),
    }));
    let wait = Duration::from_secs(10);
    assert_eq!(states.recv_timeout(wait), Ok(LiveState::Connecting));
    assert_eq!(states.recv_timeout(wait), Ok(LiveState::Live));

    let thread = mia
        .create_thread(
            "general".into(),
            "How do I vendor a module?".into(),
            ThreadKind::Question,
            "see https://go.dev/ref/mod.\n```\ngo mod vendor\n```".into(),
        )
        .expect("create thread");
    let board = mia.board("general".into()).expect("board");
    assert_eq!(board.threads[0].id, thread);
    assert_eq!(board.threads[0].kind, ThreadKind::Question);

    // Sam hears of it. Presence events come too, as members arrive.
    let heard = loop {
        match events
            .recv_timeout(wait)
            .expect("an event for the new thread")
        {
            LiveEvent::Thread {
                board,
                thread,
                mine,
            } => break (board, thread, mine),
            _ => continue,
        }
    };
    assert_eq!(heard, (board.board.id, thread, false));

    let feed = sam.feed().expect("feed");
    assert_eq!(feed[0].mark, Mark::New);
    assert_eq!(feed[0].meta, "@mia · needs an answer · 0 replies");

    let reply = sam
        .reply(thread, None, "@mia like this".into())
        .expect("reply");
    let notes = mia.notifications().expect("notifications");
    assert_eq!(notes.unread, 1);
    assert_eq!(notes.rows[0].post_id, reply);
    let nested = mia
        .reply(thread, Some(reply), "thanks".into())
        .expect("nested reply");

    let page = mia.thread(thread).expect("thread");
    let ids: Vec<_> = page.posts.iter().map(|p| (p.id, p.depth)).collect();
    assert_eq!(ids[1..], [(reply, 1), (nested, 2)]);
    assert!(page.can_accept);
    let opening = &page.posts[0];
    assert!(opening.opening && opening.mine);
    assert_eq!(opening.blocks.len(), 2);
    assert_eq!(opening.blocks[0].spans[1].kind, SpanKind::Link);
    assert_eq!(opening.blocks[0].spans[1].target, "https://go.dev/ref/mod");
    assert!(opening.blocks[1].code);
    assert_eq!(opening.blocks[1].text, "go mod vendor");
    assert_eq!(page.posts[1].blocks[0].spans[0].kind, SpanKind::Mention);

    // Only Mia accepts on her own thread, and Sam is told why not.
    assert!(matches!(
        sam.toggle_answer(thread, reply),
        Err(BbsError::Invalid { reason }) if reason.starts_with("Only the person")
    ));
    mia.toggle_answer(thread, reply).expect("accept");
    mia.toggle_helpful(thread, reply).expect("helpful");
    let page = sam.thread(thread).unwrap();
    assert!(page.thread.answered && page.posts[1].answer);
    assert_eq!(page.posts[1].helpful, 1);
    assert!(!page.can_accept);

    // Rooms come with boards.
    assert!(matches!(
        mia.chat("go".into(), None),
        Err(BbsError::NotFound { .. })
    ));
    mia.set_joined("go".into(), true).expect("join");
    assert!(
        mia.boards()
            .unwrap()
            .iter()
            .any(|b| b.slug == "go" && b.joined)
    );
    let first = mia
        .say("go".into(), "anyone tried the new iterators?".into())
        .expect("say");
    let second = mia.say("go".into(), "see @sam".into()).expect("say");
    assert!(first.mine);
    let caught_up = mia.chat("go".into(), Some(first.id)).expect("chat");
    assert_eq!(caught_up.room.key, "board:go");
    assert_eq!(caught_up.messages.len(), 1);
    assert_eq!(caught_up.messages[0].id, second.id);
    let draft = mia.chat_draft("go".into(), vec![first.id]).expect("draft");
    assert_eq!(draft.board, "go");
    assert_eq!(draft.title, "anyone tried the new iterators?");

    // People, and who an @ means.
    let found = sam.people("sqlite".into()).expect("people");
    assert_eq!(found.people.len(), 1);
    assert_eq!(found.people[0].handle, "mia");
    let person = sam.person("mia".into()).expect("person");
    assert!(!person.is_me);
    assert_eq!(person.stats.boards, ["general", "go"]);
    assert!(matches!(
        sam.person("nobody".into()),
        Err(BbsError::NotFound { .. })
    ));
    let offered = sam
        .handles("mi".into(), MentionScope::Thread { id: thread })
        .expect("handles");
    assert_eq!(offered[0].handle, "mia");

    // Marking read clears what is waiting.
    sam.mark_read(ReadScope::All).expect("mark read");
    assert!(sam.feed().unwrap().iter().all(|t| !t.unread));
    assert!(matches!(
        sam.mark_read(ReadScope::Board {
            slug: "nope".into()
        }),
        Err(BbsError::NotFound { .. })
    ));

    // After stop the listener hears nothing more.
    watch.stop();
    while events.try_recv().is_ok() {}
    mia.say("lobby".into(), "after the stop".into())
        .expect("say");
    assert!(events.recv_timeout(Duration::from_secs(1)).is_err());
}

#[test]
fn a_server_that_is_not_there_is_a_network_error() {
    let nowhere = client("http://127.0.0.1:9", "mia");
    assert!(matches!(nowhere.home(), Err(BbsError::Network { .. })));
}

/// TLS and the proxy's answer to a stranger, against a real deployment:
/// `FORGE_BBS_TLS_URL=https://bbs.forgeut.dev cargo test -- --ignored`.
/// It sends one request with a session that does not exist.
#[test]
#[ignore = "talks to a real server"]
fn a_made_up_session_is_signed_out() {
    let base = std::env::var("FORGE_BBS_TLS_URL").expect("FORGE_BBS_TLS_URL");
    let stranger = Client::new(Config {
        base_url: base,
        credential: Credential::ProxySession {
            value: "not-a-session".into(),
        },
        user_agent: "forge-bbs-core-test".into(),
    })
    .expect("client");
    assert_eq!(stranger.home(), Err(BbsError::SignedOut));
}
