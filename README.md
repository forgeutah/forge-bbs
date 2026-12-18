# forge-bbs

The Forge Utah community BBS: threads, chat and people in a terminal UI you
reach over SSH. One Go binary, one SQLite file.

```
ssh bbs.forgeut.dev
```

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
and [deploy/FLY.md](deploy/FLY.md) are written. Nothing is deployed.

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
- Should forge-bbs and forge-forum share threads?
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
  under it are its thread.) Your boards down the left, a board's posts in the middle, a
  preview on the right. A new member starts in `general` only; `b` lists
  every board with a checkbox to join or leave it. Start a post (discussion, question or show), reply (`r` answers the selected reply, `R` the original post),
  mark a reply helpful, accept an answer on your own post. Unread posts
  are marked, per person.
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

Add `-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null` if you wipe
`data/` often; the host key is generated on first start and lives there.

Press `?` inside the app for the keys.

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

## Deploy

See [deploy/FLY.md](deploy/FLY.md) for Fly.io, which is where it is meant
to run. [deploy/RUNBOOK.md](deploy/RUNBOOK.md) covers a plain VM instead.
Either way it needs a forge-proxy release with the SSH service API
(`SSH_SERVICE_TOKENS`).

## Configuration

| Variable | Default | |
| --- | --- | --- |
| `FORGE_BBS_ADDR` | `127.0.0.1:23234` | Listen address. |
| `FORGE_BBS_DATA_DIR` | `data` | Holds `bbs.db` and the SSH host key. Keep it on a persistent disk. |
| `FORGE_BBS_PROXY_URL` | | How to reach forge-proxy, for example `http://forge-proxy:8080` over the tailnet. Required unless dev mode is on. |
| `FORGE_BBS_PROXY_HOST` | | Sent as the Host header. Set it to forge-proxy's `AUTH_HOST` when the URL is a tailnet address. |
| `FORGE_BBS_PROXY_TOKEN` | | This service's token from forge-proxy's `SSH_SERVICE_TOKENS`. Required unless dev mode is on. |
| `FORGE_BBS_LOGIN_TIMEOUT` | `5m` | How long a new key may sit on the sign-in link screen. At least `30s`. |
| `FORGE_BBS_BAN_AFTER` | `3` | Failures from one address before it is banned. `0` turns banning off. |
| `FORGE_BBS_BAN_FOR` | `15m` | How long a ban lasts, and the window the failures must fall in. |
| `FORGE_BBS_PROXY_PROTOCOL` | | `1` reads the client's address from a PROXY protocol header. Only behind a forwarder that sends one, and only if nothing else can reach the port: anyone who can connect directly could claim any address. |
| `FORGE_BBS_COLORS` | | Full 24-bit color is sent to every client. Set to `auto` to let the server guess per client instead; over SSH that guess is usually 256 colors, which muddies the palette. |
| `FORGE_BBS_INTRO` | | The login animation plays when a member connects, if their terminal is at least 79 by 17. Set to `off` to turn it off for everyone. Each member can turn it off for themselves in their profile. |
| `FORGE_BBS_DEV` | | `1` turns authentication off and uses the SSH username as the identity. Refuses to start if the proxy settings are also set. |

## Layout

```
cmd/forge-bbs       server wiring, config, the end-to-end SSH tests
internal/identity   client for forge-proxy's SSH service API, dev identities
internal/store      SQLite schema and queries
internal/guard      failed-attempt counting and address bans
internal/hub        live events and who is online
internal/tui        the Bubble Tea program: sign-in link, threads, chat, people
deploy              Fly.io guide; systemd unit, env example, script and runbook for a VM
```

Boards are seeded on first start from the list at the top of
`internal/store/store.go`.

## Tests

```sh
go test -race ./...
```

`cmd/forge-bbs` starts a real server on a random port, with a stand-in for
forge-proxy's API, and connects to it with an SSH client: a new key that gets
the link and then signs in, linked keys, and each thing that must be refused.
