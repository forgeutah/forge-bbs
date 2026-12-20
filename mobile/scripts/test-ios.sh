#!/bin/sh
# Tests the Swift wrapper on this Mac, against a real forge-bbs in dev mode
# on an empty database. Builds the core for this Mac first. Needs go, cargo
# and swift, and no Xcode. Arguments go to `swift test`.
set -eu
. "$(dirname "$0")/lib.sh"

"$mobile/scripts/build-ios.sh" --host-only
start_server
cd "$mobile/ios"

# With Xcode, `swift test` finds the test framework by itself. With only
# the command line tools it has to be shown where it is.
flags=
tools=/Library/Developer/CommandLineTools/Library/Developer
if ! xcrun --find xctest >/dev/null 2>&1 && [ -d "$tools/Frameworks/Testing.framework" ]; then
    flags="-Xswiftc -F$tools/Frameworks -Xlinker -F$tools/Frameworks -Xlinker -rpath -Xlinker $tools/Frameworks -Xlinker -rpath -Xlinker $tools/usr/lib"
fi
# shellcheck disable=SC2086
FORGE_BBS_TEST_URL="$server_url" swift test $flags "$@"
