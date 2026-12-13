# v0.5.0 source verification

These checks cover the target `v0.5.0` source tree, including source-only dashboard health, system telemetry, static client grants, and the protected local configuration defaults. They do not describe the contents of `v0.4.0` or claim release acceptance.

| Check | Status | Observed result |
| --- | --- | --- |
| Unit and integration packages | Pass | `go test -count=1 ./...` passed on macOS ARM64 with Go 1.27. |
| Race detector | Pass | `go test -race -count=1 ./...` passed on the same host. |
| Static analysis | Pass | `go vet ./...` passed. |
| Generated MCP tool documentation | Pass | `go run ./tools/gendocs -check` passed. |
| Platform cross-builds | Pass | Agent and relay compiled for all six macOS, Linux, and Windows amd64 and arm64 targets. |
| Docker command sandbox | Pass | `TestDockerSandboxLive` passed with Alpine 3.22 on local Docker. The sandbox read an allowed file, missed an outside file, and ran a job. |
| Linux network-disabled run | Pass | Linux ARM64 with Alpine 3.22 passed the applicable agent subset. Docker was configured with the network disabled. |
| Search cases that use `rg` | Pass with platform caveat | Alpine does not include `rg`, so those cases skipped there. They passed on macOS. The standard-library search paths passed on both. |
| Loopback MCP and OAuth | Pass | `TestLiveToolsAndOAuth` passed with two agents, including OAuth and a 20 MiB transfer. |
| Device pairing | Pass | `TestPairedCommand` passed with approval from a one-time pairing code. |
| Live admin dashboard | Pass | `TestAdminDashboard` passed on a fresh loopback relay. |
| Dashboard browser checks | Pass | Headless Chromium checked dashboard login, simulated data for three devices, responsive layout, and light and dark themes. |
| Full host acceptance | Pending | The complete `scripts/e2e.sh` suite is pending on a disposable Ubuntu amd64 host. |

The six cross-build targets use Linux, macOS, and Windows on amd64 and arm64. macOS and Linux packages use `.tar.gz`, and Windows packages use `.zip`. Release assets are built separately from this local source check.

## Commands

Run these four checks from the source root on macOS or Linux. Go 1.25 or newer is required.

```bash
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go run ./tools/gendocs -check
```

The live Docker and loopback checks are normally started by the end-to-end script, which creates temporary processes and uses loopback ports. It also creates a temporary Docker stack and temporary hosts-file entry. Run it on a disposable Ubuntu amd64 host, not on a live host.

```bash
bash scripts/e2e.sh
```

For host-level acceptance, run the script on a disposable Ubuntu amd64 machine or preemptible VM. Use temporary Docker resources and remove them after the run. Remove any temporary hosts-file changes. Do not run the script on a live host. The earlier macOS loopback run used live test tags. The script remains the reproducible check for pairing, the dashboard, listener controls, installer verification, and live MCP clients.

The dashboard screenshot in the README uses simulated data for three online devices and one low-disk warning. It is illustrative and does not contain live system data or credentials.

## Pending work

Run the full end-to-end script on Ubuntu amd64 and record its results. Until that completes, do not treat these results as full release acceptance.
