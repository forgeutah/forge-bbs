//! The live event stream.
//!
//! The server sends one line for each thing that changes. A line carries no
//! content, only what to load again, so missing one is never worse than a
//! screen that is a little behind until the next.

use std::io::{BufRead, BufReader};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::thread;
use std::time::Duration;

use serde::Deserialize;
use ureq::Agent;

use crate::client::{dress, signed_out};

/// One thing that changed. `mine` is true when this member caused it, on
/// this device or another.
#[derive(Debug, Clone, PartialEq, Eq, uniffi::Enum)]
pub enum LiveEvent {
    /// Someone wrote in a room. `room` is [`crate::Room::key`].
    Chat { room: String, mine: bool },
    /// A thread was started, replied to, or had a post marked helpful or
    /// accepted. `board` is [`crate::Board::id`].
    Thread { board: i64, thread: i64, mine: bool },
    /// Someone arrived or left.
    Presence,
    /// A member changed their profile.
    Profile { mine: bool },
}

/// Where the stream is.
#[derive(Debug, Clone, Copy, PartialEq, Eq, uniffi::Enum)]
pub enum LiveState {
    /// Not connected, and trying. Events may be missed until [`LiveState::Live`].
    Connecting,
    /// Connected. After a `Connecting` that was not the first, load what is
    /// on screen again: something may have happened in between.
    Live,
    /// The server does not know this member any more. The stream has
    /// stopped for good: sign in again and start another.
    SignedOut,
}

/// Hears about events. Both methods are called on the stream's own thread,
/// never the main one.
#[uniffi::export(with_foreign)]
pub trait LiveListener: Send + Sync {
    fn on_event(&self, event: LiveEvent);
    fn on_state(&self, state: LiveState);
}

/// A running event stream. Dropping it stops it.
#[derive(uniffi::Object)]
pub struct LiveWatch {
    stopped: Arc<AtomicBool>,
}

#[uniffi::export]
impl LiveWatch {
    /// Stops the stream. The listener hears nothing after this returns,
    /// though the connection itself can take until the server's next
    /// heartbeat, under half a minute, to close.
    pub fn stop(&self) {
        self.stopped.store(true, Ordering::SeqCst);
    }
}

impl Drop for LiveWatch {
    fn drop(&mut self) {
        self.stop();
    }
}

/// The server sends a heartbeat every 25 seconds. Silence for much longer
/// than that is a connection that died without saying so.
const SILENCE: Duration = Duration::from_secs(70);
const FIRST_WAIT: Duration = Duration::from_secs(1);
const LONGEST_WAIT: Duration = Duration::from_secs(30);

pub(crate) fn start(
    url: String,
    cookie: String,
    user_agent: String,
    listener: Arc<dyn LiveListener>,
) -> Arc<LiveWatch> {
    let stopped = Arc::new(AtomicBool::new(false));
    let watch = Arc::new(LiveWatch {
        stopped: stopped.clone(),
    });
    let stream = Stream {
        url,
        cookie,
        user_agent,
        listener,
        stopped,
    };
    // A thread that cannot be started leaves a watch that never says
    // anything, which is what having no connection looks like too.
    let _ = thread::Builder::new()
        .name("forge-bbs-live".into())
        .spawn(move || stream.run());
    watch
}

struct Stream {
    url: String,
    cookie: String,
    user_agent: String,
    listener: Arc<dyn LiveListener>,
    stopped: Arc<AtomicBool>,
}

/// How one connection ended.
enum Ended {
    /// It was live and then broke: try again at once.
    Broke,
    /// It never got going: wait longer before the next try.
    Failed,
    SignedOut,
}

impl Stream {
    fn stopped(&self) -> bool {
        self.stopped.load(Ordering::SeqCst)
    }

    fn say(&self, state: LiveState) {
        if !self.stopped() {
            self.listener.on_state(state);
        }
    }

    fn run(self) {
        let agent: Agent = Agent::config_builder()
            .max_redirects(0)
            .http_status_as_error(false)
            .timeout_connect(Some(Duration::from_secs(10)))
            .timeout_recv_response(Some(Duration::from_secs(20)))
            // No limit on the whole body: it never ends. Each read has one.
            .timeout_per_read(Some(SILENCE))
            .build()
            .into();
        let mut wait = FIRST_WAIT;
        while !self.stopped() {
            self.say(LiveState::Connecting);
            match self.connect(&agent) {
                Ended::SignedOut => {
                    self.say(LiveState::SignedOut);
                    return;
                }
                Ended::Broke => wait = FIRST_WAIT,
                Ended::Failed => wait = (wait * 2).min(LONGEST_WAIT),
            }
            self.sleep(wait);
        }
    }

    /// Sleeps in short steps, so that stopping does not wait out the pause.
    fn sleep(&self, total: Duration) {
        let step = Duration::from_millis(200);
        let mut left = total;
        while !self.stopped() && !left.is_zero() {
            let nap = left.min(step);
            thread::sleep(nap);
            left -= nap;
        }
    }

    fn connect(&self, agent: &Agent) -> Ended {
        let request = dress(agent.get(&self.url), &self.cookie, &self.user_agent)
            .header("Accept", "text/event-stream");
        let response = match request.call() {
            Ok(r) => r,
            Err(_) => return Ended::Failed,
        };
        let status = response.status().as_u16();
        if signed_out(status) {
            return Ended::SignedOut;
        }
        if status != 200 {
            return Ended::Failed;
        }
        self.say(LiveState::Live);
        let lines = BufReader::new(response.into_body().into_reader()).lines();
        for line in lines {
            if self.stopped() {
                break;
            }
            let Ok(line) = line else { break };
            if let Some(event) = parse(&line) {
                self.listener.on_event(event);
            }
        }
        Ended::Broke
    }
}

/// An event as the server writes it (`wireEvent` in `internal/web/events.go`).
#[derive(Deserialize)]
struct Wire {
    kind: String,
    #[serde(default)]
    room: String,
    #[serde(default)]
    board: i64,
    #[serde(default)]
    thread: i64,
    #[serde(default)]
    mine: bool,
}

/// Reads one line of the stream. Heartbeats, blank lines and kinds of event
/// this version has not heard of are nothing.
fn parse(line: &str) -> Option<LiveEvent> {
    let data = line.strip_prefix("data:")?.trim_start();
    let w: Wire = serde_json::from_str(data).ok()?;
    match w.kind.as_str() {
        "chat" => Some(LiveEvent::Chat {
            room: w.room,
            mine: w.mine,
        }),
        "thread" => Some(LiveEvent::Thread {
            board: w.board,
            thread: w.thread,
            mine: w.mine,
        }),
        "presence" => Some(LiveEvent::Presence),
        "profile" => Some(LiveEvent::Profile { mine: w.mine }),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn lines_of_the_stream() {
        assert_eq!(
            parse(r#"data: {"kind":"chat","room":"board:go","mine":true}"#),
            Some(LiveEvent::Chat {
                room: "board:go".into(),
                mine: true
            })
        );
        assert_eq!(
            parse(r#"data: {"kind":"thread","board":3,"thread":12}"#),
            Some(LiveEvent::Thread {
                board: 3,
                thread: 12,
                mine: false
            })
        );
        assert_eq!(
            parse(r#"data: {"kind":"presence"}"#),
            Some(LiveEvent::Presence)
        );
        assert_eq!(
            parse(r#"data:{"kind":"profile","mine":true}"#),
            Some(LiveEvent::Profile { mine: true })
        );
        for nothing in [
            "",
            ": still here",
            "retry: 3000",
            r#"data: {"kind":"poll"}"#,
            "data: not json",
        ] {
            assert_eq!(parse(nothing), None, "{nothing:?}");
        }
    }
}
