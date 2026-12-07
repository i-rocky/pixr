#!/usr/bin/env bash
# Run a built pixr binary against the test fixtures: every readable format must
# decode, every writable format must encode, and failures must exit non-zero.
#
#   scripts/smoke.sh <path-to-pixr>
set -euo pipefail

bin="$1"
fixtures="$(cd "$(dirname "$0")/../pkg/image/testdata" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

"$bin" --version

for f in ref.png ref.jpg ref.gif ref.bmp ref.tiff ref.webp ref.avif ref.heic ref_10bit.heic \
         ref_lossy.jxl ref_16bit.jxl ref.ico rot6.jpg irot.heic anim.gif anim.webp noext; do
  "$bin" "$fixtures/$f" "$work/decoded-$f.png" -w 32 >/dev/null
done

for ext in jpg png gif bmp tiff webp avif jxl; do
  "$bin" "$fixtures/ref.png" "$work/encoded.$ext" -s 64x64 >/dev/null
  "$bin" "$work/encoded.$ext" "$work/roundtrip-$ext.png" >/dev/null
done
"$bin" "$fixtures/ref.png" "$work/icon.ico" -s 256x256 >/dev/null
"$bin" "$fixtures/ref.png" "$work/icon.icns" -s 512x512 >/dev/null
"$bin" "$fixtures/anim.gif" "$work/anim.webp" -w 20 | grep -q "3 frames"

# Sizing options, standard input/output, batch, info and icons.
"$bin" "$fixtures/ref.png" "$work/half.png" -s 50% | grep -q "48x32"
"$bin" "$fixtures/ref.png" "$work/max.png" --max 500 --no-upscale | grep -q "96x64"
"$bin" "$fixtures/ref.png" "$work/target.jpg" --target-size 2KB | grep -q "quality"
"$bin" - - -f webp < "$fixtures/ref.png" 2>/dev/null | "$bin" info - | grep -q "WebP"
"$bin" "$fixtures/ref.png" "$fixtures/anim.gif" -o "$work/batch/" -f webp -w 20 >/dev/null
[ -s "$work/batch/ref.webp" ] && [ -s "$work/batch/anim.webp" ]
"$bin" info "$fixtures/icc.jpg" --json | grep -q '"color_profile"'
"$bin" icons "$fixtures/ref_alpha.png" -o "$work/icons" --bg '#123456' >/dev/null 2>&1
for f in ios/AppIcon.appiconset/Contents.json macos/AppIcon.icns icon-composer/AppIcon.icon/icon.json \
         android/res/mipmap-anydpi-v26/ic_launcher.xml windows/ref_alpha.ico \
         linux/hicolor/512x512/apps/ref_alpha.png web/site.webmanifest; do
  [ -s "$work/icons/$f" ] || { echo "icons: missing $f" >&2; exit 1; }
done

if "$bin" "$fixtures/ref.png" "$work/fail.jp2" 2>/dev/null; then
  echo "expected writing JPEG 2000 to fail" >&2
  exit 1
fi
[ ! -e "$work/fail.jp2" ] || { echo "failed write left a file behind" >&2; exit 1; }

echo "smoke test passed"
