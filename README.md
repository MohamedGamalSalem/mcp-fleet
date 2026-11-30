<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
  <img src="assets/logo.svg" alt="mcp-fleet: a connector with three cords ending at a laptop, a desktop, and a server" width="520">
</picture>

One MCP URL for every computer you own. The relay stays up; each machine dials out.

[![CI](https://github.com/MohamedGamalSalem/mcp-fleet/actions/workflows/ci.yml/badge.svg)](https://github.com/MohamedGamalSalem/mcp-fleet/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go 1.25](https://img.shields.io/badge/go-1.25-00ADD8.svg)](go.mod)

## What it is

An MCP client (Cursor, Claude Code, or anything that speaks Streamable HTTP and can send a bearer token) talks to one relay. Each computer runs `fleet-agent`, which opens an outbound WebSocket. Nothing on the computer listens. There is no SSH port and no VPN.

`fleet-relay` routes tool calls. SQLite holds machines, SHA-256 token hashes, enrollment codes, and job metadata. File contents and command output are not stored. Job output stays in a ring buffer on the agent.

v0.1 authenticates clients with a static bearer token. ChatGPT and Claude web connectors that require OAuth are described in [docs/oauth.md](docs/oauth.md) and are not implemented. See [ROADMAP.md](ROADMAP.md).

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

Go 1.25 or newer.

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

## Connect a client

Send `Authorization: Bearer flt_...` on every request to `{relay}/mcp`.

### Cursor

`~/.cursor/mcp.json` or the project `.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "fleet": {
      "url": "http://127.0.0.1:8787/mcp",
      "headers": {
        "Authorization": "Bearer flt_..."
      }
    }
  }
}
```

### Claude Code

```bash
claude mcp add --transport http fleet http://127.0.0.1:8787/mcp \
  --header "Authorization: Bearer flt_..."
```

### Claude Desktop

If the desktop app accepts a remote MCP server with headers, use the same JSON as Cursor in `claude_desktop_config.json`:

- macOS: `~/Library/Application Support/Claude/claude_desktop_config.json`
- Windows: `%APPDATA%\Claude\claude_desktop_config.json`

Connectors that cannot attach a bearer header need the OAuth flow in [docs/oauth.md](docs/oauth.md). That flow is not built yet.

### ChatGPT

The developer-mode connector expects OAuth 2.1, not a pasted token. It is not supported in v0.1. The design is [docs/oauth.md](docs/oauth.md).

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
<!-- END GENERATED TOOLS -->

Paths and command working directories must resolve inside an allowed root. `run_command` and `start_job` still run a shell (`sh -c`, or `cmd /C` on Windows) as the agent user.

## Configuration

### fleet-relay

| Command | Flags |
| --- | --- |
| `serve` | `--listen` (default `127.0.0.1:8787`), `--db` (default `./data/fleet.db` or `FLEET_DB`), `--tls-cert`, `--tls-key` |
| `token create` | `--name`, `--machines` (comma-separated names, or `*`), `--db` |
| `token list` | `--db` |
| `token revoke` | `--name`, `--db` |
| `enroll create` | `--name`, `--ttl` (default `15m`), `--db` |
| `machine list` | `--db` |
| `machine revoke` | `--name`, `--db` |

HTTP routes: `POST/GET/DELETE /mcp` (bearer token), `GET /healthz`, `POST /api/v1/enroll`, `GET /agent/ws` (machine credential).

A name is `[A-Za-z0-9][A-Za-z0-9_-]{0,63}`. `--machines '*'` allows every current and future machine. A revoked token name can be created again.

### fleet-agent

| Command | Flags |
| --- | --- |
| `enroll` | `--relay` (http or https base URL), `--code`, `--name`, `--root` (repeatable), `--config`, `--approval` |
| `run` | `--config`, `--approval` |
| `print-service` | `systemd` or `launchd`, optional `--config` |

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
  "disable_default_denylist": false
}
```

`denylist` entries are extra `filepath.Match` patterns on each path component. The default denylist is always applied unless `disable_default_denylist` is true: `.ssh`, `.gnupg`, `.aws`, `id_rsa`, `id_ed25519`, `id_ecdsa`, `*.pem`, `*.key`.

With `require_approval` or `--approval`, `run_command`, `write_file`, `edit_file`, `start_job`, `cancel_job`, and the write side of `transfer_file` wait for a line `approve <id>` or `deny <id>` on stdin. Read-only tools are not gated. No approver means the action is denied.

`print-service` writes a unit to stdout. It does not install it. Examples: [deploy/fleet-agent.service](deploy/fleet-agent.service), [deploy/com.mcp-fleet.agent.plist](deploy/com.mcp-fleet.agent.plist). There is no Windows service installer.

### Limits

| Item | Value |
| --- | --- |
| `run_command` timeout | default 60s, max 600s |
| `start_job` timeout | `0` means none, max 86400s |
| `write_file` body | 1 MiB |
| `transfer_file` | 64 MiB, 256 KiB chunks |
| tool text returned to the client | 256 KiB |
| job log ring | 256 KiB or 2000 lines |
| heartbeat | every 15s, connection dropped after 45s of silence |
| enrollment attempts | 30 per minute per source IP |

## Security

- Client tokens (`flt_`) and machine credentials (`fmc_`) are 32 random bytes. Only SHA-256 is stored. Comparison uses `crypto/subtle`. The SQLite file, its `-wal` sidecar, and the agent config are mode `0600`. The data directory is mode `0700`.
- `fleet-relay serve` logs an error and keeps going when TLS is off and `--listen` is not a loopback address. The default listen address is `127.0.0.1:8787`.
- A second agent that presents the same machine credential is rejected with `machine already connected`. The agent that is already registered stays connected. The new process retries later instead of kicking the first socket.
- On SIGINT or SIGTERM the agent cancels running job process groups, sends the final job status to the relay, then closes the socket and exits 0. A dropped socket that is not a process shutdown does not cancel jobs.
- Every tool checks the token allow-list. Revocation is a timestamp and applies on the next HTTP request. A revoked machine is dropped on the next heartbeat or tool call.
- Enrollment codes are 10 characters from a 32-character alphabet, stored hashed, single-use, and short-lived. `POST /api/v1/enroll` returns the same 401 for a bad, used, or expired code, and for a name that is already enrolled and not revoked. Revoke the machine before enrolling that name again. The relay log has the specific reason.
- `..`, a symlink out of a root, and a sibling directory that only shares a prefix are rejected. Roots themselves are resolved through symlinks, so a macOS `/var` temp dir and a Windows 8.3 temp path still match.
- `read_file`, `write_file`, `edit_file`, `list_dir`, `search_files`, `git_status`, and `git_diff` do not invoke a shell. Search execs `rg` with the pattern as one argument, or walks in process. Git is `git -C <dir>` plus a fixed argument list.
- `run_command` and `start_job` are a shell as the user who started the agent. The sandbox checks `cwd` only. A command can read anything that user can read. Approval mode is the control for that. Treat a client token like access to those accounts.
- The relay log line for a call is the tool name and the machine name.
- A synchronous command runs until it exits or hits its timeout, even if the MCP client disconnects. The output is discarded if the client is gone. `start_job` is the call that outlives the chat.

## Roadmap

[ROADMAP.md](ROADMAP.md): OAuth, Playwright, macOS Computer Use, P2P transfer, fan-out, proxying other MCP servers, a web dashboard.

## Contributing

```bash
go test ./...
go vet ./...
go run ./tools/gendocs -check
```

Adding a tool: extend `Catalog` in `internal/relay/catalog.go`, register the handler, then `go run ./tools/gendocs`. CI runs `-check` and fails if the generated table drifted. See [AGENTS.md](AGENTS.md).

## License

MIT. See [LICENSE](LICENSE).
