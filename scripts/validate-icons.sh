#!/usr/bin/env bash
# Generate icon sets with a built pixr and hand them to the platforms' own
# build tools, so a set the tools reject fails CI.
#
#   scripts/validate-icons.sh <path-to-pixr> apple     # macOS with Xcode: actool, iconutil
#   scripts/validate-icons.sh <path-to-pixr> android   # Android SDK: aapt2
set -Eeuo pipefail

bin="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
target="$2"
fixtures="$(cd "$(dirname "$0")/../pkg/image/testdata" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# On failure, say which command failed and show what the tools produced.
trap 'status=$?; echo "FAILED (exit $status): $BASH_COMMAND" >&2; for f in "$work"/out-*/*.log "$work"/*-link.log; do [ -f "$f" ] && { echo "--- $f" >&2; cat "$f" >&2; }; done; ls -R "$work" | grep -v "^$" | head -80 >&2' ERR
cd "$work"

# Two inputs: a logo with transparency and opaque full-bleed artwork.
"$bin" "$fixtures/ref_alpha.png" logo.png -s 1024x1024 -p transparent >/dev/null
"$bin" "$fixtures/ref.png" art.png -s 1024x1024 -m fill >/dev/null

# Fail on any error or warning actool reports (it can exit 0 with notices).
check_actool() {
  local log="$1"
  if grep -Eqi 'error|warning' "$log"; then
    cat "$log" >&2
    echo "actool reported problems" >&2
    exit 1
  fi
}

apple() {
  xcodebuild -version
  for input in logo art; do
    "$bin" icons "$input.png" -o "$input" --platform ios,macos,icon-composer >/dev/null

    mkdir -p "$input/ios.xcassets" "$input/mac.xcassets"
    cp -R "$input/ios/AppIcon.appiconset" "$input/ios.xcassets/"
    cp -R "$input/macos/AppIcon.appiconset" "$input/mac.xcassets/"

    mkdir -p "out-$input/ios" "out-$input/mac" "out-$input/icon"
    xcrun actool "$input/ios.xcassets" --compile "out-$input/ios" --platform iphoneos \
      --minimum-deployment-target 15.0 --app-icon AppIcon --target-device iphone --target-device ipad \
      --output-partial-info-plist "out-$input/ios.plist" --output-format human-readable-text \
      --notices --warnings --errors > "out-$input/ios.log" 2>&1
    check_actool "out-$input/ios.log"
    test -s "out-$input/ios/Assets.car"
    ls "out-$input/ios" | grep -q 'AppIcon60x60@2x.png'

    xcrun actool "$input/mac.xcassets" --compile "out-$input/mac" --platform macosx \
      --minimum-deployment-target 11.0 --app-icon AppIcon \
      --output-partial-info-plist "out-$input/mac.plist" --output-format human-readable-text \
      --notices --warnings --errors > "out-$input/mac.log" 2>&1
    check_actool "out-$input/mac.log"
    test -s "out-$input/mac/AppIcon.icns"

    # The Icon Composer document (Xcode 26+), for iOS and macOS.
    for platform in iphoneos macosx; do
      target_version=26.0
      xcrun actool "$input/icon-composer/AppIcon.icon" --compile "out-$input/icon" --platform "$platform" \
        --minimum-deployment-target "$target_version" --app-icon AppIcon \
        --output-partial-info-plist "out-$input/icon-$platform.plist" --output-format human-readable-text \
        --notices --warnings --errors > "out-$input/icon-$platform.log" 2>&1
      check_actool "out-$input/icon-$platform.log"
      test -s "out-$input/icon/Assets.car"
    done

    # iconutil round-trips the .icns into an .iconset with every size.
    iconutil -c iconset "$input/macos/AppIcon.icns" -o "out-$input/check.iconset"
    for size in 16 32 128 256 512; do
      test -s "out-$input/check.iconset/icon_${size}x${size}.png"
      test -s "out-$input/check.iconset/icon_${size}x${size}@2x.png"
    done
    # pixr reads an ICNS file made by Apple's own iconutil.
    iconutil -c icns "out-$input/check.iconset" -o "out-$input/apple.icns"
    "$bin" info "out-$input/apple.icns" | tee "out-$input/info.log" | grep -q "1024x1024"
  done
  echo "Apple icon validation passed"
}

android() {
  sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
  [ -n "$sdk" ] || { echo "ANDROID_HOME is not set" >&2; exit 1; }
  aapt2="$(ls -d "$sdk"/build-tools/*/aapt2 | sort -V | tail -n1)"
  jar="$(ls -d "$sdk"/platforms/android-*/android.jar | sort -V | tail -n1)"
  echo "using $aapt2 and $jar"
  cat > AndroidManifest.xml <<'EOF'
<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.pixr">
    <application android:icon="@mipmap/ic_launcher" android:roundIcon="@mipmap/ic_launcher_round" />
</manifest>
EOF
  for input in logo art; do
    "$bin" icons "$input.png" -o "$input" --platform android >/dev/null
    "$aapt2" compile --dir "$input/android/res" -o "$input-res.zip"
    "$aapt2" link -o "$input.apk" -I "$jar" --manifest AndroidManifest.xml \
      --min-sdk-version 21 --target-sdk-version 34 "$input-res.zip" 2>&1 | tee "$input-link.log"
    if grep -qi 'error\|warn' "$input-link.log"; then
      echo "aapt2 reported problems" >&2
      exit 1
    fi
    "$aapt2" dump resources "$input.apk" | grep -q 'mipmap/ic_launcher'
  done
  echo "Android icon validation passed"
}

case "$target" in
  apple) apple ;;
  android) android ;;
  *) echo "usage: $0 <pixr> apple|android" >&2; exit 2 ;;
esac
