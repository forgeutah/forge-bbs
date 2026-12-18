# Forge BBS on Fly.io

forge-bbs runs as one Fly machine with one volume. Members SSH straight to
it: Fly forwards port 22 as raw TCP, so forge-bbs is the SSH endpoint and
its host key is the one members see. forge-proxy is not in the SSH path. It
is only asked, over HTTPS at `https://auth.forgeut.dev`, who a key belongs
to, and it hosts the page where a new key is linked with Slack sign-in.

The files: `Dockerfile` and `fly.toml` at the top of the repo.

## Before the first deploy: forge-proxy

forge-bbs cannot sign anyone in until the running forge-proxy has the SSH
service API. On 2026-12-17 it did not: the request below returned 404.

1. Release forge-proxy with the `internal/sshservice` change and upgrade
   the running proxy.
2. Generate a token: `openssl rand -hex 32`.
3. Add `SSH_SERVICE_TOKENS=bbs=<token>` to the proxy's environment and
   restart it. It logs `ssh_service_api_enabled services=bbs`.
4. Check from anywhere. This should print `{"error":"bad_fingerprint"}`:

   ```sh
   curl -s -H "Authorization: Bearer <token>" \
     "https://auth.forgeut.dev/internal/ssh/identity?fingerprint=x"
   ```

   `{"error":"unauthorized"}` means the token does not match. A 404 means
   the proxy is not upgraded or `SSH_SERVICE_TOKENS` is not set.

## First deploy

```sh
fly auth login
fly apps create forge-bbs                  # add --org <org> if you have several
fly volumes create forge_bbs_data --region sjc --size 1 --yes
fly secrets set --stage FORGE_BBS_PROXY_TOKEN=<token>
fly ips allocate-v4 --yes                  # dedicated IPv4, billed monthly
fly ips allocate-v6
fly deploy --ha=false
```

- Raw TCP on port 22 needs the **dedicated** IPv4. A shared one will not
  carry it.
- `--ha=false` matters every time you deploy by hand before the first
  machine exists: chat and presence live in memory, so there must be
  exactly one machine. Never `fly scale count` above 1.
- If the name `forge-bbs` is taken, pick another and change `app` in
  `fly.toml`.
- `sjc` is the region in `fly.toml`. To use another, change
  `primary_region` and create the volume there.

Then point the name at it. In Cloudflare DNS for `forgeut.dev`, add
`bbs` as an `A` record (the v4 address from `fly ips list`) and an `AAAA`
record (the v6 address), both **DNS only** (grey cloud). Cloudflare's proxy
does not carry SSH.

Check it:

```sh
fly logs                                   # "forge-bbs listening addr=0.0.0.0:23234 dev=false"
ssh-keyscan bbs.forgeut.dev | ssh-keygen -lf -   # the host key fingerprint to publish
ssh bbs.forgeut.dev                        # a new key gets the sign-in link
```

## Upgrades

Merging a pull request into `main` deploys it. The workflow in
`.github/workflows/deploy.yml` runs the tests and then `flyctl deploy`; it
also runs the tests, without deploying, on every pull request. A failing
test stops the deploy.

It needs one repository secret, set once:

```sh
fly tokens create deploy -a forge-bbs -x 8760h | gh secret set FLY_API_TOKEN -R forgeutah/forge-bbs
```

That token can deploy this app and nothing else, and expires after a year
(`-x`). When it does, deploys fail with an authentication error: run the
same line again.

To deploy by hand from a checkout instead: `fly deploy`.

Either way the machine is replaced in place, so open sessions are closed
and members reconnect. The volume, and the host key on it, stay.

## Everyday operations

| Task | Command |
|---|---|
| Logs | `fly logs` |
| Restart (closes sessions, lifts all bans) | `fly apps restart forge-bbs` |
| See bans | `fly logs \| grep "address banned"` |
| Change a setting | edit `[env]` in `fly.toml`, then `fly deploy` |
| Rotate the token | see RUNBOOK.md, using `fly secrets set` for the BBS side |
| List volume snapshots | `fly volumes snapshots list <volume id>` |

Fly snapshots the volume daily and `fly.toml` keeps them for 14 days. The
volume holds `bbs.db` and `host_ed25519`. If the host key is lost, every
member's ssh client warns that the host changed.

The image has no shell, so `fly ssh console` has nothing to run.

## Things to know

- **Client addresses.** Fly's proxy puts a PROXY protocol header in front
  of each connection and `FORGE_BBS_PROXY_PROTOCOL=1` reads it, so bans
  apply to the member's real address. The end-to-end test
  `TestProxyProtocolBansTheMembersAddressNotTheForwarder` covers this with
  a v1 header, which is what Fly sends by default, and the first deploy
  (2026-12-17) logged the member's own address on connect. A connection
  with no header, such as Fly's health check, is closed and not counted as
  a failed sign-in.
- **Who can claim an address.** Anything that can reach port 23234
  directly could send its own header. On Fly that is other apps in the
  same organization, over the private network. Keep forge-bbs in an
  organization whose other apps you trust.
- **Dropped sessions.** Fly restarts its proxies from time to time and
  there are forum reports of TCP resets. A member who is cut off has to
  reconnect.
- **The token crosses the public internet**, inside TLS, to
  `auth.forgeut.dev`. There is no tailnet in this setup.
