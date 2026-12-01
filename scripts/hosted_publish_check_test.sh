#!/bin/sh
# hosted_publish_check_test.sh: tests for scripts/hosted_publish_check.sh. Each case writes a small
# workflow fixture in a temp dir, breaks one rule, and expects the check to fail naming that rule;
# the unbroken fixture and the repo's own publish workflow must pass.
# Exit: 0 all cases pass, 1 a case failed.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/hosted_publish_check.sh
t=$(mktemp -d) || exit 1
trap 'rm -rf "$t"' EXIT

# check NAME WANT_EXIT FILE: run the script on FILE, compare the exit code, keep output in $t/out.
check() {
  name=$1 want=$2 file=$3
  env HOSTED_PUBLISH_CHECK_PIN="$pinmode" sh "$script" "$file" >"$t/out" 2>&1
  got=$?
  if [ "$got" != "$want" ]; then
    echo "FAIL $name: want exit $want, got $got"; echo x >>"$t/fails"; return 1
  fi
  echo "ok   $name (exit $got)"
}

expect() {
  if ! grep -q -- "$2" "$t/out"; then echo "FAIL $1: output lacks '$2'"; echo x >>"$t/fails"; fi
}

sha=3d3c42e5aac5ba805825da76410c181273ba90b1

# The check pins the real workflow's sha256, so the fixtures, which are not that file, run with the
# pin skipped (HOSTED_PUBLISH_CHECK_PIN=skip, set here and nowhere else); the cases on the real
# workflow and its copies set pinmode to the empty string, which enforces the pin.
pinmode=skip

# The pieces of the fixture; a case overrides one and calls mk.
ON='  workflow_dispatch:'
TOP='permissions: {}'
JOB='    permissions:
      contents: read
      packages: write'
USES="      - uses: actions/checkout@$sha # v7.0.1"
RUN='        run: |
          echo "$GITHUB_TOKEN" | docker login ghcr.io --password-stdin'
IF="    if: github.ref == 'refs/heads/main'"
NAMERUN='        run: |
          echo "IMAGE=ghcr.io/o/i:$COMMIT_SHA" >> "$GITHUB_ENV"'
PUSH='        run: |
          docker push "$IMAGE"'
EXTRA=''
JOB2=''
TOKENENV='        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}'

# mk NAME: write the fixture from the pieces to $t/NAME.yml and print its path.
mk() {
  f=$t/$1.yml
  {
    printf '%s\n' 'name: fixture' 'on:' "$ON" 'concurrency:' '  group: g' "$TOP" 'jobs:' '  publish:'
    [ -z "$IF" ] || printf '%s\n' "$IF"
    printf '%s\n' '    runs-on: ubuntu-latest'
    [ -z "$JOB" ] || printf '%s\n' "$JOB"
    printf '%s\n' '    steps:' "$USES" '        with:' '          persist-credentials: false' \
      '      - name: name' "$NAMERUN" \
      '      - name: login' "$TOKENENV" "$RUN" \
      '      - name: push' "$PUSH"
    [ -z "$EXTRA" ] || printf '%s\n' "$EXTRA"
    [ -z "$JOB2" ] || printf '%s\n' "$JOB2"
  } >"$f"
  printf '%s\n' "$f"
}

# bad NAME RULE: run on the fixture built from the pieces, expect exit 1 naming RULE.
bad() {
  f=$(mk "$1")
  check "$1" 1 "$f" && expect "$1" "$2"
}

check pristine 0 "$(mk pristine)"
real=$root/.github/workflows/hosted-image-publish.yml
( pinmode=''; check repo-workflow 0 "$real" )

# triggers: workflow_dispatch and nothing else
( ON='  workflow_dispatch:
  push:'; bad trigger-push trigger )
( ON='  workflow_dispatch:
  pull_request:'; bad trigger-pull-request trigger )
( ON='  workflow_dispatch:
  schedule:
    - cron: "0 0 * * *"'; bad trigger-schedule trigger )
( ON='  workflow_dispatch:
  workflow_run:
    workflows: [x]'; bad trigger-workflow-run trigger )
( ON='  workflow_dispatch:
  release:
    types: [published]'; bad trigger-release trigger )
( ON='  push:'; bad trigger-no-dispatch trigger )
( ON='  workflow_dispatch:
    inputs:
      ref:
        required: true'; f=$(mk dispatch-with-input); check dispatch-with-input 0 "$f" )
f=$(mk trigger-inline)
awk '$0 == "on:" { print "on: workflow_dispatch"; skip = 1; next } skip && /^  / { next } { skip = 0; print }' "$f" >"$f.new" && mv "$f.new" "$f"
check trigger-inline 1 "$f" && expect trigger-inline trigger

# permissions: empty at the top, exactly contents read and packages write on the job
( TOP=''; bad top-permissions-missing permissions )
( TOP='permissions:
  contents: read'; bad top-permissions-read permissions )
( TOP='permissions: write-all'; bad top-permissions-write-all permissions )
( JOB=''; bad job-permissions-missing job-permissions )
( JOB='    permissions:
      contents: read
      packages: write
      id-token: write'; bad job-permissions-extra job-permissions )
( JOB='    permissions:
      contents: write
      packages: write'; bad job-contents-write job-permissions )
( JOB='    permissions:
      contents: read
      packages: read'; bad job-packages-read job-permissions )
( JOB='    permissions:
      contents: read'; bad job-no-packages job-permissions )
( JOB='    permissions:
      packages: write'; bad job-no-contents job-permissions )
( JOB='    permissions: write-all'; bad job-write-all job-permissions )

# every uses: pinned by a full 40-hex sha
( USES='      - uses: actions/checkout@v7'; bad pin-tag pin )
( USES='      - uses: actions/checkout@main'; bad pin-branch pin )
( USES='      - uses: actions/checkout'; bad pin-none pin )
( USES="      - uses: actions/checkout@$(printf '%s' "$sha" | cut -c1-39)"; bad pin-short pin )
( USES="      - uses: actions/checkout@${sha}0"; bad pin-long pin )
( USES="      - uses: actions/checkout@$sha # v7.0.1
      - uses: docker/login-action@v3"; bad pin-second-action pin )
( USES="      - uses: actions/checkout@$sha # v7.0.1
      - uses: docker://alpine:3.22"; bad pin-docker-ref pin )

# no ${{ in a run: block
( RUN='        run: echo "${{ github.actor }}"'; bad run-expression-inline expression )
( RUN='        run: |
          echo hi
          echo "${{ github.sha }}"'; bad run-expression-block expression )
( RUN='        run: >-
          echo
          ${{ github.repository_owner }}'; bad run-expression-folded expression )
( RUN='        run: |
          docker login ghcr.io
        env:
          x: y'; f=$(mk env-after-run); check env-after-run 0 "$f" )

# never the tag latest
( RUN='        run: docker push "$IMG:latest"'; bad latest-tag latest )
( RUN='        run: |
          docker tag "$IMG:$GITHUB_SHA" "$IMG:latest"'; bad latest-block latest )
( RUN='        run: docker push ghcr.io/o/i@latest'; bad latest-at latest )

# the job runs on main only
( IF=''; bad guard-missing guard )
( IF="    if: github.ref != 'refs/heads/main'"; bad guard-negated guard )
( IF="    if: github.ref == 'refs/heads/dev'"; bad guard-other-branch guard )
( IF='    if: true'; bad guard-true guard )
( IF="    if: github.ref == 'refs/heads/main' || true"; bad guard-or-true guard )
( IF="    if: startsWith(github.ref, 'refs/heads/main')"; bad guard-prefix guard )
( IF=''; EXTRA="      - name: late
        if: github.ref == 'refs/heads/main'
        run: echo hi"; bad guard-on-step-only guard )

# fail closed: forms the check does not read are refused
( USES='      - { uses: actions/checkout@main }'; bad flow-step-uses flow-style )
( EXTRA='      - { run: "echo hi" }'; bad flow-step-run flow-style )
( ON='  workflow_dispatch:
  push: [main]'; bad flow-sequence flow-style )
( ON='  workflow_dispatch: {}'; bad flow-mapping-dispatch flow-style )
( EXTRA='      - [a, b]'; bad flow-list-item flow-style )
( USES='      - "uses": actions/checkout@main'; bad quoted-key-uses quoted-key )
( EXTRA="      - 'run': echo hi"; bad quoted-key-run quoted-key )
( ON='  workflow_dispatch:
  "push":'; bad quoted-key-trigger quoted-key )
( JOB='    permissions: &p
      contents: read
      packages: write'; bad anchor anchor )
( EXTRA='      - name: alias
        env: *p'; bad alias anchor )
( EXTRA='      - name: merge
        env:
          <<: *p'; bad merge-key anchor )
( JOB2='  second:
    runs-on: ubuntu-latest
    steps:
      - run: echo hi'; bad two-jobs job-permissions )
( TOP='permissions: {}
permissions: {}'; bad duplicate-top-permissions permissions )
( ON='    workflow_dispatch:'; bad on-four-space trigger )
( USES='      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b0 # v7
      - uses: "actions/cache@3d3c42e5aac5ba805825da76410c181273ba90b1"'; bad uses-quoted pin )
( USES="      - uses: actions/checkout@$sha # v7.0.1
      - uses: checkout@$sha"; bad uses-no-owner pin )
( RUN='        run: |
          echo hi
          # ${{ github.event.x }}'; bad run-expression-comment expression )
( RUN='        run: "echo $\
          {{ github.sha }}"'; bad run-quoted run-quoted )
( RUN="        run: 'echo hi'"; bad run-single-quoted run-quoted )
( EXTRA='      - name: more
        env:
          T: ${{ secrets.GITHUB_TOKEN }}
        run: make x'; bad secrets-other-step secrets )
( IF="    if: github.ref == 'refs/heads/main'
    env:
      T: \${{ secrets.GITHUB_TOKEN }}"; bad secrets-job-env secrets )
( EXTRA='      - name: more
        env:
          T: ${{ secrets.OTHER }}
        run: docker login x'; bad secrets-other-name secrets )
( PUSH='        run: docker push "${IMAGE%:*}"'; bad push-untagged push )
( PUSH='        run: docker push --all-tags "$IMAGE"'; bad push-all-tags push )
( PUSH='        run: |
          docker push "$IMAGE"
          docker push "$IMAGE"'; bad push-twice push )
( PUSH='        run: |
          docker tag "$IMAGE" "$IMAGE-x"
          docker push "$IMAGE"'; bad docker-tag push )
( NAMERUN='        run: echo "IMAGE=ghcr.io/o/i" >> "$GITHUB_ENV"'; bad image-no-tag push )

# round 3: an allowlist. Outside run blocks a line is blank, a comment or a plain lowercase key
# whose value has no & * ! { } [ ] ? | > backslash or quote; a run value is a block scalar.
# the review's four forms
( EXTRA='      - name: tokens
        env:
          t: ${{ github.token }}
        run: |
          make x'; bad token-github-token secrets )
( EXTRA="      - name: tokens
        env:
          t: \${{ secrets['GITHUB_TOKEN'] }}
        run: |
          make x"; bad token-index-syntax secrets )
( EXTRA='      - name: tokens
        env:
          t: ${{ toJSON(secrets) }}
        run: |
          make x'; bad token-tojson secrets )
( EXTRA='      - name: tokens
        env:
          t: ${{ Secrets.GITHUB_TOKEN }}
        run: |
          make x'; bad token-capital-s secrets )
( EXTRA='      - name: next-line
        run:
          "echo \x24{{ github.event.x }}"'; bad run-next-line-quoted run-quoted )
( EXTRA="      - name: next-line
        run:
          'echo hi'"; bad run-next-line-single-quoted run-quoted )
( EXTRA='      - name: next-line
        run: "echo $\
          {{ github.event.x }}"'; bad run-quoted-line-break run-quoted )
( EXTRA='      - name: spaced
        run : echo ${{ github.event.x }}'; bad key-space-before-colon allowlist )
( EXTRA='      - uses : actions/checkout@main'; bad uses-space-before-colon allowlist )
( EXTRA='      - name: complex
        ? run
        : echo hi'; bad complex-key allowlist )
( EXTRA='      - name: anchored
        env: &.t
          x: y
      - name: later
        env: *.t
        run: |
          make x'; bad anchor-odd-name anchor )
( EXTRA='      - name: alias-dash
        env: *-t'; bad alias-dash-name anchor )
# the other classes
( EXTRA='      - name: tagged
        run: !!str "echo hi"'; bad tag-on-run tag )
( EXTRA='      - name: tagged
        env: !t x'; bad tag-on-env tag )
( EXTRA='      - name: block
        run: |
          echo \x24{{ github.sha }}'; bad run-hex-dollar expression )
( EXTRA="      - name: block
        run: |
          echo \$'\\x24'"; bad run-dollar-quote expression )
( EXTRA='      - name: block
        run: |
          echo hi'; f=$(mk extra-block-step); check extra-block-step 0 "$f" )
( EXTRA='      - name: upper
        ENV: x'; bad key-uppercase allowlist )
( EXTRA='      - name: tab-key
	run: |
          make x'; bad key-tab allowlist )
( EXTRA='      - name: pipe
        run: echo a | tr a b'; bad run-single-line run-quoted )
( EXTRA='      - name: folded
        run: >
          echo hi'; bad run-folded run-quoted )
( EXTRA='      - name: empty
        run:'; bad run-empty run-quoted )
( EXTRA='      - name: pushes
        run: |
          docker image push --all-tags ghcr.io/o/i'; bad image-push-all-tags push )
( EXTRA='      - name: pushes
        run: |
          docker  push "$IMAGE"'; bad push-two-spaces push )
( EXTRA='      - name: pushes
        run: |
          crane copy a b'; bad crane push )
( EXTRA='      - name: pushes
        run: |
          skopeo copy a b'; bad skopeo push )
( EXTRA='      - name: pushes
        run: |
          docker buildx imagetools create -t a b'; bad imagetools push )
( EXTRA='      - name: pushes
        run: |
          oras push a b'; bad oras push )
( EXTRA='      - name: pushes
        run: |
          docker image tag a b'; bad image-tag push )
( EXTRA='      - name: sec
        run: |
          echo "$SECRETS_X"'; bad secrets-word-in-run secrets )
( EXTRA='      - name: tok
        run: |
          echo github.token'; bad github-token-in-run secrets )
( EXTRA='      # secrets are not for comments
      - name: ok
        run: |
          make x'; bad secrets-in-comment secrets )
( EXTRA='      - name: expr
        env:
          owner: ${{ github.actor }}'; bad expression-other-line expression )
( EXTRA='      - name: expr
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
        run: |
          make x'; bad token-env-second-step secrets )
( EXTRA='      - name: ver
        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1'; f=$(mk uses-comment-ok); check uses-comment-ok 0 "$f" )

# round 4: bytes. Only LF and printable ASCII are allowed, so no line break the allowlist cannot see.
cr=$(printf '\r')
( EXTRA="      - name: cr-in-value$cr  watch:"; bad bytes-cr-in-value bytes )
( EXTRA="      # note$cr  watch:"; bad bytes-cr-in-comment bytes )
( EXTRA="      - name: ls$(printf '\342\200\250')  watch:"; bad bytes-line-separator bytes )
( EXTRA="      - name: nel$(printf '\302\205')  watch:"; bad bytes-nel bytes )
( EXTRA="      - name: tab$(printf '\t')x"; bad bytes-tab bytes )
( EXTRA="      - name: bell$(printf '\007')x"; bad bytes-control bytes )
( EXTRA="      - name: caf$(printf '\303\251')"; bad bytes-non-ascii bytes )
( EXTRA='      - name: ok'; f=$(mk bytes-ok); check bytes-ok 0 "$f" )
f=$(mk bytes-first-line)
n=$(( $(wc -l <"$f") + 2 ))
printf '%s\n' '# first' "x$cr" >>"$f"
check bytes-names-line 1 "$f" && expect bytes-names-line "line $n "

# round 4: the pin. A copy of the real workflow with one byte changed, or a byte added, is refused.
sed 's/timeout-minutes: 45/timeout-minutes: 46/' "$real" >"$t/pin-one-byte.yml"
if cmp -s "$real" "$t/pin-one-byte.yml"; then echo "FAIL pin-one-byte: the copy is unchanged"; echo x >>"$t/fails"; fi
( pinmode=''; check pin-one-byte 1 "$t/pin-one-byte.yml" && expect pin-one-byte 'workflow-hash' )
{ cat "$real"; printf '%s\n' '# a comment'; } >"$t/pin-comment.yml"
( pinmode=''; check pin-added-comment 1 "$t/pin-comment.yml" && expect pin-added-comment 'workflow-hash' )
( pinmode=SKIP; check pin-skip-upper-case 1 "$t/pin-one-byte.yml" )
( pinmode='skip '; check pin-skip-trailing-space 1 "$t/pin-one-byte.yml" )
# the skip cannot reach the real workflow, whatever the environment says
( pinmode=skip; check pin-skip-on-real-workflow 1 "$real" && expect pin-skip-on-real-workflow 'workflow-hash' )
( pinmode=skip; check pin-skip-fixture 0 "$t/pin-one-byte.yml" )
( pinmode=yes; check pin-skip-not-yes 1 "$t/pin-one-byte.yml" )
# the skip is for this test script alone: no Makefile, workflow or other script sets it
# (every tracked file is searched; the check script reads the variable and this script sets it)
if tracked=$(cd "$root" && git ls-files) && [ -n "$tracked" ]; then
  users=$(cd "$root" && git ls-files | grep -v -e '^scripts/hosted_publish_check.sh$' -e '^scripts/hosted_publish_check_test.sh$' | xargs grep -l HOSTED_PUBLISH_CHECK_PIN 2>/dev/null)
else
  users="git ls-files failed or listed nothing"
fi
if [ -n "$users" ]; then echo "FAIL pin-skip-unused: set or named in: $users"; echo x >>"$t/fails"; else echo "ok   pin-skip-unused"; fi

# round 4: the cheap fixes to the line rules
( TOKENENV='        env:
          x: y'; JOB='    permissions:
      contents: read
      packages: write
    env:
      GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
      note: docker login'; bad token-job-env-note secrets )
( RUN='        run: |
          docker login ghcr.io
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}'; bad token-line-in-run-block expression )
( TOKENENV='        env:
          x: ${{ github.repository_owner }}'; bad owner-line-wrong-key expression )
( EXTRA='      - name: owner
        env:
        OWNER: ${{ github.repository_owner }}'; bad owner-line-wrong-indent expression )
# the real login step keeps no token here, so the only token line is the decoy's and only the
# "login is run content" rule can refuse it (a count of one token line would otherwise pass)
( TOKENENV='        env:
          x: y'; EXTRA="      - name: note
        env:
          GITHUB_TOKEN: \${{ secrets.GITHUB_TOKEN }}
          note: docker login"; bad login-text-is-not-login secrets )
( USES="      - uses: actions/checkout@$sha # v7.0.1
      - uses: anyone/action@$sha"; bad second-action-pinned pin )
( USES="      - uses: anyone/action@$sha"; bad other-action-pinned pin )

check missing-file 2 "$t/does-not-exist.yml"
sh "$script" a b >"$t/out" 2>&1
[ $? = 2 ] && echo "ok   two-args (exit 2)" || { echo "FAIL two-args: want exit 2"; echo x >>"$t/fails"; }

# the cases that run in subshells count their failures in a file
fails=0
[ ! -f "$t/fails" ] || fails=$(wc -l <"$t/fails" | tr -d ' ')
[ "$fails" = 0 ] || { echo "hosted_publish_check_test: $fails failure(s)"; exit 1; }
echo "hosted_publish_check_test: all cases pass"
