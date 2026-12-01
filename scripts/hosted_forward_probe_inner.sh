#!/bin/sh
# hosted_forward_probe_inner.sh: CI only. It runs inside the built image (hosted_forward_probe.sh
# starts it) and drives the real forwarder binary the entrypoint would run, against a fake backend on
# loopback: several concurrent connections, a client that half-closes (sends its request, then ends
# its side) and a 25 s hold before the reply (the longest long-poll). It uses the same argv as
# deploy/example/entrypoint.sh's forward_argv, on probe ports. Skipped, and says so, if there is no
# forwarder binary. Exit: 0 all pass or skipped, 1 a case failed.
set -u
FB=${FORWARD_BIN:-/usr/local/bin/socat}
B=/bin/busybox
if [ ! -x "$FB" ]; then
  echo "skip: no forwarder binary at $FB, so the forwarder probe did not run"
  exit 0
fi
fails=0
fail() { echo "FAIL $1"; fails=$((fails + 1)); }
ok() { echo "ok   $1"; }

d=/tmp/probe
$B mkdir -p "$d" || exit 1
# The backend: read the delay, wait that long, answer.
$B cat >"$d/backend.sh" <<'EOF'
read -r delay
sleep "$delay"
echo "reply-$delay"
EOF
"$FB" TCP-LISTEN:18081,bind=127.0.0.1,fork,reuseaddr EXEC:"/bin/sh $d/backend.sh" &
back=$!
"$FB" -t 60 TCP-LISTEN:18080,bind=0.0.0.0,fork,reuseaddr,max-children=64 TCP:127.0.0.1:18081 &
fwd=$!
trap 'kill $back $fwd 2>/dev/null' EXIT
sleep 1

# client DELAY NAME: send one line, then end the client's side (a half-close), and keep what comes back.
client() {
  echo "$1" | "$FB" -t 60 - TCP:127.0.0.1:18080 >"$d/out.$2" 2>/dev/null
}

# concurrency: four 3 s requests at once take about 3 s, not 12
t0=$($B date +%s)
pids=
for n in 1 2 3 4; do
  client 3 "c$n" &
  pids="$pids $!"
done
wait $pids
t1=$($B date +%s)
good=0
for n in 1 2 3 4; do
  [ "$($B cat "$d/out.c$n" 2>/dev/null)" = reply-3 ] && good=$((good + 1))
done
[ "$good" = 4 ] && ok "four concurrent half-closing clients each get their reply" || fail "concurrent: $good of 4 replies"
[ $((t1 - t0)) -lt 9 ] && ok "the four ran concurrently ($((t1 - t0)) s)" || fail "concurrent: took $((t1 - t0)) s, they were serialised"

# a 25 s long-poll through a half-closed client
client 25 long
[ "$($B cat "$d/out.long" 2>/dev/null)" = reply-25 ] && ok "a 25 s hold after a half-close still gets its reply" || fail "long-poll: no reply after 25 s"

[ "$fails" = 0 ] || { echo "hosted_forward_probe_inner: $fails failure(s)"; exit 1; }
echo "hosted_forward_probe_inner: all cases pass"
