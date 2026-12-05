# Roadmap

OAuth 2.1 for MCP clients, including per-machine capability grants and optional expiry on static bearer tokens, is in the tree. So is the redacted audit log (`fleet-relay audit list`), the default block on `sudo` and shutdown commands, keep-awake while a command or job runs, `fleet-agent service install`, interactive terminals (`start_session`, `session_write`, `session_read`, `list_sessions`, `kill_session`), the tool catalog (`search_tools`, `fleet-relay catalog hide`, `fleet-relay catalog alias`), the optional Docker sandbox for `run_command` and `start_job`, the optional listener controls (`--allow`, `--client-ca`), the checksum-verified installer (`scripts/install.sh`), and device pairing (`fleet-agent enroll` without `--code`, `fleet-relay devices approve`). The items below are not.

## Next

- **Web dashboard.** Connected machines, token revocation, and job metadata. Job logs stay on the agent.

## Later in v0.2

- **Playwright browser tool.** An agent-side tool that drives a local browser, with its own allow-list of origins, separate from the filesystem roots.
- **macOS Computer Use.** Screenshots and input events on a Mac, off unless the operator turns it on, and covered by the same approval switch as `run_command`.
- **Windows computer use.** The same class of tool on Windows, off by default.
- **P2P / LAN file transfer.** `transfer_file` already takes a `mode`. Only `relay` is accepted. `p2p` will negotiate a direct path and keep the relay on the signaling path.
- **Fan-out.** One prompt's tool calls applied to several machines, with a per-machine result.
- **Proxy third-party MCP servers.** Register an upstream MCP server and expose its tools next to the machine tools, using the same hide and alias catalog.
- **Tray / menu-bar app.**
- **Telegram and Slack chat bridge.** A chat client as another front end on the same relay.
- **GitHub ephemeral runners as a device type.** A machine that exists for one job and then goes away.

## Later

- Per-command approval that does not need the agent's stdin.
- A narrower command policy than "the shell as the agent user", beyond the sudo and shutdown block.
- Stronger cancellation of a synchronous `run_command` when the MCP client disconnects. Today the command runs until it exits or its timeout, and the output is discarded if the client is gone. `start_job` is the path that is meant to outlive the chat.
