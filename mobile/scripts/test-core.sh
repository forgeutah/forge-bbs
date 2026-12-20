#!/bin/sh
# Tests the Rust core: its unit tests, then the client against a real
# forge-bbs in dev mode on an empty database. Needs go and cargo.
# Arguments go to `cargo test`.
set -eu
. "$(dirname "$0")/lib.sh"

start_server
cd "$mobile"
FORGE_BBS_TEST_URL="$server_url" cargo test "$@"
