/// Every way a call can fail. `reason` is written for the member and can be
/// shown as it is; [`describe`] gives the words for any of them.
#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error, uniffi::Error)]
pub enum BbsError {
    /// The server does not know this member any more: the session ended or
    /// was never there. Send them to sign in.
    #[error("You are signed out.")]
    SignedOut,
    /// The thing asked for is not there: no such board, post, room, person.
    #[error("{reason}")]
    NotFound { reason: String },
    /// The server understood and said no, for a reason the member can fix:
    /// an empty post, a taken handle, accepting an answer on someone else's
    /// post.
    #[error("{reason}")]
    Invalid { reason: String },
    /// The server could not be reached, or the connection broke.
    #[error("{reason}")]
    Network { reason: String },
    /// The server answered with something that is not the member's doing:
    /// it failed, or said something this version does not understand.
    #[error("{reason}")]
    Server { reason: String },
    /// The client was set up with an address or credential it cannot use.
    #[error("{reason}")]
    Config { reason: String },
}

impl BbsError {
    pub(crate) fn network(e: impl std::fmt::Display) -> Self {
        // The detail is for a developer; the member gets something to do.
        let _ = e.to_string();
        BbsError::Network {
            reason: "Could not reach the BBS. Check your connection and try again.".into(),
        }
    }

    pub(crate) fn server(reason: impl Into<String>) -> Self {
        BbsError::Server {
            reason: reason.into(),
        }
    }

    pub(crate) fn config(reason: impl Into<String>) -> Self {
        BbsError::Config {
            reason: reason.into(),
        }
    }
}

/// What to tell the member about an error.
///
/// The Swift and Kotlin that UniFFI generates describe an error by its
/// name, which is for a developer. This is the one place the words come
/// from.
#[uniffi::export]
pub fn describe(error: BbsError) -> String {
    error.to_string()
}
