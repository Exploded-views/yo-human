#!/bin/sh
# notestmain_test.sh: scripts/notestmain.sh fails on a binary that holds testing.Init (naming the
# binary and the symbol), passes on one that only reads testing.Testing, and exits 2 on a usage
# error (64), and on a stripped binary it cannot read (64). The probe programs are built here, outside any module, with go build.
# Exit: 0 all cases pass, 1 a case failed, 2 setup error.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d "${TMPDIR:-/tmp}/notestmain.XXXXXX") || exit 2
trap 'rm -rf "$t"' EXIT
trap 'exit 2' INT TERM
fails=0
fail() { echo "FAIL $1"; fails=$((fails + 1)); }

# want NAME CODE CMD...: runs CMD, and fails the case unless it exits CODE. The output stays in
# $t/out for the checks that follow.
want() {
  name=$1 code=$2; shift 2
  "$@" >"$t/out" 2>&1
  got=$?
  if [ "$got" != "$code" ]; then
    fail "$name: exit $got, want $code"; sed 's/^/    /' "$t/out"
  else
    echo "ok   $name"
  fi
}

# says NAME TEXT: the last run's output must hold TEXT.
says() {
  grep -qF -- "$2" "$t/out" || fail "$1: the output does not hold $2"
}

mkdir "$t/bad" "$t/good" || exit 2
cat >"$t/bad/main.go" <<'EOF'
package main

import "testing"

func main() { testing.Init() }
EOF
cat >"$t/good/main.go" <<'EOF'
package main

import "testing"

func main() {
	if testing.Testing() {
		println("under go test")
	}
}
EOF
for p in bad good; do
  (cd "$t/$p" && env CGO_ENABLED=0 GOFLAGS= GOENV=off GOEXPERIMENT= GOWORK=off GO111MODULE=on \
    go build -o "$t/$p.bin" main.go) >"$t/build.log" 2>&1 || { echo "setup: building $p failed"; cat "$t/build.log"; exit 2; }
done

want "testing.Init is found" 1 sh "$root/scripts/notestmain.sh" "$t/bad.bin"
says "testing.Init is found" "testing.Init"
says "testing.Init is found" "$t/bad.bin"
want "testing.Testing alone passes" 0 sh "$root/scripts/notestmain.sh" "$t/good.bin"
want "one bad binary among several fails" 1 sh "$root/scripts/notestmain.sh" "$t/good.bin" "$t/bad.bin"
says "one bad binary among several" "$t/bad.bin"
want "several clean binaries pass" 0 sh "$root/scripts/notestmain.sh" "$t/good.bin" "$t/good.bin"
want "no arguments" 64 sh "$root/scripts/notestmain.sh"
want "a missing file" 64 sh "$root/scripts/notestmain.sh" "$t/absent.bin"
want "a missing file after a clean one" 64 sh "$root/scripts/notestmain.sh" "$t/good.bin" "$t/absent.bin"
# A stripped binary has no symbols to search, so it must never pass.
(cd "$t/good" && env CGO_ENABLED=0 GOFLAGS= GOENV=off GOEXPERIMENT= GOWORK=off GO111MODULE=on \
  go build -ldflags "-s -w" -o "$t/stripped.bin" main.go) >"$t/build.log" 2>&1 || { echo "setup: building stripped failed"; cat "$t/build.log"; exit 2; }
want "a stripped binary" 64 sh "$root/scripts/notestmain.sh" "$t/stripped.bin"
says "a stripped binary" "$t/stripped.bin"
says "a stripped binary" "stripped"

[ "$fails" = 0 ] || { echo "notestmain_test: $fails failure(s)"; exit 1; }
echo "notestmain_test: all cases pass"
