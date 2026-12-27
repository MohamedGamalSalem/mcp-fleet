# MCP Fleet v0.6.0 acceptance

## Local checks

These checks used temporary application folders, Fleet configuration and a separate Codex profile on Linux amd64. A local GoReleaser v2.20.7 snapshot used version 0.6.0 and omitted only the optional GTK tray build. The browser tests used real Fleet processes and Chromium with a recording stub for the desktop opener.

| Check | Result | Evidence |
| --- | --- | --- |
| Unit and integration tests | Pass | The full Go suite, vet and the generated MCP tool table check completed. |
| Desktop installation | Pass | Clean install, update, missing agent, file collisions, concurrent setup, rollback and launcher argument checks passed. The race detector passed for the installer package. |
| Command-line installer | Pass | The shell regression tests exercised incomplete downloads and restoration of an existing install. |
| Release packaging | Pass | All nine SHA-256 entries matched. The three desktop archives contained the same 12 programs as the six processor-specific archives. OS, CPU, executable modes, launchers, guides and artwork matched. |
| Desktop launch without Go | Pass | Both Linux launchers, Install Fleet and Start Fleet, worked with only shell utilities and a test browser opener on `PATH`. Only installation created shortcuts. |
| Sample workspace | Pass | Real sign-in, clipboard copy, read-only approval, sample read, hidden system reporting, revocation and dashboard shutdown worked on both paths. |
| Clients and pairing | Pass | Codex CLI completed sign-in and revocation. The standalone walkthrough read the sample as one approved device. With two paired devices no grant was preselected. |
| Linux app menu | Pass | GIO launched both entries with a recording terminal in temporary paths containing spaces, literal percent signs, equals signs and desktop field codes. The installed programs reported `0.6.0`. |
| Mixed packages | Pass | An agent for another CPU and an agent from a different commit were both rejected. The installed pair stayed byte-for-byte unchanged. |
| Documentation | Pass | Local links and image references resolved. The README fit 320, 375 and 1130 pixel viewports with the tool list open or closed. |

## Reproduce

```sh
go test -count=1 ./...
go vet ./...
go run ./tools/gendocs -check
go test -race -count=1 ./internal/desktop
bash scripts/test-install.sh
```

To repeat the release checks on an Ubuntu build machine with GoReleaser v2 and the [tray libraries](../../.github/workflows/ci.yml), use a clean tagged checkout. This creates local archives under `dist` without publishing.

```sh
goreleaser check
goreleaser release --skip=publish
(cd dist && sha256sum -c checksums.txt)
```

Extract each desktop package into a fresh folder. Verify the native relay and agent report `0.6.0` with `--version`. Follow the [Quickstart](../quickstart.md) first with **Start Fleet** and then **Install Fleet** in a disposable account. Confirm that revoking access rejects another read, that **Stop Fleet** exits and that the installed **Start Fleet** shortcut works after closing the original window.

The [CI workflow](../../.github/workflows/ci.yml) also runs the Go suite on macOS and Windows. On Ubuntu, `bash scripts/e2e.sh` installs both programs in temporary desktop folders, then exercises a live relay, agents, MCP, OAuth, Docker and Caddy. The [guided setup report](e2e-quickstart.md) and [v0.5.0 report](e2e-v0.5.0.md) record earlier checks.
