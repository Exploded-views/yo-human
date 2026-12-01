#!/bin/sh
# hosted_restore_drill_test.sh: tests for scripts/hosted_restore_drill.sh. Litestream is a stub on
# PATH (a small sh script that copies the database to a file:// replica when the server exits, and
# back on restore), so this runs everywhere; the server is the real dist/yo-human-hosted, which the
# caller builds first (make build). A missing binary is a failure, never a skip.
# realdrill runs the drill against the real litestream, only with YH_DRILL_REAL=1 (the owner's go).
# Exit: 0 all cases pass, 1 a case failed.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/hosted_restore_drill.sh
real=$root/dist/yo-human-hosted
t=$(mktemp -d) || exit 1
trap 'rm -rf "$t"' EXIT
fails=0

fail() { echo "FAIL $1"; fails=$((fails + 1)); }

if [ ! -x "$real" ]; then
  echo "FAIL $real is missing: run make build first (this test never skips)"
  exit 1
fi

mkdir -p "$t/stubbin" "$t/empty" "$t/wrapbin"

# The stub litestream: replicate -exec CMD DB URL runs CMD, passes TERM on to it, and copies DB to
# the replica when CMD exits; restore -o OUT URL copies it back, and refuses an existing OUT as the
# real one does. STUB_MODE: ok, norestore (restores nothing, exits 0), save (ok, and keeps a copy of
# the database at STUB_SAVE), fixed (restores the database at STUB_FIXED).
cat >"$t/stubbin/litestream" <<'EOF'
#!/bin/sh
mode=${STUB_MODE:-ok}
path_of() { printf '%s\n' "${1#file://}"; }
case ${1:-} in
replicate)
  shift
  cmd=
  while [ $# -gt 2 ]; do
    case $1 in
    -exec) cmd=$2; shift 2 ;;
    *) shift ;;
    esac
  done
  db=$1
  rep=$(path_of "$2")
  mkdir -p "$rep"
  ( eval "exec $cmd" ) &
  c=$!
  trap 'kill -TERM $c 2>/dev/null' TERM INT
  wait $c
  wait $c
  trap - TERM INT
  if [ -f "$db" ]; then cp "$db" "$rep/bus.db"; fi
  if [ -f "$db-wal" ]; then cp "$db-wal" "$rep/bus.db-wal"; fi
  if [ "$mode" = save ]; then cp "$db" "$STUB_SAVE"; fi
  exit 0
  ;;
restore)
  shift
  out=
  while [ $# -gt 1 ]; do
    case $1 in
    -o) out=$2; shift 2 ;;
    *) shift ;;
    esac
  done
  rep=$(path_of "$1")
  [ -n "$out" ] || exit 2
  if [ -e "$out" ]; then echo "stub litestream: output path already exists" >&2; exit 1; fi
  case $mode in
  norestore) exit 0 ;;
  fixed) cp "$STUB_FIXED" "$out"; exit 0 ;;
  esac
  [ -f "$rep/bus.db" ] || { echo "stub litestream: no replica" >&2; exit 1; }
  cp "$rep/bus.db" "$out"
  if [ -f "$rep/bus.db-wal" ]; then cp "$rep/bus.db-wal" "$out-wal"; fi
  exit 0
  ;;
esac
echo "stub litestream: unknown command" >&2
exit 2
EOF
chmod +x "$t/stubbin/litestream"

# A wrapper server binary: the real one, except that check prints WRAP_CHECK when it is set.
cat >"$t/wrapbin/yo-human-hosted" <<EOF
#!/bin/sh
if [ "\${1:-}" = check ] && [ -n "\${WRAP_CHECK:-}" ]; then
  printf '%s\n' "\$WRAP_CHECK"
  exit 0
fi
exec "$real" "\$@"
EOF
chmod +x "$t/wrapbin/yo-human-hosted"

# run NAME WANT_EXIT [ENV=VALUE...]: the drill with the stub litestream first on PATH.
run() {
  name=$1 want=$2
  shift 2
  env PATH="$t/stubbin:$PATH" "$@" sh "$script" >"$t/out" 2>"$t/err"
  got=$?
  if [ "$got" != "$want" ]; then
    fail "$name: want exit $want, got $got"
    sed 's/^/     /' "$t/err"
    return 1
  fi
  if [ -n "$want_err" ] && ! grep -q -- "$want_err" "$t/err"; then
    fail "$name: it failed, but not with '$want_err'"
    sed 's/^/     /' "$t/err"
    want_err=
    return 1
  fi
  want_err=
  echo "ok   $name (exit $got)"
}
want_err=

# nolitestream: PATH without litestream, exit 2 and exactly one line on stderr.
PATH="$t/empty" /bin/sh "$script" >"$t/out" 2>"$t/err"
got=$?
printf 'hosted_restore_drill: litestream not found\n' >"$t/want"
if [ "$got" != 2 ]; then
  fail "nolitestream: want exit 2, got $got"
elif ! cmp -s "$t/want" "$t/err"; then
  fail "nolitestream: stderr is not exactly 'hosted_restore_drill: litestream not found'"
else
  echo "ok   nolitestream (exit 2)"
fi

PATH="$t/stubbin:$PATH" sh "$script" extra-arg >"$t/out" 2>"$t/err"
got=$?
if [ "$got" = 2 ]; then echo "ok   usage (exit 2)"; else fail "usage: want exit 2, got $got"; fi

run drill-pass 0 STUB_MODE=ok

want_err='restore left no database'
run restore-nothing 1 STUB_MODE=norestore

# Two items: first a drill that posts 2 and keeps the replicated database (it fails, as 2 is not 3),
# then a drill whose restore brings that 2-item database back.
want_err='does not hold 3 items'
run posts-two 1 STUB_MODE=save STUB_SAVE="$t/two.db" YH_DRILL_ITEMS=2
if [ -s "$t/two.db" ]; then
  want_err='does not hold 3 items'
  run restore-two-items 1 STUB_MODE=fixed STUB_FIXED="$t/two.db"
else
  fail "restore-two-items: no 2-item database was kept"
fi

want_err='not integrity ok'
run check-without-integrity 1 STUB_MODE=ok YH_DRILL_BIN="$t/wrapbin/yo-human-hosted" WRAP_CHECK="items: 3"
want_err='not integrity ok'
run check-bad-integrity 1 STUB_MODE=ok YH_DRILL_BIN="$t/wrapbin/yo-human-hosted" WRAP_CHECK="integrity: damaged
items: 3"

# realdrill: the real litestream, only when the owner has said go.
if [ "${YH_DRILL_REAL:-}" = 1 ]; then
  sh "$script" >"$t/out" 2>"$t/err"
  got=$?
  if [ "$got" = 0 ]; then echo "ok   realdrill (exit 0)"; else fail "realdrill: want exit 0, got $got"; fi
else
  echo "skip realdrill: YH_DRILL_REAL unset"
fi

[ "$fails" = 0 ] || { echo "hosted_restore_drill_test: $fails failure(s)"; exit 1; }
echo "hosted_restore_drill_test: all cases pass"
