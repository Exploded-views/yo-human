#!/bin/sh
# The image's entrypoint: restore the database if it is missing, then supervise two children, the
# tunnel connector (cloudflared) and Litestream, which runs the server, and a third, the overlay
# forwarder, only when YH_OVERLAY_FORWARD is set. YH_TUNNEL=off drops the tunnel connector (it needs
# YH_OVERLAY_FORWARD, and no TUNNEL_TOKEN), leaving the server and the forwarder. When any exits, the
# others are stopped and this script exits non-zero.
#
# Each process gets its own environment: the tunnel token is not in the server's or Litestream's
# restore environment, and cloudflared gets neither the app's secrets nor the replica's keys.
# Nothing here separates them by uid: the three processes run as one user, so a compromised server
# could still read /proc/<pid>/environ of its siblings (a follow-up, which needs a root start).
# The names of secrets are never printed here, and neither are their values or the environment.
# POSIX sh and busybox applets only (env, sed, sleep, and ls and chmod through /bin/busybox): this
# runs in a distroless image with busybox.

# cloudflared binds its metrics server to every interface by default; pin it to loopback. The
# address lives in a lowercase name that no tool reads: cloudflared reads TUNNEL_METRICS itself, and
# an inherited one must not reach it (see keep_env).
cf_metrics=127.0.0.1:20241

# The tunnel is on unless YH_TUNNEL=off (an empty value counts as unset). Off is for a platform whose
# own network is the way in: it needs the overlay forwarder (YH_OVERLAY_FORWARD), and it refuses a
# TUNNEL_TOKEN beside it, which would be an ambiguous config. Any other value is refused. Only the
# names are printed, never a value.
case ${YH_TUNNEL:-} in
"") tunnel=on ;;
off) tunnel=off ;;
*)
  echo "YH_TUNNEL: the only value is off (leave it unset to keep the tunnel)" >&2
  exit 78
  ;;
esac
if [ "$tunnel" = off ]; then
  if [ -z "${YH_OVERLAY_FORWARD:-}" ]; then
    echo "YH_TUNNEL=off requires YH_OVERLAY_FORWARD (the forwarder is the only way in without the tunnel)" >&2
    exit 78
  fi
  if [ -n "${TUNNEL_TOKEN:-}" ]; then
    echo "YH_TUNNEL=off and TUNNEL_TOKEN are both set: unset one (ambiguous config)" >&2
    exit 78
  fi
elif [ -z "${TUNNEL_TOKEN:-}" ]; then
  echo "TUNNEL_TOKEN is required" >&2
  exit 78
fi

# The overlay forwarder is off unless YH_OVERLAY_FORWARD (host:port) is set: a TCP forwarder from that
# address to serve's loopback MCP listener (YH_LISTEN_MCP, which serve itself requires to be loopback),
# for a platform that reaches the container only over an overlay network. The binary is one variable
# and its argv is built in forward_argv alone, so swapping the forwarder is one Dockerfile stage and
# that function. -t 60 keeps the reply path open for 60 s after a client half-closes, so a 25 s
# long-poll still gets its answer. Lowercase names: no tool reads them (see keep_env).
FORWARD_BIN=${FORWARD_BIN:-/usr/local/bin/socat}
fwd=${YH_OVERLAY_FORWARD:-}
fwd_target=${YH_LISTEN_MCP:-127.0.0.1:8081}

# forward_argv: set fwd_a1 to fwd_a4, the forwarder's arguments. max-children bounds the forks, so a
# flood of connections cannot exhaust the container.
forward_argv() {
  fwd_a1=-t
  fwd_a2=60
  fwd_a3="TCP-LISTEN:${fwd##*:},bind=${fwd%:*},fork,reuseaddr,max-children=64"
  fwd_a4="TCP:$fwd_target"
}

# host_port_ok VALUE: succeeds if VALUE is host:port, with host characters A-Za-z0-9.- only (so no
# comma or "!", which socat reads as address options and chain separators) and a plain number from 1
# to 65535 without a leading zero (so it compares equal, as a string, to the port it is the same as).
host_port_ok() {
  case $1 in *:*) ;; *) return 1 ;; esac
  hp_host=${1%:*}
  hp_port=${1##*:}
  case $hp_host in "" | *[!A-Za-z0-9.-]*) return 1 ;; esac
  case $hp_port in "" | 0* | *[!0-9]*) return 1 ;; esac
  [ "${#hp_port}" -le 5 ] || return 1
  [ "$hp_port" -le 65535 ] || return 1
  return 0
}

if [ -n "$fwd" ]; then
  if ! host_port_ok "$fwd"; then
    echo "YH_OVERLAY_FORWARD must be host:port, with a port from 1 to 65535 and no leading zero" >&2
    exit 78
  fi
  if ! host_port_ok "$fwd_target"; then
    echo "YH_LISTEN_MCP must be host:port, with a port from 1 to 65535 and no leading zero, when YH_OVERLAY_FORWARD is set" >&2
    exit 78
  fi
  fwd_port=${fwd##*:}
  if [ "$fwd_port" = "${fwd_target##*:}" ]; then
    echo "YH_OVERLAY_FORWARD must not use the MCP listener's port" >&2
    exit 78
  fi
  # serve's approval listener is YH_LISTEN_APPROVE, default 127.0.0.1:8082 (the port after the last colon)
  fwd_approve=${YH_LISTEN_APPROVE:-127.0.0.1:8082}
  if [ "$fwd_port" = "${fwd_approve##*:}" ]; then
    echo "YH_OVERLAY_FORWARD must not use the port of YH_LISTEN_APPROVE (default 127.0.0.1:8082); set YH_LISTEN_APPROVE to another port" >&2
    exit 78
  fi
  if [ ! -x "$FORWARD_BIN" ]; then
    echo "the forwarder binary is missing" >&2
    exit 78
  fi
fi

# keep_env PATTERN...: in this shell, unset every variable whose name matches none of the patterns.
# Callers run it in a subshell.
keep_env() {
  for name in $(env | sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p'); do
    keep=0
    for pat in "$@"; do
      case $name in
      $pat) keep=1 ;;
      esac
    done
    [ "$keep" = 1 ] || unset "$name" 2>/dev/null
  done
}

# serve refuses a data directory looser than 0700, and the image's /data and a mounted volume's root
# are usually 0755. So before anything starts, take group and other access off the directory when
# this user owns it. It only ever tightens (go-rwx adds no bit), never touches a directory owned by
# another uid (serve's own refusal then reports it) and never follows a symlink. A failed chmod does
# not stop the start: serve's check decides. The path and the busybox are variables for the tests.
# ENTRYPOINT_DATA_DIR must match the database path serve and Litestream use (YH_DB_PATH and
# litestream.yml, both /data/bus.db): an operator who changes it changes all three.
data_dir=${ENTRYPOINT_DATA_DIR:-/data}
bb=${ENTRYPOINT_BUSYBOX:-/bin/busybox}
if [ -L "$data_dir" ]; then
  echo "data directory is a symlink, left as is"
elif [ -d "$data_dir" ]; then
  if [ ! -O "$data_dir" ]; then
    echo "data directory owned by another user, left as is"
  else
    # the mode string's group and other triplets (characters 5 to 10) are all dashes when it is tight
    dm_mode=$("$bb" ls -ld "$data_dir" 2>/dev/null)
    dm_mode=${dm_mode%% *}
    case $dm_mode in
    ????------*) ;;
    *)
      if "$bb" chmod go-rwx "$data_dir" 2>/dev/null; then
        echo "data directory tightened to 0700"
      else
        echo "data directory could not be tightened, left as is"
      fi
      ;;
    esac
  fi
fi

# A replica that does not exist yet (the first start) or a database that does (a restart) is not an
# error; any other failure stops the start, so a server never opens an empty database over a
# replica it could not read. Restore gets what Litestream needs (its replica credentials), and not
# the tunnel token or the app's secrets. Litestream creates the database file under the process
# umask (022 gives 0644), and serve refuses a database file looser than 0600 (internal/hosted/db/
# db.go, checkFile), so the restore runs under umask 077.
(
  keep_env PATH HOME PWD SHLVL SSL_CERT_FILE 'LITESTREAM_*' 'AWS_*'
  umask 077
  exec litestream restore -if-db-not-exists -if-replica-exists "$data_dir/bus.db"
) || exit 1

# An existing volume may already hold a 0644 database file from before the umask above, so after the
# restore, take group and other access off bus.db and its -wal and -shm, each only if it exists.
# Same rules as the data directory: only a regular file this user owns, never through a symlink (nor
# under a symlinked data directory); it only ever tightens (u-x,go-rwx adds no bit); a failed chmod
# does not stop the start, serve's check decides. Serve refuses any bit but the owner's read and
# write (perm &^ 0600), so the owner's x bit counts too.
for db_name in bus.db bus.db-wal bus.db-shm; do
  db_file=$data_dir/$db_name
  [ ! -L "$data_dir" ] || continue
  [ ! -L "$db_file" ] || continue
  [ -f "$db_file" ] || continue
  [ -O "$db_file" ] || continue
  # the mode string's owner x and the group and other triplets (characters 4 to 10) are all dashes when it is tight
  db_mode=$("$bb" ls -l "$db_file" 2>/dev/null)
  db_mode=${db_mode%% *}
  case $db_mode in
  ???-------*) ;;
  *)
    if "$bb" chmod u-x,go-rwx "$db_file" 2>/dev/null; then
      echo "database file $db_name tightened to 0600"
    else
      echo "database file $db_name could not be tightened, left as is"
    fi
    ;;
  esac
done

# cloudflared's environment: the token and what the binary needs, nothing else.
run_cloudflared() {
  # the address is read before the filter, so an inherited cf_metrics cannot be unset out from under it
  set -- "$cf_metrics"
  keep_env PATH HOME PWD SHLVL SSL_CERT_FILE NO_AUTOUPDATE TUNNEL_TOKEN
  exec cloudflared tunnel --no-autoupdate --metrics "$1" run
}

# The forwarder's environment: exactly PATH and HOME. `env -i` builds it, not keep_env: a shell adds
# PWD and SHLVL to what it execs even after they are unset, and the forwarder must get nothing else.
run_forward() {
  forward_argv
  exec env -i PATH="$PATH" HOME="${HOME-}" "$FORWARD_BIN" "$fwd_a1" "$fwd_a2" "$fwd_a3" "$fwd_a4"
}

# The server's environment: everything but the tunnel token.
run_serve() {
  unset TUNNEL_TOKEN
  exec litestream replicate -exec "/app/yo-human-hosted serve"
}

# busybox ash has no dependable `wait -n`, so poll: a child that has exited but not been waited for
# is a zombie, and counts as gone.
alive() {
  if [ -r /proc/self/stat ]; then
    { read -r stat <"/proc/$1/stat"; } 2>/dev/null || return 1
    case $stat in *") Z "*) return 1 ;; esac
    return 0
  fi
  # No /proc (the host test, scripts/hosted_entrypoint_host_test.sh, on macOS): never the image.
  kill -0 "$1" 2>/dev/null || return 1
  stat=$(ps -o stat= -p "$1" 2>/dev/null) || return 1
  case $stat in Z*) return 1 ;; esac
  return 0
}

# wait_gone SECONDS PID...: wait until every PID is gone, then KILL what is left.
wait_gone() {
  n=$1
  shift
  while [ "$n" -gt 0 ]; do
    any=0
    for p in "$@"; do
      if alive "$p"; then any=1; fi
    done
    [ "$any" = 0 ] && return 0
    sleep 1
    n=$((n - 1))
  done
  for p in "$@"; do
    if alive "$p"; then kill -KILL "$p" 2>/dev/null; fi
  done
}

# The stop budget. fly.toml's kill_timeout is 15 s, after which the platform KILLs the machine.
# The server's own drain (Grace) is 10 s. Worst case, counted from the platform's SIGTERM: up to 1 s
# until the trap runs (after the current sleep), serve's 10 s drain, then up to 2 s more for
# Litestream's last sync: Litestream is KILLed 12 s after it was signalled. cloudflared has nothing
# in flight once the server is gone, so it gets 1 s. About 14 s in all, inside the 15 s with about a
# second of slack for forks and polling. When one child dies on its own (stop_children) both are
# signalled together and whatever still runs 13 s later is KILLed. Without a bound a wedged child
# (cloudflared's own grace is 30 s) would keep a half-dead machine up.
stop_children() {
  kill -TERM $cf_pid "$ls_pid" $fw_pid 2>/dev/null
  wait_gone 13 $cf_pid "$ls_pid" $fw_pid
  wait
}

# A stop from the platform: pass it on, let Litestream finish its last sync (up to 12 s, then KILL),
# then stop cloudflared (up to 1 s). Report how the server's stop went. A second signal during this
# is ignored: handled, it would restart the bounds above and run past the 15 s.
terminate() {
  trap '' TERM INT
  kill -TERM "$ls_pid" 2>/dev/null
  wait_gone 12 "$ls_pid"
  wait "$ls_pid"
  status=$?
  kill -TERM $cf_pid $fw_pid 2>/dev/null
  wait_gone 1 $cf_pid $fw_pid
  wait
  exit "$status"
}

# cf_pid, like fw_pid, stays empty when its child is off (YH_TUNNEL=off), and is left unquoted where
# it is listed.
cf_pid=
if [ "$tunnel" = on ]; then
  (run_cloudflared) &
  cf_pid=$!
fi
(run_serve) &
ls_pid=$!
# fw_pid stays empty when the forwarder is off, and is left unquoted where it is listed.
fw_pid=
if [ -n "$fwd" ]; then
  (run_forward) &
  fw_pid=$!
fi
# The trap is set after all forks: a TERM during the restore above ends the shell outright.
trap terminate TERM INT

while { [ -z "$cf_pid" ] || alive "$cf_pid"; } && alive "$ls_pid" && { [ -z "$fw_pid" ] || alive "$fw_pid"; }; do
  sleep 1
done
trap - TERM INT
# Whichever child is gone sets the status.
if ! alive "$ls_pid"; then
  wait "$ls_pid"
elif [ -n "$cf_pid" ] && ! alive "$cf_pid"; then
  wait "$cf_pid"
else
  wait "$fw_pid"
fi
status=$?
stop_children
# Whichever child ended, the container is no longer doing its job.
[ "$status" -ne 0 ] || status=1
exit "$status"
