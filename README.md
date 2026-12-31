# forge-bbs

The Forge Utah community BBS: threads, chat and people in a terminal UI you
reach over SSH, and the same thing in a browser. One Go binary, one SQLite
file.

```
ssh bbs.forgeut.dev
```

The browser side is built but not switched on anywhere yet: see
[The web front end](#the-web-front-end).

## Where things stand (handoff, 2026-12-17)

This section is for whoever picks the work up next, person or agent. It
records what exists, what has and has not been checked, and what is still
undecided. Delete it once it is out of date.

### Two repos, one feature

| Repo | Path | State |
| --- | --- | --- |
| forge-bbs | `~/Code/forgeutah/forge-bbs` | New. One local commit on `main`, no remote, nothing pushed. |
| forge-proxy | `~/Code/forgeutah/forge-proxy` | Existing repo (`github.com/forgeutah/forge-proxy`), branch `main` at `86e4cb8`. The SSH service API that forge-bbs needs is **uncommitted in the working tree**. |

forge-proxy is also called the "forge IAP". A third repo, forge-forum (a web
forum with its own threads database and a Slack import), overlaps with the
threads here. Whether the two should share data is undecided.

### forge-proxy changes waiting to be committed

Modified: `.env.example`, `README.md`, `cmd/forge-proxy/main.go`,
`internal/config/config.go`, `internal/config/config_test.go`,
`internal/sshenroll/handlers.go`.
New: `internal/sshservice/` (`doc.go`, `handlers.go`, `handlers_test.go`),
`cmd/forge-proxy/ssh_service_wiring_test.go`.

What they add:

- `SSH_SERVICE_TOKENS` (`name=token;name=token`, token at least 32
  characters). When set, the API below is mounted on the auth host. It works
  whether or not the proxy's own SSH bastion is on.
- `GET /internal/ssh/identity?fingerprint=SHA256:…` with a bearer token.
  200 returns `user_id`, `email`, `name`, `avatar_url`, `slack_user_id`,
  `slack_team_id`, `roles`. 404 `unknown_key` means the key is not linked.
- `POST /internal/ssh/enroll` with `{"public_key": "…"}`. 201 returns
  `fingerprint`, `enroll_url`, `expires_in`. 409 `already_registered`.
  The link is the proxy's existing one-time enrollment page, bound to the
  key's fingerprint.
- Two wording changes on the enrollment pages, so a member is warned to
  continue only if they started this from their own terminal.

To ship it: branch, commit, open a PR, merge, tag a release (the proxy
installs from GitHub releases through goreleaser and `install.sh`), upgrade
the running proxy, then add `SSH_SERVICE_TOKENS=bbs=<token>` to its
environment. None of that has been done.

### What has been checked, and how

The code was written in a sandbox that could not download Go modules. Since
then, on the Mac with the real dependencies (2026-12-17):

- forge-bbs: `go test -race ./...` passes.
- forge-proxy, with the uncommitted SSH service change: everything passes
  except `TestAccessLogMiddleware_SupportsProtocolUpgrade` in
  `internal/httplog`, which fails only under `-race`. The race is in that
  test's own log buffer, in code already on `main`, not in the SSH service
  change. The cascade-delete test passes with the real driver.
- `go mod tidy` has been run here on the Mac (`go.mod` and `go.sum` exist),
  and the app has been run locally in dev mode.
- The screens were checked by text dumps and by one screenshot taken before
  the color fix (the server now always sends 24-bit color). Nobody has
  looked at the fixed colors in a real terminal yet.
- The sign-in flow has only run against the fake proxy in
  `cmd/forge-bbs/e2e_test.go`, never against a real forge-proxy.
- `FORGE_BBS_PROXY_PROTOCOL=1` has an end-to-end test with a PROXY v1
  header. It has not been tried behind Fly's real proxy.
- There is no Makefile. Use the `go` commands in this file directly.

### Deployment: Fly.io, not deployed yet

Decided: forge-bbs runs on Fly.io. Members SSH straight to it (Fly passes
port 22 through as raw TCP) and it asks forge-proxy, over HTTPS at
`https://auth.forgeut.dev`, who each key belongs to. `Dockerfile`, `fly.toml`
and deploy/FLY.md are written. Nothing is deployed.

What has been checked: the image builds for linux/amd64 and the container
was run locally in dev mode (it starts, takes an SSH session, writes to its
volume and shuts down cleanly on SIGTERM). `fly.toml` has **not** been
through `fly config validate` or a deploy, because nobody was logged in to
Fly on the machine where it was written.

Still to do, in order: release forge-proxy and set `SSH_SERVICE_TOKENS`
(the auth host answered 404 for the API on 2026-12-17), then the steps in
deploy/FLY.md, then the `bbs` DNS records in Cloudflare.

The older plain-VM files (`deploy/deploy.sh`, `deploy/forge-bbs.service`,
`deploy/RUNBOOK.md`) still work for a VM with a public IP and are kept as
the fallback. exe.dev cannot host it: its VMs take HTTPS only.

Agreed way of working for the deploy: run both test suites first, and ask
before each step that changes a server.

### The web front end (added 2026-12-18, not deployed)

Branch `web`. The same binary now serves the BBS to a browser, behind
forge-proxy. See [The web front end](#the-web-front-end) below and
[deploy/WEB.md](deploy/WEB.md) for turning it on.

- Checked: `go test -race ./...` passes, including a test where a post from
  a browser appears in an open SSH session. Every page was looked at in
  desktop Chrome in dev mode, with chat, live updates and `@` completion
  tried by hand.
- Not checked: a real forge-proxy in front of it, and the narrow-screen
  layout in a real phone browser.
- It is off unless `FORGE_BBS_WEB_ADDR` is set, so merging the branch
  changes nothing for SSH.
- Decided 2026-12-18: forge-forum is expected to be retired if this goes
  well. Nothing moves forge-forum's threads over, and three things it does
  are not here: announcing new threads in Slack, a Slack message when
  someone replies to you, and "Move to forum" from a Slack thread.

### The move to an exe.dev VM (decided 2026-12-18, switched 2026-12-19)

forge-bbs moved from Fly.io to an exe.dev VM. forge-proxy has the public
address and is in front of both doors: it serves the web front end, and its
SSH bastion carries SSH. Tailscale connects the two. One name
(`bbs.forgeut.dev`) is meant to work for both.

This reverses an earlier decision (members SSH straight to the BBS, no
identity in certificates). Behind the bastion a member's own key never
reaches forge-bbs, so the certificate is the only thing that can say who
they are. forge-bbs has that mode now: see
[Behind forge-proxy's SSH bastion](#behind-forge-proxys-ssh-bastion). The
direct mode is still in the code and is what the old Fly app used.

Where it stands (2026-12-19, 01:10 UTC): **the switch has happened.**
`bbs.forgeut.dev` points at forge-proxy on Fly, whose port 22 forwards to
the VM. `ssh bbs.forgeut.dev` was tried end to end and signs a member in on
the VM.

- The VM is `forge-bbs.exe.xyz`, on the tailnet as `forge-bbs` tagged
  `tag:iap-client`, running in bastion mode with the web front end on.
- The data was copied with `deploy/migrate-from-fly.sh` at 00:57 UTC. The
  old database was compared afterwards and had nothing newer: no post, chat
  message or member was left behind.
- Identity lookups go to `https://auth.forgeut.dev`, because the tailnet
  ACL does not let the VM reach the proxy's HTTP port.
- Since 2026-12-20 a merge to `main` deploys to the VM, once its tests
  pass: see [Deploy](#deploy). `deploy/deploy.sh` still works by hand.

Still to do:

- **The web side on forge-proxy:** an `UPSTREAMS` entry
  `bbs.forgeut.dev=http://forge-bbs:8080` and a certificate for
  `bbs.forgeut.dev` on the proxy's Fly app. Until then
  `https://bbs.forgeut.dev` does not answer.
- ~~**The old Fly app `forge-bbs`.**~~ Destroyed 2026-12-20, with its
  volume. Its database was copied off first and had nothing written after
  the move: the newest post, chat message and member were all from before
  00:57 UTC on the 19th. `Dockerfile`, `fly.toml`, deploy/FLY.md and
  `deploy/migrate-from-fly.sh` went with it; they are in the history.
- **Tailscale ACL:** only forge-proxy's tag should reach ports 23234 and
  8080 on `forge-bbs`.
- **Tell members about the host key.** They now see forge-proxy's, so an
  ssh client that connected before warns that the host changed, once.

### Decisions already made

- It is a BBS: **boards** hold **threads**. No "spaces". Cohorts are wanted
  later.
- Chat is a lobby plus one room per joined board. Nobody creates rooms.
  Chat is deleted after seven days; threads are permanent.
- Sign-in is the "code link" flow described under "How sign-in works"
  below. Members SSH straight to the BBS; it is not placed behind the
  proxy's SSH bastion. An earlier design that put identity into SSH
  certificates was dropped and its proxy changes were reverted.
- Identity is read from the authenticated session's key
  (`sess.PublicKey()`), never from a value saved in the auth callback.
  Keep it that way: the other pattern lets one key authenticate and another
  be trusted.
- The public door has a handshake timeout, a sign-in timeout and three-strike
  address bans. These are in forge-bbs only.
- The layout has one blank row under the top menu. A roomier line-spacing
  mode was considered and turned down.

### Still open

- Releasing the forge-proxy change (above), and a GitHub repo for
  forge-bbs.
- Should forge-proxy's own SSH ports get the same timeout and bans?
- ~~Should forge-bbs and forge-forum share threads?~~ No: forge-forum is
  expected to go (see the web front end, above).
- Bans are in memory and per address. Good enough, or should they persist?
- Placeholders in the designs that nobody has decided: direct messages,
  five co-signers to propose a board, four people to start a cohort.

### Designs

The screen designs are a Claude design canvas, "Forge SSH TUI screens":
https://claude.ai/artifact/BuM7KStDb6LtRb1FiaA8Nk

Eleven screens: Main, Thread, Chat, Onboard, Shell, Boards, Cohort,
Knowledge, Events, People, and the login intro animation. Threads, Chat,
People, Onboard, the boards list and the login intro are built. The rest are the backlog, with the items under
"Not here yet" below. Names and posts in the designs are invented.

The login intro (2.4 seconds, the Forge mark lighting and the name heating
in) is specified frame by frame in
[design/login-intro.md](design/login-intro.md), with the art as characters.
It is built in `internal/tui/intro.go`, and a test checks its last frame
against the art in that file.

Palette, as in `internal/tui/styles.go`: backgrounds `#0B0E13`, `#11151C`,
`#181D26`; lines `#232936`, `#2E3645`; text `#C8CFDB`, dim `#97A1B3`; flame
`#C04058`, ember `#F26B7A`; green `#4ADE80`, cyan `#67E8F9`, amber
`#FBBF24`.

### Code notes that are easy to trip over

- Bubble Tea, Lip Gloss, Bubbles and Wish are all **v2**, imported from
  `charm.land/…/v2`. `View()` returns `tea.View`, keys arrive as
  `tea.KeyPressMsg`. The module needs Go 1.26.
- What both front ends must agree on lives in `internal/forum`: the reading
  order of a thread, how notifications group, who an `@` offers first, and
  the short wordings. Change it there, not in `internal/tui` or
  `internal/web`.
- The web pages work without JavaScript. `internal/web/static/app.js` only
  adds live updates, sending chat without a reload and `@` completion. It
  keeps a page current by fetching the same address again and swapping in
  the parts marked `data-live`, so there are no separate fragment routes.
- SSH does not forward `COLORTERM`, so the server forces true color
  (`FORGE_BBS_COLORS=auto` turns that off). Without it the palette is
  downsampled to 256 colors and looks wrong.
- Lip Gloss ends each styled run with a reset, which would leave gaps in the
  background. `paint()` and `selected()` in `styles.go` put the background
  back after every reset. Use them for anything that spans a row.
- The live-update closure in `cmd/forge-bbs/main.go` waits on a `ready`
  channel before calling `p.Send`, because the hub can fire before the
  program exists.
- `wish.Fatalln` writes to the session's stderr. The end-to-end tests read
  both streams for that reason.
- Set `FORGE_BBS_SCREENS=<dir>` when running the `internal/tui` tests to
  dump each screen as text.

## What is in this version

- **Posts.** (Called threads until December 2026, and still `threads` in the
  code and database. On screen a post is the top-level item and the replies
  under it are its thread.) Your boards down the left, and a board's posts beside them as
  a column of cards: each post whole, with its title, who wrote it, what it
  says (the first twelve lines of a long one) and what its links lead to.
  `enter` opens one, which is where its replies are. A new member starts in `general` only; `b` lists
  every board with a checkbox to join or leave it. Start a post (discussion, question or show), reply (`r` answers the selected reply, `R` the original post),
  mark a reply helpful. Unread posts
  are marked, per person.
- **Long posts scroll.** When a post or a card is taller than the screen,
  `j` goes further through it before it goes to the next one, and `k`
  comes back the same way.
- **Deep replies fold.** Four levels of replies are shown under a post.
  Anything deeper is a "N more replies" line under the fourth; `enter` on
  that reply steps into it as a sub-thread, where the count starts again,
  and `h` steps back out. Replying at the fold, or opening a notification
  for a deep reply, steps in for you. The depth is `foldDepth` in
  `internal/tui/threads.go`.
- **Your feed and notifications.** At the top of the left column. The feed
  is every post on the boards you have joined. Lists are in order of when
  each post was started, newest first; a reply does not move a post.
  Notifications are replies to your posts and replies, and `@handle`
  mentions, from the last 30 days: one row a post, grouped by board.
  Nothing is stored for them; they are read from the posts, and "new" is
  the same read mark threads already keep.
- **Links show what they lead to.** A link to a picture shows the picture
  under the post, and a link to a page shows a card with the page's title,
  a line or two of what it says, and its picture. In posts and replies,
  not in chat. See [Link previews](#link-previews).
- **esc stops typing before it discards.** In a new post or a reply, the
  first `esc` only takes the keyboard out of the text, as in vim, so `:w`
  can be typed to post it; `i` or `enter` goes back to writing. A second
  `esc` closes it, and the first says so if that would lose a draft.
- **Links open from the terminal.** Every address in a post, and the title
  of every preview card, is a hyperlink: a terminal that follows those
  opens one on cmd-click or ctrl-click, however the address wrapped. `y`
  copies the selected post's link to your clipboard, and asks which when
  there are several. (The BBS cannot open a browser on your machine; both
  of these are your terminal's doing, through OSC 8 and OSC 52.)
- **Deleting.** You can delete a post or reply you wrote; a moderator can
  delete anyone's. See [Deleting and moderators](#deleting-and-moderators).
- **@ completes handles.** Type `@` in a post, a reply or chat and the
  first three matching members appear above the text, narrowing as you
  type. `tab` or `enter` picks one, the arrows choose, `esc` closes the
  list. People in the post or room come first.
- **Chat.** A lobby plus one room per board you have joined. Nobody creates
  rooms. Messages are live for everyone connected and are deleted after seven
  days. Select a run of messages and press `t` to turn them into a post.
- **People.** A directory you can filter by skill, name or handle. Each person
  says what they can help with, what they are learning, and whether they are
  open to mentoring, pairing or giving a talk.

Not here yet: knowledge, events, cohorts, proposing a board, direct
messages, search, and the non-interactive commands (`ssh … digest`).

## Run it locally

Dev mode needs no proxy. It trusts whatever SSH username you connect with, so
it only ever belongs on localhost.

```sh
go mod tidy                      # first time: resolves and writes go.sum
FORGE_BBS_DEV=1 go run ./cmd/forge-bbs
```

Then, in other terminals:

```sh
ssh -p 23234 clint@localhost
ssh -p 23234 jake@localhost      # a second member, to see chat update live
```

Dev mode also serves the web front end at <http://127.0.0.1:23280>. You are
`dev` until you open `/dev/as/clint`, which makes that browser the same
member as `ssh clint@localhost`. A second browser profile at `/dev/as/jake`
is a second member.

Add `-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null` if you wipe
`data/` often; the host key is generated on first start and lives there.

Press `?` inside the app for the keys. `:` opens a command line along the
bottom, as in vim (`:w`, `:q`, `:b go`, `:chat lobby`, `:12`), and `ctrl+k`
opens the same commands as a list to search. In a text box `:` is a letter,
so there `ctrl+k` is the way in, and `:` typed into the empty search turns
it into the command line. `cmd+k` is the browser's only: a terminal keeps
`cmd` keys for itself.

## How sign-in works

forge-bbs has no accounts of its own. forge-proxy keeps the table of which
SSH key belongs to which Forge member, and forge-bbs asks it.

1. A member runs `ssh bbs.forgeut.dev`. forge-bbs accepts any SSH key: all
   SSH proves is that the client holds the key.
2. forge-bbs asks forge-proxy who that key belongs to.
3. If forge-proxy knows, the member is in. Their name, email and roles are
   refreshed from the answer.
4. If the key is new, forge-bbs asks forge-proxy for a one-time link and
   shows it, with the key's fingerprint. The member opens the link, checks
   the fingerprint, and signs in with Slack. forge-proxy binds the key to
   their account.
5. forge-bbs has been polling in the meantime. When the answer changes, the
   screen moves on by itself to the welcome steps.

Things worth knowing:

- The SSH username means nothing. Only the key decides who you are.
- forge-bbs asks on every connection and keeps no copy of the key table, so
  removing a key at the proxy takes effect on the next connection.
- If forge-proxy is unreachable or rejects the service token, nobody gets in
  and nobody is sent to enroll.
- Certificates and passwords are refused.
- Keys linked here also work on forge-proxy's SSH bastion ports, and the
  reverse: it is one key table.

`internal/identity` is the client for the proxy's API, and
`internal/tui/gate.go` is the link screen.

### Behind forge-proxy's SSH bastion

Set `FORGE_BBS_SSH_CA` to forge-proxy's SSH CA public key and members SSH
to forge-proxy instead. Its bastion checks their key, links a new one, and
then opens its own connection to forge-bbs with a two-minute certificate
signed by that CA. forge-proxy's README, "Applications behind the bastion",
is the other half of this.

- forge-bbs accepts only a user certificate that CA signed, inside its
  validity window, whose one principal is the SSH username. A member's own
  key, a certificate from anyone else and a password are all refused.
- The certificate's `forge-fingerprint@forgeut.dev` extension holds the
  fingerprint of the key the member signed in to the proxy with. forge-bbs
  asks forge-proxy who that key belongs to, exactly as it does for a key
  that connects directly, so `FORGE_BBS_PROXY_URL` and
  `FORGE_BBS_PROXY_TOKEN` are still required.
- The link screen, the sign-in timeout and the bans below are not used:
  every connection comes from forge-proxy, which has done all of that
  already. `FORGE_BBS_PROXY_PROTOCOL` must be off.
- When forge-bbs is stopping it ends each session with exit status 75. The
  bastion's `reconnect` option reads that as "bring them back", and members
  stay connected across a restart. Quitting ends with 0.
- The host key members see is forge-proxy's. forge-bbs still has its own,
  which forge-proxy checks against its `known_hosts`.
- The SSH port must be reachable by forge-proxy only (Tailscale ACL).

`internal/identity/bastion.go` is the check, and the end-to-end tests in
`cmd/forge-bbs/bastion_test.go` cover each thing that must be refused.

### Limits on the public door

Anyone on the internet can reach the SSH port, so three limits apply before
sign-in:

- **Handshake timeout.** A connection that has not finished the SSH
  handshake in 30 seconds is dropped.
- **Sign-in timeout.** A new key gets five minutes on the link screen
  (`FORGE_BBS_LOGIN_TIMEOUT`). Then the session is closed. Asking for a new
  link does not add time.
- **Bans.** Three failures from one address within 15 minutes and that
  address is refused at connect time for 15 minutes (`FORGE_BBS_BAN_AFTER`,
  `FORGE_BBS_BAN_FOR`). A failure is an SSH handshake that did not
  authenticate (a password guess, a key the client cannot sign for, a
  certificate) or a visit to the link screen that ended without signing in.
  Signing in clears the address's failures. Bans are per IP address and live
  in memory: restarting the service lifts them all.

At most 64 sessions may sit on the link screen at once.

Bans are by address, so people behind one address (an office, a meetup's
wifi) share them. And if a TCP forwarder sits in front of forge-bbs, every
member arrives from the forwarder's address: either have the forwarder send
a PROXY protocol header and set `FORGE_BBS_PROXY_PROTOCOL=1`, or set
`FORGE_BBS_BAN_AFTER=0`. Otherwise three failures ban everyone.

Name, email and roles are owned by forge-proxy. Handle, skills and the "open
to" switches are owned by the member and edited in the app.

## The web front end

The same boards, posts, chat and people in a browser, served by the same
process over the same database and the same live events. What one member
does in a browser shows up in another member's terminal at once.

- **Sign-in is forge-proxy's.** The front end sits behind forge-proxy and
  trusts its `X-Forge-*` headers once the shared proxy secret checks out.
  Anything else gets a bare 401. It has no login page and no sessions.
- **One member, two doors.** forge-proxy's user id is what an SSH key
  resolves to and what the headers carry, so it is the same member row
  either way: same handle, boards and unread marks.
- **Reached over the tailnet.** forge-proxy has the public address and
  forwards to the BBS across the Forge tailnet, as it does for the other
  apps behind it.
- **What is there:** your feed, notifications, every board, posts with
  nested replies, helpful marks, chat with "make a
  post from these messages", people and profiles, `@` completion, and live
  updates. Each post has an address (`/t/12`), which the terminal cannot
  give you.
- **Lists show posts whole.** As in the terminal, your feed and a board
  show each post's text and what its links lead to under its title. A long
  post fades out after about twelve lines; its title opens it.
- **The terminal's keys work.** `j`/`k` move a cursor, `enter` opens,
  `1 2 3` switch tabs, `r`, `R`, `+`, `n`, `b`, `m`, `M`, `h`/`l`,
  `v` then `t`, `/`, `e` and `?` do what they do over SSH, and the bottom
  line lists the keys for the screen you are on. Two are missing because
  browsers keep them: `ctrl+n`/`ctrl+p` for the next room (use `esc`, then
  `j`/`k`) and `ctrl+t` for a new post's kind. `esc` leaves a text box
  without discarding what is in it.
- **A command line, two ways.** `:` opens one along the bottom, as in vim:
  `:w` saves what you are writing, `:q` goes back (and refuses if that
  would lose something typed, until you say `:q!`), `:b go` opens a board,
  `:bn`/`:bp` step through boards or chat rooms, `:chat lobby`,
  `:people rust`, `:12` and `:$` move the cursor. It lists what fits as
  you type and `tab` completes. `ctrl+k` (`cmd+k` on a Mac) opens the same
  commands as a list to search by what they are called. Both offer only
  what the screen you are on can do. The terminal has both too, with
  `ctrl+k` on every platform. `ctrl+enter` or `cmd+enter` saves
  from inside a text box.
- **What is not:** the login animation, and folding deep replies.

[deploy/WEB.md](deploy/WEB.md) is how to turn it on.

## Deleting and moderators

A member can delete what they wrote. A moderator can delete what anyone
wrote.

- **A reply** is gone for everyone. If other replies sit under it, they
  stay, under a line that says `[deleted]` with no name and no text.
- **A post** takes its replies with it, whoever wrote them, and the
  question before deleting says how many. Someone who has it open is put
  back on the list and told it was deleted.
- **It asks first.** In the terminal `D` asks and a second `D` deletes; any
  other key calls it off (`:delete` asks too, `:delete!` does not). On the
  web the `delete` link under a post leads to a page that shows what is
  about to go, with the button on it.
- **Nothing is removed from the database.** The row is marked with who
  deleted it and when (`deleted_by`, `deleted_at` on `posts` and
  `threads`), and every query leaves marked rows out. Bringing one back is
  setting `deleted_at` to 0 by hand; there is no button for it.

Who is a moderator:

- **Anyone forge-proxy gives the `admin` or `moderator` role.**
- **Anyone an admin makes one here.** In the terminal, `M` on a person in
  people; on the web, the button on their page (`/u/handle`). The same
  again takes it back. Only an admin sees either, and an admin is whoever
  forge-proxy says is one, so the BBS cannot be talked into it.
- **From the server**, when nobody has the admin role yet:

  ```sh
  sudo -u forge-bbs FORGE_BBS_DATA_DIR=/var/lib/forge-bbs forge-bbs moderator clint
  sudo -u forge-bbs FORGE_BBS_DATA_DIR=/var/lib/forge-bbs forge-bbs moderator clint off
  ```

  This works while the server is running. A member connected over SSH at
  the time gets the change on their next connection.

A moderator's page says so. A moderator can delete, and nothing else: they
cannot make other moderators.

Not done: editing a post, deleting chat messages (chat clears itself after
seven days), and a list of what was deleted and by whom.

## Link previews

The first three links in a post or reply are looked at, and what is there
is drawn under it. Links inside a ``` block are left alone.

- **A link to a picture** (PNG, JPEG, GIF or WebP) shows the picture. A GIF
  shows its first frame.
- **A link to a page** shows a card: the site, the page's title, up to two
  lines of its description, and its picture if it names one. These come
  from the page's Open Graph and Twitter card tags, and its `<title>`.
- **Anything else** (a PDF, a video, a page with no title, a link that does
  not answer) stays a plain link.

The server does the fetching, once per address, the first time a post with
that link is opened. Nobody waits for it: the post is drawn at once and the
preview appears when it is ready, in every open browser and terminal. A
member's browser or terminal only ever talks to the BBS, so the site that
was linked does not learn who read the post.

**In the terminal** the pictures are real pictures where the terminal can
draw them. Bubble Tea asks the terminal what it supports the first time a
post with a picture is on screen, and uses the best of:

| Terminal | How the picture is drawn |
|---|---|
| kitty, Ghostty | The Kitty graphics protocol |
| iTerm2, WezTerm | iTerm2's inline images |
| Others that report Sixel (foot, Windows Terminal, …) | Sixel |
| Everything else | Colored half blocks: two pixels a cell |

With half blocks a linked picture is still drawn, since it is big enough
to make out, but a card is its words only. A picture is sent to a terminal
once, the first time it is on screen, as a PNG the size it is drawn at.

**What is kept.** `link_previews` in the database has one row per address:
what kind of thing it is and the page's words. Pictures are files in
`media/` in the data directory, each named by the SHA-256 of its bytes and
served to members at `/media/<name>`. A stored picture is always a JPEG or
PNG encoded here, at most 1200 pixels on its long side, never the bytes
the other site sent. A link with nothing to show is remembered too, and
tried again a day later if its post is opened, or sooner after a restart:
starting forgets every link that had nothing to show. A preview is not refreshed
once it exists. If `media/` is lost the posts still open, and each picture
is fetched again when its post is.

**What the fetcher will not do.** Members choose the addresses, so it must
not be a way to reach things only the server can reach. It connects only
to public addresses: loopback, private networks, link-local addresses
(cloud metadata), and the tailnet's range are refused, checked on the
address actually connected to, so a name that resolves to one of them, or
a redirect to one, is refused as well. It speaks only http and https,
follows five redirects, gives one address 15 seconds, reads the first 3 MB of a page, and takes pictures up to 10 MB and 25 megapixels. A page's
words are stripped of control characters before they are stored, so a
title cannot send escape codes to a terminal.

`FORGE_BBS_PREVIEWS=off` turns all of it off: nothing is fetched and links
are links. `internal/preview` is the fetching and the pictures,
`internal/tui/previews.go` the terminal side, and the `previews` list on
each post in the API is what the mobile apps would draw (they do not yet).

Not done: previews in chat, uploading a picture, video and animation, and
a way for a member to turn pictures off for themselves.

## Versions and releases

The BBS has one version, and it is a git tag. To move every part up:

```sh
git tag v0.3.0 && git push origin v0.3.0      # on the newest commit of main
```

| Part | What the tag does |
|---|---|
| The server (the web front end and SSH are one binary) | Deployed again, built as `0.3.0`. It says so when it starts, and `forge-bbs version` prints it. A tag that is not on the newest commit of main is not deployed. |
| The desktop app | A GitHub release `v0.3.0` with the macOS disk image, and the Windows and Linux installers. These are the only downloads. |
| The mobile apps | Nothing is built or published. The next build of either app is `0.3.0`: Android asks at build time, iOS when `xcodegen` is run. |

Nothing has a version number written in it. Each part asks
[scripts/version.sh](scripts/version.sh), which reads the newest `v*` tag.
Between tags a merge to main still deploys, as `0.3.0+4.g1a2b3c4`: four
commits past 0.3.0.

## The desktop app

[desktop/](desktop/) is the web front end in a window of its own for macOS,
Windows and Linux, with desktop notifications for replies and @mentions and
a tray icon that keeps it running. It is a Tauri shell around
`https://bbs.forgeut.dev`, so it has no copy of the BBS to keep in step.
[desktop/README.md](desktop/README.md) covers running, building and
releasing it. The builds are not signed yet.

## Deploy

It runs on an exe.dev VM, `forge-bbs.exe.xyz`, behind forge-proxy.

**A merge to `main` deploys it.** `.github/workflows/deploy.yml` runs the
tests and then `deploy/deploy.sh`, which builds the binary, installs it on
the VM and restarts the service. The restart ends every SSH session with
exit status 75 and forge-proxy's bastion brings members back. A deploy that
fails to start shows the service's last log lines in the workflow run.

The workflow reaches the VM with the `BBS_DEPLOY_KEY` secret, an SSH key
registered at exe.dev for that one VM (`ssh exe.dev ssh-key list` shows it,
labelled `github-actions-deploy`). To rotate it: make a new key, add it with
`ssh exe.dev ssh-key add --vm=forge-bbs`, set the secret, remove the old
one. `deploy/known_hosts` is the host key the workflow expects from
exe.dev; if exe.dev changes it, the deploy stops until that file is
updated.

[deploy/RUNBOOK.md](deploy/RUNBOOK.md) is how the VM was set up and how to
deploy by hand, and [deploy/WEB.md](deploy/WEB.md) is the web front end.

## Configuration

| Variable | Default | |
| --- | --- | --- |
| `FORGE_BBS_ADDR` | `127.0.0.1:23234` | Listen address. |
| `FORGE_BBS_DATA_DIR` | `data` | Holds `bbs.db`, the SSH host key, and `media/`, the pictures kept for link previews. Keep it on a persistent disk. |
| `FORGE_BBS_SSH_CA` | | forge-proxy's SSH CA public key (`ssh-ed25519 AAAA…`), logged by the proxy at start as `ssh_ca_public_key`. Setting it puts forge-bbs behind the proxy's SSH bastion. Two keys separated by a comma are both trusted, for rotating the CA. |
| `FORGE_BBS_PROXY_URL` | | How to reach forge-proxy, for example `http://forge-proxy:8080` over the tailnet. Required unless dev mode is on. |
| `FORGE_BBS_PROXY_HOST` | | Sent as the Host header. Set it to forge-proxy's `AUTH_HOST` when the URL is a tailnet address. |
| `FORGE_BBS_PROXY_TOKEN` | | This service's token from forge-proxy's `SSH_SERVICE_TOKENS`. Required unless dev mode is on. |
| `FORGE_BBS_LOGIN_TIMEOUT` | `5m` | How long a new key may sit on the sign-in link screen. At least `30s`. |
| `FORGE_BBS_BAN_AFTER` | `3` | Failures from one address before it is banned. `0` turns banning off. |
| `FORGE_BBS_BAN_FOR` | `15m` | How long a ban lasts, and the window the failures must fall in. |
| `FORGE_BBS_PROXY_PROTOCOL` | | `1` reads the client's address from a PROXY protocol header. Only behind a forwarder that sends one, and only if nothing else can reach the port: anyone who can connect directly could claim any address. |
| `FORGE_BBS_COLORS` | | Full 24-bit color is sent to every client. Set to `auto` to let the server guess per client instead; over SSH that guess is usually 256 colors, which muddies the palette. |
| `FORGE_BBS_INTRO` | | The login animation plays when a member connects, if their terminal is at least 79 by 17. Set to `off` to turn it off for everyone. Each member can turn it off for themselves in their profile. |
| `FORGE_BBS_PREVIEWS` | | Links in posts are fetched and shown with a preview: see [Link previews](#link-previews). Set to `off` to fetch nothing and leave links as links. The pictures are kept in `media/` in the data directory. |
| `FORGE_BBS_IMAGES` | | How terminals are sent pictures. Unset, each terminal is asked what it can draw. `kitty`, `iterm2`, `sixel` or `blocks` sends that to every terminal without asking: for trying a terminal the check gets wrong, not for production, since a terminal that does not speak the protocol shows nothing or garbage. |
| `FORGE_BBS_DEV` | | `1` turns authentication off and uses the SSH username as the identity. Refuses to start if the proxy settings are also set. Also serves the web front end on `127.0.0.1:23280`. |

The web front end has its own settings, all unset by default, which leaves
it off: `FORGE_BBS_WEB_ADDR`, `FORGE_BBS_PROXY_SECRET`,
`FORGE_BBS_SLACK_TEAM_ID`, `FORGE_BBS_WEB_URL`, `FORGE_BBS_AUTH_URL` and
`FORGE_BBS_SSH_HOST`. They are
described in [deploy/WEB.md](deploy/WEB.md#settings).

## Layout

```
cmd/forge-bbs       server wiring, config, the end-to-end tests
internal/identity   client for forge-proxy's SSH service API, dev identities
internal/store      SQLite schema and queries
internal/guard      failed-attempt counting and address bans
internal/hub        live events and who is online
internal/forum      what both front ends share: thread order, notification grouping, wordings
internal/preview    link previews: fetching what a link leads to, and keeping its picture
internal/tui        the Bubble Tea program: sign-in link, threads, chat, people
internal/web        the browser front end: proxy sign-in, pages, live events; and the JSON API the mobile apps use
deploy              runbook and web front end guide; systemd unit, env example, the deploy script
mobile              the iOS and Android apps: a Rust core, a Swift and a Kotlin wrapper, the screens
```

## The mobile apps

[mobile/](mobile/README.md) holds an iOS app and an Android app over one
client written in Rust. They talk to a JSON API at `/api/v1`, served by the
web front end behind the same sign-in: `internal/web/api.go` is the
addresses and `internal/web/api_wire.go` the shapes. The API says what the
pages say, already worked out by `internal/forum`, so nothing about
ordering or wording is decided on a phone.

Written 2026-12-20 and not yet run on a phone or deployed.
[mobile/README.md](mobile/README.md) says exactly what has and has not been
checked, and what is undecided about signing in.

Boards are seeded on first start from the list at the top of
`internal/store/store.go`.

## Tests

```sh
go test -race ./...
```

`cmd/forge-bbs` starts a real server on a random port, with a stand-in for
forge-proxy's API, and connects to it with an SSH client: a new key that gets
the link and then signs in, linked keys, and each thing that must be refused.
`internal/web` sends requests shaped like forge-proxy's and checks the pages,
what is refused, and the live event stream.
