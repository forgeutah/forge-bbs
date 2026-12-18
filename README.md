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
| forge-bbs | `~/Code/forgeutah/forge-bbs` | New. **Not a git repo yet**, nothing committed or pushed. |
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

All of the code was written and tested in a sandbox that could not download
Go modules, so:

- **Neither test suite has run on a real machine with the real dependencies.**
  Run `go test -race ./...` in both repos first.
- In the sandbox, both suites passed with `github.com/mattn/go-sqlite3`
  standing in for `modernc.org/sqlite`. The code in these repos imports
  `modernc.org/sqlite` (`internal/store/driver.go` here); only the test run
  used the stand-in. One existing forge-proxy test (a cascade delete) failed
  there because the stand-in ignores the `foreign_keys` pragma. It should
  pass with the real driver; check that it does.
- `go mod tidy` has been run here on the Mac (`go.mod` and `go.sum` exist),
  and the app has been run locally in dev mode.
- The screens were checked by text dumps and by one screenshot taken before
  the color fix (the server now always sends 24-bit color). Nobody has
  looked at the fixed colors in a real terminal yet.
- The sign-in flow has only run against the fake proxy in
  `cmd/forge-bbs/e2e_test.go`, never against a real forge-proxy.
- `FORGE_BBS_PROXY_PROTOCOL=1` is covered by wiring only. It has not been
  tried behind a real forwarder.
- There is no Makefile. Use the `go` commands in this file directly.

### Deployment: blocked on where it runs

Nothing is deployed. The plan was an exe.dev VM at `bbs.forgeut.dev`, and
`deploy/deploy.sh`, `deploy/forge-bbs.service` and `deploy/RUNBOOK.md` were
written for a plain Linux VM reached over SSH. Then it turned out that
exe.dev only accepts HTTPS from the internet: its VMs have no public IP and
no raw TCP, so members cannot `ssh` to a BBS hosted there directly.

Options on the table, none chosen:

1. **A VM with a public IP** (any VPS). The deploy script and systemd unit
   work as they are. Simplest. forge-proxy is thought to run on a
   DigitalOcean droplet named `forge-auth-proxy`; confirm that, and whether
   the BBS could sit on it or beside it.
2. **Fly.io.** Raw TCP services are supported, so external port 22 can map
   to 23234. Needs a `Dockerfile` and `fly.toml` (not written), a dedicated
   IPv4, a volume for the data directory, auto-stop off and exactly one
   machine (chat and presence live in memory). Bans need the client's real
   address, so the service would use Fly's PROXY protocol handler with
   `FORGE_BBS_PROXY_PROTOCOL=1`; that pairing is unverified. There are
   forum reports of TCP resets on Fly.
3. **exe.dev plus a small public forwarder** that passes TCP to the VM over
   the tailnet. Same PROXY protocol concern as Fly.

Wherever it lands:

- The BBS must reach forge-proxy's auth host privately (the env example
  assumes the tailnet: `FORGE_BBS_PROXY_URL=http://forge-proxy:8080`,
  `FORGE_BBS_PROXY_HOST=auth.forgeut.dev`). Confirm those against the real
  proxy.
- The data directory holds the SSH host key. Losing it makes every member's
  SSH client warn that the host changed.
- Members should be able to type `ssh bbs.forgeut.dev` with no port, so
  port 22 on that name has to reach the BBS. On a VPS that means moving the
  machine's own sshd to another port or address, or listening on 22 only on
  a second IP.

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

- Where the BBS is hosted (above).
- Releasing the forge-proxy change (above), and `git init` plus a GitHub
  repo for forge-bbs.
- Should forge-proxy's own SSH ports get the same timeout and bans?
- Should forge-bbs and forge-forum share threads?
- Bans are in memory and per address. Good enough, or should they persist?
- Placeholders in the designs that nobody has decided: direct messages,
  five co-signers to propose a board, four people to start a cohort.

### Designs

The screen designs are a Claude design canvas, "Forge SSH TUI screens":
https://claude.ai/artifact/BuM7KStDb6LtRb1FiaA8Nk

Ten screens: Main, Thread, Chat, Onboard, Shell, Boards, Cohort, Knowledge,
Events, People. Threads, Chat, People and Onboard are built. The rest are
the backlog, with the items under "Not here yet" below. Names and posts in
the designs are invented.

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

- **Threads.** Boards down the left, a board's threads in the middle, a
  preview on the right. Start a thread (discussion, question or show), reply,
  mark a reply helpful, accept an answer on your own thread. Unread threads
  are marked, per person.
- **Chat.** A lobby plus one room per board you have joined. Nobody creates
  rooms. Messages are live for everyone connected and are deleted after seven
  days. Select a run of messages and press `t` to turn them into a thread.
- **People.** A directory you can filter by skill, name or handle. Each person
  says what they can help with, what they are learning, and whether they are
  open to mentoring, pairing or giving a talk.

Not here yet: knowledge, events, cohorts, the boards directory, direct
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

See [deploy/RUNBOOK.md](deploy/RUNBOOK.md). It needs a forge-proxy release
with the SSH service API (`SSH_SERVICE_TOKENS`).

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
| `FORGE_BBS_DEV` | | `1` turns authentication off and uses the SSH username as the identity. Refuses to start if the proxy settings are also set. |

## Layout

```
cmd/forge-bbs       server wiring, config, the end-to-end SSH tests
internal/identity   client for forge-proxy's SSH service API, dev identities
internal/store      SQLite schema and queries
internal/guard      failed-attempt counting and address bans
internal/hub        live events and who is online
internal/tui        the Bubble Tea program: sign-in link, threads, chat, people
deploy              systemd unit, env example, deploy script, runbook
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
