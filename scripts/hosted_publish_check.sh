#!/bin/sh
# hosted_publish_check.sh [FILE]: check the GHCR publish workflow (default
# .github/workflows/hosted-image-publish.yml), which can push to a registry, against the rules that
# keep it safe to dispatch. It is an allowlist and fails closed: a line it does not name is refused,
# not guessed at. Reports RULE: what is wrong, one line each. Rules:
#   allowlist        outside a run block, every line is blank, a full-line comment, or a plain
#                    `key: value` (an unquoted lowercase key with no space before the colon, and a
#                    value without & * ! { } [ ] ? | > backslash or a quote), plus these exact
#                    lines: `permissions: {}`, the job's `if: github.ref == 'refs/heads/main'`,
#                    `run: |`, and the three expression lines named under `expression`. That refuses
#                    flow style, quoted and complex keys, anchors, aliases, tags and `run :`.
#   run-quoted       a run: value is exactly the block scalar `run: |`, never a string
#   trigger          `on:` is a block holding workflow_dispatch and nothing else
#   permissions      the one top-level permissions is `permissions: {}`
#   job-permissions  one job, whose permissions are exactly `contents: read` and `packages: write`
#   guard            the job has `if: github.ref == 'refs/heads/main'` and no other job condition
#   pin              the only `uses:` is `actions/checkout@<40 hex sha>`, optionally with a comment
#   expression       `${{` only in OWNER: ${{ github.repository_owner }}, COMMIT_SHA: ${{ github.sha }}
#                    and GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}; never `\x24` or `$'` in a run block
#   secrets          `secrets` and `github.token` (any case) appear only in that GITHUB_TOKEN line,
#                    once, in the step that runs docker login
#   push             one `docker push "$IMAGE"`, no docker tag, image push or image tag, no crane,
#                    skopeo, imagetools, oras or --all-tags, and IMAGE is set once, tagged by the sha
#   latest           the tag latest appears nowhere (the runner label ubuntu-latest is not a tag)
# Exit: 0 all hold, 1 a rule failed, 2 usage or a read error.
#
# Two hard layers sit above the line rules. bytes: the file is LF and printable ASCII, so it has no
# line break or hidden character that a YAML reader sees and the line rules do not. workflow-hash:
# the file's exact sha256 is the constant below, and any other content is refused. Threat model:
# the pin catches any drift, including forms no line rule thought of; a deliberate change to the
# workflow then shows in review as an edit of this constant beside the workflow edit. That holds
# only if the ci `secrets` job (which runs `make scripts-test`, and so this check) is a required
# check on main and main takes changes only through reviewed pull requests; the pin makes a
# change visible, it does not stop one a reviewer approves. The line rules stay as a second layer
# and give a readable message. The Makefile targets the workflow runs are outside this check.
pinned_sha256=fbf98d89c1811cb0e20e3da6d8362521757b68cc776c8115d4ec080ca3de75fb
set -u
[ $# -le 1 ] || { echo "usage: hosted_publish_check.sh [FILE]" >&2; exit 2; }
file=${1:-$(cd "$(dirname "$0")/.." && pwd)/.github/workflows/hosted-image-publish.yml}
[ -f "$file" ] && [ -r "$file" ] || { echo "hosted_publish_check: cannot read $file" >&2; exit 2; }

bad=0

# Layer 1, bytes: LF and printable ASCII only. A lone CR, NEL, U+2028 or any control byte is a line
# break or a hidden character to some YAML readers and not to the line rules below.
badline=$(LC_ALL=C grep -a -n -v '^[ -~]*$' "$file" | head -n 1 | cut -d: -f1)
if [ -n "$badline" ]; then
  echo "bytes: line $badline has a byte outside LF and printable ASCII"
  bad=1
fi

# Layer 2, the pin: the workflow's exact sha256. HOSTED_PUBLISH_CHECK_PIN=skip is for this check's
# own test script, which runs fixtures that are not the workflow; nothing else sets it. It is
# refused, and the pin still enforced, when the file checked is the real workflow or no file is given.
skip_pin=0
if [ "${HOSTED_PUBLISH_CHECK_PIN:-}" = skip ]; then
  real=$(cd "$(dirname "$0")/.." && pwd)/.github/workflows/hosted-image-publish.yml
  if [ $# -eq 0 ] || [ "$file" -ef "$real" ]; then
    echo "workflow-hash: the pin skip is refused on the real workflow; the pin is enforced"
    bad=1
  else
    skip_pin=1
  fi
fi
if [ "$skip_pin" = 0 ]; then
  if command -v sha256sum >/dev/null 2>&1; then
    got=$(sha256sum <"$file" | cut -d' ' -f1)
  else
    got=$(shasum -a 256 <"$file" | cut -d' ' -f1)
  fi
  if [ "$got" != "$pinned_sha256" ]; then
    echo "workflow-hash: $file changed (sha256 ${got:-unknown}, pinned $pinned_sha256); update pinned_sha256 in scripts/hosted_publish_check.sh in the same reviewed change"
    bad=1
  fi
fi

out=$(awk '
function fail(rule, msg) { print rule ": " msg; bad = 1 }
function indent_of(s) { match(s, /^ */); return RLENGTH }
function strip(s) { sub(/[ \t]+#.*$/, "", s); sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
function has_any(s, set,   i) {
  for (i = 1; i <= length(set); i++) if (index(s, substr(set, i, 1))) return 1
  return 0
}
# the class of a refused line, for the message
function class_of(s) {
  if (s ~ /^[ ]*(-[ ]+)?["\047][^"\047]*["\047][ ]*:/) return "quoted-key"
  if (has_any(s, "{}[]")) return "flow-style"
  if (has_any(s, "&*")) return "anchor"
  if (has_any(s, "!")) return "tag"
  if (has_any(s, "?")) return "complex-key"
  if (has_any(s, "\"\047\\")) return "quoted-value"
  return "key"
}
# the job permissions block ends: it must hold contents: read and packages: write and nothing else
function end_perm() {
  if (!in_perm) return
  in_perm = 0
  if (perm_n != 2 || !perm_contents || !perm_packages) {
    fail("job-permissions", "the job permissions must be exactly contents: read and packages: write")
  }
}
# a step ends: the token may sit only in the step that runs docker login
function end_step() {
  if (sec_step > 0 && !login_step) fail("secrets", "the token is used in a step that does not run docker login")
  sec_step = 0; login_step = 0
}
BEGIN {
  e_owner = "      OWNER: ${{ github.repository_owner }}"
  e_sha = "      COMMIT_SHA: ${{ github.sha }}"
  e_token = "          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}"
  guard = "if: github.ref == \047refs/heads/main\047"
  bad_value_chars = "&*!{}[]?|>\\\"\047"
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

  low = tolower(line)
  trimmed = line; sub(/^[ \t]+/, "", trimmed); sub(/[ \t]+$/, "", trimmed)
  # the three expression lines, as exact untrimmed text, and never as run content
  named = (!cont && (line == e_owner || line == e_sha || line == e_token))

  # the token and expressions, on every line, comments and run content included
  if (index(low, "secrets") || index(low, "github.token")) {
    if (!cont && line == e_token) { sec_step++; secrets_total++ }
    else fail("secrets", "secrets and github.token may appear only in the login step GITHUB_TOKEN line (line " NR ")")
  }
  if (index(line, "${{") && !named) fail("expression", "line " NR " has an expression that is not one of the three allowed lines")
  if (index(line, "\\x24") || index(line, "$\047")) fail("expression", "line " NR " spells a dollar sign by escape or $-quote")

  if (!comment && !blank) {
    if (cont && index(line, "docker login")) login_step = 1
    if (line ~ /docker[ ]+tag/ || line ~ /image[ ]+tag/ || line ~ /image[ ]+push/ || index(line, "--all-tags")) {
      fail("push", "docker tag, image push, image tag and --all-tags are not allowed (line " NR ")")
    }
    if (low ~ /(^|[^a-z0-9_-])(crane|skopeo|imagetools|oras)($|[^a-z0-9_-])/) {
      fail("push", "crane, skopeo, imagetools and oras are not allowed (line " NR ")")
    }
    if (line ~ /docker[ ]+push/) {
      pushes++
      t = strip(line)
      if (t != "docker push \"$IMAGE\"") fail("push", "the push must be exactly docker push \"$IMAGE\" (line " NR ")")
    }
    if (match(line, /(^|[^A-Z_])IMAGE=/)) {
      image_defs++
      if (line !~ /IMAGE=[^ "]*:\$COMMIT_SHA"/) fail("push", "IMAGE must end in :$COMMIT_SHA, the full commit sha (line " NR ")")
    }
  }

  if (blank) next
  if (cont) next
  if (comment) next

  # the allowlist
  ok = 0
  is_run = 0
  val = ""
  if (line == "permissions: {}") ok = 1
  else if (named) ok = 1
  else if (ind == 4 && line == "    " guard) ok = 1
  else if (line ~ /^[ ]*(- )?[a-z][a-z0-9_-]*:( .*)?$/) {
    val = line; sub(/^[ ]*(- )?[a-z][a-z0-9_-]*:/, "", val); sub(/^ /, "", val); sub(/[ ]+$/, "", val)
    is_run = (line ~ /^[ ]*(- )?run:/)
    if (is_run && val == "|") ok = 1
    else ok = !has_any(val, bad_value_chars)
  }
  if (!ok) fail("allowlist", class_of(line) " is not allowed (line " NR ")")

  if (is_run) {
    if (val == "|") {
      pre = line; sub(/run:.*$/, "", pre)
      run_ind = length(pre)
      in_run = 1
    } else {
      fail("run-quoted", "run: must be the block scalar run: | (line " NR ")")
    }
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
      v = line; sub(/^ *if:/, "", v); v = strip(v)
      if (v != "github.ref == \047refs/heads/main\047") fail("guard", "the job condition must be github.ref == \047refs/heads/main\047 (line " NR ")")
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
    v = line; sub(/^[ \t]*(- +)?uses:/, "", v); v = strip(v)
    n = split(v, parts, "@")
    if (n != 2 || length(parts[2]) != 40 || parts[2] !~ /^[0-9a-f]+$/ || parts[1] != "actions/checkout") {
      fail("pin", "uses: " v " is not actions/checkout@<40-hex commit sha>, the only action allowed (line " NR ")")
    }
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
  if (secrets_total != 1) fail("secrets", "the GITHUB_TOKEN line must appear exactly once, in the login step")
  if (pushes != 1) fail("push", "there must be exactly one docker push \"$IMAGE\"")
  if (image_defs != 1) fail("push", "IMAGE must be set exactly once")
  exit bad
}' "$file")
rc=$?
[ -z "$out" ] || printf '%s\n' "$out"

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
