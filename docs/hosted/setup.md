# Deploy your own bus on Fly

This sets up one `yo-human-hosted` instance on Fly.io for your own agents and your own Duet. It follows the example in `deploy/example/`, which holds only placeholders: nothing in this repository is deployed for you, and every host and name below is a placeholder you replace. To run one on a single Mac instead, see [local.md](local.md).

How it hangs together:

- Two listeners run in one machine. The approval listener is the only port the platform routes to; the example `fly.toml` sets it to `:8080` (its default is loopback, `127.0.0.1:8082`). The MCP listener (`127.0.0.1:8081`) is loopback only, and a Cloudflare Tunnel connector (`cloudflared`) in the same machine is the only way to it.
- Litestream replicates the database (`/data/bus.db`, on the volume) to your object storage, and restores it at start when the volume is empty.
- Secrets reach the machine only through `fly secrets import`, piped from `op read`. They are never in `fly.toml`, a file or the screen, and a shell variable holds one only inside the import function in step 4.

Two parts of the stack are not built yet: Duet cannot connect until the OAuth task, and there is no approval page until the passkey tasks. A deploy now gives you the node side (tokens, `post`, `answers`), Bark nudges and the checks below. The GitHub values are required at start and nothing reads them yet.

## Inputs

Export each one in your shell before you start. A `op://` reference names a field in your password manager; the value is read only inside the import function in step 4, which holds it in a shell variable for an instant and pipes it into `fly secrets import`.

- `FLY_CONFIG_DIR="<a directory outside the checkout>"` — holds your filled-in copy of `fly.toml`, so a real name is never committed
- `APP="<app>"` — the Fly app name
- `REGION="<region>"` — the Fly region for the volume and the machine, such as one near you
- `MCP_HOST="<mcp-host>"` — the host agents and Duet use for MCP, such as `bus.example.com`, served only through the tunnel
- `APPROVE_HOST="<approve-host>"` — the approval page's exact host, such as `approve.example.com`: a different host from `MCP_HOST`, never the registrable parent domain
- `OWNER_GITHUB_ID="<numeric github user id>"` — your own numeric GitHub user id (shown by the GitHub API's user endpoint for your login): whoever has this id becomes the owner, so never leave a guess here
- `BARK_URL="<https://bark-host>"` — your Bark server's base URL, an absolute `https` URL; leave Bark out entirely by skipping every Bark step
- `GITHUB_SECRET_REF="op://<vault>/<item>/<field>"` — the GitHub OAuth App's client secret
- `BARK_USER_REF="op://<vault>/<item>/<field>"` — the Bark server's basic-auth user
- `BARK_PASSWORD_REF="op://<vault>/<item>/<field>"` — the Bark server's basic-auth password
- `BARK_KEY_REF="op://<vault>/<item>/<field>"` — your Bark device key
- `TUNNEL_TOKEN_REF="op://<vault>/<item>/<field>"` — the Cloudflare Tunnel's token
- `REPLICA_KEY_ID_REF="op://<vault>/<item>/<field>"` — the object storage access key id for Litestream
- `REPLICA_SECRET_REF="op://<vault>/<item>/<field>"` — the object storage secret access key for Litestream
- `BUCKET="<bucket>"` — the object storage bucket Litestream replicates to
- `STORAGE_ENDPOINT="<endpoint>"` — that provider's S3 endpoint URL
- `STORAGE_REGION="<storage region>"` — that provider's region name (not the Fly region)
- `GITHUB_CLIENT_ID="<client id>"` — the GitHub OAuth App's client id (not secret)
- `NODE_NAME="<a node name>"` — the first node's name: lowercase letters, digits and hyphens
- `CREW="<a crew name>"` — the crew (swarm) that node belongs to: lowercase letters, digits and hyphens

## Already set

- You have a clone of this repository, and `make build` works in it.
- `fly` (flyctl) is installed and signed in to the account that will own `$APP`.
- `op` is signed in, and the secrets above are saved as fields in your password manager.
- You have a Cloudflare account with the zone that holds `$MCP_HOST` and `$APPROVE_HOST`.
- You have a GitHub account, and (for Bark) a running Bark server with the app registered on your phone.
- You are in the repository root for every command below.

## Steps

1. **Create the app and the volume.** Copy the example `fly.toml` out of the checkout and fill in its placeholders (`<app>`, `<region>`, `<mcp-host>`, `<approve-host>`, `<owner-github-id>`, `<github-client-id>`) with the values above (`<github-client-id>` is `$GITHUB_CLIENT_ID`):

   ```sh
   mkdir -p "$FLY_CONFIG_DIR"
   cp deploy/example/fly.toml "$FLY_CONFIG_DIR/fly.toml"
   fly apps create "$APP"
   fly volumes create bus_data --app "$APP" --region "$REGION" --size 1
   ```

   The image runs as uid 65532 and a new volume is owned by root, so the server could not create its database and the machine would crash-loop on its first boot. Change the owner once, from a throwaway machine with the volume mounted. The helper image must run as root (many minimal images do not), it must be pinned by digest and trusted, and it must be run now, before any secret is set in step 4: a machine in the app receives the app's secrets. It needs `chown`. The flags here are an example, to be checked: see `fly machine run --help` for those in your flyctl version.

   ```sh
   fly machine run "<a small image with chown, by digest>" --app "$APP" --region "$REGION" \
     --volume bus_data:/data --entrypoint chown --rm -- -R 65532:65532 /data
   ```

   On start the entrypoint tightens `/data` to 0700 when the machine's user owns it, and `serve` refuses a data directory looser than 0700. If the volume is owned by another uid, chown it as above.

2. **Object storage for Litestream.** Create a bucket and an access key limited to it, at any S3-compatible provider. Never edit the tracked `deploy/example/litestream.yml` with real names: copy it into your private directory with `cp deploy/example/litestream.yml "$FLY_CONFIG_DIR/litestream.yml"` and edit the copy, replacing `<bucket>` with `$BUCKET`, `<region>` with `$STORAGE_REGION` and `<endpoint>` with `$STORAGE_ENDPOINT`. The image copies the file at `deploy/example/litestream.yml` to `/etc/litestream.yml`, so step 5 deploys from a scratch copy of the tree with your copy placed at that path; the checked-in file stays placeholders. The access key id and secret are not in the file: they are the secrets `LITESTREAM_ACCESS_KEY_ID` and `LITESTREAM_SECRET_ACCESS_KEY`, set in step 4.

3. **A GitHub OAuth App.** In GitHub's developer settings create an OAuth App whose callback URL is `https://$MCP_HOST/oauth/github/callback`. Put its client id in your `fly.toml` as `YH_GITHUB_CLIENT_ID`, and save its client secret in the password manager field that `$GITHUB_SECRET_REF` names. Put `$OWNER_GITHUB_ID` in `fly.toml` as `YH_OWNER_GITHUB_ID`, and `https://$MCP_HOST` as `YH_PUBLIC_URL`. `YH_WEBAUTHN_RP_ID` is `$APPROVE_HOST` and `YH_APPROVE_ORIGIN` is `https://$APPROVE_HOST`.

4. **Secrets, piped from `op read` into `fly secrets import`.** Each value goes straight from your password manager into the import: nothing is echoed or written to a file. `--stage` keeps them for the deploy in step 5 (to be checked: see `fly secrets import --help` for the flag in your flyctl version). Without it, an import restarts the machines at once. One function does the import, and you call it once per secret. `op read -n` drops the trailing newline. The function fails on an `op` error or an empty value, before `fly` runs, so an empty `NAME=` is never imported. The value is held in a variable only inside the function, local to it, and never printed or written to a file. **Run this step with shell tracing off** (`set +x`; in zsh `unsetopt xtrace`): with `set -x` on, the shell prints both the `op read` result and the `printf` line, secret included.

   ```sh
   import_secret() { # NAME REF
     local v r
     v=$(op read -n "$2") && [ -n "$v" ] || { echo "import_secret: $1 could not be read" >&2; return 1; }
     printf '%s=%s\n' "$1" "$v" | fly secrets import --stage --app "$APP"
     r=$?
     return $r
   }

   import_secret YH_GITHUB_CLIENT_SECRET "$GITHUB_SECRET_REF" || echo "stop: fix it, then rerun this line"
   import_secret TUNNEL_TOKEN "$TUNNEL_TOKEN_REF" || echo "stop: fix it, then rerun this line"
   import_secret LITESTREAM_ACCESS_KEY_ID "$REPLICA_KEY_ID_REF" || echo "stop: fix it, then rerun this line"
   import_secret LITESTREAM_SECRET_ACCESS_KEY "$REPLICA_SECRET_REF" || echo "stop: fix it, then rerun this line"
   ```

   **Bark takes all four of `YH_BARK_URL`, `YH_BARK_USER`, `YH_BARK_PASSWORD` and `YH_BARK_DEVICE_KEY`, or none.** `serve` refuses a partial set and exits 78. `fly secrets import` and `fly secrets set` restart the machines unless the secrets are staged, so setting the three secrets without `--stage` would boot `serve` with a partial set and crash-loop it. In this order:

   1. Stage the three secrets with the same function:

      ```sh
      import_secret YH_BARK_USER "$BARK_USER_REF" || echo "stop: fix it, then rerun this line"
      import_secret YH_BARK_PASSWORD "$BARK_PASSWORD_REF" || echo "stop: fix it, then rerun this line"
      import_secret YH_BARK_DEVICE_KEY "$BARK_KEY_REF" || echo "stop: fix it, then rerun this line"
      ```

   2. Add `YH_BARK_URL = '<value of $BARK_URL>'` (the literal URL) under `[env]` in `$FLY_CONFIG_DIR/fly.toml`. It must be an absolute `https` URL.
   3. Deploy once, in step 5.

   With Bark in place, `serve` sends quiet nudges, and Duet's replies in a thread on an item addressed to you push to your phone too (`YH_DUET_REPLY_PUSH`, default `on`; set it to `off` under `[env]` to stop only those pushes). To run without push, set none of the four.

5. **A tunnel for the MCP host, the approval host's address, and the deploy.**
   - In Cloudflare Zero Trust create a tunnel and a public hostname for `$MCP_HOST` whose service is `http://127.0.0.1:8081` (the address, not `localhost`), and end its ingress with a catch-all, `http_status:404`. Its token is `TUNNEL_TOKEN`, set in step 4. The connector runs in the machine, started by the image's entrypoint, which refuses to start without it (exit 78). The tunnel is the default and what this guide sets up. A platform whose own network is the way in can run without it (`YH_TUNNEL=off`, which needs `YH_OVERLAY_FORWARD` and no `TUNNEL_TOKEN`): see "Behind the homelab MCP portal" in [local.md](local.md). Leave `YH_TUNNEL` unset here.
   - `$APPROVE_HOST` does not go through Cloudflare. Its DNS records are DNS only (not proxied): Cloudflare would terminate TLS and could serve a page whose text differs from what the passkey signs. The platform's own certificate serves it: `fly certs add "$APPROVE_HOST" --app "$APP"`.
   - Allocate a shared IPv4 and the IPv6 address the platform assigns, then point `$APPROVE_HOST`'s A and AAAA records at them (DNS only):

     ```sh
     fly ips allocate-v4 --shared --app "$APP"
     fly ips allocate-v6 --app "$APP"
     ```

   - **Pre-deploy check: the restore drill.** `make hosted-drill` proves, on this machine, that a database replicated by Litestream comes back whole. It builds both binaries, runs the server under `litestream replicate` onto a directory, posts 3 items, waits until Litestream has written its first file to the replica, stops the server, deletes the database, restores it with the production flags (`-if-db-not-exists -if-replica-exists`, through a config shaped like `deploy/example/litestream.yml`), and expects `yo-human-hosted check` to report integrity ok and 3 items. It needs Litestream 0.5.17 (the version the image carries) on your `PATH` and exits 2 without it, and it never exits 0 without a real restore. It touches nothing outside a temp directory and loopback, so it does not test your bucket: the first deploy does that.
     ```sh
     make hosted-drill
     ```

   - Deploy from a scratch copy of the committed tree that holds your private `litestream.yml` from step 2, never from the repository root: the root's `deploy/example/litestream.yml` still has placeholders, and the image would restore from `<bucket>` and crash-loop. Run it from the repository root, so `git archive` finds the tree:

     ```sh
     ctx=$(mktemp -d)
     git archive HEAD | tar -x -C "$ctx"
     cp "$FLY_CONFIG_DIR/litestream.yml" "$ctx/deploy/example/litestream.yml"
     (cd "$ctx" && fly deploy --app "$APP" --config "$FLY_CONFIG_DIR/fly.toml" --dockerfile deploy/example/Dockerfile)
     rm -rf "$ctx"
     ```

   The build context is that scratch copy, because the Dockerfile copies `deploy/example/entrypoint.sh` and `deploy/example/litestream.yml` from the context's root. It holds only committed files plus your own `litestream.yml`; it has no secrets, since those are staged in the app. When the machine is up, `fly logs --app "$APP"` should show Litestream replicating and the tunnel connected; it prints no secret.

6. **Check the routes.** The route check proves the MCP listener is reachable only through the tunnel. Pass every address `fly ips list` shows, the IPv4 and the IPv6, each with its own `--ip`:

   ```sh
   fly ips list --app "$APP"
   sh scripts/hosted_route_check.sh --ip "<the IPv4 from the list>" --ip "<the IPv6 from the list>" "$MCP_HOST" "$APPROVE_HOST" "https://$MCP_HOST"
   ```

   It prints nothing and exits 0 when every rule holds, and one `FAIL RULE URL ADDRESS` line per failure (exit 1). It never prints a response body. For each address it checks that:
   - `https://$MCP_HOST/mcp` and the protected-resource metadata path, sent straight to the address, fail certificate verification or get 404 (any other curl failure fails: a wrong address, a refusal or a timeout proves nothing);
   - the same two URLs with certificate checks off get neither a 2xx nor a 401, and the probe itself must not fail, except by a TLS refusal;
   - a request to `https://$APPROVE_HOST/mcp` with `Host: $MCP_HOST` gets 404.

   Once, through the tunnel, it checks that `/approve/x` and `/passkey/enrol` get 404, that `/mcp` with no token gets 401 with the resource metadata header, and that `https://$APPROVE_HOST/healthz` gets 200.

7. **Mint node tokens.** A node is one agent session's identity, scoped to a crew. The token is printed once, and only the token: pipe it straight into your password manager and never paste it into a file or a chat. Run it as the image's user, so no root-owned file lands in `/data`. The Dockerfile names that user only by number (`USER 65532:65532`), and `fly ssh console --user` may want a user name, not a number. The base image's name for 65532 is probably `nonroot`, but that is not verified: check `fly ssh console --help` and try the form your flyctl takes. This whole invocation is to be verified in the first drill, including that `-C` output carries no banner. One function runs it, for every `token` subcommand:

   ```sh
   bus_token() { # token subcommand and its flags
     fly ssh console --app "$APP" --user "<65532 or nonroot, as checked>" -C "/app/yo-human-hosted token $* --db /data/bus.db"
   }
   bus_token create --name "$NODE_NAME" --swarm "$CREW" | tr -d '\r' | <password manager's store command>
   ```

   The output of `create` goes straight into the password manager: it must hold only the token (the `tr` strips any `\r`), so check the stored value is one line with nothing else, by its length and not by printing it. If anything else is in it, discard it and revoke that token. An agent connects to `https://$MCP_HOST/mcp` with `Authorization: Bearer <its node token>`. `bus_token list` shows names and a short prefix, and `bus_token revoke --name "$NODE_NAME"` ends one.

## Settings and their defaults

Everything below is read from the environment at start. A wrong value makes `serve` exit 78 and name the variable, never the value. The first block has no default and must be set. Set non-secret values under `[env]` in `fly.toml` and secrets with `fly secrets import`; a default you do not set needs no line at all.

A setting that is there but empty counts as not set, with three exceptions, because an unset variable in a deployment must not open something by accident: `YH_WALLED_SWARMS`, `YH_CREW_SESSION_TOKENS` and `YH_DB_PATH`. If one of these is there but empty, `serve` stops with exit 78 (for `YH_DB_PATH`, so does every admin command that would use it). For the default, leave the line out.

When it starts, `serve` says how many crews are walled (`walled crews: 2`, the number only) and, if there was no database, or only an empty file, that it made a new, empty one. Look at both after every deploy: a number you do not expect, or a new database on a bus that had one, means a wrong setting.

| Variable | Value | Why |
| - | - | - |
| `YH_PUBLIC_URL` | `https://$MCP_HOST` (required) | The address agents and OAuth clients use. Its host must differ from the approval origin's. |
| `YH_OWNER_GITHUB_ID` | `$OWNER_GITHUB_ID` (required) | The one GitHub account that can become the owner. |
| `YH_GITHUB_CLIENT_ID` | (required) | The OAuth App from step 3. |
| `YH_GITHUB_CLIENT_SECRET` | (required, secret) | Piped in step 4; never in `fly.toml`. |
| `YH_WEBAUTHN_RP_ID` | `$APPROVE_HOST` (required) | The exact approval host, never the registrable parent: a passkey scoped to the parent would work on every sibling host. It must match the approval origin's host. |
| `YH_APPROVE_ORIGIN` | `https://$APPROVE_HOST` (required) | The only origin a passkey assertion is accepted from. |
| `YH_DB_PATH` | `/data/bus.db` | On the volume, and the path `litestream.yml` and the entrypoint replicate and restore. There but empty, or only blanks or quotes, is refused, and so is a path with a quote or white space at an end. If the bus has run with such a path before, its data is under the odd name: follow the steps in the CHANGELOG before you change the setting. |
| `YH_LISTEN_MCP` | `127.0.0.1:8081` | Loopback only, so the one way in is the tunnel in the same machine. `serve` refuses any other address. |
| `YH_LISTEN_APPROVE` | `127.0.0.1:8082` | The only port the platform's proxy routes to. The default is loopback, so a deployment behind a proxy must set it (the example `fly.toml` sets `:8080`). It must differ from the MCP port. |
| `YH_REDIRECT_ALLOW` | Claude's two OAuth callback URLs (`https://claude.ai/api/mcp/auth_callback` and the `claude.com` one) | A client may only register a redirect here, so a rogue client cannot be sent an authorization code. Each entry is an `https` URL with no wildcard, fragment or userinfo. To be confirmed in the Task 13 drill. |
| `YH_CIMD_HOSTS` | `claude.ai,claude.com` | The only hosts a client metadata document is fetched from, so the bus cannot be made to fetch from an arbitrary host. |
| `YH_ORIGIN_ALLOW` | `https://claude.ai,https://claude.com` | The browser origins allowed to call `/mcp`; another site's page is refused. |
| `YH_LINK_HOSTS` | `github.com` | The hosts an item's one link may point to (and their subdomains), so a post cannot carry a link to a host you did not choose. |
| `YH_BARK_URL`, `YH_BARK_USER`, `YH_BARK_PASSWORD`, `YH_BARK_DEVICE_KEY` | unset; all four or none | Push is optional, but a half-configured push would fail silently at the worst moment, so a partial set is refused at start. |
| `YH_DUET_REPLY_PUSH` | `on` | Duet's replies in a thread on an item addressed to you push to your phone, so you learn of them without opening Duet. `off` queues nothing for them. |
| `YH_NUDGE_WINDOW` | `30m` | At most one quiet nudge per window, so a burst of posts is one buzz. |
| `YH_NUDGE_MIN_SEVERITY` | `normal` | Low-severity posts do not nudge. |
| `YH_NUDGE_LEVEL` | `active` | How a nudge is delivered (`active` or `passive`); `passive` is quieter. A collapsed nudge refuses `time-sensitive` and `critical`. |
| `YH_ESCALATE_AFTER` | `low=30m,normal=30m,high=30m,critical=30m` | How long before an agent may escalate a blocking first step, per severity, at most `60m`; a non-blocking first step waits 60 minutes, and every escalation waits at least 60 minutes after the item's last one. |
| `YH_ESCALATE_CRITICAL` | `off` | Set `on` only after the phone test for critical pushes (C1.4) passes; until then no critical escalation is sent. |
| `YH_WALLED_SWARMS` | not set: no crew is walled | Comma-separated crews that are walled. Only this setting can wall one: no agent, node or Duet can set or clear it. There but naming no crew is refused at start. |
| `YH_CREW_SESSION_TOKENS` | `optional` | `required` refuses a crew's shared token on the crew message tools `send`, `inbox` and `thread`, so every session needs a token of its own. There but empty is refused at start. |
| `YH_ACCESS_TTL` | `1h` | Duet's access token lifetime: a leaked one acts as Duet for at most this long. |
| `YH_REFRESH_TTL` | `720h` | How long Duet stays connected without signing in again. |
| `YH_TOOL_DEADLINE` | `5s` | The cap on a tool call, at most `10s`, so a call that may have committed is never cut off by the server's write timeout. |
| `YH_CHALLENGE_TTL` | `5m` | How long a passkey challenge lives, at most `10m`; single use. |
| `YH_DESK_TTL` | `15m` | The desk token's lifetime, at most `60m`: a lifted one dies quickly. |
| `YH_DUE_NUDGE` | `off` | Set `on` to have the bus nudge the session a task or ask was sent to, when its due has passed with no reply from it to the latest rev, and the crew's leads; when that session is itself a lead, the message's author too. An answer relayed with a session token does not count as its reply. Needs `YH_CREW_TOOLS=on`; `serve` refuses to start otherwise. |
| `YH_DUE_NUDGE_GRACE` | `5m` | How long after a due the bus waits before it nudges, from `0` to `24h`, so a reply sent on the minute is not raced. |

The example `fly.toml` also sets `kill_timeout = 15` and `auto_stop_machines = 'off'`. `serve` drains requests for 10 s after a stop signal, then Litestream makes a last sync, so the platform must wait longer than the drain before it kills the machine: keep `kill_timeout` above 10. The machine is never stopped for idleness, because the tunnel and the nudge worker must stay up.

## What to run after a change

- A new image or settings: deploy from the scratch copy as in step 5, then the route check again.
- A new address on the app: add its `--ip` to the route check.
- Anything you suspect leaked: `bus_token revoke` (step 7), and rotate the secret with the same `op read` pipe.

## Publish the image to GHCR

The `hosted-image-publish` workflow pushes the image to `ghcr.io/<owner>/yo-human-hosted`, where `<owner>` is the repository's owner, lowercased. Nothing runs it but you.

- Dispatch it from the Actions tab, on `main` only: choose `hosted-image-publish`, leave the branch at `main`, and run it. The job refuses any other ref. That guard stops mistakes, not a writer who edits the workflow on a branch, since `packages: write` on the token is not gated by environments. It builds the commit it was dispatched on, runs the same checks as `hosted-image` (the static socat check and `make hosted-image-test`), and pushes only if they pass.
- The only tag is the full commit sha. There is no `latest`. Dispatching again on the same sha rebuilds the image and re-pushes the same tag, which can move it to a different digest (the build is not byte-reproducible), so pin by digest.
- GHCR creates a new package private. After the first run, the owner sets the package's visibility to public in its settings (an organisation may restrict the visibilities it allows), then checks an anonymous pull by digest: `docker pull ghcr.io/<owner>/yo-human-hosted@sha256:...` from a machine that is not logged in to GHCR. Until then the package cannot be pulled without a login.
- The run summary prints the pushed digest (`ghcr.io/<owner>/yo-human-hosted@sha256:...`); the run fails if the digest is not that repository's, `sha256:` and 64 hex. Pin by that digest, not by a tag: a tag can be moved, a digest cannot.
- The workflow's rules (`workflow_dispatch` only, the `main`-only job guard, `contents: read` and `packages: write` for the one job, every action pinned by commit sha, no expression inside a `run:` block, no `latest`, one tagged push, the token only in the login step) are checked by `scripts/hosted_publish_check.sh`, whose tests run in `make scripts-test`. The check also requires the file to be LF and printable ASCII and holds the file's exact sha256, so any edit to the workflow must update the pin in the same reviewed change. It does not read the Makefile targets the workflow runs (`make hosted-image-test` and what it calls); review those separately.
