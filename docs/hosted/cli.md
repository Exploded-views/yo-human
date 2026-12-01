# The CLI's hosted target

`yo-human post`, `answers`, `item`, `reply` and `call` talk to the hosted bus. They are one Bash line each, so a script, a hook or any running agent session can post to the bus and read it back without an MCP client. Each needs `--hosted` (the only target these commands have; without it they exit 64 with "only the hosted target exists for <cmd>; pass --hosted"). They are machine commands: stdout is the tool's result as one line of JSON, always, and there is no text form.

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
| `reply` | `reply` | `--thread <id>`, `--body`, `--severity`, `--urgency` |
| `call <tool>` | any node tool | `--args-json <object>` or `--args-file <path>`, sent as written; an argument that is not a JSON object exits 64 |

The flags are the bus's field names with `_` written as `-`. A flag you leave out is not sent. `--action` is the one exception: the bus refuses a post with no action, so `post` sends `none` when `--kind` is not `approval` and you gave no `--action`. `--detail`, `--detail-file`, `--args-json` and `--args-file` follow the notify command's body rules: `-` reads stdin, a file must be a regular file inside the working directory or the project, and the text is at most 16 KiB.

`call` reaches tools the CLI has no flags for yet. Their names and arguments are the bus's (see [the MCP contract](mcp-contract.md)); the CLI does not check them.

## Where the url and the token come from

| | First | Then |
| - | - | - |
| Bus url | `YH_BUS_URL` | `hosted.url` in the system or user config, or a `--config` file in the user config directory |
| Token | `YH_BUS_TOKEN` | the secrets-file entry `yh-bus-token` (`yo-human secret set yh-bus-token`, value piped on stdin) |

A project file cannot set `hosted.url`, trusted or not, and neither can a `--config` file outside the user config directory: the CLI sends the token to that host, and a repo must not choose where it goes. Such a file makes every command that reads the config exit 78. The url must be `https`; plain `http` works only for a loopback host such as `http://127.0.0.1:8443`. The token is never printed, logged or put in an error.

## Exit codes

| Exit | When | What to do |
| - | - | - |
| 0 | The bus answered; stdout is its result | Carry on |
| 64 | Usage, or the bus's `invalid` | Fix the call |
| 69 | The bus refused (`forbidden`, `excluded_action`, `standing`, `not_approvable`, `not_found`, `unknown_tool`, and any code this CLI does not know), or it cannot be reached (`unreachable`, including an HTTP error such as 401) | Do not retry the same call |
| 70 | The bus's `internal`, an answer that was not the MCP shape (`protocol`), or no answer in time (`timeout`) | A post may have committed: retry with the same `--handle`, then tell the owner |
| 78 | No url or no token, or a url the CLI refuses | Tell the human |

Problems go to stderr in the usual `error:`, `valid:`, `fix:` lines, or as the one JSON object on stdout with `--json`. A bus error code other than `invalid` and `internal` is printed by name (`bus stale_revision: ...`), so a code the bus adds later needs no CLI change.

The request timeout is 10 seconds, and `answers` (or a `call` that sets `wait_seconds`) adds its wait.
