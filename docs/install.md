# Install MCP Fleet v0.7.0

[Back to mcp-fleet](../README.md) · [Read your first file](quickstart.md) · [Command-line downloads](#choose-your-download) · [Private HTTPS relay](relay.md)

## Install for just your account

Choose your system, then extract the entire download. Fleet selects the right 64-bit programs for your computer, including Macs with Apple silicon and Windows on ARM. You don’t need Go, Git or administrator rights.

| Get MCP Fleet | Open the extracted **MCP Fleet** folder |
| --- | --- |
| [**Download for Mac**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/MCP-Fleet-macOS.zip) | Unzip, then double-click **Install Fleet.command**. |
| [**Download for Windows**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/MCP-Fleet-Windows.zip) | Right-click the ZIP → **Extract All**, then double-click **Install Fleet.cmd**. |
| [**Download for Linux**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/MCP-Fleet-Linux.tar.gz) | Extract, then run **Install Fleet.sh** as a program or use `sh "Install Fleet.sh"` in that folder. |

**Install Fleet** opens a browser with a sample folder. Keep the terminal open for the sign-in code. [Connect an app and read the sample](quickstart.md#connect-the-app). If you just want to try it, open **Start Fleet** from the extracted folder to skip installation. Only use **Join Fleet** with a [private relay](relay.md) you trust.

### Where to find Fleet next time

| System | How to start | Where the programs live |
| --- | --- | --- |
| macOS | Finder → Go → Home → Applications → MCP Fleet → **Start Fleet.command** | `~/Applications/MCP Fleet` |
| Windows | Search for **Start Fleet** in the Start menu | `%LOCALAPPDATA%\Programs\MCP Fleet` |
| Linux | Open **Start Fleet** in the applications menu | `~/.local/share/mcp-fleet/desktop` |

The installer copies just the two programs that match your computer and creates **Start Fleet**, **Join Fleet** and **Fleet Dashboard** shortcuts. It leaves your shell’s `PATH`, startup settings and app approvals alone. Windows uses the built-in Windows PowerShell to copy the files and create shortcuts. On Linux, a custom `XDG_DATA_HOME` replaces `~/.local/share`. If you use a locked-down computer, follow your organization’s software policy.

**Already joined a private relay?** Choose **Fleet Dashboard** in the same location or in the extracted folder. It opens your saved relay in your browser. If the agent runs under another account, paste the trusted HTTPS address when prompted. [Set up a passkey](relay.md#sign-in-with-a-passkey)

## Verify a download

Use the official [GitHub release](https://github.com/MohamedGamalSalem/mcp-fleet/releases/tag/v0.7.0). The Mac build is not notarized by Apple and the Windows build does not carry a publisher signature. If your system blocks Fleet, keep its protections enabled. A checksum detects a changed or incomplete file. It does not establish the publisher’s identity.

To check the file before opening it, find its name in [checksums.txt](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/checksums.txt). Open a terminal in the folder containing the downloaded archive and run the command for your system. Compare all 64 characters, ignoring capitalization. **Stop if they differ.**

| System | Command |
| --- | --- |
| Mac | `shasum -a 256 MCP-Fleet-macOS.zip` |
| Windows PowerShell | `Get-FileHash .\MCP-Fleet-Windows.zip -Algorithm SHA256` |
| Linux | `sha256sum MCP-Fleet-Linux.tar.gz` |

## Update or remove Fleet

- **Update a desktop install.** Choose **Stop Fleet** and stop any running **Join Fleet** session. Download the new version into a fresh folder, verify it and open **Install Fleet** again. When installation finishes, you can remove the extracted copy after closing the Fleet window.
- **Enable passkeys on an existing relay.** Upgrade the relay first. Use your private HTTPS hostname and port as `--public-url`, for example `https://relay.example.com:9443`. Browsers can sign in immediately after [one-time setup](relay.md#sign-in-with-a-passkey). Existing v0.6.0 agents can stay installed. Update the desktop download for the new **Fleet Dashboard** shortcut.
- **Upgrade a standalone relay or agent.** Back up the relay database and agent configuration privately while stopped. Update the programs in the location each service actually uses and restart with the same settings. The desktop installer leaves command-line and service installations alone. v0.5.0 did not enforce `read_only` on the agent. Review existing grants and revoke any you no longer need. [Permission details](reference.md#security)
- **Remove Fleet.** Revoke unwanted connections under **App access** before you stop Fleet. Remove only Fleet’s programs and shortcuts in the locations above. On Windows, open `shell:programs` in File Explorer and remove the three shortcuts in **MCP Fleet**. On Linux, remove `mcp-fleet-start.desktop`, `mcp-fleet-join.desktop` and `mcp-fleet-dashboard.desktop` in `~/.local/share/applications`. For portable use, remove the extracted folder.
- **Keep your files safe.** Removing the programs leaves the [starter folder and saved approvals](quickstart.md#other-folders-and-ports) in your user configuration directory. Reinstalling can restore access. Back up anything you want to keep before deleting saved data.

### Upgrade a private relay for Terminal

1. Wait for jobs and active shells to finish. Record the service paths and settings. Stop the relay and make a private backup of its database and configuration. Keep the old binaries for rollback.
2. Replace **fleet-relay** with the matching v0.7.0 binary. Start it with the same database and HTTPS origin, then check `fleet-relay --version` and sign in again with your passkey. Existing v0.6.1 agents can reconnect for their usual work. Existing pairings and app permissions stay in place.
3. Update **fleet-agent** on each selected machine when idle. Back up its private configuration first. Use the original file and check `fleet-agent --version`. Both programs should print `0.7.0`. You don’t need to enroll again.
4. [Check terminal eligibility](relay.md#open-a-dashboard-terminal) and opt in locally on a writable device only if needed. Installation and upgrades leave remote shells off. A read-only device stays read-only.

**To roll back to v0.6.1**, end sessions, stop the upgraded processes and restore the saved programs with their original flags. Omit `--dashboard-terminal`. The relay adds a table for passkey sign-in records that v0.6.1 ignores. Keep the current database so you retain any new revocations. If restoring an older backup becomes necessary, keep the relay isolated until you have reviewed and reapplied changes to permissions, credentials and revocations. [Upgrade test results](testing/e2e-v0.7.0.md)

## Choose your download

**Optional command-line setup.** Skip the rest of this guide if you used **Install Fleet** and just want the [sample workspace](quickstart.md#connect-the-app). For servers and scripts, the smaller archives below contain programs for one processor. You can also run `fleet-relay install --open` from an extracted archive to add the desktop shortcuts and open Quickstart.

Intel and AMD computers generally use **amd64**. Macs with an Apple chip and other 64-bit ARM devices use **arm64**. If you’re unsure on macOS, check **Apple menu → About This Mac**. On Windows, check **Settings → System → About → System type**. On Linux, `uname -m` prints `x86_64` for amd64 or `aarch64` for arm64.

| Platform | `amd64` archive | `arm64` archive |
| --- | --- | --- |
| macOS | [`mcp-fleet_0.7.0_darwin_amd64.tar.gz`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/mcp-fleet_0.7.0_darwin_amd64.tar.gz) | [`mcp-fleet_0.7.0_darwin_arm64.tar.gz`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/mcp-fleet_0.7.0_darwin_arm64.tar.gz) |
| Linux | [`mcp-fleet_0.7.0_linux_amd64.tar.gz`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/mcp-fleet_0.7.0_linux_amd64.tar.gz) | [`mcp-fleet_0.7.0_linux_arm64.tar.gz`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/mcp-fleet_0.7.0_linux_arm64.tar.gz) |
| Windows | [`mcp-fleet_0.7.0_windows_amd64.zip`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/mcp-fleet_0.7.0_windows_amd64.zip) | [`mcp-fleet_0.7.0_windows_arm64.zip`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/mcp-fleet_0.7.0_windows_arm64.zip) |

Only the Linux `amd64` archive includes `fleet-tray`. All archives include `fleet-relay` and `fleet-agent`.

## Install a release

Choose one method below. The commands download the archive for you and compare it with [checksums.txt](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/checksums.txt). Stop if verification fails. Once both commands print `0.7.0`, go to [Run the relay and agent](#run-the-relay-and-agent).

### macOS and Linux

Set `download_dir` to a new empty directory and `archive` to the archive from the table for your platform. Run these commands once to download, verify, extract, and use the binaries. The subshell stops if verification fails, so extraction and `PATH` setup happen only after a successful check.

```sh
download_dir="$HOME/mcp-fleet-download"
archive=mcp-fleet_0.7.0_linux_amd64.tar.gz
base=https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0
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

Both version commands print `0.7.0`. In each separate terminal, run `export PATH="$HOME/mcp-fleet-download:$PATH"` for the default directory, or add your chosen download directory to your shell profile.

### Windows

Start in an empty folder. If `$HOME\mcp-fleet` already exists, choose a different destination.

Set `$archive` to the `.zip` archive from the table for your platform. Run these PowerShell commands to download the archive and `checksums.txt`, verify the archive, extract it, and update `PATH`.

```powershell
$archive = "mcp-fleet_0.7.0_windows_amd64.zip"
$base = "https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0"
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

Both version commands print `0.7.0`. Add `%USERPROFILE%\mcp-fleet` to your user `PATH` for independent terminals, or run the `$env:PATH` line in each terminal that uses the binaries.

### Optional installer for macOS and Linux

For a per-user command-line install without desktop shortcuts, this example uses the [v0.7.0 install script](https://github.com/MohamedGamalSalem/mcp-fleet/blob/v0.7.0/scripts/install.sh) and pins the **binaries** to v0.7.0. It checks the archive and stages both programs before replacing any existing copies in `$HOME/.local/bin`. Review that location and stop existing Fleet processes before an upgrade.

```bash
(
  unset GITHUB_TOKEN FLEET_RELEASE_BASE
  installer=$(mktemp "${TMPDIR:-/tmp}/fleet-install.XXXXXXXX") || exit 1
  trap 'unlink "$installer"' EXIT
  curl -fsSL \
    https://raw.githubusercontent.com/MohamedGamalSalem/mcp-fleet/v0.7.0/scripts/install.sh \
    -o "$installer" || exit 1
  expected=0f11a98311372049bf48b20bffc3522a73032744da912d9a7fd69a62a0707336
  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum < "$installer") || exit 1
  else
    actual=$(shasum -a 256 < "$installer") || exit 1
  fi
  [ "${actual%% *}" = "$expected" ] || { echo "Installer checksum mismatch" >&2; exit 1; }
  FLEET_VERSION=v0.7.0 FLEET_PREFIX="$HOME/.local/bin" sh "$installer"
) &&
export PATH="$HOME/.local/bin:$PATH" &&
fleet-relay --version &&
fleet-agent --version
```

Both version commands print `0.7.0`. Run `export PATH="$HOME/.local/bin:$PATH"` in each terminal that uses the installed binaries, or add `$HOME/.local/bin` to your shell profile so independent terminals find them.

## Build the source

Choose this section only if you did not install a release. Build the relay and agent from a source checkout. Go 1.26.12 or newer is required, and these two binaries do not need cgo.

```bash
cd /path/to/mcp-fleet
mkdir -p "$HOME/mcp-fleet-demo/bin"
CGO_ENABLED=0 go build -o "$HOME/mcp-fleet-demo/bin/fleet-relay" ./cmd/fleet-relay
CGO_ENABLED=0 go build -o "$HOME/mcp-fleet-demo/bin/fleet-agent" ./cmd/fleet-agent
export PATH="$HOME/mcp-fleet-demo/bin:$PATH"
```

On Windows, run the equivalent `go build` commands in PowerShell and add the output directory to `PATH`. Unstamped builds from this branch print `dev`. Release builds carry the release version. Run `export PATH="$HOME/mcp-fleet-demo/bin:$PATH"` in each terminal that uses the source build, or add `$HOME/mcp-fleet-demo/bin` to your shell profile.

For the guided setup, run `fleet-relay quickstart --open`. Continue below only to start the two processes separately.

## Run the relay and agent

The steps below use Bash. On Windows, open Git Bash. If you used the Windows command-line setup above, run `export PATH="$HOME/mcp-fleet:$PATH"` in each new Git Bash terminal.

You need three terminals. Keep each terminal in its role.

| Terminal | Role |
| --- | --- |
| 1 | Run `fleet-relay` |
| 2 | Pair `fleet-agent`, then keep it running |
| 3 | Use the dashboard, verify the machine, and run Codex |

### 1. Create the disposable workspace

Start with an empty demo directory or the one containing just your source build’s `bin` folder. If the command below stops because a demo already exists, do not continue with these paths. The file tools will expose only `$HOME/mcp-fleet-demo/workspace`. Keep relay state and the agent config outside that root.

```bash
(
  umask 077
  demo="$HOME/mcp-fleet-demo"
  if [ -L "$demo" ] || [ -e "$demo/agent.json" ] || [ -L "$demo/agent.json" ] ||
     [ -e "$demo/relay" ] || [ -e "$demo/workspace" ]; then
    echo "This demo path is already in use. Stop here and choose a fresh directory." >&2
    exit 1
  fi
  mkdir -p "$demo" || exit 1
  mkdir "$demo/relay" "$demo/workspace" || exit 1
  printf '# Fleet demo\n\nThis is a disposable file for the first run.\n' > "$demo/workspace/README.md"
)
```

### 2. Start the relay in terminal 1

```bash
fleet-relay serve \
  --listen 127.0.0.1:8787 \
  --public-url http://127.0.0.1:8787 \
  --allow 127.0.0.1 \
  --db "$HOME/mcp-fleet-demo/relay/fleet.db"
```

Leave terminal 1 open.

### 3. Start device pairing in terminal 2

Omitting `--code` makes the agent print a one-time pairing code and wait for approval.

```bash
fleet-agent enroll \
  --relay http://127.0.0.1:8787 \
  --name laptop \
  --root "$HOME/mcp-fleet-demo/workspace" \
  --config "$HOME/mcp-fleet-demo/agent.json" \
  --no-keep-awake
```

### 4. Approve the device in terminal 3

Create the dashboard login code before other terminal commands so it remains unused.

```bash
fleet-relay oauth code --db "$HOME/mcp-fleet-demo/relay/fleet.db"
```

Open or refresh [http://127.0.0.1:8787/admin/pair](http://127.0.0.1:8787/admin/pair), enter that code, then enter the pairing code printed in terminal 2. Approval writes `agent.json` with mode `0600` on macOS and Linux. Enrollment prints `enrolled laptop` and exits.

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

**Leave only `read` checked on `laptop`.** On v0.5.0 this requires clearing the other preselected permissions. Review all rows before approving the connection. Keep `*` unchecked.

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

If the approval page opens, enter the new code there. If login does not start, run this command.

```bash
codex mcp login fleet
```

Use `codex mcp login fleet` later only when you need to reconnect.

For this manual demo, make only the following selections. In v0.7.0, the default for one device already matches them. With multiple devices nothing starts checked.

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

## Disconnect after the demo

Use **Clients** in the dashboard to revoke the demo app. Close the agent in terminal 2 and the relay in terminal 1 with Ctrl+C. If you added `fleet` just for this demo, `codex mcp remove fleet` removes it from Codex. Use the name you chose.

Keep `agent.json` and the database outside the shared workspace. For connection problems, see the [troubleshooting guide](reference.md#troubleshooting). To add another device, follow the [private relay guide](relay.md).
