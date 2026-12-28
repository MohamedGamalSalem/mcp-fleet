# OAuth for MCP clients

The relay is the MCP resource server and its own OAuth 2.1 authorization server. Every spec-compliant client uses the same flow. There is no per-client branch in the server.

Static bearer tokens stay for clients that can only send a header. They are rows in the same `tokens` table.

`v0.4.0` contains the core OAuth flow. `v0.5.0` adds static-token visibility and system health to the operator dashboard. `v0.6.0` adds read-only Quickstart and narrower approval defaults. `v0.6.1` adds owner passkeys for private HTTPS dashboards. `v0.7.0` adds a [dashboard terminal](relay.md#open-a-dashboard-terminal) for the owner. Opening it requires a fresh passkey check and explicit local opt-in. No OAuth scope or static grant can control the owner’s session. MCP shell tools and existing app permissions stay separate.

## Discovery

A call to `/mcp` without a bearer token returns `401` and:

```text
WWW-Authenticate: Bearer resource_metadata="<origin>/.well-known/oauth-protected-resource/mcp"
```

| Method | Path | Role |
| --- | --- | --- |
| GET | `/.well-known/oauth-protected-resource` and `.../mcp` | RFC 9728 protected resource metadata. `resource` is `<origin>/mcp`. `authorization_servers` is the relay origin. |
| GET | `/.well-known/oauth-authorization-server` | RFC 8414 metadata. PKCE `S256` only. Grants `authorization_code` and `refresh_token`. |
| POST | `/register` | RFC 7591 dynamic client registration. |
| GET, POST | `/authorize` | Review permissions and approve or decline. |
| GET, POST | `/admin/connect` | Quickstart only. Discover this local endpoint through the authorization server metadata. |
| POST | `/token` | Code exchange and refresh. |
| POST | `/revoke` | RFC 7009. Unknown tokens still return 200. |

Set `--public-url https://fleet.example.com` when a reverse proxy terminates TLS. That origin is the issuer and the resource audience. Without it, the relay uses the request host, and `X-Forwarded-Proto` / `X-Forwarded-Host` only when the peer is loopback.

## Local quickstart

`fleet-relay quickstart` exposes a single read-only device on loopback. Discovery advertises `/admin/connect`. A signed-in owner sees the folder, client name, return address, and an explicit **Allow read access** or **Decline** choice. The approval requires an owner session, a matching origin and a CSRF token. No app is approved automatically. In a different browser, use a fresh code from the Fleet window. The fallback `/authorize` route always requires a one-time code to approve.

Both paths accept only `local:read`. Wildcards and other capabilities are rejected on the server. Registration gives no file access. Declining consumes the pending request and returns `access_denied` without consuming a code. Changing folders switches to a separate database. Stop takes the agent offline while **App access → Revoke** removes the app’s grants and refresh tokens.

## Standalone relay

Pair the computer first. `fleet-agent enroll` without `--code` prints a device pairing code. Approve that code with `fleet-relay devices approve CODE` or from `/admin/pair`. The device code expires in 10 minutes and works once.

On Linux, run `fleet-relay oauth code` as the account running the system unit `fleet-relay.service`. If the unit has a dedicated user, an administrator can run the following command.

```bash
sudo -u "$(systemctl show fleet-relay -p User --value)" fleet-relay oauth code
```

An explicit `--db` takes precedence over your shell's `FLEET_DB`. With neither set, the command looks up the running service's database, including paths relative to its working directory. If the service runs as another user, the command stops and tells you how to run it as that user.

Without a running system unit, the command looks for an existing `./data/fleet.db`. For a custom location or another relay, use the same path you gave `serve`.

```bash
fleet-relay oauth code --db /var/lib/mcp-fleet/fleet.db
```

The client approval code is shown once, lasts 15 minutes, and is stored as a SHA-256 hash. On the approval page the operator types it and chooses capabilities per machine.

**v0.6.0.** When one machine is available, only `read` starts checked. With several machines nothing starts checked. The **Select read only** button previews a single machine without consuming a code. Review the permissions and approve separately. The `*` row always starts unchecked. Existing grants keep their permissions.

**v0.5.0.** The default includes `read`, `write`, `shell`, `git` and `transfer` on each current machine. Before approving, clear all permissions except those you intend to grant. [Read-only setup](install.md#6-connect-codex-with-read-only-access) shows which boxes to leave checked.

| Capability | Tools |
| --- | --- |
| `read` | `read_file`, `list_dir`, `search_files` |
| `write` | `write_file`, `edit_file` |
| `shell` | `run_command`, `start_job`, `job_status`, `job_logs`, `cancel_job`, `start_session`, `session_write`, `session_read`, `list_sessions`, `kill_session` |
| `git` | `git_status`, `git_diff` |
| `transfer` | `transfer_file` on that machine |
| `browser` | `browser` (unchecked by default on `/authorize`) |
| `computer` | `computer_screenshot`, `computer_action` (unchecked by default on `/authorize`) |

`list_machines` works without a capability grant. Uncheck every capability the client does not need on each machine. Leave `*` unchecked unless access to every current and future machine is deliberate. Before approval, recheck every machine and capability.

If the approval code is invalid, retry keeps the submitted selections that are still supported. A supported empty selection remains empty. Enter a current one-time code and retry. A new request after expiry starts with the defaults for your version.

Start with `read` on one machine. Add `write` after checking the agent root. Add `transfer` to both ends only for an intended machine-to-machine file flow. Add `git` or `shell` only when the task needs them.

Shell tools run as the agent OS account. That account can read its `agent.json` and machine credential. Keep owner credentials, the relay database, and TLS private keys out of the agent account, and use a separate account for the relay.

A static token created without `--grant` has every capability on its selected machines. `fleet-relay token revoke` and `fleet-relay oauth grant revoke` drop a grant on the next call. `fleet-relay oauth client revoke` removes the client and every grant it issued.

### Changes in v0.5.0

`v0.5.0` adds optional system reporting to agent heartbeats. It is off by default. When enabled, a connected and unpaused reporting agent includes `system` and `system_updated_at` in `list_machines` for clients with `read` access to that machine. `read` is enough to inspect CPU, memory, disk, uptime, and health without granting `shell`.

Older agents omit the telemetry fields.

## What the client does

1. Register with `token_endpoint_auth_method=none` (the default here) or `client_secret_basic` / `client_secret_post`. Public clients get no secret. PKCE S256 is required either way.
2. Open `/authorize` with `response_type=code`, `code_challenge_method=S256`, and `resource` set to the MCP URL (RFC 8707).
3. Exchange the code at `/token` with the same `redirect_uri`, `resource`, and `code_verifier`.
4. Send `Authorization: Bearer flt_...` to `/mcp`. The access token expires in one hour and is bound to that resource URL.
5. Refresh with `grant_type=refresh_token`. A refresh token expires 30 days after issue. A refresh issues a new token with a new lifetime and retires the old one. Presenting a used refresh token revokes the whole family. A previously issued refresh token remains revocable before its expiry.

Redirect URIs must match a registered URI. `https` is exact. `http` is allowed only for `localhost`, `127.0.0.1`, and `[::1]`, and the port may differ (RFC 8252). The authorization response includes `iss` (RFC 9207).

Authorization, token, registration, and revocation are limited to 30 requests a minute per source IP.

## Clients

[Connect an MCP client](relay.md#connect-an-mcp-client) covers the server URL and permissions. A client that supports MCP Streamable HTTP and OAuth discovery can use this flow. A client that can send only a static bearer header can use a token. The end-to-end script verifies an `mcp-remote` bridge.

Protect the browser account that can reach the approval page and the relay owner account with MFA where the provider supports it. The relay has no user accounts and cannot enforce MFA itself. `--allow` and `--client-ca` on `fleet-relay serve` are the listener controls. See the [README security section](../README.md#security).

## Dashboard

`fleet-relay` serves the operator dashboard at `/admin`. The first sign-in and recovery use a one-time code from `fleet-relay oauth code`. The same kind of code can approve an MCP client. Each code works once, defaults to 15 minutes and is stored as a SHA-256 hash. Generate separate codes for distinct approvals.

Standalone relays can offer [passkey sign-in](relay.md#sign-in-with-a-passkey) when `--public-url` specifies an HTTPS origin with a DNS hostname. Use the exact configured address. A discoverable WebAuthn credential requires user verification. The browser checks the hostname and the relay checks the configured origin, including the port. A browser receives a two-minute, single-use challenge tied to a secure, host-only transaction cookie. The relay stores the public credential record in SQLite. The private key stays with the authenticator or synced passkey provider.

Either login method creates a 12-hour `HttpOnly`, `SameSite=Strict` cookie named `fleet_admin` on the `/admin` path. The cookie is `Secure` on HTTPS. Authenticated changes require a CSRF token and the correct origin. Adding or removing a passkey requires an owner session created within the last 10 minutes. Removal signs out all dashboard sessions. Machine credentials and MCP tokens cannot sign in to the dashboard. Passkeys do not approve MCP clients.

The `v0.4.0` dashboard listed devices, OAuth clients, OAuth grants, and the audit log. Pausing a device rejects tool calls aimed at it. Revoking a device closes its live socket. `--allow` and `--client-ca` apply to `/admin` because it is on the same listener as the rest of the relay. The same session opens `/admin/pair`.

`v0.5.0` adds authenticated device-health views and rows for static bearer-token grants. A static token row identifies the token, its machine and capability scope, status, expiry, and last use. The raw token remains unavailable.

## Device pairing

`fleet-agent enroll` without `--code` generates a device token locally and sends only the SHA-256 hash to `POST /api/v1/pair`, along with a one-time code it prints. The code expires in 10 minutes, is single-use, and the endpoint is rate-limited like enrollment. The owner approves it with `fleet-relay devices approve CODE` or at `/admin/pair` after a dashboard login with `fleet-relay oauth code` and submitting the same code. `fleet-relay devices revoke` marks the device revoked. The running relay closes that socket within a second. `fleet-relay enroll create` and `fleet-agent enroll --code` remain for a pre-shared code.

In v0.6.0, use `fleet-agent report-system on` or `off` and restart the agent. On v0.5.0, stop the agent and edit the existing `agent.json`. The [system reporting guide](reference.md#system-reporting) covers both methods, including a script that preserves the machine identity, credential and folders. Keep the file private and do not enroll again to change this setting.

## Out of this cut

- More than one human account.
- Client ID metadata documents. Clients that prefer them fall back to dynamic registration because this server does not advertise the document method.
- Proxying another MCP server's OAuth. That stays on the roadmap.
- The approval page does not see file contents or command output.
