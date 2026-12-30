# Forge BBS, the desktop app

The BBS in a window of its own, on macOS, Windows and Linux. It is a
[Tauri 2](https://tauri.app) shell around the web front end at
`https://bbs.forgeut.dev`: nothing of the BBS is built into it, so a change
to the web front end reaches the app the moment it is deployed.

What the shell adds to a browser tab:

- **Notifications.** A reply to you, or an @mention, raises a desktop
  notification. More than three at once (back after a night) become one
  line.
- **It keeps running.** Closing the window hides it; the app stays in the
  tray (menu bar on a Mac) and stays connected, so notifications keep
  coming. Quit is in the tray menu, or cmd+Q on a Mac.
- **One copy.** Starting it again shows the one already running.
- **Other sites open in your browser.** A link in a post that leaves the
  BBS does not take the window with it.
- **Sign-in through your own browser.** Slack and Google will not sign
  anyone in from a window like this one, so the app sends you to your
  browser and takes the result back. See "Signing in" below.
- **A page for no network.** The window says the BBS cannot be reached and
  keeps trying, where a browser would show an error.

## How it fits together

| | |
|---|---|
| `src-tauri/src/lib.rs` | The shell: the window, the tray, the three plugins. |
| `src-tauri/capabilities/bbs.json` | What a page at `https://bbs.forgeut.dev` may ask the shell for: show a notification, open an http(s) or mailto link. Nothing else, and no other site. |
| `src-tauri/capabilities/start-page.json` | What the page built into the app may ask for: open forge-proxy's sign-in address in the member's browser. |
| `dist/index.html` | The page built into the app: checks the BBS answers and goes there, and is the sign-in screen. |
| `../internal/web/static/app.js`, "desktop app" | When to notify. It runs only when the shell has set `window.__FORGE_DESKTOP__`. |

How a notification happens: the page already gets a live event when a thread
changes. In the app it then reads `/notifications` again and compares the
unread rows with the ones it has already announced (kept in the webview's
local storage, so a restart does not repeat them). New ones are raised with
the web `Notification` API, which the shell's notification plugin provides.
The first run only takes stock and announces nothing.

## Signing in

The BBS has no sign-in of its own; forge-proxy does it. In the app:

1. The BBS sends the window to forge-proxy's sign-in page. The shell stops
   that and shows the app's own page, with one button.
2. The button makes a secret, keeps it, and opens the member's browser at
   `https://auth.forgeut.dev/auth/app/start` with the secret's SHA-256.
3. The member signs in there as on any Forge site (or already is), and
   presses Continue on a page that says Forge BBS is asking.
4. The browser opens `forgebbs://signed-in?code=…`, which the operating
   system hands to the app.
5. The app's page posts the code and the secret to forge-proxy from the
   window. forge-proxy answers with the session cookie and the BBS.

The code is worth nothing without the secret, which never leaves the app,
so another program that catches the link cannot use it. The app's session
is its own: signing out in the app ("account and sign out", at the foot of
any page) leaves the browser signed in, and the other way round.

**forge-proxy has to know the app.** Its half is `internal/appsignin`, and
it is off until this is in forge-proxy's environment:

```text
APP_SIGNIN_CLIENTS=Forge BBS=forgebbs://signed-in
```

`forgebbs://signed-in` is also in `src-tauri/src/lib.rs`, and the scheme in
`src-tauri/tauri.conf.json`. They must agree, letter for letter.

The link only reaches an installed app. `npm run dev` does not register
`forgebbs://` on macOS; to try sign-in there, build the app
(`npx tauri build --debug --bundles app`) and open the one in
`src-tauri/target/debug/bundle/macos/`.

## Run it

You need Rust (<https://rustup.rs>) and Node. On Linux also
`libwebkit2gtk-4.1-dev libayatana-appindicator3-dev librsvg2-dev`.

```sh
cd desktop
npm install
npm run dev                  # against https://bbs.forgeut.dev
```

Against a BBS in dev mode on this machine (see the main README):

```sh
FORGE_BBS_URL=http://127.0.0.1:23280 npm run dev
```

Only a debug build reads `FORGE_BBS_URL`, and only a debug build lets a
`localhost` page ask the shell for anything (`src-tauri/capabilities-dev.json`).

The BBS serves `app.js` with a five-minute cache. While changing it, quit
the app and delete `~/Library/Caches/forge-bbs-desktop` (macOS) to see the
change at once.

## Build and release

The desktop app has no version of its own. A version tag on the repository
moves every part up together (see "Versions and releases" in the main
README), and for the desktop app it also makes the downloads:

```sh
git tag v0.3.0 && git push origin v0.3.0
```

The `desktop` workflow makes a GitHub release of that name with
`Forge-BBS-0.3.0.dmg` attached (Apple silicon and Intel in one), then adds
the Windows and Linux installers. The release's text is `RELEASE_NOTES.md`.
Run by hand from the Actions tab, the workflow makes no release and keeps
the disk image with the run, to try it first.

On your own machine:

```sh
npm run build                # Tauri's installers for the machine you are on
pip install dmgbuild         # once
npm run dmg                  # macOS: the app, then the disk image as released
open src-tauri/target/Forge-BBS-*.dmg
```

`npm run dmg` names the disk image for the newest tag (`0.0.0` before the
first one). `FORGE_BBS_VERSION=v0.3.0 npm run dmg` tries a version before
tagging it, and `dmg/build.sh universal` builds for both kinds of Mac, as
the release does.

### The disk image

Opening the `.dmg` shows the app beside a shortcut to Applications, on a
picture that says to drag one to the other. The pieces are in `dmg/`:

| | |
|---|---|
| `background.svg` | The picture's source. After changing it, `npm run dmg:background` redraws `background.png` and `background@2x.png`, which are what ship. `node dmg/render.mjs preview` also writes `preview.png`, with the icons roughly in place. |
| `settings.py` | The window: its size, the icons' places and size, the shortcut. |

The disk image is made by [dmgbuild](https://dmgbuild.readthedocs.io), not
by Tauri. Tauri lays the window out by asking Finder, which does nothing on
a build machine; dmgbuild writes the layout itself.

`icon.svg` is the icon's source. After changing it: `npx tauri icon icon.svg`,
then delete the `android`, `ios` and `Square*` files it also writes.

## The builds are not signed

Until they are, tell members this with the download link:

- **macOS:** open the app once, dismiss the warning, then go to System
  Settings → Privacy & Security, scroll to "Forge BBS was blocked", and
  choose Open Anyway. Once is enough. (The app has an ad-hoc signature,
  which Apple Silicon requires, but that does not satisfy Gatekeeper.)
- **Windows:** SmartScreen says "Windows protected your PC". Choose More
  info, then Run anyway.
- **Linux:** nothing. Make the AppImage executable, or install the `.deb`.

### Signing for macOS, when there is an Apple Developer account

1. Enrol in the Apple Developer Program at <https://developer.apple.com/programs/enroll/>
   (99 USD a year). Enrolling as an individual puts your own name on the
   app; enrolling as an organisation puts Forge Utah's, and needs a legal
   entity with a D-U-N-S number.
2. On a Mac, make a certificate signing request: Keychain Access →
   Certificate Assistant → Request a Certificate From a Certificate
   Authority → Saved to disk.
3. At <https://developer.apple.com/account/resources/certificates/add>
   choose **Developer ID Application**, upload the request, download the
   `.cer` and double-click it so it lands in the login keychain.
4. In Keychain Access → My Certificates, export it (with its private key)
   as a `.p12` with a password. `openssl base64 -A -in cert.p12` is the
   value of the `APPLE_CERTIFICATE` secret.
5. For notarisation, in App Store Connect → Users and Access →
   Integrations, add a key with Developer access. Note the Issuer ID and
   the Key ID, and download the `.p8` (once only).
6. Add repository secrets `APPLE_CERTIFICATE`, `APPLE_CERTIFICATE_PASSWORD`,
   `APPLE_SIGNING_IDENTITY` (the certificate's name, as
   `security find-identity -v -p codesigning` prints it), `APPLE_API_ISSUER`,
   `APPLE_API_KEY` (the Key ID) and the contents of the `.p8`.
7. In `.github/workflows/desktop.yml`, pass those to the `tauri-action`
   step as environment variables, writing the `.p8` to a file and setting
   `APPLE_API_KEY_PATH` to it. Remove `"signingIdentity": "-"` from
   `src-tauri/tauri.conf.json`.

Tauri's own page on this is <https://tauri.app/distribute/sign/macos/>.

## Not here yet

- **Opening the post from a notification.** Clicking one brings the app
  forward but does not go to the post; it is on the notifications page.
- **Chat.** Only replies and @mentions in posts notify, because that is
  what the notifications page holds.
- **Notifications while the app is quit.** It has to be running, which is
  why closing the window does not quit it. Starting at login is not set up.
- **Updating itself.** A new version is a new download.
- **A way back when a sign-in is refused.** If the code is more than two
  minutes old when the app spends it, the window is left on forge-proxy's
  one-line answer. Quit and start the app again.
