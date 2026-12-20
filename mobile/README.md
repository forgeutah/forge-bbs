# forge-bbs on a phone

The BBS as an iOS app and an Android app. Both draw their own screens and
share one client, written in Rust, for everything about talking to the
server.

```
server (Go, ../internal/web)        JSON API at /api/v1, behind forge-proxy
   ▲
core/        Rust       the client: addresses, shapes, errors, sign-in, live events
   │  UniFFI generates Swift and Kotlin over it
   ├── ios/      Swift    wrapper (async, AsyncStream, keychain) + SwiftUI screens
   └── android/  Kotlin   wrapper (suspend, Flow, keystore)     + Compose screens
```

## Where things stand (2026-12-20)

Written in one sitting on a Mac with no Xcode and no Android SDK. Read this
before trusting any of it.

**Checked, by running it:**

- The server's API: `go test -race ./...` passes, with new tests in
  `internal/web/api_test.go`.
- The Rust core against a real server in dev mode: `scripts/test-core.sh`.
  Two members post, reply, accept an answer, chat, and one hears the
  other's post arrive as a live event.
- TLS and the signed-out answer against the real `https://bbs.forgeut.dev`,
  with a session that does not exist. forge-proxy answered with its
  redirect and the core read it as signed out.
- The Swift wrapper against a real server, on the Mac:
  `scripts/test-ios.sh`.
- The Kotlin wrapper against a real server, on the desktop JVM:
  `scripts/test-android.sh`.

**Compiled, never run:**

- The SwiftUI screens, with `swift build` for macOS.
- The Compose screens, with `kotlinc` and the Compose compiler plugin
  against the real Android and Compose libraries, outside Gradle.

**Not checked at all:**

- Building the core for a phone: `scripts/build-ios.sh` without
  `--host-only`, and `scripts/build-android.sh`.
- The Xcode project (`ios/App/project.yml`) and the Gradle build
  (`android/`). Nobody has opened either. The Gradle wrapper scripts are
  not here: run `gradle wrapper` in `android/` once, or open it in Android
  Studio.
- Either app on a simulator, an emulator or a phone. Nobody has seen a
  screen.
- **Signing in for real.** See the next section.

**The server needs deploying first.** The API is new. Until the BBS at
`bbs.forgeut.dev` runs this branch, the apps can only talk to a server in
dev mode.

## Signing in, and what is undecided about it

The BBS has no sign-in of its own: forge-proxy does it, with Slack, and
marks the browser with a session cookie. The apps get that cookie the way a
browser does. They open `/api/v1/me` in a web view, the member signs in,
the web view lands back on that address, and the app takes the
`forge_session` cookie out of the web view and keeps it in the keychain
(iOS) or sealed with a keystore key (Android). The core then sends it with
every request. `core/src/session.rs` is the whole of it.

This needed no change to forge-proxy, which is why it was chosen. The
session is the member's whole Forge session, good for every app behind the
proxy, and that is as intended (decided 2026-12-20): each app checks the
member's roles for itself, so a session is no more than who the member is.

Two things are still open:

- **It may not work with Google.** Google refuses to sign people in inside
  an app's web view. A member whose Slack account signs in with Google
  could be stuck. Slack's own email-code sign-in should be fine. Untested.
  The fix, if it is needed, is sign-in in the system browser ending in a
  redirect back to the app, which takes a forge-proxy change to hand the
  session over. That would be a new sign-in screen in each app; the core's
  `Credential` could stay as it is.
- **Sign out forgets the session on the device only.** The session lives on
  at the proxy until it expires. The app says so.

A server in dev mode (`FORGE_BBS_DEV=1`) needs none of this. Type its
`http://` address on the sign-in screen and a name field appears.

## What the apps do

Posts (your feed, notifications, every board, joining and leaving, a post
with its nested replies, replying, helpful marks, accepting an answer,
starting a post, marking read), chat (the lobby and a room per joined
board, live, and "make a post from these messages"), people (the
directory, a person, your own profile, the welcome step), and live updates
everywhere.

Not there: `@` completion while typing (the core has the call,
`Client::handles`; no screen uses it), folding deep replies, the login
animation, push notifications, and anything offline.

## Folders

```
core/                     the Rust crate, forge-bbs-core
  src/lib.rs              what the crate is, and its public face
  src/client.rs           Client: one method to an API address
  src/models.rs           what the API answers with
  src/session.rs          the server's address, the credential, sign-in
  src/live.rs             the live event stream and its reconnecting
  src/error.rs            BbsError, and the words for each
  src/text.rs             ago(): "5m", "2h"
  src/bin/uniffi-bindgen.rs   the bindings generator
  tests/server.rs         the client against a real server
  uniffi.toml             names for the generated Swift and Kotlin

ios/                      a Swift package, and the app that uses it
  Package.swift
  Sources/ForgeBBSCore/   generated Swift            (build output)
  Sources/ForgeBBSKit/    the wrapper
  Sources/ForgeBBSUI/     the screens
  Tests/ForgeBBSKitTests/
  Frameworks/             the compiled core          (build output)
  App/                    the app's entry point and its Xcode project spec

android/                  a Gradle project
  gradle/libs.versions.toml   every version in one place
  core/                   the wrapper, as an Android library
    src/main/kotlin/            written by hand
    src/main/kotlin-generated/  generated Kotlin     (build output)
    src/main/jniLibs/           the compiled core    (build output)
    check/                      the wrapper check that runs on a desktop JVM
  app/                    the screens

scripts/
  build-ios.sh            core → ios/Frameworks + generated Swift
  build-android.sh        core → android jniLibs + generated Kotlin
  test-core.sh            Rust tests, against a real server
  test-ios.sh             Swift wrapper tests, against a real server
  test-android.sh         Kotlin wrapper check, against a real server
  lib.sh                  shared by the scripts
```

Build output is not checked in (`.gitignore`). After a clone, and after
every change to `core/`, run the build script for the platform you are
working on.

## Building

Everything needs Rust: <https://rustup.rs>.

**iOS.** Needs Xcode, and XcodeGen for the project file.

```sh
scripts/build-ios.sh            # iPhone, simulator and Mac slices
cd ios/App && xcodegen && open ForgeBBS.xcodeproj
```

Without Xcode, `scripts/build-ios.sh --host-only` builds the core for the
Mac alone, and `swift build` in `ios/` then compiles the wrapper and the
screens for macOS.

**Android.** Needs Android Studio with the NDK, and `ANDROID_NDK_HOME` set.

```sh
scripts/build-android.sh        # arm64-v8a, armeabi-v7a, x86_64
```

Then open `android/` in Android Studio.

**Against a local server.** In the repository root:

```sh
FORGE_BBS_DEV=1 go run ./cmd/forge-bbs      # serves http://127.0.0.1:23280
```

The iOS simulator reaches it at `http://127.0.0.1:23280`. The Android
emulator reaches it at `http://10.0.2.2:23280`. Both apps allow plain HTTP
to those addresses and nowhere else.

## Changing things

**A new field or address in the API** touches four places, in this order:

1. `../internal/web/api_wire.go` and `api.go`, with a test in
   `api_test.go`.
2. `core/src/models.rs` and `core/src/client.rs`, with the new thing used
   in `core/tests/server.rs`.
3. Run the build script. The generated Swift and Kotlin now have it.
4. The screens.

An app built before step 1 keeps working: the core ignores fields it does
not know and reads a kind it has not heard of as the plainest one. Removing
or renaming a field is what breaks old apps.

**Wording and ordering are the server's.** The reading order of a thread,
how notifications group, "3 replies", how a body splits into text, code,
links and mentions: all of it is worked out in `../internal/forum` and
arrives ready. Do not rebuild any of it in Rust, Swift or Kotlin. The one
exception is `ago()`, which has to follow the device's clock; it mirrors
`forum.Ago`.

**What goes in the core, and what in a wrapper.** The core: anything about
the server, and anything both apps would otherwise each write. A wrapper:
only what its language does differently. Calls block in the core; the
wrappers make them `async` and `suspend`. Events are a callback in the
core; the wrappers make them an `AsyncStream` and a `Flow`. Storing the
session is each platform's own. The words for an error come from the core
(`describe`): what Swift and Kotlin print for a generated error is its
name, so show `error.forMember`, never `localizedDescription` or
`message`.

## Things that are easy to trip over

- UniFFI is 0.33 and everything is declared with its macros; there is no
  UDL file. `uniffi.toml` sets the Swift module and Kotlin package names.
- TLS is rustls with ring, chosen because ring cross-compiles with only the
  C compiler Xcode and the NDK bring. rustls marks ring as deprecated for
  having no post-quantum key exchange; that warning is silenced on purpose
  in `core/src/session.rs`.
- `build-ios.sh` writes the xcframework's `Info.plist` itself rather than
  calling `xcodebuild -create-xcframework`. That is what lets `--host-only`
  work without Xcode. If Xcode ever rejects the framework, that is the
  first place to look.
- `Sources/ForgeBBSCore` compiles in Swift 5 mode, as its generator
  expects. The wrapper and the screens are Swift 6.
- With only the command line tools, `swift test` cannot find the test
  framework by itself. `test-ios.sh` passes the paths.
- The Android build uses AGP 9, where Kotlin comes with the Android plugin.
  Do not add `org.jetbrains.kotlin.android`.
- The live stream's thread wakes at least every 25 seconds, on the server's
  heartbeat. `stop()` silences the listener at once, but the connection can
  take that long to close.
- `lib.sh` sets its cleanup with `trap … EXIT` inside a function. That is
  right for `sh`, which the scripts run under. Sourced into zsh it fires
  when the function returns and takes the test server with it.
