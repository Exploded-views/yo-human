#!/bin/sh
# hosted_publish_check.sh [FILE]: check the GHCR publish workflow (default
# .github/workflows/hosted-image-publish.yml), which can push to a registry, against the rules that
# keep it safe to dispatch. It fails closed: a YAML form it cannot read safely is refused, not
# guessed at. Reports RULE: what is wrong, one line each. Rules:
#   trigger          `on:` is a block holding workflow_dispatch and nothing else
#   permissions      the one top-level permissions is `permissions: {}`
#   job-permissions  one job, whose permissions are exactly `contents: read` and `packages: write`
#   guard            the job has `if: github.ref == 'refs/heads/main'` and no other job condition
#   pin              every `uses:` is `owner/repo@<40 hex sha>`, optionally with a trailing comment
#   run-expression   no `${{` inside a run: block, comment lines included (pass values through env:)
#   run-quoted       a run: value is a plain scalar or a block scalar, never quoted
#   flow-style       no flow mapping or sequence after a key or a `- ` (except `permissions: {}`)
#   quoted-key       no quoted key
#   anchor           no YAML anchor, alias or merge key
#   secrets          secrets.GITHUB_TOKEN appears once, in the step that runs docker login
#   push             one `docker push "$IMAGE"`, no `docker tag`, and IMAGE is set once, tagged by the sha
#   latest           the tag latest appears nowhere (the runner label ubuntu-latest is not a tag)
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
# a step ends: a secret may sit only in the step that runs docker login
function end_step() {
  if (sec_step > 0 && !login_step) fail("secrets", "secrets. is used in a step that does not run docker login")
  sec_step = 0; login_step = 0
}
{
  line = $0
  blank = (line ~ /^[ \t]*$/)
  comment = (line ~ /^[ \t]*#/)
  ind = indent_of(line)
  cont = 0
  if (in_run) {
    if (blank) next
    if (ind > run_ind) cont = 1; else in_run = 0
  }
  if (!blank && !comment && !cont && (ind <= 4 || (ind == 6 && line ~ /^ *- /))) end_step()

  if (!blank && !comment && !cont && in_perm && ind <= 4) end_perm()

  if (index(line, "secrets.")) {
    sec_step++
    if (index(line, "secrets.GITHUB_TOKEN")) secrets_total++
    else fail("secrets", "only secrets.GITHUB_TOKEN may be used (line " NR ")")
  }
  if (!comment && !blank) {
    if (index(line, "docker login")) login_step = 1
    if (index(line, "docker tag")) fail("push", "docker tag is not allowed (line " NR ")")
    if (index(line, "docker push")) {
      pushes++
      t = strip(line); sub(/^(- +)?run: +/, "", t)
      if (t != "docker push \"$IMAGE\"") fail("push", "the push must be exactly docker push \"$IMAGE\" (line " NR ")")
    }
    if (match(line, /(^|[^A-Z_])IMAGE=/)) {
      image_defs++
      if (line !~ /IMAGE=[^ "]*:\$COMMIT_SHA"/) fail("push", "IMAGE must end in :$COMMIT_SHA, the full commit sha (line " NR ")")
    }
  }

  if (blank) next
  if (cont) {
    if (index(line, "${{")) fail("run-expression", "line " NR " has an expression inside a run: block; pass it through env:")
    next
  }
  if (comment) next

  is_run = (line ~ /^[ \t]*(- +)?run:/)
  if (!is_run) {
    if (line ~ /(:[ ]*|^[ ]*-[ ]+)[[{]/ && line !~ /^permissions:[ ]*\{\}[ ]*(#.*)?$/) {
      fail("flow-style", "a flow mapping or sequence is not read by this check (line " NR ")")
    }
    if (line ~ /(^|[ ])[&*][A-Za-z0-9_]/ || line ~ /^[ ]*<<:/) {
      fail("anchor", "a YAML anchor, alias or merge key is not read by this check (line " NR ")")
    }
  }
  if (line ~ /^[ ]*(-[ ]+)?["\047][^"\047]*["\047][ ]*:/) {
    fail("quoted-key", "a quoted key is not read by this check (line " NR ")")
  }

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
    if (ind == 4 && line ~ /^    if:/) {
      job_if++
      val = line; sub(/^ *if:/, "", val); val = strip(val)
      if (val != "github.ref == \047refs/heads/main\047") fail("guard", "the job condition must be github.ref == \047refs/heads/main\047 (line " NR ")")
    }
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
    if (n != 2 || length(parts[2]) != 40 || parts[2] !~ /^[0-9a-f]+$/ || parts[1] !~ /^[A-Za-z0-9._-]+\/[A-Za-z0-9._\/-]+$/) {
      fail("pin", "uses: " val " is not owner/repo@<40-hex commit sha> (line " NR ")")
    }
  }
  if (is_run) {
    pre = line; sub(/run:.*$/, "", pre)
    run_ind = length(pre)
    val = line; sub(/^[ \t]*(- +)?run:/, "", val); val = strip(val)
    if (val ~ /^["\047]/) fail("run-quoted", "a run: value must not be quoted (line " NR ")")
    if (index(line, "${{")) fail("run-expression", "line " NR " has an expression inside a run: block; pass it through env:")
    in_run = 1
  }
}
END {
  end_step()
  end_perm()
  if (!seen_on) fail("trigger", "there is no on: block")
  else if (!seen_dispatch) fail("trigger", "workflow_dispatch is not a trigger")
  if (top_perm != 1) fail("permissions", "there must be one top-level permissions: {}")
  if (jobs != 1) fail("job-permissions", "there must be exactly one job, found " jobs + 0)
  else if (job_perm != 1) fail("job-permissions", "the job has no permissions block")
  if (job_if != 1) fail("guard", "the job must have one if: github.ref == \047refs/heads/main\047")
  if (secrets_total != 1) fail("secrets", "secrets.GITHUB_TOKEN must appear exactly once, in the login step")
  if (pushes != 1) fail("push", "there must be exactly one docker push \"$IMAGE\"")
  if (image_defs != 1) fail("push", "IMAGE must be set exactly once")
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
