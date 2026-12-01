#!/bin/sh
# check_workflows_test.sh: tools/check-workflows.py refuses a floating -latest runner label (any
# case, any suffix after -latest-) with file:line, and accepts the named images this repo pins.
# Exit: 0 all cases pass, 1 a case failed.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d) || exit 1
trap 'rm -rf "$t"' EXIT
fails=0

# job RUNS_ON_LINES...: writes $t/w.yml, a workflow with one job whose body is the given lines.
job() {
  { printf 'name: t\non: push\njobs:\n  j:\n'; for l in "$@"; do printf '%s\n' "$l"; done
    printf '    steps:\n      - run: true\n'; } >"$t/w.yml"
}

# refuse NAME LINE: the lint exits 1 and names w.yml:LINE and the floating image.
refuse() {
  name=$1 line=$2
  python3 "$root/tools/check-workflows.py" "$t/w.yml" >"$t/out" 2>&1
  got=$?
  if [ "$got" = 1 ] && grep -q "w.yml:$line: .*floating image" "$t/out"; then
    echo "ok   $name"
  else
    echo "FAIL $name: exit $got, want 1 with w.yml:$line and a floating-image message"
    sed 's/^/    /' "$t/out"; fails=$((fails + 1))
  fi
}

# accept NAME: the lint exits 0.
accept() {
  python3 "$root/tools/check-workflows.py" "$t/w.yml" >"$t/out" 2>&1
  got=$?
  if [ "$got" = 0 ]; then
    echo "ok   $1"
  else
    echo "FAIL $1: exit $got, want 0"; sed 's/^/    /' "$t/out"; fails=$((fails + 1))
  fi
}

job '    runs-on: ubuntu-latest';          refuse "ubuntu-latest" 5
job '    runs-on: macos-latest';           refuse "macos-latest" 5
job '    runs-on: macos-latest-xlarge';    refuse "macos-latest-xlarge" 5
job '    runs-on: ubuntu-LATEST';          refuse "ubuntu-LATEST" 5
job '    runs-on: [ubuntu-26.04, macos-latest]'; refuse "a flow list holding macos-latest" 5
job '    strategy:' '      matrix:' '        os: [ubuntu-26.04, macos-latest]' '    runs-on: ${{ matrix.os }}'
refuse "a matrix list holding macos-latest" 8
job '    runs-on: ubuntu-26.04';           accept "ubuntu-26.04"
job '    runs-on: macos-26';               accept "macos-26"
job '    strategy:' '      matrix:' '        os: [ubuntu-26.04, macos-26]' '    runs-on: ${{ matrix.os }}'
accept "a matrix of ubuntu-26.04 and macos-26"

[ "$fails" = 0 ] && { echo "check_workflows_test: all cases pass"; exit 0; }
echo "check_workflows_test: $fails case(s) failed"; exit 1
