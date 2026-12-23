#!/bin/sh
# Builds the macOS app and puts it in a disk image, as released.
#
#   npm run dmg                  # or: dmg/build.sh
#   dmg/build.sh universal       # Apple silicon and Intel in one, as the
#                                # release is; needs both Rust targets
#
# Needs dmgbuild (pip install dmgbuild). The version is scripts/version.sh's.
# The disk image lands in src-tauri/target/, named for the version.
set -eu

cd "$(dirname "$0")/.."
version=$(../scripts/version.sh --base)

command -v dmgbuild >/dev/null 2>&1 || {
    echo "dmgbuild is not installed: pip install dmgbuild" >&2
    exit 1
}

if [ "${1:-}" = universal ]; then
    npx tauri build --target universal-apple-darwin --bundles app --config "{\"version\":\"$version\"}"
    app="src-tauri/target/universal-apple-darwin/release/bundle/macos/Forge BBS.app"
else
    npx tauri build --bundles app --config "{\"version\":\"$version\"}"
    app="src-tauri/target/release/bundle/macos/Forge BBS.app"
fi

out="src-tauri/target/Forge-BBS-$version.dmg"
rm -f "$out"
dmgbuild -s dmg/settings.py -D app="$app" "Forge BBS" "$out"
echo "$out"
