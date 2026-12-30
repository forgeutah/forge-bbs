#!/bin/sh
# Builds the Rust core for Android and puts it where the Gradle project in
# android/ looks for it:
#
#   android/core/src/main/jniLibs/<abi>/libforge_bbs_core.so
#   android/core/src/main/kotlin-generated/     the generated Kotlin
#
# Both are build output and are not checked in. Run this after every change
# to core/.
#
# Needs the Android NDK, with ANDROID_NDK_HOME pointing at it (Android
# Studio: SDK Manager, SDK Tools, "NDK (Side by side)"), and cargo-ndk,
# which this installs if it is missing.
#
#   scripts/build-android.sh           every ABI the app ships
#   scripts/build-android.sh --debug   unoptimised, quicker to build
set -eu
. "$(dirname "$0")/lib.sh"

profile=--release
for arg in "$@"; do
    case "$arg" in
    --debug) profile= ;;
    *)
        echo "usage: $0 [--debug]" >&2
        exit 2
        ;;
    esac
done

[ -n "${ANDROID_NDK_HOME:-}" ] || {
    echo "ANDROID_NDK_HOME is not set. Point it at the NDK, for example" >&2
    echo "  export ANDROID_NDK_HOME=\$HOME/Library/Android/sdk/ndk/<version>" >&2
    exit 1
}
cargo ndk --version >/dev/null 2>&1 || cargo install cargo-ndk

# The oldest Android the app runs on. Keep in step with min-sdk in
# android/gradle/libs.versions.toml.
min_sdk=26

need_targets aarch64-linux-android armv7-linux-androideabi x86_64-linux-android

out="$mobile/android/core/src/main/jniLibs"
generated="$mobile/android/core/src/main/kotlin-generated"
rm -rf "$out" "$generated"
mkdir -p "$out" "$generated"

# arm64-v8a and armeabi-v7a are phones; x86_64 is the emulator on an Intel
# machine. An emulator on an Apple silicon Mac is arm64-v8a.
# shellcheck disable=SC2086
(cd "$mobile" && cargo ndk --platform "$min_sdk" \
    -t arm64-v8a -t armeabi-v7a -t x86_64 \
    -o "$out" build -p "$crate" --lib $profile)

bindings kotlin "$generated"

echo "wrote ${out#"$mobile"/} and ${generated#"$mobile"/}"
