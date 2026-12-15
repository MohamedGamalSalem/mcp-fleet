# v0.5.0 verification report

These checks are preflight verification for the [v0.5.0 release](https://github.com/MohamedGamalSalem/mcp-fleet/releases/tag/v0.5.0). They cover the source tree, hosted CI, a full Linux run, and a snapshot run on a disposable Ubuntu runner, including dashboard health, system telemetry, static client grants, and the protected local configuration defaults.

The full script and CI results below were confirmed on 2026-12-13 UTC. The snapshot packaging check used the release configuration without publishing artifacts. The published release archives require separate download verification.

## Preflight checks

| Check | Status | Observed result |
| --- | --- | --- |
| Unit and integration packages | Pass | On macOS arm64 with Go 1.27.4, `go test -count=1 ./...` and `go test -race -count=1 ./...` each completed 198 passing events with no skips, including live Docker and Playwright 1.66.0 checks. |
| Targeted regressions | Pass | Ten repetitions of the default-capability, retry-selection, and expired-access revocation checks passed. `TestReportedSystemStatsThroughMCP` passed and confirmed that `read` access can fetch system fields without shell access. |
| Static analysis and hosted jobs | Pass | `go vet ./...` passed. Hosted Linux, macOS, and Windows jobs passed vet, documentation, test, and tray builds, including the Windows stub. |
| Generated MCP tool documentation | Pass | `go run ./tools/gendocs -check` passed. |
| Platform cross-builds | Pass | Agent and relay compiled for all six macOS, Linux, and Windows amd64 and arm64 targets. |
| Docker command sandbox test | Pass | `TestDockerSandboxLive` passed with Alpine 3.22 on local Docker. The sandbox read an allowed file, missed an outside file, and ran a job. |
| Linux arm64 network-disabled subset | Pass | The applicable agent tests passed with the Docker network disabled. This is a separate check from `TestDockerSandboxLive`. |
| Search cases that use `rg` | Pass with platform caveat | Alpine does not include `rg`, so those cases skipped there. They passed on macOS. The standard-library search paths passed on both. |
| Loopback MCP and OAuth | Pass | `TestLiveToolsAndOAuth` passed with two agents, including OAuth and a 20 MiB transfer. |
| Device pairing | Pass | `TestPairedCommand` passed with approval from a one-time pairing code. |
| Live admin dashboard | Pass | `TestAdminDashboard` passed on a fresh loopback relay. |
| Dashboard browser checks | Pass | Headless Chromium checked dashboard login, simulated data for three devices, responsive layout, and light and dark themes. |
| Full host acceptance | Pass | `bash scripts/e2e.sh` passed on a disposable Ubuntu x86-64 runner with Go 1.25.0 and Node 22. The final marker was `e2e ok`. |
| Snapshot packaging | Pass | GoReleaser 2.20.6 configuration checking and a snapshot build on a disposable Ubuntu runner passed on the same production configuration. Six archives had SHA-256 checksums, expected files and documentation, executable binaries, and a Linux amd64 tray. The snapshot run did not publish artifacts. |

The cross-build targets use Linux, macOS, and Windows on amd64 and arm64. Their release format is `.tar.gz` for macOS and Linux and `.zip` for Windows. Snapshot archives were build output from the snapshot run. The [v0.5.0 release](https://github.com/MohamedGamalSalem/mcp-fleet/releases/tag/v0.5.0) hosts the downloadable archives and [`checksums.txt`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.5.0/checksums.txt).

The source tree also includes a browser check that requires Playwright and Chromium. The dashboard browser rows record source behavior checks.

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

For host-level acceptance, run the script on a disposable Ubuntu amd64 machine or preemptible VM. Use temporary Docker resources and remove them after the run. Remove any temporary hosts-file changes. Do not run the script on a live host. The latest pass included build, plain relay, duplicate-agent rejection, tools and the 20 MiB transfer, OAuth, signals, service files and keep-awake behavior, dashboard, catalog, audit, pairing, Docker sandbox, `mcp-remote`, installer and tamper checks, IP allow list, client certificates, Docker with Caddy TLS, and the fake web connector.

The dashboard screenshot in the README uses simulated data for three online devices and one low-disk warning. It is illustrative and does not contain live system data or credentials.

## Verify release downloads

The preflight results above do not verify the hosted `v0.5.0` archives. Before you extract or run an archive, compare its SHA-256 hash with the [`checksums.txt`](https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.5.0/checksums.txt) from the [v0.5.0 release](https://github.com/MohamedGamalSalem/mcp-fleet/releases/tag/v0.5.0).

From a new directory, download `checksums.txt` and the archive for your platform. This example uses the Linux amd64 archive.

```bash
curl -fsSLO https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.5.0/checksums.txt
curl -fsSLO https://github.com/MohamedGamalSalem/mcp-fleet/releases/download/v0.5.0/mcp-fleet_0.5.0_linux_amd64.tar.gz
grep 'mcp-fleet_0.5.0_linux_amd64.tar.gz$' checksums.txt | sha256sum -c -
```

On macOS, replace `sha256sum -c -` with `shasum -a 256 -c -`. On Windows, run `Get-FileHash -Algorithm SHA256 .\mcp-fleet_0.5.0_windows_amd64.zip` in PowerShell and compare the result with the matching line in `checksums.txt`.
