# End-to-end test, v0.1

Manual run of `main` at `9ee42c5` (PR #1), following the README, on Linux amd64 with Go 1.25. Docker and Caddy were not preinstalled; both were installed during this run. One product bug turned up. It is fixed on this branch, and the checks below were repeated against that build.

## Results

| Check | Result |
| --- | --- |
| `CGO_ENABLED=0 go build` of `fleet-relay` and `fleet-agent` | Pass. `version` prints `0.1.0`. GoReleaser is what stamps the release version into the binary. |
| `goreleaser release --snapshot --clean` | Pass. No git tag, so the snapshot version is `0.0.1-next`. Archives for linux/darwin/windows, amd64 and arm64, each contain `LICENSE`, `README.md`, `fleet-relay`, and `fleet-agent`. Repeated on this branch after the fix. |
| Plain binary relay on `127.0.0.1:8787` | Pass. `GET /healthz` returns `{"ok":true}`. No cleartext warning on loopback. |
| Cleartext warning on a non-loopback listen | Pass. `--listen 0.0.0.0:8792` logs the TLS error and still serves. |
| `docker compose up --build -d` | Pass. Image builds from the Dockerfile. Publish line is `127.0.0.1:8787->8787/tcp`. Container log includes the cleartext warning, because the process inside listens on `:8787`. `GET /healthz` on that loopback port returns ok. `docker compose exec` enrollment and token creation match the README. `/data/fleet.db` and its `-wal` sidecar are mode `0600`. |
| TLS in front of the relay (Caddy) | Pass, with the local setup noted below. `deploy/Caddyfile` is a separate public-name site block. A local file used `tls internal` on `localhost:8443` and proxied to `127.0.0.1:8787`. Health, enrollment, the agent WebSocket, and an MCP `run_command` all succeeded over `https://localhost:8443`, against the plain binary and against the compose relay. |
| Two agents, distinct names, roots, and config files | Pass. `laptop` rooted at `/tmp/e2e/laptop`, `workstation` at `/tmp/e2e/work`. |
| Token scoped to one machine, token scoped to both | Pass. |
| Official Go SDK client, every tool | Pass. See the tool table. |
| `mcp-remote` stdio bridge (Claude Desktop shape) | Pass. `npx -y mcp-remote` with a bearer header, driven by the Go SDK `CommandTransport`, called `list_machines`. The same call over the Caddy URL passed when `NODE_EXTRA_CA_CERTS` pointed at Caddy's local root. |
| Scoped token cannot call the other machine | Pass. Tool error contains `not allowed`. |
| Revoked token | Pass. Next HTTP call is `401`. |
| Path traversal | Pass. |
| Symlink escape | Pass. |
| Default denylist | Pass. Writing `.ssh/id_rsa` under an allowed root is rejected and the file is not created. |
| Offline machine | Pass. `machine "workstation" is offline`. |
| Second live agent, same credential | Pass. Newcomer logs `relay rejected hello: machine already connected` and backs off. The first agent still runs commands. |
| Enroll an active name again | Pass. `POST /api/v1/enroll` returns `401`. A used enrollment code also returns `401`. |
| `SIGTERM` kills the job tree and reports status | Fail on `9ee42c5`, pass after the fix. Details below. |
| SQLite and agent config mode `0600` | Pass. `fleet.db`, `fleet.db-wal`, `fleet.db-shm`, and each `agent.json`. |
| `transfer_file` mode `p2p` | Pass (rejected). |
| Client disconnect leaves a job running | Pass. `job_status` stayed `running` after the MCP session closed, until `cancel_job`. |

### Tools exercised

Client: `github.com/modelcontextprotocol/go-sdk` v1.9.0, `StreamableClientTransport`, bearer token, `http://127.0.0.1:8787/mcp`.

| Tool | Result |
| --- | --- |
| `list_machines` | Both machines, `"online": true`. |
| `write_file`, `read_file`, `edit_file` | `note.txt` went from `alpha beta` to `alpha gamma` on disk. |
| `list_dir` | Listed `note.txt`. |
| `search_files` | Found `gamma` under `*.txt`. |
| `run_command` | `echo` marker returned on stdout. |
| `git_status`, `git_diff` | `git init` in the laptop root; status listed `note.txt`; diff was non-empty. |
| `transfer_file` | 20 MiB (`20971520` bytes) from laptop to workstation, SHA-256 matched, mode `relay`. |
| `start_job`, `job_logs`, `job_status`, `cancel_job` | Job id returned, logs contained the marker, cancel moved status to `cancelled`. |

## Bug

On `9ee42c5`, `SIGTERM` to the agent process killed a job whose shell had backgrounded a child (`sleep 40 & …; sleep 40`). The relay row stayed `status: running`, and the process exited 1 printing `context canceled`.

The final job event was a WebSocket notification. `Notify` only waits until the frame is queued. Shutdown then cancelled the read context, and `coder/websocket` closes the TCP connection when that context ends, so the relay could drop the event. `Restart=on-failure` in `deploy/fleet-agent.service` would also restart the agent after that exit 1.

The fix makes a job event a request. The agent waits until the relay has stored the status, then closes the socket. `SIGINT` and `SIGTERM` exit 0. A dropped socket that is not process shutdown still does not cancel jobs.

Retest after the fix: the background child and the shell were dead, `job_status` was `cancelled` with `finished_at` set, and the agent log had no error line.

## Docs

The README matched the commands, flags, ports, and limits that this run used. Four places were easy to get wrong, and the README now says them outright:

- A second agent on the same account needs its own `--config`. `enroll` without `--config` overwrites the default file.
- Enrolling a name that is already active returns the same `401` as a bad code. Revoke the machine first. The relay log has the specific reason.
- After `SIGINT` or `SIGTERM` the process exits 0, once the final job status has been stored.
- `deploy/Caddyfile` expects a public name and binds ports 80 and 443. A machine with no public name needs `tls internal`. Go trusts the system store; Node (`mcp-remote`) does not, so it needs `NODE_EXTRA_CA_CERTS`.

Compose is loopback HTTP on purpose. TLS stays in the reverse proxy. That split is what the Docker section describes, and both halves ran.

`mcp-remote` logs an OAuth discovery attempt, then connects with the bearer header. OAuth remains the design in `docs/oauth.md`.

## Commands

Release and plain relay:

```bash
CGO_ENABLED=0 go build -o /tmp/e2e/bin/fleet-relay ./cmd/fleet-relay
CGO_ENABLED=0 go build -o /tmp/e2e/bin/fleet-agent ./cmd/fleet-agent
goreleaser release --snapshot --clean
fleet-relay serve --listen 127.0.0.1:8787 --db ./data/fleet.db
fleet-relay enroll create --name laptop --db ./data/fleet.db
fleet-relay enroll create --name workstation --db ./data/fleet.db
fleet-relay token create --name cursor --machines laptop --db ./data/fleet.db
fleet-relay token create --name both --machines laptop,workstation --db ./data/fleet.db
fleet-agent enroll --relay http://127.0.0.1:8787 --code 'THE-CODE' \
  --name laptop --root /tmp/e2e/laptop --config /tmp/e2e/cfg/laptop.json
fleet-agent run --config /tmp/e2e/cfg/laptop.json
```

The workstation agent was the same `enroll` / `run` pair with `--name workstation`, `--root /tmp/e2e/work`, and `--config /tmp/e2e/cfg/work.json`.

Compose, then Caddy in front of `127.0.0.1:8787`:

```bash
docker compose up --build -d
docker compose exec relay fleet-relay enroll create --name laptop --db /data/fleet.db
docker compose exec relay fleet-relay token create --name cursor --machines laptop --db /data/fleet.db
```

```caddyfile
{
	auto_https disable_redirects
}
localhost:8443 {
	tls internal
	reverse_proxy 127.0.0.1:8787
}
```

```bash
caddy run --config /tmp/e2e/Caddyfile
# Go clients picked up the root after update-ca-certificates.
# Node needed the file explicitly:
NODE_EXTRA_CA_CERTS=$HOME/.local/share/caddy/pki/authorities/local/root.crt \
  npx -y mcp-remote https://localhost:8443/mcp --header "Authorization: Bearer $TOKEN"
```

Stdio bridge against the plain relay:

```bash
npx -y mcp-remote http://127.0.0.1:8787/mcp --header "Authorization: Bearer $TOKEN"
```

Negative checks used the same MCP client. `fleet-relay token revoke --name cursor --db ./data/fleet.db` made the next call `401`. `kill -TERM` of the `fleet-agent` pid was the shutdown check. `stat -c '%a'` on the database and the agent configs was the mode check.
