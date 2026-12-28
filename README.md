# MCP Fleet

**Open a shell on your Linux server from your laptop. Let Codex read a project folder on your Mac.** MCP Fleet combines a private browser terminal with a self-hosted Model Context Protocol (MCP) server for macOS, Windows and Linux.

[Try the read-only sample](#quickstart) · [Watch the 9-second demo](assets/terminal.gif) · [Open a remote terminal](#dashboard-terminal)

## Download v0.7.1

**Choose your computer.** Fleet picks the right version for 64-bit Intel, AMD or ARM, including Apple silicon. No Go, Git or administrator account needed.

| Get MCP Fleet | Open the extracted **MCP Fleet** folder |
| --- | --- |
| [**Download for Mac**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.1/MCP-Fleet-macOS.zip) | Unzip, then double-click **Install Fleet.command**. |
| [**Download for Windows**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.1/MCP-Fleet-Windows.zip) | Right-click the ZIP → **Extract All**, then double-click **Install Fleet.cmd**. |
| [**Download for Linux**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.1/MCP-Fleet-Linux.tar.gz) | Extract, then run **Install Fleet.sh** as a program or use `sh "Install Fleet.sh"` in that folder. |

**Install Fleet** opens the dashboard and adds **Start Fleet** for next time. Just trying it? Open **Start Fleet** in the extracted folder to skip installation. [Where to find Fleet](docs/install.md#install-for-just-your-account) · [Checksums](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.1/checksums.txt)

These builds lack Apple notarization and a Windows publisher signature. If your system blocks a file, keep its protections on and [check the download](docs/install.md#verify-a-download).

[Sign in with a passkey](#open-the-dashboard) · [Add computers](#private-multi-machine-setup) · [Upgrade](docs/install.md#update-or-remove-fleet)

## Dashboard terminal

Check a Git branch or run a build on a paired computer from your browser. The machine connects out to your private relay. You don’t need to open an SSH port or grant shell access to an AI app.

<picture>
  <source media="(prefers-reduced-motion: no-preference)" srcset="assets/terminal.gif">
  <img src="assets/terminal.png" alt="MCP Fleet dashboard connected to a demo Linux device, listing files and checking Git status, with End session above the shell.">
</picture>

[Still image](assets/terminal.png) · [Phone view](assets/terminal-mobile.png)

1. **On the computer you want to control**, use a [private HTTPS relay and eligible agent](docs/relay.md#open-a-dashboard-terminal), both on v0.7.0 or later. Stop the current agent when idle. Run `fleet-agent run --dashboard-terminal` as a standard user. Keep that window open.
2. **In your browser**, open **Fleet Dashboard** and sign in with a passkey. Choose **Terminal** and select the computer. Click **Open terminal** and confirm with your passkey again.
3. **Finish with End session.** Stop the agent and start it normally to turn off terminal access.

**A shell can reach everything its OS user can access, including files outside shared folders.** Use a dedicated account without admin rights. Terminal is off by default. Quickstart and Join stay read-only. Your apps keep their existing permissions.

[Setup and troubleshooting](docs/relay.md#open-a-dashboard-terminal) · [Session limits and security](docs/reference.md#dashboard-terminal)

## Quickstart

Use a local MCP app such as Codex. Fleet starts with a sample file, so you can try it without sharing your own documents.

1. **Sign in.** Leave the Fleet window open. Copy the one-time code from that window into the Fleet page in your browser.
2. **Connect your app.** Review the starter folder and click **Copy address**. In Codex, open **Settings → MCP servers**, add `fleet-local`, choose **Streamable HTTP** and paste the address.
3. **Approve read access.** Check the app name and return address. Choose **Allow read access** only if you started the request.

Paste this into your app.

> Use Fleet to read README.md on local and summarize it in one sentence.

The sample says **“Your read-only connection works.”** Look for `read_file` under **Activity**. To try your own file, use **Open folder** and add a copy.

<picture>
  <source media="(prefers-reduced-motion: no-preference)" srcset="assets/quickstart.gif">
  <img src="assets/quickstart.png" alt="Fleet Quickstart with the local MCP address, a read-only permission request and the sample README.">
</picture>

[8-second sample](assets/quickstart.gif) · [Local dashboard](assets/local-workspace.png) · [Step-by-step guide](docs/quickstart.md) · [Codex CLI](docs/quickstart.md#codex-cli) · [Help](#troubleshooting)

## Security

Quickstart runs only on this computer. Approved apps can read and search the starter folder, including files you add later. They cannot edit files or run commands through Fleet. Keep secrets out of the folder. Your app may send what it reads to its AI provider.

**Stop Fleet** pauses access until restart. **App access → Revoke** makes the app ask again.

![App access shows which app can read the folder and where to revoke its permission](assets/app-access.png)

## What else can I ask?

- **“Find every mention of ‘fleet’ in this folder.”** Try this in Quickstart.
- **“Which disk on my server is almost full?”** [System reporting](docs/reference.md#system-reporting) is off by default. Turning it on shares health with all apps that have `read` access.
- **“What changed on my workstation?”** Grant your app `git` access on a [manually enrolled computer](docs/relay.md#manual-pairing-and-v050) with read-only mode off.

## Private multi-machine setup

[Set up a private HTTPS relay](docs/relay.md) you trust. Each computer connects out to it. You choose which folders each computer shares and which devices and actions each app can use.

### Open the dashboard

Open **Fleet Dashboard** on a connected computer or bookmark your private relay’s HTTPS address. Choose **Sign in with a passkey** and confirm with your screen lock, phone or security key.

**First time?** [Upgrade the relay](docs/install.md#update-or-remove-fleet) to v0.7.1. Sign in once with an owner code from the relay and choose **Set up a passkey → Save passkey**. Pick a phone or password manager you can use across devices. Only the relay needs to stay online for sign-in.

On Linux, run `fleet-relay oauth code` as the user running `fleet-relay.service`. It finds the running service's database from any directory. For a different relay, [specify its database](docs/oauth.md#standalone-relay) with `--db`.

![Fleet sign-in page with one passkey button and a one-time code option](assets/passkey-login.png)

Prefer a terminal? Run `fleet-agent dashboard`. Use `--config PATH` for a different agent configuration, `--relay URL` for a trusted relay or `--print` for the browser address. The relay needs an explicit HTTPS hostname in `--public-url`. [Setup and recovery](docs/relay.md#sign-in-with-a-passkey)

### Add another computer

Open **Pair** on your private relay. On the other computer, [download Fleet](#download-v071), extract the folder and open **Join Fleet**. Paste the relay address. Choose a name and folder, then confirm. Refresh **Pair**, check the device name and enter its code within 10 minutes. Leave the agent running. It enforces read-only access. [Pairing guide](docs/relay.md#pair-a-computer)

<a id="changes-since-v040"></a>

## Manual setup

Running a private server or automating installation? Use the [v0.7.1 command-line downloads](docs/install.md#choose-your-download) and follow the [standalone relay and agent guide](docs/install.md#run-the-relay-and-agent). Developers can [build from source](docs/install.md#build-the-source).

**Upgrading from v0.5.0?** Review existing app permissions. They stay in place when you upgrade. New approvals start with `read` on one available machine or nothing selected if there are several. [Permission boundaries](docs/reference.md#sandbox-boundaries)

## Connect any MCP client

Add Fleet as an MCP server using **Streamable HTTP** and **OAuth**. The default `http://127.0.0.1:8787/mcp` works on the same computer. For remote access, use your relay’s HTTPS address ending in `/mcp`. [Client setup](docs/relay.md#connect-an-mcp-client) · [OAuth guide](docs/oauth.md)

## Troubleshooting

- **No browser?** Open the dashboard address in the terminal.
- **Code expired?** Press Enter in the Quickstart terminal for a fresh code.
- **Port busy?** Stop another running copy of Fleet or [choose a free port](docs/quickstart.md#other-folders-and-ports).

[More help with sign-in, pairing and offline devices](docs/reference.md#troubleshooting)

## MCP tools

Quickstart offers `list_machines`, `search_tools`, `list_dir`, `read_file` and `search_files`.

<details>
<summary>All 23 standalone relay tools and their arguments</summary>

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

<a id="cli-reference"></a>

## Configuration and CLI reference

- [Commands, agent settings and limits](docs/reference.md) · [Changes since v0.4.0](docs/reference.md#changes-since-v040)
- [v0.7.1 sign-in tests](docs/testing/e2e-v0.7.1.md) · [v0.7.0 terminal tests](docs/testing/e2e-v0.7.0.md) · [v0.6.1 tests](docs/testing/e2e-v0.6.1.md) · [v0.6.0 tests](docs/testing/e2e-v0.6.0.md) · [Quickstart tests](docs/testing/e2e-quickstart.md) · [v0.5.0 tests](docs/testing/e2e-v0.5.0.md) · [Roadmap](ROADMAP.md)
- [Contributing](docs/reference.md#contributing) · [Guide for AI tools](llms.txt) · [MIT license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.txt)
