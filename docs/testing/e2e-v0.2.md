# End-to-end test, OAuth and capability grants

Live run of this branch on Linux amd64 with Go 1.25, Docker, and Caddy 2.10.2. The script is `scripts/e2e.sh`. It is also the Ubuntu job in CI.

## Results

| Check | Result |
| --- | --- |
| `go test ./...` and `go vet ./...` | Pass, including the in-process OAuth flow |
| Plain relay on `127.0.0.1:8787`, two agents, separate roots and configs | Pass |
| Every tool, 20MB `transfer_file`, job survives client disconnect | Pass |
| OAuth: DCR public client, PKCE S256, loopback redirect on a different port, approval code, `read` grant, refresh rotation, reuse revokes the family, `/revoke` | Pass |
| Scoped token, traversal, symlink escape, denylist | Pass |
| Command policy: `sudo`, `shutdown`, `reboot`, and `start_job` with `sudo` | Pass (`blocked by policy`). `echo sudo` still runs. |
| Interactive terminal | Pass. `start_session` running `cat`, `session_write`, `session_read`, `list_sessions`, and `kill_session`. `sudo` is rejected. |
| Audit log | Pass. `fleet-relay audit list` recorded `run_command` and `write_file`, included the policy denial, and did not contain the file body or the bearer token. |
| Keep-awake | Pass. The laptop agent log contained a `keep-awake` line while commands and jobs ran. |
| Service unit text | Pass. `print-service systemd` has `Restart=on-failure`, `print-service launchd` has `SuccessfulExit`, and `print-service task` has `LogonTrigger` and `RestartOnFailure`. The live script does not load the user unit. |
| Tray status | Pass. `fleet-tray status` printed `connected`, `laptop`, and the relay URL from the live agent's status file. |
| Tool catalog | Pass. `search_tools` with `git diff` returned `git_diff`. `fleet-relay catalog hide` and `catalog alias` wrote `catalog.json` mode `0600`, and `catalog list` showed `git_diff` hidden and `sh` as an alias of `run_command`. |
| Docker sandbox | Pass. `TestDockerSandboxLive` ran `cat` inside `alpine:3.22`, read a file in the allowed root, did not read a file outside it, and had no `eth0`. A `start_job` echo completed in the same container. |
| Listener controls | Pass. `--allow 203.0.113.0/24` returned 403 to 127.0.0.1, including when `X-Forwarded-For` named an allowed address. `--allow 127.0.0.1` accepted `list_machines`. `--client-ca` rejected enrollment and an agent run with no client certificate. An agent enrolled with `--tls-cert` and `--tls-key` connected and `run_command` printed `fleet-mtls-marker`. |
| Installer | Pass. `scripts/install.sh` installed the archive whose SHA-256 matched `checksums.txt`, and refused the same archive after one byte was appended. The refused run left no binary in the install directory. |
| Admin dashboard | Pass. `fleet-relay oauth code` signed in at `/admin`. The page showed `laptop` online with its OS, arch, and version, and `spare` offline. Pausing `workstation` made `run_command` fail, and resuming it printed `fleet-admin-marker`. A post without the CSRF token was rejected. Rename and revoke updated `spare`. The audit page filtered `run_command` on `workstation`. The stylesheet is served by the relay. |
| Device pairing | Pass. `fleet-agent enroll` without `--code` printed a code. `fleet-relay devices approve` enrolled `pairbox`. The database did not contain the code or the device token. `run_command` printed `fleet-pair-marker`. `devices revoke` dropped the live socket. |
| Duplicate live agent | Pass (`already connected`) |
| Offline machine after SIGTERM | Pass (`offline`) |
| SIGTERM kills the job child and the relay status is `cancelled` | Pass |
| Revoked static token | Pass (`401`) |
| Database and agent config mode `0600` | Pass |
| `mcp-remote` stdio bridge with a bearer header | Pass (`list_machines`) |
| `docker compose up --build -d` | Pass. Container logs the cleartext warning. `GET /healthz` on `127.0.0.1:8787` is ok. Enrollment via `compose exec` works. |
| Caddy `tls internal` on `localhost:8443` in front of that port | Pass. Health and authorization-server metadata over HTTPS with the internal CA. |
| Fake web connector (`scripts/fake-web-client`) | Pass. Chrome opens the approval page over HTTPS, submits the one-time code and a read-only grant, and the redirect lands on `https://chatgpt.example:8444/callback` (a different origin). Discovery, DCR, PKCE, `resource`, `tools/list`, `tools/call`, shell denial, refresh, and revoke all passed. |
| MCP Inspector CLI | Pass. `npx @modelcontextprotocol/inspector --cli` listed tools over HTTPS with the connector's access token and `NODE_EXTRA_CA_CERTS`. |

## Commands

```bash
bash scripts/e2e.sh
```

The script builds `fleet-relay` and `fleet-agent`, enrolls `laptop` and `workstation`, creates a both-machines token and a laptop-only token with `--grant`, prints an approval code, and runs `go test -tags e2e ./internal/e2e`. That test includes the command-policy denials (`sudo`, `shutdown`, `reboot`, and `start_job` with `sudo`), an interactive terminal, and a `search_tools` query. The script then checks `print-service` for the systemd, launchd, and Windows task definitions, and checks the laptop agent log for a keep-awake line. It hides `git_diff` and aliases `run_command` to `sh` in a catalog file, reads `fleet-relay audit list`, and checks that `run_command` and `write_file` were recorded, that the policy denial is in the log, and that the file body and the bearer token are not. It revokes the narrow token, runs `TestDockerSandboxLive` against the local Docker daemon, and drives `npx mcp-remote`. On separate ports it starts a relay whose `--allow` range excludes the client, then one that includes it, then a relay with `--client-ca`. The default relay on `127.0.0.1:8787` does not set either flag. It signs in to `/admin` with a fresh approval code, pauses and resumes a live agent, and checks rename, revoke, and the audit filter. It enrolls `pairbox` with a pairing code, checks the database does not store that code or the device token, runs a command, and revokes the live socket. It then runs `scripts/install.sh` against a local release directory. The script installs when the archive matches `checksums.txt` and exits when the archive does not.

The Docker half publishes the relay on `127.0.0.1:8787` with `--public-url https://localhost:8443`. Caddy terminates TLS for that origin and for `https://chatgpt.example:8444`, which proxies to the fake connector's callback. `scripts/fake-web-client` is the hosted-client stand-in: Chrome submits the real approval form, then the official Go SDK and the MCP Inspector call the relay.
