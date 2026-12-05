#!/bin/sh
# Install fleet-relay and fleet-agent from a GitHub release.
# The archive is checked against checksums.txt before anything is installed.
#
#   curl -fsSL https://raw.githubusercontent.com/MohamedGamalSalem/mcp-fleet/main/scripts/install.sh | sh
#
# FLEET_VERSION       release tag (v0.2.0 or 0.2.0). Default is the latest release.
# FLEET_PREFIX        install directory. Default is /usr/local/bin when writable,
#                     otherwise $HOME/.local/bin.
# FLEET_RELEASE_BASE  directory URL that holds the archive and checksums.txt.
#                     Default is the GitHub release download URL.
# GITHUB_TOKEN        sent when set, so a private release can be downloaded.
set -eu

repo="MohamedGamalSalem/mcp-fleet"

die() {
	printf '%s\n' "$1" >&2
	exit 1
}

fetch() {
	url=$1
	out=$2
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		curl -fsSL -H "Authorization: Bearer ${GITHUB_TOKEN}" -o "$out" "$url"
	else
		curl -fsSL -o "$out" "$url"
	fi
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	else
		die "sha256sum or shasum is required"
	fi
}

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
linux | darwin) ;;
mingw* | msys* | cygwin*) os=windows ;;
*) die "unsupported operating system: $os" ;;
esac

arch=$(uname -m)
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "unsupported architecture: $arch" ;;
esac

case "$os" in
windows) ext=zip ;;
*) ext=tar.gz ;;
esac

if [ -n "${FLEET_VERSION:-}" ]; then
	case "$FLEET_VERSION" in
	v*) tag=$FLEET_VERSION ;;
	*) tag="v${FLEET_VERSION}" ;;
	esac
else
	command -v curl >/dev/null 2>&1 || die "curl is required"
	meta=$(mktemp)
	fetch "https://api.github.com/repos/${repo}/releases/latest" "$meta"
	tag=$(sed -n 's/^  "tag_name": "\(v[^"]*\)".*/\1/p' "$meta" | head -n 1)
	rm -f "$meta"
	[ -n "$tag" ] || die "could not read the latest release tag"
fi
ver=${tag#v}

base=${FLEET_RELEASE_BASE:-https://github.com/${repo}/releases/download/${tag}}
archive="mcp-fleet_${ver}_${os}_${arch}.${ext}"

if [ -n "${FLEET_PREFIX:-}" ]; then
	prefix=$FLEET_PREFIX
	mkdir -p "$prefix"
elif [ -w /usr/local/bin ]; then
	prefix=/usr/local/bin
else
	prefix="${HOME}/.local/bin"
	mkdir -p "$prefix"
fi

work=$(mktemp -d)
cleanup() { rm -rf "$work"; }
trap cleanup EXIT

fetch "${base}/checksums.txt" "$work/checksums.txt"
fetch "${base}/${archive}" "$work/${archive}"

expected=$(awk -v name="$archive" '$2 == name { print $1; exit }' "$work/checksums.txt")
[ -n "$expected" ] || die "checksums.txt has no entry for ${archive}"
got=$(sha256_of "$work/${archive}")
if [ "$got" != "$expected" ]; then
	die "checksum mismatch for ${archive}"
fi

case "$ext" in
tar.gz) tar -xzf "$work/${archive}" -C "$work" ;;
zip)
	command -v unzip >/dev/null 2>&1 || die "unzip is required"
	unzip -q -o "$work/${archive}" -d "$work"
	;;
esac

for bin in fleet-relay fleet-agent; do
	[ -f "$work/${bin}" ] || die "archive is missing ${bin}"
	# cp then chmod, so a half-written file is not left executable in place.
	tmp="${prefix}/${bin}.tmp.$$"
	cp "$work/${bin}" "$tmp"
	chmod 0755 "$tmp"
	mv "$tmp" "${prefix}/${bin}"
done

printf 'installed %s and %s to %s\n' fleet-relay fleet-agent "$prefix"
case ":$PATH:" in
*":${prefix}:"*) ;;
*) printf 'add %s to PATH\n' "$prefix" ;;
esac
