#!/usr/bin/env bash
# Fail if a release binary depends on libraries users may not have:
# Linux binaries must be static, Windows binaries must not need MinGW DLLs.
#
#   scripts/check-linking.sh <binary>...
set -euo pipefail

status=0
for bin in "$@"; do
  desc="$(file -b "$bin")"
  case "$desc" in
    ELF*)
      if [[ "$desc" != *"statically linked"* ]]; then
        echo "$bin: not statically linked: $desc" >&2
        status=1
      fi
      ;;
    PE32*)
      if objdump -p "$bin" | grep -iE 'DLL Name: (libstdc\+\+|libgcc|libwinpthread)'; then
        echo "$bin: depends on MinGW runtime DLLs" >&2
        status=1
      fi
      ;;
    Mach-O*)
      if otool -L "$bin" 2>/dev/null | tail -n +2 | grep -vE '^\s*/(usr/lib|System/Library)/'; then
        echo "$bin: links against non-system libraries" >&2
        status=1
      fi
      ;;
    *)
      echo "$bin: unrecognized binary: $desc" >&2
      status=1
      ;;
  esac
done
[ "$status" -eq 0 ] && echo "linking OK: $*"
exit "$status"
