# OAuth for remote MCP clients

v0.1 authenticates AI clients with a bearer token created on the relay host:

```bash
fleet-relay token create --name claude --machines mac-mini,pc
```

The client sends `Authorization: Bearer flt_...` on every request to `/mcp`. That is enough for Cursor, Claude Code, and any other MCP client that can attach a static header.

ChatGPT developer-mode connectors and the Claude web connector expect an OAuth 2.1 authorization server instead of a pasted token. That flow is not implemented in v0.1. This note is the design for it.

## What the next version adds

The relay becomes both the MCP resource server and a single-tenant authorization server. There is no third-party identity provider in the first cut: the person who runs the relay approves clients on a page served by the relay itself.

Endpoints, following the MCP authorization spec, OAuth 2.1, and RFC 9728:

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/.well-known/oauth-protected-resource` | Resource metadata. Points clients at this relay's authorization server and advertises the `fleet` scope. |
| GET | `/.well-known/oauth-authorization-server` | Authorization-server metadata. |
| GET | `/authorize` | Consent page. The operator picks the machine allow-list for this client. |
| POST | `/token` | Authorization-code exchange with PKCE (`S256`). |
| POST | `/register` | Optional dynamic client registration for connectors that require it. |

The Go SDK already wraps `/mcp` with `auth.RequireBearerToken`. v0.2 sets `ResourceMetadataURL` so a client that arrives without a token receives `401` and `WWW-Authenticate` with the metadata URL, which is how ChatGPT and Claude discover the authorization server.

## How a token is born

1. The connector opens `/authorize` with PKCE `code_challenge` and a redirect URI.
2. The operator confirms the client name and ticks the machines it may use. The page is reachable only from a loopback redirect or behind the same basic password set in the relay config. It is not a multi-user account system.
3. The relay stores the authorization code hashed, short-lived, single-use.
4. The connector posts the code and `code_verifier` to `/token`.
5. The relay inserts a row in the existing `tokens` table: SHA-256 of the access token, the machine allow-list chosen on the consent page, and an expiry. The raw token is returned once and is not stored.
6. Refresh tokens, if issued, are stored the same way (hash only) and rotate on use.

Tool calls keep using the v0.1 path. `AuthenticateToken` already rejects a revoked or unknown hash, and the machine allow-list is the same `machines` column. Revoking an OAuth client is `fleet-relay token revoke`.

## What stays out of the first OAuth cut

- Multiple human accounts. One self-hosted relay has one operator.
- Proxying a third-party MCP server's own OAuth dance. That is a later roadmap item: the relay would hold the upstream grant and expose the upstream tools beside the machine tools.
- Sending file contents or command output to the authorization server. OAuth state is names, hashes, and the allow-list. Workload bytes stay on the agent path described in the README.

## Why bearer tokens remain

Static tokens are the right fit for a terminal, a CI job, or Cursor's `headers` block. OAuth does not replace them. Both kinds of credential are rows in `tokens`, compared by hash, and scoped to machines.
