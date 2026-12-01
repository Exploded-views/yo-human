#!/bin/sh
# hosted_restore_drill.sh: the restore drill, on this machine and nothing else. In a temp directory
# it runs yo-human-hosted serve under `litestream replicate -exec` onto a file:// replica, posts 3
# items, stops it, deletes the database, runs `litestream restore`, and expects `yo-human-hosted
# check` to report 3 items and integrity ok. Nothing leaves the machine: the server listens on
# loopback, and the replica is a directory.
#
# Fails closed: without litestream on PATH it exits 2 and says so; it never exits 0 without a real
# restore. The temp directory and the processes this script started are removed on every exit, INT
# and TERM included; it signals only the PID it started.
# Test hooks: YH_DRILL_BIN (the server binary, default dist/yo-human-hosted), YH_DRILL_ITEMS (how
# many items to post, default 3; the check still wants 3), YH_DRILL_PORT_BASE (the MCP port; the
# approval listener takes the next one).
# Exit: 0 the drill passed, 1 it failed, 2 usage, or litestream, curl or the binary is missing.
set -u

[ $# -eq 0 ] || { echo "usage: hosted_restore_drill.sh" >&2; exit 2; }
command -v litestream >/dev/null 2>&1 || { echo "hosted_restore_drill: litestream not found" >&2; exit 2; }
command -v curl >/dev/null 2>&1 || { echo "hosted_restore_drill: curl not found" >&2; exit 2; }
d=${0%/*}
[ "$d" != "$0" ] || d=.
root=$(cd "$d/.." && pwd)
bin=${YH_DRILL_BIN:-$root/dist/yo-human-hosted}
[ -x "$bin" ] || { echo "hosted_restore_drill: $bin not found: run make build" >&2; exit 2; }
items=${YH_DRILL_ITEMS:-3}
want=3

umask 077
tmp=$(mktemp -d "${TMPDIR:-/tmp}/yh-drill.XXXXXX") || exit 2
pid=
# stop: end the replicate process this script started (TERM, then KILL after 20 s) and reap it.
stop() {
  [ -n "$pid" ] || return 0
  kill -TERM "$pid" 2>/dev/null
  n=0
  while kill -0 "$pid" 2>/dev/null && [ "$n" -lt 20 ]; do
    sleep 1
    n=$((n + 1))
  done
  if kill -0 "$pid" 2>/dev/null; then kill -KILL "$pid" 2>/dev/null; fi
  wait "$pid" 2>/dev/null
  pid=
}
trap 'stop; rm -rf "$tmp"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

fail() {
  echo "hosted_restore_drill: FAIL $*" >&2
  exit 1
}

mkdir -m 700 "$tmp/data" "$tmp/replica" || exit 2
db=$tmp/data/bus.db
port=${YH_DRILL_PORT_BASE:-$((20000 + $$ % 20000))}
export YH_DB_PATH="$db"
export YH_LISTEN_MCP="127.0.0.1:$port"
export YH_LISTEN_APPROVE="127.0.0.1:$((port + 1))"
export YH_PUBLIC_URL="http://127.0.0.1:$port"
# Placeholders that LoadConfig requires and nothing reads yet (docs/hosted/local.md).
export YH_OWNER_GITHUB_ID="9223372036854775807"
export YH_GITHUB_CLIENT_ID="drill-placeholder"
export YH_GITHUB_CLIENT_SECRET="GITHUB-SECRET-FAKE"
export YH_WEBAUTHN_RP_ID="approve.example.com"
export YH_APPROVE_ORIGIN="https://approve.example.com"

# A node token for the posts, kept in a file only this user reads, so it is not on a command line.
token=$("$bin" token create --db "$db" --name drill --swarm drill 2>"$tmp/token.err") || fail "token create: $(cat "$tmp/token.err")"
printf 'Authorization: Bearer %s\n' "$token" >"$tmp/hdr"
unset token

litestream replicate -exec "$bin serve" "$db" "file://$tmp/replica" >"$tmp/replicate.log" 2>&1 &
pid=$!

n=0
until curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$port/healthz"; do
  n=$((n + 1))
  kill -0 "$pid" 2>/dev/null || fail "the server under litestream exited before it was ready"
  [ "$n" -lt 40 ] || fail "the server did not answer /healthz in 20 s"
  sleep 0.5
done

i=0
while [ "$i" -lt "$items" ]; do
  i=$((i + 1))
  body=$(printf '{"jsonrpc":"2.0","id":%s,"method":"tools/call","params":{"name":"post","arguments":{"kind":"notice","action":"none","severity":"low","urgency":"digest","handle":"drill-%s","title":"restore drill %s"}}}' "$i" "$i" "$i")
  code=$(curl -s -o "$tmp/post.out" -w '%{http_code}' --max-time 10 -H "@$tmp/hdr" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data "$body" "http://127.0.0.1:$port/mcp")
  [ "$code" = 200 ] || fail "post $i: HTTP $code"
  if grep -q '"isError":true' "$tmp/post.out"; then fail "post $i: the tool call failed: $(cut -c1-300 "$tmp/post.out")"; fi
done

stop

rm -f "$db" "$db-wal" "$db-shm"
[ ! -e "$db" ] || fail "the database could not be deleted"
litestream restore -o "$db" "file://$tmp/replica" >"$tmp/restore.log" 2>&1 || fail "litestream restore failed"
[ -f "$db" ] || fail "litestream restore left no database"

"$bin" check --db "$db" >"$tmp/check.out" 2>&1 || fail "check failed: $(cat "$tmp/check.out")"
grep -qx 'integrity: ok' "$tmp/check.out" || fail "the restored database is not integrity ok"
grep -qx "items: $want" "$tmp/check.out" || fail "the restored database does not hold $want items"

echo "hosted_restore_drill: ok ($want items restored, integrity ok)"
exit 0
