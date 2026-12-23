#!/bin/sh
# Prints the version of this checkout. Everything that carries a version
# asks here: the server (cloud and SSH are one binary), the desktop app and
# the mobile apps. Nothing else has a version number written in it.
#
# The version is the newest git tag of the form v1.2.3. To move every part
# up at once, tag and push:
#
#   git tag v0.3.0 && git push origin v0.3.0
#
#   scripts/version.sh          0.3.0 on the tag itself; 0.3.0+4.g1a2b3c4
#                               four commits later; 0.0.0 with no tag yet
#   scripts/version.sh --base   0.3.0 either way: three numbers and nothing
#                               else, for the app stores and installers
#   scripts/version.sh --code   300: one whole number that only goes up,
#                               which Android asks for (1.2.3 is 10203)
#
# FORGE_BBS_VERSION, if set, is taken as the version and git is not asked.
# A release build sets it from the tag it was started by.
set -eu

cd "$(dirname "$0")/.."

described=${FORGE_BBS_VERSION:-}
if [ -z "$described" ]; then
    described=$(git describe --tags --match 'v[0-9]*' --abbrev=7 2>/dev/null || true)
fi
described=${described#v}
[ -n "$described" ] || described=0.0.0

base=${described%%[-+]*}
case "$base" in
*[!0-9.]* | "" | .* | *. | *..*) base=0.0.0 ;;
esac
# Always three numbers.
case "$base" in
*.*.*.*) base=0.0.0 ;;
*.*.*) ;;
*.*) base=$base.0 ;;
*) base=$base.0.0 ;;
esac

case "${1:-}" in
--base)
    echo "$base"
    ;;
--code)
    IFS=. read -r major minor patch <<EOF2
$base
EOF2
    echo $((major * 10000 + minor * 100 + patch))
    ;;
"")
    # git describe says v0.3.0-4-g1a2b3c4; say 0.3.0+4.g1a2b3c4.
    rest=${described#"$base"}
    case "$rest" in
    -*-g*) rest=${rest#-}; echo "$base+${rest%%-*}.${rest#*-}" ;;
    *) echo "$base" ;;
    esac
    ;;
*)
    echo "usage: $0 [--base|--code]" >&2
    exit 2
    ;;
esac
