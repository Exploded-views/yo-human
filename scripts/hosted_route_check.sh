#!/bin/sh
# hosted_route_check.sh --ip ADDR [--ip ADDR ...] MCP_HOST APPROVE_HOST MCP_BASE_URL
#
# Checks that a deployed instance exposes the MCP listener only through the tunnel. Pass every
# address `fly ips list` shows, IPv4 and IPv6. The direct checks run once per address:
#   direct-by-name     https://MCP_HOST/mcp and /.well-known/oauth-protected-resource/mcp, sent to
#                      the address with --resolve, fail certificate verification (curl exit 60 or
#                      51) or get 404. Any other curl failure fails: it proves nothing.
#   direct-unverified  the same URLs with -k get neither a 2xx nor a 401. A probe that itself fails
#                      (a refused connection, a timeout) proves nothing and fails the rule; only a
#                      TLS refusal (curl exit 35, 51 or 60) shows the name is not served.
#   host-swap          https://APPROVE_HOST/mcp with the Host of MCP_HOST gets 404.
# Once, through the tunnel:
#   reverse            MCP_BASE_URL/approve/x and /passkey/enrol get 404.
#   positive           MCP_BASE_URL/mcp with no token gets 401 with the resource metadata header,
#                      and https://APPROVE_HOST/healthz gets 200.
# Each failure prints one line, "FAIL RULE URL [ADDR]"; a response body or header is never printed.
# Exit: 0 every rule holds, 1 a rule failed, 2 usage or no curl.
set -u

usage() {
  echo "usage: hosted_route_check.sh --ip ADDR [--ip ADDR ...] MCP_HOST APPROVE_HOST MCP_BASE_URL" >&2
  exit 2
}

ips=
while [ $# -gt 0 ]; do
  case $1 in
  --ip) [ $# -ge 2 ] && [ -n "$2" ] || usage; ips="${ips:+$ips }$2"; shift 2 ;;
  -*) usage ;;
  *) break ;;
  esac
done
[ -n "$ips" ] && [ $# -eq 3 ] || usage
mcp_host=$1 approve_host=$2 base=${3%/}
[ -n "$mcp_host" ] && [ -n "$approve_host" ] || usage
case $mcp_host$approve_host in */*) usage ;; esac
case $base in https://* | http://*) ;; *) usage ;; esac
command -v curl >/dev/null 2>&1 || { echo "hosted_route_check: curl not found" >&2; exit 2; }

hdrs=$(mktemp) || exit 2
trap 'rm -f "$hdrs"' EXIT
fails=0

fail() {
  echo "FAIL $*"
  fails=$((fails + 1))
}

# probe CURL_ARG...: sets st (the HTTP status, 000 when none) and rc (curl's exit code). The body goes
# nowhere; a failure's message is dropped.
probe() {
  st=$(curl -sS -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 15 "$@" 2>/dev/null)
  rc=$?
}

# addr_for ADDR: an IPv6 address needs brackets in --resolve.
addr_for() {
  case $1 in *:*) printf '[%s]' "$1" ;; *) printf '%s' "$1" ;; esac
}

direct_checks() {
  ip=$1
  a=$(addr_for "$ip")
  for path in /mcp /.well-known/oauth-protected-resource/mcp; do
    u=https://$mcp_host$path
    probe --resolve "$mcp_host:443:$a" "$u"
    case $rc in
    60 | 51) ;;
    0) [ "$st" = 404 ] || fail direct-by-name "$u" "$ip" ;;
    *) fail direct-by-name "$u" "$ip" ;;
    esac
    probe -k --resolve "$mcp_host:443:$a" "$u"
    case $rc in
    0) case $st in 2?? | 401) fail direct-unverified "$u" "$ip" ;; esac ;;
    35 | 51 | 60) ;;
    *) fail direct-unverified "$u" "$ip" ;;
    esac
  done
  u=https://$approve_host/mcp
  probe --resolve "$approve_host:443:$a" -H "Host: $mcp_host" "$u"
  if [ "$rc" != 0 ] || [ "$st" != 404 ]; then fail host-swap "$u" "$ip"; fi
}

for ip in $ips; do direct_checks "$ip"; done

for path in /approve/x /passkey/enrol; do
  probe "$base$path"
  if [ "$rc" != 0 ] || [ "$st" != 404 ]; then fail reverse "$base$path"; fi
done

probe -D "$hdrs" "$base/mcp"
if [ "$rc" != 0 ] || [ "$st" != 401 ]; then
  fail positive "$base/mcp"
elif ! grep -qi '^www-authenticate:.*resource_metadata=' "$hdrs"; then
  fail positive "$base/mcp"
fi
probe "https://$approve_host/healthz"
if [ "$rc" != 0 ] || [ "$st" != 200 ]; then fail positive "https://$approve_host/healthz"; fi

[ "$fails" = 0 ] || exit 1
exit 0
