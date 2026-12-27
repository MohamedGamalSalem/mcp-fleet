# Guided setup acceptance

This is a source preview after v0.5.0. The [v0.5.0 acceptance report](e2e-v0.5.0.md) covers the earlier release.

## Checks

These checks ran on Linux amd64 with Go 1.27.5, Node 24 and Chromium 156. The native desktop open command was replaced with a recording stub during the automated browser check. The browser and Fleet processes were real. No personal client settings or deployed relays were used.

| Check | Result | Observed behavior |
| --- | --- | --- |
| Go tests, race detector, vet and generated docs | Pass | Unit and integration tests passed. No reported races or stale generated table. |
| Quickstart in a clean user configuration directory | Pass | One process started a loopback relay and a local agent. Sign-in needed a code. Reuse of the code was rejected. |
| Desktop and 360px browser layout | Pass | Sign-in, setup, consent and app access fit the page. The copy button copied the MCP URL. The opener received the dashboard address without a code and the selected folder path. |
| OAuth and MCP | Pass | A signed-in browser explicitly approved the app. An independent code-based request completed PKCE and read the sample README. Only five tools were advertised. Approval rejected wildcard and broader grants. |
| Restart, revocation and shutdown | Pass | A saved grant worked with the same folder and failed on a different one. Revoking the app caused the next request to return 401. Stop Fleet exited cleanly. |
| Guided join with a standalone loopback relay | Pass | A new empty folder, owner pairing and restart worked. A full-permission test token could read a fixture. The device declined a write and created no file. |
| Saved configuration | Pass | Health checks used no machine bearer credential. Switching reporting on and off retained the identity, root, access mode and unknown JSON fields. |
| Installer | Pass | An incomplete checksummed archive and a simulated second replacement failure kept both old binaries. A valid archive installed both. The Windows filename test used a simulated MinGW shell on Linux. |
| Live Linux suite | Pass | Two agents, transfer, OAuth, dashboard, pairing and automatic start, diagnostic checks, mcp-remote, mTLS, Docker, Caddy, browser callback and MCP Inspector completed. |
| Portable build matrix | Pass | Both binaries compiled with cgo disabled for Linux, macOS and Windows on amd64 and arm64. Cross-compilation does not verify native desktop integration. |

## Commands

From a clean checkout with Go 1.25 or newer:

```sh
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go run ./tools/gendocs -check
bash scripts/test-install.sh
bash scripts/e2e.sh
```

The live suite uses tmux, Docker Compose, Caddy, Node, Chrome or Chromium, and local test ports. This run used a system CA bundle for npm and the Docker dependency layer behind a package proxy. For a private CA, prebuild the image with `docker build --secret id=go_ca,src=/path/to/ca-bundle.pem -t mcp-fleet-check .`. The optional secret is used only while downloading Go modules.

```sh
for os in linux darwin windows; do
  for arch in amd64 arm64; do
    GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -trimpath \
      -o "dist/$os-$arch/" ./cmd/fleet-relay ./cmd/fleet-agent
  done
done
```

## Repeat the interactive checks

1. In a disposable OS account, run `go run ./cmd/fleet-relay quickstart --open`. Enter the one-time code. Check that the workspace shows online, read-only access and reporting off.
2. Copy the address into a local MCP client with a new server name. Review the displayed client and return address. Decline once, restart authorization and approve read access.
3. Ask for `README.md` on `local`. Check Activity, restart with the same folder and repeat. Switch to a different folder and confirm the old token fails. Return to the starter folder and revoke the app under App access.
4. For a separate relay, start `fleet-agent join` with a test account. Approve the displayed device code under Pair, then run `fleet-agent doctor`. Verify that a write attempt to a disposable file fails on the read-only device.

The browser exercise used a test MCP client. It did not verify any specific release of the Codex desktop app.
