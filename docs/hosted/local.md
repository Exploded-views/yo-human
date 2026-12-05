# Running one instance on a single Mac

This runs `yo-human-hosted` on one machine for local crews: agents on the same Mac reach the bus
over loopback. It is not the deployed setup: [setup.md](setup.md) deploys one on Fly. Nothing leaves
the machine, and nothing outside it can reach the bus.

## What works today, and what does not

- Node tokens, the MCP server for agents (post, answers, replies, status) and the health check work.
- **Duet does not connect to this instance.** Duet is a cloud client and nothing outside the Mac reaches this bus. Duet does not use GitHub OAuth: it reaches a bus only through the Cloudflare MCP portal (see "Behind the homelab MCP portal" below and "The Duet portal token" in [mcp-contract.md](mcp-contract.md)), carrying the long-lived token `yo-human-hosted token create-duet --name NAME` prints once.
- **Bark nudges need your Bark server.** With `YH_BARK_URL`, `YH_BARK_USER`, `YH_BARK_PASSWORD` and
  `YH_BARK_DEVICE_KEY` all set, `serve` sends quiet nudges and Duet's messages to your phone; with none
  set it says so and sends nothing; a page from a node still queues, and waits there. `yo-human-hosted
  outbox test` queues a test push. Only `serve` reads the four variables; with only some of them set it
  refuses to start, naming the variables and no value (exit 78). At every start `serve` records in the
  database whether it has a Bark channel, and `yo-human-hosted check` reads that record, never its own
  environment, so it gives the same verdict wherever it runs. With Bark recorded, `check` prints
  `delivery: ok (bark)` and exits 0 while delivery is healthy, and exits 1 and prints the delivery
  counts while it is not. With none, it prints
  `delivery: none configured (N queued)`, where N is the number of queued messages (0 included), and
  exits 0 when the database is sound: with no worker, a queued message is not a fault, and a broken
  flag or refused message left from an earlier run with Bark is not reported. If `serve` has never
  started on the database, `check` prints `delivery: unknown (serve has not recorded its channel)` and
  exits 0. After you change the Bark variables, restart `serve` for `check` to follow.
  `YH_BARK_URL` must be an absolute `https` URL (`http` only for a loopback host). A pending message
  that keeps failing, or a nudge that keeps failing, counts as unhealthy once it is 10 minutes old.
- **Duet's replies in a thread on an item addressed to you push to your phone.** `YH_DUET_REPLY_PUSH`
  defaults to `on`. Set it to `off` and Duet's replies queue nothing; its own posts to you, and a node's
  `page`, are not affected.
- **There is no approval page until Tasks 10c and 10d, and no policy file until Task 10f.** Until the
  policy exists every approval is refused as not approvable.

## Inputs

- `DATA_DIR="<a directory only your account can read>"`: holds `bus.db`. The server creates it with
  mode 0700 and refuses one that is looser.
- `MCP_PORT="<a free port, such as 8081>"`: the MCP listener's port. It binds `127.0.0.1` only.
- `APPROVE_PORT="<a free port, such as 8080>"`: the approval listener's port, bound to loopback here.
  It must differ from `MCP_PORT`.
- `APPROVE_HOST="approve.example.com"`: a placeholder host for the approval origin. Nothing serves it
  here; it only has to differ from the MCP host and be https.
- `NODE_NAME="<a node name>"` and `CREW="<a crew name>"`: lowercase letters, digits and hyphens.

## Already set

Nothing: this is a new instance. Run `make build` in a checkout first; it writes
`dist/yo-human-hosted`.

## Steps

1. **Check the build.** The selfcheck opens a fresh database in a temporary directory, posts an
   approval and a question as a node, records Duet's words on the approval and Duet's answer to the
   question, and reads that answer back as the node. It makes no network call and reads no
   configuration:

   ```sh
   dist/yo-human-hosted selfcheck
   ```

2. **Set the environment.** The MCP address stays on loopback: `serve` refuses anything else and exits 78.
   `YH_PUBLIC_URL` is the address agents use, so it names the loopback listener and its port. The
   next three groups are placeholders, and that is exactly what they are. `LoadConfig` requires the
   GitHub, WebAuthn and approval-origin variables, but nothing reads their values: the bus runs no OAuth (the Cloudflare portal replaced Task 10's OAuth for Duet), and the approval page is Task 10c. Do not put a real GitHub secret here. When the approval page lands, replace the WebAuthn and approval-origin values:

   ```sh
   export YH_DB_PATH="$DATA_DIR/bus.db"
   export YH_LISTEN_MCP="127.0.0.1:$MCP_PORT"
   export YH_LISTEN_APPROVE="127.0.0.1:$APPROVE_PORT"
   export YH_PUBLIC_URL="http://127.0.0.1:$MCP_PORT"

   # Required by LoadConfig, not read: no OAuth on the bus; the approval page is Task 10c.
   export YH_OWNER_GITHUB_ID="9223372036854775807"   # loads, and no GitHub account has it
   export YH_GITHUB_CLIENT_ID="local-placeholder"
   export YH_GITHUB_CLIENT_SECRET="GITHUB-SECRET-FAKE"
   export YH_WEBAUTHN_RP_ID="$APPROVE_HOST"
   export YH_APPROVE_ORIGIN="https://$APPROVE_HOST"
   ```

   If a later change makes the bus read `YH_OWNER_GITHUB_ID`, it will need your real numeric GitHub user id: whoever has that id becomes the owner, so never leave a guessed one there then.

   Every other variable keeps its default (`YH_TOOL_DEADLINE` 5 s, `YH_NUDGE_*` and `YH_BARK_*`
   unset, and so on).

3. **Mint a token for each node.** The token is printed once, and only the token. Pipe it into your
   password manager and never paste it into a file or a chat:

   ```sh
   dist/yo-human-hosted token create --name "$NODE_NAME" --swarm "$CREW" | <password manager's store command>
   ```

   `token list` shows names and a short prefix, and `token revoke --name "$NODE_NAME"` ends one.

4. **Run the server.** It stays in the foreground. SIGINT or SIGTERM drains requests in flight for up
   to 10 s, then cuts what is left, and exits 0 either way:

   ```sh
   dist/yo-human-hosted serve
   ```

5. **Check it.** From another terminal, with the same environment:

   ```sh
   curl -s "http://127.0.0.1:$APPROVE_PORT/healthz"    # ok
   curl -s "http://127.0.0.1:$MCP_PORT/healthz"        # ok
   dist/yo-human-hosted check                          # integrity: ok, the row counts, and delivery: none configured (0 queued)
   ```

An agent connects to `http://127.0.0.1:$MCP_PORT/mcp` with `Authorization: Bearer <its node token>`.
The request's `Host` must be the host of `YH_PUBLIC_URL` (`127.0.0.1:$MCP_PORT`), which any client
that uses that URL sends. The MCP listener answers 404 to every other host on every path except `/healthz`, which answers
under any host.

## Behind the homelab MCP portal

A swarm stack that reaches the container only over an overlay network (traefik at `<name>-mcp:8080`,
no published ports) cannot reach serve's MCP listener, which is loopback only by contract. The
image's entrypoint can run a TCP forwarder for that case. It is off unless `YH_OVERLAY_FORWARD` is
set, and the Fly example does not set it.

- Set `YH_OVERLAY_FORWARD=0.0.0.0:8080`. The entrypoint forwards that address to `YH_LISTEN_MCP`
  (default `127.0.0.1:8081`), which serve still requires to be loopback: serve's rule is unchanged.
- The forwarder is socat 1.8.1.3, built from the tarball on Alpine's distfiles mirror (checked against
  the sha512 in Alpine's aports) in a
  digest-pinned alpine builder stage, linked statically, with OpenSSL, readline and libwrap off. It
  runs as a third child next to cloudflared and Litestream: if any of the three children exits, all of
  them are stopped and the container exits non-zero. It accepts at most 64
  concurrent connections. Its environment is `PATH` and `HOME`: no `YH_*` value and no tunnel token.
- The tunnel is optional. By default (`YH_TUNNEL` unset) the entrypoint still requires `TUNNEL_TOKEN`
  and starts cloudflared, and the public guides are unchanged. Set `YH_TUNNEL=off` to start no
  tunnel: it is allowed only with `YH_OVERLAY_FORWARD` set (the forwarder is then the only way in),
  and `TUNNEL_TOKEN` must be unset. Restore, the data directory step, serve under Litestream, the
  forwarder and the supervision stay as they are: serve and the forwarder are the two children, and
  if either exits the other is stopped and the container exits non-zero. Refused at start with exit
  78: `off` without `YH_OVERLAY_FORWARD`, `off` with `TUNNEL_TOKEN` set (the message names the
  variables, never the value), and any other value (`off` is the only one; an empty value counts as
  unset).
- A value that is not `host:port` (a port from 1 to 65535, with no leading zero), or whose port is
  the MCP listener's (8081 by default), is refused at start with exit 78. So is a `YH_LISTEN_MCP` that
  is not `host:port` (host characters `A-Za-z0-9.-` only) while the forwarder is on.
- Set `YH_LISTEN_APPROVE` to a port other than the forwarder's (for example `:8082`): its default,
  `:8080`, collides with `0.0.0.0:8080`. A `YH_OVERLAY_FORWARD` whose port equals that of
  `YH_LISTEN_APPROVE` (or its default) is refused at start with exit 78, and the message names both
  settings.
- The forwarder gives the overlay the MCP listener, so serve's own checks still apply to every
  request: the `Host` check and the bearer token.
