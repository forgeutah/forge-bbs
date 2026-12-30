# The web front end

forge-bbs serves the same boards, posts, chat and people to a browser. It is
the same process as the SSH server, with the same database and the same live
events, so a post made in a browser shows up in a terminal at once and the
other way round.

It is off until `FORGE_BBS_WEB_ADDR` is set. This page turns it on for a
VM that is on the Forge tailnet, which is the setup in
[RUNBOOK.md](RUNBOOK.md). Nothing on this page has been done yet.

## How a browser gets in

```
browser ──HTTPS──▶ forge-proxy ──tailnet──▶ forge-bbs :8080
                   (Slack sign-in)          (trusts X-Forge-* headers)
```

- forge-proxy signs the member in and forwards the request with its
  `X-Forge-*` identity headers and the shared `X-Forge-Proxy-Secret`.
- forge-bbs believes those headers only when the secret matches. Anything
  else gets a bare `401`. Only `/healthz` answers without it.
- The member is looked up by forge-proxy's user id, which is also what an
  SSH key resolves to. Someone who has used the BBS over SSH finds their
  handle, boards and unread marks already there.

This is the arrangement forge-forum uses, with the same headers.

## Turn it on

You need forge-proxy's `PROXY_SECRET` and `SLACK_TEAM_ID`, both from its
env file, and the VM already on the tailnet (RUNBOOK.md, step 3).

1. On the BBS VM, add to `/etc/forge-bbs.env`:

   ```sh
   FORGE_BBS_WEB_ADDR=:8080
   FORGE_BBS_PROXY_SECRET=<forge-proxy's PROXY_SECRET>
   FORGE_BBS_SLACK_TEAM_ID=<T…>
   FORGE_BBS_WEB_URL=https://<web host>
   FORGE_BBS_AUTH_URL=https://auth.forgeut.dev
   ```

   Set the address and the secret together. With one and not the other
   forge-bbs refuses to start, and that takes SSH down too.

2. `sudo systemctl restart forge-bbs`, then on the VM:

   ```sh
   curl -s  http://127.0.0.1:8080/healthz      # ok
   curl -si http://127.0.0.1:8080/ | head -1   # HTTP/1.1 401 Unauthorized
   ```

   The log says `web front end listening`. `web front end is not running`
   means the port could not be opened; SSH carries on regardless.

3. In the Tailscale ACL, allow only forge-proxy's tag to reach port 8080 on
   this node. From the forge-proxy machine, `curl http://forge-bbs:8080/healthz`
   prints `ok`.

4. On forge-proxy, append the BBS to `UPSTREAMS` and restart it:

   ```text
   UPSTREAMS=<existing entries>;<web host>=http://forge-bbs:8080
   ```

5. Point DNS for `<web host>` at forge-proxy, if it does not already.

6. Open `https://<web host>` in a browser. A first visit lands on the
   welcome page; a member who has used SSH lands on their feed.

`<web host>` can be the name members SSH to, as long as that name points at
forge-proxy and forge-proxy forwards the SSH port to the BBS (RUNBOOK.md,
"giving members a way in"). Then `ssh bbs.forgeut.dev` and
`https://bbs.forgeut.dev` are the same place.

## Settings

| Variable | |
|---|---|
| `FORGE_BBS_WEB_ADDR` | Where the web front end listens. Setting it is what turns it on. |
| `FORGE_BBS_PROXY_SECRET` | forge-proxy's `PROXY_SECRET`. Required once the front end is on. Several values separated by commas are all accepted, for rotating it. |
| `FORGE_BBS_SLACK_TEAM_ID` | When set, a request for any other workspace is refused. A member with no Slack identity (signed in to forge-proxy with LinkKeys alone) is not checked against it. |
| `FORGE_BBS_WEB_URL` | The public address. forge-proxy rewrites the `Host` header, so this is how a form post from an older browser is recognised as coming from the site's own pages. |
| `FORGE_BBS_AUTH_URL` | Where "account and sign out" links to: forge-proxy's portal. Defaults to `FORGE_BBS_PROXY_URL` only when that is an `https://` address, so set it when the proxy is reached over the tailnet. |
| `FORGE_BBS_SSH_HOST` | The name in the footer's `ssh …` hint. Default `bbs.forgeut.dev`. |

## Afterwards

- **Rotating the proxy secret:** set `FORGE_BBS_PROXY_SECRET=<new>,<old>`
  and restart the BBS, change forge-proxy's `PROXY_SECRET` and restart it,
  then set `FORGE_BBS_PROXY_SECRET=<new>`.
- **Turning it off:** remove `FORGE_BBS_WEB_ADDR` and
  `FORGE_BBS_PROXY_SECRET` together, restart, and remove the `UPSTREAMS`
  entry.
- **Signing out** is forge-proxy's job. The footer links to its portal.
- **"Online"** counts a member with a browser tab open the same as one with
  an SSH session.

## Things to know

- **Two things keep strangers out.** The proxy secret, which every request
  must carry, and the tailnet ACL (step 3), which keeps everything but
  forge-proxy from reaching the port at all. Keep both.
- **One process, still.** Presence and live events are in memory, as they
  are for SSH.
- **Not yet tried behind a real forge-proxy.** The pages, the header checks
  and the live updates are covered by tests, with requests shaped like
  forge-proxy's, and were tried in a desktop browser in dev mode.
