#!/bin/sh
# release_help_test.sh: scripts/release_help.sh passes a binary whose help lists the send, inbox and
# thread commands, and fails one that lacks any of them, mentions them only in prose, or whose help
# fails. An archive is unpacked first. The Makefile runs it on the smoke build and on the release
# archive for the host. Exit: 0 all cases pass, 1 a case failed.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d) || exit 1
trap 'rm -rf "$t"' EXIT
fails=0

# want NAME CODE CMD...: runs CMD, and fails the case unless it exits CODE.
want() {
  name=$1 code=$2; shift 2
  "$@" >"$t/out" 2>&1
  got=$?
  if [ "$got" != "$code" ]; then
    echo "FAIL $name: exit $got, want $code"; sed 's/^/    /' "$t/out"; fails=$((fails + 1))
  else
    echo "ok   $name"
  fi
}

# fake DIR BODY: a fake binary $t/DIR/yo-human running BODY.
fake() {
  mkdir -p "$t/$1"
  printf '#!/bin/sh\n%s\n' "$2" >"$t/$1/yo-human"
  chmod +x "$t/$1/yo-human"
}

# A help like the real one: command lines are two spaces, the command, then a space.
full='[ "$1" = help ] || { echo "want help, got $*" >&2; exit 64; }
printf "usage: yo-human <command> [flags]\n\ncommands:\n  version                          print the version\n"
printf "  send --hosted --kind <k>         send a crew message\n"
printf "  inbox --hosted [--as <session>]  read crew messages\n"
printf "  thread --hosted (--id <id>)      read a crew thread\n"'
fake good "$full"
fake nothread '[ "$1" = help ] || exit 64
printf "commands:\n  version  print the version\n  send --hosted  send\n  inbox --hosted  read\n"'
fake nosend '[ "$1" = help ] || exit 64
printf "commands:\n  version  print the version\n  inbox --hosted  read\n  thread --hosted  read\n"'
fake noinbox '[ "$1" = help ] || exit 64
printf "commands:\n  version  print the version\n  send --hosted  send\n  thread --hosted  read\n"'
fake prose '[ "$1" = help ] || exit 64
printf "commands:\n  post --hosted  post an item; to message another agent use send, then read the inbox and thread\n"'
fake broken "$full
exit 3"
fake empty 'exit 0'

want "a help that lists all three" 0 sh "$root/scripts/release_help.sh" "$t/good/yo-human"
# Each command missing alone fails, and the report names it after "does not list:" (the path
# holds the word too, so a bare search for it would prove nothing).
for cmd in send inbox thread; do
  want "$cmd is missing" 1 sh "$root/scripts/release_help.sh" "$t/no$cmd/yo-human"
  grep -q "does not list: $cmd\$" "$t/out" || { echo "FAIL the report does not name the missing command $cmd"; fails=$((fails + 1)); }
done
want "named only in prose" 1 sh "$root/scripts/release_help.sh" "$t/prose/yo-human"
want "help exits non-zero" 2 sh "$root/scripts/release_help.sh" "$t/broken/yo-human"
want "an empty help" 1 sh "$root/scripts/release_help.sh" "$t/empty/yo-human"
want "one bad binary among good ones" 1 sh "$root/scripts/release_help.sh" "$t/good/yo-human" "$t/nothread/yo-human"
want "no binary" 64 sh "$root/scripts/release_help.sh"

# An archive holds yo-human at its top level, as goreleaser packs it.
tar -czf "$t/good.tar.gz" -C "$t/good" yo-human
tar -czf "$t/nothread.tar.gz" -C "$t/nothread" yo-human
want "an archive whose binary lists all three" 0 sh "$root/scripts/release_help.sh" "$t/good.tar.gz"
want "an archive whose binary lacks thread" 1 sh "$root/scripts/release_help.sh" "$t/nothread.tar.gz"
printf 'not a tarball\n' >"$t/bad.tar.gz"
want "an archive tar cannot unpack" 2 sh "$root/scripts/release_help.sh" "$t/bad.tar.gz"
# GNU tar exits 2 on its own, so the exit code alone would pass without the script's guard: the
# script's own message must be there too.
grep -q "release_help: $t/bad.tar.gz: cannot unpack yo-human" "$t/out" ||
  { echo "FAIL a bad archive is not reported as one the script cannot unpack"; fails=$((fails + 1)); }

# The wiring: smoke checks the built binary and release-check the host's release archive; CI's
# test job checks the built binary on every PR.
for target in smoke release-check; do
  sed -n "/^$target:/,/^\$/p" "$root/Makefile" | grep -q 'scripts/release_help.sh' ||
    { echo "FAIL make $target does not run scripts/release_help.sh"; fails=$((fails + 1)); }
done
grep -q 'run: scripts/release_help.sh dist/yo-human$' "$root/.github/workflows/ci.yml" ||
  { echo "FAIL ci.yml does not run scripts/release_help.sh on the built binary"; fails=$((fails + 1)); }

[ "$fails" = 0 ] && { echo "release_help_test: all cases pass"; exit 0; }
echo "release_help_test: $fails case(s) failed"; exit 1
