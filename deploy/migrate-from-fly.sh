#!/usr/bin/env bash
# Copy the BBS database from the Fly.io volume to the VM. One-off, for the
# move off Fly; delete it afterwards.
#
#   BBS_SSH="ssh forge-bbs.exe.xyz" deploy/migrate-from-fly.sh
#
# It reads from Fly and never changes anything there. On the VM it replaces
# /var/lib/forge-bbs/bbs.db, keeping the one that was there beside it.
#
# The Fly machine is running while this copies, so anything posted there
# after the copy is not carried over. Run it for real at the moment members
# stop reaching the Fly BBS (when its name is pointed elsewhere), and not
# before: until then the VM's copy is a rehearsal that goes stale.
#
# The SSH host key is not copied. Behind forge-proxy's bastion members see
# the proxy's host key, and the VM keeps its own for the proxy to check.
set -euo pipefail

: "${FLY_APP:=forge-bbs}"
: "${BBS_SSH:=ssh forge-bbs.exe.xyz}"
read -r -a SSH <<<"$BBS_SSH"
remote() { "${SSH[@]}" "$1"; }

command -v sqlite3 >/dev/null || { echo "sqlite3 is needed on this machine to check the copy"; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "${tmp:?}"' EXIT

echo "==> copying from Fly app $FLY_APP"
for f in bbs.db bbs.db-wal bbs.db-shm; do
  # The -wal and -shm files only exist while there are changes not yet
  # folded into bbs.db.
  for try in 1 2 3; do
    fly ssh sftp get "/data/$f" "$tmp/$f" -a "$FLY_APP" >/dev/null 2>&1 && break
    [ "$f" = bbs.db ] && [ "$try" = 3 ] && { echo "could not read /data/bbs.db from Fly"; exit 1; }
    sleep 2
  done
done

echo "==> checking it"
# Fold the write-ahead log into the one file, then make sure it is whole.
sqlite3 "$tmp/bbs.db" "PRAGMA wal_checkpoint(TRUNCATE);" >/dev/null
check=$(sqlite3 "$tmp/bbs.db" "PRAGMA integrity_check;")
[ "$check" = ok ] || { echo "the copy is damaged: $check. Run this again."; exit 1; }
counts=$(sqlite3 "$tmp/bbs.db" "SELECT (SELECT COUNT(*) FROM members) || ' members, ' || (SELECT COUNT(*) FROM threads) || ' posts, ' || ((SELECT COUNT(*) FROM posts) - (SELECT COUNT(*) FROM threads)) || ' replies, ' || (SELECT COUNT(*) FROM chat_messages) || ' chat messages';")
echo "    $counts"

echo "==> installing on the VM"
"${SSH[@]}" "cat > /tmp/bbs.db.new" <"$tmp/bbs.db"
remote 'set -e
sudo systemctl stop forge-bbs
if sudo test -e /var/lib/forge-bbs/bbs.db; then
  sudo mv /var/lib/forge-bbs/bbs.db "/var/lib/forge-bbs/bbs.db.before-$(date -u +%Y%m%dT%H%M%SZ)"
fi
sudo rm -f /var/lib/forge-bbs/bbs.db-wal /var/lib/forge-bbs/bbs.db-shm
sudo install -m 0600 -o forge-bbs -g forge-bbs /tmp/bbs.db.new /var/lib/forge-bbs/bbs.db
rm -f /tmp/bbs.db.new
sudo systemctl start forge-bbs
sleep 2
systemctl is-active forge-bbs || { sudo journalctl -u forge-bbs -n 20 --no-pager; exit 1; }'

echo "==> done: $counts"
