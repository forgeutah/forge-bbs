//! The API, one method to an address.

use std::sync::Arc;
use std::time::Duration;

use serde::de::DeserializeOwned;
use serde_json::{Value, json};
use ureq::Agent;
use ureq::http::Response;

use crate::error::BbsError;
use crate::live::{self, LiveListener, LiveWatch};
use crate::models::*;
use crate::session::{Config, Origin, cookie_header, encode, tls};

const API: &str = "/api/v1";

/// A signed-in member's connection to the BBS.
///
/// Every method is one request and blocks until it is answered. A client
/// is cheap to share between threads and keeps its connections open
/// between calls.
#[derive(uniffi::Object)]
pub struct Client {
    agent: Agent,
    /// The API's address: `https://bbs.forgeut.dev/api/v1`.
    root: String,
    cookie: String,
    user_agent: String,
}

/// What a request sends.
enum Send {
    Get,
    Post(Value),
    Put(Value),
}

#[uniffi::export]
impl Client {
    /// Checks the address and the credential. It does not talk to the
    /// server: call [`Client::home`] to find out whether the member is
    /// still signed in.
    #[uniffi::constructor]
    pub fn new(config: Config) -> Result<Arc<Self>, BbsError> {
        let origin = Origin::parse(&config.base_url)?;
        let cookie = cookie_header(&origin, &config.credential)?;
        tls();
        let agent: Agent = Agent::config_builder()
            // A redirect here is forge-proxy sending a signed-out member to
            // its sign-in page. Following it would answer with that page.
            .max_redirects(0)
            // Statuses are read, not raised: each one means something.
            .http_status_as_error(false)
            .timeout_connect(Some(Duration::from_secs(10)))
            .timeout_recv_response(Some(Duration::from_secs(20)))
            .timeout_recv_body(Some(Duration::from_secs(30)))
            .build()
            .into();
        Ok(Arc::new(Client {
            agent,
            root: format!("{}{API}", origin.url),
            cookie,
            user_agent: config.user_agent,
        }))
    }

    // ------------------------------------------------------------ member

    /// Who the member is, and the counts every screen shows. Load it first
    /// and again after anything changes.
    pub fn home(&self) -> Result<Home, BbsError> {
        self.json(Send::Get, "/me")
    }

    /// Saves the member's own profile. The first save is what onboards
    /// them.
    pub fn save_profile(&self, profile: ProfileEdit) -> Result<Member, BbsError> {
        let body = json!({
            "handle": profile.handle, "helps": profile.helps, "learning": profile.learning,
            "open_mentor": profile.open_mentor, "open_pair": profile.open_pair, "open_talk": profile.open_talk,
        });
        self.json(Send::Put(body), "/profile")
    }

    // ------------------------------------------------------------- lists

    /// Every thread on the boards the member has joined, in order of when
    /// each was started, newest first.
    pub fn feed(&self) -> Result<Vec<ThreadSummary>, BbsError> {
        Ok(self.json::<ThreadsWire>(Send::Get, "/feed")?.threads)
    }

    /// Replies to the member, and @mentions, from the last 30 days.
    pub fn notifications(&self) -> Result<Notices, BbsError> {
        self.json(Send::Get, "/notifications")
    }

    pub fn mark_read(&self, scope: ReadScope) -> Result<(), BbsError> {
        let body = match scope {
            ReadScope::Feed => json!({"scope": "feed"}),
            ReadScope::Notifications => json!({"scope": "notifications"}),
            ReadScope::Board { slug } => json!({"scope": "board", "board": slug}),
            ReadScope::All => json!({"scope": "all"}),
        };
        self.done(Send::Post(body), "/read")
    }

    /// Every board, joined or not.
    pub fn boards(&self) -> Result<Vec<Board>, BbsError> {
        Ok(self.json::<BoardsWire>(Send::Get, "/boards")?.boards)
    }

    pub fn board(&self, slug: String) -> Result<BoardPage, BbsError> {
        self.json(Send::Get, &format!("/boards/{}", encode(&slug)))
    }

    /// Joins or leaves a board. Joining opens its chat room.
    pub fn set_joined(&self, slug: String, joined: bool) -> Result<(), BbsError> {
        self.done(
            Send::Post(json!({"joined": joined})),
            &format!("/boards/{}/join", encode(&slug)),
        )
    }

    // ----------------------------------------------------------- threads

    /// A thread with its posts in reading order. Asking for it marks it
    /// read.
    pub fn thread(&self, id: i64) -> Result<ThreadPage, BbsError> {
        self.json(Send::Get, &format!("/threads/{id}"))
    }

    /// Starts a thread and returns its id.
    pub fn create_thread(
        &self,
        board: String,
        title: String,
        kind: ThreadKind,
        body: String,
    ) -> Result<i64, BbsError> {
        let sent = json!({"title": title, "kind": kind.wire(), "body": body});
        let made: CreatedWire = self.json(
            Send::Post(sent),
            &format!("/boards/{}/threads", encode(&board)),
        )?;
        Ok(made.id)
    }

    /// Replies in a thread and returns the new post's id. `parent` is the
    /// reply being answered, or `None` to answer the thread itself.
    pub fn reply(&self, thread: i64, parent: Option<i64>, body: String) -> Result<i64, BbsError> {
        let sent = json!({"parent": parent.unwrap_or(0), "body": body});
        let made: CreatedWire =
            self.json(Send::Post(sent), &format!("/threads/{thread}/replies"))?;
        Ok(made.id)
    }

    /// Flips the member's helpful mark on a post.
    pub fn toggle_helpful(&self, thread: i64, post: i64) -> Result<(), BbsError> {
        self.done(
            Send::Post(json!({"post": post})),
            &format!("/threads/{thread}/helpful"),
        )
    }

    /// Accepts a reply as the thread's answer, or takes that back when it
    /// already is. Only for [`ThreadPage::can_accept`].
    pub fn toggle_answer(&self, thread: i64, post: i64) -> Result<(), BbsError> {
        self.done(
            Send::Post(json!({"post": post})),
            &format!("/threads/{thread}/answer"),
        )
    }

    // -------------------------------------------------------------- chat

    /// The member's rooms, and who is here.
    pub fn rooms(&self) -> Result<Rooms, BbsError> {
        self.json(Send::Get, "/chat")
    }

    /// A room's messages, oldest first: the last 200, or with `after` only
    /// the ones newer than that id, which is how to catch up when a
    /// [`crate::LiveEvent::Chat`] arrives.
    pub fn chat(&self, room: String, after: Option<i64>) -> Result<Chat, BbsError> {
        let mut path = format!("/chat/{}", encode(&room));
        if let Some(id) = after {
            path.push_str(&format!("?after={id}"));
        }
        self.json(Send::Get, &path)
    }

    pub fn say(&self, room: String, body: String) -> Result<ChatMessage, BbsError> {
        self.json(
            Send::Post(json!({"body": body})),
            &format!("/chat/{}", encode(&room)),
        )
    }

    /// Turns picked messages into the start of a post, to be edited and
    /// then sent with [`Client::create_thread`].
    pub fn chat_draft(&self, room: String, messages: Vec<i64>) -> Result<Draft, BbsError> {
        self.json(
            Send::Post(json!({"messages": messages})),
            &format!("/chat/{}/draft", encode(&room)),
        )
    }

    // ------------------------------------------------------------ people

    /// The directory, filtered by skill, name or handle. An empty query is
    /// everyone.
    pub fn people(&self, query: String) -> Result<People, BbsError> {
        self.json(Send::Get, &format!("/people?q={}", encode(&query)))
    }

    pub fn person(&self, handle: String) -> Result<PersonPage, BbsError> {
        self.json(Send::Get, &format!("/people/{}", encode(&handle)))
    }

    /// Who the letters after an @ could mean, best first: at most five.
    pub fn handles(
        &self,
        query: String,
        scope: MentionScope,
    ) -> Result<Vec<HandleMatch>, BbsError> {
        let mut path = format!("/handles?q={}", encode(&query));
        match scope {
            MentionScope::Anywhere => {}
            MentionScope::Thread { id } => path.push_str(&format!("&thread={id}")),
            MentionScope::Room { name } => path.push_str(&format!("&room={}", encode(&name))),
        }
        self.json(Send::Get, &path)
    }

    // -------------------------------------------------------------- live

    /// Starts the live event stream on a thread of its own. It reconnects
    /// by itself and runs until [`LiveWatch::stop`] is called or the
    /// member turns out to be signed out. Being connected is also what
    /// makes the member count as here.
    pub fn watch(&self, listener: Arc<dyn LiveListener>) -> Arc<LiveWatch> {
        live::start(
            format!("{}/events", self.root),
            self.cookie.clone(),
            self.user_agent.clone(),
            listener,
        )
    }
}

impl Client {
    /// Sends a request and reads the answer as `T`.
    fn json<T: DeserializeOwned>(&self, send: Send, path: &str) -> Result<T, BbsError> {
        let raw = self.send(send, path)?;
        serde_json::from_str(&raw).map_err(|_| {
            BbsError::server(
                "The BBS answered with something this version does not understand. Update the app.",
            )
        })
    }

    /// Sends a request that answers with nothing.
    fn done(&self, send: Send, path: &str) -> Result<(), BbsError> {
        self.send(send, path).map(|_| ())
    }

    fn send(&self, send: Send, path: &str) -> Result<String, BbsError> {
        let url = format!("{}{path}", self.root);
        let result = match send {
            Send::Get => self.dress(self.agent.get(&url)).call(),
            Send::Post(body) => self.dress(self.agent.post(&url)).send_json(body),
            Send::Put(body) => self.dress(self.agent.put(&url)).send_json(body),
        };
        let mut response = result.map_err(BbsError::network)?;
        let status = response.status().as_u16();
        let body = response
            .body_mut()
            .read_to_string()
            .map_err(BbsError::network)?;
        check(status, &response, body)
    }

    fn dress<B>(&self, request: ureq::RequestBuilder<B>) -> ureq::RequestBuilder<B> {
        dress(request, &self.cookie, &self.user_agent)
    }
}

/// The headers every request carries.
pub(crate) fn dress<B>(
    request: ureq::RequestBuilder<B>,
    cookie: &str,
    user_agent: &str,
) -> ureq::RequestBuilder<B> {
    let request = request
        .header("Cookie", cookie)
        .header("Accept", "application/json");
    if user_agent.is_empty() {
        request
    } else {
        request.header("User-Agent", user_agent)
    }
}

/// Whether a status is forge-proxy (a redirect to its sign-in page) or the
/// BBS (a bare 401) saying it does not know this member.
pub(crate) fn signed_out(status: u16) -> bool {
    status == 401 || (300..400).contains(&status)
}

/// Reads a status as success or as the error it means.
fn check<B>(status: u16, response: &Response<B>, body: String) -> Result<String, BbsError> {
    if (200..300).contains(&status) {
        return Ok(body);
    }
    if signed_out(status) {
        return Err(BbsError::SignedOut);
    }
    // The BBS says why in JSON. Anything else in the way (a proxy's error
    // page) does not, and its words are not for the member.
    let is_json = response
        .headers()
        .get("content-type")
        .and_then(|v| v.to_str().ok())
        .is_some_and(|v| v.starts_with("application/json"));
    let said = is_json
        .then(|| serde_json::from_str::<ErrorWire>(&body).ok())
        .flatten()
        .filter(|e| !e.message.is_empty());
    let Some(said) = said else {
        return Err(BbsError::server(format!(
            "The BBS is having trouble ({status}). Try again in a moment."
        )));
    };
    Err(match (status, said.error.as_str()) {
        (404, _) | (_, "not_found") => BbsError::NotFound {
            reason: said.message,
        },
        (422, _) | (_, "invalid") => BbsError::Invalid {
            reason: said.message,
        },
        _ => BbsError::Server {
            reason: said.message,
        },
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn answer(status: u16, content_type: &str, body: &str) -> Result<String, BbsError> {
        let response = Response::builder()
            .status(status)
            .header("content-type", content_type)
            .body(())
            .unwrap();
        check(status, &response, body.into())
    }

    const JSON: &str = "application/json; charset=utf-8";

    #[test]
    fn statuses_mean_what_the_server_means() {
        assert_eq!(answer(200, JSON, "{}"), Ok("{}".into()));
        assert_eq!(answer(204, "", ""), Ok("".into()));
        // The BBS's own 401, and the proxy's redirect to its sign-in page.
        assert_eq!(
            answer(401, "text/plain", "unauthorized\n"),
            Err(BbsError::SignedOut)
        );
        assert_eq!(
            answer(302, "text/html", "<a href=…>"),
            Err(BbsError::SignedOut)
        );
        assert_eq!(
            answer(
                404,
                JSON,
                r#"{"error":"not_found","message":"There is no board called x."}"#
            ),
            Err(BbsError::NotFound {
                reason: "There is no board called x.".into()
            })
        );
        assert_eq!(
            answer(
                422,
                JSON,
                r#"{"error":"invalid","message":"That handle is taken."}"#
            ),
            Err(BbsError::Invalid {
                reason: "That handle is taken.".into()
            })
        );
        assert!(matches!(
            answer(500, JSON, r#"{"error":"internal","message":"Something broke on our side."}"#),
            Err(BbsError::Server { reason }) if reason.starts_with("Something broke")
        ));
    }

    #[test]
    fn a_page_in_the_way_is_not_shown_to_the_member() {
        let got = answer(
            502,
            "text/html",
            "<html><h1>Bad Gateway</h1> upstream forge-bbs:8080</html>",
        );
        let Err(BbsError::Server { reason }) = got else {
            panic!("{got:?}");
        };
        assert!(reason.contains("502") && !reason.contains("upstream"));
        // JSON from something that is not the BBS says nothing we can use.
        assert!(matches!(
            answer(403, JSON, r#"{"detail":"forbidden"}"#),
            Err(BbsError::Server { .. })
        ));
    }
}
