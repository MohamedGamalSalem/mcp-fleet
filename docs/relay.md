# Connect several computers to one MCP server

[Back to mcp-fleet](../README.md) · [Try one computer](quickstart.md) · [Open a terminal](#open-a-dashboard-terminal) · [Pair a computer](#pair-a-computer) · [Connect an app](#connect-an-mcp-client)

A **relay** is the address your app connects to. An **agent** on each computer makes an outbound WebSocket connection to the relay at `/agent/ws`. The relay checks your app’s permissions for each tool call before sending it to the agent. No inbound port is needed on the computers running only agents.

**Choose a relay you trust.** It handles file contents and command output in transit. The relay stores machine records, token hashes, pairing records, job metadata and a redacted audit log. File contents and command output are not saved in its database.

If a trusted relay is already running, [open the dashboard](#sign-in-with-a-passkey) or [pair another computer](#pair-a-computer). The [local Quickstart](quickstart.md) accepts no other devices.

## Set up a private HTTPS relay

This example assumes a private Tailscale network with HTTPS certificates enabled. The computer running your MCP app, the browser you use for administration and every agent must be able to reach the relay. Keep access limited to those devices. Keep the relay private. Do not publish or port-forward it to the internet.

[Install the command-line programs](install.md#choose-your-download) or [build from source](install.md#build-the-source) on a computer that can stay online. The examples below use Bash. Use a dedicated account for the relay. Give each agent account access only to its project folders.

### 1. Prepare the certificate

Replace the sample hostname and addresses below with your own tailnet values. Use the relay’s full DNS name as `RELAY_HOST`. Include the device you’ll use to open the dashboard in the permitted addresses.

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

### 2. Run the relay

In the same terminal, listen only on the relay’s Tailscale IP. Add one `--allow` entry for each permitted source, including the relay’s own address if you run a client or agent there. Keep this terminal open.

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

Tailscale certificates expire. Renew them before expiry, replace the certificate and key, and restart `fleet-relay`. Keep the private key in a directory that the agent accounts cannot read.

### 3. Sign in to the dashboard

Open **Fleet Dashboard** on a computer that has joined your relay. You can also open `https://relay-host.your-tailnet.ts.net:8787/admin` in a browser using your own hostname and port. The base address opens the same dashboard. Bookmark it on any device allowed to reach the relay.

### Sign in with a passkey

**Already set up?** Click **Sign in with a passkey**. Confirm with your screen lock, phone or security key. If the passkey lives on your phone, choose the browser’s option to use another device and follow its QR prompt. You may need Bluetooth on both devices. Keep the relay running and stay connected to its private network.

![Sign in to Fleet with a passkey or a one-time code](../assets/passkey-login.png)

**Set up once** on a device you trust.

1. [Upgrade the standalone relay](install.md#update-or-remove-fleet) to v0.6.1 or newer. Use its full HTTPS address, including any nonstandard port, for `--public-url`. Open that same address in your browser. A bare IP address or local HTTP Quickstart cannot use Fleet passkeys.
2. If you signed in within the past 10 minutes, go to step 3. Otherwise sign in with a one-time owner code. Run the following command **on the relay computer**, using the relay’s account and database path. Enter the code only on your own dashboard. It works once and normally expires in 15 minutes.

   ```sh
   fleet-relay oauth code --db "$HOME/mcp-fleet-relay/data/fleet.db"
   ```

3. Choose **Set up a passkey** or **Passkeys**. Name it, click **Save passkey** and follow the prompt. Pick a synced password manager, a phone or a portable security key for use across computers. A device-only passkey stays on that device.
4. Choose **Copy dashboard link** and try it on another device. The link contains no login codes or tokens. Each sign-in gives you a 12-hour owner session. Close it with **Log out** on shared computers.

**Lost a device?** Use another passkey or choose **Use a one-time code** and repeat step 2. Open **Passkeys → Remove → Remove and sign out everywhere**. All dashboard sessions end. Your computers stay paired and your apps keep their existing permissions. Review **Clients** to revoke any unwanted app access.

**No shortcut?** Use the bookmark or run `fleet-agent dashboard` with v0.6.1 or later. If the agent runs under a different account, paste the trusted HTTPS address when asked. You can use a link ending in `/mcp`. Fleet opens only the dashboard address and never sends an agent token to the browser.

Pairing a computer does not grant dashboard access. Keep all passkeys private. Each one gives full control of this relay. Connecting an MCP app still requires its own approval.

## Open a dashboard terminal

**On a computer you trust**, use a browser to run a shell on a paired Mac, Windows PC or Linux server, including an Oracle Linux VM. The relay and selected agent both need [v0.7.0 or later](install.md#update-or-remove-fleet). You can leave your other agents alone.

**Check the account first.** The shell can access everything the agent’s OS user can reach, including files outside shared folders and the agent’s own credentials. Use a dedicated standard account without admin or sudo rights. Keep secrets out of commands. The relay handles keystrokes and screen output in transit.

### 1. Check your private connection

Use [direct HTTPS](#set-up-a-private-https-relay) to the relay’s DNS name. Both the browser and agent need access. List their private addresses individually with `--allow` and restrict the network to your devices. A reverse proxy can serve the regular dashboard, but Terminal requires a direct connection. Never disable certificate checks or expose the listener publicly.

[Set up a passkey](#sign-in-with-a-passkey) once if needed. If you used a one-time code or were signed in before upgrading, log out and choose **Sign in with a passkey**. Use your phone, security key or synced passkey on any trusted browser that can reach the relay.

### 2. Enable only the computer you want to control

Use an already paired, writable agent. **Quickstart and Join stay read-only.** Keep existing protections in place. If you need a separate writable device, review wildcard grants first. Apps with access to all machines may also have rights on future devices. Use [manual pairing](#manual-pairing-and-v050) with a different standard account, device name, empty working folder and configuration. Skip the normal start step and use the command below.

Wait for running jobs to finish. Stop the existing agent first. For a Fleet user service, use `fleet-agent service stop`. For a foreground agent, press Ctrl+C in its own window. Start the agent on **that device** for this run only.

```sh
fleet-agent run --dashboard-terminal
```

If you used a custom config, add `--config "/path/to/agent/state/agent.json"`. If you used the desktop installer, open a terminal in the [program folder](install.md#where-to-find-fleet-next-time). Use `./fleet-agent run --dashboard-terminal` on macOS or Linux and `.\fleet-agent.exe run --dashboard-terminal` in Windows PowerShell.

Keep that window open. The flag is never saved to the agent configuration or installed service. Read-only, local approval, Docker sandbox and elevated processes reject it.

### 3. Choose a device and confirm

1. Open **Fleet Dashboard** or visit your relay’s `/admin` page. Choose **Terminal → Refresh devices**.
2. Select the correct device. Click **Open terminal** and confirm again with your owner passkey. You can also open Terminal from a device’s details.
3. Try `pwd` on macOS or Linux, or `cd` in Windows Command Prompt. You start in the first shared folder.
4. Select **End session**. To turn off access on that machine, stop its foreground agent and restart without the flag, or use `fleet-agent service start` to resume its usual user service.

![Terminal ready to ask for a passkey before opening a shell on the selected demo device](../assets/terminal-ready.png)

### On a phone or keyboard

<img src="../assets/terminal-mobile.png" width="330" alt="Phone view of a Fleet shell on a demo Linux device with Ctrl+C, Esc, Tab, arrow and Enter buttons below the output.">

Use the buttons under the shell for special keys. On a keyboard, Shift+Tab moves to **End session** and Ctrl+Shift+↓ moves to the terminal keys. **Clear screen** clears the display. Use **End session** to disconnect.

### If a device is unavailable

| What you see | What to check |
| --- | --- |
| No Terminal tab | Use the standalone v0.7.0 or later relay at its configured HTTPS hostname. Local Quickstart only shares files. |
| Use a private connection | Check the relay’s own TLS certificate, private listener, DNS name, port and private-only `--allow` entries. Check both devices’ network access. |
| Read-only or Terminal off | Check the agent version and how it was started. Only the foreground process with explicit opt-in offers Terminal. |
| Offline or paused | Check the agent on the target device and confirm the owner still intends to allow access. Refresh devices after it reconnects. |
| Session ended | Open a new session and confirm again. The shell closes after 2 minutes without input, 15 minutes total or loss of contact. |

[Security, timeouts and cancellation](reference.md#dashboard-terminal) · [Watch the demo](../assets/terminal.gif)

## Pair a computer

### Guided pairing

On the second computer, [download Fleet](install.md#install-for-just-your-account), extract the folder and open **Join Fleet**. You can also use the installed shortcut. If you use the command-line programs, run `fleet-agent join`. The agent enforces read-only access locally.

1. Paste the HTTPS address shown under **Pair**. A URL ending in `/mcp` works too.
2. Choose a device name, for example `workstation`. Press Enter to create **Fleet Shared** in your home directory, or enter the full path to an existing folder. If the default folder already exists, review its contents before sharing it.
3. Check the relay address, computer name and folder before typing `yes`. The agent shares this folder read-only. File editing, shell access and system reporting are off.
4. Refresh **Pair** on the relay dashboard, check the device name and enter the device code within 10 minutes. After approval the agent connects automatically. Leave its terminal open.

Open **Join Fleet** again to reconnect. An existing configuration with broader permissions or multiple folders requires a separate `--config` path. To [troubleshoot](reference.md#troubleshooting), run `fleet-agent doctor`. Keep any `--config` argument.

### Manual pairing and v0.5.0

Use this path for v0.5.0, more than one folder or broader permissions. [Install the command-line programs](install.md#choose-your-download) first. Replace the example paths with existing project folders and a private location for the agent config. Keep this config outside all shared folders. The first `--root` is the base for relative file paths.

```bash
umask 077
mkdir -p "/path/to/agent/state"
fleet-agent enroll \
  --relay "https://relay-host.your-tailnet.ts.net:8787" \
  --name workstation \
  --root "/path/to/dedicated/working-folder" \
  --root "/path/to/project" \
  --config "/path/to/agent/state/agent.json"
```

Refresh **Pair** in the dashboard. Check the machine name and enter the device code. Once approved, run the agent in the foreground.

```sh
fleet-agent run --config "/path/to/agent/state/agent.json"
```

To start at login, stop the foreground agent first and install the [user service](reference.md#service-behavior).

```bash
fleet-agent service install --config "/path/to/agent/state/agent.json"
```

The v0.5.0 agent relies on the relay to limit an app’s permissions. It does not enforce the `read_only` setting in v0.6.0. Before switching to an older agent, stop the device and revoke access.

## Connect an MCP client

Use a client with **Streamable HTTP** and OAuth discovery. Generate a fresh approval code on the standalone relay before starting the login.

```bash
fleet-relay oauth code --db "$HOME/mcp-fleet-relay/data/fleet.db"
```

In the app’s MCP settings, add a server with the address shown in **Pair**. For the network above, substitute your relay’s actual hostname.

```text
https://relay-host.your-tailnet.ts.net:8787/mcp
```

In the browser, verify the app name, enter the new code and choose the minimum permissions for one machine.

- **v0.6.0** starts with `read` on a single available computer. With several computers nothing is checked. Use **Select read only** to preview one device, then approve separately.
- **v0.5.0** preselects `read`, `write`, `shell`, `git` and `transfer` on every current machine. Clear everything except `read` on the intended device for a read-only connection.
- Leave `*` unchecked unless you deliberately want all current **and future** machines. Review saved grants separately. Upgrading keeps previous choices in effect.

| Capability | Tools |
| --- | --- |
| `read` | `read_file`, `list_dir`, `search_files` |
| `write` | `write_file`, `edit_file` |
| `shell` | commands, jobs, and interactive sessions |
| `git` | `git_status`, `git_diff` |
| `transfer` | reading the source and writing the destination with `transfer_file`. The grant must be present on both machines. |
| `browser` | the configured Playwright browser |
| `computer` | desktop screenshots and input on supported systems |

A `shell` grant lets the app run commands with the agent account’s OS access, including outside the shared folders. See [sandbox boundaries](reference.md#sandbox-boundaries) and [OAuth lifetimes and revocation](oauth.md).

### Static tokens for clients without OAuth

Use this only with a standalone relay and a client that can send a bearer header. **Always include `--grant`.** Omitting it gives every capability on the selected machines. For a machine named `laptop`, this token allows reads for 24 hours.

```bash
fleet-relay token create \
  --name laptop-read \
  --machines laptop \
  --grant laptop=read \
  --ttl 24h \
  --db "$HOME/mcp-fleet-relay/data/fleet.db"
```

The token appears once. Store it in your client’s secret store and send it in the `Authorization: Bearer <token>` header on `/mcp`. Never paste a live token into a chat, a checked-in config file or a command line.

With Codex CLI in Bash, read the token without echoing it or saving it in shell history. Replace the example hostname. Start Codex from that same terminal.

```bash
read -r -s -p "Fleet token: " FLEET_TOKEN
printf '\n'
export FLEET_TOKEN
codex mcp add fleet-static \
  --url https://relay-host.your-tailnet.ts.net:8787/mcp \
  --bearer-token-env-var FLEET_TOKEN
```

Run `unset FLEET_TOKEN` when finished. Remove the token under **Clients** when it is no longer needed. A stdio-only client can also use an `mcp-remote` bridge. Choose a trusted version and check how your client protects credentials before using a bridge.

## Check device health

[Turn on system reporting](reference.md#system-reporting) only for devices whose health you want to share with every app that has read permission. Ask your app which disk is low on space, or choose **Attention** on the dashboard.

![Example Fleet dashboard with three computers online and a low disk space warning on workstation](../assets/dashboard.png)

*Simulated data from a three-computer setup.* [Watch the disk space example](https://github.com/MohamedGamalSalem/mcp-fleet/blob/v0.6.0/assets/fleet-disk-space.gif)
