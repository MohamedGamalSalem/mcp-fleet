package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func TestReportSystemOptIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.json")
	cfg := Config{
		RelayURL:     "http://relay.example",
		Name:         "stats-node",
		Credential:   "test-value",
		AllowedRoots: []string{t.TempDir()},
	}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["report_system"]; ok {
		t.Fatal("default false report_system was written")
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ReportSystem {
		t.Fatal("report_system defaulted to true")
	}

	cfg.ReportSystem = true
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err = LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.ReportSystem {
		t.Fatal("report_system opt-in was not preserved")
	}
}

func TestBoundedSystemStats(t *testing.T) {
	percent := 0.0
	stats := &protocol.SystemStats{
		CPUModel:   strings.Repeat("c", 1000),
		OSVersion:  strings.Repeat("o", 1000),
		CPUPercent: &percent,
		Disks:      make([]protocol.DiskStats, 33),
	}
	got := boundedSystemStats(stats)
	if got == nil {
		t.Fatal("bounded sample is nil")
	}
	if len(got.CPUModel) >= len(stats.CPUModel) || len(got.OSVersion) >= len(stats.OSVersion) {
		t.Fatalf("text was not bounded: cpu=%d os=%d", len(got.CPUModel), len(got.OSVersion))
	}
	if got.CPUPercent == nil || *got.CPUPercent != 0 {
		t.Fatalf("zero CPU percent = %#v, want pointer to zero", got.CPUPercent)
	}
	if len(got.Disks) != 32 {
		t.Fatalf("disk count = %d, want 32", len(got.Disks))
	}
	got.Disks[0] = protocol.DiskStats{Name: "/", Total: 1}
	if stats.Disks[0] != (protocol.DiskStats{}) {
		t.Fatal("bounded disks share the sampler slice")
	}
	if boundedSystemStats(nil) != nil {
		t.Fatal("nil sample did not remain nil")
	}
}
