#!/bin/sh
set -eu
cd "$(dirname "$0")"
if [ -d bin/amd64 ]; then
  case "$(uname -m)" in
    arm64|aarch64) cd bin/arm64 ;;
    x86_64|amd64) cd bin/amd64 ;;
    *) echo "This download requires a 64-bit Intel, AMD or ARM computer." >&2; exit 1 ;;
  esac
fi
if ! ./fleet-relay quickstart --open; then
  printf '\nPress Enter to close. '
  read -r answer || true
  exit 1
fi
