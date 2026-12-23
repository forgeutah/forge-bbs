#!/usr/bin/env bash
# Build forge-bbs for the VM and install or upgrade it there.
#
#   BBS_SSH="ssh forge-bbs.exe.xyz" deploy/deploy.sh
#
# BBS_SSH is the command that runs a shell command on the VM. It is split on
# spaces, so it may carry flags or a relay.
#
# The script never overwrites /etc/forge-bbs.env once it exists, and never
# touches /var/lib/forge-bbs (the database and the SSH host key).
set -euo pipefail

cd "$(dirname "$0")/.."
: "${BBS_SSH:=ssh forge-bbs.exe.xyz}"
read -r -a SSH <<<"$BBS_SSH"

remote() { "${SSH[@]}" "$1"; }
push() { "${SSH[@]}" "cat > $2" <"$1"; }

version=$(scripts/version.sh)
echo "==> building linux/amd64 binary, version $version"
mkdir -p bin
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$version" -o bin/forge-bbs-linux-amd64 ./cmd/forge-bbs

echo "==> copying files"
push bin/forge-bbs-linux-amd64 /tmp/forge-bbs.new
push deploy/forge-bbs.service /tmp/forge-bbs.service
push deploy/forge-bbs.env.example /tmp/forge-bbs.env.example

echo "==> installing"
remote 'set -e
id -u forge-bbs >/dev/null 2>&1 || sudo useradd --system --no-create-home --shell /usr/sbin/nologin forge-bbs
sudo install -m 0755 /tmp/forge-bbs.new /usr/local/bin/forge-bbs
sudo install -m 0644 /tmp/forge-bbs.service /etc/systemd/system/forge-bbs.service
fresh=0
if ! sudo test -e /etc/forge-bbs.env; then
  sudo install -m 0600 -o root -g root /tmp/forge-bbs.env.example /etc/forge-bbs.env
  fresh=1
fi
rm -f /tmp/forge-bbs.new /tmp/forge-bbs.service /tmp/forge-bbs.env.example
sudo systemctl daemon-reload
sudo systemctl enable forge-bbs >/dev/null 2>&1
if [ "$fresh" = 1 ]; then
  echo "installed a new /etc/forge-bbs.env from the example."
  echo "fill in FORGE_BBS_SSH_CA or FORGE_BBS_PROXY_TOKEN (see deploy/RUNBOOK.md), then: sudo systemctl restart forge-bbs"
  exit 0
fi
sudo systemctl restart forge-bbs
sleep 2
systemctl is-active forge-bbs || { sudo journalctl -u forge-bbs -n 20 --no-pager; exit 1; }
echo "host key fingerprint (members will be asked to trust this):"
sudo ssh-keygen -lf /var/lib/forge-bbs/host_ed25519.pub'

echo "==> deployed"
