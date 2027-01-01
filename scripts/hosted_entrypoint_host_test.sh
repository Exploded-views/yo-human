#!/bin/sh
# hosted_entrypoint_host_test.sh: the entrypoint's overlay-forwarder tests, run on the host with no
# Docker. It runs deploy/example/entrypoint.sh under the host's /bin/sh, with stub litestream,
# cloudflared, server and forwarder scripts first on PATH, in a scratch directory made by mktemp
# (set TMPDIR to choose where). No network, no real secrets: the fake values are obviously fake.
#
# NOT busybox ash. The host's sh and its applets are not the image's, so this proves the
# entrypoint's logic (what starts, with which argv and environment, and what stops what), and not
# its behaviour under ash. CI covers ash: `make hosted-image-test` runs hosted_entrypoint_inner.sh
# in the pinned busybox image, and hosted_forward_probe.sh against the real forwarder.
# Exit: 0 all cases pass, 1 a case failed.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
EP=$root/deploy/example/entrypoint.sh
[ -f "$EP" ] || { echo "FAIL deploy/example/entrypoint.sh is missing"; exit 1; }
TOKEN=TUNNEL-TOKEN-FAKE
GHSEC=GITHUB-SECRET-FAKE
REPKEY=REPLICA-KEY-FAKE
fails=0
fail() { echo "FAIL $1"; fails=$((fails + 1)); }
# The usual umask, set on purpose: the restore-mode cases need files that a restore creates to start
# at 0644, as they do on a normal host, so a missing umask in the entrypoint shows.
umask 022
ok() { echo "ok   $1"; }

T=$(mktemp -d) || exit 1
mkdir -p "$T/bin" "$T/out" "$T/ctl" "$T/home" || exit 1
trap 'for f in "$T"/out/*.pid; do [ -f "$f" ] && kill -9 "$(cat "$f")" 2>/dev/null; done; rm -rf "$T"' EXIT
O=$T/out

# The stubs record what they were started with, then wait. A stub writes its own pid and execs
# sleep, so the pid in the file is the process that holds the environment under test.
cat >"$T/bin/cloudflared" <<EOF
#!/bin/sh
echo "\$*" >$O/cloudflared.args
echo \$\$ >$O/cloudflared.pid
exec sleep 600
EOF
cat >"$T/serve" <<EOF
#!/bin/sh
# The real rule, internal/hosted/db/db.go checkFile: an existing database file that group or others
# can access (os.Stat, so through a symlink) is refused, and serve exits. ENTRYPOINT_DATA_DIR is the
# entrypoint's own variable, which serve's environment inherits.
if [ -n "\${ENTRYPOINT_DATA_DIR:-}" ] && [ -e "\$ENTRYPOINT_DATA_DIR/bus.db" ]; then
  m=\$(ls -ldH "\$ENTRYPOINT_DATA_DIR/bus.db" | cut -c1-10)
  case \$m in
  ?[r-][w-]-------) ;; # perm &^ 0600 == 0: no x bit for the owner, nothing for group or other
  *)
    echo "db: database file is looser than 0600" >&2
    echo refused >$O/serve.refused
    exit 1
    ;;
  esac
fi
echo "\$*" >$O/serve.args
env >$O/serve.env
echo \$\$ >$O/serve.pid
exec sleep 600
EOF
cat >"$T/bin/litestream" <<EOF
#!/bin/sh
case "\$1" in
restore)
  # record the mode of the data directory (the restore path's parent) as restore sees it
  for last in "\$@"; do :; done
  ls -ld "\${last%/*}" 2>/dev/null | cut -c1-10 >$O/restore.mode
  # the umask the restore runs under
  umask >$O/restore.umask
  # LITESTREAM_STUB_CREATE=1: create the database the way the real restore does, as a plain file
  # under the inherited umask (so 0644 under 022); LITESTREAM_STUB_SIDE=1 adds -wal and -shm
  if [ "\${LITESTREAM_STUB_CREATE:-}" = 1 ]; then
    [ -e "\$last" ] || : >"\$last"
    if [ "\${LITESTREAM_STUB_SIDE:-}" = 1 ]; then
      : >"\$last-wal"
      : >"\$last-shm"
    fi
  fi
  exit 0 ;;
replicate)
  [ "\$2" = -exec ] || exit 64
  echo \$\$ >$O/litestream.pid
  # the entrypoint names /app/yo-human-hosted, which only exists in the image
  # exec: dash does not exec the last command of sh -c, so without it the child pid would be a wrapper, not serve
  sh -c "exec $T/serve \${3#/app/yo-human-hosted }" &
  c=\$!
  trap 'kill -TERM \$c; wait \$c; exit 0' TERM
  wait \$c
  exit \$?
  ;;
esac
exit 64
EOF
# The forwarder stub is a shell script, and a shell adds variables of its own (PWD, SHLVL, _) to what
# it execs, whatever it was given. `fwd --control FILE` records the environment such a stub sees when
# started with exactly PATH and HOME, so the secrets case can compare the forwarder's with it: the
# forwarder may have the names of that control and no others.
cat >"$T/bin/fwd" <<EOF
#!/bin/sh
[ "\$1" != --control ] || { env >"\$2"; exit 0; }
echo "\$*" >$O/fwd.args
env >$O/fwd.env
echo \$\$ >$O/fwd.pid
exec sleep 600
EOF
# The image calls applets as `/bin/busybox <applet>`; the host has none, so the stub logs the call
# and runs the host's own applet of that name.
cat >"$T/bin/busybox" <<EOF
#!/bin/sh
echo "\$*" >>$O/busybox.log
exec "\$@"
EOF
chmod +x "$T/bin/cloudflared" "$T/serve" "$T/bin/litestream" "$T/bin/fwd" "$T/bin/busybox"

# A process is alive unless it is gone or a zombie (an exited child not yet waited for).
alive() {
  kill -0 "$1" 2>/dev/null || return 1
  s=$(ps -o stat= -p "$1" 2>/dev/null) || return 1
  case $s in Z*) return 1 ;; esac
  return 0
}

# start [VAR=value ...]: the entrypoint in the background, with only the given variables on top of
# PATH, in a clean output directory.
start() {
  rm -f "$O"/*
  env -i PATH="$T/bin:/usr/bin:/bin" HOME="$T/home" "$@" /bin/sh "$EP" >"$O/ep.out" 2>&1 &
  ep=$!
}

# waitfor FILE: wait up to 10 s for a non-empty file.
waitfor() {
  i=0
  while [ ! -s "$1" ] && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i + 1)); done
  [ -s "$1" ]
}

# finish SECS: wait for the entrypoint to exit, killing it at the limit; sets rc and timed.
finish() {
  rm -f "$T/timedout"
  ( sleep "$1"; echo 1 >"$T/timedout"; kill -9 "$ep" 2>/dev/null ) &
  wd=$!
  wait "$ep"
  rc=$?
  kill "$wd" 2>/dev/null
  wait "$wd" 2>/dev/null
  if [ -f "$T/timedout" ]; then timed=1; else timed=0; fi
}

# running NAME [VAR=value ...]: start, and wait for cloudflared, serve and litestream to be up.
running() {
  case_name=$1
  shift
  start "$@"
  if ! waitfor "$O/cloudflared.pid" || ! waitfor "$O/serve.pid" || ! waitfor "$O/litestream.pid"; then
    fail "$case_name: the children did not start"
    return 1
  fi
}

# --- the data directory: tightened to 0700 when this user owns it, before the restore step ---
# dm NAME DIR [VAR=value ...]: start with the data directory at DIR and wait for the children
dm() {
  dm_name=$1
  dm_dir=$2
  shift 2
  running "$dm_name" TUNNEL_TOKEN=$TOKEN ENTRYPOINT_DATA_DIR="$dm_dir" ENTRYPOINT_BUSYBOX="$T/bin/busybox" "$@"
}
modeof() { ls -ldH "$1" | cut -c1-10; }
chmod_calls() {
  cc=$(grep -c '^chmod ' "$O/busybox.log" 2>/dev/null)
  echo "${cc:-0}"
}

mkdir "$T/d-loose" && chmod 755 "$T/d-loose"
if dm loose "$T/d-loose"; then
  [ "$(modeof "$T/d-loose")" = drwx------ ] && ok "loose: a 0755 directory ends at 0700" || fail "loose: the directory is $(modeof "$T/d-loose"), want drwx------"
  [ "$(cat "$O/restore.mode" 2>/dev/null)" = drwx------ ] && ok "loose: restore saw 0700 (tightened before the restore)" || fail "loose: restore saw '$(cat "$O/restore.mode" 2>/dev/null)', want drwx------"
  grep -q 'data directory tightened to 0700' "$O/ep.out" && ok "loose: the line says it tightened" || fail "loose: no 'tightened' line in the output"
  kill -TERM "$ep"
  finish 10
fi

# The stub's process shape: under the real `litestream replicate -exec`, serve is litestream's direct
# child. A stub that runs it through a forking `sh -c` (dash does not exec) puts a wrapper in between,
# so a TERM sent to the stub's child hits the wrapper and serve is orphaned on shutdown.
if running stub-shape TUNNEL_TOKEN=$TOKEN; then
  sp=$(ps -o ppid= -p "$(cat "$O/serve.pid")" 2>/dev/null | tr -d ' ')
  lp=$(cat "$O/litestream.pid" 2>/dev/null)
  [ -n "$sp" ] && [ "$sp" = "$lp" ] && ok "stub-shape: serve is litestream's direct child, as under the real litestream -exec" || fail "stub-shape: serve is litestream's direct child, as under the real litestream -exec: serve's parent is '$sp', litestream is '$lp'"
  kill -TERM "$ep"
  finish 10
fi

mkdir "$T/d-tight" && chmod 700 "$T/d-tight"
if dm tight "$T/d-tight"; then
  [ "$(modeof "$T/d-tight")" = drwx------ ] && ok "tight: a 0700 directory stays 0700" || fail "tight: the directory is $(modeof "$T/d-tight")"
  [ "$(cat "$O/restore.mode" 2>/dev/null)" = drwx------ ] && ok "tight: restore saw 0700" || fail "tight: restore saw '$(cat "$O/restore.mode" 2>/dev/null)'"
  if grep -q 'data directory' "$O/ep.out" || [ "$(chmod_calls)" != 0 ]; then fail "tight: something was said or chmod was called"; else ok "tight: silent, no chmod"; fi
  kill -TERM "$ep"
  finish 10
fi

# a directory owned by another uid: /usr is root's on the host (skipped when run as root, which owns it)
if [ "$(id -u)" = 0 ]; then
  echo "skip other-uid: run as root"
else
  before=$(modeof /usr)
  if dm other-uid /usr; then
    [ "$(chmod_calls)" = 0 ] && ok "other-uid: chmod is not called" || fail "other-uid: chmod was called on a directory owned by another uid"
    [ "$(modeof /usr)" = "$before" ] && ok "other-uid: the mode is unchanged" || fail "other-uid: /usr changed from $before to $(modeof /usr)"
    grep -q 'data directory owned by another user, left as is' "$O/ep.out" && ok "other-uid: the line says nothing was changed" || fail "other-uid: no 'left as is' line in the output"
    kill -TERM "$ep"
    finish 10
  fi
fi

# a symlink is not followed, even to a loose directory this user owns
mkdir "$T/d-real" && chmod 755 "$T/d-real"
: >"$T/d-real/bus.db" && chmod 644 "$T/d-real/bus.db"
ln -s "$T/d-real" "$T/d-link"
# the target holds a loose bus.db, which serve refuses, so the entrypoint ends: no dm, a plain start
start TUNNEL_TOKEN=$TOKEN ENTRYPOINT_DATA_DIR="$T/d-link" ENTRYPOINT_BUSYBOX="$T/bin/busybox"
finish 20
[ "$(modeof "$T/d-real")" = drwxr-xr-x ] && ok "symlink: the target stays 0755" || fail "symlink: the target is $(modeof "$T/d-real")"
[ "$(modeof "$T/d-real/bus.db")" = -rw-r--r-- ] && ok "symlink: a bus.db in the target stays 0644" || fail "symlink: the bus.db in the target is $(modeof "$T/d-real/bus.db")"
[ "$(chmod_calls)" = 0 ] && ok "symlink: chmod is not called" || fail "symlink: chmod was called through a symlink"
grep -q 'data directory is a symlink, left as is' "$O/ep.out" && ok "symlink: the line says nothing was changed" || fail "symlink: no 'left as is' line in the output"

# --- the database files: a restore creates them under the umask, and serve refuses anything looser
# than 0600 (db.go checkFile), so the restore runs under 077 and the entrypoint tightens what is there ---
# an empty data directory and a restore that creates bus.db: it ends 0600 and serve runs. With the
# umask 077 the file is already tight, so this case prints no line.
mkdir "$T/d-new" && chmod 700 "$T/d-new"
if dm restore-new "$T/d-new" LITESTREAM_STUB_CREATE=1; then
  [ "$(modeof "$T/d-new/bus.db")" = -rw------- ] && ok "restore-new: the restored bus.db ends 0600" || fail "restore-new: bus.db is $(modeof "$T/d-new/bus.db"), want -rw-------"
  [ -s "$O/serve.pid" ] && [ ! -e "$O/serve.refused" ] && ok "restore-new: serve starts" || fail "restore-new: serve refused the database file"
  case $(cat "$O/restore.umask" 2>/dev/null) in
  077 | 0077) ok "restore-new: the restore ran under umask 077" ;;
  *) fail "restore-new: the restore saw umask '$(cat "$O/restore.umask" 2>/dev/null)', want 077" ;;
  esac
  if grep -q 'database file' "$O/ep.out" || [ "$(chmod_calls)" != 0 ]; then fail "restore-new: a line was printed or chmod was called"; else ok "restore-new: silent, no chmod"; fi
  kill -TERM "$ep"
  finish 10
fi

# the restore also leaves -wal and -shm: all three end 0600 with no chmod
mkdir "$T/d-side" && chmod 700 "$T/d-side"
if dm restore-side "$T/d-side" LITESTREAM_STUB_CREATE=1 LITESTREAM_STUB_SIDE=1; then
  for f in bus.db bus.db-wal bus.db-shm; do
    [ "$(modeof "$T/d-side/$f")" = -rw------- ] && ok "restore-side: $f ends 0600" || fail "restore-side: $f is $(modeof "$T/d-side/$f"), want -rw-------"
  done
  [ -s "$O/serve.pid" ] && [ ! -e "$O/serve.refused" ] && ok "restore-side: serve starts" || fail "restore-side: serve refused the database file"
  if grep -q 'database file' "$O/ep.out" || [ "$(chmod_calls)" != 0 ]; then fail "restore-side: a line was printed or chmod was called"; else ok "restore-side: silent, no chmod"; fi
  kill -TERM "$ep"
  finish 10
fi

# serve refuses anything past 0600, the owner's x bit included: a 0755 and a 0700 bus.db end 0600
for xm in 755 700; do
  mkdir "$T/d-x$xm" && chmod 700 "$T/d-x$xm"
  : >"$T/d-x$xm/bus.db" && chmod $xm "$T/d-x$xm/bus.db"
  if dm "x-$xm" "$T/d-x$xm"; then
    [ "$(modeof "$T/d-x$xm/bus.db")" = -rw------- ] && ok "x-$xm: a $xm bus.db ends 0600" || fail "x-$xm: bus.db is $(modeof "$T/d-x$xm/bus.db"), want -rw-------"
    [ -s "$O/serve.pid" ] && [ ! -e "$O/serve.refused" ] && ok "x-$xm: serve starts" || fail "x-$xm: serve refused the database file"
    grep -q 'database file bus.db tightened to 0600' "$O/ep.out" && ok "x-$xm: the line says 0600, and it is true" || fail "x-$xm: no 'tightened to 0600' line"
    kill -TERM "$ep"
    finish 10
  fi
done

# an existing volume holds 0644 files from before (and a 0666 -wal): all three end 0600, one line each
mkdir "$T/d-old" && chmod 700 "$T/d-old"
for f in bus.db bus.db-wal bus.db-shm; do : >"$T/d-old/$f" && chmod 644 "$T/d-old/$f"; done
chmod 666 "$T/d-old/bus.db-wal"
if dm old-files "$T/d-old"; then
  for f in bus.db bus.db-wal bus.db-shm; do
    [ "$(modeof "$T/d-old/$f")" = -rw------- ] && ok "old-files: $f ends 0600" || fail "old-files: $f is $(modeof "$T/d-old/$f"), want -rw-------"
    grep -q "database file $f tightened to 0600" "$O/ep.out" && ok "old-files: the line for $f" || fail "old-files: no 'tightened' line for $f"
  done
  [ -s "$O/serve.pid" ] && [ ! -e "$O/serve.refused" ] && ok "old-files: serve starts" || fail "old-files: serve refused the database file"
  [ "$(chmod_calls)" = 3 ] && ok "old-files: three chmod calls" || fail "old-files: $(chmod_calls) chmod calls, want 3"
  kill -TERM "$ep"
  finish 10
fi

# an existing 0600 bus.db: silent, no chmod
mkdir "$T/d-ok" && chmod 700 "$T/d-ok"
: >"$T/d-ok/bus.db" && chmod 600 "$T/d-ok/bus.db"
if dm tight-file "$T/d-ok"; then
  [ "$(modeof "$T/d-ok/bus.db")" = -rw------- ] && ok "tight-file: a 0600 bus.db stays 0600" || fail "tight-file: bus.db is $(modeof "$T/d-ok/bus.db")"
  if grep -q 'database file' "$O/ep.out" || [ "$(chmod_calls)" != 0 ]; then fail "tight-file: something was said or chmod was called"; else ok "tight-file: silent, no chmod"; fi
  kill -TERM "$ep"
  finish 10
fi

# bus.db is a symlink to a loose file: not followed, no chmod (serve then refuses the target, and exits)
mkdir "$T/d-dbl" && chmod 700 "$T/d-dbl"
: >"$T/dbl-real.db" && chmod 644 "$T/dbl-real.db"
ln -s "$T/dbl-real.db" "$T/d-dbl/bus.db"
start TUNNEL_TOKEN=$TOKEN ENTRYPOINT_DATA_DIR="$T/d-dbl" ENTRYPOINT_BUSYBOX="$T/bin/busybox"
finish 20
[ -e "$O/restore.umask" ] || fail "symlink-file: the restore did not run"
[ "$(modeof "$T/dbl-real.db")" = -rw-r--r-- ] && ok "symlink-file: the target stays 0644" || fail "symlink-file: the target is $(modeof "$T/dbl-real.db")"
[ "$(chmod_calls)" = 0 ] && ok "symlink-file: chmod is not called" || fail "symlink-file: chmod was called through a symlink"
if grep -q 'tightened' "$O/ep.out"; then fail "symlink-file: a 'tightened' line for a symlink"; else ok "symlink-file: no 'tightened' line"; fi

# a file owned by another uid is left as is: not testable here, since a file owned by another uid
# in a directory this user owns cannot be made without root, so the -O check has no host case
echo "skip other-uid file: no way to make a file owned by another uid without root"

# YH_HOST_TEST_ONLY=datamode: stop here (for a quick run of these cases)
if [ "${YH_HOST_TEST_ONLY:-}" = datamode ]; then
  [ "$fails" = 0 ] || { echo "hosted_entrypoint_host_test: $fails failure(s)"; exit 1; }
  echo "hosted_entrypoint_host_test: data directory cases pass"
  exit 0
fi

WANT_ARGS='-t 60 TCP-LISTEN:8080,bind=0.0.0.0,fork,reuseaddr,max-children=64 TCP:127.0.0.1:9100'
FWD="FORWARD_BIN=$T/bin/fwd"

# --- unset: no forwarder starts, and the rest runs as before ---
if running unset TUNNEL_TOKEN=$TOKEN YH_LISTEN_MCP=127.0.0.1:9100 "$FWD"; then
  sleep 1
  [ ! -e "$O/fwd.pid" ] && [ ! -e "$O/fwd.args" ] && ok "unset: no forwarder starts" || fail "unset: a forwarder started"
  kill -TERM "$ep"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 0 ] && ok "unset: SIGTERM exits 0" || fail "unset: want exit 0 after SIGTERM, got $rc (timed out: $timed)"
fi

# --- set: the forwarder starts with the right listen and the target from YH_LISTEN_MCP ---
if running set TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 YH_LISTEN_MCP=127.0.0.1:9100 "$FWD"; then
  waitfor "$O/fwd.pid" || fail "set: the forwarder did not start"
  [ "$(cat "$O/fwd.args")" = "$WANT_ARGS" ] && ok "set: the forwarder's argv" || fail "set: the forwarder's argv is '$(cat "$O/fwd.args")', want '$WANT_ARGS'"
  kill -TERM "$ep"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 0 ] && ok "set: SIGTERM exits 0" || fail "set: want exit 0 after SIGTERM, got $rc (timed out: $timed)"
  if alive "$(cat "$O/fwd.pid")"; then fail "set: the forwarder outlived SIGTERM"; else ok "set: SIGTERM stops the forwarder"; fi
fi

# --- set, YH_LISTEN_APPROVE unset: the default (127.0.0.1:8082) does not collide with 0.0.0.0:8080 ---
if running default-approve TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_MCP=127.0.0.1:9100 "$FWD"; then
  waitfor "$O/fwd.pid" || fail "default-approve: the forwarder did not start"
  [ "$(cat "$O/fwd.args")" = "$WANT_ARGS" ] && ok "default-approve: 0.0.0.0:8080 is accepted with the approval listener unset" || fail "default-approve: the forwarder's argv is '$(cat "$O/fwd.args")', want '$WANT_ARGS'"
  kill -TERM "$ep"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 0 ] && ok "default-approve: SIGTERM exits 0" || fail "default-approve: want exit 0 after SIGTERM, got $rc (timed out: $timed)"
fi

# --- set, YH_LISTEN_MCP unset: the target is serve's default listener ---
if running default-target TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 "$FWD"; then
  waitfor "$O/fwd.pid" || fail "default-target: the forwarder did not start"
  want='-t 60 TCP-LISTEN:8080,bind=0.0.0.0,fork,reuseaddr,max-children=64 TCP:127.0.0.1:8081'
  [ "$(cat "$O/fwd.args")" = "$want" ] && ok "default-target: serve's default listener" || fail "default-target: argv is '$(cat "$O/fwd.args")', want '$want'"
  kill -TERM "$ep"
  finish 10
fi

# --- killing the forwarder stops serve and cloudflared, and exits non-zero ---
if running kill-fwd TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 "$FWD"; then
  waitfor "$O/fwd.pid" || fail "kill-fwd: the forwarder did not start"
  sv=$(cat "$O/serve.pid")
  cf=$(cat "$O/cloudflared.pid")
  ls=$(cat "$O/litestream.pid")
  kill -9 "$(cat "$O/fwd.pid")"
  finish 20
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "killing the forwarder exits non-zero ($rc)" || fail "kill-fwd: want a non-zero exit, got $rc (timed out: $timed)"
  if alive "$sv" || alive "$ls" || alive "$cf"; then fail "kill-fwd: serve, litestream or cloudflared kept running"; else ok "killing the forwarder stops serve and cloudflared"; fi
fi

# --- killing serve stops the forwarder, and exits non-zero ---
if running kill-serve TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 "$FWD"; then
  waitfor "$O/fwd.pid" || fail "kill-serve: the forwarder did not start"
  fw=$(cat "$O/fwd.pid")
  kill -9 "$(cat "$O/serve.pid")"
  finish 20
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "killing serve exits non-zero ($rc)" || fail "kill-serve: want a non-zero exit, got $rc (timed out: $timed)"
  if alive "$fw"; then fail "kill-serve: the forwarder kept running"; else ok "killing serve stops the forwarder"; fi
fi

# --- the forwarder's environment holds no app secret and no tunnel token ---
if running secrets TUNNEL_TOKEN=$TOKEN YH_GITHUB_CLIENT_SECRET=$GHSEC LITESTREAM_SECRET_ACCESS_KEY=$REPKEY \
  YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 YH_LISTEN_MCP=127.0.0.1:9100 "$FWD"; then
  waitfor "$O/fwd.env" || fail "secrets: the forwarder did not start"
  if [ ! -s "$O/fwd.env" ]; then
    fail "secrets: no forwarder environment to check"
  elif grep -q -e "$TOKEN" -e "$GHSEC" -e "$REPKEY" -e '^YH_' -e '^TUNNEL' -e '^LITESTREAM_' -e '^FORWARD_BIN' "$O/fwd.env"; then
    fail "secrets: the forwarder's environment holds a secret or an app variable"
  else
    ok "secrets: the forwarder's environment lacks the secrets"
  fi
  # the control: the stub started with exactly PATH and HOME; its names are the most the forwarder may have
  env -i PATH="$T/bin:/usr/bin:/bin" HOME="$T/home" "$T/bin/fwd" --control "$T/control.env"
  sed 's/=.*//' "$T/control.env" | sort >"$T/control.names"
  sed 's/=.*//' "$O/fwd.env" | sort >"$T/fwd.names"
  grep -q -x PATH "$T/control.names" && grep -q -x HOME "$T/control.names" || fail "secrets: the control lost PATH or HOME"
  extra=$(grep -v -x -F -f "$T/control.names" "$T/fwd.names")
  [ -z "$extra" ] && ok "secrets: the forwarder has no variable beyond PATH, HOME and the shell's own" || fail "secrets: the forwarder has unexpected variables: $(echo $extra)"
  grep -q -x PATH "$T/fwd.names" && grep -q -x HOME "$T/fwd.names" || fail "secrets: the forwarder lacks PATH or HOME"
  grep -q "^YH_GITHUB_CLIENT_SECRET=$GHSEC\$" "$O/serve.env" && ok "secrets: serve keeps the app's secrets" || fail "secrets: serve lost YH_GITHUB_CLIENT_SECRET"
  if grep -q -e "$TOKEN" -e "$GHSEC" "$O/fwd.args" "$O/ep.out"; then fail "secrets: a secret is on the forwarder's command line or in the output"; fi
  kill -TERM "$ep"
  finish 10
fi

# --- refused settings: exit 78, nothing started ---
refused() {
  # refused NAME VALUE [VAR=value ...]
  rn=$1
  rv=$2
  shift 2
  start TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD="$rv" "$FWD" "$@"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "refused: $rn exits 78" || fail "refused: $rn: want exit 78, got $rc (timed out: $timed)"
  if [ -e "$O/serve.pid" ] || [ -e "$O/cloudflared.pid" ] || [ -e "$O/fwd.pid" ] || [ -e "$O/litestream.pid" ]; then fail "refused: $rn: a child started"; fi
  if grep -q "$TOKEN" "$O/ep.out"; then fail "refused: $rn: the token is in the output"; fi
}
# approval_named NAME: the last refusal's message names both settings
approval_named() {
  grep -q YH_OVERLAY_FORWARD "$O/ep.out" && grep -q YH_LISTEN_APPROVE "$O/ep.out" && ok "refused: $1 names both settings" || fail "refused: $1: the message does not name YH_OVERLAY_FORWARD and YH_LISTEN_APPROVE"
}
refused "the MCP port (8081)" 0.0.0.0:8081
refused "the MCP port, another host" 10.0.0.5:8081
refused "the port of YH_LISTEN_MCP" 0.0.0.0:9100 YH_LISTEN_MCP=127.0.0.1:9100
# the approval listener's port (YH_LISTEN_APPROVE, default 127.0.0.1:8082) is taken: both settings are named
refused "the default approval port (8082)" 0.0.0.0:8082
approval_named "the default approval port"
refused "the approval port, set" 0.0.0.0:9000 YH_LISTEN_APPROVE=127.0.0.1:9000
approval_named "the approval port, set"
refused "no host" 8080
refused "an empty host" :8080
refused "an empty port" 0.0.0.0:
refused "a non-numeric port" 0.0.0.0:80x
refused "port 0" 0.0.0.0:0
refused "a port over 65535" 0.0.0.0:70000
refused "two colons" a:b:8080
refused "a space" '0.0.0.0 :8080'
# a leading zero is a different string for the same port, so it would slip past the port comparisons
refused "the MCP port with a leading zero" 0.0.0.0:08081
refused "the approval port with a leading zero" 0.0.0.0:08082
# YH_LISTEN_MCP reaches socat's address: it is checked before it does
refused "a comma in YH_LISTEN_MCP" 0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 YH_LISTEN_MCP=127.0.0.1:9100,fork
refused "'!!' in YH_LISTEN_MCP" 0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 'YH_LISTEN_MCP=127.0.0.1:9100!!TCP:x:1'
refused "no port in YH_LISTEN_MCP" 0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 YH_LISTEN_MCP=127.0.0.1
refused "a non-numeric port in YH_LISTEN_MCP" 0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 YH_LISTEN_MCP=127.0.0.1:90x
# a forwarder binary that is not there
start TUNNEL_TOKEN=$TOKEN YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082 FORWARD_BIN="$T/bin/none"
finish 10
[ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "refused: a missing forwarder binary exits 78" || fail "refused: missing binary: want exit 78, got $rc (timed out: $timed)"

# --- YH_TUNNEL=off: no tunnel, the forwarder is the way in (needs YH_OVERLAY_FORWARD) ---
# An empty YH_TUNNEL counts as unset (the script reads it as ${YH_TUNNEL:-}, as it reads TUNNEL_TOKEN).
OFF_FWD="YH_OVERLAY_FORWARD=0.0.0.0:8080 YH_LISTEN_APPROVE=:8082"
# running_off NAME [VAR=value ...]: start with the tunnel off and the forwarder on; wait for serve, litestream and the forwarder
running_off() {
  ro_name=$1
  shift
  # shellcheck disable=SC2086
  start YH_TUNNEL=off $OFF_FWD "$FWD" "$@"
  if ! waitfor "$O/serve.pid" || ! waitfor "$O/litestream.pid" || ! waitfor "$O/fwd.pid"; then
    fail "$ro_name: serve, litestream or the forwarder did not start"
    return 1
  fi
}
# nochild NAME: no child process was started
nochild() {
  if [ -e "$O/serve.pid" ] || [ -e "$O/cloudflared.pid" ] || [ -e "$O/fwd.pid" ] || [ -e "$O/litestream.pid" ]; then fail "$1: a child started"; fi
}

if running_off off-start; then
  sleep 1
  [ ! -e "$O/cloudflared.pid" ] && [ ! -e "$O/cloudflared.args" ] && ok "off: cloudflared is never run" || fail "off: cloudflared was run"
  [ "$(cat "$O/fwd.args")" = '-t 60 TCP-LISTEN:8080,bind=0.0.0.0,fork,reuseaddr,max-children=64 TCP:127.0.0.1:8081' ] && ok "off: the forwarder runs with its argv" || fail "off: the forwarder's argv is '$(cat "$O/fwd.args")'"
  [ -s "$O/serve.pid" ] && ok "off: serve runs under Litestream" || fail "off: serve did not run"
  [ -e "$O/restore.mode" ] && ok "off: restore ran" || fail "off: restore did not run"
  fw=$(cat "$O/fwd.pid")
  kill -TERM "$ep"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 0 ] && ok "off: SIGTERM exits 0" || fail "off: want exit 0 after SIGTERM, got $rc (timed out: $timed)"
  if alive "$fw" || alive "$(cat "$O/serve.pid")"; then fail "off: a child outlived SIGTERM"; else ok "off: SIGTERM stops serve and the forwarder"; fi
fi

if running_off off-kill-serve; then
  fw=$(cat "$O/fwd.pid")
  kill -9 "$(cat "$O/serve.pid")"
  finish 20
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "off: killing serve exits non-zero ($rc)" || fail "off-kill-serve: want a non-zero exit, got $rc (timed out: $timed)"
  if alive "$fw"; then fail "off-kill-serve: the forwarder kept running"; else ok "off: killing serve stops the forwarder"; fi
fi

if running_off off-kill-fwd; then
  sv=$(cat "$O/serve.pid")
  ls=$(cat "$O/litestream.pid")
  kill -9 "$(cat "$O/fwd.pid")"
  finish 20
  [ "$timed" = 0 ] && [ "$rc" != 0 ] && ok "off: killing the forwarder exits non-zero ($rc)" || fail "off-kill-fwd: want a non-zero exit, got $rc (timed out: $timed)"
  if alive "$sv" || alive "$ls"; then fail "off-kill-fwd: serve or litestream kept running"; else ok "off: killing the forwarder stops serve"; fi
fi

# no switch and no token: the existing refusal, unchanged
start "$FWD"
finish 10
[ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "no switch, no token: exits 78" || fail "no switch, no token: want exit 78, got $rc (timed out: $timed)"
grep -q 'TUNNEL_TOKEN is required' "$O/ep.out" && ok "no switch, no token: the existing message" || fail "no switch, no token: the message changed"
nochild "no switch, no token"

# off without the forwarder: exit 78, both variables named
start YH_TUNNEL=off "$FWD"
finish 10
[ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "off without YH_OVERLAY_FORWARD: exits 78" || fail "off without forward: want exit 78, got $rc (timed out: $timed)"
grep -q YH_TUNNEL "$O/ep.out" && grep -q YH_OVERLAY_FORWARD "$O/ep.out" && ok "off without YH_OVERLAY_FORWARD: names both variables" || fail "off without forward: the message does not name both variables"
nochild "off without forward"

# off with a token set: ambiguous, exit 78, the value never printed
# shellcheck disable=SC2086
start YH_TUNNEL=off TUNNEL_TOKEN=$TOKEN $OFF_FWD "$FWD"
finish 10
[ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "off with TUNNEL_TOKEN: exits 78" || fail "off with token: want exit 78, got $rc (timed out: $timed)"
grep -q YH_TUNNEL "$O/ep.out" && grep -q TUNNEL_TOKEN "$O/ep.out" && ok "off with TUNNEL_TOKEN: names both variables" || fail "off with token: the message does not name both variables"
if grep -q "$TOKEN" "$O/ep.out"; then fail "off with token: the token value is in the output"; else ok "off with TUNNEL_TOKEN: the value is not printed"; fi
nochild "off with token"

# any value but off: exit 78, and the message says off is the only value
for v in on Off OFF ' off' 'off ' 1 true; do
  # shellcheck disable=SC2086
  start "YH_TUNNEL=$v" TUNNEL_TOKEN=$TOKEN $OFF_FWD "$FWD"
  finish 10
  [ "$timed" = 0 ] && [ "$rc" = 78 ] && ok "YH_TUNNEL='$v' exits 78" || fail "YH_TUNNEL='$v': want exit 78, got $rc (timed out: $timed)"
  grep -q 'only value' "$O/ep.out" && grep -q YH_TUNNEL "$O/ep.out" || fail "YH_TUNNEL='$v': the message does not say off is the only value"
  if grep -q "$TOKEN" "$O/ep.out"; then fail "YH_TUNNEL='$v': the token value is in the output"; fi
  nochild "YH_TUNNEL='$v'"
done

# an empty YH_TUNNEL is unset: the token is required, and with it the tunnel starts
start YH_TUNNEL= "$FWD"
finish 10
[ "$timed" = 0 ] && [ "$rc" = 78 ] && grep -q 'TUNNEL_TOKEN is required' "$O/ep.out" && ok "empty YH_TUNNEL is unset: no token exits 78 with the token message" || fail "empty YH_TUNNEL, no token: want exit 78 and the token message, got $rc"
if running empty-tunnel YH_TUNNEL= TUNNEL_TOKEN=$TOKEN; then
  [ -s "$O/cloudflared.pid" ] && ok "empty YH_TUNNEL is unset: cloudflared starts" || fail "empty YH_TUNNEL: cloudflared did not start"
  kill -TERM "$ep"
  finish 10
fi

[ "$fails" = 0 ] || { echo "hosted_entrypoint_host_test: $fails failure(s)"; exit 1; }
echo "hosted_entrypoint_host_test: all cases pass"
