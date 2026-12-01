#!/bin/sh
# hosted_route_check_test.sh: tests for scripts/hosted_route_check.sh with a stub curl on PATH. The
# stub maps each request (its --resolve target, whether -k is set, its Host header and its URL) to a
# curl exit code, an HTTP status and whether the 401 carries the resource metadata header, through a
# table the test writes. A request the table lacks makes the stub exit 99, which fails the check.
# Every case but the good ones breaks one rule and expects exit 1 and a FAIL line naming it.
# The live variant (a fake tunnel in front of a local serve, run against the plan's server
# mutants) is not in this file: the stub stands in for the network only.
# Exit: 0 all cases pass, 1 a case failed.
set -u
# The shell the check runs under: sh, or dash (make hosted-deploy-check runs this test once with
# each, because CI's /bin/sh is dash).
tsh=${YH_TEST_SH:-sh}
root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/hosted_route_check.sh
t=$(mktemp -d) || exit 1
trap 'rm -rf "$t"' EXIT
fails=0
mcp=mcp.example.com
app=approve.example.com
base=https://tunnel.example.com
ip1=192.0.2.1
ip2=192.0.2.2
ip6=2001:db8::1

fail() { echo "FAIL $1"; fails=$((fails + 1)); }

mkdir -p "$t/bin"
# Table rows: RESOLVE K HOST URL EXIT STATUS HEADER, with - for none; HEADER is 1 or 0.
cat >"$t/bin/curl" <<'EOF'
#!/bin/sh
res=- k=- host=- url= out=/dev/null hdr=
while [ $# -gt 0 ]; do
  case $1 in
  --resolve) res=$2; shift 2 ;;
  -k) k=k; shift ;;
  -H) host=${2#Host: }; shift 2 ;;
  -o) out=$2; shift 2 ;;
  -D) hdr=$2; shift 2 ;;
  -w|--connect-timeout|--max-time) shift 2 ;;
  -*) shift ;;
  *) url=$1; shift ;;
  esac
done
row=$(awk -v key="$res $k $host $url" '{ if ($1" "$2" "$3" "$4 == key) { print; exit } }' "$CURL_TABLE")
if [ -z "$row" ]; then echo "stub curl: no row for: $res $k $host $url" >>"$CURL_LOG"; exit 99; fi
set -- $row
printf '%s' "BODY-FAKE" >"$out"
if [ -n "$hdr" ]; then
  printf 'HTTP/2 %s\r\nset-cookie: HDR-FAKE\r\n' "$6" >"$hdr"
  if [ "$7" = 1 ]; then printf 'www-authenticate: Bearer resource_metadata="https://example.com/x"\r\n' >>"$hdr"; fi
fi
[ "$5" = 0 ] && printf '%s' "$6"
exit "$5"
EOF
chmod +x "$t/bin/curl"

# Defaults for each probe: "EXIT STATUS [HEADER]". A variable NAME_N overrides NAME for the Nth ip.
name_mcp="60 000"
name_wk="60 000"
unv_mcp="0 404"
unv_wk="0 404"
hostswap="0 404"
rev_approve="0 404"
rev_passkey="0 404"
pos_mcp="0 401 1"
pos_health="0 200"
reset() {
  name_mcp="60 000" name_wk="60 000" unv_mcp="0 404" unv_wk="0 404" hostswap="0 404"
  rev_approve="0 404" rev_passkey="0 404" pos_mcp="0 401 1" pos_health="0 200"
  for n in 1 2 3; do
    unset "name_mcp_$n" "name_wk_$n" "unv_mcp_$n" "unv_wk_$n" "hostswap_$n"
  done
}

# pick VAR N: the override for the Nth ip when set, else the default.
pick() {
  eval "v=\${$1_$2:-\$$1}"
  printf '%s' "$v"
}

# row RESOLVE K HOST URL VALUES: one table line; a missing header field is 0.
row() {
  rrs=$1 rk=$2 rh=$3 ru=$4
  shift 4
  set -- $*
  printf '%s %s %s %s %s %s %s\n' "$rrs" "$rk" "$rh" "$ru" "$1" "$2" "${3:-0}"
}

wk=/.well-known/oauth-protected-resource/mcp
# table IP...: the stub's table for those addresses (numbered from 1).
table() {
  n=0
  for ip in "$@"; do
    n=$((n + 1))
    case $ip in *:*) r="[$ip]" ;; *) r=$ip ;; esac
    row "$mcp:443:$r" - - "https://$mcp/mcp" "$(pick name_mcp $n)"
    row "$mcp:443:$r" - - "https://$mcp$wk" "$(pick name_wk $n)"
    row "$mcp:443:$r" k - "https://$mcp/mcp" "$(pick unv_mcp $n)"
    row "$mcp:443:$r" k - "https://$mcp$wk" "$(pick unv_wk $n)"
    row "$app:443:$r" - "$mcp" "https://$app/mcp" "$(pick hostswap $n)"
  done
  row - - - "$base/approve/x" "$rev_approve"
  row - - - "$base/passkey/enrol" "$rev_passkey"
  row - - - "$base/mcp" "$pos_mcp"
  row - - - "https://$app/healthz" "$pos_health"
}

# run NAME WANT_EXIT WANT_RULE ADDRS: write the table for ADDRS, run the check with one --ip each.
run() {
  name=$1 want=$2 rule=$3
  shift 3
  table "$@" >"$t/table"
  : >"$t/log"
  args=
  for ip in "$@"; do args="$args --ip $ip"; done
  # shellcheck disable=SC2086
  PATH="$t/bin:$PATH" CURL_TABLE="$t/table" CURL_LOG="$t/log" "$tsh" "$script" $args "$mcp" "$app" "$base" >"$t/out" 2>&1
  got=$?
  if [ "$got" != "$want" ]; then
    fail "$name: want exit $want, got $got"
    [ ! -s "$t/log" ] || sed 's/^/     /' "$t/log"
    [ ! -s "$t/out" ] || sed 's/^/     /' "$t/out"
    return
  fi
  if [ -n "$rule" ] && ! grep -q "^FAIL $rule " "$t/out"; then
    fail "$name: no 'FAIL $rule' line"
    return
  fi
  if grep -q 'BODY-FAKE\|HDR-FAKE' "$t/out"; then
    fail "$name: the output holds a response body or header"
    return
  fi
  if [ "$want" = 0 ] && [ -s "$t/out" ]; then
    fail "$name: a passing run printed output"
    return
  fi
  echo "ok   $name (exit $got)"
}

# usage NAME ARGS...: the script with those arguments exits 2.
usage() {
  name=$1
  shift
  PATH="$t/bin:$PATH" CURL_TABLE="$t/table" CURL_LOG="$t/log" "$tsh" "$script" "$@" >"$t/out" 2>&1
  got=$?
  if [ "$got" = 2 ]; then echo "ok   $name (exit 2)"; else fail "$name: want exit 2, got $got"; fi
}

reset
run good-one-ip 0 "" $ip1
run good-two-ips 0 "" $ip1 $ip2
run good-ipv6 0 "" $ip1 $ip6

# direct, by name: a certificate failure (60 or 51) or a 404 passes; anything else fails.
reset; name_mcp="51 000"; name_wk="0 404"
run direct-name-51-and-404 0 "" $ip1
reset; name_mcp="0 200"
run direct-name-valid-200 1 direct-by-name $ip1
reset; name_wk="0 200"
run direct-name-wellknown-200 1 direct-by-name $ip1
reset; name_mcp="7 000"
run direct-name-exit-7 1 direct-by-name $ip1
reset; name_wk="28 000"
run direct-name-exit-28 1 direct-by-name $ip1
reset; name_mcp="6 000"
run direct-name-exit-6 1 direct-by-name $ip1

# direct, unverified: neither a 2xx nor a 401.
reset; unv_mcp="0 401"
run direct-unverified-401 1 direct-unverified $ip1
reset; unv_wk="0 200"
run direct-unverified-200 1 direct-unverified $ip1
# A -k probe that itself fails proves nothing (a refused connection, a timeout, a wrong address), so
# the rule fails; only a TLS refusal (curl exit 35, or 51/60) shows the name is not served.
reset; unv_mcp="7 000"
run direct-unverified-exit-7 1 direct-unverified $ip1
reset; unv_mcp="28 000"
run direct-unverified-exit-28 1 direct-unverified $ip1
reset; unv_wk="6 000"
run direct-unverified-wellknown-exit-6 1 direct-unverified $ip1
reset; unv_mcp="35 000"; unv_wk="35 000"
run direct-unverified-tls-35 0 "" $ip1

# direct, Host swap: 404.
reset; hostswap="0 200"
run host-swap-200 1 host-swap $ip1
reset; hostswap="7 000"
run host-swap-exit-7 1 host-swap $ip1

# reverse: the approval paths through the tunnel are 404.
reset; rev_approve="0 200"
run reverse-approve-200 1 reverse $ip1
reset; rev_passkey="0 200"
run reverse-passkey-200 1 reverse $ip1
reset; rev_approve="7 000"
run reverse-exit-7 1 reverse $ip1

# positive: 401 with the resource metadata header, and 200 on healthz.
reset; pos_mcp="0 401 0"
run positive-mcp-no-header 1 positive $ip1
reset; pos_mcp="0 200 1"
run positive-mcp-200 1 positive $ip1
reset; pos_health="0 500"
run positive-healthz-500 1 positive $ip1

# two addresses: a failure on the second alone, or on the IPv6 one alone, still fails, and names it.
reset; name_mcp_2="0 200"
run second-ip-direct-name 1 direct-by-name $ip1 $ip2
grep -q "$ip2" "$t/out" || fail "second-ip-direct-name: the FAIL line lacks the address"
reset; hostswap_2="0 200"
run second-ip-host-swap 1 host-swap $ip1 $ip2
reset; unv_wk_2="0 401"
run second-ip-unverified 1 direct-unverified $ip1 $ip2
reset; unv_mcp_2="28 000"
run second-ip-unverified-exit-28 1 direct-unverified $ip1 $ip2
reset; name_wk_2="7 000"
run ipv6-direct-name 1 direct-by-name $ip1 $ip6

# usage: no --ip, missing arguments, a bad flag.
reset
table $ip1 >"$t/table"
usage no-ip "$mcp" "$app" "$base"
usage no-args
usage two-positionals --ip $ip1 "$mcp" "$app"
usage four-positionals --ip $ip1 "$mcp" "$app" "$base" extra
usage ip-without-value --ip
usage ip-empty-value --ip ""
usage empty-mcp-host --ip $ip1 "" "$app" "$base"
usage empty-approve-host --ip $ip1 "$mcp" "" "$base"
usage slash-in-host --ip $ip1 "$mcp/x" "$app" "$base"
usage unknown-flag --bogus --ip $ip1 "$mcp" "$app" "$base"

[ "$fails" = 0 ] || { echo "hosted_route_check_test: $fails failure(s)"; exit 1; }
echo "hosted_route_check_test: all cases pass"
