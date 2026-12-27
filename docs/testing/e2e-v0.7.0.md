# MCP Fleet v0.7.0 terminal checks

These checks used disposable agents, a fictional project and local test credentials. The browser ran against a real TLS relay and shell on Linux x86-64. It used isolated Chromium profiles with virtual, user-verified WebAuthn authenticators. The screenshots and [9-second recording](../../assets/terminal.gif) show only sample data.

| Check | Result | Evidence |
| --- | --- | --- |
| macOS, Windows and Linux | Pass | [Hosted CI](https://github.com/MohamedGamalSalem/mcp-fleet/actions/runs/52155802142) ran Go tests, vet, generated docs and native console checks. It built both programs for amd64 and arm64 on each OS. |
| Interactive console | Pass | Native PTY and ConPTY input, output, resize, duplicate input suppression, exit code 7, process stop, connection isolation and an independent agent timeout. |
| Owner sign-in | Pass | Owner code registration, discoverable passkey, a second browser with a synced test key, canceled login, older WebAuthn JSON, fresh verification and rejection of a stale counter. |
| Access control | Pass | Tests rejected an app bearer, missing owner cookie, code-only owner, another owner session, bad origin, missing CSRF, public or forwarded access, missing opt-in and read-only agents. |
| Concurrent app permissions | Pass | With a real owner terminal open, a read-only client could read and could not write. An editor could write and run Git status. An app with shell permission saw no owner sessions and its bearer token could not open one. |
| Session shutdown | Pass | Logout, passkey removal, device pause or revocation, owner timeout, lost contact, idle and absolute limits. A reply arriving after revocation was discarded. |
| Browser terminal | Pass | Two eligible agents and one read-only agent. Exact selection, canceled confirmation, declined multiline paste, file output, Ctrl+C, keyboard focus, brief reconnect, End session, reload and agent reconnection with fresh verification. |
| Privacy | Pass | The browser test checked relay and agent logs and audit records for synthetic command text, output, session tickets and credential prefixes. No terminal data was stored in local or session storage. |
| Existing features | Pass | [Linux end-to-end](https://github.com/MohamedGamalSalem/mcp-fleet/actions/runs/52155802142/job/161277063328) covered pairing, scoped file reads and writes, Git, transfer, jobs, MCP sessions, OAuth, revocation, Docker and Caddy. |
| Upgrade and rollback | Pass | A v0.6.1 agent read a fixture with the original client grant on v0.6.1, the new relay and v0.6.1 again. The configuration stayed byte-identical. SQLite quick checks passed. A saved passkey survived both changes, and an older login could not open a terminal. |
| Layout and accessibility | Pass | Chromium checked 13 widths from 320 to 1670 px, keyboard navigation, light and dark views. axe-core 4.11.1 found no violations of the evaluated WCAG A and AA rules on the ready, active, phone and dark views. |
| Local checks | Pass | Go tests and race detector, vet, module verification, generated tool catalog, installer regressions, GoReleaser configuration and source govulncheck for the product and OAuth fixture. |

**Scope.** Hosted native tests ran on x86-64. ARM64 was cross-built. The elevated Windows runner skipped the standard-user activation test. Its native ConPTY tests used an isolated process and the production elevation guard stayed on. Browser end-to-end testing was on Linux. Phone views used a narrow browser viewport. Testing did not cover a physical phone, a hardware security key, a real cloud account or a live fleet. Automated accessibility tests cover only the rules they evaluate.

**Release rehearsal.** A local snapshot checked all nine archives against SHA-256 and compared all 12 relay and agent binaries across desktop and CLI packages. The Linux desktop installation, menu shortcuts and dashboard URL checks ran in disposable home directories without Go on the launch path. The local snapshot omitted the optional Linux tray. The release workflow builds it for Linux amd64.

## Reproduce

Use an isolated Linux workspace with Go 1.26.12 or later, Node, Chromium, OpenSSL, NSS certutil, Git, tmux and Docker. The [CI workflow](../../.github/workflows/ci.yml) lists platform builds and the [maintainer guide](../../AGENTS.md) describes dependencies.

```sh
go mod verify
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go run ./tools/gendocs -check
go test -count=1 -v -run 'Test(Interactive|OwnerTerminal|DashboardShell|TerminalPolicy)' ./internal/pty ./internal/agent
bash scripts/test-install.sh
goreleaser check
govulncheck ./...
(cd scripts/fake-web-client && go mod verify && go vet ./... && govulncheck ./...)
bash scripts/e2e.sh
```

For just the HTTPS dashboard, install Playwright Core in a temporary directory and build both commands. Run as a standard user.

```sh
run=$(mktemp -d)
go build -o "$run/fleet-relay" ./cmd/fleet-relay
go build -o "$run/fleet-agent" ./cmd/fleet-agent
npm install --prefix "$run" --ignore-scripts --no-save playwright-core@1.62.1
export NODE_PATH="$run/node_modules" CHROME_BIN="$(command -v chromium)"
node scripts/test-passkeys.cjs "$run/fleet-relay" "$run/fleet-agent"
```

To repeat the passkey migration, [verify the v0.6.1 download](https://github.com/MohamedGamalSalem/mcp-fleet/releases/tag/v0.6.1) and set `FLEET_TEST_PREVIOUS_RELAY` to its extracted relay executable before running the last command again. Use the same temporary environment and avoid live data.

To repeat the agent check, follow the [standalone demo](../install.md#run-the-relay-and-agent) using v0.6.1 and a read-only grant. Stop the processes between runs. Change only the relay executable, then switch back. Repeat the same file read and compare the saved config and database integrity each time.

[Download and verify v0.7.0](../install.md#verify-a-download) · [Upgrade or roll back](../install.md#upgrade-a-private-relay-for-terminal) · [Terminal security](../reference.md#dashboard-terminal)
