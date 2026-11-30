# Roadmap

OAuth 2.1 for MCP clients, including per-machine capability grants and optional expiry on static bearer tokens, is in the tree. The items below are not.

## Next

- **Redacted audit log.** Every tool call recorded locally (SQLite or JSONL) with secrets redacted, plus a CLI query. Default-block `sudo` and shutdown commands in the command policy at the same time.
- **Keep-awake and a user service.** While a job runs, stop the machine from sleeping (`caffeinate` / `IOPMAssertion` on macOS, `SetThreadExecutionState` on Windows, `systemd-inhibit` on Linux). `fleet-agent service install` writes and loads a launchd or systemd user unit that restarts after a crash.
- **Interactive PTY sessions.** Tools to start a process, write stdin, read output, list sessions, and kill them. Windows uses ConPTY.

## Later in v0.2

- **Playwright browser tool.** An agent-side tool that drives a local browser, with its own allow-list of origins, separate from the filesystem roots.
- **macOS Computer Use.** Screenshots and input events on a Mac, off unless the operator turns it on, and covered by the same approval switch as `run_command`.
- **Windows computer use.** The same class of tool on Windows, off by default.
- **P2P / LAN file transfer.** `transfer_file` already takes a `mode`. Only `relay` is accepted. `p2p` will negotiate a direct path and keep the relay on the signaling path.
- **Fan-out.** One prompt's tool calls applied to several machines, with a per-machine result.
- **Proxy third-party MCP servers.** Register an upstream MCP server and expose its tools next to the machine tools. After that, a tool catalog the operator can search, hide, and alias.
- **Optional Docker sandbox for `run_command`.** The shell runs in a container instead of as the agent user, for operators who want that boundary.
- **Tray / menu-bar app and a checksum-verified one-line installer.**
- **Telegram and Slack chat bridge.** A chat client as another front end on the same relay.
- **GitHub ephemeral runners as a device type.** A machine that exists for one job and then goes away.
- **Optional mTLS or an IP allow-list** on the relay listener.
- **Web dashboard.** Connected machines, token revocation, and job metadata. Job logs stay on the agent.

## Later

- Per-command approval that does not need the agent's stdin.
- A narrower command policy than "the shell as the agent user", beyond the sudo and shutdown block.
- Stronger cancellation of a synchronous `run_command` when the MCP client disconnects. Today the command runs until it exits or its timeout, and the output is discarded if the client is gone. `start_job` is the path that is meant to outlive the chat.
