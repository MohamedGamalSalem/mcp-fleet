# MCP Fleet configuration and CLI reference

[Back to mcp-fleet](../README.md) · [Quickstart](quickstart.md) · [Manual setup](install.md) · [Private relay](relay.md)

This reference covers [v0.7.1](install.md), including the [dashboard terminal](#dashboard-terminal), desktop installer, Quickstart, guided pairing, read-only mode and diagnostics.

- [Relay commands](#fleet-relay) and [agent commands](#fleet-agent)
- [Agent configuration](#agent-configuration), [services](#service-behavior) and [limits](#limits)
- [System reporting](#system-reporting) and [changes since v0.4.0](#changes-since-v040)
- [Sandbox boundaries](#sandbox-boundaries), [security](#security) and [troubleshooting](#troubleshooting)

The examples assume the [command-line programs](install.md#choose-your-download) are on your `PATH`. With a desktop installation, open a terminal in the [installed program folder](install.md#where-to-find-fleet-next-time) and use `./fleet-relay` or `./fleet-agent` on macOS and Linux, `.\fleet-relay.exe` or `.\fleet-agent.exe` in PowerShell.

## fleet-relay

`FLEET_DB` supplies the default database path for standalone commands. An explicit `--db` wins. Quickstart has its own per-folder state.

| Command | Flags |
| --- | --- |
| `install` | Copies the two adjacent programs and adds Start Fleet, Join Fleet and Fleet Dashboard for this user. `--open` starts Quickstart after installation. |
| `quickstart` | `--open` (launch a browser and enable Open folder), `--root DIR` (one read-only project), `--port` (default `8787`, `0` selects a free port), `--report-system` (opt in for this run) |
| `serve` | `--listen` (default `127.0.0.1:8787`), `--db` (default `./data/fleet.db` or `FLEET_DB`), `--catalog` (default `catalog.json` next to the database), `--public-url` (origin clients use, set to the full HTTPS origin with a DNS hostname for [dashboard passkeys](relay.md#sign-in-with-a-passkey)), `--tls-cert`, `--tls-key`, `--client-ca` (require a client certificate signed by this PEM CA), `--allow` (repeatable source IP or CIDR, omit to allow every source) |
| `token create` | `--name`, `--machines` (comma-separated names, or `*`), `--ttl` (optional, `0` means no expiry), `--grant machine=read,write,shell,git,transfer,browser,computer` (repeatable, omit for every capability), `--db` |
| `oauth code` | `--ttl` (default `15m`). Database selection in order of precedence is `--db`, `FLEET_DB`, [running Linux system service](oauth.md#standalone-relay), then an existing `./data/fleet.db`. |
| `oauth client list` / `oauth client revoke` | `--db`, revoke takes `--id` |
| `oauth grant list` / `oauth grant revoke` | `--db`, revoke takes `--id` |
| `token list` / `token revoke` | `--db`, revoke takes `--name` |
| `enroll create` | `--name`, `--ttl` (default `15m`), `--db` |
| `devices list` | `--db` |
| `devices approve` | pairing code, `--db` |
| `devices revoke` | `--name`, `--db` |
| `machine list` / `machine revoke` | `--db`, revoke takes `--name` |
| `audit list` | `--limit` (default 50, newest first), `--tool`, `--machine`, `--db` |
| `catalog list` | `--file`, `--db` |
| `catalog search` | `--query`, `--file`, `--db` |
| `catalog hide` / `catalog show` | `--name`, `--file`, `--db` |
| `catalog alias` / `catalog unalias` | alias takes `--name` and `--as`, unalias takes `--as`, both take `--file` and `--db` |

The standalone relay’s HTTP routes include `POST/GET/DELETE /mcp`, `GET /healthz`, `POST /api/v1/enroll`, `GET/POST /api/v1/pair`, `GET /agent/ws`, `GET/POST /admin`, `GET/POST /admin/pair`, the OAuth discovery routes, `/authorize`, `/token`, `/register`, and `/revoke`.

When building the Docker image behind a private package proxy, you can supply a CA bundle with `docker build --secret id=go_ca,src=/path/to/bundle.pem -t mcp-fleet .`. Only the Go dependency download uses it.

A name matches `[A-Za-z0-9][A-Za-z0-9_-]{0,63}`. `--machines '*'` allows every current and future machine. Revoke a machine before enrolling the same name again.

## fleet-agent

| Command | Flags |
| --- | --- |
| `dashboard` | Opens the saved relay’s `/admin` page. `--config PATH` selects another agent file. `--relay URL` uses a trusted HTTPS address instead. `--print` prints the link without opening a browser. Plain HTTP works only on loopback. |
| `join` | `--config PATH` (optional). Guides read-only pairing or resumes an existing read-only device. |
| `doctor` | `--config PATH`. Checks folders, file permissions, TLS settings and the public health endpoint without sending the machine credential. It does not test live agent authentication. |
| `report-system on` / `off` | `--config PATH`. Saves a choice for the next agent start. |
| `enroll` | `--run` (start in foreground after pairing), `--read-only` (enforce file reads, listing and search only), `--report-system` (persist opt-in), `--relay` (HTTP or HTTPS base URL), `--name`, `--root` (repeatable), `--code` (optional pre-shared enrollment code), `--config`, `--approval`, `--no-keep-awake`, `--browser-origin` (repeatable HTTP or HTTPS origin), `--computer-use`, `--docker-sandbox`, `--docker-image` (default `alpine:3.22`), `--docker-network` (default `none`), `--tls-cert` and `--tls-key` (client certificate), `--tls-ca` (PEM CA for the relay certificate) |
| `run` | `--config`, `--dashboard-terminal` (opt in for this run only), `--report-system` or `--report-system=false` (override this run), `--approval`, `--no-keep-awake`, `--browser-origin` (repeatable), `--computer-use` |
| `service install` | `--config`, writes and loads a user-level systemd unit, launchd agent, or Windows logon task |
| `service start` / `stop` / `restart` | Controls the installed service or task for the current OS account |
| `service uninstall` | Removes the installed service or task |
| `service status` | Prints `installed`, `running`, and `enabled` |
| `print-service` | `systemd`, `launchd`, or `task`, plus optional `--config`, prints the unit without installing it |
| `fleet-tray` | `--config`, menu-bar app when built with `-tags tray`, command-line `status`, `keep-awake`, `logs`, and `service` work without cgo |

### Agent configuration

The default config path is `$XDG_CONFIG_HOME` or the OS user config directory, followed by `mcp-fleet/agent.json`. On macOS that is `~/Library/Application Support/mcp-fleet/agent.json`. On Windows it is `%AppData%\mcp-fleet\agent.json`.

`join`, `enroll --run` and `enroll --read-only` require HTTPS away from loopback and keep the configuration outside every shared root. They refuse to replace an existing identity. For an advanced setup, use `fleet-agent enroll --relay URL --name laptop --root DIR --read-only --run`. Omitting `--read-only` on manual enrollment enables the normal tool set, subject to relay grants.

One process reads one config file. A second agent on the same OS account needs a separate `--config`. The user service is a singleton for that account, so installing a second service with another config replaces the first service definition.

```json
{
  "relay_url": "https://relay-host.your-tailnet.ts.net:8787",
  "name": "laptop",
  "machine_id": "mch_...",
  "credential": "fmc_...",
  "allowed_roots": ["/srv/project"],
  "denylist": ["*.keystore"],
  "require_approval": false,
  "read_only": false,
  "report_system": false,
  "disable_default_denylist": false,
  "keep_awake": true
}
```

`denylist` entries are extra `filepath.Match` patterns on each path component. Matching ignores case since `v0.5.0`. The default denylist applies unless `disable_default_denylist` is true. It covers `.ssh`, `.gnupg`, `.aws`, `.env`, `.env.*`, `id_rsa`, `id_ed25519`, `id_ecdsa`, `id_dsa`, `agent.json`, `agent.json.status`, `*.p12`, `*.pfx`, `*.jks`, `*.pem`, `*.key`, and `*.ppk`.

The `credential` field is a machine secret. Enrollment writes it in a mode `0600` file on Unix-like systems. Keep that protection after any manual edit and never commit the file.

### Command isolation and local approval

`docker_sandbox` runs `run_command` and `start_job` in a container. File tools stay on the host. The container mounts only the allowed roots, drops capabilities, uses a read-only root filesystem, and does not receive the agent process environment. The default image is `alpine:3.22`, the default network is `none`, and the image must provide `sh`.

Set `"docker_network": "bridge"` in `agent.json` when a command needs the default Docker network. Start with `--docker-sandbox`, enroll, then edit the generated config. Enrollment without `--docker-network` writes no `docker_network` field, so the default remains `none`. An explicit network connection expands what the command can reach.

With `require_approval` or `fleet-agent run --approval`, file writes and edits, shell commands and jobs, interactive session starts and input or kill operations, mutating browser actions, desktop screenshots and input wait for `approve <id>` or `deny <id>` on stdin. The first write chunk of a `transfer_file` operation also needs approval on the destination agent when approval is enabled there. A source read needs no separate approval. A user service has no terminal approver, so gated actions are denied. Use Codex-side prompts and narrow grants for unattended operation.

`browser_origins` enables the Playwright browser tool for exact HTTP or HTTPS origins. A browser call also needs the OAuth or static `browser` grant. Each redirect is checked against the exact origin list, so a hop to another origin fails. A hostname is blocked from resolving to loopback, private, link-local, or other restricted addresses unless you explicitly allow `localhost` or that exact literal IP. `computer_use` is off by default and is available only on supported macOS and Windows hosts.

`keep_awake` defaults to on. `--no-keep-awake` or `"keep_awake": false` lets the computer sleep while commands and jobs run.

## Dashboard terminal

[Open a terminal](relay.md#open-a-dashboard-terminal) as the relay owner. The dashboard uses the existing `/admin` handler and authenticated `/agent/ws` connection. No extra port or MCP tool is added.

- **Local opt-in.** Start a writable, manually enrolled agent with `fleet-agent run --dashboard-terminal` as a dedicated standard user. This setting is absent from saved configurations and installed services. Quickstart, read-only devices, Docker sandbox, local approval, root and elevated Windows processes cannot opt in. Older agents stay ineligible.
- **Network.** Use direct TLS on the configured HTTPS DNS origin, with the same host and port and an explicit private-only `--allow` list. Use individual addresses on loopback, a protected private LAN or a private overlay such as Tailscale. Both browser and agent must qualify. Public sources, unrestricted listeners without an allow list and forwarded requests cannot start a terminal. Keep access controls at the network boundary too. Never publish the relay through a tunnel or reverse proxy for this feature.
- **Owner verification.** Sign in with a passkey. Each activation needs another user-verified WebAuthn assertion for the selected device connection within two minutes. A code-only login, OAuth token, machine credential or static bearer token cannot open this shell. The relay checks the exact origin, session and CSRF token. The tab holds its ticket in memory. Terminal sessions are separate from MCP `session_*` and `shell` grants.
- **Account access.** The shell starts in the first allowed root. That directory and the file denylist do **not** confine commands. Even a standard user may be able to read the agent configuration, other credentials or private files. The dashboard does not filter individual commands or request elevation. Use a dedicated account without admin rights, sudo, access to privileged sockets or sensitive files. Never type credentials into Terminal.
- **Console.** macOS and Linux use an interactive Bash without profile or rc files when available, otherwise `/bin/sh`. Linux applies `no_new_privs` to the shell and descendants. Windows uses the system `cmd.exe /D` in a pseudoconsole (ConPTY). The agent passes a limited environment. Some programs may need a full path.
- **Audit.** Fleet records lifecycle events such as `terminal_open`, `terminal_exit` and `terminal_stop` with device and outcome. It does not record keystrokes, screen contents or session tickets in the audit log. The relay processes this data in memory. The operating system, programs you run and browser extensions may keep their own records.
- **Disconnect and revoke.** End session stops the shell. Closing or reloading the tab asks the relay to stop it. A short network interruption can retry in the same tab while the connection remains valid. New agent connections require new verification. Expiry, logout, passkey removal, pausing, renaming or revoking the machine also invalidate the session. The relay and agent enforce their own timeouts. Detached work can outlive a terminal, so check the target machine after an interruption. To disable new sessions, stop the agent and restart it without the flag.

## Service behavior

`fleet-agent service install` starts the agent at login and configures it to restart after a crash. It writes a systemd user unit on Linux, a launchd agent on macOS, or a logon-triggered scheduled task on Windows.

By default on Linux it writes `~/.config/systemd/user/mcp-fleet-agent.service` and enables it with `systemctl --user`. A computer that boots without a graphical login also needs `loginctl enable-linger "$USER"` for the agent account.

On macOS it writes `~/Library/LaunchAgents/com.mcp-fleet.agent.plist` and loads it with `launchctl bootstrap`. On Windows it creates the `mcp-fleet-agent` scheduled task because `fleet-agent` is not a Windows service binary.

The installer writes to `FLEET_PREFIX` when it is set, otherwise to `/usr/local/bin` when that directory is writable, and otherwise to `$HOME/.local/bin`. The service files live in per-user locations. Administrator access is not part of the normal setup.

## Limits

| Item | Value |
| --- | --- |
| dashboard terminal | one per device, up to 15 minutes or earlier owner login expiry |
| terminal inactivity | 2 minutes without input or 20 seconds without contact |
| terminal I/O | 8 KiB per input, 64 KiB per read, 256 KiB rolling output on the agent |
| `run_command` timeout | default 60 seconds, maximum 600 seconds |
| `start_job` timeout | `0` means none, maximum 86400 seconds |
| `write_file` body | 1 MiB |
| `transfer_file` | 64 MiB, 256 KiB chunks |
| tool text returned to the client | 256 KiB |
| tool image returned to the client | 1.5 MiB |
| job log ring | 256 KiB or 2000 lines |
| heartbeat | every 15 seconds, dropped after 45 seconds |
| enrollment, pairing, and OAuth attempts | separate 30 per minute limits per source IP |
| OAuth access token | 1 hour |
| OAuth refresh token | 30 days, rotated on use |
| authorization code | 10 minutes, single use |
| approval code | 15 minutes, single use |
| pairing code | 10 minutes, single use |

## System reporting

System reporting is **off by default**. When enabled, every app with `read` access to the machine can see its health data. You can inspect it on the [dashboard](relay.md#check-device-health) too.

### v0.6.0

- For the local starter, add `--report-system` to the Quickstart command. It applies to this run only.
- For an existing standalone device, run `fleet-agent report-system on` or `fleet-agent report-system off` and **restart the agent**. Add `--config PATH` if you use a custom path. The command preserves the identity, folders and unknown settings.
- `fleet-agent enroll --report-system` saves the preference at enrollment. `fleet-agent run --report-system` or `--report-system=false` overrides it for one run.

### v0.5.0

There is no reporting flag on the v0.5.0 binaries. To enable reporting, change `report_system` in the existing config. To turn it off, set it to `false` and restart the agent. Keep the original credential.

<details>
<summary>Update the v0.5.0 demo config with Python 3 on macOS or Linux</summary>

Stop the agent before editing its config.

This standard-library script preserves every existing value and sets `report_system` to `true` without printing the credential.

```bash
python3 - <<'PY'
import json
import os
import tempfile
from pathlib import Path

path = Path.home() / "mcp-fleet-demo" / "agent.json"
data = json.loads(path.read_text())
data["report_system"] = True
temporary = None
try:
    with tempfile.NamedTemporaryFile(
        mode="w",
        dir=path.parent,
        encoding="utf-8",
        delete=False,
    ) as output:
        temporary = Path(output.name)
        json.dump(data, output, indent=2)
        output.write("\n")
    os.replace(temporary, path)
finally:
    if temporary is not None and temporary.exists():
        temporary.unlink()
PY
```

If you use a different `--config` path, change `path` before you run the script. Keep the config outside the agent's allowed roots. Do not enroll again just to enable reporting. Re-enrollment replaces the machine credential.

</details>

On Windows, use a JSON-aware editor and keep the file readable only by the agent account.

### Check a reporting device

Start the foreground agent again, or restart the installed user service. Then ask Codex for health without granting a shell.

```text
Call list_machines and report laptop's health, RAM, uptime, and free disk space. Do not run shell commands.
```

Use a client with only `read` access. Permissions enforce the restriction even if the client ignores the prompt. Here is an example response for a reporting agent.

```json
{
  "name": "laptop",
  "online": true,
  "paused": false,
  "system_updated_at": "2026-12-13T19:00:00Z",
  "system": {
    "cpu_model": "Example CPU",
    "logical_cpus": 8,
    "os_version": "Example OS",
    "cpu_percent": 12.5,
    "memory_total": 17179869184,
    "memory_available": 8589934592,
    "uptime_seconds": 86400,
    "disks": [
      {
        "name": "/",
        "total": 536870912000,
        "free": 107374182400
      }
    ]
  }
}
```

The telemetry excludes file contents, environment values, file paths, and command output. Every client with `read` access to that machine can still see hardware, operating-system, capacity, uptime, and current activity values.

## Changes since v0.4.0

`v0.5.0` includes the following changes from `v0.4.0`.

- Authenticated `/admin` views show system specifications, CPU, memory, disks, uptime, stale samples, and low-disk attention for connected reporting agents.
- `/admin/clients` lists static client-token grants with machine and capability scope, status, expiry, and last use. It does not reveal the raw token.
- `list_machines` can return optional `system` and `system_updated_at` fields for a connected, unpaused reporting agent when the client has `read` access to that machine.
- Older agents omit both fields.
- The stricter default denylist and case-insensitive matching described in the configuration reference change behavior from `v0.4.0`.

## Sandbox boundaries

The relay and agent have different jobs. The relay stores metadata and routes calls. The agent exposes local files and actions to an approved client.

- File tools resolve inside the agent's `--root` entries. The first root is the base for relative paths.
- A `read` grant can read every non-denylisted file under every allowed root. Put only intended project files there.
- `run_command`, `start_job`, and the interactive session tools run as the OS account that started `fleet-agent`. Their working directory is checked against the allowed roots. The commands can reach anything that OS account can access. The command policy rejects privilege escalation such as `sudo`, plus power-off commands and some named wrappers. The string check alone cannot isolate shell commands.
- A `transfer` grant on both machines lets `transfer_file` read from the source root and write under the destination root without separate `read` or `write` grants. Each path must still resolve inside that machine's roots and pass its denylist. When the destination agent has `require_approval` enabled, its first write chunk needs local approval. The source agent does not require approval for the read.
- The agent shell account can read its own `agent.json` and machine credential. A shell-capable client can do the same.
- A separate relay account, a separate agent account, and an empty first working folder reduce this risk. Grant `read` first. Add `write` when the client must edit files and `transfer` only for an intended file flow. Add `git` or `shell` only when that client and machine need them.
- Codex may have broad abilities on its own computer. The Fleet grant controls only calls made through this MCP server.

Do not place owner credentials, the relay database, TLS private keys, or unrelated personal files inside an agent's allowed roots or within reach of its OS account.

## Security

- The local starter binds to `127.0.0.1`, rejects alternate hostnames and accepts no device enrollments. The relay and device both restrict tools. Only `list_machines`, `search_tools`, `list_dir`, `read_file` and `search_files` are available.
- A joined agent enforces `read_only` locally. Older versions, including v0.5.0, do not understand that field. Before downgrading, stop the device and revoke its access. Use only a relay you trust, limit its grants too, and keep secrets outside shared folders.
- Client tokens (`flt_`), refresh tokens (`frt_`), client secrets (`fcs_`), and machine credentials (`fmc_`) use 32 random bytes. The relay stores SHA-256 hashes. The SQLite file, WAL files, and agent config use mode `0600` on Unix-like systems.
- OAuth access tokens are bound to the MCP resource URL. Static tokens have no audience and no expiry unless `--ttl` is set. An omitted static grant means every capability, so use `--grant` on every static token.
- New approval pages in v0.6.0 leave write, shell, git, transfer, browser, computer and all future machines unchecked. Adding permissions requires an explicit choice. Revoke unwanted older grants under Clients.
- The `v0.5.0` release can expose system telemetry through `list_machines` with a `read` grant. The sample excludes file contents, paths, environment values, and command output. It can still reveal CPU, OS, memory, disk capacity, uptime, and current activity to every client with `read` on that machine.
- Pairing codes and approval codes are shown once, stored hashed, and expire. Generate a new code after expiry. A used code cannot be replayed.
- `--allow` limits TCP source addresses. It does not account for `X-Forwarded-For`. When a reverse proxy terminates TLS, configure source restrictions at that proxy or terminate TLS directly on the relay.
- `--client-ca` requires a client certificate on every TLS connection, including agents. Hosted browser clients may not support client certificates.
- File tools resolve paths through the sandbox. The shell tools run as the agent account and can read beyond `--root`. Use a dedicated account, the Docker sandbox where appropriate, narrow grants, and Codex-side prompts.
- The agent shell account can read the machine credential in its own config. Keep the relay database, TLS key, and owner credentials out of that account's reach. A shell grant is equivalent to that account's operating-system access.
- `run_command` and `start_job` reject privilege escalation and shutdown commands by checking the command string. These checks cannot fully isolate commands.
- A second live agent for the same machine is rejected. The relay keeps the connected process and rejects the newcomer.
- Every tool call creates a redacted audit event. File bodies, environment values, typed text, recognized secret shapes, and structured URL user information, query strings, and fragments are removed. Hostnames and paths can remain, and error text can include paths or constants from command wrappers. Keep secrets out of paths, arguments, and wrapper text.
- Checksum verification protects download integrity for the selected archive. It does not replace account security for the repository, release workflow, or machine that publishes binaries.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| No browser appeared | Open the dashboard address printed in the Fleet window. On macOS or Windows, check that you extracted the whole archive. |
| The code was rejected | Press Enter in the local Fleet window for a fresh sign-in code. Pairing a different device uses a separate code from Join Fleet. |
| Port 8787 is busy | Check for another Fleet window. Use `fleet-relay quickstart --port 0` to pick an available port and copy the new address. |
| `quickstart` or `join` is unknown | Check `fleet-relay --version` or `fleet-agent --version`. v0.5.0 uses manual setup. Install both [v0.7.1 programs](install.md) to use the guided flow. |
| Passkey sign-in is missing | Open the relay’s configured HTTPS hostname and port in a modern browser. [Save a passkey](relay.md#sign-in-with-a-passkey) after your first owner login. Quickstart always uses the Fleet window’s code. |
| A joined device is offline | Run `fleet-agent doctor` with the same `--config` if needed. Check the device on the relay dashboard. Use **Join Fleet** again to reconnect. |
| `fleet-relay` or `fleet-agent` is not found | Run `export PATH="$HOME/.local/bin:$PATH"` in that terminal and add the same directory to your shell profile for independent terminals. Source builds use `$HOME/mcp-fleet-demo/bin`. |
| The pairing code expired | For guided pairing, rerun `join`. For manual pairing, repeat your original `enroll` command with the same options and without `--code`. Refresh **Pair** and approve the new code within 10 minutes. |
| The dashboard shows the machine as offline | Confirm terminal 2 is still running `fleet-agent run --config "$HOME/mcp-fleet-demo/agent.json"`. Check the relay URL and TLS trust. |
| Codex gets an authentication error | In Quickstart, press Enter for a fresh code and run `codex mcp login fleet-local`. On a standalone relay, use `fleet-relay oauth code` with the same database, then `codex mcp login fleet`. Use the server name you registered. |
| Codex cannot reuse the name `fleet` | Check `codex mcp get fleet` before adding a server. If the name exists, use a unique name such as `fleet-demo` for `add`, `login`, and the TOML table. |
| A tool reports a missing capability | Revoke that grant or client in `/admin/clients`, then log in again with only the required capabilities selected. |
| `machine already connected` appears | Only one agent process can use a machine name. Stop the foreground process before starting the installed service. |
| OAuth works but a private hostname does not connect | Confirm both devices are on the tailnet and that the agent trusts the relay certificate. |
| A v0.5.0 health field is missing | Confirm `v0.5.0` is running, `report_system` is true, the agent is online and unpaused, and the client has `read` access to that machine. Older agents omit the fields. |

## Contributing

The relay and agent require Go 1.26.12 or newer. Both build with cgo disabled.

```bash
go test ./...
go vet ./...
go run ./tools/gendocs -check
```

To add a tool, extend `Catalog` in `internal/relay/catalog.go`, register the handler, then run `go run ./tools/gendocs`. The [CI workflow](../.github/workflows/ci.yml) runs `-check` and fails if the generated table drifts. See [AGENTS.md](../AGENTS.md).
