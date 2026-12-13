![mcp-fleet: a connector with three cords ending at a laptop, a desktop, and a server](assets/logo.png#gh-light-mode-only)
![mcp-fleet: a connector with three cords ending at a laptop, a desktop, and a server](assets/logo-dark.png#gh-dark-mode-only)

One MCP URL for every computer you own. The relay stays up; each machine dials out.

[CI](https://github.com/MohamedGamalSalem/mcp-fleet/actions/workflows/ci.yml)
[MIT License](LICENSE)
[Go 1.25](go.mod)

## What it is

An MCP client talks to one relay. Each computer runs `fleet-agent`, which opens an outbound WebSocket. Nothing on the computer listens. There is no SSH port and no VPN.

`fleet-relay` routes tool calls. SQLite holds machines, SHA-256 token hashes, enrollment codes, and job metadata. File contents and command output are not stored. Job output stays in a ring buffer on the agent.

Clients that speak MCP OAuth connect with the flow in [Connect any MCP client](#connect-any-mcp-client). A static bearer token remains for clients that can only send a header. See [docs/oauth.md](docs/oauth.md).

## Architecture

```mermaid
flowchart LR
  client["MCP client"]
  relay["fleet-relay<br/>/mcp"]
  a["fleet-agent<br/>laptop"]
  b["fleet-agent<br/>workstation"]

  client -->|"Bearer token<br/>Streamable HTTP"| relay
  a -->|"outbound WebSocket"| relay
  b -->|"outbound WebSocket"| relay
  a -.->|"file chunks via relay"| b
```

1. On the relay host, create a one-time enrollment code and a client token scoped to machine names.
2. `fleet-agent enroll` exchanges the code for a machine credential and writes `agent.json` mode `0600`.
3. `fleet-agent run` keeps the socket up, with reconnect and a 15s heartbeat.
4. The client calls tools on `/mcp`. Each call checks the token's machine allow-list.

`transfer_file` streams one chunk at a time through the relay. `mode=relay` is implemented. `mode=p2p` is rejected so a later version can move the bytes off the relay without an API change.

## Quickstart

Install both binaries, after the script checks the archive against `checksums.txt` from the release:

```bash
curl -fsSL https://raw.githubusercontent.com/MohamedGamalSalem/mcp-fleet/main/scripts/install.sh | sh
```

`FLEET_VERSION=v0.2.0` selects a release. `FLEET_PREFIX` selects the directory (the default is `/usr/local/bin` when that directory is writable, otherwise `~/.local/bin`). Set `GITHUB_TOKEN` when the release is private.

Or build from source. Go 1.25 or newer.

```bash
# terminal 1
mkdir -p data
go run ./cmd/fleet-relay serve --listen 127.0.0.1:8787 --db ./data/fleet.db
```

```bash
# terminal 2
go run ./cmd/fleet-relay enroll create --name laptop --db ./data/fleet.db
go run ./cmd/fleet-relay token create --name cursor --machines laptop --db ./data/fleet.db

go run ./cmd/fleet-agent enroll \
  --relay http://127.0.0.1:8787 \
  --code 'THE-CODE' \
  --name laptop \
  --root "$PWD"
go run ./cmd/fleet-agent run
```

The enrollment code is shown once, expires in 15 minutes, and works once. The token (`flt_...`) is shown once. The database stores its SHA-256. `FLEET_DB` overrides `--db` when the flag is left at its default (`./data/fleet.db`).

Ask the model to call `list_machines`, then `run_command` on `laptop`. `fleet-relay token revoke --name cursor --db ./data/fleet.db` makes the next request return 401.

### Docker

```bash
docker compose up --build -d
docker compose exec relay fleet-relay enroll create --name laptop --db /data/fleet.db
docker compose exec relay fleet-relay token create --name cursor --machines laptop --db /data/fleet.db
```

Compose publishes `127.0.0.1:8787` only. Do not change that to `8787:8787` on a shared network: tokens and enrollment codes would travel in cleartext. The process inside the container listens on `:8787` so Docker can forward the port, and it logs an error for that non-loopback listen. From this machine, use `http://127.0.0.1:8787`. For any other machine, terminate TLS in front of the host's loopback port. [deploy/Caddyfile](deploy/Caddyfile) is a site block. State is `/data/fleet.db`, created mode `0600`.

The sample site block expects a public name so Caddy can obtain a certificate, and it binds ports 80 and 443. On a machine with no public name, set `tls internal` (and skip the port 80 redirect if you cannot bind it) and install that local root into the trust store the agent and the MCP client actually use. Go uses the system store. Node, including `mcp-remote`, does not: set `NODE_EXTRA_CA_CERTS` to the root file.

### Relay on a VPS

Bind the relay to localhost and terminate TLS in Caddy. [deploy/Caddyfile](deploy/Caddyfile) is the site block.

```bash
fleet-relay serve --listen 127.0.0.1:8787 --db /var/lib/mcp-fleet/fleet.db
```

```caddyfile
fleet.example.com {
	reverse_proxy 127.0.0.1:8787
}
```

Or pass `--tls-cert` and `--tls-key` to the relay. Agents and clients then use `https://fleet.example.com`. The agent turns that into `wss` for `/agent/ws`.

Token and enrollment commands read the database file. They are not a network API.

## Connect any MCP client

Put the relay on HTTPS (`https://<host>/mcp`) before a browser or a hosted connector uses it. On the relay host, before you approve the browser prompt:

```bash
fleet-relay oauth code --db /var/lib/mcp-fleet/fleet.db
```

The code is shown once, expires in 15 minutes, and works once. The client adds the server URL. It receives `401` with `WWW-Authenticate` pointing at the protected-resource metadata, discovers this relay's authorization server, and opens `/authorize`. You type the code and tick what that client may do on each machine (`read`, `write`, `shell`, `git`, `transfer`, `browser`, `computer`; `browser` and `computer` start unchecked). The relay then issues a one-hour access token and a rotating refresh token. Both are stored only as SHA-256.

There is no client-specific code in the relay. Every client uses the same discovery, dynamic registration, PKCE S256, and resource parameter. Loopback redirect URIs (`http://127.0.0.1`, `http://localhost`, `http://[::1]`) may use any port.

| Client | What you add |
| --- | --- |
| ChatGPT, Claude.ai | Custom connector / app URL `https://<host>/mcp`. The site opens the approval page. |
| Claude Code | `claude mcp add --transport http fleet https://<host>/mcp`, then `/mcp` in the session (or `claude mcp login fleet`). |
| OpenCode | `opencode mcp add fleet --url https://<host>/mcp`, then `opencode mcp auth fleet`. |
| Pi | `pi mcp add fleet --url https://<host>/mcp`, then `pi mcp login fleet`. Pi uses dynamic registration when the server does not advertise client-id metadata documents. |
| Gemini CLI | `gemini mcp add --transport http fleet https://<host>/mcp`. A 401 starts the browser flow. |
| Codex CLI | `codex mcp add fleet --url https://<host>/mcp`, then `codex mcp login fleet`. |
| Cursor | In `~/.cursor/mcp.json` or `.cursor/mcp.json`: `{"mcpServers":{"fleet":{"url":"https://<host>/mcp"}}}`. Cursor registers a public client and uses PKCE. |
| Windsurf / Cascade | In the MCP config file: `{"mcpServers":{"fleet":{"serverUrl":"https://<host>/mcp"}}}`. Cascade supports OAuth on Streamable HTTP. |

Commands above are the ones in each product's current docs: [Claude Code](https://code.claude.com/docs/en/mcp), [OpenCode](https://opencode.ai/docs/mcp-servers/), [Pi](https://docs.pi.dev/latest/mcp), [Gemini CLI](https://geminicli.com/docs/tools/mcp-server/), [Codex](https://learn.chatgpt.com/docs/developer-commands), [Cursor](https://cursor.com/docs/mcp), [Windsurf](https://docs.devin.ai/windsurf/plugins/cascade/mcp). Turn on MFA on the ChatGPT or Claude account that holds the connector, and on the operator account that can read the relay database.

VS Code's published MCP config requires `oauth.clientId` for its OAuth object, so a dynamically registered public client is not the documented path. Use a static bearer header instead.

### Fallback: static bearer or mcp-remote

```bash
fleet-relay token create --name cursor --machines laptop --db ./data/fleet.db
# optional: --ttl 24h, and --grant laptop=read,git to limit capabilities
```

Send `Authorization: Bearer flt_...` on `{relay}/mcp`. Omit `--grant` and the token can use every capability on its machines. `fleet-relay token revoke --name cursor` drops it on the next call.

A client that only speaks stdio can bridge with `mcp-remote`:

```json
{
  "mcpServers": {
    "fleet": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "https://<host>/mcp", "--header", "Authorization: Bearer flt_..."]
    }
  }
}
```

## MCP tools

Arguments come from the tool input structs. Regenerate this table with `go run ./tools/gendocs` after changing `internal/relay/catalog.go`.

<!-- BEGIN GENERATED TOOLS -->
| Tool | Arguments | Description |
| --- | --- | --- |
| `list_machines` | — | List machines this token may use, and whether each one is connected. |
| `run_command` | `machine` (string, required) machine name<br>`command` (string, required) shell command<br>`cwd` (string, optional) working directory inside an allowed root<br>`timeout_sec` (integer, optional) seconds, default 60, max 600<br>`env` (object, optional) environment variables merged over the agent environment | Run a shell command on a machine. cwd must be inside the agent's allowed roots. The command itself is a shell string and is not sandboxed beyond that. Output is not stored on the relay. |
| `read_file` | `machine` (string, required) machine name<br>`path` (string, required) file path<br>`offset` (integer, optional) 1-based start line<br>`limit` (integer, optional) max lines, default 2000 | Read a text file on a machine. offset is a 1-based line number. limit is a line count. |
| `write_file` | `machine` (string, required) machine name<br>`path` (string, required) file path<br>`content` (string, required) full new file contents | Write a text file on a machine, replacing the file. Path must sit inside an allowed root and must not match the denylist. |
| `edit_file` | `machine` (string, required) machine name<br>`path` (string, required) file path<br>`old_string` (string, required) exact text to replace; must match once<br>`new_string` (string, required) replacement text | Replace one exact occurrence of old_string with new_string in a file on a machine. Fails if old_string is missing or appears more than once. |
| `list_dir` | `machine` (string, required) machine name<br>`path` (string, required) directory path | List one directory on a machine. |
| `search_files` | `machine` (string, required) machine name<br>`path` (string, required) directory to search<br>`pattern` (string, required) regular expression<br>`glob` (string, optional) file name pattern such as *.go | Search file contents under a directory. Uses ripgrep when it is on PATH, otherwise a Go walk. pattern is a regular expression, passed as an argument, not a shell string. |
| `git_status` | `machine` (string, required) machine name<br>`path` (string, required) repository directory | Run git status --short --branch in a directory on a machine. |
| `git_diff` | `machine` (string, required) machine name<br>`path` (string, required) repository directory<br>`staged` (boolean, optional) diff the index instead of the work tree | Run git diff in a directory on a machine. Set staged to diff the index. |
| `transfer_file` | `from_machine` (string, required) source machine name<br>`to_machine` (string, required) destination machine name<br>`from_path` (string, required) source file path<br>`to_path` (string, required) destination file path<br>`mode` (string, optional) relay or p2p; only relay is implemented | Copy a file from one machine to another by streaming chunks through the relay. v0.1 supports mode=relay only. mode=p2p is reserved and rejected. |
| `start_job` | `machine` (string, required) machine name<br>`command` (string, required) shell command<br>`cwd` (string, optional) working directory inside an allowed root<br>`env` (object, optional) environment variables merged over the agent environment<br>`timeout_sec` (integer, optional) seconds, 0 means no timeout, max 86400 | Start a shell command on a machine and return immediately. The process keeps running after this chat disconnects. Logs stay on the machine; use job_logs to read them. |
| `job_status` | `job_id` (string, required) job id returned by start_job | Read status metadata for a job. The relay does not keep the job's output. |
| `job_logs` | `job_id` (string, required) job id returned by start_job<br>`offset` (integer, optional) first log sequence to return<br>`limit` (integer, optional) max lines, default 200 | Read a page of a job's output from the machine. offset is a log sequence number; pass next_seq back to read the following page. |
| `cancel_job` | `job_id` (string, required) job id returned by start_job | Stop a running job on the machine that owns it. |
| `start_session` | `machine` (string, required) machine name<br>`command` (string, required) shell command<br>`cwd` (string, optional) working directory inside an allowed root<br>`env` (object, optional) environment variables merged over the agent environment<br>`cols` (integer, optional) terminal columns, default 80<br>`rows` (integer, optional) terminal rows, default 24 | Start an interactive terminal on a machine. The process keeps running after this chat disconnects. Output stays on the machine; use session_read to read it and session_write to send input. |
| `session_write` | `session_id` (string, required) session id returned by start_session<br>`data` (string, required) bytes to write to the terminal input | Send input to an interactive terminal. data is written to the process as-is. |
| `session_read` | `session_id` (string, required) session id returned by start_session<br>`offset` (integer, optional) absolute byte offset, 0 reads from the start of the retained buffer<br>`limit` (integer, optional) max bytes, default and max 65536 | Read terminal output from an absolute byte offset. Pass next_offset back to read what followed. |
| `list_sessions` | `machine` (string, optional) machine name; omit for every machine this token may use | List interactive terminals on a machine. Omit machine to list every terminal this token may see. |
| `kill_session` | `session_id` (string, required) session id returned by start_session | Stop an interactive terminal. |
| `browser` | `machine` (string, required) machine name<br>`action` (string, required) goto, snapshot, screenshot, click, fill, press, back, reload, or close<br>`url` (string, optional) http or https URL for goto; must match browser_origins<br>`selector` (string, optional) CSS or Playwright selector for click or fill<br>`text` (string, optional) text to enter for fill<br>`key` (string, optional) key name for press, such as Enter or Escape<br>`full_page` (boolean, optional) capture the full scrollable page for screenshot | Drive a local browser on a machine inside its configured origin allow-list. Actions: goto, snapshot, screenshot, click, fill, press, back, reload, close. Disabled unless browser_origins is configured on the agent. |
| `computer_screenshot` | `machine` (string, required) machine name<br>`display` (integer, optional) display index, 0 for main display<br>`max_width` (integer, optional) optional maximum image width in pixels | Capture a screenshot of a machine's desktop. Off unless computer_use is enabled on the agent, and gated by the agent's approval switch. |
| `computer_action` | `machine` (string, required) machine name<br>`action` (string, required) click, double_click, right_click, move, drag, scroll, type, or key<br>`x` (integer, optional) logical X coordinate<br>`y` (integer, optional) logical Y coordinate<br>`to_x` (integer, optional) drag destination logical X coordinate<br>`to_y` (integer, optional) drag destination logical Y coordinate<br>`dx` (integer, optional) horizontal scroll delta<br>`dy` (integer, optional) vertical scroll delta<br>`text` (string, optional) text to type for action=type<br>`key` (string, optional) key name for action=key, such as return, escape, tab, or a<br>`modifiers` (array, optional) optional modifier keys: shift, ctrl, alt, cmd/meta | Send a mouse or keyboard event on a machine's desktop. Actions: click, double_click, right_click, move, drag, scroll, type, key. Off unless computer_use is enabled on the agent, and gated by the agent's approval switch. |
| `search_tools` | `query` (string, optional) case-insensitive text matched against the tool name and description; empty lists every visible tool | Search the tools this client can call. query is matched against the name and description. Hidden tools are omitted. An alias is listed under the name the client calls. |
<!-- END GENERATED TOOLS -->

Paths and command working directories must resolve inside an allowed root. `run_command` and `start_job` still run a shell (`sh -c`, or `cmd /C` on Windows) as the agent user.

`search_tools` lists the tools this client can call. `query` matches the name and the description. A missing `catalog.json` shows every tool under its catalog name. `fleet-relay catalog hide --name git_diff` removes that name from the list, and `fleet-relay catalog alias --name run_command --as sh` adds `sh` as another name for the same handler. Restart `fleet-relay serve` after editing the file. `catalog search` includes hidden tools; `search_tools` does not. An alias is stored in the audit log under the catalog tool it calls.

```json
{
  "hide": ["git_diff"],
  "alias": {"sh": "run_command"}
}
```

## Configuration

### fleet-relay

| Command | Flags |
| --- | --- |
| `serve` | `--listen` (default `127.0.0.1:8787`), `--db` (default `./data/fleet.db` or `FLEET_DB`), `--catalog` (default `catalog.json` next to the database), `--public-url` (origin clients use), `--tls-cert`, `--tls-key`, `--client-ca` (require a client certificate signed by this PEM CA), `--allow` (repeatable source IP or CIDR; omit to allow every source) |
| `token create` | `--name`, `--machines` (comma-separated names, or `*`), `--ttl` (optional; `0` means no expiry), `--grant machine=read,write,shell,git,transfer,browser,computer` (repeatable; omit for every capability), `--db` |
| `oauth code` | `--ttl` (default `15m`), `--db` |
| `oauth client list` / `oauth client revoke` | `--db`; revoke takes `--id` |
| `oauth grant list` / `oauth grant revoke` | `--db`; revoke takes `--id` (the access-token id) |
| `token list` | `--db` |
| `token revoke` | `--name`, `--db` |
| `enroll create` | `--name`, `--ttl` (default `15m`), `--db` |
| `devices list` | `--db` |
| `devices approve` | pairing code, `--db` |
| `devices revoke` | `--name`, `--db` |
| `machine list` | `--db` |
| `machine revoke` | `--name`, `--db` |
| `audit list` | `--limit` (default 50, newest first), `--tool`, `--machine`, `--db` |
| `catalog list` | `--file` (default `catalog.json` next to `--db`) |
| `catalog search` | `--query`, `--file`, `--db` |
| `catalog hide` / `catalog show` | `--name`, `--file`, `--db` |
| `catalog alias` / `catalog unalias` | alias takes `--name` and `--as`; unalias takes `--as`; both take `--file` and `--db` |

HTTP routes: `POST/GET/DELETE /mcp` (bearer token), `GET /healthz`, `POST /api/v1/enroll`, `GET /agent/ws` (machine credential), `GET /admin` (operator dashboard; sign in with `fleet-relay oauth code`), `GET /.well-known/oauth-protected-resource` and `.../mcp`, `GET /.well-known/oauth-authorization-server`, `GET/POST /authorize`, `POST /token`, `POST /register`, `POST /revoke`.

A name is `[A-Za-z0-9][A-Za-z0-9_-]{0,63}`. `--machines '*'` allows every current and future machine. A revoked token name can be created again.

### fleet-agent

| Command | Flags |
| --- | --- |
| `enroll` | `--relay` (http or https base URL), `--name`, `--root` (repeatable), `--code` (optional pre-shared enrollment code), `--config`, `--approval`, `--browser-origin` (repeatable `http`/`https` origin), `--computer-use`, `--docker-sandbox`, `--docker-image` (default `alpine:3.22`), `--docker-network` (default `none`), `--tls-cert` and `--tls-key` (client certificate), `--tls-ca` (PEM CA for the relay certificate) |
| `run` | `--config`, `--approval`, `--no-keep-awake`, `--browser-origin` (repeatable), `--computer-use` |
| `service install` | `--config`. Writes and loads a systemd user unit, a launchd agent, or a Windows scheduled task. Starts at login and restarts after a crash. |
| `service start` / `stop` / `restart` | `--config`. Controls the unit `service install` wrote. |
| `fleet-tray` | `--config`. Menu bar when built with `-tags tray`. `status`, `keep-awake on\|off`, `dashboard`, `logs`, and `service` work without cgo. |
| `service uninstall` | Removes that unit or task. |
| `service status` | Prints `installed`, `running`, and `enabled`. |
| `print-service` | `systemd`, `launchd`, or `task`, optional `--config`. Prints the unit and does not install it. |

Default config path: `$XDG_CONFIG_HOME` or the OS user config dir, then `mcp-fleet/agent.json`. On macOS that is `~/Library/Application Support/mcp-fleet/agent.json`. On Windows it is `%AppData%\mcp-fleet\agent.json`. One process reads one file. A second agent on the same account needs its own `--config`; `enroll` without `--config` overwrites this file.

```json
{
  "relay_url": "https://fleet.example.com",
  "name": "laptop",
  "machine_id": "mch_...",
  "credential": "fmc_...",
  "allowed_roots": ["/home/me/src"],
  "denylist": ["*.keystore"],
  "require_approval": false,
  "disable_default_denylist": false,
  "keep_awake": true
}
```

`denylist` entries are extra `filepath.Match` patterns on each path component. The default denylist is always applied unless `disable_default_denylist` is true: `.ssh`, `.gnupg`, `.aws`, `id_rsa`, `id_ed25519`, `id_ecdsa`, `*.pem`, `*.key`.

`docker_sandbox` runs `run_command` and `start_job` in a container instead of as a host shell. File tools stay on the host. The default image is `alpine:3.22` and the default network is `none`. The image must provide `sh`. The container mounts only the allowed roots, drops capabilities, uses a read-only root filesystem, and does not receive the agent process environment. Set `docker_network` to `bridge` when a command needs the network. This is supported on Linux and macOS, and the user who starts the agent must be able to run `docker`.

With `require_approval` or `--approval`, `run_command`, `write_file`, `edit_file`, `start_job`, `cancel_job`, `start_session`, `session_write`, `kill_session`, the write side of `transfer_file`, `computer_screenshot`, `computer_action`, and mutating `browser` actions (`goto`, `click`, `fill`, `press`, `back`, `reload`) wait for a line `approve <id>` or `deny <id>` on stdin. Read-only file tools and read-only `browser` actions (`snapshot`, `screenshot`, `close`) are not gated. No approver means the action is denied.

`browser_origins` enables the `browser` tool with an exact allow-list of `http://` or `https://` origins, separate from `allowed_roots`. When empty, `browser` is disabled. On first use the agent launches a headless Playwright Node worker (requiring Node.js and `playwright` on that machine) behind an authenticated loopback proxy that enforces exact origin matches, blocks redirects to other origins and non-`http`/`https` schemes, blocks private/link-local IPs unless explicitly configured, and exposes no `eval` action.

`computer_use` is off by default. When enabled, `computer_screenshot` and `computer_action` capture the desktop and send mouse or keyboard events on macOS and Windows (other OSes return unsupported). On macOS the agent needs Screen Recording and Accessibility permissions in System Settings. On Windows it is DPI-aware and remains bounded by UIPI (a standard user agent cannot drive elevated windows). Both tools are gated by `require_approval` and act on the host desktop outside `docker_sandbox`.

`keep_awake` defaults to on when the field is omitted. `false`, or `fleet-agent run --no-keep-awake`, lets the machine sleep. While a `run_command` or `start_job` is in progress the agent holds one sleep lock for the whole set: `systemd-inhibit` on Linux, `caffeinate` (an IOPMAssertion) on macOS, and `SetThreadExecutionState` on Windows. The lock drops when the last one finishes. A missing tool is logged as `keep-awake unavailable` and the command still runs.

`fleet-tray` is the menu-bar app. With no arguments it shows connection status, the relay URL, and the device name, and it can start, stop, and restart the user service, open logs, open `/admin`, toggle keep-awake, and install or remove the login service. That window needs cgo: `CGO_ENABLED=1 go build -tags tray -o fleet-tray ./cmd/fleet-tray`. Linux also needs `gcc`, `pkg-config`, `libgtk-3-dev`, and `libayatana-appindicator3-dev`. macOS builds that command with the platform C compiler. The Windows CI runner has no C compiler, so CI builds the command stub there (`go build` without `-tags tray`); the stub still runs `status`, `keep-awake`, `logs`, and `service`. A release archive from the Linux release job includes the real tray only in `linux_amd64`. Darwin and Windows archives do not, because the tray cannot be cross-compiled. `fleet-tray status --config PATH` reads the `<config>.status` file the agent writes while it is connected. The file has the connection, relay URL, and device name, and not the credential.

`fleet-agent service install` writes a per-user unit and loads it. `service start`, `stop`, and `restart` control that unit. On Linux that is `~/.config/systemd/user/mcp-fleet-agent.service` via `systemctl --user enable --now`. It starts at login. A machine that boots without a login also needs `loginctl enable-linger $USER`. On macOS it is `~/Library/LaunchAgents/com.mcp-fleet.agent.plist`, loaded with `launchctl bootstrap`, which starts at login. On Windows it is a scheduled task named `mcp-fleet-agent` that runs at logon and restarts after a failure. The agent is not a Windows service program, so Task Scheduler is the login-start mechanism. All three restart after a crash and stay down after a clean exit. `service uninstall` removes the unit. `service status` prints whether it is installed, running, and enabled. `print-service` only prints the text. Examples: [deploy/fleet-agent.service](deploy/fleet-agent.service), [deploy/com.mcp-fleet.agent.plist](deploy/com.mcp-fleet.agent.plist).

### Limits

| Item | Value |
| --- | --- |
| `run_command` timeout | default 60s, max 600s |
| `start_job` timeout | `0` means none, max 86400s |
| `write_file` body | 1 MiB |
| `transfer_file` | 64 MiB, 256 KiB chunks |
| tool text returned to the client | 256 KiB |
| tool image returned to the client | 1.5 MiB |
| job log ring | 256 KiB or 2000 lines |
| heartbeat | every 15s, connection dropped after 45s of silence |
| enrollment and OAuth attempts | 30 per minute per source IP, counted separately |
| OAuth access token | 1 hour |
| OAuth refresh token | 30 days, rotated on use; reuse revokes the family |
| authorization code | 10 minutes, single use |
| approval code | 15 minutes, single use |

## Security

- Client tokens (`flt_`), refresh tokens (`frt_`), client secrets (`fcs_`), and machine credentials (`fmc_`) are 32 random bytes. Only SHA-256 is stored. Comparison uses `crypto/subtle`. The SQLite file, its `-wal` sidecar, and the agent config are mode `0600`. The data directory is mode `0700`.
- OAuth access tokens are bound to the MCP resource URL. Static bearer tokens have no audience and no expiry unless `--ttl` is set. An empty capability grant means every capability; a stored grant is enforced per machine on each tool.
- Redirect URIs registered by a client must be `https`, or `http` on `localhost`, `127.0.0.1`, or `[::1]`. Loopback ports may differ from the registered URI. The approval page accepts only a one-time code from `fleet-relay oauth code`.
- Turn on MFA for every account that can open the approval page or read the relay database. That is the ChatGPT or Claude account that holds the connector, and the operator account on the machine that runs `fleet-relay`. The relay has no user accounts, so it cannot enforce MFA itself.
- `--allow` limits which TCP sources can open a connection. A bare address is one host. The check uses the connection address, not `X-Forwarded-For`. When Caddy terminates TLS in front of a loopback relay, the peer is Caddy; put the client restriction on Caddy in that setup, or terminate TLS on `fleet-relay` and set `--allow` there.
- `--client-ca` requires a client certificate signed by that CA on every TLS connection, including agents and MCP clients. `fleet-agent enroll --tls-cert` and `--tls-key` store the certificate the agent presents. Hosted browser connectors usually cannot present a client certificate. Use `--allow` when those connectors connect to the relay, and use `--client-ca` when every client, including each agent, can present one.
- `fleet-relay serve` logs an error and keeps going when TLS is off and `--listen` is not a loopback address. The default listen address is `127.0.0.1:8787`.
- A second agent that presents the same machine credential is rejected with `machine already connected`. The agent that is already registered stays connected. The new process retries later instead of kicking the first socket.
- On SIGINT or SIGTERM the agent cancels running job process groups, sends the final job status to the relay, then closes the socket and exits 0. A dropped socket that is not a process shutdown does not cancel jobs.
- Every tool checks the token allow-list. Revocation is a timestamp and applies on the next HTTP request. A revoked machine is dropped on the next heartbeat or tool call. Revoking it from `/admin` closes the live socket immediately. A paused machine stays connected and rejects tool calls until it is resumed.
- `/admin` is the operator dashboard: devices (online, last seen, OS, arch, version, rename, pause, revoke), OAuth clients and grants, and the audit log. Sign in with `fleet-relay oauth code`. The session cookie is `HttpOnly` and `SameSite=Strict`, and `Secure` on an `https` origin. Posts require the page's CSRF token. Styles and pages are embedded in the relay binary. `/admin` uses the same `--allow` list and client-certificate requirement as the other routes.
- Enrollment codes are 10 characters from a 32-character alphabet, stored hashed, single-use, and short-lived. `POST /api/v1/enroll` returns the same 401 for a bad, used, or expired code, and for a name that is already enrolled and not revoked. Revoke the machine before enrolling that name again. The relay log has the specific reason.
- `fleet-agent enroll` without `--code` prints a pairing code and waits up to 10 minutes. The agent generates the device token and sends only its SHA-256 hash. The owner approves the code with `fleet-relay devices approve` or at `/admin/pair` after `fleet-relay oauth code`. The code is single-use, expires in 10 minutes, and pairing attempts are rate-limited. `devices revoke` drops the live socket within a second. `enroll create` plus `--code` still works.
- `..`, a symlink out of a root, and a sibling directory that only shares a prefix are rejected. Roots themselves are resolved through symlinks, so a macOS `/var` temp dir and a Windows 8.3 temp path still match.
- `read_file`, `write_file`, `edit_file`, `list_dir`, `search_files`, `git_status`, and `git_diff` do not invoke a shell. Search execs `rg` with the pattern as one argument, or walks in process. Git is `git -C <dir>` plus a fixed argument list.
- `run_command`, `start_job`, and `start_session` are a shell as the user who started the agent. The sandbox checks `cwd` only. A command can read anything that user can read. Approval mode is the control for that. Treat a client token like access to those accounts. A session is a terminal: output stays on the agent, and `session_read` pages it by byte offset. Windows sessions use a ConPTY. Unix sessions use a kernel pty. With `docker_sandbox`, `run_command` and `start_job` run in the container described above. The command string is still checked for `sudo` and shutdown before the container starts.
- Those two tools reject a command whose executable is `sudo`, `sudoedit`, `doas`, or `pkexec`, and a power-off command (`shutdown`, `reboot`, `poweroff`, `halt`, `init 0`, `init 6`, `systemctl reboot`, and the Windows `Stop-Computer` / `Restart-Computer` forms). The same words are rejected inside `sh -c`, `bash -c`, and `cmd /C`, and after `env` or `nice`. `echo sudo` is allowed. This is a check of the command string, not a sandbox.
- `browser` is disabled unless `browser_origins` is set on the agent, separate from `allowed_roots`. Origins are matched exactly; the loopback proxy blocks cross-origin redirects, non-`http`/`https` schemes, and private/link-local IPs unless explicitly listed, and there is no `eval` action. `computer_use` is off by default, requires macOS Screen Recording/Accessibility permissions or stays within Windows UIPI, and both `computer_screenshot` and `computer_action` pass through `require_approval`. On `/authorize`, `browser` and `computer` capabilities start unchecked.
- Every tool call is appended to `audit_events` in the relay database. The row stores the time, token name, machine, tool, a redacted argument summary, and the error when the call failed. File bodies, environment values, typed/filled `text` values, URL query strings/userinfo, and secret-shaped strings (`flt_`, `fmc_`, `frt_`, `fcs_`, `password=`, bearer values) are replaced. Image bytes are not stored. `fleet-relay audit list` reads it. The process log line is still only the tool name and the machine name. A call made through an alias is recorded under the catalog tool name.
- A synchronous command runs until it exits or hits its timeout, even if the MCP client disconnects. The output is discarded if the client is gone. `start_job` is the call that outlives the chat.

## Roadmap

[ROADMAP.md](ROADMAP.md): P2P transfer, fan-out, proxying other MCP servers, and the items queued after OAuth.

## Contributing

```bash
go test ./...
go vet ./...
go run ./tools/gendocs -check
```

Adding a tool: extend `Catalog` in `internal/relay/catalog.go`, register the handler, then `go run ./tools/gendocs`. CI runs `-check` and fails if the generated table drifted. See [AGENTS.md](AGENTS.md).

## License

MIT. See [LICENSE](LICENSE).
