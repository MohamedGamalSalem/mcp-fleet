#!/bin/sh
# Install fleet-relay and fleet-agent from a checksummed GitHub release.
# FLEET_VERSION       release tag with or without v (default: latest release)
# FLEET_PREFIX        install directory (default: writable /usr/local/bin or ~/.local/bin)
# FLEET_RELEASE_BASE  optional mirror containing the archive and checksums.txt
# GITHUB_TOKEN        optional authentication for the default GitHub endpoints
set -eu

repo="MohamedGamalSalem/mcp-fleet"

die() {
	printf '%s\n' "$1" >&2
	exit 1
}

fetch() {
	if [ -n "${GITHUB_TOKEN:-}" ] && [ -z "${FLEET_RELEASE_BASE:-}" ]; then
		curl -fsSL -H "Authorization: Bearer ${GITHUB_TOKEN}" -o "$2" "$1"
	else
		curl -fsSL -o "$2" "$1"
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
linux | darwin) ext=tar.gz; suffix="" ;;
mingw* | msys* | cygwin*) os=windows; ext=zip; suffix=.exe ;;
*) die "unsupported operating system: $os" ;;
esac

arch=$(uname -m)
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "unsupported architecture: $arch" ;;
esac

command -v curl >/dev/null 2>&1 || die "curl is required"
work=$(mktemp -d)
stage=""
replacing=no
bins="fleet-relay${suffix} fleet-agent${suffix}"

cleanup() {
	trap '' HUP INT TERM
	rm -rf "$work"
	[ -n "$stage" ] || return 0
	if [ "$replacing" = yes ]; then
		failed=no
		for bin in $bins; do
			# A missing staged file means its rename completed.
			[ ! -e "$stage/$bin" ] || continue
			if [ -f "$stage/$bin.old" ]; then
				mv -f "$stage/$bin.old" "$prefix/$bin" || failed=yes
			else
				rm -f "$prefix/$bin" || failed=yes
			fi
		done
		if [ "$failed" = yes ]; then
			printf 'Rollback failed. Recovery files kept in %s\n' "$stage" >&2
			return 1
		fi
	fi
	rm -rf "$stage"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

if [ -n "${FLEET_VERSION:-}" ]; then
	ver=${FLEET_VERSION#v}
else
	fetch "https://api.github.com/repos/${repo}/releases/latest" "$work/latest.json"
	ver=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"v\([^"]*\)".*/\1/p' "$work/latest.json" | head -n 1)
	[ -n "$ver" ] || die "could not read the latest release tag; set FLEET_VERSION to a published version"
fi
case "$ver" in
"" | *[!a-zA-Z0-9.+_-]*) die "invalid release version" ;;
esac

base=${FLEET_RELEASE_BASE:-https://github.com/${repo}/releases/download/v${ver}}
archive="mcp-fleet_${ver}_${os}_${arch}.${ext}"
printf 'Downloading %s\n' "$archive"
fetch "${base}/checksums.txt" "$work/checksums.txt"
fetch "${base}/${archive}" "$work/${archive}"
expected=$(awk -v name="$archive" '$2 == name { print $1 }' "$work/checksums.txt")
[ -n "$expected" ] || die "checksums.txt has no entry for ${archive}"
got=$(sha256_of "$work/${archive}")
[ "$got" = "$expected" ] || die "checksum mismatch for ${archive}"

case "$ext" in
tar.gz) tar -xzf "$work/${archive}" -C "$work" ;;
zip)
	command -v unzip >/dev/null 2>&1 || die "unzip is required"
	unzip -q -o "$work/${archive}" -d "$work"
	;;
esac
for bin in $bins; do
	[ -f "$work/$bin" ] && [ -s "$work/$bin" ] && [ ! -L "$work/$bin" ] || die "archive is missing a valid $bin"
done

if [ -n "${FLEET_PREFIX:-}" ]; then
	prefix=$FLEET_PREFIX
elif [ -w /usr/local/bin ]; then
	prefix=/usr/local/bin
else
	prefix="${HOME}/.local/bin"
fi
mkdir -p "$prefix"
# Stage on the destination filesystem. An exclusive directory prevents two
# installers from interleaving their replacements or rolling each other back.
lock="$prefix/.mcp-fleet-install"
mkdir -m 700 "$lock" || die "cannot start installation; check permissions or another install in $lock"
stage=$lock
for bin in $bins; do
	if [ -L "$prefix/$bin" ] || { [ -e "$prefix/$bin" ] && [ ! -f "$prefix/$bin" ]; }; then
		die "expected a regular file at $prefix/$bin; choose another FLEET_PREFIX"
	fi
	cp "$work/$bin" "$stage/$bin"
	chmod 0755 "$stage/$bin"
	if [ -f "$prefix/$bin" ]; then
		cp -p "$prefix/$bin" "$stage/$bin.old"
	fi
done

replacing=yes
for bin in $bins; do
	mv -f "$stage/$bin" "$prefix/$bin"
done
replacing=no
printf 'Installed fleet-relay and fleet-agent v%s in %s\n' "$ver" "$prefix"
case ":$PATH:" in
*":${prefix}:"*) ;;
*) printf 'Add %s to PATH to use the commands from any directory.\n' "$prefix" ;;
esac
