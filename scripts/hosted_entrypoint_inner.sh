#!/bin/sh
# hosted_entrypoint_inner.sh: the entrypoint's behaviour tests. It runs inside the pinned busybox
# container that hosted_entrypoint_test.sh starts (the image's own shell and applets), with
# deploy/example/entrypoint.sh mounted at /app/entrypoint.sh. cloudflared, litestream and
# yo-human-hosted are fakes written here, so no network and no tunnel is involved. Fake secrets are
# obviously fake strings. Exit: 0 all cases pass, 1 a case failed.
set -u
EP=/app/entrypoint.sh
TOKEN=TUNNEL-TOKEN-FAKE
GHSEC=GITHUB-SECRET-FAKE
fails=0
fail() { echo "FAIL $1"; fails=$((fails + 1)); }
ok() { echo "ok   $1"; }

mkdir -p /out /ctl /fakebin /app /data || exit 1

# The fakes record what they were started with, then wait. A fake writes its own pid and execs
# sleep, so the pid in the file is the process that holds the environment under test.
cat >/fakebin/cloudflared <<'EOF'
#!/bin/sh
echo "$*" >/out/cloudflared.args
echo $$ >/out/cloudflared.pid
# Flag files, not variables (the entrypoint strips cloudflared's environment): /ctl/cf-ignore-term is
# a cloudflared that ignores SIGTERM (an ignored signal survives exec); /ctl/clean one that exits 0
# on SIGTERM, as the real one does.
[ ! -e /ctl/cf-ignore-term ] || { trap '' TERM; exec sleep 600; }
if [ -e /ctl/clean ]; then
  sleep 600 &
  c=$!
  trap 'kill $c; exit 0' TERM
  wait $c
  exit 0
fi
exec sleep 600
EOF
cat >/app/yo-human-hosted <<'EOF'
#!/bin/sh
echo "$*" >/out/serve.args
echo $$ >/out/serve.pid
[ -z "${FAKE_SERVE_EXIT:-}" ] || exit 0
# /ctl/serve-slow-term: a server that uses 9 s of its drain after SIGTERM, then exits 0.
if [ -e /ctl/serve-slow-term ]; then
  sleep 600 &
  c=$!
  trap 'kill $c; sleep 9; echo drained >/out/serve.drained; exit 0' TERM
  wait $c
  exit 0
fi
# /ctl/serve-ignore-term: a server that ignores SIGTERM.
[ ! -e /ctl/serve-ignore-term ] || { trap '' TERM; exec sleep 600; }
exec sleep 600
EOF
cat >/fakebin/litestream <<'EOF'
#!/bin/sh
echo "$*" >>/out/litestream.args
case "$1" in
restore)
  env >/out/restore.env
  [ ! -e /ctl/restore-fails ] || exit 3
  exit 0
  ;;
replicate)
  [ "$2" = -exec ] || exit 64
  echo $$ >/out/litestream.pid
  env >/out/litestream.env
  # exec: serve is the stub's direct child whatever the shell, as under the real litestream -exec
  sh -c "exec $3" &
  c=$!
  trap 'kill -TERM $c; wait $c; [ -z "${FAKE_LS_SLOW:-}" ] || sleep 1; exit 0' TERM
  wait $c
  exit $?
  ;;
esac
exit 64
EOF
chmod +x /fakebin/cloudflared /app/yo-human-hosted /fakebin/litestream

alive() {
  s=$(cat "/proc/$1/stat" 2>/dev/null) || return 1
  case $s in *") Z "*) return 1 ;; esac
  return 0
}

# start [VAR=value ...]: the entrypoint in the background, with only the given variables on top of
# PATH, in a clean output directory.
start() {
  rm -f /out/* /tmp/timedout
  env -i PATH=/fakebin:/bin HOME=/data "$@" sh "$EP" >/out/ep.out 2>&1 &
  ep=$!
}

# waitfor FILE: wait up to 10s for a non-empty file.
waitfor() {
  i=0
  while [ ! -s "$1" ] && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i + 1)); done
  [ -s "$1" ]
}

# finish SECS: wait for the entrypoint to exit, killing it at the limit; sets rc and timed.
finish() {
  ( sleep "$1"; echo 1 >/tmp/timedout; kill -9 "$ep" 2>/dev/null ) &
  wd=$!
  wait "$ep"
  rc=$?
  kill "$wd" 2>/dev/null
  wait "$wd" 2>/dev/null
  if [ -f /tmp/timedout ]; then timed=1; else timed=0; fi
  rm -f /ctl/*
}

# noleak NAME: the entrypoint's own output holds neither fake secret value.
noleak() {
  if grep -q -e "$TOKEN" -e "$GHSEC" /out/ep.out; then fail "$1: a secret value is in the container output"; fi
}

# environ PID: the process's environment, one NAME=value per line.
environ() { tr '\0' '\n' <"/proc/$1/environ"; }

# running NAME [VAR=value ...]: start, and wait for both children to be up.
running() {
  case_name=$1
  shift
  start "$@"
  if ! waitfor /out/cloudflared.pid || ! waitfor /out/serve.pid || ! waitfor /out/litestream.pid; then
    fail "$case_name: the children did not start"
    return 1
  fi
}

# --- a missing or empty TUNNEL_TOKEN: exit 78, only the name printed, nothing started ---
for variant in missing empty; do
  if [ "$variant" = empty ]; then start TUNNEL_TOKEN= YH_GITHUB_CLIENT_SECRET=$GHSEC; else start YH_GITHUB_CLIENT_SECRET=$GHSEC; fi
  finish 10
  [ "$timed" = 0 ] || fail "token-$variant: the entrypoint hung"
  [ "$rc" = 78 ] && ok "token-$variant exits 78" || fail "token-$variant: want exit 78, got $rc"
  grep -q TUNNEL_TOKEN /out/ep.out || fail "token-$variant: the message does not name TUNNEL_TOKEN"
  [ "$(wc -l </out/ep.out)" -le 2 ] || fail "token-$variant: more than the name was printed"
  noleak "token-$variant"
  [ ! -e /out/litestream.args ] || fail "token-$variant: restore ran before the token check"
done

# --- the happy path: the commands, the environments and a clean stop on SIGTERM ---
REPKEY=REPLICA-KEY-FAKE
if running happy TUNNEL_TOKEN=$TOKEN YH_GITHUB_CLIENT_SECRET=$GHSEC LITESTREAM_SECRET_ACCESS_KEY=$REPKEY; then
  # restore and replicate get what Litestream needs, and not the tunnel token or the app's secrets
  if grep -q -e "$TOKEN" -e "$GHSEC" -e '^TUNNEL_TOKEN' -e '^YH_' /out/restore.env; then fail "happy: restore's environment holds the tunnel token or an app secret"; else ok "restore's environment lacks the token and the app's secrets"; fi
  grep -q "^LITESTREAM_SECRET_ACCESS_KEY=$REPKEY\$" /out/restore.env && ok "restore keeps the replica's key" || fail "happy: restore lost LITESTREAM_SECRET_ACCESS_KEY"
  grep -q "^LITESTREAM_SECRET_ACCESS_KEY=$REPKEY\$" /out/litestream.env && ok "replicate keeps the replica's key" || fail "happy: replicate lost LITESTREAM_SECRET_ACCESS_KEY"
  want='restore -if-db-not-exists -if-replica-exists /data/bus.db'
  [ "$(sed -n 1p /out/litestream.args)" = "$want" ] && ok "restore comes first, with its flags" || fail "happy: litestream's first call is not '$want'"
  want='replicate -exec /app/yo-human-hosted serve'
  [ "$(sed -n 2p /out/litestream.args)" = "$want" ] && ok "replicate runs serve" || fail "happy: litestream's second call is not '$want'"
  want='tunnel --no-autoupdate --metrics 127.0.0.1:20241 run'
  [ "$(cat /out/cloudflared.args)" = "$want" ] && ok "cloudflared, metrics on loopback" || fail "happy: cloudflared's arguments are not '$want'"
  [ "$(cat /out/serve.args)" = serve ] || fail "happy: serve got other arguments"

  environ "$(cat /out/serve.pid)" >/out/serve.env
  if grep -q -e "$TOKEN" -e '^TUNNEL_TOKEN' /out/serve.env; then fail "happy: serve's environment holds the tunnel token"; else ok "serve's environment lacks the token"; fi
  grep -q "^YH_GITHUB_CLIENT_SECRET=$GHSEC\$" /out/serve.env && ok "serve keeps the app's secrets" || fail "happy: serve lost YH_GITHUB_CLIENT_SECRET"

  environ "$(cat /out/cloudflared.pid)" >/out/cf.env
  grep -q "^TUNNEL_TOKEN=$TOKEN\$" /out/cf.env && ok "cloudflared has its token" || fail "happy: cloudflared lacks TUNNEL_TOKEN"
  if grep -q -e "$GHSEC" -e "$REPKEY" -e '^YH_' -e '^LITESTREAM_' /out/cf.env; then fail "happy: cloudflared's environment holds an app variable"; else ok "cloudflared's environment lacks the app's secrets"; fi
  extra=$(sed 's/=.*//' /out/cf.env | grep -v -x -e PATH -e HOME -e TUNNEL_TOKEN -e SSL_CERT_FILE -e NO_AUTOUPDATE -e PWD -e SHLVL -e '')
  [ -z "$extra" ] || fail "happy: cloudflared has unexpected variables: $(echo $extra)"
  if grep -q "$TOKEN" /out/cloudflared.args; then fail "happy: the token is on cloudflared's command line"; fi

  kill -TERM "$ep"
  finish 10
  [ "$timed" = 0 ] || fail "happy: SIGTERM did not stop the entrypoint"
  [ "$rc" = 0 ] && ok "SIGTERM: clean exit" || fail "happy: after SIGTERM want exit 0, got $rc"
  if alive "$(cat /out/cloudflared.pid)" || alive "$(cat /out/serve.pid)"; then fail "happy: a child outlived SIGTERM"; else ok "SIGTERM stops both children"; fi
  noleak happy
fi

# --- killing a child stops the other and exits non-zero ---
if running kill-serve TUNNEL_TOKEN=$TOKEN YH_GITHUB_CLIENT_SECRET=$GHSEC; then
  cf=$(cat /out/cloudflared.pid)
  kill -9 "$(cat /out/serve.pid)"
  finish 10
  [ "$timed" = 0 ] || fail "kill-serve: the entrypoint did not exit"
  [ "$rc" != 0 ] && [ "$timed" = 0 ] && ok "killing serve exits non-zero ($rc)" || fail "kill-serve: want a non-zero exit, got $rc"
  if alive "$cf"; then fail "kill-serve: cloudflared kept running"; else ok "killing serve stops cloudflared"; fi
  noleak kill-serve
fi

if running kill-cloudflared TUNNEL_TOKEN=$TOKEN YH_GITHUB_CLIENT_SECRET=$GHSEC; then
  sv=$(cat /out/serve.pid)
  ls=$(cat /out/litestream.pid)
  kill -9 "$(cat /out/cloudflared.pid)"
  finish 10
  [ "$timed" = 0 ] || fail "kill-cloudflared: the entrypoint did not exit"
  [ "$rc" != 0 ] && [ "$timed" = 0 ] && ok "killing cloudflared exits non-zero ($rc)" || fail "kill-cloudflared: want a non-zero exit, got $rc"
  if alive "$sv" || alive "$ls"; then fail "kill-cloudflared: serve or litestream kept running"; else ok "killing cloudflared stops serve"; fi
  noleak kill-cloudflared
fi

# --- cloudflared exiting with status 0 (its clean stop) still ends the container non-zero ---
touch /ctl/clean
start TUNNEL_TOKEN=$TOKEN
waitfor /out/serve.pid && waitfor /out/cloudflared.pid
kill -TERM "$(cat /out/cloudflared.pid)"
finish 10
[ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "a clean cloudflared exit ends the container non-zero ($rc)" || fail "cloudflared-term: want a non-zero exit, got $rc (timed out: $timed)"

# --- serve exiting on its own with status 0 still ends the container non-zero, and stops the tunnel ---
start TUNNEL_TOKEN=$TOKEN FAKE_SERVE_EXIT=1
waitfor /out/cloudflared.pid
cf=$(cat /out/cloudflared.pid)
finish 10
[ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "a clean serve exit still ends the container non-zero ($rc)" || fail "serve-exits-0: want a non-zero exit, got $rc (timed out: $timed)"
if alive "$cf"; then fail "serve-exits-0: cloudflared kept running"; fi

# --- an inherited TUNNEL_METRICS must not un-pin cloudflared's metrics address ---
if running metrics-env TUNNEL_TOKEN=$TOKEN TUNNEL_METRICS=0.0.0.0:2000; then
  want='tunnel --no-autoupdate --metrics 127.0.0.1:20241 run'
  [ "$(cat /out/cloudflared.args)" = "$want" ] && ok "metrics stay on loopback with TUNNEL_METRICS set" || fail "metrics-env: cloudflared's arguments are not '$want'"
  if environ "$(cat /out/cloudflared.pid)" | grep -q '^TUNNEL_METRICS='; then fail "metrics-env: TUNNEL_METRICS is in cloudflared's environment"; fi
  kill -TERM "$ep"
  finish 10
fi

# --- a second SIGTERM during the stop does not change the exit status ---
if running double-term TUNNEL_TOKEN=$TOKEN FAKE_LS_SLOW=1; then
  kill -TERM "$ep"
  sleep 0.3
  kill -TERM "$ep"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 0 ] && ok "a second SIGTERM leaves exit 0" || fail "double-term: want exit 0, got $rc (timed out: $timed)"
fi

# --- a child that ignores SIGTERM is killed, within the platform's 15 s ---
touch /ctl/cf-ignore-term
if running stuck-cf TUNNEL_TOKEN=$TOKEN; then
  cf=$(cat /out/cloudflared.pid)
  # the fake really is stuck: a TERM to it changes nothing, so the case cannot pass vacuously
  kill -TERM "$cf"
  sleep 0.5
  alive "$cf" || fail "stuck-cf: the fake cloudflared died on SIGTERM, so it is not stuck"
  t0=$(date +%s)
  kill -9 "$(cat /out/serve.pid)"
  finish 25
  t1=$(date +%s)
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "a stuck cloudflared does not keep the container up ($rc)" || fail "stuck-cf: want a non-zero exit, got $rc (timed out: $timed)"
  [ $((t1 - t0)) -lt 15 ] || fail "stuck-cf: the stop took $((t1 - t0)) s, over the platform's 15 s"
  if alive "$cf"; then fail "stuck-cf: cloudflared is still alive"; fi
fi
touch /ctl/cf-ignore-term
if running stuck-term TUNNEL_TOKEN=$TOKEN; then
  cf=$(cat /out/cloudflared.pid)
  t0=$(date +%s)
  kill -TERM "$ep"
  finish 25
  t1=$(date +%s)
  [ "$timed" = 0 ] && ok "SIGTERM with a stuck cloudflared still ends" || fail "stuck-term: the entrypoint did not exit"
  [ $((t1 - t0)) -lt 15 ] || fail "stuck-term: the stop took $((t1 - t0)) s, over the platform's 15 s"
  if alive "$cf"; then fail "stuck-term: cloudflared is still alive"; fi
fi

# --- a server that ignores SIGTERM is killed too, within the platform's 15 s ---
touch /ctl/serve-ignore-term
if running stuck-serve TUNNEL_TOKEN=$TOKEN; then
  ls=$(cat /out/litestream.pid)
  t0=$(date +%s)
  kill -TERM "$ep"
  finish 25
  t1=$(date +%s)
  [ "$timed" = 0 ] && ok "SIGTERM with a stuck server still ends" || fail "stuck-serve: the entrypoint did not exit"
  [ $((t1 - t0)) -lt 15 ] || fail "stuck-serve: the stop took $((t1 - t0)) s, over the platform's 15 s"
  if alive "$ls"; then fail "stuck-serve: litestream is still alive"; fi
fi

# --- cloudflared dies while serve is draining: serve gets its drain, not an early KILL ---
touch /ctl/serve-slow-term
if running drain-after-cf-death TUNNEL_TOKEN=$TOKEN; then
  kill -9 "$(cat /out/cloudflared.pid)"
  finish 25
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "cloudflared's death ends the container non-zero ($rc)" || fail "drain-after-cf-death: want a non-zero exit, got $rc (timed out: $timed)"
  [ -e /out/serve.drained ] && ok "serve finished its 9 s drain before the stop ended" || fail "drain-after-cf-death: serve was killed before its drain finished"
fi

# --- a second SIGTERM must not restart the stop's clock: a stuck server, a second TERM 5 s in ---
touch /ctl/serve-ignore-term
if running double-term-stuck TUNNEL_TOKEN=$TOKEN; then
  ls=$(cat /out/litestream.pid)
  t0=$(date +%s)
  kill -TERM "$ep"
  sleep 5
  kill -TERM "$ep"
  finish 25
  t1=$(date +%s)
  [ "$timed" = 0 ] && ok "a stuck server and a second SIGTERM still end" || fail "double-term-stuck: the entrypoint did not exit"
  [ $((t1 - t0)) -lt 15 ] || fail "double-term-stuck: the stop took $((t1 - t0)) s, over the platform's 15 s"
  if alive "$ls"; then fail "double-term-stuck: litestream is still alive"; fi
fi

# --- the worst case: serve uses its drain (9 s after SIGTERM) and cloudflared is stuck ---
touch /ctl/serve-slow-term /ctl/cf-ignore-term
if running worst-case TUNNEL_TOKEN=$TOKEN; then
  cf=$(cat /out/cloudflared.pid)
  ls=$(cat /out/litestream.pid)
  t0=$(date +%s)
  kill -TERM "$ep"
  finish 25
  t1=$(date +%s)
  [ "$timed" = 0 ] && [ "$rc" = 0 ] && ok "the worst-case stop ends with serve's status ($rc)" || fail "worst-case: want exit 0, got $rc (timed out: $timed)"
  [ $((t1 - t0)) -lt 15 ] || fail "worst-case: the stop took $((t1 - t0)) s, over the platform's 15 s"
  [ -e /out/serve.drained ] || fail "worst-case: serve was killed before its drain finished"
  if alive "$cf" || alive "$ls"; then fail "worst-case: cloudflared or litestream is still alive"; fi
fi

# --- an inherited lowercase cf_metrics must not un-pin the metrics address either ---
if running cf-metrics-env TUNNEL_TOKEN=$TOKEN cf_metrics=0.0.0.0:2000; then
  want='tunnel --no-autoupdate --metrics 127.0.0.1:20241 run'
  [ "$(cat /out/cloudflared.args)" = "$want" ] && ok "metrics stay on loopback with cf_metrics set" || fail "cf-metrics-env: cloudflared's arguments are not '$want'"
  kill -TERM "$ep"
  finish 10
fi

# --- a failed restore stops the start: no children ---
touch /ctl/restore-fails
start TUNNEL_TOKEN=$TOKEN
finish 10
[ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "a failed restore exits non-zero ($rc)" || fail "restore-fails: want a non-zero exit, got $rc (timed out: $timed)"
if [ -e /out/serve.pid ] || [ -e /out/cloudflared.pid ]; then fail "restore-fails: a child started after a failed restore"; fi
noleak restore-fails

# --- the overlay forwarder, under busybox ash (a fake forwarder: the real binary is probed by
# hosted_forward_probe.sh) ---
# The stub is a shell script, and ash adds PWD and SHLVL to what it execs (as the cloudflared check
# above allows too). `fwd --control FILE` records the environment the stub sees when started with
# exactly PATH and HOME, and the forwarder may have those names and no others.
cat >/fakebin/fwd <<'EOF'
#!/bin/sh
[ "$1" != --control ] || { env >"$2"; exit 0; }
echo "$*" >/out/fwd.args
env >/out/fwd.env
echo $$ >/out/fwd.pid
exec sleep 600
EOF
chmod +x /fakebin/fwd
if running fwd-unset TUNNEL_TOKEN=$TOKEN FORWARD_BIN=/fakebin/fwd; then
  sleep 1
  [ ! -e /out/fwd.pid ] && ok "ash: no forwarder without YH_OVERLAY_FORWARD" || fail "fwd-unset: a forwarder started"
  kill -TERM "$ep"
  finish 10
fi
if running fwd-set TUNNEL_TOKEN=$TOKEN YH_GITHUB_CLIENT_SECRET=$GHSEC YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 YH_LISTEN_MCP=127.0.0.1:9100 FORWARD_BIN=/fakebin/fwd; then
  waitfor /out/fwd.pid || fail "fwd-set: the forwarder did not start"
  want='-t 60 TCP-LISTEN:8080,bind=0.0.0.0,fork,reuseaddr,max-children=64 TCP:127.0.0.1:9100'
  [ "$(cat /out/fwd.args)" = "$want" ] && ok "ash: the forwarder's argv" || fail "fwd-set: argv is '$(cat /out/fwd.args)'"
  environ "$(cat /out/fwd.pid)" >/out/fwd.env
  env -i PATH=/fakebin:/bin HOME=/data /fakebin/fwd --control /tmp/control.env
  sed 's/=.*//' /tmp/control.env | sort >/tmp/control.names
  sed 's/=.*//' /out/fwd.env | sort >/tmp/fwd.names
  extra=$(grep -v -x -F -f /tmp/control.names /tmp/fwd.names)
  [ -z "$extra" ] && ok "ash: the forwarder has no variable beyond PATH, HOME and the shell's own ($(echo $(cat /tmp/control.names)))" || fail "fwd-set: unexpected variables: $(echo $extra)"
  grep -q -x PATH /tmp/fwd.names && grep -q -x HOME /tmp/fwd.names || fail "fwd-set: the forwarder lacks PATH or HOME"
  fw=$(cat /out/fwd.pid)
  sv=$(cat /out/serve.pid)
  kill -9 "$fw"
  finish 20
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "ash: killing the forwarder exits non-zero ($rc)" || fail "fwd-kill: want a non-zero exit, got $rc"
  if alive "$sv"; then fail "fwd-kill: serve kept running"; fi
fi
if running fwd-kill-serve TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 FORWARD_BIN=/fakebin/fwd; then
  waitfor /out/fwd.pid || fail "fwd-kill-serve: the forwarder did not start"
  fw=$(cat /out/fwd.pid)
  kill -9 "$(cat /out/serve.pid)"
  finish 20
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "ash: killing serve exits non-zero ($rc)" || fail "fwd-kill-serve: want a non-zero exit, got $rc"
  if alive "$fw"; then fail "fwd-kill-serve: the forwarder kept running"; else ok "ash: killing serve stops the forwarder"; fi
fi
if running fwd-default-approve TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_MCP=127.0.0.1:9100 FORWARD_BIN=/fakebin/fwd; then
  waitfor /out/fwd.pid || fail "fwd-default-approve: the forwarder did not start"
  want='-t 60 TCP-LISTEN:8080,bind=0.0.0.0,fork,reuseaddr,max-children=64 TCP:127.0.0.1:9100'
  [ "$(cat /out/fwd.args)" = "$want" ] && ok "ash: the default approval port (8082) leaves 0.0.0.0:8080 to the forwarder" || fail "fwd-default-approve: argv is '$(cat /out/fwd.args)'"
  kill -TERM "$ep"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 0 ] && ok "ash: fwd-default-approve exits 0 after SIGTERM" || fail "fwd-default-approve: want exit 0 after SIGTERM, got $rc (timed out: $timed)"
fi
for v in 0.0.0.0:8081 0.0.0.0:8082 0.0.0.0:08081 0.0.0.0:08082 0.0.0.0:80x a:b:8080; do
  start TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=$v FORWARD_BIN=/fakebin/fwd
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "ash: YH_OVERLAY_FORWARD=$v exits 78" || fail "fwd-refused $v: want exit 78, got $rc"
  if [ -e /out/serve.pid ] || [ -e /out/cloudflared.pid ] || [ -e /out/fwd.pid ] || [ -e /out/litestream.pid ]; then fail "fwd-refused $v: a child started"; fi
done
for m in 127.0.0.1:9100,fork '127.0.0.1:9100!!TCP:x:1' 127.0.0.1 127.0.0.1:90x; do
  start TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 "YH_LISTEN_MCP=$m" FORWARD_BIN=/fakebin/fwd
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "ash: YH_LISTEN_MCP=$m exits 78" || fail "fwd-refused mcp $m: want exit 78, got $rc"
  if [ -e /out/serve.pid ] || [ -e /out/cloudflared.pid ] || [ -e /out/fwd.pid ] || [ -e /out/litestream.pid ]; then fail "fwd-refused mcp $m: a child started"; fi
done

# --- the data directory, under busybox ash: tightened to 0700 when this user owns it ---
# yhh-372. CI is the first run of these cases (the author had no docker). The container's user owns
# what it creates, so the other-owner case is skipped: it cannot make a directory of another uid
# without a second user, and the host test covers that case with a root-owned directory.
dmode() { ls -ld "$1" | cut -c1-10; }
mkdir /tmp/dm-loose && chmod 755 /tmp/dm-loose
if running dm-loose TUNNEL_TOKEN=$TOKEN ENTRYPOINT_DATA_DIR=/tmp/dm-loose; then
  [ "$(dmode /tmp/dm-loose)" = drwx------ ] && ok "ash: a 0755 data directory ends at 0700" || fail "dm-loose: the directory is $(dmode /tmp/dm-loose)"
  grep -q 'data directory tightened to 0700' /out/ep.out && ok "ash: the line says it tightened" || fail "dm-loose: no 'tightened' line"
  [ "$(sed -n 1p /out/litestream.args)" = 'restore -if-db-not-exists -if-replica-exists /tmp/dm-loose/bus.db' ] && ok "ash: restore uses the data directory's path" || fail "dm-loose: restore's argv is '$(sed -n 1p /out/litestream.args)'"
  kill -TERM "$ep"
  finish 10
fi
mkdir /tmp/dm-tight && chmod 700 /tmp/dm-tight
if running dm-tight TUNNEL_TOKEN=$TOKEN ENTRYPOINT_DATA_DIR=/tmp/dm-tight; then
  [ "$(dmode /tmp/dm-tight)" = drwx------ ] && ok "ash: a 0700 data directory stays 0700" || fail "dm-tight: the directory is $(dmode /tmp/dm-tight)"
  if grep -q 'data directory' /out/ep.out; then fail "dm-tight: something was printed"; else ok "ash: a 0700 data directory prints nothing"; fi
  kill -TERM "$ep"
  finish 10
fi
mkdir /tmp/dm-real && chmod 755 /tmp/dm-real
ln -s /tmp/dm-real /tmp/dm-link
if running dm-symlink TUNNEL_TOKEN=$TOKEN ENTRYPOINT_DATA_DIR=/tmp/dm-link; then
  [ "$(dmode /tmp/dm-real)" = drwxr-xr-x ] && ok "ash: a symlinked data directory is not followed" || fail "dm-symlink: the target is $(dmode /tmp/dm-real)"
  grep -q 'data directory is a symlink, left as is' /out/ep.out && ok "ash: the symlink line says nothing was changed" || fail "dm-symlink: no 'left as is' line"
  kill -TERM "$ep"
  finish 10
fi

# --- the database files, under busybox ash: an old loose bus.db ends 0600 ---
# mc-630. CI is the first run of this case (the author had no docker). serve refuses a database file
# with any group or other bit, or the owner's x bit (db.go checkFile), so a 0644 bus.db and a 0755
# bus.db-wal both end 0600, and a line says so for each.
fmode() { ls -l "$1" | cut -c1-10; }
mkdir /tmp/dm-db && chmod 700 /tmp/dm-db
: >/tmp/dm-db/bus.db && chmod 644 /tmp/dm-db/bus.db
: >/tmp/dm-db/bus.db-wal && chmod 755 /tmp/dm-db/bus.db-wal
if running dm-db TUNNEL_TOKEN=$TOKEN ENTRYPOINT_DATA_DIR=/tmp/dm-db; then
  [ "$(fmode /tmp/dm-db/bus.db)" = -rw------- ] && ok "ash: a 0644 bus.db ends 0600" || fail "dm-db: bus.db is $(fmode /tmp/dm-db/bus.db)"
  [ "$(fmode /tmp/dm-db/bus.db-wal)" = -rw------- ] && ok "ash: a 0755 bus.db-wal ends 0600" || fail "dm-db: bus.db-wal is $(fmode /tmp/dm-db/bus.db-wal)"
  grep -q 'database file bus.db tightened to 0600' /out/ep.out && ok "ash: the line says bus.db was tightened" || fail "dm-db: no 'tightened' line for bus.db"
  kill -TERM "$ep"
  finish 10
fi

# --- YH_TUNNEL=off, under busybox ash (first run in CI: the author had no docker) ---
# An empty YH_TUNNEL counts as unset (read as ${YH_TUNNEL:-}, like TUNNEL_TOKEN).
OFFFWD="YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 FORWARD_BIN=/fakebin/fwd"
OFFV="YH_TUNNEL=off $OFFFWD"
# shellcheck disable=SC2086
if start $OFFV && waitfor /out/serve.pid && waitfor /out/fwd.pid; then
  sleep 1
  [ ! -e /out/cloudflared.pid ] && [ ! -e /out/cloudflared.args ] && ok "ash off: cloudflared is never run" || fail "off: cloudflared was run"
  [ -s /out/serve.pid ] && [ -s /out/fwd.pid ] && ok "ash off: serve and the forwarder run" || fail "off: serve or the forwarder missing"
  sv=$(cat /out/serve.pid)
  fw=$(cat /out/fwd.pid)
  kill -TERM "$ep"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 0 ] && ok "ash off: SIGTERM exits 0" || fail "off: want exit 0 after SIGTERM, got $rc (timed out: $timed)"
  if alive "$sv" || alive "$fw"; then fail "off: a child outlived SIGTERM"; else ok "ash off: SIGTERM stops serve and the forwarder"; fi
fi
# kill serve, then kill the forwarder: each stops the other, non-zero
# shellcheck disable=SC2086
if start $OFFV && waitfor /out/serve.pid && waitfor /out/fwd.pid; then
  fw=$(cat /out/fwd.pid)
  kill -9 "$(cat /out/serve.pid)"
  finish 20
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "ash off: killing serve exits non-zero ($rc)" || fail "off-kill-serve: want a non-zero exit, got $rc"
  if alive "$fw"; then fail "off-kill-serve: the forwarder kept running"; else ok "ash off: killing serve stops the forwarder"; fi
fi
# shellcheck disable=SC2086
if start $OFFV && waitfor /out/serve.pid && waitfor /out/fwd.pid; then
  sv=$(cat /out/serve.pid)
  kill -9 "$(cat /out/fwd.pid)"
  finish 20
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "ash off: killing the forwarder exits non-zero ($rc)" || fail "off-kill-fwd: want a non-zero exit, got $rc"
  if alive "$sv"; then fail "off-kill-fwd: serve kept running"; else ok "ash off: killing the forwarder stops serve"; fi
fi
# refusals: exit 78, nothing started, the token value never printed
start YH_TUNNEL=off FORWARD_BIN=/fakebin/fwd
finish 10
[ "$timed" = 0 ] && [ "$rc" = 78 ] && grep -q YH_TUNNEL /out/ep.out && grep -q YH_OVERLAY_FORWARD /out/ep.out && ok "ash off: without YH_OVERLAY_FORWARD exits 78 naming both" || fail "off without forward: want exit 78 naming both, got $rc"
# shellcheck disable=SC2086
start YH_TUNNEL=off TUNNEL_TOKEN=$TOKEN $OFFV
finish 10
[ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "ash off: with TUNNEL_TOKEN exits 78" || fail "off with token: want exit 78, got $rc"
noleak off-with-token
for v in on Off ' off' 1; do
  # shellcheck disable=SC2086
  start "YH_TUNNEL=$v" TUNNEL_TOKEN=$TOKEN $OFFFWD
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 78 ] && grep -q 'only value' /out/ep.out && ok "ash: YH_TUNNEL='$v' exits 78, off is the only value" || fail "YH_TUNNEL='$v': want exit 78 and 'only value', got $rc"
  noleak "YH_TUNNEL=$v"
  if [ -e /out/serve.pid ] || [ -e /out/cloudflared.pid ] || [ -e /out/litestream.args ]; then fail "YH_TUNNEL='$v': something started"; fi
done
start YH_TUNNEL= FORWARD_BIN=/fakebin/fwd
finish 10
[ "$timed" = 0 ] && [ "$rc" = 78 ] && grep -q 'TUNNEL_TOKEN is required' /out/ep.out && ok "ash: an empty YH_TUNNEL is unset (token required)" || fail "empty YH_TUNNEL: want exit 78 with the token message, got $rc"
# no switch, no token: the existing refusal (also covered by token-missing above)
# /healthz answers through the forwarder: a fake server and a relay as the forwarder, both on busybox nc.
# The relay reads the listen port from the argv the entrypoint builds, and the target port from its last word.
cat >/fakebin/healthz-reply <<'EOF'
#!/bin/sh
read -r line
printf 'ok\n'
EOF
cat >/fakebin/relay-one <<'EOF'
#!/bin/sh
exec /bin/busybox nc 127.0.0.1 "$1"
EOF
cat >/fakebin/fwd-nc <<'EOF'
#!/bin/sh
echo $$ >/out/fwd.pid
lp=${3#TCP-LISTEN:}
lp=${lp%%,*}
tp=${4##*:}
exec /bin/busybox nc -ll -p "$lp" -e /fakebin/relay-one "$tp"
EOF
cat >/fakebin/serve-nc <<'EOF'
#!/bin/sh
echo $$ >/out/serve.pid
exec /bin/busybox nc -ll -p 9100 -e /fakebin/healthz-reply
EOF
chmod +x /fakebin/healthz-reply /fakebin/relay-one /fakebin/fwd-nc /fakebin/serve-nc
cp /app/yo-human-hosted /tmp/yo-human-hosted.keep
cp /fakebin/serve-nc /app/yo-human-hosted
start YH_TUNNEL=off YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 YH_LISTEN_MCP=127.0.0.1:9100 FORWARD_BIN=/fakebin/fwd-nc
if waitfor /out/serve.pid && waitfor /out/fwd.pid; then
  sleep 1
  got=$(echo 'GET /healthz' | /bin/busybox nc 127.0.0.1 8080 2>/dev/null)
  [ "$got" = ok ] && ok "ash off: /healthz answers through the forwarder" || fail "off-healthz: got '$got', want ok"
  [ ! -e /out/cloudflared.pid ] || fail "off-healthz: cloudflared was run"
  kill -TERM "$ep"
  finish 10
else
  fail "off-healthz: serve or the forwarder did not start"
  kill -9 "$ep" 2>/dev/null
  finish 10
fi
cp /tmp/yo-human-hosted.keep /app/yo-human-hosted

# --- the script never traces and never prints the environment ---
if grep -v '^ *#' "$EP" | grep -E -q -e 'set +[-+][a-zA-Z]*x' -e 'xtrace' -e 'printenv' -e 'export +-p' -e 'declare +-x'; then
  fail "the entrypoint can trace or print the environment"
else
  ok "no tracing, no environment dump"
fi

[ "$fails" = 0 ] || { echo "hosted_entrypoint_inner: $fails failure(s)"; exit 1; }
echo "hosted_entrypoint_inner: all cases pass"
