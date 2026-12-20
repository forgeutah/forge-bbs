//! The forge-bbs client that the mobile apps share.
//!
//! The iOS and Android apps draw their own screens and keep their own
//! state. Everything about talking to the server is here, once: the
//! addresses of the JSON API, the shapes it answers with, what each refusal
//! means, how a member is signed in, and the live event stream with its
//! reconnecting. UniFFI turns the public items into Swift and Kotlin.
//!
//! - [`Client`] is the API, one method to an address.
//! - [`models`] is what it answers with. The server's side of these is
//!   `internal/web/api_wire.go`: change the two together.
//! - [`LiveWatch`] is the event stream.
//! - [`BbsError`] is every way a call can fail.
//!
//! Calls block. The wrappers move them off the main thread
//! (`mobile/ios/Sources/ForgeBBSKit`, `mobile/android/core`).
//!
//! What the screens say is decided by the server, in `internal/forum`: the
//! reading order of a thread, how notifications group, the short wordings.
//! This crate passes those on and adds none of its own, with one exception,
//! [`ago`], which has to be worked out on the device because it changes as
//! the clock does.

mod client;
mod error;
mod live;
pub mod models;
mod session;
mod text;

pub use client::Client;
pub use error::{BbsError, describe};
pub use live::{LiveEvent, LiveListener, LiveState, LiveWatch};
pub use models::*;
pub use session::{Config, Credential, session_cookie_name, sign_in_finished, sign_in_url};
pub use text::ago;

uniffi::setup_scaffolding!();
