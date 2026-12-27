# Read a file on this computer

[Back to mcp-fleet](../README.md) · [Connect more computers](relay.md) · [Verify, update or uninstall](install.md)

Quickstart opens a private workspace on this computer. Try the sample README with an MCP app such as Codex before sharing your own files. You don’t need Go, Git, a Fleet account or an administrator password.

**Looking for the browser terminal?** Sign in to your [private dashboard](relay.md#open-a-dashboard-terminal) with a passkey. **Start Fleet** and **Join Fleet** are read-only. Neither can open a shell.

## Start Fleet

Download **v0.7.0** and extract the whole folder. Each download works with both Intel/AMD and ARM 64-bit computers.

| Get MCP Fleet | Open the extracted **MCP Fleet** folder |
| --- | --- |
| [**Download for Mac**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/MCP-Fleet-macOS.zip) | Unzip, then double-click **Install Fleet.command**. |
| [**Download for Windows**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/MCP-Fleet-Windows.zip) | Right-click the ZIP → **Extract All**, then double-click **Install Fleet.cmd**. |
| [**Download for Linux**](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.7.0/MCP-Fleet-Linux.tar.gz) | Extract, then run **Install Fleet.sh** as a program or use `sh "Install Fleet.sh"` in that folder. |

**Install Fleet** adds shortcuts for your user and starts Quickstart. Next time, open **Start Fleet** from the Windows Start menu, the Linux applications menu or **Home → Applications → MCP Fleet** in Finder. Fleet runs only when you open it.

**Already using a private relay?** Open **Fleet Dashboard** instead and [use a passkey](relay.md#sign-in-with-a-passkey). **Start Fleet** launches the local sample.

**Want to try it first?** Run **Start Fleet** from the extracted folder. Keep that folder together if you plan to use it again. On Linux, you can open a terminal in the folder and run `sh "Start Fleet.sh"`.

These builds lack Apple notarization and a Windows publisher signature. If your system blocks a file, keep its protections on and [check the download](install.md#verify-a-download).

## Connect the app

1. Leave Fleet running. In the browser, enter the **one-time code** from the Fleet window. If no page opens, visit the printed dashboard address, normally [http://127.0.0.1:8787/admin](http://127.0.0.1:8787/admin).
2. Check the starter folder in Fleet. Click **Copy address**. In the app’s MCP settings, add a server named `fleet-local`. Choose **Streamable HTTP** and paste the address. It normally reads `http://127.0.0.1:8787/mcp`.
3. Check the app name and return address in your browser. A signed-in browser also shows the folder for you to check again. Select **Allow read access** only for a request you started. Select **Decline** if anything looks wrong.

Keep the code private. A signed-in browser can approve a request directly. In another browser, press Enter in the Fleet window to get a new code. Each code works once and expires after 15 minutes.

![The local Fleet dashboard with the starter folder, MCP address, sample prompt and local read-only device](../assets/local-workspace.png)

### Codex CLI

Use this path instead of adding the server through the app’s settings. First check whether `fleet-local` already exists.

```sh
codex mcp get fleet-local
```

If the name is unused, add the server. Substitute the printed address if it differs. Use another name if `fleet-local` already points to a different server.

```sh
codex mcp add fleet-local --url http://127.0.0.1:8787/mcp
```

If sign-in did not start, or you already added this same address, run the following command and check the browser approval.

```sh
codex mcp login fleet-local
```

## Check that it worked

Open a chat in the connected app and ask it to read the sample file.

```text
Use Fleet to read README.md on local and summarize it in one sentence.
```

The file begins with **Welcome to Fleet** and says **Your read-only connection works.** The exact reply can vary. Look in **Activity** for a `read_file` call on `local`. That confirms the app actually used Fleet.

## Share a file and disconnect

- Choose **Open folder** to add a copy of a file you want to share. Approved apps can read new files in that folder too. Your app may send their contents to its AI provider.
- Choose **App access → Revoke** to remove a connection. To restore it, sign in and approve the app again.
- **Stop Fleet** or Ctrl+C takes the device offline. Starting Fleet with the same folder restores its saved approvals. Revoke access first if the approval should end.

## Other folders and ports

For advanced settings, stop Fleet, open a terminal in the [installed program folder](install.md#install-for-just-your-account) and run `./fleet-relay quickstart --open` (Windows PowerShell uses `.\fleet-relay.exe quickstart --open`). Append any of the options below. For a busy port, try `./fleet-relay quickstart --open --port 0`.

| Option | Effect |
| --- | --- |
| `--root "/path/to/project"` | Share one existing folder read-only. Use a folder without secrets. Each new folder needs separate authorization. Returning to a previously shared path restores its approvals. |
| `--port 0` | Let Fleet choose a free port. Copy the new address into your client. A fixed port is easier to reuse. |
| `--report-system` | Show [device health](reference.md#system-reporting) to all approved read clients for this run. Off by default. |

Omit `--open` to visit the printed address yourself. **Open folder** is available only with `--open`.

The starter folder lives under `mcp-fleet/quickstart/workspace` in your OS user configuration directory. Private state lives beside it under `profiles/<folder digest>`. This state is separate from `FLEET_DB` and `agent.json`. Keep it outside shared folders.

Quickstart accepts no device pairing or incoming network connections from other computers. A hosted connector cannot reach your computer’s `127.0.0.1`. See [private relay setup](relay.md) for more than one computer and the [troubleshooting guide](reference.md#troubleshooting) for connection problems.
