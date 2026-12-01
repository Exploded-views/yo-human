#!/bin/sh
# hosted_restore_drill.sh: the restore drill, on this machine and nothing else. In a temp directory
# it runs yo-human-hosted serve under `litestream replicate -exec` onto a file:// replica, posts 3
# items, stops it, deletes the database, runs `litestream restore`, and expects `yo-human-hosted
# check` to report 3 items and integrity ok. Nothing leaves the machine: the server listens on
# loopback, and the replica is a directory.
#
# It drives litestream as production does (deploy/example/entrypoint.sh): through a generated
# litestream.yml shaped like deploy/example/litestream.yml, with a file:// replica in the temp
# directory in place of the bucket, and `restore -if-db-not-exists -if-replica-exists`.
#
# Ports: the MCP port and the one after it (the approval listener) are chosen so that nothing holds
# either. Readiness is the body `ok` from /healthz on both, and the bearer token is sent only after
# that, and only to the MCP port.
#
# Fails closed: without litestream on PATH it exits 2 and says so; it never exits 0 without a real
# restore. The temp directory and the processes this script started are removed on every exit, INT,
# TERM and HUP included. Litestream runs in its own process group; when it must be killed (it
# ignored TERM), the whole group goes, by the PGID recorded at start, so the server under it does
# not survive holding a port. No pattern kills.
# Test hooks: YH_DRILL_BIN (the server binary, default dist/yo-human-hosted), YH_DRILL_ITEMS (how
# many items to post, default 3; the check still wants 3), YH_DRILL_PORT_BASE (the first MCP port to
# try), YH_DRILL_READY_SECS and YH_DRILL_STOP_SECS (the readiness and TERM budgets, default 20),
# YH_DRILL_SYNC_WINDOW (seconds the replica must stay unchanged before litestream is stopped,
# default 3) and YH_DRILL_SYNC_SECS (the budget for that, default 30).
# Exit: 0 the drill passed, 1 it failed, 2 usage, or litestream, curl, the binary or a way to start
# a process group is missing.
set -u

[ $# -eq 0 ] || { echo "usage: hosted_restore_drill.sh" >&2; exit 2; }
command -v litestream >/dev/null 2>&1 || { echo "hosted_restore_drill: litestream not found" >&2; exit 2; }
command -v curl >/dev/null 2>&1 || { echo "hosted_restore_drill: curl not found" >&2; exit 2; }
d=${0%/*}
[ "$d" != "$0" ] || d=.
root=$(cd "$d/.." && pwd)
bin=${YH_DRILL_BIN:-$root/dist/yo-human-hosted}
[ -x "$bin" ] || { echo "hosted_restore_drill: $bin not found: run make build" >&2; exit 2; }
# litestream splits its -exec string on white space, so a path with a space would break it.
case $bin in *[[:space:]]*) echo "hosted_restore_drill: $bin has white space in its path" >&2; exit 2 ;; esac
items=${YH_DRILL_ITEMS:-3}
ready_secs=${YH_DRILL_READY_SECS:-20}
stop_secs=${YH_DRILL_STOP_SECS:-20}
sync_window=${YH_DRILL_SYNC_WINDOW:-3}
sync_secs=${YH_DRILL_SYNC_SECS:-30}
case $items$ready_secs$stop_secs$sync_window$sync_secs in '' | *[!0-9]*) echo "hosted_restore_drill: the YH_DRILL_ numbers must be digits" >&2; exit 2 ;; esac
want=3

umask 077
tmp=$(mktemp -d "${TMPDIR:-/tmp}/yh-drill.XXXXXX") || exit 2
pid=
pgid=

# alive PID: the process exists and is not a zombie (a child that exited and is not yet reaped).
alive() {
  kill -0 "$1" 2>/dev/null || return 1
  if [ -r "/proc/$1/stat" ]; then
    { read -r st <"/proc/$1/stat"; } 2>/dev/null
    case ${st:-} in *") Z "*) return 1 ;; esac
  fi
  return 0
}

# stop: end the replicate process this script started (TERM, then, after stop_secs, KILL for its
# whole process group, by the PGID recorded at start) and reap it. It returns 1 when the KILL could
# not be sent, and never exits: it also runs from the EXIT trap, where an exit would skip the
# removal of the temp directory and replace the exit status.
stop() {
  [ -n "$pid" ] || return 0
  kill -TERM "$pid" 2>/dev/null
  n=0
  while alive "$pid" && [ "$n" -lt "$stop_secs" ]; do
    sleep 1
    n=$((n + 1))
  done
  if alive "$pid"; then
    # `-s KILL --` is the form dash, bash and busybox all parse; dash rejects `-KILL --`. A KILL
    # that was sent cannot be ignored, so the wait below ends; a KILL that was not sent (the group
    # is gone and the pid is not, or kill failed) must not reach a wait that could hang.
    if ! kill -s KILL -- "-$pgid" 2>/dev/null; then
      kg=$pgid
      pid=
      pgid=
      echo "hosted_restore_drill: could not kill the litestream process group $kg" >&2
      return 1
    fi
  fi
  wait "$pid" 2>/dev/null
  pid=
  pgid=
}
trap 'stop; rm -rf "$tmp"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

fail() {
  echo "hosted_restore_drill: FAIL $*" >&2
  exit 1
}

# port_free PORT: nothing accepts a connection there (curl exits 7 on a refusal).
port_free() {
  curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$1/"
  [ $? -eq 7 ]
}

# wait_ok PORT: wait until PORT's /healthz answers with the body ok, while the server is alive.
wait_ok() {
  n=0
  until [ "$(curl -s --max-time 2 "http://127.0.0.1:$1/healthz")" = ok ]; do
    alive "$pid" || fail "the server under litestream exited before it was ready"
    n=$((n + 1))
    [ "$n" -lt $((ready_secs * 2)) ] || fail "the server did not answer /healthz with ok on port $1 in $ready_secs s"
    sleep 0.5
  done
}

# wait_synced: litestream 0.5.17 syncs on its interval (1 s) and not at shutdown, so a TERM right after
# the last write leaves an empty replica. Wait until the replica holds a file and its listing has not
# changed for sync_window seconds (default 3, at least two sync intervals), while litestream is alive.
wait_synced() {
  n=0
  same=0
  last=
  while :; do
    sig=$(ls -lR "$tmp/replica" 2>/dev/null)
    if [ -n "$(find "$tmp/replica" -type f 2>/dev/null)" ] && [ "$sig" = "$last" ]; then same=$((same + 1)); else same=0; fi
    last=$sig
    [ "$same" -lt "$sync_window" ] || return 0
    alive "$pid" || fail "litestream exited before the replica caught up"
    n=$((n + 1))
    [ "$n" -lt "$sync_secs" ] || fail "the replica did not catch up in $sync_secs s"
    sleep 1
  done
}

mkdir -m 700 "$tmp/data" "$tmp/replica" || exit 2
db=$tmp/data/bus.db
cfg=$tmp/litestream.yml
# The production config's shape (deploy/example/litestream.yml), with a directory for the bucket.
printf 'dbs:\n  - path: %s\n    replica:\n      url: file://%s\n' "$db" "$tmp/replica" >"$cfg"

port=${YH_DRILL_PORT_BASE:-$((20000 + $$ % 10000))}
tries=0
until port_free "$port" && port_free "$((port + 1))"; do
  tries=$((tries + 1))
  [ "$tries" -lt 50 ] || fail "no pair of free loopback ports near ${YH_DRILL_PORT_BASE:-20000}"
  port=$((port + 2))
done
aport=$((port + 1))
export YH_DB_PATH="$db"
export YH_LISTEN_MCP="127.0.0.1:$port"
export YH_LISTEN_APPROVE="127.0.0.1:$aport"
export YH_PUBLIC_URL="http://127.0.0.1:$port"
# Placeholders that LoadConfig requires and nothing reads yet (docs/hosted/local.md).
export YH_OWNER_GITHUB_ID="9223372036854775807"
export YH_GITHUB_CLIENT_ID="drill-placeholder"
export YH_GITHUB_CLIENT_SECRET="GITHUB-SECRET-FAKE"
export YH_WEBAUTHN_RP_ID="approve.example.com"
export YH_APPROVE_ORIGIN="https://approve.example.com"

# A node token for the posts, kept in a file only this user reads, so it is not on a command line.
# It is not used until both listeners have answered /healthz with ok.
token=$("$bin" token create --db "$db" --name drill --swarm drill 2>"$tmp/token.err") || fail "token create: $(cat "$tmp/token.err")"
printf 'Authorization: Bearer %s\n' "$token" >"$tmp/hdr"
unset token

# Litestream in its own process group, so the server under it can be ended with it: setsid where
# there is one, else perl's setpgrp then exec (the same pid, now its own group leader). Job control
# is no use: it needs a tty.
if command -v setsid >/dev/null 2>&1; then
  setsid litestream replicate -config "$cfg" -exec "$bin serve" >"$tmp/replicate.log" 2>&1 </dev/null &
  pid=$!
elif command -v perl >/dev/null 2>&1; then
  perl -e 'setpgrp(0, 0); exec @ARGV' -- litestream replicate -config "$cfg" -exec "$bin serve" >"$tmp/replicate.log" 2>&1 </dev/null &
  pid=$!
else
  echo "hosted_restore_drill: no setsid and no perl: cannot start litestream in its own process group" >&2
  exit 2
fi
pgid=$pid

wait_ok "$aport"
wait_ok "$port"

i=0
while [ "$i" -lt "$items" ]; do
  i=$((i + 1))
  body=$(printf '{"jsonrpc":"2.0","id":%s,"method":"tools/call","params":{"name":"post","arguments":{"kind":"notice","action":"none","severity":"low","urgency":"digest","handle":"drill-%s","title":"restore drill %s"}}}' "$i" "$i" "$i")
  code=$(curl -s -o "$tmp/post.out" -w '%{http_code}' --max-time 10 -H "@$tmp/hdr" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data "$body" "http://127.0.0.1:$port/mcp")
  [ "$code" = 200 ] || fail "post $i: HTTP $code"
  if grep -q '"isError":true' "$tmp/post.out"; then fail "post $i: the tool call failed: $(cut -c1-300 "$tmp/post.out")"; fi
done

wait_synced
stop || fail "the litestream process group could not be ended"

rm -f "$db" "$db-wal" "$db-shm"
[ ! -e "$db" ] || fail "the database could not be deleted"
# The production restore (deploy/example/entrypoint.sh): a missing database is restored from the
# replica, and neither an existing database nor a missing replica is an error, so the checks below
# are what prove the restore happened.
litestream restore -config "$cfg" -if-db-not-exists -if-replica-exists "$db" >"$tmp/restore.log" 2>&1 || fail "litestream restore failed"
[ -f "$db" ] || fail "litestream restore left no database"

"$bin" check --db "$db" >"$tmp/check.out" 2>&1 || fail "check failed: $(cat "$tmp/check.out")"
grep -qx 'integrity: ok' "$tmp/check.out" || fail "the restored database is not integrity ok"
grep -qx "items: $want" "$tmp/check.out" || fail "the restored database does not hold $want items"

echo "hosted_restore_drill: ok ($want items restored, integrity ok)"
exit 0
