# mcp-fleet

mcp-fleet lets an MCP client (Cursor, Claude Code, or anything else that speaks Streamable HTTP) run commands, edit files, and move files across your computers through one URL.

You run a small relay. Each computer runs an agent that dials out to the relay over TLS. Nothing on the computer listens for inbound connections. There is no SSH port and no VPN.

The relay routes tool calls. It stores machines, hashed credentials, and job metadata. It does not store file contents or command output.

## Architecture

```mermaid
flowchart LR
  client["MCP client<br/>Cursor, Claude Code, ..."]
  relay["fleet-relay<br/>/mcp Streamable HTTP"]
  a["fleet-agent<br/>laptop"]
  b["fleet-agent<br/>workstation"]

  client -->|"Bearer token"| relay
  a -->|"outbound WebSocket"| relay
  b -->|"outbound WebSocket"| relay
  a -.->|"file chunks, via relay in v0.1"| b
```

1. An operator on the relay host creates a one-time enrollment code and a client token scoped to a list of machines.
2. `fleet-agent enroll` exchanges the code for a long-lived machine credential and writes it to a mode-`0600` config file.
3. `fleet-agent run` keeps an outbound WebSocket open, with reconnect and heartbeats.
4. The MCP client calls tools on `https://your-relay/mcp`. Every machine tool takes a `machine` argument. The token's allow-list is checked on every call.

Jobs (`start_job`, `job_status`, `job_logs`, `cancel_job`) run on the agent. The process keeps going after the chat disconnects. The relay only records id, machine, command, status, and exit code. Logs stay in a ring buffer on the agent.

`transfer_file` streams a file from one machine to another, one chunk at a time, through the relay. The tool takes a `mode`. v0.1 implements `relay`. `p2p` is reserved so a later version can move the bytes off the relay; see [ROADMAP.md](ROADMAP.md).

## Try it locally

You need Go 1.25 or newer. From a checkout:

```bash
# Terminal 1 — relay. It binds to localhost.
mkdir -p data
go run ./cmd/fleet-relay serve --listen 127.0.0.1:8787 --db ./data/fleet.db
```

```bash
# Terminal 2 — one machine, this computer.
go run ./cmd/fleet-relay enroll create --name laptop --db ./data/fleet.db
# prints an enrollment code, shown once

go run ./cmd/fleet-relay token create --name cursor --machines laptop --db ./data/fleet.db
# prints flt_... once. The database stores a SHA-256 hash.

go run ./cmd/fleet-agent enroll \
  --relay http://127.0.0.1:8787 \
  --code 'THE-CODE' \
  --name laptop \
  --root "$PWD"

go run ./cmd/fleet-agent run
```

Point Cursor at the relay. In `~/.cursor/mcp.json` (or the project `.cursor/mcp.json`):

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

Claude Code:

```bash
claude mcp add --transport http fleet http://127.0.0.1:8787/mcp \
  --header "Authorization: Bearer flt_..."
```

Ask the model to `list_machines`, then `run_command` on `laptop`. A token whose `--machines` list does not include `laptop` is rejected. `fleet-relay token revoke --name cursor` makes the next request fail.

The MCP tools are `list_machines`, `run_command`, `read_file`, `write_file`, `edit_file`, `list_dir`, `search_files`, `git_status`, `git_diff`, `transfer_file`, `start_job`, `job_status`, `job_logs`, and `cancel_job`.

## Self-host the relay

Run the relay on a VPS, bound to localhost, and let Caddy terminate TLS. The sample site block is [deploy/Caddyfile](deploy/Caddyfile).

```bash
# on the VPS
fleet-relay serve --listen 127.0.0.1:8787 --db /var/lib/mcp-fleet/fleet.db
```

```caddyfile
fleet.example.com {
	reverse_proxy 127.0.0.1:8787
}
```

Agents and MCP clients then use `https://fleet.example.com`. The agent dials `wss` itself from that URL. You can also terminate TLS in the relay with `--tls-cert` and `--tls-key`.

Create codes and tokens on the VPS with the same `--db`. Those commands talk to the database file. They are not a network API.

### Docker

```bash
docker compose up --build -d
docker compose exec relay fleet-relay enroll create --name laptop --db /data/fleet.db
docker compose exec relay fleet-relay token create --name cursor --machines laptop --db /data/fleet.db
```

The image listens on `8787` inside the container. Put Caddy, or another proxy, in front of it for a public HTTPS URL. Do not publish the relay to the internet without TLS.

## Enroll another computer

On the relay host:

```bash
fleet-relay enroll create --name workstation --db /var/lib/mcp-fleet/fleet.db
fleet-relay token create --name cursor --machines laptop,workstation --db /var/lib/mcp-fleet/fleet.db
```

A token name can be reused after `token revoke`. `--machines '*'` allows every current and future machine. Prefer an explicit list.

On the computer:

```bash
fleet-agent enroll \
  --relay https://fleet.example.com \
  --code 'THE-CODE' \
  --name workstation \
  --root "$HOME/src" \
  --root "$HOME/notes"

fleet-agent run
```

The code matches one machine name, expires (default 15 minutes), and works once. Enrollment attempts are rate-limited per source address.

### Run the agent as a service

v0.1 does not register a system service for you. It prints a unit you can install.

Linux, as your user:

```bash
mkdir -p ~/.config/systemd/user
fleet-agent print-service systemd > ~/.config/systemd/user/mcp-fleet.service
systemctl --user daemon-reload
systemctl --user enable --now mcp-fleet.service
```

macOS, as your user:

```bash
fleet-agent print-service launchd > ~/Library/LaunchAgents/com.mcp-fleet.agent.plist
launchctl load ~/Library/LaunchAgents/com.mcp-fleet.agent.plist
```

Examples with placeholder paths live in [deploy/](deploy/). A Windows service installer is not included; run `fleet-agent run` under whatever supervisor you already use.

## Approval mode

Off by default. Turn it on with `fleet-agent run --approval`, or `"require_approval": true` in the agent config.

While it is on, `run_command`, `write_file`, `edit_file`, `start_job`, `cancel_job`, and the write side of `transfer_file` wait until you type `approve <id>` or `deny <id>` on the agent's stdin. Read-only tools are not gated. If stdin is not a terminal, the action is denied.

The relay's RPC timeout still applies, so approve before that call gives up. For a command you expect to outlive the chat, use `start_job` and approve the start.

## Security model

- **Client tokens** (`flt_...`) and **machine credentials** (`fmc_...`) are 32 random bytes. The database stores SHA-256 only. Comparison of a presented secret with the stored hash uses `crypto/subtle`.
- A token is scoped to a list of machine names. `list_machines` and every tool check that list. Revocation is a timestamp in SQLite and takes effect on the next HTTP request.
- Enrollment codes are single-use, short-lived, and stored hashed. The enroll endpoint does not distinguish a bad code from a used or expired one in the HTTP response.
- **Filesystem tools** (`read_file`, `write_file`, `edit_file`, `list_dir`, `search_files`, `git_status`, `git_diff`, transfer paths, and the working directory of a command) must resolve inside an allowed root. `..`, a symlink that points out of the root, and a sibling directory that merely shares a prefix are rejected. A default denylist blocks `.ssh`, `.gnupg`, `.aws`, private-key filenames, `*.pem`, and `*.key`. Add more patterns with the agent's `denylist` config. Set `disable_default_denylist` only if you mean to.
- **Non-command tools do not invoke a shell.** Search runs `rg` with the pattern as one argument, or walks the tree in process. Git is `git -C <dir> ...` with a fixed argument list.
- **`run_command` and `start_job` are a shell** (`sh -c` or `cmd /C`) as the user who started the agent. The sandbox checks the working directory. It does not stop the command from reading or writing anything that user can reach. That is what approval mode is for. Treat a client token like SSH access to those machines.
- The relay logs tool name and machine name. It does not log file bodies, command output, tokens, or credentials.
- Synchronous command output and file chunks exist only in the in-flight buffer. Job output exists only in the agent's ring buffer (about 256 KiB or 2000 lines, whichever comes first).

ChatGPT's connector UI and the Claude web connector want OAuth rather than a pasted bearer token. That is not in v0.1. The design is [docs/oauth.md](docs/oauth.md).

## Development

```bash
go vet ./...
go test ./...
```

CI runs those on Linux, macOS, and Windows. [`.goreleaser.yaml`](.goreleaser.yaml) builds `fleet-relay` and `fleet-agent` for linux, darwin, and windows on amd64 and arm64.

The MCP server uses the official [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) in stateless Streamable HTTP mode, which is what the current protocol revision expects. Machine connections use [`github.com/coder/websocket`](https://github.com/coder/websocket). State is SQLite through [`modernc.org/sqlite`](https://gitlab.com/cznic/sqlite), so the binaries do not need cgo.

## License

MIT. See [LICENSE](LICENSE).
