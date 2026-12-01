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
  sh "$script" "$file" >"$t/out" 2>&1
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

# The pieces of the fixture; a case overrides one and calls mk.
ON='  workflow_dispatch:'
TOP='permissions: {}'
JOB='    permissions:
      contents: read
      packages: write'
USES="      - uses: actions/checkout@$sha # v7.0.1"
RUN='        run: echo "$GITHUB_TOKEN" | docker login ghcr.io --password-stdin'

# mk NAME: write the fixture from the pieces to $t/NAME.yml and print its path.
mk() {
  f=$t/$1.yml
  {
    printf '%s\n' 'name: fixture' 'on:' "$ON" 'concurrency:' '  group: g' "$TOP" 'jobs:' '  publish:' '    runs-on: ubuntu-latest'
    [ -z "$JOB" ] || printf '%s\n' "$JOB"
    printf '%s\n' '    steps:' "$USES" '        with:' '          persist-credentials: false' \
      '      - name: login' '        env:' '          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}' "$RUN"
  } >"$f"
  printf '%s\n' "$f"
}

# bad NAME RULE: run on the fixture built from the pieces, expect exit 1 naming RULE.
bad() {
  f=$(mk "$1")
  check "$1" 1 "$f" && expect "$1" "$2"
}

check pristine 0 "$(mk pristine)"
check repo-workflow 0 "$root/.github/workflows/hosted-image-publish.yml"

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
( RUN='        run: echo "${{ github.actor }}"'; bad run-expression-inline run-expression )
( RUN='        run: |
          echo hi
          echo "${{ github.sha }}"'; bad run-expression-block run-expression )
( RUN='        run: >-
          echo
          ${{ github.repository_owner }}'; bad run-expression-folded run-expression )
( RUN='        run: |
          echo hi
        env:
          X: ${{ github.sha }}'; f=$(mk env-after-run); check env-after-run 0 "$f" )

# never the tag latest
( RUN='        run: docker push "$IMG:latest"'; bad latest-tag latest )
( RUN='        run: |
          docker tag "$IMG:$GITHUB_SHA" "$IMG:latest"'; bad latest-block latest )
( RUN='        run: docker push ghcr.io/o/i@latest'; bad latest-at latest )

check missing-file 2 "$t/does-not-exist.yml"
sh "$script" a b >"$t/out" 2>&1
[ $? = 2 ] && echo "ok   two-args (exit 2)" || { echo "FAIL two-args: want exit 2"; echo x >>"$t/fails"; }

# the cases that run in subshells count their failures in a file
fails=0
[ ! -f "$t/fails" ] || fails=$(wc -l <"$t/fails" | tr -d ' ')
[ "$fails" = 0 ] || { echo "hosted_publish_check_test: $fails failure(s)"; exit 1; }
echo "hosted_publish_check_test: all cases pass"
