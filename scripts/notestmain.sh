#!/bin/sh
# Usage: scripts/notestmain.sh <binary>...
# A shipped binary must never run Go test machinery: none of testing.Init, testing.MainStart or
# testing.(*M).Run may be among its symbols (go tool nm). Linking the testing package is fine (the
# store package reads testing.Testing); calling those three is not. Exit: 0 none found, 1 a symbol
# found (the binary and symbol are named), 64 usage error, or a binary go tool nm cannot read or
# lists no symbols for (it may be stripped: -s -w), which never passes.
# STUB (RED): checks usage only; the symbol search is not written yet.
set -u
[ "$#" -ge 1 ] || { echo "usage: scripts/notestmain.sh <binary>..." >&2; exit 64; }
for f in "$@"; do
  [ -f "$f" ] || { echo "notestmain: $f: no such file" >&2; exit 64; }
done
exit 0
