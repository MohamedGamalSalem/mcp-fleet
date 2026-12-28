# MCP Fleet v0.7.1 approval code checks

| Check | Result | Evidence |
| --- | --- | --- |
| v0.7.0 reproduction | Reproduced | From an empty directory on a Linux host with a running system relay, `fleet-relay oauth code` created `./data/fleet.db` and issued a code there. |
| Database selection | Pass | [Linux, macOS and Windows](https://github.com/MohamedGamalSalem/mcp-fleet/actions/runs/52267822060) ran `TestOAuthCodeDatabase` with an explicit path, an environment override, an existing local database and a missing local database. |
| Dashboard sign-in | Pass | The [Linux end-to-end script](https://github.com/MohamedGamalSalem/mcp-fleet/actions/runs/52267822060/job/161637073833) supplied a disposable relay's PID through a stand-in for `systemctl`. It ran the CLI beside a stale local database, checked that the file stayed empty and signed in to the running relay. |

Run these commands from the repository root on Linux.

```bash
go test ./cmd/fleet-relay -run TestOAuthCodeDatabase
bash scripts/e2e.sh
```
