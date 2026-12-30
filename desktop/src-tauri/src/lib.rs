//! The Forge BBS in a window of its own.
//!
//! The window shows the BBS's web front end; nothing of the BBS is built
//! into the app. What the shell adds is what a browser tab cannot do: a
//! tray icon that keeps it running after the window is closed, so that
//! notifications still arrive, and the notifications themselves. The page's
//! own script (internal/web/static/app.js) decides when to raise one.
//!
//! It also carries sign-in. Slack and Google will not sign anyone in from a
//! window like this one, so the member signs in with their own browser and
//! the browser hands the result back to the app. The steps are in
//! `dist/index.html`; what is here is the two ends that page cannot reach:
//! noticing that the window is being sent to sign in, and catching the
//! `forgebbs://` link the browser comes back with.

use std::sync::OnceLock;

use tauri::{
    menu::{Menu, MenuItem},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Manager, RunEvent, Url, WebviewUrl, WebviewWindowBuilder, WindowEvent,
};
use tauri_plugin_deep_link::DeepLinkExt;

/// Where the BBS is.
const BBS_URL: &str = "https://bbs.forgeut.dev";

/// Where members sign in: forge-proxy's own address.
const AUTH_URL: &str = "https://auth.forgeut.dev";

/// The link the browser comes back with: `forgebbs://signed-in?code=…&state=…`.
/// forge-proxy only sends a code to an address it has been told about
/// (APP_SIGNIN_CLIENTS), so this must match what it has, letter for letter.
/// The scheme is also in tauri.conf.json, which is what tells the operating
/// system that such links are this app's.
const CALLBACK_SCHEME: &str = "forgebbs";
const CALLBACK_HOST: &str = "signed-in";

/// A debug build can be pointed elsewhere:
/// `FORGE_BBS_URL=http://localhost:8080 npm run dev`. A release build
/// ignores the variables, because the addresses decide which site may ask
/// the shell for things and which site is trusted with sign-in.
fn address(_variable: &str, default: &str) -> String {
    #[cfg(debug_assertions)]
    if let Ok(url) = std::env::var(_variable) {
        let url = url.trim_end_matches('/').to_string();
        if !url.is_empty() {
            return url;
        }
    }
    default.to_string()
}

/// The address of the page built into the app (`dist/index.html`). It
/// differs by platform and between a debug and a release build, so it is
/// read off the window once the window exists.
struct StartPage(OnceLock<Url>);

/// The built-in page, showing `fragment`: "signin", or the code a sign-in
/// came back with.
fn start_page(app: &AppHandle, fragment: &str) -> Option<Url> {
    let mut url = app.state::<StartPage>().0.get()?.clone();
    url.set_fragment(Some(fragment));
    Some(url)
}

/// Brings the window back from the tray, or from behind other windows.
fn show(app: &AppHandle) {
    if let Some(w) = app.get_webview_window("main") {
        let _ = w.unminimize();
        let _ = w.show();
        let _ = w.set_focus();
    }
}

/// Sends the window somewhere. Done from the main thread's queue, not from
/// inside whatever called: one caller is the window deciding whether to
/// follow a link, which is no place to start another.
fn go(app: &AppHandle, url: Url) {
    let handle = app.clone();
    let _ = app.run_on_main_thread(move || {
        if let Some(w) = handle.get_webview_window("main") {
            let _ = w.navigate(url);
        }
    });
}

/// True when the window is being sent to sign in: to forge-proxy's sign-in
/// page, to the start of its Slack sign-in, or to Slack itself. None of
/// those can finish inside this window. The rest of forge-proxy's site (the
/// account page, signing out) works here and is left alone.
fn wants_sign_in(url: &Url, auth: &Url) -> bool {
    if let Some(host) = url.host_str() {
        if host == "slack.com" || host.ends_with(".slack.com") {
            return true;
        }
    }
    if url.origin() != auth.origin() {
        return false;
    }
    match url.path() {
        "/auth/login" => true,
        "/" | "" => url.query_pairs().any(|(k, _)| k == "return_to"),
        _ => false,
    }
}

/// One value out of the link the browser came back with, if it is made of
/// the characters such a value is made of. Anything else is dropped: the
/// link can be opened by any program or web page, not only by forge-proxy.
fn value(url: &Url, name: &str) -> Option<String> {
    let v = url.query_pairs().find(|(k, _)| k == name)?.1.into_owned();
    let ok = !v.is_empty()
        && v.len() <= 256
        && v.bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"-._~".contains(&b));
    ok.then_some(v)
}

/// The browser has handed a sign-in back. The code goes to the built-in
/// page, which holds the other half and finishes the job. Nothing is taken
/// on trust here: the page checks that it asked for this.
fn signed_in(app: &AppHandle, url: &Url) {
    if url.scheme() != CALLBACK_SCHEME || url.host_str() != Some(CALLBACK_HOST) {
        return;
    }
    show(app);
    let fragment = match (value(url, "code"), value(url, "state")) {
        (Some(code), Some(state)) => format!("code={code}&state={state}"),
        _ => "signin".to_string(),
    };
    if let Some(page) = start_page(app, &fragment) {
        go(app, page);
    }
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        // Starting the app a second time shows the one already running. On
        // Windows and Linux that is also how a forgebbs:// link arrives: the
        // system starts the app again with the link, and this hands it on.
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| show(app)))
        .plugin(tauri_plugin_deep_link::init())
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_opener::init())
        .manage(StartPage(OnceLock::new()))
        .setup(|app| {
            #[cfg(debug_assertions)]
            app.add_capability(include_str!("../capabilities-dev.json"))?;

            let bbs = address("FORGE_BBS_URL", BBS_URL);
            let auth = address("FORGE_AUTH_URL", AUTH_URL);
            let auth_url = Url::parse(&auth)?;
            // Runs before every page. The built-in page reads the addresses
            // from it; the BBS's script reads that it is inside the app.
            let init = format!(
                "window.__BBS_URL__ = {}; window.__AUTH_URL__ = {}; window.__CALLBACK__ = {}; window.__FORGE_DESKTOP__ = true;",
                serde_json::to_string(&bbs)?,
                serde_json::to_string(&auth)?,
                serde_json::to_string(&format!("{CALLBACK_SCHEME}://{CALLBACK_HOST}"))?,
            );
            let handle = app.handle().clone();
            let window = WebviewWindowBuilder::new(app, "main", WebviewUrl::App("index.html".into()))
                .title("Forge BBS")
                .inner_size(1180.0, 820.0)
                .min_inner_size(480.0, 360.0)
                .initialization_script(&init)
                .on_navigation(move |url| {
                    if !wants_sign_in(url, &auth_url) {
                        return true;
                    }
                    // Not in here. Show the app's own sign-in page, which
                    // sends the member to their browser.
                    if let Some(page) = start_page(&handle, "signin") {
                        go(&handle, page);
                    }
                    false
                })
                .build()?;
            let mut home = window.url()?;
            home.set_query(None);
            home.set_fragment(None);
            let _ = app.state::<StartPage>().0.set(home);

            // The operating system knows forgebbs:// is this app's from the
            // installer. An AppImage has no installer, and neither has a
            // debug build on Windows, so those say so themselves.
            #[cfg(any(target_os = "linux", all(debug_assertions, windows)))]
            app.deep_link().register_all()?;

            let handle = app.handle().clone();
            app.deep_link().on_open_url(move |event| {
                for url in event.urls() {
                    signed_in(&handle, &url);
                }
            });
            // Started by the link itself, with nothing running to catch it.
            if let Ok(Some(urls)) = app.deep_link().get_current() {
                for url in urls {
                    signed_in(app.handle(), &url);
                }
            }

            let open = MenuItem::with_id(app, "open", "Open Forge BBS", true, None::<&str>)?;
            let quit = MenuItem::with_id(app, "quit", "Quit", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&open, &quit])?;
            let mut tray = TrayIconBuilder::with_id("main")
                .tooltip("Forge BBS")
                .menu(&menu)
                .show_menu_on_left_click(false)
                .on_menu_event(|app, event| match event.id.as_ref() {
                    "open" => show(app),
                    "quit" => app.exit(0),
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if let TrayIconEvent::Click {
                        button: MouseButton::Left,
                        button_state: MouseButtonState::Up,
                        ..
                    } = event
                    {
                        show(tray.app_handle());
                    }
                });
            if let Some(icon) = app.default_window_icon() {
                tray = tray.icon(icon.clone());
            }
            tray.build(app)?;
            Ok(())
        })
        // Closing the window hides it. The app stays in the tray, the page
        // stays connected, and notifications keep arriving. Quit is in the
        // tray menu (and cmd+Q on a Mac).
        .on_window_event(|window, event| {
            if let WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .build(tauri::generate_context!())
        .expect("could not start Forge BBS");

    app.run(|_app, _event| {
        // Clicking the Dock icon brings the hidden window back.
        #[cfg(target_os = "macos")]
        if let RunEvent::Reopen { .. } = _event {
            show(_app);
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    fn url(s: &str) -> Url {
        Url::parse(s).unwrap()
    }

    #[test]
    fn sign_in_is_noticed() {
        let auth = url(AUTH_URL);
        for yes in [
            "https://auth.forgeut.dev/?return_to=https%3A%2F%2Fbbs.forgeut.dev%2F",
            "https://auth.forgeut.dev/auth/login?return_to=https%3A%2F%2Fbbs.forgeut.dev%2F",
            "https://auth.forgeut.dev/auth/login",
            "https://slack.com/openid/connect/authorize?client_id=1",
            "https://forgeutah.slack.com/signin",
        ] {
            assert!(wants_sign_in(&url(yes), &auth), "{yes}");
        }
    }

    #[test]
    fn the_rest_is_left_alone() {
        let auth = url(AUTH_URL);
        for no in [
            "https://bbs.forgeut.dev/",
            "https://bbs.forgeut.dev/t/12?return_to=x",
            // The account page, and where signing out lands.
            "https://auth.forgeut.dev/",
            "https://auth.forgeut.dev/?error=auth_failed",
            // The built-in page finishing a sign-in.
            "https://auth.forgeut.dev/auth/app/token",
            "https://notslack.com/",
            "https://auth.forgeut.dev.evil.example/auth/login",
            "tauri://localhost/index.html#signin",
        ] {
            assert!(!wants_sign_in(&url(no), &auth), "{no}");
        }
    }

    #[test]
    fn only_plain_values_are_taken_from_the_link() {
        let link = url("forgebbs://signed-in?code=aB3-_.~&state=x%22%3E%3Cscript%3E&empty=");
        assert_eq!(value(&link, "code").as_deref(), Some("aB3-_.~"));
        assert_eq!(value(&link, "state"), None);
        assert_eq!(value(&link, "empty"), None);
        assert_eq!(value(&link, "missing"), None);
    }
}
