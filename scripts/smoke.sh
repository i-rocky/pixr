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

if "$bin" "$fixtures/ref.png" "$work/fail.jp2" 2>/dev/null; then
  echo "expected writing JPEG 2000 to fail" >&2
  exit 1
fi
[ ! -e "$work/fail.jp2" ] || { echo "failed write left a file behind" >&2; exit 1; }

echo "smoke test passed"
