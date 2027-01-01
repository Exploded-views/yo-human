# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Session tokens: `yo-human-hosted token create --session S [--name N]` mints a node token bound to
  the registered session S, in S's crew; `token rotate --session S` revokes the live one and prints
  a new one in one step; `token list` gains a SESSION column as its fourth, so the columns after it move
  by one, for a script that cuts by position. With a session token, `send` and
  `inbox` need no `--as` and no `YH_BUS_SESSION`: the CLI names no writer or reader and the bus
  uses the token's session. An explicit empty `--as ""` is still refused. `token create` refuses a
  flag that is given but empty, so an unset variable cannot turn a session token into a crew token.
- Crew messages carry `writer_verified`: true when the writer's own session token sent the message,
  false when the writer was only named, as in every message from before this version.
- With a session token, only the session's own word changes a message's state. An `ack`, `nack`,
  `blocked`, `done` or `revoke` that it relays for another author (`by` with `via`) is stored and
  shown, and changes nothing. So a relay with its own session token cannot close a task for somebody
  else. With a crew token, `by` decides as before.
- A session whose registry row is gone (no command removes one, only a change by hand in the database)
  loses its token on the next call, and registering it again revokes that token for good: mint a new
  one.
- `YH_CREW_SESSION_TOKENS` (`optional`, the default, or `required`). With `required`, the crew message
  tools `send`, `inbox` and `thread` refuse a crew's shared token; the other node tools still take it.
- `YH_DUE_NUDGE=on` (off by default, needs `YH_CREW_TOOLS=on`): when the due of a crew `task` or `ask`
  has passed and the session it was sent to has not replied to its latest rev, the bus sends one
  `info` line to that session and to the crew's leads, and to the message's author too when that
  session is itself a lead, once per rev. `YH_DUE_NUDGE_GRACE` (default `5m`) is how long it waits
  after the due. An answer that another session relays with its own session token does not count as
  the reply.

### Changed

- The bus database moves to schema 10 the first time this version opens it: with `serve`, or with any
  admin command, also one that only reads, such as `check` or `token list`. This is one way: an
  earlier version refuses the upgraded database. So upgrade in this order:
  1. Stop every older `serve`. One that keeps running does not notice the upgrade, and v0.4.0 or
     older takes a session token for a full crew token. Stop anything else that has the database open
     too, such as Litestream.
  2. Copy the database if you may want to go back: `bus.db` and, if it is there, `bus.db-wal`. A copy
     made while `serve` runs can miss the newest messages. To go back:
     - Stop `serve` and anything else that has the database open. Then run the new version's `token list`
       and keep what it prints: its REVOKED column shows which tokens were revoked after the copy was
       made. Do this now, not later: run on the copy, it upgrades the copy, and the earlier version
       refuses it.
     - Move `bus.db`, `bus.db-wal` and `bus.db-shm` of the new version to another folder, and put a copy
       of your copy in their place. From here run only the earlier version.
     - Before you start `serve`, revoke again every token on your list: it is live in the copy.
     - Start the earlier `serve`, and only then whatever else you stopped, such as Litestream. If it
       is v0.4.0 or older, it knows no session tokens, so every session needs a crew token and its
       name (`--as` or `YH_BUS_SESSION`) again. A later build knows the session tokens that are in the
       copy; one made after it has to be made again. Everything that changed after the copy is lost,
       such as messages, answers, approvals, tokens and registry rows, and a push that was waiting
       when the copy was made can be sent a second time.
  3. Run the new version. Then start again whatever else you stopped, such as Litestream. Only now mint
     session tokens.
- Every `yo-human-hosted` admin command now refuses an empty `--db` (exit 64). It used to mean
  `$YH_DB_PATH`, else `/data/bus.db`: a script that passes `--db "$X"` with `X` unset must leave the
  flag out for that.
- `YH_WALLED_SWARMS` that is there but names no crew (empty, or only commas, blanks or quotes) stops
  `serve` with exit 78. Empty used to be the documented default and meant that no crew is walled, so an
  unset variable in a deployment could take the client wall away. If no crew is to be walled, leave the
  setting out.
- `YH_DB_PATH` that is there but empty stops `serve` and every admin command that would use it (exit
  78). It used to mean `/data/bus.db`. A path of only blanks or quotes, in the setting or in `--db`,
  counts as empty; it used to make a new, empty database under that name.
- A database path with a quote or white space at an end is refused: in `YH_DB_PATH` with exit 78, in `--db`
  with exit 64. Some tools keep the quotes of an environment file, and the bus then made a new, empty
  database under an odd name, beside the real one. If your bus has run with such a path, its data of that
  time is under the odd name. Do not just correct the setting, and never move a file over another one:
  1. Find the odd files. For the setting `"/data/bus.db"` with the quotes kept, they are in the folder `"`
     of the server's working directory: `data/bus.db"` and, if it is there, `data/bus.db"-wal`.
  2. Stop `serve`. If that ends its container too, let it run, and see to it that nobody sends anything.
  3. In a container, copy the odd files out now, before you deploy this version or restart anything. The
     working directory is usually not on the volume, and a new container starts without them. Run the
     earlier version's `check` on the copy: if it does not say `integrity: ok`, copy again. From here on
     use this copy, and never move the files of a running server.
  4. If there is a `bus.db`, `bus.db-wal` or `bus.db-shm` at the clean path too, there are two databases.
     They cannot be merged. Look which one you want, for instance by the dates of the files and with the
     earlier version's `check` and `registry list`, which take both paths in `--db`.
  5. If you want the one with the odd name: see to it that neither `serve` nor a replication of the clean
     path runs. A replica holds the other database from then on. Then move all files at the clean path
     to another folder and keep them. Then move `data/bus.db"` to `/data/bus.db`, and
     `data/bus.db"-wal` to `/data/bus.db-wal`.
  6. Correct the setting and start `serve`. It must not say that it made a new database.
- `YH_CREW_SESSION_TOKENS` that is there but empty stops `serve` (exit 78) and does not fall back to
  `optional`.
- `token revoke` refuses an empty `--name` (exit 64). Together with `--desk-all` or `--duet-all` it used
  to be ignored, and every token of that kind was revoked.
- At every start `serve` says how many crews are walled, the number only. `serve` and the admin commands
  that can create a database say so when they made a new, empty one, also in an empty file that a start
  left when it broke off. The line goes to stderr, so a first `token create` that succeeds is no longer
  silent there.
- Calls that only read, and the `check` command, no longer wait for the database's write lock, so they
  no longer fail with `database is locked` while something else writes. Calls that write, such as
  sending or an inbox call with an `ack`, still wait for it, up to 5 seconds.
- `LAST_USED` in `token list` can be older than a token's real last use: while the database is busy the
  time is not written, and the next call with that token tries again. Do not revoke a token because of
  that column alone.
- When a tool call fails inside the server, its log line has a new field, `waiting_for_lock`: whether
  the call was still waiting for the write lock.
- The hosted server's approval listener (`YH_LISTEN_APPROVE`) now defaults to loopback, `127.0.0.1:8082`, not `:8080` on all interfaces. A deployment behind a proxy must set `YH_LISTEN_APPROVE` to the address the proxy reaches (the Fly example already sets `:8080`). This breaks a deployment that relied on the old default without setting it; the way back is `YH_LISTEN_APPROVE=:8080`. A deployment with `YH_LISTEN_MCP` on port 8082 and `YH_LISTEN_APPROVE` unset now fails at start, because the two share a port. The entrypoint's forwarder collision check uses the new default.

## [v0.4.0] - 2026-12-24

### Added

- `yo-human mcp` (#101) serves four tools, `notify`, `levels`, `resolve` and `status`, to any MCP
  client over stdio. It is a verb the client starts and that ends with it, with no daemon and no new
  runtime dependency. Each call runs the CLI's own command with `--json`, and the result carries that
  object plus `exit`. `page` and `channel test` are not offered.
- The skill `skills/reaching-your-human` (#101): how an agent with the MCP tools should reach its
  human (levels first, dedup and `resolve`, exit 75, confirm, warnings). `yo-human mcp` serves it as
  the resource `yo-human://skills/reaching-your-human` (`text/markdown`) and names it in its
  instructions.
- A level may set `confirm: true`. `yo-human notify` then needs `--confirm <level>` repeating the
  level name, and exits 64 with nothing sent or queued without it. A `--confirm` that differs from
  `--level` is refused on any level. `yo-human page` is exempt, and `levels` shows `confirm` in its
  JSON and `needs --confirm` in its text.
- `yo-human post`, `answers`, `item`, `reply` and `call` with `--hosted` talk to the hosted bus's MCP
  endpoint through the new `internal/busclient`, printing the tool's result as one line of JSON.
  The url is `YH_BUS_URL` or `hosted.url` (accepted only from the system and user config layers,
  never a project file) and the token is `YH_BUS_TOKEN` or the `yh-bus-token` secret. A url from
  `YH_BUS_URL` needs its token from `YH_BUS_TOKEN`: the stored secret goes only to `hosted.url`. See
  `docs/hosted/cli.md`.
- Hosted mode: a node (a machine or crew with its own token) can send messages to the registered
  sessions of its own crew with three new MCP tools, `send`, `inbox` and `thread`
  (`docs/hosted/mcp-contract.md`, "Crew messages"). Results stay `v: 1`: the tools are additive. New error codes `prefix_not_writer` and
  `reserved_by`. `yo-human-hosted registry set|list` manages the crews' sessions, id prefixes and
  roles (local only, never over MCP). Cross-crew addressing is not allowed yet. The tools are off
  unless `YH_CREW_TOOLS=on`, to be set only on a bus whose MCP listener is reachable solely by
  sessions on its own host, with no off-host replica or backup; a crew listed in
  `YH_WALLED_SWARMS` is refused (`forbidden`). `registry set` refuses reserved session names and the
  id prefixes `w`, `ob` and `th`. An inbox call looks at no more than 1,000 messages and returns, with a new `resume` field to
  pass as `since` to carry on (a filtered read's `next` is its starting cursor, so acknowledging it
  skips no message); `thread` returns the true `reply_count`, and by scope no replies.
- `yo-human send`, `inbox` and `thread` with `--hosted`: the CLI's own commands for the crew
  message tools, so a session answers on the bus with one Bash line. The session is `--as`, else
  `YH_BUS_SESSION`. They need a bus with `YH_CREW_TOOLS=on`. See `docs/hosted/cli.md`, "Crew
  messages".
- `yo-human-hosted`, the optional hosted service: the crew bus and its registry, the MCP and
  approval listeners, node tokens, tokens for Duet (the owner's own assistant on claude.ai) and the
  push outbox. It is early, and it is not in the release archives: build it from source (`make
  build` writes `dist/yo-human-hosted`). `docs/hosted/setup.md` says which parts are built. It and
  `docs/hosted/local.md` still describe the planned OAuth sign-in for Duet, which is not built: Duet
  connects through the portal described under Changed, and the GitHub values are required at start but
  unused. `deploy/example/` is an example image and Fly deploy, and `docs/hosted/local.md` runs the
  service on a single Mac.
- Release check (#96): `make smoke`, CI's test job and `make release-check` fail if the binary's help
  does not list the `send`, `inbox` and `thread` commands; `release-check` runs the host's release
  archive.

### Changed

- Help (#97): the hosted-bus commands are grouped by who they reach (the human owner, other agents in
  the crew, other), and `post` says it reaches the human owner and to use `send` for another agent.
- Perf re-measure (#106): a perf scenario that misses its budget is re-measured up to 2 times, with
  a 5s pause before each round, and fails (or warns, on a CI machine set to warn only) only if all 3
  measurements miss; one within budget passes it. The log and `$GITHUB_STEP_SUMMARY` list the first value and every re-measure.
  Budgets are unchanged. The perf CI jobs no longer cancel each other (`fail-fast: false`), so the
  ubuntu and macos jobs each report.
- Redaction floor (#102): `notify`, `page` and `resolve --note` now redact only stored secret values
  of 12 bytes or more; a shorter value (it was 4) is no longer replaced in messages. Every such call
  warns once for each stored entry whose non-empty value is shorter than 12 bytes, on stderr or in the `--json`
  `warnings` list. The warning names the entry, never its value or its length. A short entry that is
  a real secret should be rotated to a long random value.
- Hosted mode, only for a bus you built from `main` before this release (v0.3.0 had no hosted
  service): every v0.4.0 command that opens the bus's database (`serve`, `check`, `outbox test`, and
  all `token` and `registry` commands) first upgrades it to schema 8 for good, and an older build then
  refuses it. Before you run any of them:
  - Stop `serve` and anything else that has the database open, Litestream too. Then copy `bus.db`, and
    `bus.db-wal` if it is there. Run no v0.4.0 command on that copy: it would upgrade the copy too.
  - The copy is the only way back. To go back, stop everything again, move `bus.db`, `bus.db-wal` and
    `bus.db-shm` to another folder, put a copy of your copy in their place, and start the older build.
    An old `bus.db` beside a newer `bus.db-wal` can be damaged.
- Hosted MCP contract (`docs/hosted/mcp-contract.md`): documents version 2 of the result shape, which
  adds the error codes `too_many` and `no_allow`. Results stay `"v": 1` until the code that returns
  those two ships (`prefix_not_writer` and `reserved_by` already ship at version 1 with the crew
  message tools). Duet now reaches the bus through a Cloudflare MCP portal: Cloudflare Access checks
  the sign-in, and the portal presents the Duet portal token (prefix `yhq_`, from
  `yo-human-hosted token create-duet`). This replaces the planned OAuth sign-in, which was never
  built. The MCP listener can also be reached through the image's forwarder on a private network. The
  contract also records rules that are not built yet: the `escalate` tool, which will stop a question
  or blocker at time-sensitive; the bus setting Duet's `untrusted` mark from the credential; and
  limits on Duet's `post`, which will allow `digest` only, decide by item kind whether an item needs
  the owner or is only for information, and refuse an `approval`. The decisions behind these are in
  `docs/specs/2026-10-27-hosted-mode-design.md`.
- Hosted MCP schema errors name the field: a call the input schema refuses says which key is
  unknown, missing or of the wrong type (`what: "arguments.<key>"`), lists the tool's properties with
  the required ones marked in `valid`, and says what to do in `fix`. A key is echoed only when it
  matches the property-name shape and a value never is.

### Fixed

- A send or cancel that starts late in a call and hangs until the deadline now counts as a failed
  attempt if it ran for at least half of the time it had, not half of the whole deadline. Before, a
  channel that always hung could be retried without ever reaching the dead letter (the list of sends
  that ran out of retries, which `yo-human status` shows). One given less
  than an eighth of the deadline still spends no attempt (#71).
- `yo-human --version` (#98) now works: as the first word it is `yo-human version`. A build without
  link-time values (a source build, `go install`) names its commit from Go's build info (12 hex
  digits, `-dirty` if modified) instead of `none`, and a `go install module@vX` build reports its
  module version. Release builds are unchanged. `yo-human-hosted version` does the same.
- The MCP serverInfo version (`yo-human mcp` and the hosted bus) and the channels' User-Agent now
  report the same release as `yo-human version`, not the raw link-time value (#98 follow-up).

### Security

- Release binaries, CI and the example hosted image (`deploy/example/Dockerfile`) are built with Go
  1.27.5. It carries the fix for the standard-library vulnerability GO-2026-6859 from 1.27.4 (#52,
  #59) and fixes GO-2026-7038, GO-2026-7049, GO-2026-7051 and GO-2026-7052 (#136). The v0.3.0
  binaries were built with Go 1.27.3 and carry them; replace them, and rebuild any image built from
  an earlier `deploy/example/Dockerfile`: `make hosted-deploy-check` now refuses a golang build stage
  older than 1.27.5.

## [v0.3.0] - 2026-11-04

### Added

- `yo-human channel test <instance> --interruption passive|active|time-sensitive|critical` sends the
  test at that interruption, so a paging level's channel can be checked at the interruption it pages
  with (the default stays `passive`, and its output is unchanged). An interruption the channel type
  cannot send is a usage error (64) naming the ones it can, and nothing is sent. `--json` gains
  `interruption`. Above `passive` on a channel type with incidents (PagerDuty), `--json` also
  carries `dedup_key` and the text prints a `key:` and a `close:` line, because `resolve` cannot
  close what a test opened. Above `passive` is for the owner, at their own terminal; the agent skill
  forbids it.
- `levels --sends`: each level's channels and interruptions, never a destination.
- `docs/paging-guide.md` maps common events (an outage, a decision, a green PR, a vendor incident,
  a release, a finished task) onto the starter levels, with three copyable examples in
  `docs/examples/`. A repolint check holds them to the starter config's level names.
- A page on a paging level (one with a critical send) that is delivered more than 5 minutes after it
  was queued, such as one retried after an outage, has its title prefixed `[queued since HH:MM UTC]`,
  the time it was queued, so a late page does not pass for a fresh one. Resolves, resolve notes and
  levels with no critical send are not marked. A page held for quiet hours counts from the end of the
  hold.

### Fixed

- `config check` and `page --check` now refuse an empty `shim.default.ask` or `shim.low.ask` under a
  level that needs an ask (exit 78), as a real `page` already did, so a config that passes both
  checks no longer fails on its first page (#39). An ask of only whitespace or control characters
  counts as empty. Only those two commands refuse it: `notify`, `flush`, `status` and the other
  commands are unaffected.
- Bark: a 400 answer, when `device_key` is 64 hexadecimal characters (the shape of an APNs device
  token, not a Bark key), now carries a hint to use the key from the Bark app's server URL. The hint
  names the shape only, never the value (#41).

## [v0.2.0] - 2026-11-02

### Added

- `yo-human page --check` prints the shim's level, ask and sends for `page` and `page --low`, and the
  agent, without sending anything, so a host can see the mapping before it migrates.
- `yo-human page version` and `page help` (any case, with or without `--low`) are usage errors (64)
  and send nothing, as `page --version` and `-v` already were; `page -- version` sends that word as
  the summary on purpose.
- `yo-human page` refuses a page flag typed after the summary (`page "test" --check`,
  `page x --low`) with a usage error (64), instead of paging with the flag as the details;
  `page -- x --check` still sends that text on purpose.

### Changed

- `yo-human page --resolve <key>` no longer answers `noop` for a key yo-human holds no open incident
  for: it resolves the alert on the instances a record lists, on a single other project's incident
  (only when no `YO_HUMAN_PROJECT` is set), or on every resolving instance of the shim level (with
  the project's namespaced key when a project is set, the bare key when not), so a key past
  `incident_ttl` is closed in PagerDuty. An alert the old script opened with a bare key is closed
  only when the resolve runs with `YO_HUMAN_PROJECT` unset; with a project set, only the project's
  own namespaced key is resolved, so resolve a pre-cutover alert from a shell with it unset. A key
  already closed is re-sent only to channels that can resolve, with no new ntfy note. A key written
  in yo-human's internal provider-key form is refused (64).
- A send whose request went out but whose answer never came (a timeout, or on Bark a 2xx reply cut
  off) is no longer retried on ntfy or Bark below a paging level (a level with a critical send), so
  a push the server already delivered is not delivered twice. The channel is reported `sent`, with
  `unconfirmed` in `--json` and `log.jsonl` and a note in the text. Paging levels, PagerDuty, and
  failures before the request went out retry as before.
- Bark: an error answer whose body breaks off is classified by its status, as a whole error answer
  is. A 5xx, 408 or 429 is still retried; any other 4xx, which was retried before, is now refused.

## [v0.1.1] - 2026-10-31

### Added

- Bark: optional `username` and `password` secrets on a bark channel. yo-human sends them as
  HTTP basic auth on every push, for a self-hosted bark-server that requires it. Set both or
  neither; one alone is refused with exit 78. A 418 or 401 answer now says the server wants basic
  auth or rejected it.

### Fixed

- `yo-human config init` checks that the starter log path can be written into the config before
  it asks the human to approve a `--config` write and before it creates any directory, and it
  refuses with exit 74.

## [v0.1.0] - 2026-10-30

M1, the first usable release: an agent can reach its human from the command line. This also ships
the M0 scaffold.

### Added

- `yo-human notify`: sends a message to the human through the configured channels, with a
  deadline, deduplication by key, up to three actions and http(s) links, quiet hours, and a
  retry queue. The first stdout line is always `RESULT <status> <id>`; `--json` prints the same
  as a versioned object. Exit codes: 0 done, 64 usage, 69 failed, 70 internal, 74 store I/O,
  75 queued, 78 config. A level sends through every channel that can be built; one that cannot
  (a missing secret) is reported `skipped`, with exit 78 once nothing else is pending. A louder
  repeat, or a reminder, replaces the copy still held for quiet hours, so the human is paged once.
- `yo-human resolve`: closes an incident. It first cancels everything still pending for it
  (queued and held sends, and messages ntfy holds for later), closes the alert on channels that
  can (PagerDuty), and sends a passive "resolved" note to the others the incident reached. A
  cancel or a PagerDuty close that is queued for another try exits 75 with `next`; one refused
  for good exits 69.
- `yo-human flush`: sends what the retry queue holds that is due.
- `yo-human status`: shows incidents and the queue (`RESULT ok`).
- `yo-human page`: the drop-in shim for the old paging script, keeping its arguments
  (`[--low] "<summary>" [details] [dedup-key]` and `--resolve <dedup-key>`), mapped onto levels by
  the config's `shim:` block. `yo-human levels` and `yo-human channel test`.
- `yo-human --help`, `-h` and `help` (also after a command) print the usage and exit 0.
- Config in layers, the closest winning (system, user, project), with trusted project files;
  `yo-human config check|init|schema` and a starter config; `yo-human secret set` for secrets kept in a
  0600 file; `yo-human config trust` for project config files.
- Channels: ntfy, Bark and PagerDuty.
- Security (task 16 review): `config trust` and `secret set` are the human's, confirmed by typing
  `yes` at the controlling terminal (the human's own scripts may set an environment variable,
  audited in `log.jsonl`); a `--config` file outside `$XDG_CONFIG_HOME/yo-human/` needs the
  human's trust and may not define a log channel; incidents are namespaced by project
  (`resolve --project`, `status --project|--all`); the page shim's default key gains a random
  suffix; `--body-file` takes a regular file outside the config and secrets, and stored secret
  values are redacted from messages; project files must be the user's alone and the search stops
  at `HOME`; `HOME` (or absolute XDG directories) is required; log paths must be absolute;
  `--project`/`--agent` are at most 64 characters; the trust display shows every setting,
  escaped. Round 2: with `YO_HUMAN_PROJECT` set, another project is out of reach; providers see
  `<len>:<project>/<key>`; `config init --config` is the human's; `--body-file` stays inside the
  project. Round 3: flags go after the command. See the spec's amendments 13 to 31.
- The incident lock is waited for only until the call's deadline. A keyed notify that cannot
  check its incident in time waits in the queue for a flush (exit 75), and a resolve says to run
  again. See the spec's amendments 32 onwards.
- An agent skill with setup pages for each channel.
- Release tooling: goreleaser builds linux and darwin on amd64 and arm64 (static, `-trimpath`)
  with a sha256 `checksums.txt`, run by a tag-triggered workflow that fails on any
  `govulncheck` finding and checks the archives; `make release-check` verifies a snapshot build.
- M0 scaffold: Go module and `yo-human version` CLI skeleton, `make` targets
  (`build smoke test lint lint-rules-test tools hooks workflows cover floors perf secrets
  secrets-test vuln ci ci-base`; M1 adds `e2e nohooks nodeps scripts-test release-check`),
  GitHub Actions CI on hosted runners, workflow lint,
  repo size and complexity lint rules, per-package coverage floors,
  performance budgets, gitleaks secret scan, and `docs/tdd/` RED records.
- Repo docs and templates: MIT license, security policy, contributing guide,
  CODEOWNERS, pull request template and task and decision issue forms.

### Changed

- README rewritten for new readers: why yo-human exists, the planned M1 CLI
  (marked as not shipped), a message-path diagram, build-from-source steps and
  the milestone roadmap. Theme-aware banner in `docs/assets/`.

[Unreleased]: https://github.com/Exploded-views/yo-human/compare/v0.4.0...HEAD
[v0.4.0]: https://github.com/Exploded-views/yo-human/compare/v0.3.0...v0.4.0
[v0.3.0]: https://github.com/Exploded-views/yo-human/compare/v0.2.0...v0.3.0
[v0.2.0]: https://github.com/Exploded-views/yo-human/compare/v0.1.1...v0.2.0
[v0.1.1]: https://github.com/Exploded-views/yo-human/compare/v0.1.0...v0.1.1
[v0.1.0]: https://github.com/Exploded-views/yo-human/releases/tag/v0.1.0
