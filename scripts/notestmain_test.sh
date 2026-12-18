#!/bin/sh
# notestmain_test.sh: scripts/notestmain.sh fails (exit 1, naming the binary and the symbol) on a
# binary that holds testing.Init, testing.MainStart or testing.(*M).Run, and passes on one that
# only reads testing.Testing. It exits 64 on a usage error, a missing file, and a stripped binary
# it cannot read. The probe programs are built here, outside any module, with go build. The script
# under test is $NOTESTMAIN, default scripts/notestmain.sh.
# Exit: 0 all cases pass, 1 a case failed, 2 setup error.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
script=${NOTESTMAIN:-$root/scripts/notestmain.sh}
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

# build NAME [GO-BUILD-FLAGS...]: builds $t/NAME/main.go into $t/NAME.bin.
build() {
  p=$1; shift
  (cd "$t/$p" && env CGO_ENABLED=0 GOFLAGS= GOENV=off GOEXPERIMENT= GOWORK=off GO111MODULE=on \
    go build "$@" -o "$t/$p.bin" main.go) >"$t/build.log" 2>&1 || { echo "setup: building $p failed"; cat "$t/build.log"; exit 2; }
}

mkdir "$t/bad" "$t/good" "$t/mainstart" "$t/run" || exit 2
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
# The two probes below call into the testing package behind a condition the compiler cannot
# decide (an environment variable nothing sets), so the call is never run, yet the linker, which
# keeps what is reachable, keeps the callee and its symbol.
cat >"$t/mainstart/main.go" <<'EOF'
package main

import (
	"os"
	"testing"
)

func main() {
	if os.Getenv("NOTESTMAIN_PROBE_NEVER_SET") != "" {
		testing.MainStart(nil, nil, nil, nil, nil)
	}
}
EOF
cat >"$t/run/main.go" <<'EOF'
package main

import (
	"os"
	"testing"
)

var m testing.M

func main() {
	if os.Getenv("NOTESTMAIN_PROBE_NEVER_SET") != "" {
		os.Exit(m.Run())
	}
}
EOF
for p in bad good mainstart run; do build "$p"; done

want "testing.Init is found" 1 sh "$script" "$t/bad.bin"
says "testing.Init is found" "testing.Init"
says "testing.Init is found" "$t/bad.bin"
want "testing.MainStart is found" 1 sh "$script" "$t/mainstart.bin"
says "testing.MainStart is found" "testing.MainStart"
says "testing.MainStart is found" "$t/mainstart.bin"
want "testing.(*M).Run is found" 1 sh "$script" "$t/run.bin"
says "testing.(*M).Run is found" "testing.(*M).Run"
says "testing.(*M).Run is found" "$t/run.bin"
want "testing.Testing alone passes" 0 sh "$script" "$t/good.bin"
want "one bad binary among several fails" 1 sh "$script" "$t/good.bin" "$t/bad.bin"
says "one bad binary among several" "$t/bad.bin"
want "several clean binaries pass" 0 sh "$script" "$t/good.bin" "$t/good.bin"
want "no arguments" 64 sh "$script"
want "a missing file" 64 sh "$script" "$t/absent.bin"
want "a missing file after a clean one" 64 sh "$script" "$t/good.bin" "$t/absent.bin"
# A stripped binary has no symbols to search, so it must never pass.
build good -ldflags "-s -w"
mv "$t/good.bin" "$t/stripped.bin" || exit 2
want "a stripped binary" 64 sh "$script" "$t/stripped.bin"
says "a stripped binary" "$t/stripped.bin"
says "a stripped binary" "stripped"

[ "$fails" = 0 ] || { echo "notestmain_test: $fails failure(s)"; exit 1; }
echo "notestmain_test: all cases pass"
