#!/bin/sh
# hosted_restore_drill_test.sh: tests for scripts/hosted_restore_drill.sh. Litestream is a stub on
# PATH (a small sh script that reads the drill's litestream.yml, copies the database to the replica
# when the server exits, and back on restore), so this runs everywhere; the server is the real
# dist/yo-human-hosted, which the caller builds first (make build). A missing binary is a failure,
# never a skip. The stub accepts only the production forms (deploy/example/entrypoint.sh):
# `replicate -config FILE -exec CMD` and `restore -config FILE -if-db-not-exists -if-replica-exists DB`.
# A curl wrapper on PATH logs each call and, when told to, answers /healthz with a fixed body or
# claims a port is busy; otherwise it runs the real curl.
# realdrill runs the drill against the real litestream, only with YH_DRILL_REAL=1 (the owner's go).
# Exit: 0 all cases pass, 1 a case failed.
set -u
# The shell the drill runs under: sh, or dash (make hosted-deploy-check runs this test once with
# each, because CI's /bin/sh is dash). Under a shell with neither setsid nor perl the drill
# exits 2, and the cases below fail with that message: they never skip.
tsh=${YH_TEST_SH:-sh}
root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/hosted_restore_drill.sh
real=$root/dist/yo-human-hosted
realcurl=$(command -v curl) || { echo "FAIL curl is missing"; exit 1; }
t=$(mktemp -d) || exit 1
fails=0
# Every process a stub started is recorded in $t/pids; the exit trap ends the ones still alive, by
# exact PID, so a failing case never leaves a server behind.
reap_pids() {
  if [ -f "$t/pids" ]; then
    while read -r p; do
      if kill -0 "$p" 2>/dev/null; then kill -KILL "$p" 2>/dev/null; fi
    done <"$t/pids"
    : >"$t/pids"
  fi
}
reap() {
  reap_pids
  rm -rf "$t"
}
trap reap EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

fail() { echo "FAIL $1"; fails=$((fails + 1)); }

if [ ! -x "$real" ]; then
  echo "FAIL $real is missing: run make build first (this test never skips)"
  exit 1
fi

mkdir -p "$t/stubbin" "$t/empty" "$t/wrapbin" "$t/curlbin"

# The stub litestream. replicate -config FILE -exec CMD runs CMD for the first database in FILE,
# passes TERM on to it, and copies the database to the replica as the real litestream does (see
# below: nothing before its first sync tick, then on every tick and once more at exit); restore -config FILE
# -if-db-not-exists -if-replica-exists DB copies it back, and does nothing when DB exists or the
# replica is empty, as the real flags do. STUB_MODE: ok, norestore (restores nothing, exits 0),
# save (ok, and keeps a copy of the database at STUB_SAVE), fixed (restores the database at
# STUB_FIXED), stubborn (replicate ignores TERM, INT and HUP and leaves CMD running).
# STUB_SAVECFG keeps a copy of the config; STUB_PIDS gets the stub's pid and CMD's. A call in the
# old URL form (`replicate -exec CMD DB URL`, `restore -o DB URL`, no -config) still works, so the
# other cases test their own behaviour, but it is written to STUB_LEGACY and run() fails the case.
cat >"$t/stubbin/litestream" <<'EOF'
#!/bin/sh
mode=${STUB_MODE:-ok}
cfg= cmd= ifdb=0 ifrep=0 out= p1= p2=
cmdline=${1:-}
if [ $# -gt 0 ]; then shift; fi
while [ $# -gt 0 ]; do
  case $1 in
  -config) cfg=$2; shift 2 ;;
  -exec) cmd=$2; shift 2 ;;
  -o) out=$2; shift 2 ;;
  -if-db-not-exists) ifdb=1; shift ;;
  -if-replica-exists) ifrep=1; shift ;;
  -*) echo "stub litestream: unknown flag $1" >&2; exit 2 ;;
  *) if [ -z "$p1" ]; then p1=$1; else p2=$1; fi; shift ;;
  esac
done
db= rep=
if [ -n "$cfg" ]; then
  [ -f "$cfg" ] || { echo "stub litestream: no such config" >&2; exit 2; }
  while IFS= read -r l; do
    case $l in
    *"- path: "*) db=${l#*path: } ;;
    *"url: file://"*) rep=${l#*url: file://} ;;
    esac
  done <"$cfg"
  [ -n "$db" ] && [ -n "$rep" ] || { echo "stub litestream: no database or file:// replica in the config" >&2; exit 2; }
  if [ -n "${STUB_SAVECFG:-}" ]; then cp "$cfg" "$STUB_SAVECFG"; fi
else
  printf '%s without -config\n' "$cmdline" >>"${STUB_LEGACY:-/dev/null}"
  case $cmdline in
  replicate) db=$p1; rep=${p2#file://} ;;
  restore) db=$out; rep=${p1#file://} ;;
  esac
fi
case $cmdline in
replicate)
  [ -n "$cmd" ] || { echo "stub litestream: -exec is required" >&2; exit 2; }
  mkdir -p "$rep"
  ( eval "exec $cmd" ) &
  c=$!
  # Replication as the real litestream 0.5.17 behaves in the drill (its debug log): the database is
  # "not ready: page size not initialized" until litestream's first sync tick, about 1 s after it
  # starts; only then is anything replicated. A stop before that replicates nothing, even though
  # shutdown does a final sync once the database is ready. The stub copies the database at its
  # first tick (STUB_INIT seconds after start, default 3) and then on every tick, and copies once
  # more at exit only if that first tick has happened.
  (
    sleep "${STUB_INIT:-3}"
    while :; do
      if [ -f "$db" ]; then
        cp "$db" "$rep/bus.db"
        if [ -f "$db-wal" ]; then cp "$db-wal" "$rep/bus.db-wal"; fi
      fi
      sleep 0.3
    done
  ) &
  s=$!
  if [ -n "${STUB_PIDS:-}" ]; then printf '%s\n%s\n%s\n' "$$" "$c" "$s" >>"$STUB_PIDS"; fi
  if [ "$mode" = stubborn ]; then
    trap '' TERM INT HUP
    while :; do sleep 1; done
  fi
  trap 'kill -TERM $c 2>/dev/null' TERM INT
  wait $c
  wait $c
  trap - TERM INT
  kill "$s" 2>/dev/null
  if [ -f "$rep/bus.db" ] && [ -f "$db" ]; then
    cp "$db" "$rep/bus.db"
    if [ -f "$db-wal" ]; then cp "$db-wal" "$rep/bus.db-wal"; fi
  fi
  if [ "$mode" = save ]; then cp "$db" "$STUB_SAVE"; fi
  exit 0
  ;;
restore)
  if [ -n "$cfg" ]; then
    [ "$ifdb" = 1 ] && [ "$ifrep" = 1 ] || { echo "stub litestream: restore needs -if-db-not-exists and -if-replica-exists" >&2; exit 2; }
    [ "$p1" = "$db" ] || { echo "stub litestream: restore wants the configured database path" >&2; exit 2; }
  fi
  [ -n "$db" ] || exit 2
  [ ! -e "$db" ] || exit 0
  case $mode in
  norestore) exit 0 ;;
  fixed) cp "$STUB_FIXED" "$db"; exit 0 ;;
  esac
  [ -f "$rep/bus.db" ] || exit 0
  cp "$rep/bus.db" "$db"
  if [ -f "$rep/bus.db-wal" ]; then cp "$rep/bus.db-wal" "$db-wal"; fi
  exit 0
  ;;
esac
echo "stub litestream: unknown command" >&2
exit 2
EOF
chmod +x "$t/stubbin/litestream"

# The curl wrapper: logs its arguments (the URL is the last one); FAKE_HEALTH answers every /healthz
# with that body; a port in FAKE_BUSY accepts the drill's bind probe (an http://127.0.0.1:PORT/ URL).
cat >"$t/curlbin/curl" <<EOF
#!/bin/sh
printf '%s\n' "\$*" >>"\${CURL_LOG:-/dev/null}"
last=
for a in "\$@"; do last=\$a; done
case \$last in
*/healthz)
  if [ -n "\${FAKE_HEALTH:-}" ]; then printf '%s' "\$FAKE_HEALTH"; exit 0; fi ;;
http://127.0.0.1:*/)
  p=\${last#http://127.0.0.1:}
  p=\${p%/}
  for b in \${FAKE_BUSY:-}; do
    if [ "\$b" = "\$p" ]; then exit 0; fi
  done ;;
esac
exec "$realcurl" "\$@"
EOF
chmod +x "$t/curlbin/curl"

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

# refused PORT: nothing accepts a connection there (curl exits 7 on a refusal). Real curl, no wrapper.
refused() {
  "$realcurl" -s -o /dev/null --max-time 2 "http://127.0.0.1:$1/"
  [ $? -eq 7 ]
}

# freebase: sets P to a port whose next six ports all refuse connections.
freebase() {
  P=$((21000 + $$ % 3000))
  while :; do
    ok=1
    for o in 0 1 2 3 4 5; do refused "$((P + o))" || ok=0; done
    [ "$ok" = 1 ] && return 0
    P=$((P + 6))
  done
}

# run NAME WANT_EXIT [ENV=VALUE...]: the drill with the stub litestream and the curl wrapper first on PATH.
run() {
  name=$1 want=$2
  shift 2
  : >"$t/curl.log"
  : >"$t/pids"
  : >"$t/legacy"
  env PATH="$t/curlbin:$t/stubbin:$PATH" CURL_LOG="$t/curl.log" STUB_PIDS="$t/pids" STUB_LEGACY="$t/legacy" YH_DRILL_SYNC_WINDOW=2 "$@" "$tsh" "$script" >"$t/out" 2>"$t/err"
  got=$?
  if [ "$got" = 2 ] && grep -q 'own process group' "$t/err"; then
    fail "$name: under $tsh the drill cannot start litestream in its own process group (no setsid, no perl)"
  fi
  if [ -s "$t/legacy" ]; then
    fail "$name: the drill called litestream without -config (the URL form), not as production does"
  fi
  if [ "$got" != "$want" ]; then
    fail "$name: want exit $want, got $got"
    sed 's/^/     /' "$t/err"
    want_err=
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
PATH="$t/empty" "$(command -v "$tsh")" "$script" >"$t/out" 2>"$t/err"
got=$?
printf 'hosted_restore_drill: litestream not found\n' >"$t/want"
if [ "$got" != 2 ]; then
  fail "nolitestream: want exit 2, got $got"
elif ! cmp -s "$t/want" "$t/err"; then
  fail "nolitestream: stderr is not exactly 'hosted_restore_drill: litestream not found'"
else
  echo "ok   nolitestream (exit 2)"
fi

PATH="$t/stubbin:$PATH" "$tsh" "$script" extra-arg >"$t/out" 2>"$t/err"
got=$?
if [ "$got" = 2 ]; then echo "ok   usage (exit 2)"; else fail "usage: want exit 2, got $got"; fi

run drill-pass 0 STUB_MODE=ok

# prod-form: the drill drives litestream as production does, through a config file shaped like
# deploy/example/litestream.yml (a dbs list with one path and a replica), here with a file:// replica.
# The stub refuses any other form, so a pass above already means the flags; this checks the file.
run prod-form 0 STUB_MODE=ok STUB_SAVECFG="$t/drill.yml"
if [ -s "$t/drill.yml" ]; then
  for want_line in 'dbs:' '    replica:'; do
    grep -qx -- "$want_line" "$t/drill.yml" || fail "prod-form: the config lacks the line '$want_line'"
  done
  grep -q '^  - path: /' "$t/drill.yml" || fail "prod-form: the config lacks a '  - path: /...' database"
  grep -q '^      url: file:///' "$t/drill.yml" || fail "prod-form: the config lacks a '      url: file:///...' replica"
  if grep -q 'bucket\|s3\|endpoint' "$t/drill.yml"; then fail "prod-form: the config names object storage"; fi
else
  fail "prod-form: the stub saw no config"
fi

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

# ready-not-ok: something else answers /healthz with a body that is not ok. The drill must not call
# that ready, and must not send the bearer token to it (no post reaches /mcp).
want_err='did not answer'
if run ready-not-ok 1 STUB_MODE=ok FAKE_HEALTH=teapot YH_DRILL_READY_SECS=2; then
  if grep -q '/mcp' "$t/curl.log"; then fail "ready-not-ok: the drill posted to /mcp before the server was proven ready"; fi
fi

# busy ports: the drill skips a port pair where either port is held, and probes /healthz and posts
# on the pair it chose. P is the base; the next pair is P+2 and P+3.
freebase
for busy in "$P" "$((P + 1))"; do
  run "busy-port-$busy" 0 STUB_MODE=ok YH_DRILL_PORT_BASE="$P" FAKE_BUSY="$busy"
  if grep -q "127.0.0.1:$P/healthz\|127.0.0.1:$((P + 1))/healthz" "$t/curl.log"; then
    fail "busy-port-$busy: the drill used a port pair with a held port"
  fi
  grep -q "127.0.0.1:$((P + 2))/mcp" "$t/curl.log" || fail "busy-port-$busy: the drill did not move on to the next pair"
done

# killpath: a litestream that ignores TERM, with serve under it holding both ports. The drill must
# end the whole process group, so after it exits both ports refuse connections. The stub has synced
# the database by then, so the restore works and the drill passes (exit 0).
freebase
want_err=
run killpath 0 STUB_MODE=stubborn YH_DRILL_PORT_BASE="$P" YH_DRILL_STOP_SECS=2
for o in 0 1; do
  n=0
  until refused "$((P + o))" || [ "$n" -ge 6 ]; do sleep 0.5; n=$((n + 1)); done
  refused "$((P + o))" || fail "killpath: port $((P + o)) is still held after the drill ended"
done
reap_pids

# hup: a HUP in the middle of the drill (a closed terminal) runs the cleanup, so the server under
# the stub is gone and both ports are free. The drill is held in its readiness loop by a fake body.
freebase
: >"$t/curl.log"
rm -f "$t/pids"
PATH="$t/curlbin:$t/stubbin:$PATH" CURL_LOG="$t/curl.log" STUB_PIDS="$t/pids" FAKE_HEALTH=teapot \
  YH_DRILL_PORT_BASE="$P" YH_DRILL_READY_SECS=60 YH_DRILL_STOP_SECS=2 "$tsh" "$script" >"$t/out" 2>"$t/err" &
dpid=$!
n=0
until [ -s "$t/pids" ] && grep -q '/healthz' "$t/curl.log" || [ "$n" -ge 40 ]; do sleep 0.5; n=$((n + 1)); done
sleep 1
kill -HUP "$dpid" 2>/dev/null
# The wait is bounded: a watchdog (its own pid, ended below) kills a drill that ignores the HUP.
( sleep 30; kill -KILL "$dpid" 2>/dev/null ) >/dev/null 2>&1 &
wdog=$!
wait "$dpid"
got=$?
kill "$wdog" 2>/dev/null
wait "$wdog" 2>/dev/null
if [ "$got" != 129 ]; then fail "hup: want exit 129, got $got"; else echo "ok   hup (exit 129)"; fi
for o in 0 1; do
  n=0
  until refused "$((P + o))" || [ "$n" -ge 6 ]; do sleep 0.5; n=$((n + 1)); done
  refused "$((P + o))" || fail "hup: port $((P + o)) is still held after the HUP"
done
reap_pids

# trapstop: stop() runs from the EXIT trap (after a HUP) and the group KILL fails (a kill shim that
# refuses KILL, as when the group is already gone but the leader is not). The trap must still remove
# the temp directory, which holds the drill's bearer token and database, and the HUP's exit status
# 129 must survive. The drill is sourced into a shell that defines the shim.
freebase
: >"$t/curl.log"
rm -f "$t/pids"
mkdir -p "$t/tmpd"
PATH="$t/curlbin:$t/stubbin:$PATH" CURL_LOG="$t/curl.log" STUB_PIDS="$t/pids" FAKE_HEALTH=teapot \
  STUB_MODE=stubborn TMPDIR="$t/tmpd" YH_DRILL_PORT_BASE="$P" YH_DRILL_READY_SECS=60 YH_DRILL_STOP_SECS=2 \
  "$tsh" -c 'kill() { case "$*" in *KILL*) return 1 ;; esac; command kill "$@"; }; . "$0"' "$script" >"$t/out" 2>"$t/err" &
dpid=$!
n=0
until [ -s "$t/pids" ] && grep -q '/healthz' "$t/curl.log" || [ "$n" -ge 40 ]; do sleep 0.5; n=$((n + 1)); done
sleep 1
kill -HUP "$dpid" 2>/dev/null
( sleep 30; kill -KILL "$dpid" 2>/dev/null ) >/dev/null 2>&1 &
wdog=$!
wait "$dpid"
got=$?
kill "$wdog" 2>/dev/null
wait "$wdog" 2>/dev/null
left=0
for f in "$t/tmpd"/*; do [ -e "$f" ] && left=1; done
if [ "$got" != 129 ]; then fail "trapstop: want exit 129, got $got"; else echo "ok   trapstop (exit 129)"; fi
[ "$left" = 0 ] || fail "trapstop: the temp directory (with the token file) was left behind"
reap_pids

# realdrill: the real litestream, only when the owner has said go.
if [ "${YH_DRILL_REAL:-}" = 1 ]; then
  "$tsh" "$script" >"$t/out" 2>"$t/err"
  got=$?
  if [ "$got" = 0 ]; then echo "ok   realdrill (exit 0)"; else fail "realdrill: want exit 0, got $got"; fi
else
  echo "skip realdrill: YH_DRILL_REAL unset"
fi

[ "$fails" = 0 ] || { echo "hosted_restore_drill_test: $fails failure(s)"; exit 1; }
echo "hosted_restore_drill_test: all cases pass"
