#!/usr/bin/env bash
# Live end-to-end check for a pull request.
# Starts a real relay and two agents, runs every tool plus the OAuth flow,
# then brings the relay up again with Docker and Caddy TLS.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
RUN=$(mktemp -d)
PROJECT_RUN=$(basename "$RUN" | tr '[:upper:]' '[:lower:]' | sed 's/[^a-z0-9_-]/-/g; s/^[^a-z0-9]*//')
[[ -n "$PROJECT_RUN" ]] || PROJECT_RUN=$(date +%s%N)
PROJECT="fleet-e2e-$PROJECT_RUN"
[[ "$PROJECT" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || { echo "invalid project name: $PROJECT" >&2; exit 1; }
LOG=$RUN/logs
# Keep npm's own diagnostics in this disposable test area. The two command
# wrappers below pass the synthetic headers only to the test clients.
export npm_config_logs_dir="$RUN/npm-logs"
mkdir -p "$LOG" "$RUN/laptop" "$RUN/work" "$RUN/cfg" "$RUN/bin"
compose() {
  $DOCKER compose --project-name "$PROJECT" \
    -f "$ROOT/docker-compose.yml" -f "$RUN/compose.override.yml" "$@"
}
cleanup() {
  if [[ -n "${DOCKER:-}" ]]; then
    compose down -v >/dev/null 2>&1 || true
  fi
  for s in e2e-relay e2e-laptop e2e-work e2e-dup e2e-allow-deny e2e-allow-ok e2e-mtls e2e-mtls-nocert e2e-mtls-agent e2e-pair; do
    tmux -f /exec-daemon/tmux.portal.conf kill-session -t "$s" >/dev/null 2>&1 || tmux kill-session -t "$s" >/dev/null 2>&1 || true
  done
  jobs -p | xargs -r kill >/dev/null 2>&1 || true
  wait || true
}
trap cleanup EXIT

if command -v tmux >/dev/null; then
  TMUX=(tmux)
  if [[ -f /exec-daemon/tmux.portal.conf ]]; then
    TMUX=(tmux -f /exec-daemon/tmux.portal.conf)
  fi
else
  echo "tmux is required" >&2
  exit 1
fi

echo "logs: $LOG"
echo "== build =="
CGO_ENABLED=0 go build -o "$RUN/bin/fleet-relay" ./cmd/fleet-relay
CGO_ENABLED=0 go build -o "$RUN/bin/fleet-agent" ./cmd/fleet-agent
CGO_ENABLED=0 go build -o "$RUN/bin/fleet-tray" ./cmd/fleet-tray
RELAY=$RUN/bin/fleet-relay
AGENT=$RUN/bin/fleet-agent
DB=$RUN/fleet.db

CHROME_BIN=${CHROME_BIN:-$(command -v google-chrome || command -v chromium || true)}
if [[ -n "$CHROME_BIN" ]]; then
  echo "== dashboard passkeys and owner terminal =="
  if ! node -e 'require.resolve("playwright-core")' >/dev/null 2>&1; then
    npm install --prefix "$RUN/webauthn" --no-audit --no-fund --no-save --ignore-scripts playwright-core@1.62.1
  fi
  export CHROME_BIN
  NODE_PATH="$RUN/webauthn/node_modules${NODE_PATH:+:$NODE_PATH}" \
    node scripts/test-passkeys.cjs "$RELAY" "$AGENT"
elif [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
  echo "Chrome is required for the dashboard check in CI" >&2
  exit 1
else
  echo "Skipping browser passkey test. Install Chromium or set CHROME_BIN to run it."
fi

echo "== per-user desktop installation =="
desktop="$RUN/Desktop test"
XDG_DATA_HOME="$desktop" "$RELAY" install
cmp "$RELAY" "$desktop/mcp-fleet/desktop/fleet-relay"
cmp "$AGENT" "$desktop/mcp-fleet/desktop/fleet-agent"
grep -F 'fleet-relay" quickstart --open' "$desktop/applications/mcp-fleet-start.desktop"
grep -F 'fleet-agent" join' "$desktop/applications/mcp-fleet-join.desktop"
grep -F 'fleet-agent" dashboard' "$desktop/applications/mcp-fleet-dashboard.desktop"
test "$("$desktop/mcp-fleet/desktop/fleet-agent" dashboard --relay https://example.test/mcp --print)" = "https://example.test/admin"
XDG_DATA_HOME="$desktop" "$RELAY" install

echo "== plain relay =="
"${TMUX[@]}" new-session -d -s e2e-relay -- bash -c "exec $RELAY serve --listen 127.0.0.1:8787 --db $DB > $LOG/relay.log 2>&1"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -fsS http://127.0.0.1:8787/healthz >/dev/null 2>&1 && break
  sleep 0.2
done
curl -fsS http://127.0.0.1:8787/healthz >/dev/null

$RELAY enroll create --name laptop --db "$DB" > "$LOG/enroll-laptop.txt"
$RELAY enroll create --name workstation --db "$DB" > "$LOG/enroll-work.txt"
CODE_L=$(sed -n 's/^enrollment code: //p' "$LOG/enroll-laptop.txt")
CODE_W=$(sed -n 's/^enrollment code: //p' "$LOG/enroll-work.txt")
$AGENT enroll --relay http://127.0.0.1:8787 --code "$CODE_L" --name laptop --root "$RUN/laptop" --config "$RUN/cfg/laptop.json"
$AGENT enroll --relay http://127.0.0.1:8787 --code "$CODE_W" --name workstation --root "$RUN/work" --config "$RUN/cfg/work.json"
"${TMUX[@]}" new-session -d -s e2e-laptop -- bash -c "exec $AGENT run --config $RUN/cfg/laptop.json > $LOG/laptop.log 2>&1"
"${TMUX[@]}" new-session -d -s e2e-work -- bash -c "exec $AGENT run --config $RUN/cfg/work.json > $LOG/work.log 2>&1"
sleep 0.5
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
  "$RUN/bin/fleet-tray" status --config "$RUN/cfg/laptop.json" | grep -q $'connected\tlaptop\t' && break
  sleep 0.2
done
"$RUN/bin/fleet-tray" status --config "$RUN/cfg/laptop.json" | grep -q $'connected\tlaptop\t' || {
  echo "tray status did not show the laptop connected" >&2
  "$RUN/bin/fleet-tray" status --config "$RUN/cfg/laptop.json" >&2 || true
  exit 1
}

$RELAY token create --name both --machines laptop,workstation --db "$DB" > "$LOG/token-both.txt"
$RELAY token create --name one --machines laptop --grant laptop=read,write,shell,git,transfer --db "$DB" > "$LOG/token-one.txt"
$RELAY oauth code --db "$DB" > "$LOG/approval.txt"
TOKEN_BOTH=$(sed -n 's/^client token: //p' "$LOG/token-both.txt")
TOKEN_ONE=$(sed -n 's/^client token: //p' "$LOG/token-one.txt")
APPROVAL=$(sed -n 's/^approval code: //p' "$LOG/approval.txt")

echo "== duplicate agent =="
"${TMUX[@]}" new-session -d -s e2e-dup -- bash -c "exec $AGENT run --config $RUN/cfg/laptop.json > $LOG/dup.log 2>&1"
sleep 0.6
if ! grep -q 'already connected' "$LOG/dup.log"; then
  echo "duplicate agent was not rejected" >&2
  cat "$LOG/dup.log" >&2
  exit 1
fi
"${TMUX[@]}" kill-session -t e2e-dup || true

echo "== tools, transfer, oauth, signals =="
LPID=$(ps -eo pid,cmd | awk '/fleet-agent run --config/ && /laptop.json/ && !/awk/ {print $1; exit}')
WPID=$(ps -eo pid,cmd | awk '/fleet-agent run --config/ && /work.json/ && !/awk/ {print $1; exit}')
FLEET_E2E_URL=http://127.0.0.1:8787 \
FLEET_E2E_TOKEN="$TOKEN_BOTH" \
FLEET_E2E_TOKEN_ONE="$TOKEN_ONE" \
FLEET_E2E_LAPTOP="$RUN/laptop" \
FLEET_E2E_WORK="$RUN/work" \
FLEET_E2E_APPROVAL="$APPROVAL" \
FLEET_E2E_LAPTOP_PID="$LPID" \
FLEET_E2E_WORK_PID="$WPID" \
  go test -tags e2e -count=1 -timeout 180s ./internal/e2e

MODE=$(stat -c '%a' "$DB")
if [[ "$MODE" != "600" ]]; then
  echo "db mode $MODE" >&2
  exit 1
fi
CFG_MODE=$(stat -c '%a' "$RUN/cfg/laptop.json")
if [[ "$CFG_MODE" != "600" ]]; then
  echo "config mode $CFG_MODE" >&2
  exit 1
fi

echo "== service unit and keep-awake =="
UNIT=$($AGENT print-service systemd --config "$RUN/cfg/laptop.json")
printf '%s\n' "$UNIT" | grep -q 'Restart=on-failure' || { echo "systemd unit missing Restart=on-failure" >&2; printf '%s\n' "$UNIT" >&2; exit 1; }
PLIST=$($AGENT print-service launchd --config "$RUN/cfg/laptop.json")
printf '%s\n' "$PLIST" | grep -q 'SuccessfulExit' || { echo "launchd plist missing SuccessfulExit" >&2; printf '%s\n' "$PLIST" >&2; exit 1; }
TASK=$($AGENT print-service task --config "$RUN/cfg/laptop.json")
printf '%s\n' "$TASK" | grep -q 'LogonTrigger' || { echo "task xml missing LogonTrigger" >&2; exit 1; }
printf '%s\n' "$TASK" | grep -q 'RestartOnFailure' || { echo "task xml missing RestartOnFailure" >&2; exit 1; }
if ! grep -q 'keep-awake' "$LOG/laptop.log"; then
  echo "agent log has no keep-awake line" >&2
  cat "$LOG/laptop.log" >&2
  exit 1
fi

echo "== admin dashboard =="
# The tool test stops both agents. Bring them back so the dashboard can
# show a live machine and a paused tool call.
"${TMUX[@]}" kill-session -t e2e-laptop >/dev/null 2>&1 || true
"${TMUX[@]}" kill-session -t e2e-work >/dev/null 2>&1 || true
"${TMUX[@]}" new-session -d -s e2e-laptop -- bash -c "exec $AGENT run --config $RUN/cfg/laptop.json > $LOG/laptop-admin.log 2>&1"
"${TMUX[@]}" new-session -d -s e2e-work -- bash -c "exec $AGENT run --config $RUN/cfg/work.json > $LOG/work-admin.log 2>&1"
sleep 0.8
$RELAY enroll create --name spare --db "$DB" > "$LOG/enroll-spare.txt"
CODE_S=$(sed -n 's/^enrollment code: //p' "$LOG/enroll-spare.txt")
$AGENT enroll --relay http://127.0.0.1:8787 --code "$CODE_S" --name spare --root "$RUN/laptop" --config "$RUN/cfg/spare.json"
relay_pid=$("${TMUX[@]}" display-message -p -t e2e-relay '#{pane_pid}')
printf '#!/bin/sh\necho MainPID=%s\n' "$relay_pid" > "$RUN/bin/systemctl"
chmod +x "$RUN/bin/systemctl"
(
  mkdir -p "$RUN/operator/data"
  cd "$RUN/operator"
  touch data/fleet.db
  PATH="$RUN/bin:$PATH" FLEET_DB= "$RELAY" oauth code > "$LOG/admin-code.txt"
  test ! -s data/fleet.db
)
ADMIN_CODE=$(sed -n 's/^approval code: //p' "$LOG/admin-code.txt")
test -n "$ADMIN_CODE"
FLEET_E2E_URL=http://127.0.0.1:8787 \
FLEET_E2E_TOKEN="$TOKEN_BOTH" \
FLEET_E2E_ADMIN_CODE="$ADMIN_CODE" \
FLEET_E2E_WORK="$RUN/work" \
  go test -tags e2e -count=1 -timeout 120s -run TestAdminDashboard ./internal/e2e

echo "== tool catalog =="
CAT=$RUN/catalog.json
$RELAY catalog hide --name git_diff --file "$CAT" >/dev/null
$RELAY catalog alias --name run_command --as sh --file "$CAT" >/dev/null
LIST=$($RELAY catalog list --file "$CAT")
printf '%s\n' "$LIST" | grep -q $'hidden\tgit_diff\t' || { echo "catalog did not hide git_diff" >&2; printf '%s\n' "$LIST" >&2; exit 1; }
printf '%s\n' "$LIST" | grep -q $'alias\tsh\trun_command\t' || { echo "catalog did not alias sh" >&2; printf '%s\n' "$LIST" >&2; exit 1; }
FOUND=$($RELAY catalog search --query 'git diff' --file "$CAT")
printf '%s\n' "$FOUND" | grep -q $'hidden\tgit_diff\t' || { echo "catalog search missed git_diff" >&2; printf '%s\n' "$FOUND" >&2; exit 1; }
CAT_MODE=$(stat -c '%a' "$CAT")
if [[ "$CAT_MODE" != "600" ]]; then
  echo "catalog mode $CAT_MODE" >&2
  exit 1
fi

echo "== audit log =="
AUDIT=$($RELAY audit list --limit 200 --db "$DB")
printf '%s\n' "$AUDIT" | grep -q $'tool=run_command' || { echo "audit missing run_command" >&2; printf '%s\n' "$AUDIT" >&2; exit 1; }
printf '%s\n' "$AUDIT" | grep -q $'tool=write_file' || { echo "audit missing write_file" >&2; printf '%s\n' "$AUDIT" >&2; exit 1; }
printf '%s\n' "$AUDIT" | grep -q 'blocked by policy' || { echo "audit missing the command-policy denial" >&2; printf '%s\n' "$AUDIT" >&2; exit 1; }
if printf '%s\n' "$AUDIT" | grep -q 'alpha beta'; then
  echo "audit stored a file body" >&2
  exit 1
fi
if printf '%s\n' "$AUDIT" | grep -F -q "$TOKEN_BOTH"; then
  echo "audit stored a bearer token" >&2
  exit 1
fi

$RELAY token revoke --name one --db "$DB"
REV=$(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:8787/mcp \
  -H "Authorization: Bearer $TOKEN_ONE" -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' --data '{}')
if [[ "$REV" != "401" ]]; then
  echo "revoked token status $REV" >&2
  exit 1
fi

echo "== device pairing =="
PAIR_CFG=$RUN/cfg/pairbox.json
touch "$LOG/pair.txt"
"${TMUX[@]}" new-session -d -s e2e-pair -- bash -c "exec $AGENT enroll --run --relay http://127.0.0.1:8787 --name pairbox --root $RUN/laptop --config $PAIR_CFG > $LOG/pair.txt 2>&1"
PAIR_CODE=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 20; do
  PAIR_CODE=$(sed -n 's/^pairing code: //p' "$LOG/pair.txt")
  [[ -n "$PAIR_CODE" ]] && break
  sleep 0.2
done
if [[ -z "$PAIR_CODE" ]]; then
  echo "agent did not print a pairing code" >&2
  cat "$LOG/pair.txt" >&2
  exit 1
fi
$RELAY devices approve --db "$DB" "$PAIR_CODE" >/dev/null
for _ in $(seq 1 50); do
  grep -q 'agent connected' "$LOG/pair.txt" && break
  sleep 0.2
done
grep -q 'agent connected' "$LOG/pair.txt" || { echo "agent did not start after pairing" >&2; exit 1; }
grep -q 'enrolled pairbox' "$LOG/pair.txt" || { echo "pairing did not finish" >&2; cat "$LOG/pair.txt" >&2; exit 1; }
PAIR_CRED=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["credential"])' "$PAIR_CFG")
if grep -a -F -q "$PAIR_CRED" "$DB" || grep -a -F -q "$PAIR_CODE" "$DB"; then
  echo "database stored the device token or the pairing code" >&2
  exit 1
fi
$AGENT doctor --config "$PAIR_CFG" > "$LOG/doctor.txt"
grep -q 'Relay reachable' "$LOG/doctor.txt"
$AGENT report-system on --config "$PAIR_CFG"
$AGENT doctor --config "$PAIR_CFG" > "$LOG/doctor.txt"
grep -q 'System reporting: yes' "$LOG/doctor.txt"
$AGENT report-system off --config "$PAIR_CFG"
$RELAY token create --name pair --machines pairbox --db "$DB" > "$LOG/token-pair.txt"
TOKEN_PAIR=$(sed -n 's/^client token: //p' "$LOG/token-pair.txt")
FLEET_E2E_PAIR=1 \
FLEET_E2E_URL=http://127.0.0.1:8787 \
FLEET_E2E_PAIR_TOKEN="$TOKEN_PAIR" \
FLEET_E2E_PAIR_ROOT="$RUN/laptop" \
  go test -tags e2e -count=1 -timeout 60s -run TestPairedCommand ./internal/e2e
$RELAY devices revoke --name pairbox --db "$DB" >/dev/null
DROPPED=""
for _ in 1 2 3 4 5 6 7 8 9 10; do
  if grep 'agent disconnected' "$LOG/relay.log" | grep -q 'machine=pairbox'; then
    DROPPED=1
    break
  fi
  sleep 0.3
done
if [[ -z "$DROPPED" ]]; then
  echo "revoke did not drop the paired agent" >&2
  grep pairbox "$LOG/relay.log" >&2 || true
  exit 1
fi
"${TMUX[@]}" kill-session -t e2e-pair >/dev/null 2>&1 || true

echo "== docker sandbox =="
if docker info >/dev/null 2>&1; then
  FLEET_DOCKER_SANDBOX=1 go test -count=1 -timeout 180s -run TestDockerSandboxLive ./internal/agent
elif sudo docker info >/dev/null 2>&1; then
  sudo -E env PATH="$PATH" HOME="$HOME" FLEET_DOCKER_SANDBOX=1 go test -count=1 -timeout 180s -run TestDockerSandboxLive ./internal/agent
else
  echo "docker is required for the sandbox check" >&2
  exit 1
fi

echo "== mcp-remote =="
if command -v npx >/dev/null; then
  TMP=$(mktemp -d)
  cat > "$TMP/go.mod" <<'EOF'
module e2ebridge
go 1.25.0
require github.com/modelcontextprotocol/go-sdk v1.9.0
EOF
  cat > "$TMP/main.go" <<'EOF'
package main
import (
  "context"
  "fmt"
  "os"
  "os/exec"
  "strings"
  "time"
  "github.com/modelcontextprotocol/go-sdk/mcp"
)
func main() {
  ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
  defer cancel()
  // npm records its own arguments. Expand the disposable header only in
  // the client command, after npm has parsed the fixed invocation.
  cmd := exec.Command("npx", "-y", "--package=mcp-remote@0.20.0", "--call",
    `mcp-remote "$URL" --header "Authorization: Bearer $TOKEN"`)
  c := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil)
  s, err := c.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
  if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
  defer s.Close()
  res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "list_machines", Arguments: map[string]any{}})
  if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
  var b strings.Builder
  for _, c := range res.Content { if t, ok := c.(*mcp.TextContent); ok { b.WriteString(t.Text) } }
  if res.IsError || !strings.Contains(b.String(), "workstation") { fmt.Fprintln(os.Stderr, b.String()); os.Exit(1) }
  fmt.Println("mcp-remote ok")
}
EOF
  (cd "$TMP" && go mod tidy && URL=http://127.0.0.1:8787/mcp TOKEN="$TOKEN_BOTH" go run .)
else
  echo "npx is required for the mcp-remote check" >&2
  exit 1
fi

echo "== installer =="
bash scripts/test-install.sh
REL=$RUN/release
mkdir -p "$REL"
case $(uname -m) in
  x86_64|amd64) IARCH=amd64 ;;
  aarch64|arm64) IARCH=arm64 ;;
  *) echo "installer test: unsupported arch $(uname -m)" >&2; exit 1 ;;
esac
IOS=$(uname -s | tr '[:upper:]' '[:lower:]')
IARC="mcp-fleet_9.9.9_${IOS}_${IARCH}.tar.gz"
tar -C "$RUN/bin" -czf "$REL/$IARC" fleet-relay fleet-agent
( cd "$REL" && sha256sum "$IARC" > checksums.txt )
python3 -m http.server --bind 127.0.0.1 8795 --directory "$REL" > "$LOG/install-http.log" 2>&1 &
INSTALL_HTTP=$!
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -fsS http://127.0.0.1:8795/checksums.txt >/dev/null 2>&1 && break
  sleep 0.2
done
curl -fsS http://127.0.0.1:8795/checksums.txt >/dev/null
FLEET_VERSION=9.9.9 FLEET_RELEASE_BASE=http://127.0.0.1:8795 FLEET_PREFIX="$RUN/installed" sh scripts/install.sh
"$RUN/installed/fleet-relay" version >/dev/null
"$RUN/installed/fleet-agent" version >/dev/null
cmp "$RUN/bin/fleet-relay" "$RUN/installed/fleet-relay"
cmp "$RUN/bin/fleet-agent" "$RUN/installed/fleet-agent"
printf x >> "$REL/$IARC"
if FLEET_VERSION=9.9.9 FLEET_RELEASE_BASE=http://127.0.0.1:8795 FLEET_PREFIX="$RUN/installed-bad" sh scripts/install.sh >"$LOG/install-bad.txt" 2>&1; then
  echo "installer accepted a tampered archive" >&2
  kill "$INSTALL_HTTP" >/dev/null 2>&1 || true
  exit 1
fi
if [[ -e "$RUN/installed-bad/fleet-relay" || -e "$RUN/installed-bad/fleet-agent" ]]; then
  echo "tampered install wrote a binary" >&2
  kill "$INSTALL_HTTP" >/dev/null 2>&1 || true
  exit 1
fi
grep -q 'checksum mismatch' "$LOG/install-bad.txt"
kill "$INSTALL_HTTP" >/dev/null 2>&1 || true
wait "$INSTALL_HTTP" 2>/dev/null || true

echo "== source allow list =="
ALLOW_DENY_DB=$RUN/allow-deny.db
ALLOW_OK_DB=$RUN/allow-ok.db
"${TMUX[@]}" new-session -d -s e2e-allow-deny -- bash -c "exec $RELAY serve --listen 127.0.0.1:8791 --db $ALLOW_DENY_DB --allow 203.0.113.0/24 > $LOG/allow-deny.log 2>&1"
DENY_CODE=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
  DENY_CODE=$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 http://127.0.0.1:8791/healthz || true)
  [[ "$DENY_CODE" == "403" ]] && break
  sleep 0.2
done
if [[ "$DENY_CODE" != "403" ]]; then
  echo "allow list did not refuse 127.0.0.1 (status ${DENY_CODE:-none})" >&2
  cat "$LOG/allow-deny.log" >&2
  exit 1
fi
SPOOF=$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 -H 'X-Forwarded-For: 203.0.113.9' http://127.0.0.1:8791/healthz || true)
if [[ "$SPOOF" != "403" ]]; then
  echo "X-Forwarded-For bypassed the allow list (status $SPOOF)" >&2
  exit 1
fi
"${TMUX[@]}" new-session -d -s e2e-allow-ok -- bash -c "exec $RELAY serve --listen 127.0.0.1:8793 --db $ALLOW_OK_DB --allow 127.0.0.1 > $LOG/allow-ok.log 2>&1"
OK_CODE=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
  OK_CODE=$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 http://127.0.0.1:8793/healthz || true)
  [[ "$OK_CODE" == "200" ]] && break
  sleep 0.2
done
if [[ "$OK_CODE" != "200" ]]; then
  echo "allow list did not accept 127.0.0.1 (status ${OK_CODE:-none})" >&2
  cat "$LOG/allow-ok.log" >&2
  exit 1
fi
$RELAY token create --name allow --machines '*' --db "$ALLOW_OK_DB" > "$LOG/token-allow.txt"
TOKEN_ALLOW=$(sed -n 's/^client token: //p' "$LOG/token-allow.txt")
mkdir -p "$RUN/calltool"
cat > "$RUN/calltool/go.mod" <<'EOF'
module e2ecall

go 1.25.0

require github.com/modelcontextprotocol/go-sdk v1.9.0
EOF
cat > "$RUN/calltool/main.go" <<'EOF'
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer struct {
	base  http.RoundTripper
	token string
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	base := b.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(r)
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var httpClient *http.Client
	if certFile := os.Getenv("CERT"); certFile != "" {
		pair, err := tls.LoadX509KeyPair(certFile, os.Getenv("KEY"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		pemBytes, err := os.ReadFile(os.Getenv("CA"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemBytes) {
			fmt.Fprintln(os.Stderr, "CA file has no certificates")
			os.Exit(1)
		}
		httpClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			RootCAs:      pool,
			Certificates: []tls.Certificate{pair},
		}}}
	}
	var base http.RoundTripper
	if httpClient != nil {
		base = httpClient.Transport
	}
	httpClient = &http.Client{Transport: bearer{base: base, token: os.Getenv("TOKEN")}}
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   os.Getenv("URL"),
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer session.Close()
	tool := os.Getenv("TOOL")
	if tool == "" {
		tool = "list_machines"
	}
	var args map[string]any
	if raw := os.Getenv("ARGS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	if res.IsError {
		fmt.Fprintln(os.Stderr, b.String())
		os.Exit(1)
	}
	if need := os.Getenv("NEED"); need != "" && !strings.Contains(b.String(), need) {
		fmt.Fprintln(os.Stderr, b.String())
		os.Exit(1)
	}
	fmt.Println("call ok")
}
EOF
(cd "$RUN/calltool" && go mod tidy)
(cd "$RUN/calltool" && URL=http://127.0.0.1:8793/mcp TOKEN="$TOKEN_ALLOW" go run .) >/dev/null
"${TMUX[@]}" kill-session -t e2e-allow-deny >/dev/null 2>&1 || true
"${TMUX[@]}" kill-session -t e2e-allow-ok >/dev/null 2>&1 || true

echo "== client certificates =="
if ! command -v openssl >/dev/null; then
  echo "openssl is required" >&2
  exit 1
fi
CERT=$RUN/cert
mkdir -p "$CERT" "$RUN/mtlsbox"
openssl req -x509 -newkey rsa:2048 -nodes -keyout "$CERT/ca.key" -out "$CERT/ca.crt" -subj "/CN=fleet-e2e-ca" -days 1 >/dev/null 2>&1
openssl req -newkey rsa:2048 -nodes -keyout "$CERT/server.key" -out "$CERT/server.csr" -subj "/CN=localhost" >/dev/null 2>&1
printf 'subjectAltName=IP:127.0.0.1,DNS:localhost\nextendedKeyUsage=serverAuth\n' > "$CERT/server.ext"
openssl x509 -req -in "$CERT/server.csr" -CA "$CERT/ca.crt" -CAkey "$CERT/ca.key" -CAcreateserial -out "$CERT/server.crt" -days 1 -extfile "$CERT/server.ext" >/dev/null 2>&1
openssl req -newkey rsa:2048 -nodes -keyout "$CERT/client.key" -out "$CERT/client.csr" -subj "/CN=fleet-agent" >/dev/null 2>&1
printf 'extendedKeyUsage=clientAuth\n' > "$CERT/client.ext"
openssl x509 -req -in "$CERT/client.csr" -CA "$CERT/ca.crt" -CAkey "$CERT/ca.key" -CAcreateserial -out "$CERT/client.crt" -days 1 -extfile "$CERT/client.ext" >/dev/null 2>&1
MTLS_DB=$RUN/mtls.db
"${TMUX[@]}" new-session -d -s e2e-mtls -- bash -c "exec $RELAY serve --listen 127.0.0.1:8792 --db $MTLS_DB --tls-cert $CERT/server.crt --tls-key $CERT/server.key --client-ca $CERT/ca.crt > $LOG/mtls.log 2>&1"
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
  grep -q 'client certificates required' "$LOG/mtls.log" 2>/dev/null && break
  sleep 0.2
done
grep -q 'client certificates required' "$LOG/mtls.log"
$RELAY enroll create --name nocert --db "$MTLS_DB" > "$LOG/enroll-nocert.txt"
CODE_NO=$(sed -n 's/^enrollment code: //p' "$LOG/enroll-nocert.txt")
set +e
$AGENT enroll --relay https://127.0.0.1:8792 --code "$CODE_NO" --name nocert --root "$RUN/mtlsbox" --config "$RUN/cfg/nocert.json" --tls-ca "$CERT/ca.crt" > "$LOG/enroll-nocert-agent.txt" 2>&1
NOCERT_ENROLL=$?
set -e
if [[ "$NOCERT_ENROLL" == "0" ]]; then
  echo "enrollment without a client certificate was accepted" >&2
  cat "$LOG/enroll-nocert-agent.txt" >&2
  exit 1
fi
if ! grep -Eq 'certificate required|bad certificate|handshake' "$LOG/enroll-nocert-agent.txt"; then
  echo "enrollment without a client certificate failed for an unexpected reason" >&2
  cat "$LOG/enroll-nocert-agent.txt" >&2
  exit 1
fi
$RELAY enroll create --name mtlsbox --db "$MTLS_DB" > "$LOG/enroll-mtls.txt"
CODE_M=$(sed -n 's/^enrollment code: //p' "$LOG/enroll-mtls.txt")
$AGENT enroll --relay https://127.0.0.1:8792 --code "$CODE_M" --name mtlsbox --root "$RUN/mtlsbox" \
  --config "$RUN/cfg/mtlsbox.json" \
  --tls-cert "$CERT/client.crt" --tls-key "$CERT/client.key" --tls-ca "$CERT/ca.crt"
python3 - "$RUN/cfg/mtlsbox.json" "$RUN/cfg/mtls-nocert.json" <<'PY'
import json, sys
cfg = json.load(open(sys.argv[1]))
cfg.pop("tls_cert", None)
cfg.pop("tls_key", None)
json.dump(cfg, open(sys.argv[2], "w"))
PY
"${TMUX[@]}" new-session -d -s e2e-mtls-nocert -- bash -c "exec $AGENT run --config $RUN/cfg/mtls-nocert.json > $LOG/mtls-nocert.log 2>&1"
sleep 1.5
if ! grep -Eq 'certificate required|bad certificate|handshake' "$LOG/mtls-nocert.log"; then
  echo "agent without a client certificate was not rejected" >&2
  cat "$LOG/mtls-nocert.log" >&2
  exit 1
fi
"${TMUX[@]}" kill-session -t e2e-mtls-nocert >/dev/null 2>&1 || true
"${TMUX[@]}" new-session -d -s e2e-mtls-agent -- bash -c "exec $AGENT run --config $RUN/cfg/mtlsbox.json > $LOG/mtls-agent.log 2>&1"
$RELAY token create --name mtls --machines mtlsbox --db "$MTLS_DB" > "$LOG/token-mtls.txt"
TOKEN_MTLS=$(sed -n 's/^client token: //p' "$LOG/token-mtls.txt")
MTLS_ARGS=$(printf '{"machine":"mtlsbox","command":"echo fleet-mtls-marker","cwd":"%s"}' "$RUN/mtlsbox")
CLIENT_CERT=$CERT/client.crt
CLIENT_KEY=$CERT/client.key
CLIENT_CA=$CERT/ca.crt
MTLS_OK=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
  if (cd "$RUN/calltool" && URL=https://127.0.0.1:8792/mcp TOKEN="$TOKEN_MTLS" TOOL=run_command ARGS="$MTLS_ARGS" NEED=fleet-mtls-marker CERT="$CLIENT_CERT" KEY="$CLIENT_KEY" CA="$CLIENT_CA" go run .); then
    MTLS_OK=1
    break
  fi
  sleep 0.4
done
if [[ -z "$MTLS_OK" ]]; then
  echo "agent with a client certificate did not run the tool" >&2
  cat "$LOG/mtls.log" "$LOG/mtls-agent.log" >&2
  exit 1
fi
"${TMUX[@]}" kill-session -t e2e-mtls >/dev/null 2>&1 || true
"${TMUX[@]}" kill-session -t e2e-mtls-agent >/dev/null 2>&1 || true

echo "== docker + caddy =="
"${TMUX[@]}" kill-session -t e2e-relay >/dev/null 2>&1 || true
"${TMUX[@]}" kill-session -t e2e-work >/dev/null 2>&1 || true
if docker info >/dev/null 2>&1; then
  DOCKER_COMMAND=docker
elif sudo docker info >/dev/null 2>&1; then
  DOCKER_COMMAND="sudo docker"
else
  echo "docker is required" >&2
  exit 1
fi
cat > "$RUN/compose.override.yml" <<'EOF'
services:
  relay:
    command: ["serve", "--listen", ":8787", "--db", "/data/fleet.db", "--public-url", "https://localhost:8443"]
EOF
DOCKER=$DOCKER_COMMAND
compose down -v >/dev/null 2>&1 || true
compose up --build -d
for _ in $(seq 1 40); do
  compose logs --no-color > "$LOG/compose.log" 2>/dev/null || true
  grep -q 'TLS is off' "$LOG/compose.log" && break
  sleep 0.3
done
if ! grep -q 'TLS is off' "$LOG/compose.log"; then
  echo "compose did not log the cleartext warning" >&2
  exit 1
fi
curl -fsS http://127.0.0.1:8787/healthz >/dev/null
if [[ ! -x "$RUN/bin/caddy" ]]; then
  curl -fsSL -o "$RUN/caddy.tgz" https://github.com/caddyserver/caddy/releases/download/v2.10.2/caddy_2.10.2_linux_amd64.tar.gz
  tar -C "$RUN/bin" -xzf "$RUN/caddy.tgz" caddy
fi
cat > "$RUN/Caddyfile" <<'EOF'
{
	auto_https disable_redirects
	skip_install_trust
}
localhost:8443 {
	tls internal
	reverse_proxy 127.0.0.1:8787
}
chatgpt.example:8444 {
	tls internal
	reverse_proxy 127.0.0.1:9099
}
EOF
# Caddy ignores tmux's SIGHUP. Keep it as a child so cleanup sends SIGTERM.
XDG_DATA_HOME="$RUN/caddy-data" XDG_CONFIG_HOME="$RUN/caddy-config" \
  "$RUN/bin/caddy" run --config "$RUN/Caddyfile" > "$LOG/caddy.log" 2>&1 &
CA=$RUN/caddy-data/caddy/pki/authorities/local/root.crt
ready=0
for _ in $(seq 1 40); do
  if [[ -f "$CA" ]] && curl -fsS --cacert "$CA" https://localhost:8443/healthz >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.5
done
if [[ "$ready" != "1" ]]; then
  echo "caddy did not become ready" >&2
  cat "$LOG/caddy.log" >&2 || true
  exit 1
fi
curl -fsS --cacert "$CA" https://localhost:8443/.well-known/oauth-authorization-server | grep -q '"code_challenge_methods_supported"'
compose exec -T relay fleet-relay enroll create --name laptop --db /data/fleet.db > "$LOG/compose-enroll.txt"
grep -q 'enrollment code:' "$LOG/compose-enroll.txt"
compose exec -T relay fleet-relay oauth code --db /data/fleet.db > "$LOG/compose-approval.txt"
WEB_CODE=$(sed -n 's/^approval code: //p' "$LOG/compose-approval.txt")
echo "== fake web connector =="
(cd "$ROOT/scripts/fake-web-client" && go mod verify && printf '%s\n' "$WEB_CODE" | go run . \
  --relay https://localhost:8443 \
  --ca "$CA" \
  --callback https://chatgpt.example:8444/callback \
  --listen 127.0.0.1:9099 \
  --approval - \
  --machine laptop)
compose down -v
DOCKER=""
if [[ -d "$npm_config_logs_dir" ]] && grep -EqR '(flt_|frt_|fmc_|csrf_|adm_|tab_)[A-Za-z0-9_-]{16,}' "$npm_config_logs_dir"; then
  echo "npm diagnostics contained a test credential" >&2
  exit 1
fi
echo "e2e ok"
