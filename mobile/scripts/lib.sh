# Shared by the scripts here. Source it; it is not run.

mobile=$(cd "$(dirname "$0")/.." && pwd)
crate=forge-bbs-core
lib=forge_bbs_core

# rustup installs here and may not have been put on PATH.
if ! command -v cargo >/dev/null 2>&1 && [ -x "$HOME/.cargo/bin/cargo" ]; then
    PATH="$HOME/.cargo/bin:$PATH"
fi
command -v cargo >/dev/null 2>&1 || {
    echo "cargo is not installed. Get it from https://rustup.rs." >&2
    exit 1
}

# need_targets <triple>... installs the Rust targets that are missing.
need_targets() {
    installed=$(rustup target list --installed)
    for t in "$@"; do
        echo "$installed" | grep -qx "$t" || rustup target add "$t"
    done
}

# bindings <language> <out dir> writes the generated bindings for one
# language. They are read out of a host build of the library, so this needs
# no phone toolchain.
bindings() {
    (cd "$mobile" && cargo build -p "$crate" --lib)
    case "$(uname -s)" in
    Darwin) built="$mobile/target/debug/lib$lib.dylib" ;;
    *) built="$mobile/target/debug/lib$lib.so" ;;
    esac
    (cd "$mobile/core" && cargo run -q -p "$crate" --features bindgen --bin uniffi-bindgen -- \
        generate "$built" --language "$1" --out-dir "$2" --no-format)
}

# start_server builds forge-bbs, runs it in dev mode on an empty database
# and waits for it to answer. It sets $server_url, and stops the server and
# removes its files when the script ends. Needs go.
start_server() {
    server_work=$(mktemp -d)
    server_pid=
    trap 'if [ -n "$server_pid" ]; then kill "$server_pid" 2>/dev/null; fi; rm -rf "$server_work"' EXIT
    trap 'exit 130' INT TERM

    web=127.0.0.1:${FORGE_BBS_TEST_PORT:-23291}
    (cd "$mobile/.." && go build -o "$server_work/forge-bbs" ./cmd/forge-bbs)
    FORGE_BBS_DEV=1 FORGE_BBS_DATA_DIR="$server_work/data" FORGE_BBS_ADDR=127.0.0.1:0 FORGE_BBS_WEB_ADDR="$web" \
        "$server_work/forge-bbs" >"$server_work/server.log" 2>&1 &
    server_pid=$!

    tries=0
    until curl -fsS "http://$web/healthz" >/dev/null 2>&1; do
        tries=$((tries + 1))
        if [ "$tries" -gt 50 ] || ! kill -0 "$server_pid" 2>/dev/null; then
            echo "the server did not start:" >&2
            cat "$server_work/server.log" >&2
            exit 1
        fi
        sleep 0.2
    done
    server_url="http://$web"
}
