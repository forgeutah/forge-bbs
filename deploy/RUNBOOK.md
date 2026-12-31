# Forge BBS runbook

How to run forge-bbs on a plain VM and connect it to forge-proxy. This is
how it runs today, on `forge-bbs.exe.xyz`.

forge-bbs is one Go binary under systemd. It keeps its database and SSH host
key in `/var/lib/forge-bbs` and reads its settings from `/etc/forge-bbs.env`.
Members SSH to it directly. It asks forge-proxy, over the Forge tailnet, who
each SSH key belongs to.

## Deploy or upgrade the binary

A merge to `main` does this by itself (`.github/workflows/deploy.yml`). By
hand, from a checkout, with Go installed:

```sh
BBS_SSH="ssh forge-bbs.exe.xyz" deploy/deploy.sh
```

`BBS_SSH` is whatever command runs a shell command on the VM. The script
builds a static linux/amd64 binary, installs it with the systemd unit and
restarts the service. It creates `/etc/forge-bbs.env` from the example on
first run and never overwrites it afterwards. On that first run it stops
before starting the service, because the token is not filled in yet.

## First-time setup

| Step | What to do | Where |
|---|---|---|
| 1 | Generate a service token: `openssl rand -hex 32`. | anywhere |
| 2 | Add `bbs=<token>` to `SSH_SERVICE_TOKENS` in forge-proxy's env file and restart forge-proxy. It logs `ssh_service_api_enabled services=bbs`. | proxy VM |
| 3 | Join the BBS VM to the Forge tailnet with a tag forge-proxy's ACL lets reach the proxy's HTTP port. | BBS VM |
| 4 | Put the same token in `FORGE_BBS_PROXY_TOKEN`. Check `FORGE_BBS_PROXY_URL` and `FORGE_BBS_PROXY_HOST`. `sudo systemctl restart forge-bbs`. | BBS VM |
| 5 | Give members a way in (below). | depends |
| 6 | Optional: turn the web front end on ([WEB.md](WEB.md)). | BBS VM and proxy |

Check step 4 from the BBS VM. This should print `{"error":"bad_fingerprint"}`,
which means the token and the Host header were accepted:

```sh
sudo sh -c '. /etc/forge-bbs.env; curl -s -H "Host: $FORGE_BBS_PROXY_HOST" \
  -H "Authorization: Bearer $FORGE_BBS_PROXY_TOKEN" "$FORGE_BBS_PROXY_URL/internal/ssh/identity?fingerprint=x"'
```

`{"error":"unauthorized"}` means the token does not match. An HTML page means
the Host header is not forge-proxy's `AUTH_HOST`.

### Step 5: giving members a way in

Members need to open a raw TCP connection to the BBS's SSH port
(`FORGE_BBS_ADDR`, 23234 by default). That is plain SSH, not HTTPS, so an
HTTPS-only edge cannot carry it. exe.dev's inbound traffic is HTTPS only, so
a BBS on an exe.dev VM needs a machine with a public IP in front of it that
forwards TCP to the BBS over the tailnet. The forwarder must pass bytes
through untouched: forge-bbs is the SSH endpoint, and its host key is the one
members see.

Whatever the forwarder is, keep the BBS port closed to everything else
(Tailscale ACL: only the forwarder's tag may reach port 23234).

Behind a forwarder, forge-bbs sees every member coming from the forwarder's
address, and its ban on repeated failures is per address. Configure the
forwarder to send a PROXY protocol header and set
`FORGE_BBS_PROXY_PROTOCOL=1`, or turn bans off with `FORGE_BBS_BAN_AFTER=0`.
Leaving both at their defaults means three failed attempts by anyone lock
everyone out for 15 minutes.

If forge-bbs runs on the public machine itself, the defaults are right.

## Behind forge-proxy's SSH bastion instead

Steps 1 to 4 above stay as they are: forge-bbs still asks forge-proxy whose
key a member has. Step 5 changes. There is no forwarder; members SSH to
forge-proxy and its bastion connects here.

1. Set `FORGE_BBS_SSH_CA` in `/etc/forge-bbs.env` to the CA public key
   forge-proxy logs at start (`ssh_ca_public_key`). Leave
   `FORGE_BBS_PROXY_PROTOCOL` out. Restart.
2. On forge-proxy, add `22=forge-bbs:23234|*|reconnect` to `SSH_UPSTREAMS`
   and the BBS's host key to the proxy's `known_hosts`
   (`ssh-keyscan -p 23234 forge-bbs`). forge-proxy's deploy/FLY.md, "Putting
   an application behind the bastion", has the proxy's side in full.
3. In the Tailscale ACL, let only forge-proxy's tag reach port 23234.

With `reconnect` on the proxy's entry, restarting forge-bbs does not
disconnect anyone: sessions end with exit status 75 and the bastion starts
them again when the BBS is back.

## Everyday operations

| Task | Command (on the BBS VM) |
|---|---|
| Logs | `sudo journalctl -u forge-bbs -f` |
| Restart | `sudo systemctl restart forge-bbs` (open sessions are closed) |
| Host key fingerprint | `sudo ssh-keygen -lf /var/lib/forge-bbs/host_ed25519.pub` |
| Back up | copy `/var/lib/forge-bbs/bbs.db*` and `host_ed25519*`. `media/` can be left out: link preview pictures are fetched again when their post is next opened |
| Space used by link preview pictures | `sudo du -sh /var/lib/forge-bbs/media` |
| Make someone a moderator | `sudo -u forge-bbs FORGE_BBS_DATA_DIR=/var/lib/forge-bbs forge-bbs moderator <handle>` (add `off` to undo) |
| See bans | `sudo journalctl -u forge-bbs \| grep "address banned"` |
| Lift all bans | `sudo systemctl restart forge-bbs` (bans live in memory) |

To sign a member out everywhere, remove their key at the proxy
(`forge-proxy admin ssh-remove-key SHA256:…`). forge-bbs asks the proxy on
every connection, so the key stops working on the next one. A session that is
already open stays open until they disconnect or the BBS restarts.

To rotate the service token, add the new value to forge-proxy under a second
name (`bbs2=<new>`), restart the proxy, switch `FORGE_BBS_PROXY_TOKEN`,
restart the BBS, then remove the old entry from the proxy.
