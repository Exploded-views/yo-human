# yo-human

You must follow the constitution in [constitution.md](constitution.md) when doing any work in this repository. The constitution defines non-negotiable principles for this project; if any instruction here conflicts with it, the constitution wins.

The one way AI agents reach their human: a Go CLI, called on demand (no daemon), delivering through channels (PagerDuty, ntfy, Bark; Heeler later).

Status: the M0 scaffold and M1 (v1 notify) exist: `notify`, `resolve`, `flush`, `status`, `levels`, `page`, `channel test`, `mcp` (an MCP stdio server over the same commands; README, "Use it from an MCP client"), `config init|check|schema|trust` and `secret set|list`, over ntfy, Bark and PagerDuty, and the hosted verbs (`--hosted`: post, answers, item, reply, call, send, inbox, thread; `docs/hosted/cli.md`). The contract is `docs/specs/2026-10-26-m1-contract-design.md` with its amendments; the agent skill is `skills/yo-human/SKILL.md` (and `skills/reaching-your-human/SKILL.md` for the MCP tools, served by `yo-human mcp` as a resource; `internal/cli/skilltext/` holds its embedded copy, which a test keeps equal). Hosted mode (H1, `docs/plans/2026-10-27-hosted-h1.md`) has `yo-human-hosted version|token|check|serve|selfcheck|outbox` (`serve` runs the MCP listener on loopback and the approval listener, and, with `YH_BARK_*` set, the nudge worker: quiet nudges and the outbox through Bark; `check` exits 1 while delivery is not healthy and `outbox test` queues a test push that clears a broken channel; OAuth is not built yet; `docs/hosted/local.md` runs one instance on a single host, `docs/hosted/setup.md` deploys one on Fly), its own layer rules and the token leak rule.

## Commands

- `make build`: `dist/yo-human` and `dist/yo-human-hosted`, `CGO_ENABLED=0 -trimpath`
- `make test`: `go test -race ./...`
- `make e2e`: the real binary (built with `-tags e2e`) against fake ntfy, Bark and PagerDuty servers
- `make nohooks`: builds every `RELEASE_TARGETS` target as the release does and checks that none holds either e2e test hook; `make nodeps`: no target's binary links the JSON Schema library
- `make lint`: `gofmt` check, `go vet ./...`, and `scripts/lint.sh` (golangci-lint per `RELEASE_TARGETS` target with cgo off and on; depguard enforces the layers, the CLI's and hosted mode's: `internal/hosted/` never imports the CLI side or the reverse, except that test files of `internal/cli` may import hosted mode to pin the wire shape; outbound HTTP calls are made only by `internal/hosted/egress` on the hosted side, and on the CLI side by the channels and by `internal/busclient` (the CLI's `--hosted` commands, standard library only, imported only by `internal/cli`)), then `go vet` and `golangci-lint` with `-tags e2e`
- `make lint-rules-test`: each depguard and forbidigo rule against its probes in a temp module, through `scripts/lint.sh`
- `make release-net-check`: per release target, `go list -deps ./cmd/yo-human` with the release settings imports no network package outside the channel implementations
- `RELEASE_TARGETS`: the release GOOS/GOARCH list every release-side gate reads
- `make floors`: coverage per package against `coverage-floors.json` (floors only rise)
- `make floors-rise`: `coverage-floors.json` against the copy on `refs/remotes/origin/main` (`FLOORS_BASE`, else `BASE`), no coverage run; fails on a lowered or removed floor or an added exemption
- `make perf`: p95 of each scenario against `perf-budgets.json`
- `make secrets` / `make secrets-test`: gitleaks over full history / its tests
- `make vuln`: govulncheck (advisory per PR, blocking at release)
- `make release-check`: a goreleaser snapshot, each archive checked against `checksums.txt` and for test hooks (needs the network and a clone with its git history; not in `make ci`)
- `make workflows`: lint `.github/workflows`
- `make tools`: install the pinned tools; `make hooks`: install the lefthook pre-commit hook
- `make hosted-image`: build the example image (`deploy/example/Dockerfile`); build only, it never pushes. `make hosted-image-test`: builds the image, runs the entrypoint's kill and secret tests in the pinned busybox image, with fake cloudflared, litestream and server binaries, then a smoke run of the built image: exit 78 without a token, uid 65532 (needs Docker; local only, not in `make ci`). `make hosted-deploy-check`: `deploy/example/` holds only placeholders and meets the image and `fly.toml` rules, plus those checks' tests and the stubbed tests of the restore drill and the route check (in `make ci` and CI)
- `make hosted-entrypoint-host-test`: the entrypoint's forwarder logic on the host's `sh` with stub binaries, no Docker, about 2 minutes; not busybox ash, so it is not in `make ci`
- `make hosted-drill`: the restore drill, local only and not in `make ci`: the server under litestream onto a directory, 3 posts, the database deleted, restored with the production flags, `check` shows 3 items and integrity ok; needs litestream 0.5.17 on `PATH` and exits 2 without it. `scripts/hosted_route_check.sh --ip ADDR ... MCP_HOST APPROVE_HOST MCP_BASE_URL` checks a deployed instance (`docs/hosted/setup.md`, step 6)
- `make smoke`: build, then run `dist/yo-human version` and `dist/yo-human-hosted version`
- `make ci`: everything CI runs, in CI's order, without a merge base; it needs `refs/remotes/origin/main` (or `BASE`/`FLOORS_BASE`) for `make floors-rise` and fails closed without it
- `make ci-base`: `make ci` with floors and budgets compared to the merge base with `BASE` (default `refs/remotes/origin/main`), plus advisory `make vuln`; gaps in CONTRIBUTING.md

## Read first

- Design: `docs/specs/2026-10-26-yo-human-design.md`
- Owner decisions and open questions: `docs/OPEN-QUESTIONS.md`
- Plan: `docs/plans/2026-10-26-plan.md`
- How the owner works, plus the herdr and bitc contracts: `docs/KNOWLEDGE.md`
