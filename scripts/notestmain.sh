#!/bin/sh
# Usage: scripts/notestmain.sh <binary>...
# A shipped binary must never run Go test machinery: none of testing.Init, testing.MainStart or
# testing.(*M).Run may be among its symbols (go tool nm). Linking the testing package is fine (the
# store package reads testing.Testing); calling those three is not. Exit: 0 none found, 1 a symbol
# found (the binary and symbol are named), 64 a usage error, or a binary go tool nm cannot read or
# lists no symbols for (it may be stripped: -s -w), which never passes. As a control, each listing
# must hold main.main. The check is meant for the linux CI build; make notestmain builds unstripped
# copies for it.
set -u
set -f # testing.(*M).Run holds glob characters; no word is ever expanded
[ "$#" -ge 1 ] || { echo "usage: scripts/notestmain.sh <binary>..." >&2; exit 64; }
for f in "$@"; do
  [ -f "$f" ] || { echo "notestmain: $f: no such file" >&2; exit 64; }
done
tmp=$(mktemp) || exit 64
trap 'rm -f "$tmp"' EXIT

bad=0
for f in "$@"; do
  go tool nm "$f" >"$tmp" 2>&1 || { echo "notestmain: $f: go tool nm failed; the binary may be stripped" >&2; exit 64; }
  control=$(awk '$NF == "main.main" { n++ } END { print n + 0 }' "$tmp") || exit 64
  if [ "$control" -lt 1 ]; then
    echo "notestmain: $f: no symbols listed (main.main is missing); the binary may be stripped" >&2
    exit 64
  fi
  hits=$(awk '$NF == "testing.Init" || $NF == "testing.MainStart" || $NF == "testing.(*M).Run" { print $NF }' "$tmp") || exit 64
  if [ -n "$hits" ]; then
    for s in $hits; do echo "notestmain: $f holds $s" >&2; done
    bad=1
  else
    echo "notestmain: $f holds no test machinery"
  fi
done
exit "$bad"
