# Roadmap

v0.1 is a relay, a machine agent, bearer tokens, and the file, shell, git, transfer, and job tools. The items below are not in this release.

## v0.2

- **OAuth 2.1 for ChatGPT and Claude connectors.** The design is in [docs/oauth.md](docs/oauth.md). Static bearer tokens stay for clients that can set a header.
- **Playwright browser tool.** An agent-side tool that drives a local browser, with its own allow-list of origins, separate from the filesystem roots.
- **macOS Computer Use.** A tool that posts screenshots and input events on a Mac, off unless the operator turns it on, and covered by the same approval switch as `run_command`.
- **P2P / LAN file transfer.** `transfer_file` already takes a `mode`. v0.1 accepts only `relay`. `p2p` will negotiate a direct path (same LAN, or a hole-punched socket) and keep the relay on the signaling path so file bytes are not streamed through it. See the constants in `internal/protocol`.
- **Fan-out.** One prompt's tool calls applied to several machines, with a per-machine result, instead of the caller looping.
- **Proxy third-party MCP servers.** Register an upstream MCP server (and, where needed, its OAuth grant) on the relay and expose its tools next to the machine tools, so a client still configures a single URL.
- **Web dashboard.** A local page to see connected machines, revoke tokens, and tail job metadata. Job logs stay on the agent.

## Later

- Per-command approval that does not need the agent's stdin (a small local UI or a signed reply on the relay).
- Optional expiry on static tokens.
- A narrower command policy than "the shell as the agent user", for operators who want that.
- Stronger cancellation of a synchronous `run_command` when the MCP client disconnects. Today the command runs until it exits or its timeout, and the output is discarded if the client is gone. `start_job` is the path that is meant to outlive the chat.
