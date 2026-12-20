//! Where the server is and who the member is to it.
//!
//! The BBS has no sign-in of its own. In production it sits behind
//! forge-proxy, which signs a member in with Slack and marks their browser
//! with a session cookie. An app gets that cookie the way a browser does:
//! it opens [`sign_in_url`] in a web view, the member signs in, the web
//! view arrives back at an address [`sign_in_finished`] recognises, and the
//! app reads the cookie named [`session_cookie_name`] out of the web view
//! and keeps it in the device's keychain. From then on it is a
//! [`Credential::ProxySession`].
//!
//! A server in dev mode (`FORGE_BBS_DEV=1`) has no proxy and believes a
//! name: [`Credential::Dev`].

use crate::error::BbsError;

/// forge-proxy's session cookie. Its name is the proxy's to change
/// (`internal/session/cookie.go` there).
const SESSION_COOKIE: &str = "forge_session";
/// The cookie a dev-mode server reads the member's name from.
const DEV_COOKIE: &str = "bbs_dev_as";
/// Where sign-in starts and ends: an address behind the proxy that answers
/// with a little JSON and nothing a web view would try to draw as a page.
const SIGN_IN_PATH: &str = "/api/v1/me";

/// How the server knows the member.
#[derive(Clone, PartialEq, Eq, uniffi::Enum)]
pub enum Credential {
    /// The value of forge-proxy's session cookie. Only ever sent over
    /// HTTPS.
    ProxySession { value: String },
    /// A name, for a server in dev mode. Never for a real one.
    Dev { name: String },
}

// Not derived: a credential must not end up in a log.
impl std::fmt::Debug for Credential {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Credential::ProxySession { .. } => f.write_str("ProxySession(…)"),
            Credential::Dev { name } => write!(f, "Dev({name})"),
        }
    }
}

/// What a [`crate::Client`] is made from.
#[derive(Debug, Clone, PartialEq, Eq, uniffi::Record)]
pub struct Config {
    /// The server's address with no path: `https://bbs.forgeut.dev`.
    pub base_url: String,
    pub credential: Credential,
    /// Sent as the User-Agent, so the server's log can tell the apps
    /// apart: "forge-bbs-ios/1.0".
    pub user_agent: String,
}

/// The name of the cookie to read from the web view once sign-in is done.
#[uniffi::export]
pub fn session_cookie_name() -> String {
    SESSION_COOKIE.into()
}

/// The address to open in a web view to sign a member in.
#[uniffi::export]
pub fn sign_in_url(base_url: String) -> Result<String, BbsError> {
    Ok(format!("{}{SIGN_IN_PATH}", Origin::parse(&base_url)?.url))
}

/// Whether a web view that was sent to [`sign_in_url`] and has now arrived
/// at `url` is done: it is back on the BBS, past the proxy's sign-in.
#[uniffi::export]
pub fn sign_in_finished(base_url: String, url: String) -> bool {
    let Ok(base) = Origin::parse(&base_url) else {
        return false;
    };
    let Some(rest) = strip_prefix_ignoring_case(&url, &base.url) else {
        return false;
    };
    let path = rest.split(['?', '#']).next().unwrap_or("");
    path == SIGN_IN_PATH
}

fn strip_prefix_ignoring_case<'a>(s: &'a str, prefix: &str) -> Option<&'a str> {
    let head = s.get(..prefix.len())?;
    head.eq_ignore_ascii_case(prefix)
        .then(|| &s[prefix.len()..])
}

/// Chooses the TLS implementation, once for the process. Every agent is
/// made after this.
pub(crate) fn tls() {
    // rustls marks ring as deprecated because it has no post-quantum key
    // exchange. It is chosen anyway, for how it builds: see Cargo.toml.
    // An error here means a provider is installed already, which is fine.
    #[allow(deprecated)]
    let _ = rustls::crypto::ring::default_provider().install_default();
}

/// A server address, checked: scheme and host, no path, no trailing slash.
#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) struct Origin {
    pub url: String,
    pub https: bool,
}

impl Origin {
    pub fn parse(raw: &str) -> Result<Self, BbsError> {
        let raw = raw.trim().trim_end_matches('/');
        let (https, host) = if let Some(h) = strip_prefix_ignoring_case(raw, "https://") {
            (true, h)
        } else if let Some(h) = strip_prefix_ignoring_case(raw, "http://") {
            (false, h)
        } else {
            return Err(BbsError::config("The server address starts with https://."));
        };
        let ok = !host.is_empty()
            && host.bytes().all(|b| {
                b.is_ascii_alphanumeric() || matches!(b, b'.' | b'-' | b':' | b'[' | b']')
            });
        if !ok {
            return Err(BbsError::config(
                "The server address is a name and nothing after it, like https://bbs.forgeut.dev.",
            ));
        }
        let scheme = if https { "https" } else { "http" };
        Ok(Origin {
            url: format!("{scheme}://{}", host.to_ascii_lowercase()),
            https,
        })
    }
}

/// The Cookie header a credential becomes for a server.
pub(crate) fn cookie_header(origin: &Origin, credential: &Credential) -> Result<String, BbsError> {
    match credential {
        Credential::ProxySession { value } => {
            if !origin.https {
                return Err(BbsError::config("A session is only sent over https://."));
            }
            if value.is_empty() || !value.bytes().all(cookie_octet) {
                return Err(BbsError::SignedOut);
            }
            Ok(format!("{SESSION_COOKIE}={value}"))
        }
        Credential::Dev { name } => {
            let name = name.trim();
            if name.is_empty() {
                return Err(BbsError::config("Dev mode needs a name to sign in as."));
            }
            Ok(format!("{DEV_COOKIE}={}", encode(name)))
        }
    }
}

/// The bytes RFC 6265 allows in a cookie's value. Anything else could end
/// the header early and start another.
fn cookie_octet(b: u8) -> bool {
    matches!(b, 0x21 | 0x23..=0x2B | 0x2D..=0x3A | 0x3C..=0x5B | 0x5D..=0x7E)
}

/// Percent-encodes one path segment or query value.
pub(crate) fn encode(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for b in s.bytes() {
        if b.is_ascii_alphanumeric() || matches!(b, b'-' | b'.' | b'_' | b'~') {
            out.push(b as char);
        } else {
            out.push_str(&format!("%{b:02X}"));
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn addresses() {
        assert_eq!(
            Origin::parse(" HTTPS://BBS.forgeut.dev/ ").unwrap().url,
            "https://bbs.forgeut.dev"
        );
        assert!(!Origin::parse("http://10.0.2.2:23280").unwrap().https);
        for bad in [
            "bbs.forgeut.dev",
            "ftp://x",
            "https://",
            "https://a/b",
            "https://a b",
            "https://u@h",
        ] {
            assert!(Origin::parse(bad).is_err(), "{bad} was accepted");
        }
    }

    #[test]
    fn a_session_never_goes_out_in_the_clear() {
        let plain = Origin::parse("http://bbs.forgeut.dev").unwrap();
        let secure = Origin::parse("https://bbs.forgeut.dev").unwrap();
        let session = Credential::ProxySession {
            value: "abc123".into(),
        };
        assert!(matches!(
            cookie_header(&plain, &session),
            Err(BbsError::Config { .. })
        ));
        assert_eq!(
            cookie_header(&secure, &session).unwrap(),
            "forge_session=abc123"
        );
    }

    #[test]
    fn a_credential_cannot_add_a_header_or_a_cookie() {
        let secure = Origin::parse("https://bbs.forgeut.dev").unwrap();
        for bad in ["", "a b", "a;b=c", "a\r\nX-Forge-User-Id: 1", "a,b"] {
            let c = Credential::ProxySession { value: bad.into() };
            assert_eq!(
                cookie_header(&secure, &c),
                Err(BbsError::SignedOut),
                "{bad:?}"
            );
        }
        let dev = Origin::parse("http://127.0.0.1:23280").unwrap();
        let c = Credential::Dev {
            name: "clint; x=y\r\n".into(),
        };
        assert_eq!(
            cookie_header(&dev, &c).unwrap(),
            "bbs_dev_as=clint%3B%20x%3Dy"
        );
    }

    #[test]
    fn a_credential_does_not_print() {
        let c = Credential::ProxySession {
            value: "secret-value".into(),
        };
        assert!(!format!("{c:?}").contains("secret"));
    }

    #[test]
    fn sign_in_ends_back_on_the_bbs() {
        let base = "https://bbs.forgeut.dev".to_string();
        assert_eq!(
            sign_in_url(base.clone()).unwrap(),
            "https://bbs.forgeut.dev/api/v1/me"
        );
        assert!(sign_in_finished(
            base.clone(),
            "https://bbs.forgeut.dev/api/v1/me".into()
        ));
        assert!(sign_in_finished(
            base.clone(),
            "https://BBS.forgeut.dev/api/v1/me?x=1".into()
        ));
        // Still at the proxy, or somewhere that only looks like home.
        for elsewhere in [
            "https://auth.forgeut.dev/?return_to=https%3A%2F%2Fbbs.forgeut.dev%2Fapi%2Fv1%2Fme",
            "https://bbs.forgeut.dev.evil.example/api/v1/me",
            "https://bbs.forgeut.dev/api/v1/me/extra",
            "https://bbs.forgeut.dev/",
            "http://bbs.forgeut.dev/api/v1/me",
        ] {
            assert!(
                !sign_in_finished(base.clone(), elsewhere.into()),
                "{elsewhere}"
            );
        }
    }
}
