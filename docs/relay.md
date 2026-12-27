# Connect several computers to one MCP server

[Back to mcp-fleet](../README.md) · [Try one computer](quickstart.md) · [Pair a computer](#pair-a-computer) · [Connect an app](#connect-an-mcp-client)

A **relay** is the address your app connects to. An **agent** on each computer makes an outbound WebSocket connection to the relay at `/agent/ws`. The relay checks your app’s permissions for each tool call before sending it to the agent. No inbound port is needed on the computers running only agents.

**Choose a relay you trust.** It handles file contents and command output in transit. The relay stores machine records, token hashes, pairing records, job metadata and a redacted audit log. File contents and command output are not saved in its database.

If a trusted relay is already running, [pair a computer](#pair-a-computer). The [local Quickstart](quickstart.md) accepts no other devices.

## Set up a private HTTPS relay

This example assumes a private Tailscale network with HTTPS certificates enabled. The computer running your MCP app, the browser you use for administration and every agent must be able to reach the relay. Keep access limited to those devices. For a public network, get help with TLS and access controls before exposing the relay.

[Install the relay](install.md) or [build the preview](install.md#build-the-source) on a computer that can stay online. The examples below use Bash. Use a dedicated account for the relay. Give each agent account access only to its project folders.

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

Open another terminal on the relay host. Run this as the same user with the same database path.

```sh
fleet-relay oauth code --db "$HOME/mcp-fleet-relay/data/fleet.db"
```

From an allowed device, open `https://relay-host.your-tailnet.ts.net:8787/admin` with your hostname substituted. Enter that code, then select **Pair**. The code works once. You will generate a new code when connecting your app.

## Pair a computer

### Guided preview

Use the preview agent for local enforcement of read-only access. On the second computer, open **Join Fleet** from a packaged preview or run the following command with [Go 1.25+](https://go.dev/dl/).

```sh
go run github.com/MohamedGamalSalem/mcp-fleet/cmd/fleet-agent@34b7d6727f7b join
```

1. Paste the HTTPS address shown under **Pair**. A URL ending in `/mcp` works too.
2. Choose a device name, for example `workstation`. Press Enter to create **Fleet Shared** in your home directory, or enter the full path to an existing folder. If the default folder already exists, review its contents before sharing it.
3. Check the relay address, computer name and folder before typing `yes`. The agent shares this folder read-only. File editing, shell access and system reporting are off.
4. Refresh **Pair** on the relay dashboard, check the device name and enter the device code within 10 minutes. After approval the agent connects automatically. Leave its terminal open.

Run the same command again to reconnect. An existing configuration with broader permissions or multiple folders requires a separate `--config` path. To [troubleshoot](reference.md#troubleshooting), run `fleet-agent doctor`. If you used Go above, replace the last word `join` with `doctor`. Keep any `--config` argument.

### Manual pairing and v0.5.0

Use this path for v0.5.0, more than one folder or broader permissions. [Install the agent](install.md) first. Replace the example paths with existing project folders and a private location for the agent config. Keep this config outside all shared folders. The first `--root` is the base for relative file paths.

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

The v0.5.0 agent relies on the relay to limit an app’s permissions. It does not enforce the preview’s `read_only` setting. Before switching to an older agent, stop the device and revoke access.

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

- **Preview** starts with `read` on a single available computer. With several computers nothing is checked. Use **Select read only** to preview one device, then approve separately.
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

*Simulated data from a three-computer setup.* [Watch the disk space example](https://github.com/MohamedGamalSalem/mcp-fleet/blob/34b7d6727f7b8d30f541feea36d8fd5f2fa2099c/assets/fleet-disk-space.gif)
