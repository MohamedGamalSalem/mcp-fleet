# Read a file on this computer

[Back to mcp-fleet](../README.md) · [Connect more computers](relay.md) · [I downloaded v0.5.0](install.md)

Quickstart is part of the source preview. It runs one relay and one local device together. You can try it with the sample README before giving an app any of your own files.

## Start Fleet

Choose **one** of these paths.

### From a terminal

Install [Go 1.25 or newer](https://go.dev/dl/). Open Terminal on macOS, PowerShell on Windows or a Linux terminal and run this line. It uses a [specific preview commit](https://github.com/MohamedGamalSalem/mcp-fleet/tree/34b7d6727f7b8d30f541feea36d8fd5f2fa2099c) so you can check the code before running it.

```sh
go run github.com/MohamedGamalSalem/mcp-fleet/cmd/fleet-relay@34b7d6727f7b quickstart --open
```

Go downloads dependencies on the first run. If Go asks for Git, use the source ZIP below or [install Git](https://git-scm.com/downloads). No Fleet account or background service is required.

### From the source ZIP

[Download the preview source](https://github.com/MohamedGamalSalem/mcp-fleet/archive/34b7d6727f7b8d30f541feea36d8fd5f2fa2099c.zip), extract it and open a terminal in the folder that contains `go.mod`. This also works from a checkout of the preview. With Go 1.25 or newer, run the following command.

```sh
go run ./cmd/fleet-relay quickstart --open
```

### From a packaged preview

If you already have a preview bundle containing **Start Fleet** and the Fleet binaries, extract the entire archive and keep the files together. The source ZIP contains unbuilt code. [Stable v0.5.0](install.md) uses manual setup.

| System | Open after extracting |
| --- | --- |
| macOS | `Start Fleet.command` |
| Windows | `Start Fleet.cmd` |
| Linux | Run `Start Fleet.sh` in a terminal. If your file manager opens a text editor, run `sh "Start Fleet.sh"` in the extracted folder. |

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

Append these options to the command you used to start Fleet.

| Option | Effect |
| --- | --- |
| `--root "/path/to/project"` | Share one existing folder read-only. Use a folder without secrets. Each new folder needs separate authorization. Returning to a previously shared path restores its approvals. |
| `--port 0` | Let Fleet choose a free port. Copy the new address into your client. A fixed port is easier to reuse. |
| `--report-system` | Show [device health](reference.md#system-reporting) to all approved read clients for this run. Off by default. |

Omit `--open` to visit the printed address yourself. **Open folder** is available only with `--open`.

The starter folder lives under `mcp-fleet/quickstart/workspace` in your OS user configuration directory. Private state lives beside it under `profiles/<folder digest>`. This state is separate from `FLEET_DB` and `agent.json`. Keep it outside shared folders.

Quickstart accepts no device pairing or incoming network connections from other computers. A hosted connector cannot reach your computer’s `127.0.0.1`. See [private relay setup](relay.md) for more than one computer and the [troubleshooting guide](reference.md#troubleshooting) for connection problems.
