# OAuth for MCP clients

The relay is the MCP resource server and its own OAuth 2.1 authorization server. Every spec-compliant client uses the same flow. There is no per-client branch in the server.

Static bearer tokens stay for clients that can only send a header. They are rows in the same `tokens` table.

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
| GET | `/authorize` | Approval page. |
| POST | `/token` | Code exchange and refresh. |
| POST | `/revoke` | RFC 7009. Unknown tokens still return 200. |

Set `--public-url https://fleet.example.com` when a reverse proxy terminates TLS. That origin is the issuer and the resource audience. Without it, the relay uses the request host, and `X-Forwarded-Proto` / `X-Forwarded-Host` only when the peer is loopback.

## What the operator does

```bash
fleet-relay oauth code --db /var/lib/mcp-fleet/fleet.db
```

The code is shown once, lasts 15 minutes, and is stored as a SHA-256 hash. On the approval page the operator types it and ticks capabilities per machine:

| Capability | Tools |
| --- | --- |
| `read` | `read_file`, `list_dir`, `search_files` |
| `write` | `write_file`, `edit_file` |
| `shell` | `run_command`, `start_job`, `job_status`, `job_logs`, `cancel_job`, `start_session`, `session_write`, `session_read`, `list_sessions`, `kill_session` |
| `git` | `git_status`, `git_diff` |
| `transfer` | `transfer_file` on that machine |
| `browser` | `browser` (unchecked by default on `/authorize`) |
| `computer` | `computer_screenshot`, `computer_action` (unchecked by default on `/authorize`) |

`list_machines` needs no capability. On `/authorize`, `browser` and `computer` start unchecked so operators grant them explicitly. A static token created without `--grant` still has every capability. `fleet-relay token revoke` and `fleet-relay oauth grant revoke` drop a grant on the next call. `fleet-relay oauth client revoke` drops the client and every grant it issued.

## What the client does

1. Register with `token_endpoint_auth_method=none` (the default here) or `client_secret_basic` / `client_secret_post`. Public clients get no secret. PKCE S256 is required either way.
2. Open `/authorize` with `response_type=code`, `code_challenge_method=S256`, and `resource` set to the MCP URL (RFC 8707).
3. Exchange the code at `/token` with the same `redirect_uri`, `resource`, and `code_verifier`.
4. Send `Authorization: Bearer flt_...` to `/mcp`. The token expires in one hour and is bound to that resource URL.
5. Refresh with `grant_type=refresh_token`. The refresh token rotates. Presenting a used refresh token revokes the whole family.

Redirect URIs must match a registered URI. `https` is exact. `http` is allowed only for `localhost`, `127.0.0.1`, and `[::1]`, and the port may differ (RFC 8252). The authorization response includes `iss` (RFC 9207).

Authorization, token, registration, and revocation are limited to 30 requests a minute per source IP.

## Clients

The commands are in the README section [Connect any MCP client](../README.md#connect-any-mcp-client). ChatGPT, Claude.ai, Claude Code, OpenCode, Pi, Gemini CLI, Codex, and Cursor use this flow. VS Code's documented OAuth object requires a pre-registered `oauth.clientId`, so that editor uses a static bearer token. A stdio-only client can use `mcp-remote` with the same bearer header.

Turn on MFA on the ChatGPT or Claude account that is allowed to complete the approval page, and on the operator account that can read the relay database. The relay has no user accounts and cannot enforce MFA itself. `--allow` and `--client-ca` on `fleet-relay serve` are the listener controls; see the README security section.

## Dashboard

`/admin` is the operator dashboard. It is served by `fleet-relay` from files embedded in the binary. Sign-in uses a one-time code from `fleet-relay oauth code`, the same code the MCP approval page accepts. The code is stored as a SHA-256 hash and works once. A successful sign-in sets an `HttpOnly` `SameSite=Strict` cookie named `fleet_admin` on the `/admin` path. The cookie is `Secure` when the relay origin is `https`. Each later POST carries the CSRF token from the page and must come from that origin. The dashboard lists devices, OAuth clients, grants, and the audit log. Pausing a device rejects tool calls aimed at it. Revoking a device closes its live socket. `--allow` and `--client-ca` apply to `/admin` because it is on the same listener as the rest of the relay. The same session opens `/admin/pair`.

## Device pairing

`fleet-agent enroll` without `--code` generates a device token locally and sends only the SHA-256 hash to `POST /api/v1/pair`, along with a one-time code it prints. The code expires in 10 minutes, is single-use, and the endpoint is rate-limited like enrollment. The owner approves it with `fleet-relay devices approve CODE` or by signing in at `/admin/pair` with `fleet-relay oauth code` and submitting the same code. `fleet-relay devices revoke` marks the device revoked; the running relay closes that socket within a second. `fleet-relay enroll create` and `fleet-agent enroll --code` remain for a pre-shared code.

## Out of this cut

- More than one human account.
- Client ID metadata documents. Clients that prefer them fall back to dynamic registration because this server does not advertise the document method.
- Proxying another MCP server's OAuth. That stays on the roadmap.
- The approval page does not see file contents or command output.
