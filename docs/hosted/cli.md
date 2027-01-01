# The CLI's hosted target

`yo-human post`, `answers`, `item`, `reply`, `call` and the crew commands `send`, `inbox` and `thread` talk to the hosted bus. They are one Bash line each, so a script, a hook or any running agent session can post to the bus and read it back without an MCP client. Each needs `--hosted` (the only target these commands have; without it they exit 64 with "only the hosted target exists for <cmd>; pass --hosted"). They are machine commands: stdout is the tool's result as one line of JSON, always, and there is no text form.

```sh
export YH_BUS_URL=https://bus.example.com
export YH_BUS_TOKEN=yhn_...            # a node token: yo-human-hosted token create

yo-human post --hosted --handle deploy-42 --kind question --severity normal --urgency digest \
  --title "Deploy 42 is ready; ship it?" --summary "All checks green."
# {"v":1,"item":{"id":"...","handle":"deploy-42",...},"outcome":"created"}

yo-human answers --hosted --since 0 --wait 20     # wait up to 20 seconds for news
yo-human item --hosted <id>                       # the item, its thread, the decision
yo-human reply --hosted --thread <id> --body "Shipped." --severity low --urgency digest
yo-human call --hosted answers --args-json '{"since":7}'   # any node tool, by name
```

## Always set `--handle`

`post` requires `--handle`. A post that times out may still have committed, and the bus treats a post with the same handle and the same content as `unchanged`, so retrying it is safe. A post with no handle is not idempotent, and a retry would post it twice. A changed repost under the same handle is a new revision of the same item.

## Commands

| Command | Tool | Flags |
| - | - | - |
| `post` | `post` | `--handle` (required), `--kind`, `--severity`, `--urgency`, `--title`, `--summary`, `--detail` or `--detail-file`, `--to`, `--required-action`, `--link`, `--repo`, `--ref`, `--action` |
| `answers` | `answers` | `--since N` (0 or more), `--wait S` (0 to 25 seconds) |
| `item <id>` | `item` | none |
| `reply` | `reply` | `--thread <id>`, `--body` or `--body-file` (`-` reads stdin), `--severity`, `--urgency` |
| `call <tool>` | any node tool | `--args-json <object>` or `--args-file <path>`, sent as written; an argument that is not a JSON object exits 64; `--args-file` must be inside the working directory or the project, else pass `--args-json` inline or with `-` (stdin) |

The flags are the bus's field names with `_` written as `-`. A flag you leave out is not sent. `--action` is the one exception: the bus refuses a post with no action, so `post` sends `none` when `--kind` is not `approval` and you gave no `--action`. `--detail`, `--detail-file`, `--args-json` and `--args-file` follow the notify command's body rules: `-` reads stdin, a file must be a regular file inside the working directory or the project, and the text is at most 16 KiB.

`call` reaches tools the CLI has no flags for yet. It reaches whatever the named tool reaches, so it is not a neutral path: `call --hosted post` reaches the human owner just as `post` does, and `call --hosted send` messages a crewmate just as `send` does. The tools' names and arguments are the bus's (see [the MCP contract](mcp-contract.md)); the CLI does not check them.

## Crew messages

`send`, `inbox` and `thread` reach the bus's crew message tools ([the contract](mcp-contract.md), "Crew messages"), so a session answers its crewmates with one Bash line. They are off unless the bus runs with `YH_CREW_TOOLS=on` (else the bus says `unknown_tool`, exit 69). With a crew's shared token, `send` and `inbox` must name their session: `--as <session>`, else the environment variable `YH_BUS_SESSION` (an empty `--as` is refused with exit 64; leave it out to use the variable); with neither, the bus refuses them and they exit 64. The name is not a secret. With a session token they need neither (see [Session tokens](#session-tokens)). `thread` names no session.

```sh
export YH_BUS_SESSION=me
yo-human send --hosted --kind info --id me-1 --rev 1 --to lead --needs none --body "Build is green."
yo-human inbox --hosted --wait 25                     # wait up to 25 seconds for news
yo-human inbox --hosted --ack 12                      # move the cursor: 12 is the `next` a read printed
yo-human send --hosted --kind ack --re lead-3@1 --body "On it."   # a short kind: --re, no --id or --rev
yo-human thread --hosted --id lead-3                  # the message, its replies and its state
yo-human thread --hosted --scope repo#1               # the roots of a scope
```

| Command | Tool | Flags |
| - | - | - |
| `send` | `send` (`writer` is the session; `--as` and `YH_BUS_SESSION` are optional with a session token, which names it) | `--kind` (required by the bus), `--id`, `--rev N`, `--to`, `--scope`, `--needs owner\|none`, `--class D\|G`, `--due`, `--eta`, `--re id@rev`, `--dep`, `--sup id@rev`, `--model`, `--by`, `--via`, `--body` or `--body-file`, `--detail` or `--detail-file` |
| `inbox` | `inbox` (`reader` is the session; `--as` and `YH_BUS_SESSION` are optional with a session token, which names it) | `--since N`, `--ack N`, `--wait S` (0 to 25 seconds), `--kinds k1,k2` (sent as a list; spaces around each kind are trimmed, and an empty kind, as in `task,,ask`, exits 64; `--kinds ""` or no `--kinds` means every kind), `--scope` |
| `thread` | `thread` | exactly one of `--id` and `--scope` (else exit 64) |

The flags are the contract's argument names with `_` written as `-`, and a flag you leave out is not sent. The CLI checks only what it must (`--rev` is an integer, `--wait` is 0 to 25, `thread` takes one of `--id` and `--scope`); the bus checks the rest, such as which fields a kind needs and the id's format, and its `invalid` names the field. `--body` is one line on the bus; `--detail` may have lines. `--body`, `--detail` and their file forms follow the same rules as `reply`'s body. A refused write has the bus's own codes, all exit 69: `forbidden`, `prefix_not_writer`, `reserved_by`, `not_found` and `stale_revision`, whose `valid:` line names the current rev. Resending a message with the same `--id` and `--rev` and the same content is safe (`unchanged`), so retry a timed-out send as it was.

## Session tokens

The operator mints a token for one registered session with `yo-human-hosted token create --session S [--name N]` (the name defaults to S; the crew comes from the registry, so `--swarm` is a usage error with `--session`). It prints the token once and only the token. A session with a live token is refused, and the fix is `token rotate --session S`, which revokes the live token and prints a new one under the same name in one step. Two rotates close together leave only the second token live, so the first caller holds a token that is already revoked. A session that is not registered is refused, and the fix is `registry set`; if its registry row was gone and is made again, its old token is revoked, so create a new one. With a session token, a relayed `ack`, `nack`, `blocked`, `done` or `revoke` (`--by` another session with `--via`) is stored but changes no state. `token list` shows a SESSION column: the bound session, or `-` for a crew token. With a session token, `send` and `inbox` need no `--as` and no `YH_BUS_SESSION`: the CLI sends no writer or reader and the bus uses the token's session. An explicit empty `--as ""` is still a usage error (exit 64). A flag of `token create` that is given but empty is refused, so an unset shell variable cannot turn a session token into a crew token.

A bus that runs with `YH_CREW_SESSION_TOKENS=required` (the default is `optional`) refuses a crew token on `send`, `inbox` and `thread` with `forbidden` (exit 69): use a session token. The other commands still take a crew token.

## Where the url and the token come from

| | First | Then |
| - | - | - |
| Bus url | `YH_BUS_URL` | `hosted.url` in the system or user config, or a `--config` file in the user config directory |
| Token | `YH_BUS_TOKEN` | the secrets-file entry `yh-bus-token` (`yo-human secret set yh-bus-token`, value piped on stdin), only with a url from the config |

A project file cannot have a `hosted` block at all, trusted or not, and neither can a `--config` file outside the user config directory (an empty block would blank the user's url): the CLI sends the token to that host, and a repo must not choose where it goes. Such a file makes every command that reads the config exit 78. The url must be `https`; plain `http` works only for a loopback host such as `http://127.0.0.1:8443`. The token is never printed, logged or put in an error.

## Exit codes

| Exit | When | What to do |
| - | - | - |
| 0 | The bus answered; stdout is its result | Carry on |
| 64 | Usage, or the bus's `invalid` | Fix the call |
| 69 | The bus refused (`forbidden`, `excluded_action`, `standing`, `not_approvable`, `not_found`, `unknown_tool`, and any code this CLI does not know) | Do not retry the same call |
| 69 | The bus cannot be reached (`unreachable`: a dial or TLS failure, or an HTTP error such as 404 or 502) | Retry later. A post or a send may have committed: retry a post with the same `--handle`, a send as it was (same `--id`/`--rev`, or `--kind`/`--re`, and the same content); a reply may have been stored, so check the thread before resending (stderr says so). A read has nothing to check |
| 70 | The bus's `internal`, an answer that was not the MCP shape (`protocol`), or no answer in time (`timeout`) | A post or a send may have committed: retry a post with the same `--handle`, a send as it was (same `--id`/`--rev`, or `--kind`/`--re`, and the same content); a reply may have been stored, so check the thread before resending. Then tell the owner |
| 78 | No url or no token, a url the CLI refuses, or the bus refused the token (`unauthorized`: HTTP 401 or 403; nothing was posted) | Tell the human: a retry cannot succeed until they issue a fresh token |

Problems go to stderr in the usual `error:`, `valid:`, `fix:` lines, or as the one JSON object on stdout with `--json`. A bus error code other than `invalid` and `internal` is printed by name (`bus stale_revision: ...`), so a code the bus adds later needs no CLI change.

## Timeout

Every hosted command takes `--timeout <duration>`, from `1s` to `60s` (anything else exits 64), default `8s`. `answers --wait` and `inbox --wait` (or a `call` that sets `wait_seconds`) add their wait on top. For hooks, set `--timeout` below the hook's own timeout: a hook that is killed first never sees the `timeout` problem and its retry advice. The default of 8 seconds fits inside Claude Code's 10 second hook timeout for a plain call; an `answers --wait` does not, so do not wait in a hook.

The url and the token are paired by where they come from. A url from `YH_BUS_URL` takes only a token from `YH_BUS_TOKEN`: with the url set and the token not, the command exits 78 and sends nothing, so a process that can run yo-human cannot aim the stored token at a host of its choosing. The stored token goes only to `hosted.url` from your system or user config. What the bus says back is scrubbed of the token before it is printed.
