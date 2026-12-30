#!/bin/sh
# Builds the Rust core for Apple platforms and puts it where the Swift
# package in ios/ looks for it:
#
#   ios/Frameworks/ForgeBBSCoreFFI.xcframework    the library and its C header
#   ios/Sources/ForgeBBSCore/forge_bbs_core.swift the generated Swift
#
# Both are build output and are not checked in. Run this after every change
# to core/.
#
#   scripts/build-ios.sh              iPhone, the simulator, and this Mac
#   scripts/build-ios.sh --host-only  this Mac only: enough for `swift test`,
#                                     and needs no Xcode
#   scripts/build-ios.sh --debug      unoptimised, quicker to build
set -eu
. "$(dirname "$0")/lib.sh"

host_only=false
profile=release
for arg in "$@"; do
    case "$arg" in
    --host-only) host_only=true ;;
    --debug) profile=debug ;;
    *)
        echo "usage: $0 [--host-only] [--debug]" >&2
        exit 2
        ;;
    esac
done

# The oldest systems the app runs on. Keep in step with ios/Package.swift
# and ios/App/project.yml.
export IPHONEOS_DEPLOYMENT_TARGET=17.0
export MACOSX_DEPLOYMENT_TARGET=14.0

module=ForgeBBSCoreFFI
out="$mobile/ios/Frameworks/$module.xcframework"
swift_out="$mobile/ios/Sources/ForgeBBSCore"
work="$mobile/target/ios"
rm -rf "$work" "$out"
mkdir -p "$work/gen" "$work/headers" "$out"

bindings swift "$work/gen"
cp "$work/gen/$lib.swift" "$swift_out/$lib.swift"
cp "$work/gen/$module.h" "$work/headers/"
cp "$work/gen/$module.modulemap" "$work/headers/module.modulemap"

# compile <triple>... builds the static library for each.
compile() {
    need_targets "$@"
    for t in "$@"; do
        if [ "$profile" = release ]; then
            (cd "$mobile" && cargo build -p "$crate" --lib --release --target "$t")
        else
            (cd "$mobile" && cargo build -p "$crate" --lib --target "$t")
        fi
    done
}

entries=
# slice <id> <platform> <variant or -> <archs, space separated> <triple>...
# adds one platform to the xcframework: the library, fat when there is more
# than one triple, and the header beside it.
slice() {
    id=$1 platform=$2 variant=$3 archs=$4
    shift 4
    compile "$@"
    mkdir -p "$out/$id"
    if [ $# -eq 1 ]; then
        cp "$mobile/target/$1/$profile/lib$lib.a" "$out/$id/lib$lib.a"
    else
        inputs=
        for t in "$@"; do inputs="$inputs $mobile/target/$t/$profile/lib$lib.a"; done
        # shellcheck disable=SC2086
        lipo -create $inputs -output "$out/$id/lib$lib.a"
    fi
    cp -R "$work/headers" "$out/$id/Headers"

    arch_xml=
    for a in $archs; do arch_xml="$arch_xml
                <string>$a</string>"; done
    variant_xml=
    [ "$variant" = - ] || variant_xml="
            <key>SupportedPlatformVariant</key>
            <string>$variant</string>"
    entries="$entries
        <dict>
            <key>BinaryPath</key>
            <string>lib$lib.a</string>
            <key>HeadersPath</key>
            <string>Headers</string>
            <key>LibraryIdentifier</key>
            <string>$id</string>
            <key>LibraryPath</key>
            <string>lib$lib.a</string>
            <key>SupportedArchitectures</key>
            <array>$arch_xml
            </array>
            <key>SupportedPlatform</key>
            <string>$platform</string>$variant_xml
        </dict>"
}

if $host_only; then
    case "$(uname -m)" in
    arm64) slice macos-arm64 macos - "arm64" aarch64-apple-darwin ;;
    *) slice macos-x86_64 macos - "x86_64" x86_64-apple-darwin ;;
    esac
else
    xcrun --sdk iphoneos --show-sdk-path >/dev/null 2>&1 || {
        echo "The iPhone SDK is not here: install Xcode and run" >&2
        echo "  sudo xcode-select -s /Applications/Xcode.app" >&2
        echo "or build for this Mac alone with --host-only." >&2
        exit 1
    }
    slice ios-arm64 ios - "arm64" aarch64-apple-ios
    slice ios-arm64_x86_64-simulator ios simulator "arm64 x86_64" aarch64-apple-ios-sim x86_64-apple-ios
    slice macos-arm64_x86_64 macos - "arm64 x86_64" aarch64-apple-darwin x86_64-apple-darwin
fi

# An xcframework is a folder with this list in it. `xcodebuild
# -create-xcframework` writes the same thing; writing it here is what lets
# --host-only work without Xcode.
cat >"$out/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>AvailableLibraries</key>
    <array>$entries
    </array>
    <key>CFBundlePackageType</key>
    <string>XFWK</string>
    <key>XCFrameworkFormatVersion</key>
    <string>1.0</string>
</dict>
</plist>
PLIST

echo "wrote ${out#"$mobile"/} and ${swift_out#"$mobile"/}/$lib.swift"
