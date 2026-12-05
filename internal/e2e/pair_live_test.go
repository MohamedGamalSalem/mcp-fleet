//go:build e2e

package e2e

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestPairedCommand(t *testing.T) {
	if os.Getenv("FLEET_E2E_PAIR") == "" {
		t.Skip("set by the pairing section of scripts/e2e.sh")
	}
	base := env(t, "FLEET_E2E_URL")
	token := env(t, "FLEET_E2E_PAIR_TOKEN")
	root := env(t, "FLEET_E2E_PAIR_ROOT")
	ctx := context.Background()
	s := connect(t, ctx, base, token)
	defer s.Close()
	got := call(t, ctx, s, "run_command", map[string]any{
		"machine": "pairbox", "command": "echo fleet-pair-marker", "cwd": root,
	})
	if !strings.Contains(got, "fleet-pair-marker") {
		t.Fatalf("paired command %s", got)
	}
}
