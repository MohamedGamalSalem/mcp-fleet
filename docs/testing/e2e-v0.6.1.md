# MCP Fleet v0.6.1 dashboard checks

These checks used a Linux x86-64 workspace, disposable databases, local HTTPS and isolated Chromium profiles. The browser test uses virtual, user-verified WebAuthn authenticators. It copies a synthetic credential between two profiles to model sync. It does not use a personal passkey, physical phone, hardware security key or real sync provider.

| Check | Result | Evidence |
| --- | --- | --- |
| Owner access | Pass | The first sign-in required an owner code. Chromium saved a discoverable passkey and copied the dashboard link without a code or token. |
| Cross-device access | Pass | A fresh browser profile signed in with the same test passkey. A relay restart preserved the registration. The direct pairing link also accepted a passkey. |
| Accessibility and recovery | Pass | Checked a 320-pixel viewport, older WebAuthn JSON support, canceled sign-in, the no-JavaScript code form, passkey removal, sign-out across both profiles and code recovery. |
| Policy checks | Pass | Go tests checked explicit HTTPS origin and port, allowlists, required user verification, session freshness, CSRF validation, rate limiting, expired and single-use challenges and revoked credentials. |
| Desktop access | Pass | Tested Linux desktop installation and the dashboard launcher. Tests checked saved configuration, explicit URL, print-only mode, invalid addresses and that no credentials enter the browser URL. |
| Upgrade and rollback | Pass | A published v0.6.0 Linux agent connected to v0.6.0, the patched relay and v0.6.0 again. A read-only client read the same fixture at each step. The agent configuration stayed byte-for-byte identical and SQLite integrity checks passed. |
| Build and regression tests | Pass | Unit and integration tests, the race detector, vet, generated docs, the installer regression script and GoReleaser configuration validation passed. |
| Linux end to end | Pass | The script reached `e2e ok` with agent pairing, the MCP tool suite, OAuth, mTLS, Docker and Caddy. |

## Reproduce

Use the repository root on Linux with Go 1.26.12 or newer, Node.js, npm, Chrome or Chromium, OpenSSL, tmux, Docker Compose and GoReleaser. The script installs its browser test library in a temporary directory if needed. Set `CHROME_BIN` to the browser executable if it is outside your path.

```sh
go mod verify
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go run ./tools/gendocs -check
bash scripts/test-install.sh
goreleaser check
bash scripts/e2e.sh
```

For the browser check alone, install `playwright-core@1.62.1` in a temporary directory and point the script at a relay binary.

```sh
run=$(mktemp -d)
go build -o "$run/fleet-relay" ./cmd/fleet-relay
npm install --prefix "$run" --ignore-scripts --no-save playwright-core@1.62.1
NODE_PATH="$run/node_modules" CHROME_BIN="$(command -v google-chrome || command -v chromium)" \
  node scripts/test-passkeys.cjs "$run/fleet-relay"
```

To repeat the upgrade check, use [the standalone walkthrough](../install.md#run-the-relay-and-agent) with a disposable v0.6.0 database and one read-only client. Read a sample file, stop the relay, switch only the relay executable and restart with the original arguments. Repeat the read after each switch. Compare the agent configuration and check `PRAGMA quick_check` on the database each time.
