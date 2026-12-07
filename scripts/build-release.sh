#!/usr/bin/env bash
# Build a release binary for the host OS/arch (or GOOS/GOARCH if set).
#
#   scripts/build-release.sh <output-path> [version]
#
# HEIC decoding needs cgo (libde265). Linux and Windows binaries are linked
# statically so they run without glibc-version or MinGW runtime dependencies;
# macOS binaries link only against system libraries. The nodynamic tag makes
# the WebP/AVIF/JPEG XL codecs use their bundled WebAssembly builds instead of
# whatever shared libraries happen to be installed.
set -euo pipefail

out="${1:?usage: build-release.sh <output-path> [version]}"
version="${2:-dev}"
goos="${GOOS:-$(go env GOOS)}"

ldflags="-s -w -X github.com/i-rocky/pixr/cmd.version=${version}"
tags="nodynamic"
case "$goos" in
  linux)
    tags="$tags,netgo,osusergo"
    ldflags="$ldflags -linkmode external -extldflags -static"
    ;;
  windows)
    ldflags="$ldflags -linkmode external -extldflags -static"
    # goheif's bundled libde265 marks its API dllimport on any Windows
    # compiler unless it is told it is being built statically.
    export CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -DLIBDE265_STATIC_BUILD"
    export CGO_CXXFLAGS="${CGO_CXXFLAGS:--O2 -g} -DLIBDE265_STATIC_BUILD"
    ;;
esac

mkdir -p "$(dirname "$out")"
CGO_ENABLED=1 go build -trimpath -tags "$tags" -ldflags "$ldflags" -o "$out" .
