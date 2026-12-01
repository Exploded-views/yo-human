#!/bin/sh
# hosted_publish_check.sh [FILE]: check the GHCR publish workflow (default
# .github/workflows/hosted-image-publish.yml), which can push to a registry, against the rules that
# keep it safe to dispatch. Reports RULE: what is wrong, one line each. Rules:
#   trigger          `on:` is a block holding workflow_dispatch and nothing else
#   permissions      the top-level permissions are `permissions: {}`
#   job-permissions  one job, whose permissions are exactly `contents: read` and `packages: write`
#   pin              every `uses:` ends in @ and a full 40-hex commit sha
#   run-expression   no `${{` inside a `run:` block (pass values through `env:`)
#   latest           the tag `latest` appears nowhere (the runner label ubuntu-latest is not a tag)
# Exit: 0 all hold, 1 a rule failed, 2 usage or a read error.
set -u
[ $# -le 1 ] || { echo "usage: hosted_publish_check.sh [FILE]" >&2; exit 2; }
file=${1:-$(cd "$(dirname "$0")/.." && pwd)/.github/workflows/hosted-image-publish.yml}
[ -f "$file" ] && [ -r "$file" ] || { echo "hosted_publish_check: cannot read $file" >&2; exit 2; }

out=$(awk '
function fail(rule, msg) { print rule ": " msg; bad = 1 }
function indent_of(s) { match(s, /^ */); return RLENGTH }
function strip(s) { sub(/[ \t]+#.*$/, "", s); sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
# the job permissions block ends: it must hold contents: read and packages: write and nothing else
function end_perm() {
  if (!in_perm) return
  in_perm = 0
  if (perm_n != 2 || !perm_contents || !perm_packages) {
    fail("job-permissions", "the job permissions must be exactly contents: read and packages: write")
  }
}
{
  line = $0
  if (line ~ /^[ \t]*$/ || line ~ /^[ \t]*#/) next
  ind = indent_of(line)

  if (in_run) {
    if (ind > run_ind) {
      if (index(line, "${{")) fail("run-expression", "line " NR " has an expression inside a run: block; pass it through env:")
      next
    }
    in_run = 0
  }
  if (in_perm && ind <= 4) end_perm()

  if (ind == 0) {
    key = line; sub(/:.*$/, "", key); section = key
    rest = line; sub(/^[^:]*:/, "", rest); rest = strip(rest)
    if (key == "on") {
      seen_on = 1
      if (rest != "") fail("trigger", "write on: as a block that holds workflow_dispatch only (line " NR ")")
    }
    if (key == "permissions") {
      top_perm++
      if (rest != "{}") fail("permissions", "the top-level permissions must be permissions: {} (line " NR ")")
    }
  } else if (section == "on") {
    if (ind == 2) {
      name = line; sub(/^ +/, "", name); sub(/:.*$/, "", name)
      if (name == "workflow_dispatch" && line ~ /^  workflow_dispatch:/) seen_dispatch = 1
      else fail("trigger", "only workflow_dispatch may trigger the publish, not " name " (line " NR ")")
    }
  } else if (section == "jobs") {
    if (ind == 2) jobs++
    if (ind == 4 && line ~ /^    permissions:/) {
      job_perm++
      rest = line; sub(/^ *permissions:/, "", rest); rest = strip(rest)
      if (rest != "") fail("job-permissions", "the job permissions must be a block, not \"" rest "\" (line " NR ")")
      else { in_perm = 1; perm_n = 0; perm_contents = 0; perm_packages = 0 }
    } else if (in_perm && ind > 4) {
      entry = strip(line)
      perm_n++
      if (entry == "contents: read") perm_contents = 1
      if (entry == "packages: write") perm_packages = 1
    }
  }

  if (line ~ /^[ \t]*(- +)?uses:/) {
    val = line; sub(/^[ \t]*(- +)?uses:/, "", val); val = strip(val)
    n = split(val, parts, "@")
    if (n != 2 || length(parts[2]) != 40 || parts[2] !~ /^[0-9a-f]+$/) {
      fail("pin", "uses: " val " is not pinned by a full 40-hex commit sha (line " NR ")")
    }
  }
  if (line ~ /^[ \t]*(- +)?run:/) {
    pre = line; sub(/run:.*$/, "", pre)
    run_ind = length(pre)
    if (index(line, "${{")) fail("run-expression", "line " NR " has an expression inside a run: block; pass it through env:")
    in_run = 1
  }
}
END {
  end_perm()
  if (!seen_on) fail("trigger", "there is no on: block")
  else if (!seen_dispatch) fail("trigger", "workflow_dispatch is not a trigger")
  if (top_perm != 1) fail("permissions", "there must be one top-level permissions: {}")
  if (jobs != 1) fail("job-permissions", "there must be exactly one job, found " jobs + 0)
  else if (job_perm != 1) fail("job-permissions", "the job has no permissions block")
  exit bad
}' "$file")
rc=$?
[ -z "$out" ] || printf '%s\n' "$out"

bad=0
[ "$rc" = 0 ] || bad=1

# the tag latest: any non-comment line that has latest and is not part of a -latest label
grep -v '^[ 	]*#' "$file" | grep -E -i '(^|[^-A-Za-z0-9_])latest([^A-Za-z0-9_-]|$)' >/dev/null
case $? in
  0) echo "latest: the tag latest must not appear; publish by commit sha only"; bad=1 ;;
  1) ;;
  *) echo "hosted_publish_check: cannot read $file" >&2; exit 2 ;;
esac

if [ "$bad" != 0 ]; then
  echo "hosted_publish_check: the publish workflow does not meet the rules"
  exit 1
fi
echo "hosted_publish_check: ok"
