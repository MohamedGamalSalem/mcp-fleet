## Summary

## Docs

- [ ] Docs updated (commands, flags, paths, ports, env vars, and the generated MCP tool table if tools changed: `go run ./tools/gendocs`)

## Test plan

- [ ] `go test ./...`
- [ ] `go vet ./...`
- [ ] `scripts/e2e.sh` (real relay, two agents, every tool, transfer, mcp-remote, negative checks, OAuth DCR + PKCE + loopback redirect + refresh rotation + revocation, Docker + Caddy TLS). Results are in the pull request body, and in `docs/testing/e2e-<version>.md` when behavior changed.
