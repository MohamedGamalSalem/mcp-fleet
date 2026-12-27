# Roadmap

## Historical releases through v0.4.0

- OAuth 2.1 for MCP clients, per-machine capability grants, refresh rotation, and optional expiry on static bearer tokens.
- Device pairing with `fleet-agent enroll` without `--code`, approval from `/admin/pair`, and `fleet-relay devices approve`.
- A private operator dashboard with devices, OAuth clients, OAuth grants, pause, revoke, rename, and the redacted audit log.
- `fleet-agent service install` for a systemd user unit, launchd agent, or Windows logon task.
- File tools, synchronous commands, durable jobs, interactive terminals, relayed file transfer, git tools, and the generated tool catalog.
- The optional Docker sandbox for `run_command` and `start_job`, `--allow`, `--client-ca`, and the checksum-verified installer.
- The Playwright `browser` tool and opt-in macOS and Windows desktop controls.

## v0.5.0

`v0.5.0` is available from the [v0.5.0 release](https://github.com/MohamedGamalSalem/mcp-fleet/releases/tag/v0.5.0). The release provides Linux and macOS `.tar.gz` archives and Windows `.zip` archives for amd64 and arm64. Compare each archive's SHA-256 hash with [`checksums.txt`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.5.0/checksums.txt). These changes differ from `v0.4.0`.

- Private dashboard health for connected reporting agents, including system specifications, CPU, memory, disks, uptime, stale samples, and low-disk attention.
- Dashboard rows for static client tokens with machine scope, capability scope, status, expiry, and last use.
- Optional heartbeat telemetry from agents with `"report_system": true` in the existing `agent.json`. The default is off, and there is no enrollment CLI flag.
- Optional `system` and `system_updated_at` fields in `list_machines` for connected, unpaused reporting agents when the client has `read` access to that machine. Older agents omit the fields.
- A stricter default denylist for agent config, environment files, DSA keys, and additional certificate, key store, and PuTTY key formats. Default and custom patterns match without case.
- Source builds need Go 1.25 or newer. Build `./cmd/fleet-relay` and `./cmd/fleet-agent` from the tagged source tree.

## v0.6.0

- [Desktop downloads](docs/install.md) for macOS, Windows and Linux include both amd64 and arm64. **Install Fleet** creates per-user shortcuts. **Start Fleet** also runs directly from the download.
- [Guided setup](README.md#quickstart) starts one local read-only workspace or joins a trusted HTTPS relay from a second computer.
- New approvals start with minimal permissions. The agent can enforce read-only access independently. Setup diagnostics and system reporting controls work with saved configurations.
- The installer verifies and stages both binaries before replacing either. It attempts rollback on a failed replacement.

## v0.6.1

- [Fleet Dashboard](docs/relay.md#sign-in-with-a-passkey) opens the connected relay from a desktop shortcut or `fleet-agent dashboard`.
- Passkeys support owner sign-in on a standalone HTTPS relay. The owner can remove a lost passkey and end every dashboard session. A one-time code remains available for recovery.
- Source builds use Go 1.26.12 or newer, including current standard-library security fixes. Desktop downloads include the compiled programs.

## v0.7.0

- [Dashboard Terminal](docs/relay.md#open-a-dashboard-terminal) opens a shell on an eligible Mac, Windows PC or Linux server after owner sign-in and a fresh passkey check.
- Agents opt in locally for one run. Quickstart, Join and app permissions stay unchanged. Session expiry, revocation and redacted audit records apply independently of MCP interactive sessions.

## Next

- **P2P or LAN file transfer.** `transfer_file` accepts only `mode=relay`. A future mode can negotiate a direct path while keeping the relay on the signaling path.
- **Fan-out.** Apply one prompt's tool calls to several machines with a per-machine result.
- **Proxy third-party MCP servers.** Register an upstream MCP server and expose its tools beside machine tools through the generated catalog.
- **Telegram and Slack chat bridges.** Use the same relay from another chat front end.
- **Ephemeral runners.** Register a temporary device type that exists for one job.

- Per-command approval that does not depend on the agent process stdin.
- A command policy narrower than the current agent-account shell.
- Stronger cancellation of a synchronous `run_command` when the MCP client disconnects. Today the command runs until it exits or its timeout, and the output is discarded if the client is gone. `start_job` is the path that is meant to outlive the chat.
