#!/bin/sh
# Checks the Kotlin wrapper on this machine's JVM, against a real forge-bbs
# in dev mode on an empty database: the generated Kotlin, the calls as
# suspend functions and the events as a Flow, over a build of the core for
# this machine. Needs go, cargo, java and kotlinc (`brew install kotlin`),
# and no Android SDK. It does not build the app: Gradle does that.
set -eu
. "$(dirname "$0")/lib.sh"

for tool in java kotlinc; do
    command -v "$tool" >/dev/null 2>&1 || {
        echo "$tool is not installed. On a Mac: brew install kotlin" >&2
        exit 1
    }
done

work="$mobile/target/android-check"
rm -rf "$work/gen" "$work/out"
mkdir -p "$work/jars"
bindings kotlin "$work/gen"

# The versions the app itself uses.
version() { sed -n "s/^$1 = \"\(.*\)\"/\1/p" "$mobile/android/gradle/libs.versions.toml"; }
central=https://repo1.maven.org/maven2
fetch() {
    [ -f "$work/jars/$(basename "$1")" ] || curl -fsSL -o "$work/jars/$(basename "$1")" "$central/$1"
}
jna=$(version jna)
coroutines=$(version coroutines)
fetch "net/java/dev/jna/jna/$jna/jna-$jna.jar"
fetch "org/jetbrains/kotlinx/kotlinx-coroutines-core-jvm/$coroutines/kotlinx-coroutines-core-jvm-$coroutines.jar"
jars="$work/jars/jna-$jna.jar:$work/jars/kotlinx-coroutines-core-jvm-$coroutines.jar"

kit="$mobile/android/core/src/main/kotlin/dev/forgeut/bbs/kit"
kotlinc -nowarn -include-runtime -cp "$jars" \
    "$work/gen/dev/forgeut/bbs/core/$lib.kt" "$kit/Bbs.kt" "$kit/Session.kt" \
    "$mobile/android/core/check/WrapperCheck.kt" -d "$work/out/check.jar"

start_server
FORGE_BBS_TEST_URL="$server_url" java -Djna.library.path="$mobile/target/debug" \
    -cp "$work/out/check.jar:$jars" WrapperCheckKt
