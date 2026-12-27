![mcp-fleet: a connector with three cords ending at a laptop, a desktop, and a server](assets/logo.png#gh-light-mode-only)
![mcp-fleet: a connector with three cords ending at a laptop, a desktop, and a server](assets/logo-dark.png#gh-dark-mode-only)

# mcp-fleet

Connect Codex or another MCP client to your computers through one relay. You choose the machines and actions each client can use. File tools stay within each agent's configured roots, while shell tools have the OS account's broader reach.

[Quickstart](#quickstart) · [Join another computer](#add-another-computer) · [Stable v0.5.0](#manual-setup) · [Changes since v0.4.0](#changes-since-v040) · [Private setup](#private-multi-machine-setup) · [Security](#security) · [CLI reference](#cli-reference) · [MCP tools](#mcp-tools) · [v0.5.0 test report](docs/testing/e2e-v0.5.0.md) · [MIT License](LICENSE) · [Go 1.25](go.mod)

## Quickstart

**Try Fleet on this computer first.** This preview includes a starter folder and an approval screen. The published [v0.5.0 release](https://github.com/MohamedGamalSalem/mcp-fleet/releases/tag/v0.5.0) still uses the [manual setup](#manual-setup).

1. **Start Fleet.** Extract the preview for your system. Keep the files together and open **Start Fleet**. Leave the Fleet window open.
2. **Unlock it.** Your browser opens a local page. Enter the one-time code shown in the Fleet window. The starter folder contains a sample README.
3. **Connect an app.** Select **Copy address**. In Codex or another local MCP app, add a server named `fleet-local`, select **Streamable HTTP** and paste the address. When the browser asks, check the app name and select **Allow read access**.

Try this request in your app.

> Use Fleet to read README.md on local and summarize it in one sentence.

Use **Open folder** to add copies of files you want approved apps to read. **Activity** shows which tools ran. **App access → Revoke** disconnects an app. **Stop Fleet** takes the workspace offline and keeps your approvals for the next start.

| System | Open after extracting |
| --- | --- |
| macOS | `Start Fleet.command` |
| Windows | `Start Fleet.cmd` |
| Linux | Run `Start Fleet.sh` in a terminal. If your file manager opens a text editor, run `sh "Start Fleet.sh"` in the extracted folder. |

**Using a source checkout?** With Go 1.25 or newer installed, run one command from the repository root.

```bash
go run ./cmd/fleet-relay quickstart --open
```

<details>
<summary>Addresses, Codex CLI, folders and saved access</summary>

- Without `--open`, visit the printed address yourself. The default is [http://127.0.0.1:8787/admin](http://127.0.0.1:8787/admin). Only apps on this computer can reach `http://127.0.0.1:8787/mcp`. A cloud-hosted connector cannot use your computer’s loopback address.
- Press Enter in the Fleet window for another one-time code. Each lasts 15 minutes. A signed-in browser can approve a read-only connection without another code. Keep the code private.
- If you use the Codex CLI, check `codex mcp get fleet-local` first. For an unused name, run `codex mcp add fleet-local --url http://127.0.0.1:8787/mcp`. If you already added this address, `codex mcp login fleet-local` starts another sign-in. Fleet never edits your client settings.
- `fleet-relay quickstart --root "/path/to/project"` shares one existing folder read-only. Start with a folder containing no private files. A client can send what it reads to its provider. Folder access includes new files. Changing the folder requires fresh approval. Returning to the same path restores its saved grants.
- Press Ctrl+C to stop. To change the port, run `fleet-relay quickstart --port 0` and use the printed address in your app. Choose a fixed port for repeat use.
- The sample lives under `mcp-fleet/quickstart/workspace` in your OS user configuration directory. Private state lives beside it under `profiles/<folder digest>`. This mode keeps its own database and machine identity, separate from `FLEET_DB` and `agent.json`. Keep the private state outside shared folders.
- No inbound LAN access, pairing, file changes, command execution, desktop control or background service. System health reporting is off unless you pass `--report-system`. Turning it on shares health with existing read clients for that run.

</details>

### Add another computer

Use a [private HTTPS relay](#private-multi-machine-setup) that you control. Quickstart stays local. **Join Fleet** needs an existing relay, which can read the folder you choose.

1. In the relay dashboard, open **Pair**. On the other computer, open **Join Fleet** from the extracted preview, or run `fleet-agent join`.
2. Paste the relay address. Choose a name and one folder. Press Enter at the folder prompt for a new, empty `Fleet Shared` folder in your home directory. Review the details before typing `yes`.
3. Check the device name in **Pair** and enter the code from the other computer within 10 minutes. Once approved, it connects automatically. Leave its window open. Run **Join Fleet** again to reconnect.

The device enforces read-only access even if an app requests broader permissions. On a new OAuth approval, one available machine starts with only `read` selected. When several are available, choose one with **Select read only**. Existing grants keep their permissions.

## Manual setup

<details>
<summary>Install v0.5.0, build individual binaries, or run the relay and agent separately</summary>

Download the [v0.5.0 release](https://github.com/MohamedGamalSalem/mcp-fleet/releases/tag/v0.5.0).

| Platform | `amd64` archive | `arm64` archive |
| --- | --- | --- |
| macOS | `mcp-fleet_0.5.0_darwin_amd64.tar.gz` | `mcp-fleet_0.5.0_darwin_arm64.tar.gz` |
| Linux | `mcp-fleet_0.5.0_linux_amd64.tar.gz` | `mcp-fleet_0.5.0_linux_arm64.tar.gz` |
| Windows | `mcp-fleet_0.5.0_windows_amd64.zip` | `mcp-fleet_0.5.0_windows_arm64.zip` |

Only the Linux `amd64` archive includes `fleet-tray`. All archives include `fleet-relay` and `fleet-agent`.

This path uses one computer and loopback only. It creates a disposable workspace, pairs one agent through the dashboard, and gives Codex read access to that workspace. No administrator account or public listener is needed. Keep the agent config outside the workspace root.

### Install a release

Use this path for the published v0.5.0 release or a separate relay and agent. After you install or extract a release, skip [Build the source](#build-the-source) and continue at [1. Create the disposable workspace](#1-create-the-disposable-workspace).

On macOS or Linux, run the version-pinned installer from a private temporary directory. The installer checks the archive against `checksums.txt`, then installs `fleet-relay` and `fleet-agent` into `$HOME/.local/bin` when `FLEET_PREFIX` is set as shown.

```bash
(
  set -e
  unset GITHUB_TOKEN FLEET_RELEASE_BASE
  installer_dir=$(mktemp -d)
  trap 'rm -rf "$installer_dir"' EXIT
  curl -fsSL \
    https://raw.githubusercontent.com/MohamedGamalSalem/mcp-fleet/v0.5.0/scripts/install.sh \
    -o "$installer_dir/install.sh"
  FLEET_VERSION=v0.5.0 FLEET_PREFIX="$HOME/.local/bin" sh "$installer_dir/install.sh"
)
export PATH="$HOME/.local/bin:$PATH"
fleet-relay --version
fleet-agent --version
```

Both version commands print `0.5.0`. Run `export PATH="$HOME/.local/bin:$PATH"` in each terminal that uses the installed binaries, or add `$HOME/.local/bin` to your shell profile so independent terminals find them.

For a manual macOS or Linux download, set `download_dir` to a new empty directory and `archive` to the archive from the table for your platform. Run these commands once to download, verify, extract, and use the binaries. The subshell stops if verification fails, so extraction and `PATH` setup happen only after a successful check.

```sh
download_dir="$HOME/mcp-fleet-download"
archive=mcp-fleet_0.5.0_linux_amd64.tar.gz
base=https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.5.0
(
  mkdir "$download_dir" || exit 1
  cd "$download_dir" || exit 1
  curl -fsSLO "$base/$archive" || exit 1
  curl -fsSLO "$base/checksums.txt" || exit 1
  entry=$(awk -v name="$archive" '$2 == name { print; exit }' checksums.txt) || exit 1
  test -n "$entry" || exit 1
  if command -v sha256sum >/dev/null 2>&1; then
    printf '%s\n' "$entry" | sha256sum -c - || exit 1
  else
    printf '%s\n' "$entry" | shasum -a 256 -c - || exit 1
  fi
  tar -xzf "$archive"
) &&
export PATH="$download_dir:$PATH" &&
fleet-relay --version &&
fleet-agent --version
```

Both version commands print `0.5.0`. In each separate terminal, run `export PATH="$HOME/mcp-fleet-download:$PATH"` for the default directory, or add your chosen download directory to your shell profile.

On Windows, set `$archive` to the `.zip` archive from the table for your platform. Run these PowerShell commands to download the archive and `checksums.txt`, verify the archive, extract it, and update `PATH`.

```powershell
$archive = "mcp-fleet_0.5.0_windows_amd64.zip"
$base = "https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.5.0"
Invoke-WebRequest "$base/$archive" -OutFile $archive
Invoke-WebRequest "$base/checksums.txt" -OutFile checksums.txt
$entries = @(Get-Content .\checksums.txt | Where-Object {
  $parts = $_ -split '\s+'
  $parts.Count -eq 2 -and $parts[1] -ceq $archive
})
if ($entries.Count -ne 1) { throw "checksums.txt must contain one entry for $archive" }
$expected = ($entries[0] -split '\s+')[0]
$actual = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash
if ($actual -ne $expected) { throw "checksum mismatch" }
Expand-Archive -Path $archive -DestinationPath "$HOME\mcp-fleet"
$env:PATH = "$HOME\mcp-fleet;$env:PATH"
fleet-relay --version
fleet-agent --version
```

Both version commands print `0.5.0`. Add `%USERPROFILE%\mcp-fleet` to your user `PATH` for independent terminals, or run the `$env:PATH` line in each terminal that uses the binaries.

The numbered manual steps below use Bash syntax. On Windows, run those steps in Git Bash or another Bash-compatible shell.

### Build the source

Choose this section only if you did not install a release. Build the relay and agent from a source checkout. Go 1.25 or newer is required, and these two binaries do not need cgo.

```bash
cd /path/to/mcp-fleet
mkdir -p "$HOME/mcp-fleet-demo/bin"
CGO_ENABLED=0 go build -o "$HOME/mcp-fleet-demo/bin/fleet-relay" ./cmd/fleet-relay
CGO_ENABLED=0 go build -o "$HOME/mcp-fleet-demo/bin/fleet-agent" ./cmd/fleet-agent
export PATH="$HOME/mcp-fleet-demo/bin:$PATH"
```

On Windows, run the equivalent `go build` commands in PowerShell and add the output directory to `PATH`. Unstamped builds from this branch print `dev`. Release builds carry the release version. Run `export PATH="$HOME/mcp-fleet-demo/bin:$PATH"` in each terminal that uses the source build, or add `$HOME/mcp-fleet-demo/bin` to your shell profile.

For a single computer, run `fleet-relay quickstart --open`. Continue below only to start the two processes separately.

You need three terminals. Keep each terminal in its role.

| Terminal | Role |
| --- | --- |
| 1 | Run `fleet-relay` |
| 2 | Pair `fleet-agent`, then keep it running |
| 3 | Use the dashboard, verify the machine, and run Codex |

### 1. Create the disposable workspace

The agent will expose only `$HOME/mcp-fleet-demo/workspace`. Keep relay state and the agent config outside that root.

```bash
mkdir -p "$HOME/mcp-fleet-demo/relay" "$HOME/mcp-fleet-demo/workspace"
chmod 700 "$HOME/mcp-fleet-demo"
printf '# Fleet demo\n\nThis is a disposable file for the first run.\n' > "$HOME/mcp-fleet-demo/workspace/README.md"
```

### 2. Terminal 1: start the relay

```bash
fleet-relay serve \
  --listen 127.0.0.1:8787 \
  --public-url http://127.0.0.1:8787 \
  --allow 127.0.0.1 \
  --db "$HOME/mcp-fleet-demo/relay/fleet.db"
```

Leave terminal 1 open.

### 3. Terminal 2: start device pairing

Omitting `--code` makes the agent print a one-time pairing code and wait for approval.

```bash
fleet-agent enroll \
  --relay http://127.0.0.1:8787 \
  --name laptop \
  --root "$HOME/mcp-fleet-demo/workspace" \
  --config "$HOME/mcp-fleet-demo/agent.json" \
  --no-keep-awake
```

### 4. Terminal 3: approve the device

Create the dashboard login code before other terminal commands so it remains unused.

```bash
fleet-relay oauth code --db "$HOME/mcp-fleet-demo/relay/fleet.db"
```

Open [http://127.0.0.1:8787/admin/pair](http://127.0.0.1:8787/admin/pair), enter that code, then enter the pairing code printed in terminal 2. Approval writes `agent.json` with mode `0600` on macOS and Linux. Enrollment prints `enrolled laptop` and exits.

Return to terminal 2 and start the agent.

```bash
fleet-agent run --config "$HOME/mcp-fleet-demo/agent.json"
```

### 5. Verify the local setup

In terminal 3, run these checks. A successful health check returns `{"ok":true}`. `machine list` should contain `laptop`. Refresh the dashboard and confirm that it shows `laptop` as online.

```bash
curl -fsS http://127.0.0.1:8787/healthz
fleet-relay --version
fleet-agent --version
fleet-relay machine list --db "$HOME/mcp-fleet-demo/relay/fleet.db"
```

### 6. Connect Codex with read-only access

First check whether the name `fleet` is already in your Codex configuration.

```bash
codex mcp get fleet
```

If that command finds an existing server, use `fleet-demo` for every Codex name below and change `[mcp_servers.fleet]` to `[mcp_servers.fleet-demo]`. Do not overwrite an existing setup.

Create a second one-time approval code before you add the relay. The first code was consumed by the dashboard login.

```bash
fleet-relay oauth code --db "$HOME/mcp-fleet-demo/relay/fleet.db"
```

Register the relay. Codex may start OAuth immediately after this command.

```bash
codex mcp add fleet --url http://127.0.0.1:8787/mcp
```

If the approval page opens, enter the new code there. If login does not start, run:

```bash
codex mcp login fleet
```

Use `codex mcp login fleet` later only when you need to reconnect.

In the published v0.5.0 release, each current machine starts with `read`, `write`, `shell`, `git`, and `transfer` checked. `browser` and `computer` are unchecked. The `*` row starts unchecked.

For this manual demo, make only the following selections. On this branch, the single-device default already matches them.

| Machine or row | Check | Uncheck |
| --- | --- | --- |
| `laptop` | `read` | `write`, `shell`, `git`, `transfer`, `browser`, `computer` |
| Every other current machine | Nothing | All seven capabilities |
| `*` (`all current and future machines`) | Nothing | `read`, `write`, `shell`, `git`, `transfer`, `browser`, `computer` |

Recheck the whole page before approval.

`read` permits `read_file`, `list_dir`, and `search_files` on the approved machine. It does not permit writes or commands.

If the approval code is rejected, the page keeps the submitted selections that are still supported. An explicitly empty selection also remains empty. Enter a current one-time code and retry. If the request itself expires, create a new one, then repeat the machine and capability selection before approval.

Codex can ask before each MCP tool call. To set per-call approval explicitly, merge this value into the existing `[mcp_servers.fleet]` table created by `codex mcp add`. Do not add a second table.

```toml
[mcp_servers.fleet]
url = "http://127.0.0.1:8787/mcp"
default_tools_approval_mode = "prompt"
```

### 7. Run the first read-only task

Open Codex in the disposable workspace and ask a task that needs one machine and no shell.

```bash
cd "$HOME/mcp-fleet-demo/workspace"
codex
```

```text
Use Fleet to list my machines, then read README.md from laptop's allowed root and summarize it in one sentence. Do not use shell.
```

A successful trace can look like this.

| Tool call | Example result |
| --- | --- |
| `list_machines` | `laptop` is connected |
| `read_file` | The demo file says it is a disposable document for the first run |
| Final answer | The file is a short disposable demo document for the first run |

If Codex calls `read_file` before `list_machines`, that is also valid. The relay checks the approved machine and capability on every call.

</details>

<picture>
  <source media="(prefers-reduced-motion: no-preference)" srcset="assets/fleet-disk-space.gif">
  <img src="assets/dashboard.png" alt="Fleet dashboard showing laptop, relay-host, and workstation online with low disk space on workstation">
</picture>

*With three machines online, select **Attention** and expand `workstation` to find the drive running low on space. All data is simulated.*

## What it does

`fleet-relay` is the only process that accepts connections. It serves MCP over Streamable HTTP at `/mcp`. Each controlled computer runs `fleet-agent`, which opens an outbound WebSocket to the relay.

The relay routes each tool call to an approved machine. It stores machine records, token hashes, pairing records, job metadata, and a redacted audit log. File contents and command output stay off the relay except while they are in flight.

| Ask your client | Fleet can use |
| --- | --- |
| "Read the README and list the open TODOs." | `read_file` and `search_files` |
| "Show the branch and uncommitted files." | `git_status` |
| "Check memory, CPU, uptime, and free disk space." | `list_machines` on reporting agents with `read` access |
| "Run this long test and follow its output." | `start_job` and `job_logs` |
| "Copy the report from `laptop` to `workstation`." | `transfer_file` with `transfer` on both machines |

The client can use only the machines and capabilities approved for its grant.

## Sandbox boundaries

The relay and agent have different jobs. The relay stores metadata and routes calls. The agent exposes local files and actions to an approved client.

- File tools resolve inside the agent's `--root` entries. The first root is the base for relative paths.
- A `read` grant can read every non-denylisted file under every allowed root. Put only intended project files there.
- `run_command`, `start_job`, and the interactive session tools run as the OS account that started `fleet-agent`. Their working directory is checked against the allowed roots. The commands can reach anything that OS account can access. The command policy rejects privilege escalation such as `sudo`, plus power-off commands and some named wrappers. This string check is not a shell sandbox.
- A `transfer` grant on both machines lets `transfer_file` read from the source root and write under the destination root without separate `read` or `write` grants. Each path must still resolve inside that machine's roots and pass its denylist. When the destination agent has `require_approval` enabled, its first write chunk needs local approval. The source agent does not require approval for the read.
- The agent shell account can read its own `agent.json` and machine credential. A shell-capable client can do the same.
- A separate relay account, a separate agent account, and an empty first working folder reduce this risk. Grant `read` first. Add `write` when the client must edit files and `transfer` only for an intended file flow. Add `git` or `shell` only when that client and machine need them.
- Codex may have broad abilities on its own computer. The Fleet grant controls only calls made through this MCP server.

Do not place owner credentials, the relay database, TLS private keys, or unrelated personal files inside an agent's allowed roots or within reach of its OS account.

## Changes since v0.4.0

`v0.5.0` includes the following changes from `v0.4.0`.

- Authenticated `/admin` views show system specifications, CPU, memory, disks, uptime, stale samples, and low-disk attention for connected reporting agents.
- `/admin/clients` lists static client-token grants with machine and capability scope, status, expiry, and last use. It does not reveal the raw token.
- `list_machines` can return optional `system` and `system_updated_at` fields for a connected, unpaused reporting agent when the client has `read` access to that machine.
- Older agents omit both fields.
- The stricter default denylist and case-insensitive matching described in the configuration reference change behavior from `v0.4.0`.

System reporting is off by default. On this branch, run `fleet-agent report-system on` or `fleet-agent report-system off` and restart the agent. Add `--config PATH` for a non-default config. The command preserves the agent identity, roots and unknown settings. Clients with read access can see the reported metrics.

<details>
<summary>Change system reporting with the older v0.5.0 binaries</summary>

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

This script path is for macOS and Linux. On Windows, use a JSON-aware editor and grant the agent account access to the file.

</details>

Start the foreground agent again, or restart the installed user service. Then ask Codex for health without granting a shell.

```text
Call list_machines and report laptop's health, RAM, uptime, and free disk space. Do not run shell commands.
```

The missing `shell` grant is what restricts the client. The prompt alone is not a security boundary. A response can contain this shape.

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

## Connect any MCP client

A client needs MCP Streamable HTTP support and OAuth discovery for the full flow. Use this URL shape, then complete the client's browser authorization.

```text
https://relay-host.your-tailnet.ts.net:8787/mcp
```

For a standalone relay, create a new one-time approval code before each OAuth login.

```bash
fleet-relay oauth code --db "$HOME/mcp-fleet-relay/data/fleet.db"
```

New authorization requests preselect `read` only when exactly one machine is available. With multiple machines, use **Select read only** to preview one device. The `*` row starts unchecked. You must still approve the request. If a submitted approval code is invalid, the page retains the submitted selections that remain supported, including a supported empty selection. Recheck every machine, capability, and the `*` row before approval. `list_machines` needs no capability grant.

| Capability | Tools |
| --- | --- |
| `read` | `read_file`, `list_dir`, `search_files` |
| `write` | `write_file`, `edit_file` |
| `shell` | commands, jobs, and interactive sessions |
| `git` | `git_status`, `git_diff` |
| `transfer` | reading the source and writing the destination with `transfer_file`. The grant must be present on both machines. |
| `browser` | the configured Playwright browser |
| `computer` | desktop screenshots and input on supported systems |

OAuth access tokens expire after one hour. The refresh token expires after 30 days from its issue time. Each refresh issues a new refresh token with a new 30-day lifetime and retires the old one. Use or replay of a retired refresh token revokes the token family. You can revoke the refresh grant earlier from the relay CLI or dashboard.

<details>
<summary>Static bearer token fallback</summary>

Use OAuth when the client supports it. A static bearer token is for a client that can send only an HTTP header. Create the smallest useful token.

```bash
fleet-relay token create \
  --name laptop-read \
  --machines laptop \
  --grant laptop=read \
  --ttl 24h \
  --db "$HOME/mcp-fleet-relay/data/fleet.db"
```

The raw token is shown once. Send it as `Authorization: Bearer <token>` on `/mcp`. Do not commit it. An omitted `--grant` gives every capability on the selected machines, so always name the machine and list its capabilities for a new static token.

Codex can read a bearer token from an environment variable.

```bash
export FLEET_TOKEN="<token-shown-once>"
codex mcp add fleet-static \
  --url http://127.0.0.1:8787/mcp \
  --bearer-token-env-var FLEET_TOKEN
```

A stdio-only client can bridge with `mcp-remote`.

```json
{
  "mcpServers": {
    "fleet": {
      "command": "npx",
      "args": [
        "-y",
        "mcp-remote",
        "http://127.0.0.1:8787/mcp",
        "--header",
        "Authorization: Bearer <token-shown-once>"
      ]
    }
  }
}
```

</details>

## Private multi-machine setup

If you already have a trusted relay, use [Join Fleet](#add-another-computer). To run your own relay, the following example uses an existing Tailscale network. The relay listens only on the tailnet.

<details>
<summary>Set up a private tailnet relay</summary>

Run the relay under its own OS account. Give each agent account only the first working folder and project roots that it needs. Use your platform's user tools to create these accounts.

On the relay host, set generic values for your tailnet. Replace the addresses before you continue.

```bash
RELAY_HOST="relay-host.your-tailnet.ts.net"
RELAY_IP="100.64.0.10"
CLIENT_ONE_IP="100.64.0.11"
CLIENT_TWO_IP="100.64.0.12"
mkdir -p "$HOME/mcp-fleet-relay/tls" "$HOME/mcp-fleet-relay/data"
chmod 700 "$HOME/mcp-fleet-relay"
cd "$HOME/mcp-fleet-relay/tls"
umask 077
tailscale cert "$RELAY_HOST"
```

Run `fleet-relay` with the tailnet address and the generated certificate. Include every permitted client tailnet address. The relay host's own agent address remains unnecessary unless that account also runs an agent.

```bash
fleet-relay serve \
  --listen "${RELAY_IP}:8787" \
  --public-url "https://${RELAY_HOST}:8787" \
  --tls-cert "${RELAY_HOST}.crt" \
  --tls-key "${RELAY_HOST}.key" \
  --allow "$CLIENT_ONE_IP" \
  --allow "$CLIENT_TWO_IP" \
  --db "$HOME/mcp-fleet-relay/data/fleet.db"
```

Once the relay is running, [Join Fleet](#add-another-computer) handles the read-only setup. For multiple folders or more permissions, create the state directory on each controlled computer before enrollment and use a dedicated account. The first `--root` is the directory that the client should treat as its working folder.

```bash
mkdir -p "/path/to/agent/state"
fleet-agent enroll \
  --relay "https://relay-host.your-tailnet.ts.net:8787" \
  --name workstation \
  --root "/path/to/dedicated/working-folder" \
  --root "/path/to/project" \
  --config "/path/to/agent/state/agent.json"
```

Pair from `/admin/pair`. Stop the foreground agent before installing the user service.

```bash
fleet-agent service install --config "/path/to/agent/state/agent.json"
```

Tailscale certificates expire. Renew them before expiry, replace the certificate and key, and restart `fleet-relay`. Keep the private key in a directory that the agent accounts cannot read.

</details>

## MCP tools

<details>
<summary>Full generated tool reference</summary>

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

</details>

## Configuration and CLI reference

This reference describes the current source. The quickstart, guided join, read-only device mode, diagnostic and reporting commands are newer than v0.5.0.

<a id="cli-reference"></a>

<details>
<summary>Open the full relay, agent, service, and limits reference</summary>

### fleet-relay

`FLEET_DB` supplies the default database path for standalone commands. An explicit `--db` wins. Quickstart has its own per-folder state.

| Command | Flags |
| --- | --- |
| `quickstart` | `--open` (launch a browser and enable Open folder), `--root DIR` (one read-only project), `--port` (default `8787`, `0` selects a free port), `--report-system` (opt in for this run) |
| `serve` | `--listen` (default `127.0.0.1:8787`), `--db` (default `./data/fleet.db` or `FLEET_DB`), `--catalog` (default `catalog.json` next to the database), `--public-url` (origin clients use), `--tls-cert`, `--tls-key`, `--client-ca` (require a client certificate signed by this PEM CA), `--allow` (repeatable source IP or CIDR, omit to allow every source) |
| `token create` | `--name`, `--machines` (comma-separated names, or `*`), `--ttl` (optional, `0` means no expiry), `--grant machine=read,write,shell,git,transfer,browser,computer` (repeatable, omit for every capability), `--db` |
| `oauth code` | `--ttl` (default `15m`), `--db` |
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

The standalone relay’s HTTP routes include `POST/GET/DELETE /mcp`, `GET /healthz`, `POST /api/v1/enroll`, `GET/POST /api/v1/pair`, `GET /agent/ws`, `GET /admin`, `GET/POST /admin/pair`, the OAuth discovery routes, `/authorize`, `/token`, `/register`, and `/revoke`.

When building the Docker image behind a private package proxy, you can supply a CA bundle with `docker build --secret id=go_ca,src=/path/to/bundle.pem -t mcp-fleet .`. Only the Go dependency download uses it.

A name matches `[A-Za-z0-9][A-Za-z0-9_-]{0,63}`. `--machines '*'` allows every current and future machine. Revoke a machine before enrolling the same name again.

### fleet-agent

| Command | Flags |
| --- | --- |
| `join` | `--config PATH` (optional). Guides read-only pairing or resumes an existing read-only device. |
| `doctor` | `--config PATH`. Checks folders, file permissions, TLS settings and the public health endpoint without sending the machine credential. It does not test live agent authentication. |
| `report-system on` / `off` | `--config PATH`. Saves a choice for the next agent start. |
| `enroll` | `--run` (start in foreground after pairing), `--read-only` (enforce file reads, listing and search only), `--report-system` (persist opt-in), `--relay` (HTTP or HTTPS base URL), `--name`, `--root` (repeatable), `--code` (optional pre-shared enrollment code), `--config`, `--approval`, `--no-keep-awake`, `--browser-origin` (repeatable HTTP or HTTPS origin), `--computer-use`, `--docker-sandbox`, `--docker-image` (default `alpine:3.22`), `--docker-network` (default `none`), `--tls-cert` and `--tls-key` (client certificate), `--tls-ca` (PEM CA for the relay certificate) |
| `run` | `--config`, `--report-system` or `--report-system=false` (override this run), `--approval`, `--no-keep-awake`, `--browser-origin` (repeatable), `--computer-use` |
| `service install` | `--config`, writes and loads a user-level systemd unit, launchd agent, or Windows logon task |
| `service start` / `stop` / `restart` | Controls the installed service or task for the current OS account |
| `service uninstall` | Removes the installed service or task |
| `service status` | Prints `installed`, `running`, and `enabled` |
| `print-service` | `systemd`, `launchd`, or `task`, plus optional `--config`, prints the unit without installing it |
| `fleet-tray` | `--config`, menu-bar app when built with `-tags tray`, command-line `status`, `keep-awake`, `logs`, and `service` work without cgo |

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

`denylist` entries are extra `filepath.Match` patterns on each path component. Matching ignores case in `v0.5.0`. The default denylist applies unless `disable_default_denylist` is true. It covers `.ssh`, `.gnupg`, `.aws`, `.env`, `.env.*`, `id_rsa`, `id_ed25519`, `id_ecdsa`, `id_dsa`, `agent.json`, `agent.json.status`, `*.p12`, `*.pfx`, `*.jks`, `*.pem`, `*.key`, and `*.ppk`.

The `credential` field is a machine secret. Enrollment writes it in a mode `0600` file on Unix-like systems. Keep that protection after any manual edit and never commit the file.

`docker_sandbox` runs `run_command` and `start_job` in a container. File tools stay on the host. The container mounts only the allowed roots, drops capabilities, uses a read-only root filesystem, and does not receive the agent process environment. The default image is `alpine:3.22`, the default network is `none`, and the image must provide `sh`.

Set `"docker_network": "bridge"` in `agent.json` when a command needs the default Docker network. Start with `--docker-sandbox`, enroll, then edit the generated config. Enrollment without `--docker-network` writes no `docker_network` field, so the default remains `none`. An explicit network connection expands what the command can reach.

With `require_approval` or `fleet-agent run --approval`, file writes and edits, shell commands and jobs, interactive session starts and input or kill operations, mutating browser actions, desktop screenshots and input wait for `approve <id>` or `deny <id>` on stdin. The first write chunk of a `transfer_file` operation also needs approval on the destination agent when approval is enabled there. A source read needs no separate approval. A user service has no terminal approver, so gated actions are denied. Use Codex-side prompts and narrow grants for unattended operation.

`browser_origins` enables the Playwright browser tool for exact HTTP or HTTPS origins. A browser call also needs the OAuth or static `browser` grant. Each redirect is checked against the exact origin list, so a hop to another origin fails. A hostname is blocked from resolving to loopback, private, link-local, or other restricted addresses unless you explicitly allow `localhost` or that exact literal IP. `computer_use` is off by default and is available only on supported macOS and Windows hosts.

`keep_awake` defaults to on. `--no-keep-awake` or `"keep_awake": false` lets the computer sleep while commands and jobs run.

### Service behavior

`fleet-agent service install` starts the agent at login and configures it to restart after a crash. It writes a systemd user unit on Linux, a launchd agent on macOS, or a logon-triggered scheduled task on Windows.

By default on Linux it writes `~/.config/systemd/user/mcp-fleet-agent.service` and enables it with `systemctl --user`. A computer that boots without a graphical login also needs `loginctl enable-linger "$USER"` for the agent account.

On macOS it writes `~/Library/LaunchAgents/com.mcp-fleet.agent.plist` and loads it with `launchctl bootstrap`. On Windows it creates the `mcp-fleet-agent` scheduled task because `fleet-agent` is not a Windows service binary.

The installer writes to `FLEET_PREFIX` when it is set, otherwise to `/usr/local/bin` when that directory is writable, and otherwise to `$HOME/.local/bin`. The service files live in per-user locations. Administrator access is not part of the normal setup.

### Limits

| Item | Value |
| --- | --- |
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

</details>

## Security

- The local starter binds to `127.0.0.1`, rejects alternate hostnames and accepts no device enrollments. The relay and device both restrict tools. Only `list_machines`, `search_tools`, `list_dir`, `read_file` and `search_files` are available.
- A joined agent enforces `read_only` locally. Older versions, including v0.5.0, do not understand that field. Before downgrading, stop the device and revoke its access. Use only a relay you trust, limit its grants too, and keep secrets outside shared folders.
- Client tokens (`flt_`), refresh tokens (`frt_`), client secrets (`fcs_`), and machine credentials (`fmc_`) use 32 random bytes. The relay stores SHA-256 hashes. The SQLite file, WAL files, and agent config use mode `0600` on Unix-like systems.
- OAuth access tokens are bound to the MCP resource URL. Static tokens have no audience and no expiry unless `--ttl` is set. An omitted static grant means every capability, so use `--grant` on every static token.
- New approval pages leave write, shell, git, transfer, browser, computer and all future machines unchecked. Adding permissions requires an explicit choice. Revoke unwanted older grants under Clients.
- The `v0.5.0` release can expose system telemetry through `list_machines` with a `read` grant. The sample excludes file contents, paths, environment values, and command output. It can still reveal CPU, OS, memory, disk capacity, uptime, and current activity to every client with `read` on that machine.
- Pairing codes and approval codes are shown once, stored hashed, and expire. Generate a new code after expiry. A used code cannot be replayed.
- `--allow` limits TCP source addresses. It does not account for `X-Forwarded-For`. When a reverse proxy terminates TLS, configure source restrictions at that proxy or terminate TLS directly on the relay.
- `--client-ca` requires a client certificate on every TLS connection, including agents. Hosted browser clients may not support client certificates.
- File tools resolve paths through the sandbox. The shell tools run as the agent account and can read beyond `--root`. Use a dedicated account, the Docker sandbox where appropriate, narrow grants, and Codex-side prompts.
- The agent shell account can read the machine credential in its own config. Keep the relay database, TLS key, and owner credentials out of that account's reach. A shell grant is equivalent to that account's operating-system access.
- `run_command` and `start_job` reject privilege escalation and shutdown commands by checking the command string. Treat that as a guardrail, not a complete sandbox.
- A second live agent for the same machine is rejected. The relay keeps the connected process and rejects the newcomer.
- Every tool call creates a redacted audit event. File bodies, environment values, typed text, recognized secret shapes, and structured URL user information, query strings, and fragments are removed. Hostnames and paths can remain, and error text can include paths or constants from command wrappers. Keep secrets out of paths, arguments, and wrapper text.
- Checksum verification protects download integrity for the selected archive. It does not replace account security for the repository, release workflow, or machine that publishes binaries.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| No browser appeared | Open the dashboard address printed in the Fleet window. On macOS or Windows, check that you extracted the whole archive. |
| The code was rejected | Press Enter in the local Fleet window for a fresh sign-in code. Pairing a different device uses a separate code from Join Fleet. |
| Port 8787 is busy | Check for another Fleet window. Use `fleet-relay quickstart --port 0` to pick an available port and copy the new address. |
| `quickstart` or `join` is unknown | Check `--version`. The published v0.5.0 binaries use the manual setup. Use a matching preview or this source checkout for the guided flow. |
| A joined device is offline | Run `fleet-agent doctor` with the same `--config` if needed. Check the device on the relay dashboard. Use Join Fleet again to reconnect. |
| `fleet-relay` or `fleet-agent` is not found | Run `export PATH="$HOME/.local/bin:$PATH"` in that terminal and add the same directory to your shell profile for independent terminals. Source builds use `$HOME/mcp-fleet-demo/bin`. |
| The pairing code expired | Run `fleet-agent enroll` again without `--code`, then approve the new code within 10 minutes. |
| The dashboard shows the machine as offline | Confirm terminal 2 is still running `fleet-agent run --config "$HOME/mcp-fleet-demo/agent.json"`. Check the relay URL and TLS trust. |
| Codex gets an authentication error | Create a new code with `fleet-relay oauth code`, then run `codex mcp login fleet`. Each approval code works once. |
| Codex cannot reuse the name `fleet` | Check `codex mcp get fleet` before adding a server. If the name exists, use a unique name such as `fleet-demo` for `add`, `login`, and the TOML table. |
| A tool reports a missing capability | Revoke that grant or client in `/admin/clients`, then log in again with only the required capabilities selected. |
| `machine already connected` appears | Only one agent process can use a machine name. Stop the foreground process before starting the installed service. |
| OAuth works but a private hostname does not connect | Confirm both devices are on the tailnet and that the agent trusts the relay certificate. |
| A v0.5.0 health field is missing | Confirm `v0.5.0` is running, `report_system` is true, the agent is online and unpaused, and the client has `read` access to that machine. Older agents omit the fields. |

## Roadmap

[ROADMAP.md](ROADMAP.md) covers later work. P2P transfer, fan-out, upstream MCP proxying, and additional command isolation remain later items.

## Contributing

Go 1.25 or newer and no cgo are required for the relay and agent.

```bash
go test ./...
go vet ./...
go run ./tools/gendocs -check
```

To add a tool, extend `Catalog` in `internal/relay/catalog.go`, register the handler, then run `go run ./tools/gendocs`. The [CI workflow](.github/workflows/ci.yml) runs `-check` and fails if the generated table drifts. See [AGENTS.md](AGENTS.md).

## License

MIT. See [LICENSE](LICENSE).
