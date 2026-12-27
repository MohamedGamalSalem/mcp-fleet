#!/bin/sh
set -eu
# A file manager may start us without a visible terminal for the code.
if [ ! -t 1 ] && [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ] && [ -z "${FLEET_TERMINAL:-}" ]; then
  export FLEET_TERMINAL=1
  for terminal in x-terminal-emulator gnome-terminal konsole xterm; do
    if command -v "$terminal" >/dev/null 2>&1; then
      if [ "$terminal" = gnome-terminal ]; then exec "$terminal" -- "$0" "$@"; fi
      exec "$terminal" -e "$0" "$@"
    fi
  done
fi
cd "$(dirname "$0")"
if [ -d bin/amd64 ]; then
  case "$(uname -m)" in
    arm64|aarch64) cd bin/arm64 ;;
    x86_64|amd64) cd bin/amd64 ;;
    *) echo "This download requires a 64-bit Intel, AMD or ARM computer." >&2; exit 1 ;;
  esac
fi
action=quickstart
if [ "${1:-}" = "--install" ]; then action=install; fi
if ! ./fleet-relay "$action" --open; then
  printf '\nPress Enter to close. '
  read -r answer || true
  exit 1
fi
