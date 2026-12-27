#!/usr/bin/env bash
# Offline installer regressions. Only the temporary prefix is modified.
set -euo pipefail
installer="$(cd "$(dirname "$0")" && pwd)/install.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin" "$tmp/release" "$tmp/build"
export FLEET_PREFIX="$tmp/installed here"
export FLEET_RELEASE_BASE="file://$tmp/release"
export FLEET_VERSION=v9.9.9
export GITHUB_TOKEN=fixture-only
export REAL_MV="$(command -v mv)"
export PATH="$tmp/bin:$PATH"

cat > "$tmp/bin/curl" <<'STUB'
#!/bin/sh
# Mirror downloads must never include the default GitHub authorization header.
[ "$#" -eq 4 ] && [ "$1" = -fsSL ] && [ "$2" = -o ] || exit 42
cp "${4#file://}" "$3"
STUB
cat > "$tmp/bin/uname" <<'STUB'
#!/bin/sh
case "$1" in
-s) echo "${TEST_OS:-Linux}" ;;
-m) echo x86_64 ;;
esac
STUB
cat > "$tmp/bin/mv" <<'STUB'
#!/bin/sh
if [ "${FAIL_AGENT:-}" = yes ] && [ "$2" = "$FLEET_PREFIX/.mcp-fleet-install/fleet-agent" ]; then
    echo "simulated second replacement failure" >&2
    exit 43
fi
exec "$REAL_MV" "$@"
STUB
chmod +x "$tmp/bin/"*
archive=mcp-fleet_9.9.9_linux_amd64.tar.gz
pack() {
  tar -C "$tmp/build" -czf "$tmp/release/$archive" "$@"
  (cd "$tmp/release" && sha256sum "$archive" > checksums.txt)
}
expect_failure() {
  if sh "$installer" >"$tmp/output" 2>&1; then
    echo "installer unexpectedly succeeded" >&2
    exit 1
  fi
  [[ ! -e "$FLEET_PREFIX/.mcp-fleet-install" ]]
}
check_old() {
  [[ "$(cat "$FLEET_PREFIX/fleet-relay")" == old-relay ]]
  [[ "$(cat "$FLEET_PREFIX/fleet-agent")" == old-agent ]]
}
cd "$tmp/build"
echo new-relay > fleet-relay
echo new-agent > fleet-agent
pack fleet-relay
expect_failure
[[ ! -e "$FLEET_PREFIX/fleet-relay" ]]
mkdir -p "$FLEET_PREFIX"
echo old-relay > "$FLEET_PREFIX/fleet-relay"
echo old-agent > "$FLEET_PREFIX/fleet-agent"
expect_failure
check_old
pack fleet-relay fleet-agent
FAIL_AGENT=yes expect_failure
grep -q 'simulated second replacement failure' "$tmp/output"
check_old
echo 'bad checksum' > "$tmp/release/checksums.txt"
expect_failure
check_old
pack fleet-relay fleet-agent
sh "$installer"
for bin in fleet-relay fleet-agent; do
  cmp "$bin" "$FLEET_PREFIX/$bin"
  [[ -x "$FLEET_PREFIX/$bin" ]]
done

archive=mcp-fleet_9.9.9_windows_amd64.zip
cp fleet-relay fleet-relay.exe
cp fleet-agent fleet-agent.exe
zip -q "$tmp/release/$archive" fleet-relay.exe fleet-agent.exe
(cd "$tmp/release" && sha256sum "$archive" > checksums.txt)
TEST_OS=MINGW64_NT FLEET_VERSION=9.9.9 sh "$installer"
cmp fleet-relay.exe "$FLEET_PREFIX/fleet-relay.exe"
cmp fleet-agent.exe "$FLEET_PREFIX/fleet-agent.exe"
echo "installer regressions passed"
