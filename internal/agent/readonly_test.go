package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func TestReadOnlyDeviceEnforcesItsOwnPolicy(t *testing.T) {
	root := t.TempDir()
	a, err := New(Config{ReadOnly: true, AllowedRoots: []string{root}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := func(typ string, input any) protocol.ToolResult {
		t.Helper()
		reply := a.handle(t.Context(), protocol.Message{Type: typ, Payload: protocol.Encode(input)})
		var got protocol.ToolResult
		if err := protocol.Decode(reply.Payload, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if reply := request(protocol.TypeToolCall, protocol.ToolCall{Name: "list_dir", Arguments: map[string]any{"path": "."}}); !reply.OK {
		t.Fatalf("listing failed: %s", reply.Error)
	}
	for _, tool := range []string{"write_file", "edit_file", "run_command", "git_diff", "browser", "computer_action", "future_tool"} {
		reply := request(protocol.TypeToolCall, protocol.ToolCall{Name: tool})
		if reply.OK || !strings.Contains(reply.Error, "read-only") {
			t.Fatalf("expected read-only denial for %s", tool)
		}
	}
	for _, typ := range []string{protocol.TypeJobStart, protocol.TypeSessionStart, protocol.TypeTransferRead, protocol.TypeTransferWrite, "future_request"} {
		if reply := request(typ, protocol.Ack{}); reply.OK || !strings.Contains(reply.Error, "read-only") {
			t.Fatalf("expected read-only denial for %s", typ)
		}
	}
}

func TestReportSystemPreservesSavedIdentity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.json")
	const before = `{"relay_url":"https://example.com","name":"laptop","credential":"original","allowed_roots":["project"],"read_only":true,"keep_awake":false,"future":{"id":9007199254740993}}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveNewConfig(path, Config{Name: "other"}); err == nil {
		t.Fatal("second enrollment should fail")
	}
	for _, enabled := range []bool{true, false} {
		if err := SetReportSystem(path, enabled); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
		if err != nil || cfg.Credential != "original" || cfg.Name != "laptop" || !cfg.ReadOnly || cfg.KeepAwakeEnabled() || cfg.ReportSystem != enabled || len(cfg.AllowedRoots) != 1 {
			t.Fatal("reporting change lost settings")
		}
		b, err := os.ReadFile(path)
		if err != nil || !json.Valid(b) || !strings.Contains(string(b), "9007199254740993") {
			t.Fatal("unknown setting lost or rounded")
		}
		if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
			t.Fatal("expected owner-only config")
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("temporary identity file left on disk")
	}
}
